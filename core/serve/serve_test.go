package serve

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dbaggott/crook/core/assistant"
	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/identity"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/peer"
	"github.com/dbaggott/crook/core/presence"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/push"
	"github.com/dbaggott/crook/core/store"
	"github.com/dbaggott/crook/core/webpush"
)

// fakeHC is agent t1, whose report has two asks, a and b, and agent t2, whose
// report has the asks t2, or one, c, about pull request 5. With screen set, t1 is instead blocked on the picker that
// screen shows. Each `ls` call, so each recompute, is counted, and waits
// for hold when it is set.
type fakeHC struct {
	mu sync.Mutex
	// store holds the agents' records, once a server is made on it, with
	// reported the asks each last reported.
	store    *store.Store
	reported map[string]string
	// ended are the pids of processes that ended.
	ended  map[int]bool
	screen string
	t2     string
	// t1 is the same for t1.
	t1    string
	lists int
	fail  error
	// hold, when set, is received from by each call of the command holding
	// names.
	holding string
	hold    chan struct{}
	ran     []string
	// streams counts the event streams started; lines are what they report.
	streams int
	lines   chan string
}

func newHC() *fakeHC {
	return &fakeHC{reported: map[string]string{}, ended: map[int]bool{}, lines: make(chan string)}
}

// agents are the pids of the agents, by address.
var agents = map[string]int{"t1": 7, "t2": 8}

func nameOf(pid int) store.Agent {
	return store.Agent{Process: process.Process{Pid: pid, Start: "5000"}}
}

func (f *fakeHC) Of(pid int) (process.Process, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return nameOf(pid).Process, pid > 0 && !f.ended[pid]
}

func (f *fakeHC) Runs(p process.Process) bool {
	now, ok := f.Of(p.Pid)
	return ok && now == p
}

func (f *fakeHC) OverShell(int) bool { return false }

func (f *fakeHC) StartedSince(int, time.Time) (bool, error) { return false, nil }

// report has each agent whose asks changed report them.
func (f *fakeHC) report() {
	for address, asks := range map[string]string{
		"t1": cmp.Or(f.t1, `{"kind":"check","text":"A","id":"a"},{"kind":"check","text":"B","id":"b"}`),
		"t2": cmp.Or(f.t2, `{"kind":"check","text":"C","subject":"`+pr5+`","id":"c"}`),
	} {
		if f.store == nil || f.reported[address] == asks {
			continue
		}
		f.reported[address] = asks
		if err := f.store.Update(nameOf(agents[address]), func(r *store.Record, _ bool) error {
			r.Report = `{"version":8,"writer":"w","time":1766246400000,"turn":1,"ended":true,"asks":[` + asks + `]}`
			r.Turn, r.Integration = store.Stopped, "herdr"
			return nil
		}); err != nil {
			panic(err)
		}
	}
}

func (f *fakeHC) Run(ctx context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	if args[0] == "ls" {
		f.lists++
	}
	hold, fail := f.hold, f.fail
	if args[0] != f.holding {
		hold = nil
	}
	f.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if fail != nil {
		return nil, fail
	}
	switch args[0] {
	case "ls":
		return []byte(`{"terminals":[{"address":"t1"},{"address":"t2"}]}`), nil
	case "get":
		if args[3] == "t1" && f.screen != "" {
			return []byte(`{"address":"t1","turn":1,"foreground":{"pid":7},"status":{"app":"claude-code","state":"blocked","kind":"question"}}`), nil
		}
		return json.Marshal(map[string]any{
			"address": args[3], "turn": 1, "foreground": map[string]int{"pid": agents[args[3]]},
			"status": map[string]string{"app": "codex", "state": "idle"},
		})
	case "label":
		f.ran = append(f.ran, "label")
		return []byte(`{}`), nil
	case "read":
		return json.Marshal(map[string]string{"text": f.screen})
	case "send", "keys":
		f.ran = append(f.ran, args[0])
		return []byte(`{}`), nil
	}
	return nil, fmt.Errorf("unexpected %q", args)
}

// Stream reports each of f.lines, and ends when one is empty.
func (f *fakeHC) Stream(ctx context.Context, line func([]byte), _ ...string) error {
	f.mu.Lock()
	f.streams++
	missing := errors.Is(f.fail, exec.ErrNotFound)
	f.mu.Unlock()
	if missing {
		return exec.ErrNotFound
	}
	for {
		select {
		case l := <-f.lines:
			if l == "" {
				return errors.New("the stream ended")
			}
			line([]byte(l))
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (f *fakeHC) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
	f.report()
}

func (f *fakeHC) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lists
}

func (f *fakeHC) effects() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.ran, ",")
}

const (
	login = "me@example.com"
	host  = "mac.example.ts.net"
	card1 = "7-5000:w1:turn"
	card2 = "8-5000:w1:turn"
	pr5   = "https://github.com/o/r/pull/5"
)

func newServer(t *testing.T, hc *fakeHC, providers ...inbox.SubjectProvider) *Server {
	t.Helper()
	s, _ := newServerOn(t, hc, providers...)
	return s
}

// newServerOn is newServer, with the peers it keeps.
func newServerOn(t *testing.T, hc *fakeHC, providers ...inbox.SubjectProvider) (*Server, *peer.Store) {
	t.Helper()
	return newServerWith(t, hc, nil, http.DefaultTransport, providers...)
}

