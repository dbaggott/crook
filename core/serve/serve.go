// Package serve answers the inbox's cards and runs its presses over HTTP, for
// a surface on another device. It decides nothing about cards: the list is
// Inbox.Items' with Inbox.Read's facts, and a press is Inbox.Act's.
package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dbaggott/crook/core/assistant"
	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/identity"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/peer"
	"github.com/dbaggott/crook/core/presence"
	"github.com/dbaggott/crook/core/push"
	"github.com/dbaggott/crook/core/store"
	"github.com/dbaggott/crook/core/webpush"
)

// Port is the localhost port the server listens on. `crook setup --phone`
// publishes it.
const Port = 8737

// The request headers the server checks. Tailscale Serve sets LoginHeader
// and strips any copy the caller sent.
const (
	LoginHeader  = "Tailscale-User-Login"
	ClientHeader = "Crook-Client"
)

// FreshParam is the query parameter of a request for the cards that has their
// facts read again.
const FreshParam = "fresh"

const (
	// turnDelay is how long an agent may take to start its turn after a press
	// that types to it.
	turnDelay = time.Second
	// retryDelay is the wait before following what changes the cards again, or
	// listing them again after a failure.
	retryDelay = 5 * time.Second
	// endedPoll is how often the server looks for agents that ended with
	// nothing to report it.
	endedPoll = 3 * time.Second
	// pressTimeout ends a press that hangs. It is far longer than a merge
	// takes, and shorter than the time `crook setup` has the service manager allow a
	// stopping server, so that its client still gets an answer.
	pressTimeout = 4 * time.Minute
	// readTimeout bounds how long a client may take to send a request.
	readTimeout = 10 * time.Second
	// maxBody bounds a request's JSON body.
	maxBody = 256 << 10
)

// Server keeps the list of cards up to date and answers requests from it.
type Server struct {
	inbox  *inbox.Inbox
	access config.Server
	// identity is this machine's, which a registration's answer carries.
	identity *identity.Identity
	// peers are the machines introduced to this one.
	peers *peer.Store
	// version is this crook's release version, which its lists name.
	version string
	now     func() time.Time
	log     *slog.Logger
	// pusher publishes each change of the cards to the registered phones.
	pusher *push.Pusher
	// browsers notifies the browsers that run the web app.
	browsers *webpush.Pusher
	// presence reads whether someone is at the machine, and is nil on a
	// machine that can't tell.
	presence presence.Reader
	// relay shares this machine's presence with its peers, and keeps theirs.
	relay *peer.Relay

	// assistant answers cards for the operator while they have it on.
	assistant *assistant.Autopilot

	// wake holds at most one pending recompute, and read at most one pending
	// reading of the subjects in due.
	wake, read chan struct{}

	mu sync.Mutex
	// items are the cards as last listed, without facts, as of time on the
	// clock of stamp, and listing what else that list says.
	items   []inbox.Item
	time    int64
	listing inbox.Listing
	listErr error
	// refused are the validation errors of the reports the last list refused,
	// by agent, each logged once.
	refused map[string]string
	// stamped is the last time stamp returned.
	stamped int64
	// subjects are what the last good list has to read about its cards, and
	// whether the next reading covers each. readings are what was read of them.
	subjects map[inbox.SubjectRef]bool
	readings map[inbox.SubjectRef]inbox.Reading
	// presses are the ones the list does not reflect yet.
	presses  map[*press]bool
	stopping bool
}

// press is one press, and whether a list begun now would reflect it.
type press struct {
	inbox.Press
	settled bool
}

