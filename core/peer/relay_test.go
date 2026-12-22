package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dbaggott/crook/core/inbox"
)

// network is a fake of the tailnet between machines: it hands each request to
// the relay at its host, as its server would, unless down or answer says
// otherwise.
type network struct {
	mu    sync.Mutex
	at    map[string]*Relay
	down  map[string]bool
	reply map[string]int
	// got are the reports each host kept, by their observed time, and tries
	// how many requests reached each host.
	got   map[string][]int64
	tries map[string]int
}

func (n *network) RoundTrip(req *http.Request) (*http.Response, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	host := req.URL.Hostname()
	if n.down[host] {
		return nil, errors.New("no route to host")
	}
	n.tries[host]++
	status := n.reply[host]
	if status == 0 {
		status = http.StatusOK
		var body inbox.PeerPresenceRequest
		data, _ := io.ReadAll(req.Body)
		if err := json.Unmarshal(data, &body); err != nil || req.URL.Path != PresencePath {
			status = http.StatusBadRequest
		} else if err := n.at[host].Receive(body); errors.Is(err, ErrUnknownPeer) || errors.Is(err, ErrBadSignature) {
			status = http.StatusForbidden
		} else if err != nil {
			status = http.StatusBadRequest
		} else {
			var e inbox.PresenceEntry
			json.Unmarshal(body.Report, &e)
			n.got[host] = append(n.got[host], e.ObservedAtMs)
		}
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(nil)), Request: req}, nil
}

func (n *network) set(f func(n *network)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	f(n)
}

func (n *network) kept(host string) []int64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	got := n.got[host]
	n.got[host] = nil
	return got
}

// logs keeps the messages logged.
type logs struct {
	mu  sync.Mutex
	got []string
}

func (l *logs) Enabled(context.Context, slog.Level) bool { return true }
func (l *logs) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *logs) WithGroup(string) slog.Handler            { return l }
func (l *logs) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, r.Message)
	return nil
}

func (l *logs) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	got := l.got
	l.got = nil
	return got
}

// node is a machine on the network: its identity and its relay.
type node struct {
	inbox.PeerIdentity
	*Relay
	store *Store
}

// newNode adds a machine at host to n, whose relay logs to log.
func newNode(t *testing.T, n *network, host string, log *slog.Logger) node {
	t.Helper()
	id, signer := signing(t, host)
	store := newStore(t)
	r := NewRelay(store, id.ID, signer, &http.Client{Transport: n}, 443, log)
	n.at[host] = r
	return node{id, r, store}
}

// introduce makes a and b peers of each other.
func introduce(t *testing.T, a, b node) {
	t.Helper()
	if err := a.store.Add(Peer{PeerIdentity: b.PeerIdentity, AddedAt: noon}); err != nil {
		t.Fatal(err)
	}
	if err := b.store.Add(Peer{PeerIdentity: a.PeerIdentity, AddedAt: noon}); err != nil {
		t.Fatal(err)
	}
}

func newNetwork() *network {
	return &network{at: map[string]*Relay{}, down: map[string]bool{}, reply: map[string]int{}, got: map[string][]int64{}, tries: map[string]int{}}
}

// running runs r until the test's bubble ends.
func running(t *testing.T, r *Relay) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { r.Run(ctx) })
	t.Cleanup(func() { cancel(); wg.Wait() })
}

func report(at int64) inbox.PresenceEntry {
	return inbox.PresenceEntry{Present: true, PresentUntilMs: at + 1_800_000, LastInputAtMs: at - 1000, ObservedAtMs: at}
}

func observed(entries []inbox.PresenceEntry) map[string]int64 {
	out := map[string]int64{}
	for _, e := range entries {
		out[e.Address] = e.ObservedAtMs
	}
	return out
}