// newServerWith is newServerOn with a server that reads with read whether
// someone is at the machine, and reaches its peers through network.
func newServerWith(t *testing.T, hc *fakeHC, read presence.Reader, network http.RoundTripper, providers ...inbox.SubjectProvider) (*Server, *peer.Store) {
	t.Helper()
	hc.set(func() { hc.store = cmp.Or(hc.store, store.Open(t.TempDir())) })
	in := inbox.New(hc.store, []integration.Integration{integration.NewHerdr(hc)})
	in.Processes = hc
	in.Providers = providers
	log := slog.New(slog.DiscardHandler)
	state := t.TempDir()
	phones, err := push.OpenPhones(filepath.Join(state, "phones.json"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := identity.Open(filepath.Join(state, "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	peers := peer.Open(filepath.Join(state, "peers.json"), filepath.Join(state, "invite.json"))
	signer, err := id.Signer()
	if err != nil {
		t.Fatal(err)
	}
	relay := peer.NewRelay(peers, id.ID, signer, &http.Client{Transport: network}, 443, log)
	browsers, err := webpush.Open(filepath.Join(state, "browsers.json"), host, &http.Client{Transport: network}, relay.Held, peers.Has, time.Now, log)
	if err != nil {
		t.Fatal(err)
	}
	setting := assistant.File(filepath.Join(state, "assistant.json"))
	helper := &assistant.Autopilot{
		Inbox: in, Setting: setting, Sharing: assistant.NewSharing(setting, relay, time.Now, log), Now: time.Now, Log: log,
		Judge: assistant.Command(func() ([]string, error) { return nil, errors.New("no judge here") }),
	}
	s, err := New(in, config.Server{Login: login, Host: host}, id, peers, push.NewPusher(phones, nil, host, relay.Held, log), browsers, read, relay, helper, testVersion, time.Now, log)
	if err != nil {
		t.Fatal(err)
	}
	return s, peers
}

// start runs s's list and what it follows but the store, whose watch no bubble
// can wait for, without a listener, until the test's bubble ends, and waits for
// the first list.
func start(t *testing.T, s *Server) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { s.keepList(ctx) })
	wg.Go(func() { s.keepFacts(ctx) })
	for _, g := range s.inbox.Integrations {
		wg.Go(func() { s.followIntegration(ctx, g) })
	}
	wg.Go(func() { s.watchEnds(ctx) })
	t.Cleanup(func() { cancel(); wg.Wait() })
	synctest.Wait()
}

func request(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host + ":8738"
	r.Header.Set(LoginHeader, login)
	r.Header.Set(ClientHeader, "")
	return r
}

func do(s *Server, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func pressBody(item, action string) string {
	return fmt.Sprintf(`{"item":%q,"action":%q,"answers":[{"ask":"a","text":"hi"}]}`, item, action)
}

func askPressBody(item, ask, action string) string {
	return fmt.Sprintf(`{"item":%q,"ask":%q,"action":%q}`, item, ask, action)
}

// testVersion is the crook version the test servers run as.
const testVersion = "9.8.7"

func cards(t *testing.T, s *Server) (ids, pressed []string) {
	t.Helper()
	w := do(s, request("GET", "/v3/cards", ""))
	var l inbox.ItemList
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || w.Code != http.StatusOK {
		t.Fatalf("cards: %d %s (%v)", w.Code, w.Body, err)
	}
	if l.ProtocolVersion != inbox.ProtocolVersion || l.CrookVersion != testVersion {
		t.Errorf("cards: protocol version %d, crook version %q", l.ProtocolVersion, l.CrookVersion)
	}
	for _, it := range l.Items {
		ids = append(ids, it.ID)
	}
	return ids, l.Pressed
}

// option returns the ask and the action id of card 1's button labelled label.
func option(t *testing.T, s *Server, label string) (card, ask, action string) {
	t.Helper()
	var l inbox.ItemList
	if err := json.Unmarshal(do(s, request("GET", "/v3/cards", "")).Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	for _, a := range l.Items[0].Asks[0].Actions {
		if a.Label == label {
			return l.Items[0].ID, l.Items[0].Asks[0].Key, a.ID
		}
	}
	t.Fatalf("no button %q", label)
	return "", "", ""
}

func wantCards(t *testing.T, s *Server, ids, pressed []string) {
	t.Helper()
	if gotIDs, gotPressed := cards(t, s); !reflect.DeepEqual(gotIDs, ids) || !reflect.DeepEqual(gotPressed, pressed) {
		t.Errorf("cards = %q, pressed %q; want %q, pressed %q", gotIDs, gotPressed, ids, pressed)
	}
}

// wantFailure checks that w is an HTTP error in the act-result form.
func wantFailure(t *testing.T, w *httptest.ResponseRecorder, code int, has string) {
	t.Helper()
	var res inbox.ActResult
	dec := json.NewDecoder(w.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&res); err != nil || w.Code != code || res.ProtocolVersion != inbox.ProtocolVersion || res.Result != inbox.ResultError || !strings.Contains(res.Message, has) {
		t.Errorf("answered %d %+v (%v), want %d with an error naming %q", w.Code, res, err, code, has)
	}
}

func event(kind string) string { return eventOn("t1", kind, `{}`) }

func eventOn(terminal, kind, data string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","method":"event","params":{"data":%s,"seq":1,"terminal":%q,"type":%q}}`, data, terminal, kind)
}

func statusEvent(state, msg string) string {
	return eventOn("t1", "status", fmt.Sprintf(`{"records":{},"status":{"app":"codex","state":%q,"msg":%q}}`, state, msg))
}

func TestRecomputesOnHerdrsChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		start(t, newServer(t, hc))
		for _, c := range []struct {
			line string
			want int
		}{
			{`{"channel":null,"seq":1,"terminals":[]}`, 1},
			{statusEvent("working", "Reading"), 1},
			{statusEvent("working", "Writing"), 0},
			{statusEvent("blocked", "Pick one"), 1},
			{statusEvent("blocked", "Pick another"), 1},
			{statusEvent("blocked", "Pick another"), 0},
			{eventOn("t1", "status", `{"records":{},"status":null}`), 1},
			{eventOn("other/t1", "labels", `{}`), 0},
			{event("turn"), 1},
			{event("labels"), 1},
			{event("finished"), 1},
			{event("size"), 0},
			{`{"jsonrpc":"2.0","method":"heartbeat","params":{"seq":1}}`, 0},
		} {
			before := hc.count()
			hc.lines <- c.line
			synctest.Wait()
			if got := hc.count() - before; got != c.want {
				t.Errorf("%s caused %d recomputes, want %d", c.line, got, c.want)
			}
		}
	})
}

func TestACardThatWaitedItsTimeIsShownWithNothingToSaySo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		s := newServer(t, hc)
		hc.report()
		if err := hc.store.Update(nameOf(agents["t1"]), func(r *store.Record, _ bool) error {
			r.WaitsUntilMs = time.Now().Add(time.Minute).UnixMilli()
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		start(t, s)
		shown := func(want int) {
			t.Helper()
			if ids, _ := cards(t, s); len(ids) != want {
				t.Errorf("%d cards show, want %d: %q", len(ids), want, ids)
			}
		}
		shown(1)
		time.Sleep(time.Minute - endedPoll)
		synctest.Wait()
		shown(1)
		time.Sleep(2 * endedPoll)
		synctest.Wait()
		shown(2)
	})
}

func TestChangesDuringARecomputeCauseOneMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		start(t, newServer(t, hc))
		hold := make(chan struct{})
		hc.set(func() { hc.holding, hc.hold = "ls", hold })
		for range 4 {
			hc.lines <- event("labels")
			synctest.Wait()
		}
		if got := hc.count(); got != 2 {
			t.Errorf("%d recomputes while one runs, want it alone after the first", got)
		}
		close(hold)
		synctest.Wait()
		if got := hc.count(); got != 3 {
			t.Errorf("%d recomputes after the burst, want 3", got)
		}
	})
}

func TestRestartsAnEndedStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		start(t, newServer(t, hc))
		hc.lines <- ""
		time.Sleep(retryDelay)
		before := hc.count()
		hc.lines <- event("labels")
		synctest.Wait()
		if hc.streams != 2 || hc.count() != before+1 {
			t.Errorf("%d streams, %d recomputes on the second, want 2 and 1", hc.streams, hc.count()-before)
		}
	})
}

