package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/config"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/github"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
)

// fakeHC is agent t1, whose label has two asks, a and b, and agent t2, whose
// label has one, c. With screen set, t1 is instead blocked on the picker that
// screen shows. Each `ls` call, so each recompute, is counted, and waits
// for hold when it is set.
type fakeHC struct {
	mu     sync.Mutex
	hidden map[string]string
	screen string
	lists  int
	fail   error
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
	return &fakeHC{hidden: map[string]string{}, lines: make(chan string)}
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
		asks := map[string]string{
			"t1": `{"kind":"check","text":"A","id":"a"},{"kind":"check","text":"B","id":"b"}`,
			"t2": `{"kind":"check","text":"C","subject":"https://github.com/o/r/pull/5","id":"c"}`,
		}[args[3]]
		return json.Marshal(map[string]any{
			"address": args[3], "turn": 1, "foreground": map[string]int{"pid": 7},
			"status": map[string]string{"app": "codex", "state": "idle"},
			"labels": map[string]string{
				"inbox.ask":    `{"version":1,"writer":"w","pid":7,"turn":1,"ended":true,"asks":[` + asks + `]}`,
				"inbox.hidden": f.hidden[args[3]],
			},
		})
	case "label":
		f.hidden[args[3]] = strings.TrimPrefix(args[4], "inbox.hidden=")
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
	f.mu.Unlock()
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
	cardA = "t1:7:w1:a"
	cardB = "t1:7:w1:b"
	cardC = "t2:7:w1:c"
)

func newServer(t *testing.T, hc *fakeHC, providers ...inbox.SubjectProvider) *Server {
	t.Helper()
	in := inbox.New(herdr.Client{Runner: hc})
	in.Providers = providers
	s, err := New(in, hc, config.Server{Login: login, Host: host}, time.Now, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// start runs s's list and event stream, without a listener, until the test's
// bubble ends, and waits for the first list.
func start(t *testing.T, s *Server) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { s.keepList(ctx) })
	wg.Go(func() { s.follow(ctx) })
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
	return fmt.Sprintf(`{"item":%q,"action":%q,"text":"hi"}`, item, action)
}

func cards(t *testing.T, s *Server) (ids, pressed []string) {
	t.Helper()
	w := do(s, request("GET", "/v1/cards", ""))
	var l inbox.ItemList
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || w.Code != http.StatusOK {
		t.Fatalf("cards: %d %s (%v)", w.Code, w.Body, err)
	}
	for _, it := range l.Items {
		ids = append(ids, it.ID)
	}
	return ids, l.Pressed
}

// button returns the first listed card with a button labelled label, and that
// button's action id.
func button(t *testing.T, s *Server, label string) (card, action string) {
	t.Helper()
	var l inbox.ItemList
	if err := json.Unmarshal(do(s, request("GET", "/v1/cards", "")).Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	for _, it := range l.Items {
		for _, a := range it.Actions {
			if a.Label == label {
				return it.ID, a.ID
			}
		}
	}
	t.Fatalf("no card has a button %q", label)
	return "", ""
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
	if err := dec.Decode(&res); err != nil || w.Code != code || res.Version != inbox.ProtocolVersion || res.Result != inbox.ResultError || !strings.Contains(res.Message, has) {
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

func TestRecomputesOnTheMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		start(t, newServer(t, hc))
		for want := 2; want < 5; want++ {
			time.Sleep(time.Minute)
			synctest.Wait()
			if got := hc.count(); got != want {
				t.Errorf("%d recomputes, want %d", got, want)
			}
		}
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

// blockedGH answers no gh call until it is released.
type blockedGH struct{ release chan struct{} }

func (g blockedGH) Run(ctx context.Context, _ ...string) ([]byte, error) {
	select {
	case <-g.release:
	case <-ctx.Done():
	}
	return nil, errors.New("gh: no answer")
}

func TestCardsDoNotWaitOnGitHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		gh := blockedGH{release: make(chan struct{}, 1)}
		s := newServer(t, hc, github.PRProvider{Runner: gh})
		gh.release <- struct{}{}
		start(t, s)
		hc.lines <- event("labels")
		synctest.Wait()
		if got := hc.count(); got != 2 {
			t.Fatalf("%d recomputes, want a second one waiting on GitHub", got)
		}
		asked := time.Now()
		wantCards(t, s, []string{cardA, cardB, cardC}, nil)
		if d := time.Since(asked); d != 0 {
			t.Errorf("the answer took %s", d)
		}
	})
}

