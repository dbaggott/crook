package push

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/presence"
)

const machine = "enoki.tail1234.ts.net"

// fakeFirebase keeps the messages it was handed. It fails each that refuse
// returns an error for.
type fakeFirebase struct {
	mu     sync.Mutex
	got    []Message
	refuse func(m Message) error
}

func (f *fakeFirebase) Send(_ context.Context, m Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse != nil {
		if err := f.refuse(m); err != nil {
			return err
		}
	}
	f.got = append(f.got, m)
	return nil
}

func (f *fakeFirebase) setRefuse(refuse func(m Message) error) {
	f.mu.Lock()
	f.refuse = refuse
	f.mu.Unlock()
}

// take returns the messages handed since the last take.
func (f *fakeFirebase) take() []Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	got := f.got
	f.got = nil
	return got
}

type harness struct {
	*Pusher
	fcm  *fakeFirebase
	path string
	ph   testPhone
	time *int64
}

// start runs a pusher with ph registered until the test's bubble ends. Call
// it inside synctest.Test.
func start(t *testing.T, ph testPhone) harness {
	t.Helper()
	return startReading(t, ph, nil)
}

// startReading is start with a pusher that publishes what read says of
// whether someone is at the machine, as the server has it publish.
func startReading(t *testing.T, ph testPhone, read presence.Reader) harness {
	t.Helper()
	return startWith(t, ph, read, nil)
}

// startWith is startReading with a pusher whose cards carry the peers'
// presence that held returns.
func startWith(t *testing.T, ph testPhone, read presence.Reader, held func() []inbox.PresenceEntry) harness {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state", "phones.json")
	phones, err := OpenPhones(path)
	if err != nil {
		t.Fatal(err)
	}
	fcm := &fakeFirebase{}
	log := slog.New(slog.DiscardHandler)
	p := NewPusher(phones, fcm, machine, held, log)
	if err := p.Register(ph.RegisterRequest); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { p.Run(ctx) })
	if read != nil {
		wg.Go(func() { presence.Watch(ctx, read, func(r presence.Report) { p.Present(r.Entry()) }, log) })
	}
	t.Cleanup(func() { cancel(); wg.Wait() })
	clock := int64(1_800_000_000_000)
	return harness{p, fcm, path, ph, &clock}
}

// list publishes items, with the agents unread that may still have their card,
// as a list a second after the last, and returns what each send that came of it told the phone.
func (h harness) list(t *testing.T, items []inbox.Item, unread ...string) []string {
	t.Helper()
	*h.time += 1000
	h.Listed(cards(items, unread...), *h.time)
	synctest.Wait()
	return h.told(t)
}

// cards are items with the agents unread that may still have their card.
func cards(items []inbox.Item, unread ...string) Cards {
	return Cards{Items: items, Whole: len(unread) == 0, MayBe: func(it inbox.Item) bool { return slices.Contains(unread, it.Agent.Name) }}
}