// A machine without Herdr has nothing to follow there, until an agent reports
// from it.
func TestAHerdrThatIsNotHereIsFollowedOnceAnAgentIsInIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		hc.fail = exec.ErrNotFound
		s := newServer(t, hc)
		// The fake's own agents were seen in Herdr.
		if err := s.inbox.Store.Prune(func(store.Agent) bool { return true }); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go s.followIntegration(ctx, s.inbox.Integrations[0])
		streams := func() int {
			time.Sleep(10 * retryDelay)
			synctest.Wait()
			hc.mu.Lock()
			defer hc.mu.Unlock()
			return hc.streams
		}
		if n := streams(); n != 1 {
			t.Errorf("tried %d times, want once", n)
		}
		hc.set(func() { hc.fail = nil })
		if err := s.inbox.Store.Update(nameOf(7), func(r *store.Record, _ bool) error { r.Integration = "herdr"; return nil }); err != nil {
			t.Fatal(err)
		}
		if n := streams(); n != 2 {
			t.Errorf("%d streams once an agent was in it, want 2", n)
		}
	})
}

// fakePRs claims pr5, and reads its facts as the number of times it was asked
// for them. Each read waits for hold when it is set. As a Merger it
// composes nothing, and answers a merge with merge once during, if set, has run.
type fakePRs struct {
	merge  inbox.MergeResult
	during func()
	mu     sync.Mutex
	reads  int
	hold   chan struct{}
}

func (p *fakePRs) Merged(context.Context, string) (string, time.Time, error) {
	return "", time.Time{}, nil
}

func (p *fakePRs) Claim(url string) (string, []inbox.Action, bool) {
	return inbox.SubjectGitHubPR, nil, url == pr5
}

func (p *fakePRs) Facts(ctx context.Context, _ string) []inbox.Fact {
	p.mu.Lock()
	p.reads++
	n, hold := p.reads, p.hold
	p.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
		}
	}
	return []inbox.Fact{{Name: "read", Value: fmt.Sprint(n)}}
}

func (*fakePRs) Compose(context.Context, string, inbox.MergePin) (inbox.MergeCommand, error) {
	return inbox.MergeCommand{Form: inbox.FormNone, Reason: "head-moved"}, nil
}
func (p *fakePRs) Merge(context.Context, string, inbox.MergePin, *inbox.Standing) (inbox.MergeResult, error) {
	if p.during != nil {
		p.during()
	}
	return p.merge, nil
}

// facts asks for the cards with query and returns the facts on the last card's
// first ask.
func facts(t *testing.T, s *Server, query string) string {
	t.Helper()
	w := do(s, request("GET", "/v3/cards"+query, ""))
	var l inbox.ItemList
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || w.Code != http.StatusOK || len(l.Items) == 0 {
		t.Fatalf("cards: %d %s (%v)", w.Code, w.Body, err)
	}
	var out []string
	for _, f := range l.Items[len(l.Items)-1].Asks[0].Subject.Facts {
		out = append(out, f.Name+"="+f.Value)
	}
	return strings.Join(out, " ")
}

func wantFacts(t *testing.T, s *Server, when, want string) {
	t.Helper()
	if got := facts(t, s, ""); got != want {
		t.Errorf("%s: facts = %q, want %q", when, got, want)
	}
}

func TestFactsAreReadOnlyWhenACardAppearsOrTheAppAsks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc, prs := newHC(), &fakePRs{}
		s := newServer(t, hc, prs)
		start(t, s)
		wantFacts(t, s, "a card appears", "read=1")

		time.Sleep(time.Hour)
		hc.lines <- event("labels")
		synctest.Wait()
		if got := hc.count(); got != 2 {
			t.Errorf("%d recomputes, want none but the first and the event's", got)
		}
		wantFacts(t, s, "nothing changed for an hour but a recompute", "read=1")

		if got := facts(t, s, "?"+FreshParam); got != "read=1" {
			t.Errorf("the app asks: facts = %q, want the old ones at once", got)
		}
		synctest.Wait()
		wantFacts(t, s, "after the app asked", "read=2")

		hc.set(func() { hc.t2 = `{"kind":"check","text":"C","id":"c"}` })
		hc.lines <- event("labels")
		synctest.Wait()
		hc.set(func() { hc.t2 = "" })
		hc.lines <- event("labels")
		synctest.Wait()
		wantFacts(t, s, "its subject left the card and came back", "read=3")
	})
}

func TestAMergePressReadsThePullRequestAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc, prs := newHC(), &fakePRs{}
		hc.t2 = `{"kind":"merge","text":"Merge it","subject":"` + pr5 + `","head":"1111111111111111111111111111111111111111","method":"squash","id":"m"}`
		s := newServer(t, hc, prs)
		s.inbox.Merger = prs
		start(t, s)
		wantFacts(t, s, "a card appears", "read=1 merge=nothing to merge: head-moved")
		wantFailure(t, do(s, request("POST", "/v3/act", askPressBody(card2, "m", "merge"))), http.StatusInternalServerError, "Not merged")
		synctest.Wait()
		wantFacts(t, s, "after Merge", "read=2 merge=nothing to merge: head-moved")
		do(s, request("POST", "/v3/act", pressBody(card1, "dismiss")))
		synctest.Wait()
		wantFacts(t, s, "after another press", "read=2 merge=nothing to merge: head-moved")
	})
}

// The press can take its own card off the list before it ends, and the other
// cards about the pull request are still read again.
func TestAMergePressReadsOtherCardsOfThePullRequestAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		hc.t1 = `{"kind":"check","text":"A","subject":"` + pr5 + `","id":"a"}`
		hc.t2 = `{"kind":"merge","text":"Merge it","subject":"` + pr5 + `","head":"1111111111111111111111111111111111111111","method":"squash","id":"m"}`
		prs := &fakePRs{merge: inbox.MergeResult{State: inbox.MergeDone, Base: "main"}}
		s := newServer(t, hc, prs)
		s.inbox.Merger = prs
		start(t, s)
		prs.during = func() {
			hc.set(func() { hc.t2 = " " })
			hc.lines <- event("labels")
			synctest.Wait()
			wantFacts(t, s, "its card has left, during the merge", "read=1")
		}
		do(s, request("POST", "/v3/act", askPressBody(card2, "m", "merge")))
		synctest.Wait()
		wantFacts(t, s, "after Merge", "read=2")
	})
}

func TestCardsDoNotWaitOnGitHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc, prs := newHC(), &fakePRs{hold: make(chan struct{})}
		s := newServer(t, hc, prs)
		start(t, s)
		asked := time.Now()
		wantFacts(t, s, "while its facts are read", "")
		wantCards(t, s, []string{card1, card2}, nil)
		if d := time.Since(asked); d != 0 {
			t.Errorf("the answer took %s", d)
		}
		// A recompute does not wait either, and a read asked for during one
		// follows it.
		hc.lines <- event("labels")
		facts(t, s, "?"+FreshParam)
		synctest.Wait()
		if got := hc.count(); got != 2 {
			t.Errorf("%d recomputes, want the event's too", got)
		}
		prs.hold <- struct{}{}
		synctest.Wait()
		wantFacts(t, s, "once they are read", "read=1")
		prs.hold <- struct{}{}
		synctest.Wait()
		wantFacts(t, s, "once they are read again", "read=2")
	})
}