// New returns the server for in, which answers only the requests access allows,
// as crook version on the machine id names, which keeps its peers in peers. It
// refuses an access with a part missing. Run runs pusher, browsers, relay and
// helper, the operator's assistant, too, and has
// each report that read gives of whether someone is at the machine published to
// the phones and shared with the peers, unless read is nil.
func New(in *inbox.Inbox, access config.Server, id *identity.Identity, peers *peer.Store, pusher *push.Pusher, browsers *webpush.Pusher, read presence.Reader, relay *peer.Relay, helper *assistant.Autopilot, version string, now func() time.Time, log *slog.Logger) (*Server, error) {
	if access.Login == "" || access.Host == "" {
		return nil, errors.New("no operator's Tailscale login and machine name are recorded; run crook setup --phone")
	}
	return &Server{
		inbox: in, access: access, identity: id, peers: peers, pusher: pusher, browsers: browsers, presence: read, relay: relay, assistant: helper, version: version, now: now, log: log,
		wake:     make(chan struct{}, 1),
		read:     make(chan struct{}, 1),
		readings: map[inbox.SubjectRef]inbox.Reading{},
		listErr:  errors.New("the first list is not ready yet"),
		presses:  map[*press]bool{},
	}, nil
}

// ServerName is the Server header of a server of crook version, by which
// `crook status` tells one left running from before an upgrade.
func ServerName(version string) string { return "crook/" + version }

// Listen opens port on the loopback address, which only this machine, and so
// Tailscale Serve, can reach.
func Listen(port int) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)))
}

// Run serves on l until ctx ends, then takes no new press and returns once the
// running ones have finished and been answered.
func (s *Server) Run(ctx context.Context, l net.Listener) error {
	work, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() { s.keepList(work) })
	wg.Go(func() { s.keepFacts(work) })
	wg.Go(func() { s.follow(work, "crook's store", s.inbox.Store.Watch, nil) })
	for _, g := range s.inbox.Integrations {
		wg.Go(func() { s.followIntegration(work, g) })
	}
	wg.Go(func() { s.watchEnds(work) })
	wg.Go(func() { s.pusher.Run(work) })
	wg.Go(func() { s.browsers.Run(work) })
	wg.Go(func() { s.relay.Run(work) })
	wg.Go(func() { s.assistant.Run(work) })
	if s.presence != nil {
		wg.Go(func() { presence.Watch(work, s.presence, s.present, s.log) })
	}

	srv := &http.Server{Handler: s, ReadTimeout: readTimeout, ErrorLog: slog.NewLogLogger(s.log.Handler(), slog.LevelInfo)}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(l) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
	return srv.Shutdown(context.WithoutCancel(ctx))
}

// keepList recomputes the list at start, at each wake, and soon after a
// recompute that failed, until ctx ends. A wake during a recompute causes one
// more after it.
func (s *Server) keepList(ctx context.Context) {
	for {
		var retry <-chan time.Time
		if !s.recompute(ctx) {
			retry = time.After(retryDelay)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-retry:
		}
	}
}

// present has the phones told r, and the peers sent it.
func (s *Server) present(r presence.Report) {
	e := r.Entry()
	s.pusher.Present(e)
	s.browsers.Present(e)
	s.relay.Share(e)
}

// changed asks for a recompute.
func (s *Server) changed() { wake(s.wake) }

func wake(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// keepFacts reads what is due whenever something is, apart from the list, until
// ctx ends. What becomes due during a reading is read after it, also when that
// reading covers it.
func (s *Server) keepFacts(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.read:
		}
		s.mu.Lock()
		var due []inbox.SubjectRef
		for ref, is := range s.subjects {
			if is {
				due = append(due, ref)
				s.subjects[ref] = false
			}
		}
		s.mu.Unlock()
		if len(due) == 0 {
			continue
		}
		got := s.inbox.Read(ctx, due)
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		for ref, r := range got {
			if _, listed := s.subjects[ref]; listed {
				s.readings[ref] = r
			}
		}
		s.publish(s.stamp())
		s.mu.Unlock()
	}
}

// readAgain has the subjects that which picks read again.
func (s *Server) readAgain(which func(inbox.SubjectRef) bool) {
	s.mu.Lock()
	for ref := range s.subjects {
		if which(ref) {
			s.subjects[ref] = true
		}
	}
	s.mu.Unlock()
	wake(s.read)
}