// told returns what the messages sent since the last call told the phone:
// `card <id>`, with ` unread` when its card says so, ending in ! when sent at
// high priority, `gone <agent>`, `facts
// <agent>`, `current <agents>`, or `present until <+ms> input
// <-ms>` or `away input <-ms>`, with ` locked` when it says so.
func (h harness) told(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, m := range h.fcm.take() {
		if m.Token != h.ph.Token {
			t.Errorf("sent to %q", m.Token)
		}
		e := h.ph.event(t, m.Data)
		if e.Machine != machine || e.ObservedAtMs == 0 {
			t.Errorf("event %+v", e)
		}
		var s string
		switch e.Kind {
		case inbox.EventCard:
			s = "card " + e.Card.ID
			if e.Card.Unread {
				s += " unread"
			}
		case inbox.EventCurrent:
			slices.Sort(e.Agents)
			s = fmt.Sprintf("current %v", e.Agents)
		case inbox.EventPresence:
			s = fmt.Sprintf("away input %+d", e.LastInputAtMs-e.ObservedAtMs)
			if *e.Present {
				s = fmt.Sprintf("present until %+d input %+d", e.PresentUntilMs-e.ObservedAtMs, e.LastInputAtMs-e.ObservedAtMs)
			}
			if e.Locked {
				s += " locked"
			}
		default:
			s = e.Kind + " " + e.Agent
		}
		if m.High {
			s += "!"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func want(t *testing.T, name string, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s: told %q, want %q", name, got, want)
	}
}

// card returns the card of agent with this turn, changed.
func card(agent, turn string, change ...func(*inbox.Item)) inbox.Item {
	it := inbox.Item{
		ID:    inbox.ItemID(agent, turn, "card"),
		Agent: inbox.Agent{Name: agent, Integration: "herdr", Pid: 101, Address: "at " + agent, Where: "orchard / 1", Title: "orchard", Harness: "claude-code", Status: "done"},
		Asks: []inbox.Ask{{Key: "q", Kind: inbox.KindQuestion, Text: "Keep the old flag?\nIt is unused.", Actions: []inbox.Action{
			{ID: "reply", Label: "Reply", Kind: inbox.ActionEffect, Input: inbox.InputText},
		}}},
		Actions: []inbox.Action{
			{ID: "jump", Label: "Jump", Kind: inbox.ActionNavigate, Target: &inbox.Target{Terminal: "at " + agent}},
			{ID: inbox.ActDismiss, Label: "Dismiss", Kind: inbox.ActionEffect},
		},
		Source: inbox.SourceReport,
	}
	for _, c := range change {
		c(&it)
	}
	return it
}

func withFacts(facts ...string) func(*inbox.Item) {
	return func(it *inbox.Item) {
		it.Asks[0].Subject = &inbox.Subject{URL: "https://github.com/o/r/pull/5", Kind: inbox.SubjectGitHubPR}
		for _, f := range facts {
			it.Asks[0].Subject.Facts = append(it.Asks[0].Subject.Facts, inbox.Fact{Name: "checks", Value: f})
		}
	}
}

func TestPublishesEachChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		want(t, "the first list", h.list(t, []inbox.Item{card("101-5", "w1"), card("102-5", "w1")}),
			"card 101-5:w1:card!", "card 102-5:w1:card!", "current [101-5 102-5]")
		want(t, "the same list", h.list(t, []inbox.Item{card("101-5", "w1"), card("102-5", "w1")}))
		want(t, "another card of an agent", h.list(t, []inbox.Item{card("101-5", "w2"), card("102-5", "w1")}), "card 101-5:w2:card!")
		want(t, "facts read", h.list(t, []inbox.Item{card("101-5", "w2", withFacts("pending")), card("102-5", "w1")}), "facts 101-5")
		want(t, "facts that changed", h.list(t, []inbox.Item{card("101-5", "w2", withFacts("passed")), card("102-5", "w1")}), "facts 101-5")
		cmd := func(it *inbox.Item) { it.Asks[0].Command = "gh pr merge 5" }
		want(t, "a command that changed", h.list(t, []inbox.Item{card("101-5", "w2", withFacts("passed"), cmd), card("102-5", "w1")}), "facts 101-5")
		want(t, "an agent with no card", h.list(t, []inbox.Item{card("101-5", "w2", withFacts("passed"), cmd)}), "gone 102-5")
		kept := card("101-5", "w2", withFacts("passed"), cmd)
		want(t, "an agent that could not be read, its card kept", h.list(t, []inbox.Item{kept}, "101-5"))
		unread := func(it *inbox.Item) { it.Unread = true }
		want(t, "an unread card", h.list(t, []inbox.Item{kept, card("102-5", "w3", unread)}, "102-5"), "card 102-5:w3:card unread!")
		want(t, "a new agent", h.list(t, []inbox.Item{card("103-5", "w1")}), "card 103-5:w1:card!", "gone 101-5", "gone 102-5")
	})
}

// readings returns a reader that gives what set last gave it.
func readings(first presence.Reading) (presence.Reader, func(presence.Reading)) {
	var mu sync.Mutex
	now := first
	read := func(context.Context) (presence.Reading, error) {
		mu.Lock()
		defer mu.Unlock()
		return now, nil
	}
	return read, func(r presence.Reading) {
		mu.Lock()
		now = r
		mu.Unlock()
	}
}

func TestTellsWhetherSomeoneIsAtTheMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		read, set := readings(presence.Reading{Idle: time.Second})
		h := startReading(t, newPhone(t, "p"), read)
		synctest.Wait()
		want(t, "at the start", h.told(t), "present until +1800000 input -1000")
		set(presence.Reading{Idle: time.Second, Locked: true})
		time.Sleep(presence.ReadEvery)
		synctest.Wait()
		want(t, "a lock", h.told(t), "away input -1000 locked")
	})
}

