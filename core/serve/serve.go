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

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/config"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
)

// Port is the localhost port the server listens on. install-inbox.sh
// publishes it.
const Port = 8737

// The request headers the server checks. Tailscale Serve sets LoginHeader
// and strips any copy the caller sent.
const (
	LoginHeader  = "Tailscale-User-Login"
	ClientHeader = "Dnbg-Inbox-Client"
)

// FreshParam is the query parameter of a request for the cards that has their
// facts read again.
const FreshParam = "fresh"

const (
	// listTimeout bounds one recompute, so that a Herdr that hangs fails the
	// list instead of leaving an old one served as current.
	listTimeout = 30 * time.Second
	// turnDelay is how long an agent may take to start its turn after a press
	// that types into its terminal.
	turnDelay = time.Second
	// retryDelay is the wait before following Herdr's events again, or listing
	// the cards again after a failure.
	retryDelay = 5 * time.Second
	// pressTimeout ends a press that hangs. It is far longer than a merge
	// takes, and shorter than the time install-inbox.sh has launchd allow a
	// stopping server, so that its client still gets an answer.
	pressTimeout = 4 * time.Minute
	// readTimeout bounds how long a client may take to send a request.
	readTimeout = 10 * time.Second
	// maxBody bounds a press's JSON body.
	maxBody = 256 << 10
)

// Server keeps the list of cards up to date and answers requests from it.
type Server struct {
	inbox  *inbox.Inbox
	events herdr.Streamer
	access config.Server
	log    *slog.Logger

	// wake holds at most one pending recompute, and read at most one pending
	// reading of the subjects in due.
	wake, read chan struct{}

	mu sync.Mutex
	// items are the cards as last listed, without facts.
	items   []inbox.Item
	listErr error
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

// New returns the server for in, which follows events and answers only the
// requests access allows. It refuses an access with a part missing.
func New(in *inbox.Inbox, events herdr.Streamer, access config.Server, log *slog.Logger) (*Server, error) {
	if access.Login == "" || access.Host == "" {
		return nil, errors.New("no operator's Tailscale login and machine name are recorded; run dnbg-inbox/install-inbox.sh --serve")
	}
	return &Server{
		inbox: in, events: events, access: access, log: log,
		wake:     make(chan struct{}, 1),
		read:     make(chan struct{}, 1),
		readings: map[inbox.SubjectRef]inbox.Reading{},
		listErr:  errors.New("the first list is not ready yet"),
		presses:  map[*press]bool{},
	}, nil
}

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
	wg.Go(func() { s.follow(work) })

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

// readMergeAgain has every card about a pull request that card itemID asks to
// merge read again.
func (s *Server) readMergeAgain(itemID string) {
	urls := map[string]bool{}
	s.mu.Lock()
	for ref := range s.subjects {
		if ref.ItemID == itemID && ref.Merge {
			urls[ref.URL] = true
		}
	}
	s.mu.Unlock()
	s.readAgain(func(ref inbox.SubjectRef) bool { return urls[ref.URL] })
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

// follow asks for a recompute at every change Herdr reports, starting its
// event stream again whenever it ends, until ctx ends.
func (s *Server) follow(ctx context.Context) {
	last := ""
	for {
		err := herdr.Watch(ctx, s.events, s.changed)
		if ctx.Err() != nil {
			return
		}
		if why := fmt.Sprint(err); why != last {
			s.log.Info("Herdr's event stream ended; starting it again", "error", why)
			last = why
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
	}
}

// recompute lists the cards again, and reports whether it could.
func (s *Server) recompute(ctx context.Context) bool {
	s.mu.Lock()
	var reflected []*press
	for p := range s.presses {
		if p.settled {
			reflected = append(reflected, p)
		}
	}
	s.mu.Unlock()

	list, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	items, skipped, err := s.inbox.Items(list)
	// Out of time, Items skips the terminals it did not reach.
	if err == nil {
		err = list.Err()
	}
	if ctx.Err() != nil {
		return false
	}
	for _, e := range skipped {
		s.log.Info("skipped a terminal", "error", e)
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
	s.list(items)
	for _, p := range reflected {
		delete(s.presses, p)
	}
	return true
}

// ServeHTTP answers a request from the operator's own app, and refuses any
// other.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := s.allowed(r); err != nil {
		fail(w, http.StatusForbidden, err)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /v2/cards":
		// The answer is what is known now. The client's next request has what
		// this one had read.
		if r.URL.Query().Has(FreshParam) {
			s.readAgain(func(inbox.SubjectRef) bool { return true })
		}
		s.cards(w)
	case "POST /v2/act":
		s.act(w, r)
	default:
		fail(w, http.StatusNotFound, fmt.Errorf("no request %s %s", r.Method, r.URL.Path))
	}
}

// allowed reports why r may not be answered, if it may not. A web page in the
// operator's browser carries their login too; it cannot add ClientHeader
// without a permission this server never gives, and a page that points its own
// name at this machine has the wrong Host.
func (s *Server) allowed(r *http.Request) error {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	switch {
	case r.Header.Get(LoginHeader) != s.access.Login:
		return errors.New("refused: not the operator's Tailscale login")
	case !strings.EqualFold(host, s.access.Host):
		return errors.New("refused: not this machine's tailnet name")
	case len(r.Header.Values(ClientHeader)) == 0:
		return errors.New("refused: no " + ClientHeader + " header")
	}
	return nil
}

func (s *Server) cards(w http.ResponseWriter) {
	s.mu.Lock()
	list := inbox.ItemList{Version: inbox.ProtocolVersion, Items: inbox.WithReadings(s.items, s.readings), Pressed: s.pressed()}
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
	p, err := readPress(http.MaxBytesReader(w, r.Body, maxBody))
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
	res := s.inbox.Act(ctx, p)
	if p.ActionID == inbox.ActMerge {
		s.readMergeAgain(p.ItemID)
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

func readPress(body io.Reader) (inbox.Press, error) {
	var req inbox.ActRequest
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return inbox.Press{}, fmt.Errorf("the press is not valid: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return inbox.Press{}, errors.New("the press is not valid: more than one JSON value")
	}
	return req.Press()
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