// merges returns the URLs of the pull requests that card itemID asks to merge.
func (s *Server) merges(itemID string) map[string]bool {
	urls := map[string]bool{}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ref := range s.subjects {
		if ref.ItemID == itemID && ref.Merge {
			urls[ref.URL] = true
		}
	}
	return urls
}

// list takes items as the cards, and has what is new about them read. What was
// read of the others stays. The caller holds mu.
func (s *Server) list(items []inbox.Item) {
	s.items = items
	before := s.subjects
	s.subjects = map[inbox.SubjectRef]bool{}
	for _, ref := range inbox.Subjects(items) {
		due, listed := before[ref]
		s.subjects[ref] = due || !listed
	}
	maps.DeleteFunc(s.readings, func(ref inbox.SubjectRef, _ inbox.Reading) bool {
		_, listed := s.subjects[ref]
		return !listed
	})
	wake(s.read)
}

// followIntegration follows g while it is on this machine. Where it is not, an
// agent that reports from it says that it came, and it is not tried before.
func (s *Server) followIntegration(ctx context.Context, g integration.Integration) {
	absent := func(err error) bool { return s.inbox.Absent(g, err) }
	for ctx.Err() == nil {
		s.follow(ctx, g.Title(), g.Watch, absent)
		for absent(integration.ErrNotInstalled) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(retryDelay):
			}
		}
	}
}