func TestEachReportGoesToEveryPeerSignedAndAFailedOneUntilANewerReplacesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newNetwork()
		quiet := slog.New(slog.DiscardHandler)
		enoki := newNode(t, n, "enoki", quiet)
		cremini, shiitake := newNode(t, n, "cremini", quiet), newNode(t, n, "shiitake", quiet)
		introduce(t, enoki, cremini)
		introduce(t, enoki, shiitake)
		running(t, enoki.Relay)

		enoki.Share(report(1000))
		synctest.Wait()
		enoki.Share(report(2000))
		synctest.Wait()
		for _, host := range []string{"cremini", "shiitake"} {
			if got := n.kept(host); !slices.Equal(got, []int64{1000, 2000}) {
				t.Errorf("%s kept %v", host, got)
			}
		}

		n.set(func(n *network) { n.down["cremini"] = true })
		enoki.Share(report(3000))
		time.Sleep(time.Minute)
		synctest.Wait()
		enoki.Share(report(4000))
		synctest.Wait()
		n.set(func(n *network) { n.down["cremini"] = false })
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := n.kept("cremini"); !slices.Equal(got, []int64{4000}) {
			t.Errorf("once back, cremini kept %v", got)
		}
		if got := n.kept("shiitake"); !slices.Equal(got, []int64{3000, 4000}) {
			t.Errorf("shiitake kept %v", got)
		}
		if got := observed(cremini.Held()); got["enoki"] != 4000 {
			t.Errorf("cremini holds %v", got)
		}
	})
}

func TestAPeerThatLeavesIsNotTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newNetwork()
		quiet := slog.New(slog.DiscardHandler)
		enoki, cremini := newNode(t, n, "enoki", quiet), newNode(t, n, "cremini", quiet)
		introduce(t, enoki, cremini)
		running(t, enoki.Relay)
		n.set(func(n *network) { n.down["cremini"] = true })
		enoki.Share(report(1000))
		synctest.Wait()
		if _, err := enoki.store.Remove(cremini.ID); err != nil {
			t.Fatal(err)
		}
		n.set(func(n *network) { n.down["cremini"] = false })
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := n.kept("cremini"); len(got) != 0 {
			t.Errorf("a removed peer kept %v", got)
		}
	})
}

func TestEachAnswerOfAPeerIsTakenFinalOrRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newNetwork()
		l := &logs{}
		enoki := newNode(t, n, "enoki", slog.New(l))
		quiet := slog.New(slog.DiscardHandler)
		cremini := newNode(t, n, "cremini", quiet)
		introduce(t, enoki, cremini)
		running(t, enoki.Relay)
		tries := func() int {
			n.mu.Lock()
			defer n.mu.Unlock()
			got := n.tries["cremini"]
			n.tries["cremini"] = 0
			return got
		}

		// A refusal, whatever its status, is not tried again,
		// and the next report is.
		for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
			n.set(func(n *network) { n.reply["cremini"] = status })
			enoki.Share(report(int64(status) * 10))
			time.Sleep(time.Hour)
			synctest.Wait()
			if got := tries(); got != 1 {
				t.Errorf("HTTP %d: tried %d times", status, got)
			}
			enoki.Share(report(int64(status)*10 + 1))
			time.Sleep(time.Hour)
			synctest.Wait()
			if got := tries(); got != 1 {
				t.Errorf("HTTP %d, the next report: tried %d times", status, got)
			}
			if got := l.take(); len(got) != 1 {
				t.Errorf("HTTP %d, twice: logged %q", status, got)
			}
		}

		// A 5xx, and then no answer, are tried again until the peer takes it.
		n.set(func(n *network) { n.reply["cremini"] = http.StatusBadGateway })
		enoki.Share(report(5000))
		time.Sleep(time.Minute)
		synctest.Wait()
		n.set(func(n *network) {
			n.reply["cremini"] = 0
			n.down["cremini"] = true
		})
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := n.kept("cremini"); len(got) != 0 {
			t.Errorf("kept %v while failing", got)
		}
		n.set(func(n *network) { n.down["cremini"] = false })
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := n.kept("cremini"); !slices.Equal(got, []int64{5000}) {
			t.Errorf("once back, kept %v", got)
		}
		if got := l.take(); len(got) != 1 {
			t.Errorf("failing, and then unreachable: logged %q", got)
		}
	})
}

