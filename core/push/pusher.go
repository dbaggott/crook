package push

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/dbaggott/crook/core/inbox"
)

// Sender hands a message to Firebase.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

const (
	// firstPause and maxPause bound the waits between the tries of a send.
	firstPause = 2 * time.Second
	maxPause   = 5 * time.Minute
)

// Pusher publishes each change of an agent's card, and whether someone is at
// the machine, to every registered phone. It keeps the cards last published in
// memory and stores nothing.
type Pusher struct {
	phones *Phones
	// sender is nil on a machine with no usable key, which sends nothing.
	sender  Sender
	machine string
	// held returns the latest presence report held from each peer, and is nil
	// on a machine that holds none.
	held func() []inbox.PresenceEntry
	log  *slog.Logger
	// firstPause and maxPause are those of the package, but in tests.
	firstPause, maxPause time.Duration

	// wake holds at most one pending start of the queued sends.
	wake chan struct{}

	mu sync.Mutex
	// cards are the published cards by agent, nil before the first list.
	cards map[string]inbox.Item
	// whole is whether a list of every agent has been published.
	whole bool
	// queue are the sends that Run has yet to start.
	queue []delivery
	// latest counts the events of each stream, so that a send can tell that a
	// newer one replaced it.
	latest map[string]int
	// own is the machine's latest presence report, nil before the first.
	own *inbox.PresenceEntry
}

// delivery is one event for one phone, the latest of its stream when it was
// queued.
type delivery struct {
	phone  inbox.RegisterRequest
	event  inbox.Event
	stream string
	n      int
}

// NewPusher returns the pusher of the machine with this tailnet name, whose
// cards carry the peers' presence reports that held returns, unless held is
// nil. With a nil sender it keeps the phones that register and sends them
// nothing.
func NewPusher(phones *Phones, sender Sender, machine string, held func() []inbox.PresenceEntry, log *slog.Logger) *Pusher {
	return &Pusher{
		phones: phones, sender: sender, machine: machine, held: held, log: log,
		firstPause: firstPause, maxPause: maxPause,
		wake:   make(chan struct{}, 1),
		latest: map[string]int{},
	}
}

// Register adds or replaces a phone. It gets the events from now on: the app
// reads the list when it registers.
func (p *Pusher) Register(r inbox.RegisterRequest) error { return p.phones.Register(r) }

// Unregister drops a phone.
func (p *Pusher) Unregister(id string) error { return p.phones.Unregister(id) }

// Cards are the cards of a list to publish.
type Cards struct {
	Items []inbox.Item
	// Whole is whether every agent was read.
	Whole bool
	// MayBe reports whether an agent missing from Items may still have it, the
	// card last published for it, because it could not be read.
	MayBe func(it inbox.Item) bool
}

// Listed publishes what changed from the cards last published to c, as of
// time. It publishes nothing for an agent that could not be read. The first
// call publishes every card, and the first whole list also which agents have
// one.
func (p *Pusher) Listed(c Cards, time int64) {
	if p.sender == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.cards
	p.cards = map[string]inbox.Item{}
	var events []inbox.Event
	event := func(kind string) inbox.Event {
		return inbox.Event{ProtocolVersion: inbox.ProtocolVersion, Machine: p.machine, ObservedAtMs: time, Kind: kind}
	}
	for _, it := range c.Items {
		a := it.Agent.Name
		p.cards[a] = it
		was, had := before[a]
		switch {
		case !had || was.ID != it.ID:
			e := event(inbox.EventCard)
			e.Card = &it
			events = append(events, e)
		case !sameFacts(was, it):
			e := event(inbox.EventFacts)
			e.Agent = a
			events = append(events, e)
		}
	}
	for a, was := range before {
		if _, listed := p.cards[a]; listed {
			continue
		}
		if c.MayBe(was) {
			p.cards[a] = was
			continue
		}
		e := event(inbox.EventGone)
		e.Agent = a
		events = append(events, e)
	}
	if c.Whole && !p.whole {
		p.whole = true
		e := event(inbox.EventCurrent)
		e.Agents = slices.Collect(maps.Keys(p.cards))
		events = append(events, e)
	}
	p.queueLocked(events)
}