// follow asks for a recompute at every change that watch reports of what,
// starting it again whenever it ends, until ctx ends or watch ended with an
// error that over, unless it is nil, says is final.
func (s *Server) follow(ctx context.Context, what string, watch func(context.Context, func()) error, over func(error) bool) {
	last := ""
	for {
		err := watch(ctx, s.changed)
		if ctx.Err() != nil {
			return
		}
		if over != nil && over(err) {
			s.log.Info("not here, so not followed", "what", what)
			return
		}
		if why := fmt.Sprint(err); why != last {
			s.log.Info("the changes ended; following them again", "of", what, "error", why)
			last = why
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
	}
}

// watchEnds asks for a recompute when an agent ended that nothing reports the
// end of, and when a card has waited its time for the assistant, and has each decision expire once its time is up, until ctx ends.
func (s *Server) watchEnds(ctx context.Context) {
	tick := time.NewTicker(endedPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.mu.Lock()
		unreadable, shown, waiting := s.listing.Unreadable, s.listing.NextShown(), s.listing.Waiting
		s.mu.Unlock()
		s.free(ctx, waiting)
		// One that expires changes the store, which is followed. What can't be
		// read is in the list's Unread.
		_, _, _ = s.inbox.Store.OpenDecisions(s.now())
		// By the wall clock, which goes on while the machine sleeps.
		if s.inbox.Ended(unreadable) || !shown.IsZero() && !s.now().Before(shown) {
			s.changed()
		}
	}
}

// free has the cards in waiting shown when the assistant answers nothing here, so
// that none waits for it. It looks at that anew each time, whatever the reason,
// and apart from the assistant's own work, which can take minutes.
func (s *Server) free(ctx context.Context, waiting []inbox.Item) {
	if len(waiting) == 0 || s.assistant.Stopped() == nil {
		return
	}
	for _, it := range waiting {
		if _, err := s.inbox.EndWait(ctx, it, nil); err != nil {
			s.log.Warn("could not show a card that waits for the assistant; it shows once its time is up", "card", it.ID, "error", err)
		}
	}
}

// recompute lists the cards again, and reports whether it could read every
// agent.
func (s *Server) recompute(ctx context.Context) bool {
	s.mu.Lock()
	var reflected []*press
	for p := range s.presses {
		if p.settled {
			reflected = append(reflected, p)
		}
	}
	// Before the agents are read, so that a later change has a later time.
	time := s.stamp()
	s.mu.Unlock()
	start := s.now()

	l, err := s.inbox.Items(ctx)
	if ctx.Err() != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil && (s.listErr == nil || s.listErr.Error() != err.Error()) {
		s.log.Warn("could not list the cards", "error", err)
	}
	s.listErr = err
	if err != nil {
		return false
	}
	// While something stays unreadable, the list is made again every
	// retryDelay; it is logged once.
	for _, u := range l.Unread {
		if !slices.ContainsFunc(s.listing.Unread, func(was integration.Unread) bool { return was.Integration == u.Integration && was.Address == u.Address }) {
			s.log.Info("could not read an agent", "error", u)
		}
	}
	for _, u := range l.Unreadable {
		if !slices.Contains(s.listing.Unreadable, u) {
			s.log.Warn("could not read an integration", "integration", u.Integration, "error", u.Error)
		}
	}
	items := keepUnread(s.items, l)
	s.logRefused(items)
	s.log.Debug("listed the cards", "cards", len(items), "unread", len(l.Unread), "took", s.now().Sub(start))
	s.time, s.listing = time, l
	s.list(items)
	s.publish(time)
	for _, p := range reflected {
		delete(s.presses, p)
	}
	return l.Whole()
}

// logRefused logs each agent's refused report once, while its error stays the
// same. The caller holds mu.
func (s *Server) logRefused(items []inbox.Item) {
	refused := map[string]string{}
	for _, it := range items {
		if it.Report == nil || it.Report.Error == "" {
			continue
		}
		agent, why := it.Agent.Name, it.Report.Error
		refused[agent] = why
		if s.refused[agent] != why {
			s.log.Warn("refused an agent's report", "agent", agent, "address", it.Agent.Address, "error", why, "report", it.Report.Raw)
		}
	}
	s.refused = refused
}

// keepUnread returns l's items with the last card kept of each agent that could
// not be read: one whose place is unread, and a blocked one whose screen could
// not be read and whose last card was a blocked one. A blocked agent with no
// such card keeps its unread card, so that it is not missed.
func keepUnread(last []inbox.Item, l inbox.Listing) []inbox.Item {
	lastOf := map[string]inbox.Item{}
	for _, it := range last {
		// A decision is no agent, and leaves the list only once it is settled.
		if !inbox.IsDecision(it) {
			lastOf[it.Agent.Name] = it
		}
	}
	for _, it := range l.Waiting {
		delete(lastOf, it.Agent.Name)
	}
	out := []inbox.Item{}
	for _, it := range l.Items {
		if was, ok := lastOf[it.Agent.Name]; it.Unread && ok && inbox.IsBlocked(was) {
			it = was
		}
		delete(lastOf, it.Agent.Name)
		out = append(out, it)
	}
	for _, u := range l.Unread {
		for name, was := range lastOf {
			// A card made while its integration could not be read names no place.
			if was.Agent.Integration == u.Integration && (was.Agent.Address == u.Address || was.Agent.Address == "") {
				out = append(out, was)
				delete(lastOf, name)
			}
		}
	}
	return out
}

// stamp returns the time now in Unix milliseconds, later than every time it
// returned before. The caller holds mu.
func (s *Server) stamp() int64 {
	s.stamped = max(s.now().UnixMilli(), s.stamped+1)
	return s.stamped
}

// publish has the pusher publish the cards, with their facts, as of time. The
// caller holds mu.
func (s *Server) publish(time int64) {
	if s.listErr == nil {
		c := push.Cards{
			Items: inbox.WithReadings(s.items, s.readings), Whole: s.listing.Whole(),
			MayBe: func(it inbox.Item) bool { return s.inbox.MayBe(it, s.listing.Unreadable) },
		}
		s.pusher.Listed(c, time)
		s.browsers.Listed(c)
	}
}

// ServeHTTP answers a request from the operator's own app or browser, the steps
// of another machine's introduction, and a peer's presence report, and refuses
// any other.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Server", ServerName(s.version))
	// Another machine has neither the operator's login nor this machine's
	// name: the invite's secret, and the signatures of what the others send,
	// authorize it.
	if r.Method == http.MethodPost {
		switch r.URL.Path {
		case peer.IntroducePath:
			s.introduce(w, r)
			return
		case peer.ConfirmPath:
			s.confirm(w, r)
			return
		case peer.PresencePath:
			s.peerPresence(w, r)
			return
		case peer.AssistantPath:
			s.peerAssistant(w, r)
			return
		}
	}
	from, err := s.allowed(r)
	if err != nil {
		s.log.Info("refused a request", "method", r.Method, "path", r.URL.Path, "error", err)
		fail(w, http.StatusForbidden, err)
		return
	}
	s.log.Debug("request", "method", r.Method, "path", r.URL.Path)
	if !strings.HasPrefix(r.URL.Path, apiPrefix) {
		s.page(w, r)
		return
	}
	if from != "" {
		s.grant(w, r)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /v3/cards":
		// The answer is what is known now. The client's next request has what
		// this one had read.
		if r.URL.Query().Has(FreshParam) {
			s.readAgain(func(inbox.SubjectRef) bool { return true })
		}
		s.cards(w)
	case "POST /v3/act":
		s.act(w, r)
	case "POST /v3/react":
		s.react(w, r)
	case "POST /v3/register":
		s.register(w, r)
	case "POST /v3/unregister":
		s.unregister(w, r)
	case "GET /v3/machines":
		s.machines(w)
	case "GET /v3/assistant":
		s.assistantState(w)
	case "POST /v3/assistant":
		s.setAssistant(w, r)
	case "POST /v3/web/register":
		s.webRegister(w, r, from)
	case "POST /v3/web/unregister":
		s.webUnregister(w, r)
	default:
		fail(w, http.StatusNotFound, fmt.Errorf("no request %s %s", r.Method, r.URL.Path))
	}
}