func TestACardCarriesTheLatestPresence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		read, set := readings(presence.Reading{Idle: time.Second})
		h := startReading(t, newPhone(t, "p"), read)
		synctest.Wait()
		reports := h.fcm.take()
		set(presence.Reading{Idle: time.Second, Locked: true})
		time.Sleep(presence.ReadEvery)
		synctest.Wait()
		reports = append(reports, h.fcm.take()...)
		if len(reports) != 2 {
			t.Fatalf("%d presence events", len(reports))
		}
		last := h.ph.event(t, reports[1].Data)
		*h.time += 1000
		h.Listed(cards([]inbox.Item{card("101-5", "w1")}), *h.time)
		synctest.Wait()
		got := h.fcm.take()
		if len(got) != 2 {
			t.Fatalf("%d events for the first list", len(got))
		}
		for _, m := range got {
			e := h.ph.event(t, m.Data)
			if e.Kind != inbox.EventCard {
				if e.Presence != nil {
					t.Errorf("a %s event carries %+v", e.Kind, e.Presence)
				}
				continue
			}
			want := []inbox.PresenceEntry{{Present: *last.Present, PresentUntilMs: last.PresentUntilMs, LastInputAtMs: last.LastInputAtMs, Locked: last.Locked, ObservedAtMs: last.ObservedAtMs}}
			if !slices.Equal(e.Presence, want) {
				t.Errorf("the card carries %+v, want %+v", e.Presence, want)
			}
		}
	})
}

func TestARetriedCardCarriesTheReportOfItsTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		read, set := readings(presence.Reading{Idle: time.Second})
		h := startReading(t, newPhone(t, "p"), read)
		synctest.Wait()
		h.fcm.take()
		h.fcm.setRefuse(func(m Message) error {
			if m.High {
				return errors.New("Firebase is down")
			}
			return nil
		})
		*h.time += 1000
		h.Listed(cards([]inbox.Item{card("101-5", "w1")}), *h.time)
		synctest.Wait()
		set(presence.Reading{Idle: time.Second, Locked: true})
		time.Sleep(presence.ReadEvery)
		synctest.Wait()
		h.fcm.setRefuse(nil)
		time.Sleep(time.Hour)
		synctest.Wait()
		var lock, sent inbox.Event
		for _, m := range h.fcm.take() {
			switch e := h.ph.event(t, m.Data); e.Kind {
			case inbox.EventPresence:
				lock = e
			case inbox.EventCard:
				sent = e
			}
		}
		if len(sent.Presence) != 1 || !sent.Presence[0].Locked || sent.Presence[0].ObservedAtMs != lock.ObservedAtMs {
			t.Errorf("the card carries %+v, after the lock %+v", sent.Presence, lock)
		}
	})
}

// peerReport is the report of peer n, observed at observed.
func peerReport(n int, observed int64) inbox.PresenceEntry {
	return inbox.PresenceEntry{
		Present: true, PresentUntilMs: observed + 1_800_000, LastInputAtMs: observed - 1000, ObservedAtMs: observed,
		Machine: fmt.Sprintf("%032x", n), Address: fmt.Sprintf("peer-%d.tail1234.ts.net", n),
	}
}

func TestACardCarriesEachPeersReportHeldHoweverOld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		peers := []inbox.PresenceEntry{peerReport(1, 1), peerReport(2, 1_700_000_000_000)}
		read, _ := readings(presence.Reading{Idle: time.Second})
		h := startWith(t, newPhone(t, "p"), read, func() []inbox.PresenceEntry { return slices.Clone(peers) })
		h.list(t, nil)
		*h.time += 1000
		h.Listed(cards([]inbox.Item{card("101-5", "w1")}), *h.time)
		synctest.Wait()
		got := h.fcm.take()
		if len(got) != 1 {
			t.Fatalf("%d messages", len(got))
		}
		e := h.ph.event(t, got[0].Data)
		if len(e.Presence) != 3 || e.Presence[0].Machine != "" || !slices.Equal(e.Presence[1:], []inbox.PresenceEntry{peers[1], peers[0]}) {
			t.Errorf("the card carries %+v", e.Presence)
		}
	})
}

