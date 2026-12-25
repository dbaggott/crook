package webpush

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/push"
)

func raw(t *testing.T, s string) []byte {
	t.Helper()
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291, appendix A.
func TestSealsAsTheStandardSays(t *testing.T) {
	key, err := ecdh.P256().NewPrivateKey(raw(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := sealWith(key, raw(t, "DGv6ra1nlYgDCS1FRnbzlw"),
		raw(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"), raw(t, "BTBZMqHH6r4Tts7J_aSIgg"),
		[]byte("When I grow up, I want to be a watermelon"))
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if err != nil || b64.EncodeToString(got) != want {
		t.Errorf("sealed %s (%v), want %s", b64.EncodeToString(got), err, want)
	}
}

func TestTheAuthorizationIsSignedForThePushService(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	h, err := authorization(key, "https://web.push.apple.com", now)
	if err != nil {
		t.Fatal(err)
	}
	token, _, _ := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	parts := strings.Split(token, ".")
	sum, sig := sha256.Sum256([]byte(parts[0]+"."+parts[1])), raw(t, parts[2])
	if !ecdsa.Verify(&key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Error("the signature is not the key's")
	}
	var c struct {
		Aud, Sub string
		Exp      int64
	}
	if err := json.Unmarshal(raw(t, parts[1]), &c); err != nil || c.Aud != "https://web.push.apple.com" || c.Sub == "" || c.Exp <= now.Unix() || c.Exp > now.Add(24*time.Hour).Unix() {
		t.Errorf("claims %+v (%v)", c, err)
	}
}

// service is a push service that counts what it takes, by endpoint path.
type service struct {
	mu     sync.Mutex
	got    []string
	status int
}

func (s *service) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, r.URL.Path)
	return &http.Response{StatusCode: s.status, Body: io.NopCloser(strings.NewReader("why")), Header: http.Header{}, Request: r}, nil
}

func (s *service) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.got)
}

func (s *service) answer(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

func registration(t *testing.T, id string, quiet bool) inbox.WebRegisterRequest {
	t.Helper()
	browser, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signing, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := signing.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return inbox.WebRegisterRequest{Browser: id, Endpoint: "https://web.push.apple.com/" + id, PublicKey: browser.PublicKey().Bytes(), Auth: make([]byte, 16), SigningKey: key, Quiet: quiet}
}

func item(agent, id, request string) inbox.Item {
	return inbox.Item{ID: agent + ":" + id, Agent: inbox.Agent{Name: agent, Title: "Fix it"}, Request: request, Asks: []inbox.Ask{{Text: "Which?"}}}
}

func list(items ...inbox.Item) push.Cards { return push.Cards{Items: items, Whole: true} }

type world struct {
	*Pusher
	service *service
	path    string
	held    []inbox.PresenceEntry
	peers   map[string]bool
}

// in runs f with a pusher that runs, in a bubble of its own clock.
func in(t *testing.T, f func(*testing.T, *world)) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{service: &service{status: 201}, path: filepath.Join(t.TempDir(), "browsers.json"), peers: map[string]bool{}}
		w.open(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { w.Run(ctx); close(done) }()
		defer func() { cancel(); <-done }()
		f(t, w)
	})
}