func TestPressedUntilTheListReflectsThePress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		s := newServer(t, hc)
		start(t, s)
		all := []string{card1, card2}

		label, ls := make(chan struct{}), make(chan struct{})
		hc.set(func() { hc.holding, hc.hold = "label", label })
		go do(s, request("POST", "/v3/act", pressBody(card1, "dismiss")))
		synctest.Wait()
		wantCards(t, s, all, []string{card1})

		// The press is not over once a list shows what it did.
		hc.lines <- event("labels")
		synctest.Wait()
		wantCards(t, s, []string{card2}, []string{card1})

		// One that starts during the press and ends after it may not either.
		hc.set(func() { hc.holding, hc.hold = "ls", ls })
		hc.lines <- event("labels")
		synctest.Wait()
		label <- struct{}{}
		synctest.Wait()
		if got := hc.effects(); got != "label" {
			t.Fatalf("effects = %q, want the press done", got)
		}
		ls <- struct{}{}
		synctest.Wait()
		if _, pressed := cards(t, s); !reflect.DeepEqual(pressed, []string{card1}) {
			t.Errorf("pressed = %q after a list begun before the press ended, want %s", pressed, card1)
		}

		// The press's own recompute shows it.
		ls <- struct{}{}
		synctest.Wait()
		wantCards(t, s, []string{card2}, nil)
	})
}

// unreadable are the integrations the served list says could not be read, each
// with why, and the ids of its cards.
func unreadable(t *testing.T, s *Server) (integrations, ids []string) {
	t.Helper()
	w := do(s, request("GET", "/v3/cards", ""))
	var l inbox.ItemList
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || w.Code != http.StatusOK {
		t.Fatalf("cards: %d %s (%v)", w.Code, w.Body, err)
	}
	for _, u := range l.Unreadable {
		integrations = append(integrations, u.Integration+": "+u.Error)
	}
	for _, it := range l.Items {
		ids = append(ids, it.ID)
	}
	return integrations, ids
}

// hangs is longer than the core waits on an integration that hangs.
const hangs = 5 * time.Second

// While Herdr fails, or hangs, the list has the records' cards and says so, and
// once it answers again the list is whole.
func TestTheListWhileHerdrCannotBeRead(t *testing.T) {
	for _, c := range []struct {
		name, want string
		fault      func(hc *fakeHC)
	}{
		{"fails", "herdr: no Herdr", func(hc *fakeHC) { hc.fail = errors.New("no Herdr") }},
		{"hangs", "herdr: no answer within 3s", func(hc *fakeHC) { hc.holding, hc.hold = "ls", make(chan struct{}) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hc := newHC()
				s := newServer(t, hc)
				start(t, s)
				do(s, request("POST", "/v3/act", pressBody(card1, "dismiss")))
				synctest.Wait()
				hc.set(func() { c.fault(hc) })
				hc.lines <- event("labels")
				time.Sleep(hangs)
				synctest.Wait()
				if why, ids := unreadable(t, s); !slices.Equal(why, []string{c.want}) || !slices.Equal(ids, []string{card2}) {
					t.Errorf("unreadable %q with cards %q, want %q with %s", why, ids, c.want, card2)
				}
				hc.set(func() { hc.fail, hc.hold = nil, nil })
				time.Sleep(retryDelay + hangs)
				synctest.Wait()
				if why, ids := unreadable(t, s); len(why) != 0 || !slices.Equal(ids, []string{card2}) {
					t.Errorf("once Herdr is back: unreadable %q with cards %q", why, ids)
				}
			})
		})
	}
}

func TestADecisionLeavesTheListOnceItsTimeIsUp(t *testing.T) {
	hc := newHC()
	s := newServer(t, hc)
	now := time.Now()
	id, err := hc.store.Ask(store.Decision{Question: "Which?", About: "x", Asker: store.Asker{Pid: 1}, ExpiresAtMs: now.Add(2 * time.Second).UnixMilli()}, now)
	if err != nil {
		t.Fatal(err)
	}
	// Outside a bubble, which can't wait for the store's watch.
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	for _, run := range []func(context.Context){s.keepList, s.watchEnds, func(ctx context.Context) { s.follow(ctx, "crook's store", s.inbox.Store.Watch, nil) }} {
		wg.Go(func() { run(ctx) })
	}
	card := "0-" + id + ":0:decision"
	listed := func() bool {
		return strings.Contains(do(s, request("GET", "/v3/cards", "")).Body.String(), card)
	}
	for _, want := range []bool{true, false} {
		for deadline := time.Now().Add(4 * endedPoll); listed() != want; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("listed is not %v", want)
			}
		}
	}
}

// Nothing reports the end of an agent in no integration, nor of Herdr's while
// that fails.
func TestAnEndedAgentLeavesTheList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		s := newServer(t, hc)
		if err := hc.store.Update(nameOf(9), func(r *store.Record, _ bool) error {
			r.Report, r.Turn = `{"version":8,"writer":"w","time":1,"turn":1,"ended":true,"asks":[{"kind":"check","text":"D"}]}`, store.Stopped
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		start(t, s)
		const alone = "9-5000:w1:turn"
		wantCards(t, s, []string{card1, card2, alone}, nil)
		hc.set(func() { hc.ended[9] = true })
		time.Sleep(endedPoll)
		synctest.Wait()
		wantCards(t, s, []string{card1, card2}, nil)
		hc.set(func() { hc.fail = errors.New("no Herdr") })
		hc.lines <- event("labels")
		synctest.Wait()
		hc.set(func() { hc.ended[7] = true })
		time.Sleep(endedPoll)
		synctest.Wait()
		if _, ids := unreadable(t, s); !slices.Equal(ids, []string{card2}) {
			t.Errorf("cards %q, want %s", ids, card2)
		}
	})
}

func TestARestartedServerHasTheSameCards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		first := newServer(t, hc)
		start(t, first)
		do(first, request("POST", "/v3/act", pressBody(card1, "dismiss")))
		synctest.Wait()
		wantCards(t, first, []string{card2}, nil)
		second := newServer(t, hc)
		start(t, second)
		wantCards(t, second, []string{card2}, nil)
	})
}

// A server lists again when another process changes a record.
func TestFollowsTheStore(t *testing.T) {
	hc := newHC()
	s := newServer(t, hc)
	l := listen(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, l) }()
	has := func(want ...string) func() bool {
		return func() bool {
			w := do(s, request("GET", "/v3/cards", ""))
			var list inbox.ItemList
			if json.Unmarshal(w.Body.Bytes(), &list) != nil || w.Code != http.StatusOK {
				return false
			}
			var ids []string
			for _, it := range list.Items {
				ids = append(ids, it.ID)
			}
			return slices.Equal(ids, want)
		}
	}
	eventually(t, "the first list", has(card1, card2))
	hc.set(func() { hc.t1 = " " })
	eventually(t, "a list without t1's card", has(card2))
	stop()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestAHungPressEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		hc.holding, hc.hold = "send", make(chan struct{})
		s := newServer(t, hc)
		began := time.Now()
		wantFailure(t, do(s, request("POST", "/v3/act", pressBody(card1, "reply"))), http.StatusInternalServerError, "deadline")
		if d := time.Since(began); d != pressTimeout {
			t.Errorf("the press ended after %s, want %s", d, pressTimeout)
		}
	})
}