func (s *Server) cards(w http.ResponseWriter) {
	s.mu.Lock()
	list := inbox.ItemList{ProtocolVersion: inbox.ProtocolVersion, CrookVersion: s.version, Items: inbox.WithReadings(s.items, s.readings), Pressed: s.pressed(), ObservedAtMs: s.time, Unreadable: s.listing.Unreadable, Reactions: inbox.Reactions}
	err := s.listErr
	s.mu.Unlock()
	if err != nil {
		fail(w, http.StatusServiceUnavailable, err)
		return
	}
	answer(w, http.StatusOK, list)
}

// pressed returns the ids of the cards with a press the list does not reflect
// yet, also one the list no longer has. The caller holds mu.
func (s *Server) pressed() []string {
	ids := map[string]bool{}
	for p := range s.presses {
		ids[p.ItemID] = true
	}
	return slices.Sorted(maps.Keys(ids))
}

func (s *Server) act(w http.ResponseWriter, r *http.Request) {
	var req inbox.ActRequest
	var p inbox.Press
	err := readBody(w, r, &req)
	if err == nil {
		p, err = req.Press()
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	pr := &press{Press: p}
	if !s.begin(pr) {
		fail(w, http.StatusServiceUnavailable, errors.New("the server is stopping; nothing was pressed"))
		return
	}
	defer s.end(pr)
	// A phone that loses signal must not stop a press halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), pressTimeout)
	defer cancel()
	// Read before the press, which can take the card off the list.
	merges := s.merges(p.ItemID)
	start := s.now()
	res := s.inbox.Act(ctx, p)
	// Without what the operator typed, which is theirs.
	s.log.Info("press", "card", p.ItemID, "action", p.ActionID, "ask", p.Ask, "result", res.Result, "message", res.Message, "took", s.now().Sub(start))
	if p.Merges() {
		s.readAgain(func(ref inbox.SubjectRef) bool { return merges[ref.URL] })
	}
	status := http.StatusOK
	if res.Result == inbox.ResultError {
		status = http.StatusInternalServerError
	}
	answer(w, status, res)
}

// begin records that p is running, unless the server is stopping.
func (s *Server) begin(p *press) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return false
	}
	s.presses[p] = true
	return true
}