func (w *world) open(t *testing.T) {
	t.Helper()
	p, err := Open(w.path, "mac.example.ts.net", &http.Client{Transport: w.service}, func() []inbox.PresenceEntry { return w.held },
		func(a string) bool { return w.peers[a] }, time.Now, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	w.Pusher = p
}

func (w *world) register(t *testing.T, quiet bool, from string) {
	t.Helper()
	r := registration(t, "phone", quiet)
	if err := Check(r); err != nil {
		t.Fatal(err)
	}
	if err := w.Register(r, from); err != nil {
		t.Fatal(err)
	}
}

func (w *world) want(t *testing.T, n int, when string) {
	t.Helper()
	synctest.Wait()
	if got := w.service.count(); got != n {
		t.Errorf("%s: %d notifications, want %d", when, got, n)
	}
}

func TestARequestAlertsOnce(t *testing.T) {
	in(t, func(t *testing.T, w *world) {
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
		w.register(t, false, "")
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
		w.want(t, 0, "a card there before the browser registered")
		w.Listed(list(item("1-1", "w2:turn", "1-1:w2")))
		w.want(t, 1, "a new request")
		w.Listed(list())
		w.Listed(list(item("1-1", "w3:turn", "1-1:w2")))
		w.want(t, 1, "the request repeated")
		w.Listed(list(item("1-1", "3:blocked-a", "")))
		w.want(t, 2, "a prompt")
		w.Listed(list())
		w.want(t, 2, "no card")
		w.Listed(list(item("1-1", "3:blocked-a", "")))
		w.want(t, 3, "the prompt again")
		w.Listed(list(item("1-1", "w4:turn", "1-1:w2")))
		w.want(t, 3, "the request repeated after a prompt")
	})
}

func TestSkippedKindsSendNothing(t *testing.T) {
	of := func(request string, kinds ...string) inbox.Item {
		it := item("1-1", request+":turn", "1-1:"+request)
		it.Asks = nil
		for _, k := range kinds {
			it.Asks = append(it.Asks, inbox.Ask{Kind: k, Text: "Which?"})
		}
		return it
	}
	in(t, func(t *testing.T, w *world) {
		r := registration(t, "phone", false)
		r.SkipKinds = []string{inbox.KindDone, inbox.KindMerge}
		register := func() {
			t.Helper()
			if err := w.Register(r, ""); err != nil {
				t.Fatal(err)
			}
		}
		register()
		w.Listed(list(of("w1", inbox.KindDone, inbox.KindMerge)))
		w.want(t, 0, "only skipped kinds")
		both := of("w2", inbox.KindDone, inbox.KindQuestion)
		both.Asks[1].Text = "Which database?"
		w.Listed(list(both))
		w.want(t, 1, "a question beside a skipped kind")
		if got := w.notice(both, w.browsers[0]).Body; got != "Which database? (+1 more)" {
			t.Errorf("it says %q", got)
		}
		w.Listed(list(of("w3", "new-kind")))
		w.want(t, 2, "a kind it did not name")
		w.Listed(list(of("w4", inbox.KindDone)))
		w.open(t)
		r.SkipKinds = nil
		register()
		w.Listed(list(of("w4", inbox.KindDone)))
		if now, later := w.due(); len(now) != 0 || later {
			t.Errorf("no longer skipped, after a restart: due %v, later %v", now, later)
		}
	})
	in(t, func(t *testing.T, w *world) {
		r := registration(t, "phone", false)
		r.SkipKinds = []string{inbox.KindDone}
		if err := w.Register(r, ""); err != nil {
			t.Fatal(err)
		}
		w.Listed(list(of("w1", inbox.KindDone)))
		r.SkipKinds = nil
		if err := w.Register(r, ""); err != nil {
			t.Fatal(err)
		}
		w.Listed(list(of("w1", inbox.KindDone)))
		w.want(t, 0, "a card skipped before it wanted every kind")
		w.Listed(list(of("w2", inbox.KindDone)))
		w.want(t, 1, "the next")
	})
}

func TestARestartAlertsForNothingAgain(t *testing.T) {
	in(t, func(t *testing.T, w *world) {
		w.register(t, false, "")
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
		w.want(t, 1, "a new request")
		w.open(t)
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1"), item("2-1", "w1:turn", "2-1:w1")))
		if now, _ := w.due(); len(now) != 1 || now[0].item.Agent.Name != "2-1" {
			t.Errorf("due after a restart: %v", now)
		}
		if info, err := os.Stat(w.path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("the file with the keys: %v, %v", info.Mode(), err)
		}
	})
}

func TestQuietWaitsUntilTheOperatorIsAway(t *testing.T) {
	present := func(ago, lasts time.Duration) inbox.PresenceEntry {
		now := time.Now()
		return inbox.PresenceEntry{Present: true, LastInputAtMs: now.Add(-ago).UnixMilli(), PresentUntilMs: now.Add(lasts).UnixMilli(), ObservedAtMs: now.UnixMilli()}
	}
	for name, c := range map[string]struct {
		leave func(*world)
		after time.Duration
	}{
		"at this machine, and locks it": {func(w *world) {
			w.Present(inbox.PresenceEntry{ObservedAtMs: time.Now().UnixMilli() + 1, Locked: true, LastInputAtMs: time.Now().UnixMilli()})
		}, 0},
		"goes idle": {func(w *world) {
			w.Present(inbox.PresenceEntry{ObservedAtMs: time.Now().UnixMilli() + 1, LastInputAtMs: time.Now().UnixMilli()})
		}, AwayAfter},
		"the machine stops reporting": {func(*world) {}, 30 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(t *testing.T, w *world) {
				w.Present(present(0, 30*time.Minute))
				w.register(t, true, "")
				w.Listed(list(item("1-1", "w1:turn", "1-1:w1"), item("2-1", "w1:turn", "2-1:w1")))
				w.want(t, 0, "while at the computer")
				w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
				c.leave(w)
				if c.after > 0 {
					time.Sleep(c.after - time.Second)
					w.want(t, 0, "not yet away")
				}
				time.Sleep(time.Second + holdPoll)
				w.want(t, 1, "away, with one card still waiting")
			})
		})
	}
	t.Run("at a peer", func(t *testing.T) {
		in(t, func(t *testing.T, w *world) {
			e := present(0, time.Minute)
			e.Machine, e.Address = "p", "laptop.example.ts.net"
			w.held, w.peers[e.Address] = []inbox.PresenceEntry{e}, true
			w.register(t, true, "")
			w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
			w.want(t, 0, "while at the peer")
			time.Sleep(time.Minute + holdPoll)
			w.want(t, 1, "once its report ran out")
		})
	})
	t.Run("a browser that is not quiet", func(t *testing.T) {
		in(t, func(t *testing.T, w *world) {
			w.Present(present(0, 30*time.Minute))
			w.register(t, false, "")
			w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
			w.want(t, 1, "while at the computer")
		})
	})
}