func TestAPressThatTypesWaitsForTheAgentToStart(t *testing.T) {
	screen, err := os.ReadFile("../inbox/testdata/screen-claude-code-question.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, screen, effect string }{
		{"reply", "", "send"},
		{"merge", "", "send"},
		{"picker option", string(screen), "keys"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hc := newHC()
				hc.screen = c.screen
				hc.t2 = `{"kind":"merge","text":"Merge it","subject":"` + pr5 + `","head":"1111111111111111111111111111111111111111","method":"squash","id":"m"}`
				prs := &fakePRs{merge: inbox.MergeResult{State: inbox.MergeDone, Base: "main"}}
				s := newServer(t, hc, prs)
				s.inbox.Merger = prs
				start(t, s)
				all, _ := cards(t, s)
				// A press reads Herdr too, so only the list tells a recompute.
				listed := func() int64 {
					s.mu.Lock()
					defer s.mu.Unlock()
					return s.time
				}
				first := listed()
				card, body := card1, pressBody(card1, "reply")
				switch c.name {
				case "merge":
					card, body = card2, askPressBody(card2, "m", "merge")
				case "picker option":
					var ask, action string
					card, ask, action = option(t, s, "Banana")
					body = askPressBody(card, ask, action)
				}
				do(s, request("POST", "/v3/act", body))
				synctest.Wait()
				if got := hc.effects(); got != c.effect {
					t.Fatalf("effects = %q, want %s", got, c.effect)
				}
				if listed() != first {
					t.Error("a recompute right after the press, want none yet")
				}

				// A list read before the agent starts does not reflect the press.
				hc.lines <- event("labels")
				synctest.Wait()
				second := listed()
				if second == first {
					t.Fatal("no recompute on the change")
				}
				wantCards(t, s, all, []string{card})

				time.Sleep(turnDelay)
				synctest.Wait()
				if listed() == second {
					t.Error("no recompute after the agent's start")
				}
				wantCards(t, s, all, nil)
			})
		})
	}
}

func TestCardsWithoutAList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		s := newServer(t, hc)
		wantFailure(t, do(s, request("GET", "/v3/cards", "")), http.StatusServiceUnavailable, "not ready")
		start(t, s)
		wantCards(t, s, []string{card1, card2}, nil)
	})
}

func TestRefusals(t *testing.T) {
	cases := []struct {
		name   string
		change func(*http.Request)
		has    string
	}{
		{"no login", func(r *http.Request) { r.Header.Del(LoginHeader) }, "login"},
		{"another login", func(r *http.Request) { r.Header.Set(LoginHeader, "you@example.com") }, "login"},
		{"another host", func(r *http.Request) { r.Host = "evil.example.com" }, "name"},
		{"localhost", func(r *http.Request) { r.Host = "127.0.0.1:8737" }, "name"},
		{"no app header", func(r *http.Request) { r.Header.Del(ClientHeader) }, ClientHeader},
	}
	for _, req := range [][2]string{{"GET", "/v3/cards"}, {"POST", "/v3/act"}, {"POST", "/v3/register"}, {"POST", "/v3/unregister"}} {
		for _, c := range cases {
			t.Run(req[1]+" "+c.name, func(t *testing.T) {
				hc := newHC()
				r := request(req[0], req[1], pressBody(card1, "dismiss"))
				c.change(r)
				wantFailure(t, do(newServer(t, hc), r), http.StatusForbidden, c.has)
				if got := hc.effects(); got != "" {
					t.Errorf("a refused request ran %s", got)
				}
			})
		}
	}
}

func TestPreflightIsGrantedNothing(t *testing.T) {
	for _, path := range []string{"/v3/cards", "/v3/act"} {
		r := request("OPTIONS", path, "")
		r.Header.Del(ClientHeader)
		r.Header.Set("Origin", "https://evil.example.com")
		r.Header.Set("Access-Control-Request-Method", "POST")
		r.Header.Set("Access-Control-Request-Headers", ClientHeader)
		w := do(newServer(t, newHC()), r)
		for name := range w.Header() {
			if strings.HasPrefix(name, "Access-Control-") {
				t.Errorf("%s: the preflight got %s", path, name)
			}
		}
		wantFailure(t, w, http.StatusForbidden, "not a peer")
	}
}

func TestBadRequestsFailInTheActResultForm(t *testing.T) {
	for _, c := range []struct {
		method, path, body string
		code               int
		has                string
	}{
		{"POST", "/v3/act", `{`, 400, "not valid"},
		{"POST", "/v3/act", `{"item":"` + card1 + `","action":"dismiss"} {}`, 400, "more than one"},
		{"POST", "/v3/act", `{"item":"` + card1 + `","action":"dismiss","more":1}`, 400, "more"},
		{"POST", "/v3/act", `{"item":"a","action":"dismiss"}`, 400, "item id"},
		{"POST", "/v3/act", `{"item":"` + card1 + `"}`, 400, "no action"},
		{"POST", "/v3/act", `{"item":"` + card1 + `","action":"dismiss","for":"1h"}`, 400, "for"},
		{"POST", "/v3/act", `{"item":"` + card1 + `","action":"reply","text":"` + strings.Repeat("x", maxBody) + `"}`, 400, "too large"},
		{"POST", "/v3/act", pressBody(card1, "jump"), 500, "navigate"},
		{"POST", "/v3/react", `{"item":"` + card1 + `","reaction":"love","on":true,"card":{"asks":[{"key":"k","kind":"question","text":"?"}]}}`, 400, "no reaction"},
		{"DELETE", "/v3/cards", "", 404, "no request"},
		{"GET", "/v1/cards", "", 404, "no request"},
	} {
		wantFailure(t, do(newServer(t, newHC()), request(c.method, c.path, c.body)), c.code, c.has)
	}
}

func TestNeedsALoginAndAHost(t *testing.T) {
	for _, access := range []config.Server{{}, {Login: login}, {Host: host}} {
		if _, err := New(nil, access, nil, nil, nil, nil, nil, nil, nil, testVersion, time.Now, nil); err == nil || !strings.Contains(err.Error(), "crook setup --phone") {
			t.Errorf("%+v: err = %v, want one naming the installer", access, err)
		}
	}
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestListensOnLoopback(t *testing.T) {
	l := listen(t)
	defer l.Close()
	if a := l.Addr().(*net.TCPAddr); !a.IP.IsLoopback() {
		t.Errorf("listens on %s", a)
	}
}

// heldPress starts a server whose press waits in `hc label`, sends it, and
// returns once the press is there.
func heldPress(t *testing.T, client context.Context) (hc *fakeHC, stop func(), served <-chan error, answered <-chan string) {
	t.Helper()
	hc = newHC()
	hc.holding, hc.hold = "label", make(chan struct{})
	s := newServer(t, hc)
	l := listen(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, l) }()

	r := request("POST", "http://"+l.Addr().String()+"/v3/act", pressBody(card1, "dismiss")).WithContext(client)
	r.RequestURI = ""
	got := make(chan string, 1)
	go func() {
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			got <- err.Error()
			return
		}
		defer resp.Body.Close()
		var res inbox.ActResult
		_ = json.NewDecoder(resp.Body).Decode(&res)
		got <- res.Result
	}()
	eventually(t, "the press began", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.presses) == 1
	})
	return hc, cancel, done, got
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("not in time: %s", what)
}