func TestPeersReportsThatDoNotFitGoOldestFirstAndTheCardIsSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var peers []inbox.PresenceEntry
		for i := range 100 {
			peers = append(peers, peerReport(i, 1_700_000_000_000+int64(i)))
		}
		read, _ := readings(presence.Reading{Idle: time.Second})
		h := startWith(t, newPhone(t, "p"), read, func() []inbox.PresenceEntry { return slices.Clone(peers) })
		h.list(t, nil)
		*h.time += 1000
		long := func(it *inbox.Item) { it.Asks[0].Text = strings.Repeat("long text ", 500) }
		h.Listed(cards([]inbox.Item{card("101-5", "w1", long)}), *h.time)
		synctest.Wait()
		got := h.fcm.take()
		if len(got) != 1 || size(got[0]) > maxPayload {
			t.Fatalf("%d messages", len(got))
		}
		e := h.ph.event(t, got[0].Data)
		n := len(e.Presence) - 1
		if n < 1 || n >= len(peers) || e.Presence[0].Machine != "" {
			t.Fatalf("the card carries %d peers' reports, after its own %+v", n, e.Presence[0])
		}
		for i, p := range e.Presence[1:] {
			if p != peers[len(peers)-1-i] {
				t.Errorf("report %d is %+v, not the next newest", i, p)
			}
		}
	})
}

func TestACardBeforeAnyReportCarriesNoPresence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		*h.time += 1000
		h.Listed(cards([]inbox.Item{card("101-5", "w1")}), *h.time)
		synctest.Wait()
		for _, m := range h.fcm.take() {
			if e := h.ph.event(t, m.Data); e.Presence != nil {
				t.Errorf("a %s event carries %+v", e.Kind, e.Presence)
			}
		}
	})
}

func TestNoKeyQueuesNoPresence(t *testing.T) {
	phones, err := OpenPhones(filepath.Join(t.TempDir(), "phones.json"))
	if err != nil {
		t.Fatal(err)
	}
	p := NewPusher(phones, nil, machine, nil, slog.New(slog.DiscardHandler))
	if err := p.Register(newPhone(t, "p").RegisterRequest); err != nil {
		t.Fatal(err)
	}
	p.Present(inbox.PresenceEntry{Present: true, PresentUntilMs: 2, LastInputAtMs: 1, ObservedAtMs: 1})
	if len(p.queue) != 0 {
		t.Errorf("queued %d sends", len(p.queue))
	}
}

// A phone takes away the notification of each agent that `current` leaves out, so
// it waits for a list that has read them all.
func TestCurrentComesOnceWithTheFirstWholeList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		want(t, "the first list", h.list(t, []inbox.Item{card("101-5", "w1")}, "104-5"), "card 101-5:w1:card!")
		want(t, "the first whole list", h.list(t, []inbox.Item{card("101-5", "w1"), card("104-5", "w1")}), "card 104-5:w1:card!", "current [101-5 104-5]")
		want(t, "the next one", h.list(t, []inbox.Item{card("101-5", "w1"), card("104-5", "w1")}))
	})
}

func TestAFailedSendIsTriedAgainAndHoldsUpNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		h.list(t, nil)
		down := errors.New("Firebase is down")
		h.fcm.setRefuse(func(m Message) error {
			if m.High && h.ph.event(t, m.Data).Card.Agent.Name == "101-5" {
				return down
			}
			return nil
		})
		want(t, "one send failing", h.list(t, []inbox.Item{card("101-5", "w1"), card("102-5", "w1")}), "card 102-5:w1:card!")
		time.Sleep(time.Minute)
		synctest.Wait()
		want(t, "still failing", h.told(t))
		h.fcm.setRefuse(nil)
		time.Sleep(time.Hour)
		synctest.Wait()
		want(t, "once Firebase is back", h.told(t), "card 101-5:w1:card!")
	})
}

func TestANewerEventOfItsAgentEndsARetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		h.list(t, []inbox.Item{card("101-5", "w1")})
		h.fcm.setRefuse(func(Message) error { return errors.New("Firebase is down") })
		h.list(t, []inbox.Item{card("101-5", "w2")})
		h.list(t, nil)
		h.fcm.setRefuse(nil)
		time.Sleep(time.Hour)
		synctest.Wait()
		want(t, "a card, then gone", h.told(t), "gone 101-5")
	})
}