// end settles p, which has ended, once a list can reflect it: at once, or
// after turnDelay when its agent has yet to start a turn.
func (s *Server) end(p *press) {
	if p.StartsTurn() {
		time.AfterFunc(turnDelay, func() { s.settle(p) })
		return
	}
	s.settle(p)
}

func (s *Server) settle(p *press) {
	s.mu.Lock()
	p.settled = true
	s.mu.Unlock()
	s.changed()
}

// react keeps a reaction to a card, which changes no card, so no list waits on
// it.
func (s *Server) react(w http.ResponseWriter, r *http.Request) {
	var req inbox.ReactRequest
	var e store.Event
	err := readBody(w, r, &req)
	if err == nil {
		e, err = req.Event(s.now())
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	err = s.inbox.Store.Append(e)
	s.log.Info("reaction", "card", req.Item, "reaction", req.Reaction, "on", req.On, "error", err)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	answer(w, http.StatusOK, ok())
}

// assistantState answers with the assistant's setting and what it did.
func (s *Server) assistantState(w http.ResponseWriter) {
	st, err := s.assistant.State()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	answer(w, http.StatusOK, st)
}

// setAssistant changes the assistant's setting as asked, and answers as
// assistantState does.
func (s *Server) setAssistant(w http.ResponseWriter, r *http.Request) {
	var req inbox.AssistantRequest
	if err := readBody(w, r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	setting, err := s.assistant.Setting.Change(req, s.now())
	switch {
	case errors.Is(err, assistant.ErrInvalid):
		fail(w, http.StatusBadRequest, err)
		return
	case err != nil:
		s.log.Warn("could not save the assistant's setting", "error", err)
		fail(w, http.StatusInternalServerError, err)
		return
	}
	s.log.Info("the assistant was set", "on", setting.On, "mergeRepos", setting.MergeRepos)
	s.assistantState(w)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req inbox.RegisterRequest
	err := readBody(w, r, &req)
	if err == nil {
		err = push.Check(req)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if err := s.pusher.Register(req); err != nil {
		s.failedSave(w, "phones", err)
		return
	}
	answer(w, http.StatusOK, inbox.RegisterResult{ActResult: ok(), ID: s.identity.ID, PublicKey: s.identity.PublicKey})
}

func (s *Server) unregister(w http.ResponseWriter, r *http.Request) {
	var req inbox.UnregisterRequest
	if err := readBody(w, r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if err := s.pusher.Unregister(req.Phone); err != nil {
		s.failedSave(w, "phones", err)
		return
	}
	answer(w, http.StatusOK, ok())
}

// introduce binds this machine's open invite to another machine that
// introduces itself with its secret, and answers with this machine's
// identity. It keeps nothing as a peer: confirm does.
func (s *Server) introduce(w http.ResponseWriter, r *http.Request) {
	var req inbox.PeerIntroduceRequest
	if err := readBody(w, r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if req.ID == s.identity.ID {
		fail(w, http.StatusBadRequest, errors.New("a machine can't be its own peer"))
		return
	}
	address, err := s.peers.Introduce(req.Secret, req.PeerIdentity, s.now())
	if s.handshakeFailed(w, "introduction", err) {
		return
	}
	s.log.Info("a machine introduced itself", "peer", req.ID, "address", req.Address)
	answer(w, http.StatusOK, inbox.PeerIntroduceResult{ActResult: ok(), PeerIdentity: inbox.PeerIdentity{ID: s.identity.ID, PublicKey: s.identity.PublicKey, Address: address}})
}

// confirm keeps the machine this machine's open invite is bound to as a peer,
// when it confirms with the invite's secret and its key's signature.
func (s *Server) confirm(w http.ResponseWriter, r *http.Request) {
	var req inbox.PeerConfirmRequest
	if err := readBody(w, r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	err := s.peers.Confirm(req.Secret, req.ID, req.Signature, s.identity.ID, s.now())
	if s.handshakeFailed(w, "confirm", err) {
		return
	}
	s.log.Info("kept a peer", "peer", req.ID)
	answer(w, http.StatusOK, ok())
}

// peerPresence keeps a peer's presence report, when it is signed with that
// peer's key and newer than the one held from it. One that is not newer is
// answered ok too.
func (s *Server) peerPresence(w http.ResponseWriter, r *http.Request) {
	var req inbox.PeerPresenceRequest
	if err := readBody(w, r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if !s.peerFailed(w, "presence", req.From, s.relay.Receive(req)) {
		answer(w, http.StatusOK, ok())
	}
}

// peerAssistant takes what is newer in a peer's setting of the assistant, when
// it is signed with that peer's key, and answers with this machine's.
func (s *Server) peerAssistant(w http.ResponseWriter, r *http.Request) {
	var req inbox.PeerAssistantRequest
	if err := readBody(w, r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	theirs, err := s.relay.Setting(req)
	if s.peerFailed(w, "assistant's setting", req.From, err) {
		return
	}
	setting, err := s.assistant.Sharing.Receive(theirs)
	var res inbox.PeerAssistantResult
	if err == nil {
		res, err = s.relay.AnswerSetting(req.Nonce, setting)
	}
	switch {
	case errors.Is(err, assistant.ErrInvalid):
		fail(w, http.StatusBadRequest, err)
	case err != nil:
		fail(w, http.StatusInternalServerError, err)
	default:
		res.ActResult = ok()
		answer(w, http.StatusOK, res)
	}
}

// peerFailed answers a request signed by the peer from that err refused or
// failed, and reports whether it did.
func (s *Server) peerFailed(w http.ResponseWriter, what, from string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, peer.ErrUnknownPeer), errors.Is(err, peer.ErrBadSignature):
		s.log.Info("refused a peer's "+what, "peer", from, "error", err)
		fail(w, http.StatusForbidden, err)
	case errors.Is(err, peer.ErrInvalid):
		fail(w, http.StatusBadRequest, err)
	default:
		s.log.Warn("could not read this machine's peers", "error", err)
		fail(w, http.StatusInternalServerError, err)
	}
	return true
}

// handshakeFailed answers a step of the handshake that err refused or failed,
// and reports whether it did.
func (s *Server) handshakeFailed(w http.ResponseWriter, step string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, peer.ErrNoInvite), errors.Is(err, peer.ErrExpired), errors.Is(err, peer.ErrWrongSecret),
		errors.Is(err, peer.ErrTaken), errors.Is(err, peer.ErrSignature), errors.Is(err, peer.ErrRemoved):
		s.log.Info("refused a peer's "+step, "error", err)
		fail(w, http.StatusForbidden, err)
	case errors.Is(err, peer.ErrInvalid):
		s.log.Info("refused a peer's "+step, "error", err)
		fail(w, http.StatusBadRequest, err)
	default:
		s.log.Warn("could not save a peer's "+step, "error", err)
		fail(w, http.StatusInternalServerError, err)
	}
	return true
}

// failedSave answers a request whose change to the file of what registered
// could not be saved.
func (s *Server) failedSave(w http.ResponseWriter, registered string, err error) {
	s.log.Warn("could not save what registered", "file", registered, "error", err)
	fail(w, http.StatusInternalServerError, err)
}

func ok() inbox.ActResult {
	return inbox.ActResult{ProtocolVersion: inbox.ProtocolVersion, Result: inbox.ResultOK}
}

// readBody reads r's body, one JSON value, into v.
func readBody(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("the request is not valid: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("the request is not valid: more than one JSON value")
	}
	return nil
}

// fail answers a request that was refused or failed, in the one form every
// failure has.
func fail(w http.ResponseWriter, status int, err error) {
	answer(w, status, inbox.Failed(err))
}

// answer ignores a write error: the client is gone, and what it asked for is
// done.
func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = inbox.WriteJSON(w, v)
}