func TestAPressOutlivesItsClient(t *testing.T) {
	client, disconnect := context.WithCancel(t.Context())
	hc, stop, served, answered := heldPress(t, client)
	disconnect()
	<-answered
	// Long enough for the server to see the closed connection.
	time.Sleep(100 * time.Millisecond)
	hc.hold <- struct{}{}
	eventually(t, "the press ran", func() bool { return hc.effects() == "label" })
	stop()
	if err := <-served; err != nil {
		t.Errorf("Run: %v", err)
	}
}

func TestAPressOutlivesTheServersStop(t *testing.T) {
	hc, stop, served, answered := heldPress(t, t.Context())
	stop()
	select {
	case err := <-served:
		t.Fatalf("the server ended during a press (%v)", err)
	case <-time.After(100 * time.Millisecond):
	}
	hc.hold <- struct{}{}
	if got := <-answered; got != inbox.ResultOK {
		t.Errorf("the press answered %q, want ok", got)
	}
	if err := <-served; err != nil || hc.effects() != "label" {
		t.Errorf("Run: %v, effects %q", err, hc.effects())
	}
}

func TestAStoppingServerTakesNoPress(t *testing.T) {
	hc := newHC()
	s := newServer(t, hc)
	s.stopping = true
	wantFailure(t, do(s, request("POST", "/v3/act", pressBody(card1, "dismiss"))), http.StatusServiceUnavailable, "stopping")
	if got := hc.effects(); got != "" {
		t.Errorf("a stopping server ran %s", got)
	}
}

func TestWhatCouldNotBeReadKeepsTheLastCard(t *testing.T) {
	item := func(addr, id, kind string, unread bool) inbox.Item {
		name, _, _ := strings.Cut(id, ":")
		return inbox.Item{ID: id, Agent: inbox.Agent{Name: name, Address: addr}, Asks: []inbox.Ask{{Kind: kind}}, Unread: unread}
	}
	blocked := item("t1", "7-5:3:blocked-aa", inbox.KindBlocked, false)
	question := item("t2", "8-5:w1:q", inbox.KindQuestion, false)
	decision := item("", "0-17:0:decision", inbox.KindQuestion, false)
	ids := func(items []inbox.Item) []string {
		var out []string
		for _, it := range items {
			out = append(out, it.ID)
		}
		slices.Sort(out)
		return out
	}
	for _, c := range []struct {
		name        string
		last, items []inbox.Item
		unread      string
		want        []string
		wantWhole   bool
	}{
		{"all read", []inbox.Item{blocked}, []inbox.Item{question}, "", []string{question.ID}, true},
		{"a terminal unread", []inbox.Item{blocked, question}, []inbox.Item{question}, "t1", []string{blocked.ID, question.ID}, false},
		{"a terminal unread with no card", nil, []inbox.Item{question}, "t1", []string{question.ID}, false},
		{"a terminal unread that has its record's card", []inbox.Item{question}, []inbox.Item{item("", question.ID, inbox.KindQuestion, false)}, "t2", []string{question.ID}, false},
		{"a terminal unread whose card its record alone made", []inbox.Item{item("", question.ID, inbox.KindQuestion, false)}, nil, "t2", []string{question.ID}, false},
		{"a decision settled while a terminal is unread", []inbox.Item{decision}, nil, "t2", nil, false},
		{"a blocked screen unread", []inbox.Item{blocked}, []inbox.Item{item("t1", "7-5:3:blocked-unread", inbox.KindBlocked, true)}, "", []string{blocked.ID}, false},
		{"a blocked screen unread with no blocked card", []inbox.Item{question}, []inbox.Item{item("t2", "8-5:3:blocked-unread", inbox.KindBlocked, true)}, "", []string{"8-5:3:blocked-unread"}, false},
	} {
		l := inbox.Listing{Items: c.items}
		if c.unread != "" {
			l.Unread = []integration.Unread{{Address: c.unread, Err: errors.New("no")}}
		}
		if got := ids(keepUnread(c.last, l)); !slices.Equal(got, c.want) || l.Whole() != c.wantWhole {
			t.Errorf("%s: %v, whole %v; want %v, %v", c.name, got, l.Whole(), c.want, c.wantWhole)
		}
	}
}