func TestOnlyAFactsEventEndsTheRetryOfAFactsEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		h.list(t, []inbox.Item{card("101-5", "w1")})
		h.fcm.setRefuse(func(Message) error { return errors.New("Firebase is down") })
		h.list(t, []inbox.Item{card("101-5", "w1", withFacts("pending"))})
		h.list(t, []inbox.Item{card("101-5", "w2", withFacts("pending"))})
		h.fcm.setRefuse(nil)
		time.Sleep(time.Hour)
		synctest.Wait()
		want(t, "facts, then a card", h.told(t), "facts 101-5", "card 101-5:w2:card!")

		h.fcm.setRefuse(func(Message) error { return errors.New("Firebase is down") })
		h.list(t, []inbox.Item{card("101-5", "w2", withFacts("passed"))})
		h.list(t, []inbox.Item{card("101-5", "w2", withFacts("failed"))})
		h.fcm.setRefuse(nil)
		time.Sleep(time.Hour)
		synctest.Wait()
		want(t, "facts, then facts", h.told(t), "facts 101-5")
	})
}

func TestAnUnregisteredPhoneIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		h.fcm.setRefuse(func(Message) error { return ErrUnregistered })
		h.list(t, []inbox.Item{card("101-5", "w1")})
		if kept := h.phones.list(); len(kept) != 0 {
			t.Errorf("kept %+v", kept)
		}
	})
}

func TestARefusedSendOrADroppedPhoneEndsTheRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		h.list(t, nil)
		tries := 0
		h.fcm.setRefuse(func(Message) error { tries++; return fmt.Errorf("%w: HTTP 400", ErrRefused) })
		h.list(t, []inbox.Item{card("101-5", "w1")})
		time.Sleep(time.Hour)
		synctest.Wait()
		if tries != 1 {
			t.Errorf("a refused send was tried %d times", tries)
		}

		tries = 0
		h.fcm.setRefuse(func(Message) error { tries++; return errors.New("Firebase is down") })
		h.list(t, []inbox.Item{card("101-5", "w2")})
		if err := h.Unregister("p"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if tries != 1 {
			t.Errorf("a dropped phone's send was tried %d times", tries)
		}
	})
}

func TestNoKeyNoSends(t *testing.T) {
	p := NewPusher(&Phones{}, nil, machine, nil, slog.New(slog.DiscardHandler))
	p.Listed(cards([]inbox.Item{card("101-5", "w1")}), 1)
	p.Run(t.Context())
}

func TestRegistering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		renewed := h.ph.RegisterRequest
		renewed.Token = "renewed"
		if err := h.Register(renewed); err != nil {
			t.Fatal(err)
		}
		if kept := h.phones.list(); len(kept) != 1 || kept[0].Token != "renewed" {
			t.Errorf("after registering again, kept %+v", kept)
		}
		reopened, err := OpenPhones(h.path)
		if err != nil || len(reopened.list()) != 1 {
			t.Errorf("the file has %+v (%v)", reopened.list(), err)
		}
		if err := h.Unregister("p"); err != nil {
			t.Fatal(err)
		}
		h.list(t, []inbox.Item{card("101-5", "w1")})
		if got := h.fcm.take(); len(got) != 0 {
			t.Errorf("a phone that unregistered was sent %d", len(got))
		}
		if reopened, _ := OpenPhones(h.path); len(reopened.list()) != 0 {
			t.Errorf("the file keeps %+v", reopened.list())
		}
	})
}

func TestAFailedSaveChangesNothing(t *testing.T) {
	dir := t.TempDir()
	phones, err := OpenPhones(filepath.Join(dir, "phones.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := phones.Register(newPhone(t, "p").RegisterRequest); err == nil {
		t.Fatal("saved into a folder it cannot write")
	}
	if kept := phones.list(); len(kept) != 0 {
		t.Errorf("kept %+v after a failed save", kept)
	}
}

func TestAnEarlierFormatIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phones.json")
	reg := newPhone(t, "p").RegisterRequest
	old, _ := json.Marshal(map[string]any{"revision": 5, "phones": []any{map[string]any{
		"phone": reg.Phone, "token": reg.Token, "public_key": reg.PublicKey, "cards": map[string]any{"101-5:w1:card": map[string]any{"brought": true}},
	}}})
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	phones, err := OpenPhones(path)
	if err != nil || len(phones.list()) != 1 || phones.list()[0].Token != reg.Token {
		t.Errorf("read %+v (%v)", phones.list(), err)
	}
}

func TestThePhonesFileIsTheUsersAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := start(t, newPhone(t, "p"))
		info, err := os.Stat(h.path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("mode %v (%v), want 0600", info.Mode(), err)
		}
		left, _ := os.ReadDir(filepath.Dir(h.path))
		if len(left) != 1 {
			t.Errorf("%d files left beside it", len(left)-1)
		}
	})
}

// size is what Firebase counts of a message.
func size(m Message) int { return len(DataKey) + len(m.Data) }

func TestAnEventFits(t *testing.T) {
	ask := strings.Repeat("Keep the old flag?\n", 53) + "Or drop it?"
	length := utf8.RuneCountInString
	asks := func(it *inbox.Item) string {
		var b strings.Builder
		for _, a := range it.Asks {
			b.WriteString(a.Text)
		}
		return b.String()
	}
	buttons := func(it *inbox.Item) int {
		n := len(it.Actions)
		for _, a := range it.Asks {
			n += len(a.Actions)
		}
		return n
	}
	for name, c := range map[string]struct {
		change func(*inbox.Item)
		check  func(c *inbox.Item) bool
	}{
		"an ask within the limit is whole, without what the app alone shows": {
			func(it *inbox.Item) {
				it.Asks[0].Text = ask
				withFacts("passed")(it)
				it.Asks[0].Command = "gh pr merge 5"
			},
			func(c *inbox.Item) bool {
				return c.Asks[0].Text == ask && c.Asks[0].Subject == nil && c.Asks[0].Command == "" && buttons(c) == 2
			},
		},
		"long texts are cut": {
			func(it *inbox.Item) {
				long := strings.Repeat("long text ", 500)
				it.Agent.Title, it.Agent.Where, it.Asks[0].Text, it.Actions[1].Label = long, long, long, long
			},
			func(c *inbox.Item) bool {
				return length(c.Agent.Title) == 40 && length(c.Agent.Where) == 40 && length(c.Actions[0].Label) == 40 &&
					length(c.Asks[0].Text) == 1024 && strings.HasSuffix(c.Asks[0].Text, "…")
			},
		},
		"long choices go before the buttons do": {
			func(it *inbox.Item) {
				for i := range 30 {
					it.Asks[0].Options = append(it.Asks[0].Options, inbox.Option{Label: fmt.Sprint(i, strings.Repeat(" a long choice", 12))})
				}
			},
			func(c *inbox.Item) bool {
				return len(c.Asks[0].Options) == 0 && c.Asks[0].Text != "" && buttons(c) == 2
			},
		},
		"many long asks are cut together": {
			func(it *inbox.Item) {
				for i := range 8 {
					it.Asks = append(it.Asks, inbox.Ask{Key: fmt.Sprint("q", i), Kind: inbox.KindQuestion, Text: strings.Repeat("Which one? ", 40), Actions: []inbox.Action{}})
				}
			},
			func(c *inbox.Item) bool { return len(c.Asks) == 9 && length(asks(c)) <= 1024 && buttons(c) == 2 },
		},
		"a long ask in a three-byte script is cut further": {
			func(it *inbox.Item) { it.Asks[0].Text = strings.Repeat("旗", 1500) },
			func(c *inbox.Item) bool {
				n := length(c.Asks[0].Text)
				return n > 500 && n < 1024 && buttons(c) == 2
			},
		},
		"an unread card cut to fit stays unread": {
			func(it *inbox.Item) {
				it.Unread = true
				for i := range 100 {
					it.Asks[0].Actions = append(it.Asks[0].Actions, inbox.Action{ID: fmt.Sprintf("option-%d-ecd9ce7a", i), Label: strings.Repeat("An option ", 4), Kind: inbox.ActionEffect})
				}
			},
			func(c *inbox.Item) bool { return c.Unread && buttons(c) == 0 },
		},
		"what names the agent, its request and its old name go along": {
			func(it *inbox.Item) {
				it.Agent.Folder = "/src/" + strings.Repeat("deep/", 60) + "api"
				it.Request, it.Digest = "101-5:w1", "5d1e7c42"
				it.Former = &inbox.Former{ID: "109-5:7:w1:card", Agent: "109-5", Request: "109-5:7:w1"}
			},
			func(c *inbox.Item) bool {
				return c.Agent.Name == "101-5" && c.Agent.Integration == "herdr" && strings.HasSuffix(c.Agent.Folder, "/deep/api") && len(c.Agent.Folder) < 200 &&
					c.Request == "101-5:w1" && c.Digest == "5d1e7c42" && c.Former != nil && c.Former.Request == "109-5:7:w1"
			},
		},
		"buttons that do not fit go": {
			func(it *inbox.Item) {
				for i := range 100 {
					it.Asks[0].Actions = append(it.Asks[0].Actions, inbox.Action{ID: fmt.Sprintf("option-%d-ecd9ce7a", i), Label: strings.Repeat("An option ", 4), Kind: inbox.ActionEffect})
				}
			},
			func(c *inbox.Item) bool {
				return c.Asks[0].Text == "Keep the old flag?\nIt is unused." && buttons(c) == 0
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				read, _ := readings(presence.Reading{Idle: time.Second})
				h := startReading(t, newPhone(t, "p"), read)
				h.list(t, nil)
				*h.time += 1000
				h.Listed(cards([]inbox.Item{card("101-5", "w1", c.change)}), *h.time)
				synctest.Wait()
				got := h.fcm.take()
				if len(got) != 1 || size(got[0]) > maxPayload {
					t.Fatalf("%d messages, the first of %d bytes", len(got), size(got[0]))
				}
				e := h.ph.event(t, got[0].Data)
				if !c.check(e.Card) {
					t.Errorf("sent %+v", *e.Card)
				}
				if len(e.Presence) != 1 {
					t.Errorf("sent the presence %+v", e.Presence)
				}
			})
		})
	}
}

func TestThePayloadShowsNothingInTheClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := newPhone(t, "other")
		h := start(t, newPhone(t, "p"))
		h.Listed(cards([]inbox.Item{card("101-5", "w1")}), 1)
		synctest.Wait()
		for _, m := range h.fcm.take() {
			sealed, err := base64.StdEncoding.DecodeString(m.Data)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{"Keep the old flag?", "orchard", machine, "101-5:w1:card"} {
				if bytes.Contains(sealed, []byte(secret)) || strings.Contains(m.Data, secret) {
					t.Errorf("the payload shows %q", secret)
				}
			}
			if _, err := other.open(t, sealed); err == nil {
				t.Error("another phone's key opens it")
			}
		}
	})
}

// eventSchema compiles protocol/event.schema.json, with the schema it refers
// to.
func eventSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	var id string
	for _, name := range []string{"event", "item-list"} {
		data, err := os.ReadFile("../../protocol/" + name + ".schema.json")
		if err != nil {
			t.Fatal(err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		fid, _ := doc.(map[string]any)["$id"].(string)
		if err := c.AddResource(fid, doc); err != nil {
			t.Fatal(err)
		}
		if name == "event" {
			id = fid
		}
	}
	s, err := c.Compile(id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEventsFollowTheSchema(t *testing.T) {
	schema := eventSchema(t)
	synctest.Test(t, func(t *testing.T) {
		read, set := readings(presence.Reading{Idle: time.Second})
		h := startReading(t, newPhone(t, "p"), read)
		synctest.Wait()
		set(presence.Reading{Idle: time.Second, Locked: true})
		time.Sleep(presence.ReadEvery)
		synctest.Wait()
		var events []inbox.Event
		for _, m := range h.fcm.take() {
			events = append(events, h.ph.event(t, m.Data))
		}
		for _, items := range [][]inbox.Item{
			{card("101-5", "w1"), card("102-5", "w1")},
			{card("101-5", "w1", withFacts("passed"))},
		} {
			*h.time += 1000
			h.Listed(cards(items), *h.time)
			synctest.Wait()
			for _, m := range h.fcm.take() {
				events = append(events, h.ph.event(t, m.Data))
			}
		}
		kinds := map[string]bool{}
		for _, e := range events {
			kinds[e.Kind] = true
			data, _ := json.Marshal(e)
			v, _ := jsonschema.UnmarshalJSON(bytes.NewReader(data))
			if err := schema.Validate(v); err != nil {
				t.Errorf("%v\n%s", err, data)
			}
		}
		if len(kinds) != 5 {
			t.Errorf("only kinds %v", kinds)
		}
	})
}