// signed is report as from sends it.
func signed(t *testing.T, from node, report inbox.PresenceEntry) inbox.PeerPresenceRequest {
	t.Helper()
	data, _ := json.Marshal(report)
	sig, err := from.signer.Sign(PresenceMessage(from.ID, data))
	if err != nil {
		t.Fatal(err)
	}
	return inbox.PeerPresenceRequest{From: from.ID, Report: data, Signature: sig}
}

func TestAReportIsKeptOnlyFromAPeerByItsKeyAndWhenNewer(t *testing.T) {
	n := newNetwork()
	quiet := slog.New(slog.DiscardHandler)
	cremini := newNode(t, n, "cremini", quiet)
	enoki, shiitake, stranger := newNode(t, n, "enoki", quiet), newNode(t, n, "shiitake", quiet), newNode(t, n, "stranger", quiet)
	introduce(t, cremini, enoki)
	introduce(t, cremini, shiitake)
	held := func() map[string]int64 { return observed(cremini.Held()) }

	if err := cremini.Receive(signed(t, enoki, report(2000))); err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"enoki": 2000}
	if got := held(); !equal(got, want) {
		t.Fatalf("holds %v", got)
	}

	byShiitake := signed(t, shiitake, report(3000))
	byShiitake.From = enoki.ID
	tampered := signed(t, enoki, report(3000))
	tampered.Report = json.RawMessage(bytes.Replace(tampered.Report, []byte("3000"), []byte("3001"), 1))
	for name, req := range map[string]inbox.PeerPresenceRequest{
		"not a peer":           signed(t, stranger, report(3000)),
		"signed by another":    byShiitake,
		"changed after signed": tampered,
	} {
		if err := cremini.Receive(req); !errors.Is(err, ErrUnknownPeer) && !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: %v", name, err)
		}
		if got := held(); !equal(got, want) {
			t.Errorf("%s: holds %v", name, got)
		}
	}

	for name, req := range map[string]inbox.PeerPresenceRequest{
		"a replay": signed(t, enoki, report(2000)),
		"older":    signed(t, enoki, report(1000)),
	} {
		if err := cremini.Receive(req); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := held(); !equal(got, want) {
			t.Errorf("%s: holds %v", name, got)
		}
	}
}

func equal(a, b map[string]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestTheReportsHeldAreEachPeersLatestHoweverOldAndARemovedPeersGo(t *testing.T) {
	n := newNetwork()
	quiet := slog.New(slog.DiscardHandler)
	cremini := newNode(t, n, "cremini", quiet)
	enoki, shiitake := newNode(t, n, "enoki", quiet), newNode(t, n, "shiitake", quiet)
	introduce(t, cremini, enoki)
	introduce(t, cremini, shiitake)
	for _, r := range []inbox.PeerPresenceRequest{signed(t, enoki, report(1)), signed(t, shiitake, report(5000))} {
		if err := cremini.Receive(r); err != nil {
			t.Fatal(err)
		}
	}
	got := cremini.Held()
	slices.SortFunc(got, func(a, b inbox.PresenceEntry) int { return int(a.ObservedAtMs - b.ObservedAtMs) })
	wantEnoki, wantShiitake := report(1), report(5000)
	wantEnoki.Machine, wantEnoki.Address = enoki.ID, "enoki"
	wantShiitake.Machine, wantShiitake.Address = shiitake.ID, "shiitake"
	if !slices.Equal(got, []inbox.PresenceEntry{wantEnoki, wantShiitake}) {
		t.Errorf("holds %+v", got)
	}
	if _, err := cremini.store.Remove(enoki.ID); err != nil {
		t.Fatal(err)
	}
	if got := cremini.Held(); !slices.Equal(got, []inbox.PresenceEntry{wantShiitake}) {
		t.Errorf("after removing enoki, holds %+v", got)
	}
}