// An agent in no integration names none, and no place.
func TestAnUnreadDecisionKeepsNoAgentsCard(t *testing.T) {
	hc, dir := newHC(), t.TempDir()
	hc.store = store.Open(dir)
	id, err := hc.store.Ask(store.Decision{Question: "Which?", About: "x", Asker: store.Asker{Pid: 1}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// A folder can't be read as a file.
	file := filepath.Join(dir, "decision-"+id+".json")
	if err := errors.Join(os.Remove(file), os.Mkdir(file, 0o700)); err != nil {
		t.Fatal(err)
	}
	l, err := newServer(t, hc).inbox.Items(t.Context())
	if err != nil || len(l.Unread) != 1 {
		t.Fatalf("unread = %v, %v; want the decision", l.Unread, err)
	}
	alone := inbox.Item{ID: "9-5000:w1:turn", Agent: inbox.Agent{Name: "9-5000"}, Asks: []inbox.Ask{{Kind: inbox.KindCheck}}}
	for _, it := range keepUnread([]inbox.Item{alone}, l) {
		if it.ID == alone.ID {
			t.Error("kept the card of an agent that was read and has none")
		}
	}
}

func TestRegistering(t *testing.T) {
	s := newServer(t, newHC())
	key, err := os.ReadFile("../../protocol/examples/register-request.json")
	if err != nil {
		t.Fatal(err)
	}
	w := do(s, request("POST", "/v3/register", string(key)))
	var res inbox.RegisterResult
	dec := json.NewDecoder(w.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&res); err != nil || w.Code != http.StatusOK || res.Result != inbox.ResultOK {
		t.Errorf("register: %d %+v (%v)", w.Code, res, err)
	}
	if res.ID != s.identity.ID || !slices.Equal(res.PublicKey, s.identity.PublicKey) || res.ID == "" {
		t.Errorf("the answer's identity is %s, not the server's %s", res.ID, s.identity.ID)
	}
	wantFailure(t, do(s, request("POST", "/v3/register", `{"phone":"p","token":"t","public_key":"AAAA"}`)), http.StatusBadRequest, "")
	if w := do(s, request("POST", "/v3/unregister", `{"phone":"5b0f2c1e-8d0a-4a39-9a51-7f5a3c3d1e42"}`)); w.Code != http.StatusOK {
		t.Errorf("unregister: %d %s", w.Code, w.Body)
	}
}

// An agent's refused report is logged once while its error stays the same, and
// again once it changes.
func TestARefusedReportIsLoggedOnce(t *testing.T) {
	var out strings.Builder
	s := &Server{log: slog.New(slog.NewTextHandler(&out, nil))}
	refused := func(why string) []inbox.Item {
		return []inbox.Item{{Agent: inbox.Agent{Name: "7-5000"}, Report: &inbox.ReportState{Raw: "{}", Error: why}}}
	}
	for _, items := range [][]inbox.Item{refused("ended is missing"), refused("ended is missing"), nil, refused("ended is missing"), refused("turn is missing")} {
		s.logRefused(items)
	}
	if got := strings.Count(out.String(), "refused an agent's report"); got != 3 {
		t.Errorf("logged %d times, want 3:\n%s", got, out.String())
	}
}

// Setup asks without a login, so the refusal names the version too.
func TestARefusalNamesTheServersVersion(t *testing.T) {
	r := request(http.MethodGet, "/v3/cards", "")
	r.Header.Del(LoginHeader)
	w := do(newServer(t, newHC()), r)
	if got := w.Header().Get("Server"); w.Code != http.StatusForbidden || got != "crook/"+testVersion {
		t.Errorf("answered %d from %q", w.Code, got)
	}
}

// Another machine introduces itself and confirms without the operator's
// login, this machine's name or the app's header: the invite's secret, and
// the confirm's signature, let it in.
func TestTheHandshakeNeedsOnlyTheInvite(t *testing.T) {
	s, peers := newServerOn(t, newHC())
	srv := httptest.NewTLSServer(s)
	t.Cleanup(srv.Close)
	cremini := inbox.PeerIdentity{ID: s.identity.ID, PublicKey: s.identity.PublicKey, Address: host}
	text, err := peers.Invite(cremini, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token, err := peer.ParseToken(text)
	if err != nil {
		t.Fatal(err)
	}
	post := func(path string, body any) int {
		t.Helper()
		data, _ := json.Marshal(body)
		resp, err := srv.Client().Post(srv.URL+path, "application/json", strings.NewReader(string(data)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(peer.IntroducePath, inbox.PeerIntroduceRequest{Secret: token.Secret, PeerIdentity: cremini}); code != http.StatusBadRequest {
		t.Errorf("introduced the server to itself: %d", code)
	}

	enokiID, err := identity.Open(filepath.Join(t.TempDir(), "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := enokiID.Signer()
	if err != nil {
		t.Fatal(err)
	}
	enoki := peer.Joiner{
		Client: srv.Client(),
		Store:  peer.Open(filepath.Join(t.TempDir(), "peers.json"), filepath.Join(t.TempDir(), "invite.json")),
		Self:   inbox.PeerIdentity{ID: enokiID.ID, PublicKey: enokiID.PublicKey, Address: "enoki.example.ts.net"},
		Signer: signer,
		Retry:  peer.Retry{For: time.Second, First: 10 * time.Millisecond},
		Now:    time.Now,
	}
	wrong := token
	wrong.Secret = "wrong"
	if _, err := peer.Join(t.Context(), enoki, wrong, srv.URL); err == nil {
		t.Error("joined with a wrong secret")
	}
	if _, err := peer.Join(t.Context(), enoki, token, srv.URL); err != nil {
		t.Fatalf("join: %v", err)
	}
	if p, ok, err := peers.Get(enoki.Self.ID); err != nil || !ok || p.Address != enoki.Self.Address {
		t.Errorf("the inviter kept %+v, %v, %v", p, ok, err)
	}
	if _, ok, _ := enoki.Store.Get(cremini.ID); !ok {
		t.Error("the joiner did not keep the inviter")
	}

	other, err := identity.Open(filepath.Join(t.TempDir(), "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	shiitake := inbox.PeerIdentity{ID: other.ID, PublicKey: other.PublicKey, Address: "shiitake"}
	if code := post(peer.IntroducePath, inbox.PeerIntroduceRequest{Secret: token.Secret, PeerIdentity: shiitake}); code != http.StatusForbidden {
		t.Errorf("another machine with the used secret: %d", code)
	}
	if code := post(peer.ConfirmPath, inbox.PeerConfirmRequest{Secret: token.Secret, ID: shiitake.ID, Signature: []byte("x")}); code != http.StatusForbidden {
		t.Errorf("another machine's confirm: %d", code)
	}
}

// tailnet hands each request to the server at its host, as Tailscale Serve
// does, without the operator's login.
type tailnet map[string]http.Handler

func (n tailnet) RoundTrip(req *http.Request) (*http.Response, error) {
	h, ok := n[req.URL.Hostname()]
	if !ok {
		return nil, errors.New("no route to host")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Result(), nil
}

// introduce makes the servers a, at aAddress, and b, at bAddress, peers of
// each other.
func introduce(t *testing.T, a *Server, aPeers *peer.Store, aAddress string, b *Server, bPeers *peer.Store, bAddress string) {
	t.Helper()
	if err := aPeers.Add(peer.Peer{PeerIdentity: inbox.PeerIdentity{ID: b.identity.ID, PublicKey: b.identity.PublicKey, Address: bAddress}}); err != nil {
		t.Fatal(err)
	}
	if err := bPeers.Add(peer.Peer{PeerIdentity: inbox.PeerIdentity{ID: a.identity.ID, PublicKey: a.identity.PublicKey, Address: aAddress}}); err != nil {
		t.Fatal(err)
	}
}

func TestAServerWithNoFirebaseKeySharesEachReportWithItsPeers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nw := tailnet{}
		read := func(context.Context) (presence.Reading, error) { return presence.Reading{Idle: time.Second}, nil }
		enoki, enokiPeers := newServerWith(t, newHC(), read, nw)
		cremini, creminiPeers := newServerWith(t, newHC(), nil, nw)
		nw["cremini"] = cremini
		introduce(t, enoki, enokiPeers, "enoki", cremini, creminiPeers, "cremini")

		// What Run starts for presence.
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() { enoki.relay.Run(ctx) })
		wg.Go(func() { presence.Watch(ctx, enoki.presence, enoki.present, enoki.log) })
		t.Cleanup(func() { cancel(); wg.Wait() })

		held := func() []inbox.PresenceEntry {
			synctest.Wait()
			return cremini.relay.Held()
		}
		first := held()
		if len(first) != 1 || first[0].Machine != enoki.identity.ID || first[0].Address != "enoki" || !first[0].Present {
			t.Fatalf("cremini holds %+v after enoki's first report", first)
		}
		time.Sleep(presence.RenewEvery)
		renewed := held()
		if len(renewed) != 1 || renewed[0].ObservedAtMs <= first[0].ObservedAtMs || renewed[0].PresentUntilMs <= first[0].PresentUntilMs {
			t.Errorf("cremini holds %+v after the renewal, %+v before", renewed, first)
		}
	})
}

func TestThePeersShareTheAssistantsSetting(t *testing.T) {
	nw := tailnet{}
	enoki, enokiPeers := newServerWith(t, newHC(), nil, nw)
	cremini, creminiPeers := newServerWith(t, newHC(), nil, nw)
	introduce(t, enoki, enokiPeers, "enoki", cremini, creminiPeers, "cremini")
	nw["cremini"] = cremini
	if w := do(cremini, request("POST", "/v3/assistant", `{"on":true,"instructions":"naming is yours","mergeRepos":["o/r"]}`)); w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	heard, err := enoki.relay.TellSetting(t.Context(), inbox.AssistantSetting{})
	if err != nil || len(heard) != 1 || heard[0].Err != nil || !heard[0].Setting.On || heard[0].Setting.Instructions != "naming is yours" {
		t.Fatalf("heard %+v, %v", heard, err)
	}
	off := heard[0].Setting
	off.On, off.SwitchedAtMs = false, off.SwitchedAtMs+1
	if _, err := enoki.relay.TellSetting(t.Context(), off); err != nil {
		t.Fatal(err)
	}
	if set, err := cremini.assistant.Setting.Read(); err != nil || set.On || set.Instructions != "naming is yours" {
		t.Errorf("cremini has %+v, %v", set, err)
	}

	setting := []byte(`{"on":true,"switchedAtMs":4000000000000,"instructions":"all","mergeRepos":[],"changedAtMs":4000000000000}`)
	signer, err := enoki.identity.Signer()
	if err != nil {
		t.Fatal(err)
	}
	asPresence, err := signer.Sign(peer.PresenceMessage(enoki.identity.ID, setting))
	if err != nil {
		t.Fatal(err)
	}
	for name, sig := range map[string][]byte{"no signature": nil, "one of a presence report": asPresence} {
		body, _ := json.Marshal(inbox.PeerAssistantRequest{From: enoki.identity.ID, Setting: setting, Signature: sig})
		if code := do(cremini, httptest.NewRequest("POST", peer.AssistantPath, bytes.NewReader(body))).Code; code != http.StatusForbidden {
			t.Errorf("%s: %d", name, code)
		}
	}
	if set, _ := cremini.assistant.Setting.Read(); set.On {
		t.Error("a setting that no peer signed is taken")
	}

	// What answers at cremini's address has to be cremini, for this request.
	var last []byte
	for name, change := range map[string]func(*inbox.PeerAssistantResult){
		"unsigned":           func(a *inbox.PeerAssistantResult) { a.Signature = nil },
		"another setting":    func(a *inbox.PeerAssistantResult) { a.Setting = setting },
		"signed by enoki":    func(a *inbox.PeerAssistantResult) { *a, _ = enoki.relay.AnswerSetting("n", off); a.ActResult = ok() },
		"for a request past": func(a *inbox.PeerAssistantResult) { _ = json.Unmarshal(last, a) },
		"as it is":           func(*inbox.PeerAssistantResult) {},
	} {
		w := httptest.NewRecorder()
		nw["cremini"] = http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { cremini.ServeHTTP(w, r) })
		_, _ = enoki.relay.TellSetting(t.Context(), off)
		last = w.Body.Bytes()
		nw["cremini"] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			real := httptest.NewRecorder()
			cremini.ServeHTTP(real, r)
			var a inbox.PeerAssistantResult
			if err := json.Unmarshal(real.Body.Bytes(), &a); err != nil || real.Code != http.StatusOK {
				t.Errorf("%d %s", real.Code, real.Body)
			}
			change(&a)
			answer(w, http.StatusOK, a)
		})
		heard, err := enoki.relay.TellSetting(t.Context(), off)
		if err != nil || len(heard) != 1 || (heard[0].Err == nil) != (name == "as it is") {
			t.Errorf("an answer %s: %+v, %v", name, heard, err)
		}
	}

	nw["cremini"] = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusForbidden, errors.New("no login")) })
	if heard, err := enoki.relay.TellSetting(t.Context(), off); err != nil || len(heard) != 1 || heard[0].Err == nil {
		t.Errorf("a crook without the request: %+v, %v", heard, err)
	}
}

func TestOnlyThePeerRouteTakesARequestWithoutTheLogin(t *testing.T) {
	enoki, enokiPeers := newServerOn(t, newHC())
	cremini, creminiPeers := newServerOn(t, newHC())
	introduce(t, enoki, enokiPeers, "enoki", cremini, creminiPeers, "cremini")
	signer, err := enoki.identity.Signer()
	if err != nil {
		t.Fatal(err)
	}
	report := []byte(`{"present":true,"presentUntilMs":1800001800000,"lastInputAtMs":1799999999000,"observedAtMs":1800000000000}`)
	sig, err := signer.Sign(peer.PresenceMessage(enoki.identity.ID, report))
	if err != nil {
		t.Fatal(err)
	}
	post := func(from string, report []byte) int {
		body, _ := json.Marshal(inbox.PeerPresenceRequest{From: from, Report: report, Signature: sig})
		r := httptest.NewRequest("POST", peer.PresencePath, strings.NewReader(string(body)))
		r.Host = "100.64.0.7"
		return do(cremini, r).Code
	}
	if code := post(enoki.identity.ID, report); code != http.StatusOK {
		t.Errorf("a signed report: %d", code)
	}
	if code := post(enoki.identity.ID, report); code != http.StatusOK {
		t.Errorf("the same report again: %d", code)
	}
	if code := post(cremini.identity.ID, report); code != http.StatusForbidden {
		t.Errorf("a report from a machine that is not a peer: %d", code)
	}
	if code := post(enoki.identity.ID, []byte(`{"present":false,"lastInputAtMs":1,"observedAtMs":1800000000001}`)); code != http.StatusForbidden {
		t.Errorf("a report the signature does not cover: %d", code)
	}
	if held := cremini.relay.Held(); len(held) != 1 || held[0].ObservedAtMs != 1800000000000 {
		t.Errorf("holds %+v", held)
	}
	for _, path := range []string{"/v3/cards", "/v3/act", "/v3/register", "/v3/unregister"} {
		method := "POST"
		if path == "/v3/cards" {
			method = "GET"
		}
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Host = host
		r.Header.Set(ClientHeader, "")
		if code := do(cremini, r).Code; code != http.StatusForbidden {
			t.Errorf("%s %s without the login: %d", method, path, code)
		}
	}
}

func TestAReactionIsKeptAndMakesNoList(t *testing.T) {
	s := newServer(t, newHC())
	body := func(item string) string {
		return `{"item":"` + item + `","reaction":"unneeded","on":true,"card":{"asks":[{"key":"k","kind":"question","text":"?"}]}}`
	}
	for _, item := range []string{card1, "1-2:w3:turn"} {
		if w := do(s, request("POST", "/v3/react", body(item))); w.Code != 200 {
			t.Fatalf("%s: %d %s", item, w.Code, w.Body)
		}
	}
	events, _, err := s.inbox.Store.Events()
	if err != nil || len(events) != 2 || events[1].Reaction != "unneeded" {
		t.Errorf("events = %+v, %v", events, err)
	}
	if len(s.wake) != 0 || len(s.presses) != 0 {
		t.Error("a reaction has the cards listed again")
	}
}