// Present publishes own, the machine's latest presence report, and keeps it
// for the card events sent from now on.
func (p *Pusher) Present(own inbox.PresenceEntry) {
	if p.sender == nil {
		return
	}
	e := inbox.Event{
		ProtocolVersion: inbox.ProtocolVersion, Machine: p.machine, ObservedAtMs: own.ObservedAtMs, Kind: inbox.EventPresence,
		Present: &own.Present, PresentUntilMs: own.PresentUntilMs, LastInputAtMs: own.LastInputAtMs, Locked: own.Locked,
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.own = &own
	p.queueLocked([]inbox.Event{e})
}

// queueLocked queues events for every phone, each the latest of its stream,
// and wakes Run. The caller holds mu.
func (p *Pusher) queueLocked(events []inbox.Event) {
	phones := p.phones.list()
	for _, e := range events {
		stream := streamOf(e)
		p.latest[stream]++
		for _, ph := range phones {
			p.queue = append(p.queue, delivery{ph, e, stream, p.latest[stream]})
		}
	}
	if len(p.queue) > 0 {
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
}

// streamOf names the events that replace each other: an agent's card and gone
// events, its facts events, and each other kind's events.
func streamOf(e inbox.Event) string {
	switch e.Kind {
	case inbox.EventCard:
		return "agent " + e.Card.Agent.Name
	case inbox.EventGone:
		return "agent " + e.Agent
	case inbox.EventFacts:
		return "facts " + e.Agent
	}
	return e.Kind
}

// sameFacts reports whether a and b, two lists' cards with one id, show the
// same commands, subjects, facts and buttons on their asks.
func sameFacts(a, b inbox.Item) bool {
	if len(a.Asks) != len(b.Asks) {
		return false
	}
	for i := range a.Asks {
		if a.Asks[i].Command != b.Asks[i].Command || !reflect.DeepEqual(a.Asks[i].Subject, b.Asks[i].Subject) ||
			!reflect.DeepEqual(a.Asks[i].Actions, b.Asks[i].Actions) {
			return false
		}
	}
	return true
}

// Run sends what Listed and Present queue, each send on its own so that one
// that fails or hangs holds up no other, until ctx ends.
func (p *Pusher) Run(ctx context.Context) {
	if p.sender == nil {
		return
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		}
		p.mu.Lock()
		queue := p.queue
		p.queue = nil
		p.mu.Unlock()
		for _, d := range queue {
			wg.Go(func() { p.deliver(ctx, d) })
		}
	}
}

// deliver sends d, trying again with growing pauses until it succeeds, a newer
// event of its stream replaces it, Firebase refuses it, its phone is dropped, or
// ctx ends. A phone that Firebase no
// longer has is dropped.
func (p *Pusher) deliver(ctx context.Context, d delivery) {
	s, err := newSealer(d.phone.PublicKey)
	if err != nil {
		p.log.Warn("could not seal an event for a phone", "error", err)
		return
	}
	e := d.event
	pause := p.firstPause
	for tries := 0; ; tries++ {
		if !p.isLatest(d) {
			return
		}
		data, err := p.sealed(s, e)
		if err != nil {
			p.log.Warn("could not send an event", "error", err)
			return
		}
		err = p.sender.Send(ctx, Message{Token: d.phone.Token, Data: data, High: e.Kind == inbox.EventCard})
		switch {
		case err == nil:
			return
		case errors.Is(err, ErrRefused):
			p.log.Warn("Firebase refused an event for a phone; not trying again", "kind", e.Kind, "error", err)
			return
		case errors.Is(err, ErrUnregistered):
			p.log.Info("dropped a phone that is no longer registered with Firebase")
			if err := p.phones.dropToken(d.phone.Token); err != nil {
				p.log.Warn("could not save the registered phones", "error", err)
			}
			return
		case tries == 0:
			p.log.Warn("could not send an event to a phone; trying again", "kind", e.Kind, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(2*pause, p.maxPause)
	}
}

// sealed returns e sealed by s as it is sent now: a card with the machine's
// latest presence report and then each peer's, the newest first, read at each
// try so that a send that is retried never carries a report older than one
// sent since, cut to fit.
func (p *Pusher) sealed(s sealer, e inbox.Event) (string, error) {
	if e.Card != nil {
		var reports []inbox.PresenceEntry
		p.mu.Lock()
		if p.own != nil {
			reports = append(reports, *p.own)
		}
		p.mu.Unlock()
		if p.held != nil {
			peers := p.held()
			slices.SortFunc(peers, func(a, b inbox.PresenceEntry) int { return cmp.Compare(b.ObservedAtMs, a.ObservedAtMs) })
			reports = append(reports, peers...)
		}
		e = s.withCard(e, *e.Card, reports)
	}
	return s.data(e)
}

// isLatest reports whether d is still to be sent: the latest of its stream,
// for a phone still registered with that token.
func (p *Pusher) isLatest(d delivery) bool {
	p.mu.Lock()
	latest := p.latest[d.stream] == d.n
	p.mu.Unlock()
	return latest && slices.ContainsFunc(p.phones.list(), func(ph inbox.RegisterRequest) bool { return ph.Token == d.phone.Token })
}