func TestPressedUntilTheListReflectsThePress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		s := newServer(t, hc)
		start(t, s)
		all := []string{cardA, cardB, cardC}

		label, ls := make(chan struct{}), make(chan struct{})
		hc.set(func() { hc.holding, hc.hold = "label", label })
		go do(s, request("POST", "/v1/act", pressBody(cardA, "dismiss")))
		synctest.Wait()
		wantCards(t, s, all, []string{cardA})

		// A list read during the press may not show what it did.
		hc.lines <- event("labels")
		synctest.Wait()
		wantCards(t, s, all, []string{cardA})

		// One that starts during the press and ends after it may not either.
		hc.set(func() { hc.holding, hc.hold = "ls", ls })
		hc.lines <- event("labels")
		synctest.Wait()
		label <- struct{}{}
		synctest.Wait()
		if got := hc.effects(); got != "label" {
			t.Fatalf("effects = %q, want the press done", got)
		}
		wantCards(t, s, all, []string{cardA})
		ls <- struct{}{}
		synctest.Wait()
		if _, pressed := cards(t, s); !reflect.DeepEqual(pressed, []string{cardA}) {
			t.Errorf("pressed = %q after a list begun before the press ended, want %s", pressed, cardA)
		}

		// The press's own recompute shows it.
		ls <- struct{}{}
		synctest.Wait()
		wantCards(t, s, []string{cardB, cardC}, nil)
	})
}

func TestAnAgentActionPressesEveryCardOfTheAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		s := newServer(t, hc)
		start(t, s)
		label := make(chan struct{})
		hc.set(func() { hc.holding, hc.hold = "label", label })
		go do(s, request("POST", "/v1/act", pressBody(cardA, "snooze-agent")))
		synctest.Wait()
		wantCards(t, s, []string{cardA, cardB, cardC}, []string{cardA, cardB})
		label <- struct{}{}
		synctest.Wait()
		wantCards(t, s, []string{cardC}, nil)
	})
}

func TestAFailedRecomputeKeepsThePress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		s := newServer(t, hc)
		start(t, s)
		ls := make(chan struct{})
		hc.set(func() { hc.holding, hc.hold = "ls", ls })
		do(s, request("POST", "/v1/act", pressBody(cardA, "dismiss")))
		synctest.Wait()
		// Out of time, the recompute fails.
		time.Sleep(listTimeout)
		synctest.Wait()
		wantFailure(t, do(s, request("GET", "/v1/cards", "")), http.StatusServiceUnavailable, "deadline")
		s.mu.Lock()
		defer s.mu.Unlock()
		if got := s.pressed(); !reflect.DeepEqual(got, []string{cardA}) {
			t.Errorf("pressed = %q, want %s", got, cardA)
		}
	})
}

func TestTwoPressesOnOneAgentBothCount(t *testing.T) {
	hc := newHC()
	hc.holding, hc.hold = "label", make(chan struct{})
	s := newServer(t, hc)
	var wg sync.WaitGroup
	for _, card := range []string{cardA, cardB} {
		wg.Go(func() { do(s, request("POST", "/v1/act", pressBody(card, "dismiss"))) })
	}
	// Time for both to read the label before either writes it.
	time.Sleep(50 * time.Millisecond)
	close(hc.hold)
	wg.Wait()
	if h := hc.hidden["t1"]; !strings.Contains(h, `"a"`) || !strings.Contains(h, `"b"`) {
		t.Errorf("hidden = %s, want both cards", h)
	}
}

func TestAHungPressEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hc := newHC()
		hc.holding, hc.hold = "label", make(chan struct{})
		s := newServer(t, hc)
		began := time.Now()
		wantFailure(t, do(s, request("POST", "/v1/act", pressBody(cardA, "dismiss"))), http.StatusInternalServerError, "deadline")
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
	for _, c := range []struct{ name, screen, label, effect string }{
		{"reply", "", "Reply", "send"},
		{"picker option", string(screen), "Banana", "keys"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hc := newHC()
				hc.screen = c.screen
				s := newServer(t, hc)
				start(t, s)
				all, _ := cards(t, s)
				card, action := button(t, s, c.label)
				do(s, request("POST", "/v1/act", pressBody(card, action)))
				synctest.Wait()
				if got := hc.effects(); got != c.effect {
					t.Fatalf("effects = %q, want %s", got, c.effect)
				}
				if got := hc.count(); got != 1 {
					t.Errorf("%d recomputes right after the press, want none yet", got-1)
				}

				// A list read before the agent starts does not reflect the press.
				hc.lines <- event("labels")
				synctest.Wait()
				if got := hc.count(); got != 2 {
					t.Fatalf("%d recomputes on the change, want one", got-1)
				}
				wantCards(t, s, all, []string{card})

				time.Sleep(turnDelay)
				synctest.Wait()
				if got := hc.count(); got != 3 {
					t.Errorf("%d recomputes after the agent's start, want one more", got-2)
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
		wantFailure(t, do(s, request("GET", "/v1/cards", "")), http.StatusServiceUnavailable, "not ready")
		start(t, s)
		wantCards(t, s, []string{cardA, cardB, cardC}, nil)
		hc.set(func() { hc.fail = errors.New("no Herdr") })
		hc.lines <- event("labels")
		synctest.Wait()
		wantFailure(t, do(s, request("GET", "/v1/cards", "")), http.StatusServiceUnavailable, "no Herdr")

		hc.set(func() { hc.fail = nil })
		time.Sleep(retryDelay)
		synctest.Wait()
		wantCards(t, s, []string{cardA, cardB, cardC}, nil)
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
	for _, req := range [][2]string{{"GET", "/v1/cards"}, {"POST", "/v1/act"}} {
		for _, c := range cases {
			t.Run(req[1]+" "+c.name, func(t *testing.T) {
				hc := newHC()
				r := request(req[0], req[1], pressBody(cardA, "dismiss"))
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
	for _, path := range []string{"/v1/cards", "/v1/act"} {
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
		wantFailure(t, w, http.StatusForbidden, ClientHeader)
	}
}

func TestBadRequestsFailInTheActResultForm(t *testing.T) {
	for _, c := range []struct {
		method, path, body string
		code               int
		has                string
	}{
		{"POST", "/v1/act", `{`, 400, "not valid"},
		{"POST", "/v1/act", `{"item":"` + cardA + `","action":"dismiss"} {}`, 400, "more than one"},
		{"POST", "/v1/act", `{"item":"` + cardA + `","action":"dismiss","more":1}`, 400, "more"},
		{"POST", "/v1/act", `{"item":"a","action":"dismiss"}`, 400, "item id"},
		{"POST", "/v1/act", `{"item":"` + cardA + `"}`, 400, "no action"},
		{"POST", "/v1/act", `{"item":"` + cardA + `","action":"snooze","for":"soon"}`, 400, "duration"},
		{"POST", "/v1/act", `{"item":"` + cardA + `","action":"reply","text":"` + strings.Repeat("x", maxBody) + `"}`, 400, "too large"},
		{"POST", "/v1/act", pressBody(cardA, "jump"), 500, "navigate"},
		{"DELETE", "/v1/cards", "", 404, "no request"},
		{"GET", "/v2/cards", "", 404, "no request"},
	} {
		wantFailure(t, do(newServer(t, newHC()), request(c.method, c.path, c.body)), c.code, c.has)
	}
}

func TestNeedsALoginAndAHost(t *testing.T) {
	for _, access := range []config.Server{{}, {Login: login}, {Host: host}} {
		if _, err := New(nil, nil, access, nil, nil); err == nil || !strings.Contains(err.Error(), "install-inbox.sh") {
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

	r := request("POST", "http://"+l.Addr().String()+"/v1/act", pressBody(cardA, "dismiss")).WithContext(client)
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
	wantFailure(t, do(s, request("POST", "/v1/act", pressBody(cardA, "dismiss"))), http.StatusServiceUnavailable, "stopping")
	if got := hc.effects(); got != "" {
		t.Errorf("a stopping server ran %s", got)
	}
}

// The installer publishes the port the server listens on.
func TestInstallerPublishesThePort(t *testing.T) {
	data, err := os.ReadFile("../../install-inbox.sh")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("\nserve_port=%d\n", Port); !strings.Contains(string(data), want) {
		t.Errorf("install-inbox.sh has no line %q", strings.TrimSpace(want))
	}
}