func TestAFailedPushIsTriedAgain(t *testing.T) {
	in(t, func(t *testing.T, w *world) {
		w.register(t, false, "")
		w.service.answer(500)
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
		w.want(t, 1, "the first try")
		w.service.answer(201)
		time.Sleep(time.Minute)
		w.want(t, 2, "the second, which worked")
	})
}

func TestManyCardsThatFailTogetherAreOneFailure(t *testing.T) {
	in(t, func(t *testing.T, w *world) {
		w.register(t, false, "")
		w.service.answer(500)
		w.Listed(list(item("1-1", "a", ""), item("2-1", "a", ""), item("3-1", "a", ""), item("4-1", "a", ""), item("5-1", "a", "")))
		w.want(t, 5, "the first try")
		w.service.answer(201)
		time.Sleep(2 * holdPoll)
		w.want(t, 10, "the second")
	})
}

func TestQuietHoldsAcrossARestart(t *testing.T) {
	in(t, func(t *testing.T, w *world) {
		now := time.Now()
		w.peers["laptop.example.ts.net"] = true
		w.held = []inbox.PresenceEntry{{Machine: "p", Address: "laptop.example.ts.net", Present: true, PresentUntilMs: now.Add(30 * time.Minute).UnixMilli(), ObservedAtMs: now.UnixMilli()}}
		w.register(t, true, "")
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
		w.want(t, 0, "while at the peer")
		w.held = nil
		w.open(t)
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
		if now, later := w.due(); len(now) != 0 || !later {
			t.Errorf("after a restart, due %v, later %v", now, later)
		}
	})
}

func TestARefusedPushIsNotTriedAgain(t *testing.T) {
	in(t, func(t *testing.T, w *world) {
		w.register(t, false, "")
		w.service.answer(403)
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
		time.Sleep(time.Hour)
		w.want(t, 1, "a refused push")
	})
}

func TestABrowserThatLeftIsDropped(t *testing.T) {
	in(t, func(t *testing.T, w *world) {
		w.register(t, false, "")
		w.service.answer(410)
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
		w.want(t, 1, "the first push")
		w.Listed(list(item("1-1", "w2:turn", "1-1:w2")))
		time.Sleep(time.Hour)
		w.want(t, 1, "after it was dropped")
	})
}

func TestARemovedPeersPageGetsNothing(t *testing.T) {
	in(t, func(t *testing.T, w *world) {
		w.peers["laptop.example.ts.net"] = true
		w.register(t, false, "laptop.example.ts.net")
		w.Listed(list(item("1-1", "w1:turn", "1-1:w1")))
		w.want(t, 1, "while it is a peer")
		delete(w.peers, "laptop.example.ts.net")
		w.Listed(list(item("1-1", "w2:turn", "1-1:w2")))
		w.want(t, 1, "once it is none")
	})
}

func TestOnlyPushServicesAreEndpoints(t *testing.T) {
	r := registration(t, "phone", false)
	for endpoint, ok := range map[string]bool{
		"https://web.push.apple.com/a":                       true,
		"https://fcm.googleapis.com/fcm/send/a":              true,
		"https://updates.push.services.mozilla.com/wpush/v2": true,
		"http://web.push.apple.com/a":                        false,
		"https://web.push.apple.com:8443/a":                  false,
		"https://web.push.apple.com.evil.example/a":          false,
		"https://evilpush.apple.com.example/a":               false,
		"https://127.0.0.1/a":                                false,
	} {
		r.Endpoint = endpoint
		if err := Check(r); (err == nil) != ok {
			t.Errorf("%s: %v", endpoint, err)
		}
	}
}

func TestALongCardFitsAPush(t *testing.T) {
	p := &Pusher{machine: "mac.example.ts.net"}
	it := item("1-1", "w1:turn", "")
	it.Agent.Title, it.Asks[0].Text = strings.Repeat("\u0001", 5000), strings.Repeat("\u0001", 5000)
	plain, err := json.Marshal(p.notice(it, &browser{}))
	if err != nil {
		t.Fatal(err)
	}
	r := registration(t, "phone", false)
	if _, err := seal(r.PublicKey, r.Auth, plain); err != nil {
		t.Error(err)
	}
}

func TestAnErrorKeepsTheEndpointSecret(t *testing.T) {
	p := &Pusher{client: &http.Client{Transport: failing{}}, now: time.Now}
	err := p.post(t.Context(), send{&browser{WebRegisterRequest: registration(t, "phone", false)}, item("1-1", "w1:turn", "")})
	if err == nil || strings.Contains(err.Error(), "phone") {
		t.Errorf("error %v", err)
	}
}

type failing struct{}

func (failing) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("no network") }
