// Package webpush notifies the browsers that run crook's web app of the cards
// that start to wait, through each browser maker's push service, encrypted so
// that only that browser can read them. Unlike the Android app, a browser must
// show every push it gets, so this side decides which card alerts and when.
package webpush

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/push"
	"github.com/dbaggott/crook/core/statefile"
)

const (
	// AwayAfter is how long after the last input at a computer its operator
	// counts as away, the Android app's default.
	AwayAfter = 5 * time.Minute
	// holdPoll is how often what is held back or failed is looked at again.
	holdPoll = 5 * time.Second
	// presencePoll is how often the peers' presence reports are kept otherwise.
	presencePoll = time.Minute
	// firstPause and maxPause bound the waits between the tries to reach a
	// browser that failed.
	firstPause = 5 * time.Second
	maxPause   = 5 * time.Minute
	// sendTimeout bounds one send.
	sendTimeout = 15 * time.Second
	// keep is how long a push service holds a push for a browser it can't
	// reach.
	keep = 24 * time.Hour
	// forget is how long a request that left the list is remembered, since the
	// agent may repeat its asks once its background work ends.
	forget = 7 * 24 * time.Hour
	// maxTitle and maxBody are the longest that a notification's lines are
	// sent, in characters.
	maxTitle = 80
	maxBody  = 300
)

// services are the hosts of the browsers' push services, a leading dot for
// any host beneath it: a registration can't have this machine send elsewhere.
var services = []string{".push.apple.com", "fcm.googleapis.com", ".push.services.mozilla.com", ".notify.windows.com"}

// Notice is a push's content, which the web app's service worker shows.
type Notice struct {
	Machine string `json:"machine"`
	// Agent names the agent, whose earlier notification this one replaces.
	Agent string `json:"agent"`
	Card  string `json:"card"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// told is what a browser was last told of an agent: its last request, and the
// card it has now that belongs to none.
type told struct {
	Request string    `json:"request,omitempty"`
	Card    string    `json:"card,omitempty"`
	At      time.Time `json:"at"`
}

// of reports whether t is of it.
func (t told) of(it inbox.Item) bool {
	if it.Request != "" {
		return t.Request == it.Request
	}
	return t.Card == it.ID
}

// with returns t once told of it.
func (t told) with(it inbox.Item, now time.Time) told {
	t.At = now
	if it.Request != "" {
		t.Request = it.Request
	} else {
		t.Card = it.ID
	}
	return t
}

// browser is one registered browser.
type browser struct {
	inbox.WebRegisterRequest
	// Peer is the address of the peer whose page registered it, empty for this
	// machine's own.
	Peer string `json:"peer,omitempty"`
	// Told is by agent.
	Told map[string]told `json:"told"`

	// retryAt and pause are of the last send, when that failed.
	retryAt time.Time
	pause   time.Duration
}

// skips reports whether b wants no notification of it.
func (b *browser) skips(it inbox.Item) bool {
	return !slices.ContainsFunc(it.Asks, func(a inbox.Ask) bool { return !slices.Contains(b.SkipKinds, a.Kind) })
}

// browsersFile is the file's form.
type browsersFile struct {
	Browsers []*browser `json:"browsers"`
	// Presence are the last reports by machine, this one's under the empty
	// name: after a restart, the peers' next ones can be minutes away.
	Presence map[string]inbox.PresenceEntry `json:"presence,omitempty"`
}

// Pusher keeps the registered browsers and notifies them.
type Pusher struct {
	path    string
	machine string
	client  *http.Client
	// held returns the latest presence report of each peer.
	held func() []inbox.PresenceEntry
	// peer reports whether a machine at this address is a peer.
	peer func(address string) bool
	now  func() time.Time
	log  *slog.Logger
	// wake holds at most one pending look at what is due.
	wake chan struct{}

	mu       sync.Mutex
	browsers []*browser
	// cards are the last list's, nil before the first.
	cards []inbox.Item
	// presence are the last reports, as the file has them.
	presence map[string]inbox.PresenceEntry
}

// Open returns the pusher of machine, which keeps its browsers in the file at
// path. With an error it has none, and each registers again when its page is
// opened.
func Open(path, machine string, client *http.Client, held func() []inbox.PresenceEntry, peer func(string) bool, now func() time.Time, log *slog.Logger) (*Pusher, error) {
	p := &Pusher{path: path, machine: machine, client: client, held: held, peer: peer, now: now, log: log, wake: make(chan struct{}, 1), presence: map[string]inbox.PresenceEntry{}}
	var f browsersFile
	if err := statefile.Read(path, &f); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return p, err
	}
	p.browsers = f.Browsers
	maps.Copy(p.presence, f.Presence)
	return p, nil
}

// Check reports why r can't be registered, if it can't.
func Check(r inbox.WebRegisterRequest) error {
	if r.Browser == "" {
		return errors.New("the registration lacks the browser's id")
	}
	u, err := url.Parse(r.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !slices.ContainsFunc(services, func(s string) bool {
		return u.Hostname() == s || strings.HasPrefix(s, ".") && strings.HasSuffix(u.Hostname(), s)
	}) {
		return errors.New("the registration's endpoint is not that of a push service crook knows")
	}
	if len(r.Auth) != 16 {
		return errors.New("the browser's secret is not valid")
	}
	if _, err := parseKey(r.SigningKey); err != nil {
		return err
	}
	_, err = seal(r.PublicKey, r.Auth, nil)
	return err
}

// Register adds or replaces a browser, whose page is that of the peer at
// address from, or this machine's own when that is empty. A new one is told of
// no card there is already, since its operator is looking at them.
func (p *Pusher) Register(r inbox.WebRegisterRequest, from string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := &browser{WebRegisterRequest: r, Peer: from, Told: map[string]told{}}
	i := slices.IndexFunc(p.browsers, func(b *browser) bool { return b.Browser == r.Browser })
	if i >= 0 {
		next.Told = p.browsers[i].Told
	} else {
		for _, it := range p.cards {
			next.Told[it.Agent.Name] = told{}.with(it, p.now())
		}
	}
	all := slices.Clone(p.browsers)
	if i >= 0 {
		all[i] = next
	} else {
		all = append(all, next)
	}
	return p.replace(all)
}

// Unregister drops a browser.
func (p *Pusher) Unregister(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.drop(func(b *browser) bool { return b.Browser == id })
}

func (p *Pusher) drop(which func(*browser) bool) error {
	next := slices.DeleteFunc(slices.Clone(p.browsers), which)
	if len(next) == len(p.browsers) {
		return nil
	}
	return p.replace(next)
}

// replace saves all as the browsers, and keeps them once that worked. The
// caller holds mu.
func (p *Pusher) replace(all []*browser) error {
	if err := statefile.Write(p.path, browsersFile{all, p.presence}); err != nil {
		return err
	}
	p.browsers = all
	return nil
}

func (p *Pusher) save() {
	if err := statefile.Write(p.path, browsersFile{p.browsers, p.presence}); err != nil {
		p.log.Warn("could not save what the browsers were told", "error", err)
	}
}

// Listed has the browsers told of each card of c that they were not told of. One
// that a browser skips counts as told, so that it sends nothing later either,
// when the browser no longer skips it.
func (p *Pusher) Listed(c push.Cards) {
	p.mu.Lock()
	defer p.mu.Unlock()
	listed := map[string]string{}
	for _, it := range c.Items {
		listed[it.Agent.Name] = it.ID
	}
	changed := false
	// A card that could not be read may still be there.
	if c.Whole {
		for _, b := range p.browsers {
			for agent, t := range b.Told {
				id, there := listed[agent]
				switch {
				case !there && (t.Request == "" || p.now().Sub(t.At) > forget):
					delete(b.Told, agent)
				case t.Card != "" && t.Card != id:
					t.Card = ""
					b.Told[agent] = t
				default:
					continue
				}
				changed = true
			}
		}
	}
	for _, b := range p.browsers {
		for _, it := range c.Items {
			if t := b.Told[it.Agent.Name]; b.skips(it) && !t.of(it) {
				b.Told[it.Agent.Name] = t.with(it, p.now())
				changed = true
			}
		}
	}
	if changed {
		p.save()
	}
	p.cards = c.Items
	if p.cards == nil {
		p.cards = []inbox.Item{}
	}
	p.look()
}

// Present keeps own, this machine's latest presence report.
func (p *Pusher) Present(own inbox.PresenceEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keepPresence(own)
	p.look()
}

func (p *Pusher) look() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// keepPresence keeps each report that is newer than the one kept of its
// machine. The caller holds mu.
func (p *Pusher) keepPresence(reports ...inbox.PresenceEntry) {
	changed := false
	for _, e := range reports {
		if was, ok := p.presence[e.Machine]; !ok || e.ObservedAtMs > was.ObservedAtMs {
			p.presence[e.Machine] = e
			changed = true
		}
	}
	if changed && len(p.browsers) > 0 {
		p.save()
	}
}

// quiet reports whether someone is at a computer. The caller holds mu.
func (p *Pusher) quiet() bool {
	p.keepPresence(p.held()...)
	now := p.now().UnixMilli()
	for machine, e := range p.presence {
		switch {
		case machine != "" && !p.peer(e.Address):
		case e.Present && e.PresentUntilMs > now,
			!e.Present && !e.Locked && e.LastInputAtMs+AwayAfter.Milliseconds() > now:
			return true
		}
	}
	return false
}

// send is one notice for one browser.
type send struct {
	to   *browser
	item inbox.Item
}

// due returns what to send now, and whether anything else waits for a later
// look.
func (p *Pusher) due() (now []send, later bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	quiet := p.quiet()
	for _, b := range p.browsers {
		if b.Peer != "" && !p.peer(b.Peer) {
			continue
		}
		wait := b.Quiet && quiet || p.now().Before(b.retryAt)
		for _, it := range p.cards {
			switch {
			case b.Told[it.Agent.Name].of(it), b.skips(it):
			case wait:
				later = true
			default:
				now = append(now, send{b, it})
			}
		}
	}
	return now, later
}

// Run sends what is due until ctx ends.
func (p *Pusher) Run(ctx context.Context) {
	for {
		sends, later := p.due()
		var wg sync.WaitGroup
		for _, s := range sends {
			wg.Go(func() { p.deliver(ctx, s) })
		}
		wg.Wait()
		// What was sent may have failed.
		wait := presencePoll
		if later || len(sends) > 0 {
			wait = holdPoll
		}
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		case <-time.After(wait):
		}
	}
}

// deliver sends s once, and keeps what came of it.
func (p *Pusher) deliver(ctx context.Context, s send) {
	err := p.post(ctx, s)
	if ctx.Err() != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case err == nil:
		s.to.retryAt, s.to.pause = time.Time{}, 0
	case errors.Is(err, push.ErrUnregistered):
		p.log.Info("dropped a browser that no longer takes notifications")
		if err := p.drop(func(b *browser) bool { return b == s.to }); err != nil {
			p.log.Warn("could not save the registered browsers", "error", err)
		}
		return
	case errors.Is(err, push.ErrRefused):
		p.log.Warn("a push service refused a notification; not trying again", "error", err)
	default:
		if s.to.pause == 0 {
			p.log.Warn("could not notify a browser; trying again", "error", err)
		}
		// The cards of one look fail together, as one failure.
		if !p.now().Before(s.to.retryAt) {
			s.to.pause = min(max(2*s.to.pause, firstPause), maxPause)
			s.to.retryAt = p.now().Add(s.to.pause)
		}
		return
	}
	s.to.Told[s.item.Agent.Name] = s.to.Told[s.item.Agent.Name].with(s.item, p.now())
	p.save()
}

func (p *Pusher) post(ctx context.Context, s send) error {
	plain, err := json.Marshal(p.notice(s.item, s.to))
	if err != nil {
		return err
	}
	body, err := seal(s.to.PublicKey, s.to.Auth, plain)
	if err != nil {
		return fmt.Errorf("%w: %w", push.ErrRefused, err)
	}
	key, err := parseKey(s.to.SigningKey)
	if err != nil {
		return fmt.Errorf("%w: %w", push.ErrRefused, err)
	}
	u, err := url.Parse(s.to.Endpoint)
	if err != nil {
		return fmt.Errorf("%w: the endpoint is not valid", push.ErrRefused)
	}
	auth, err := authorization(key, u.Scheme+"://"+u.Host, p.now())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.to.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", fmt.Sprint(int(keep.Seconds())))
	req.Header.Set("Urgency", "high")
	// A newer push of the agent takes the place of one not yet delivered.
	topic := sha256.Sum256([]byte(p.machine + "/" + s.item.Agent.Name))
	req.Header.Set("Topic", b64.EncodeToString(topic[:24]))
	resp, err := p.client.Do(req)
	if err != nil {
		// Its text has the endpoint, which is a secret.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return fmt.Errorf("could not reach %s: %w", u.Host, err)
	}
	defer resp.Body.Close()
	why, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	switch c := resp.StatusCode; {
	case c < 300:
		return nil
	case c == http.StatusNotFound || c == http.StatusGone:
		return push.ErrUnregistered
	case c >= 300 && c < 500 && c != http.StatusTooManyRequests:
		return fmt.Errorf("%w: %s answered HTTP %d: %s", push.ErrRefused, u.Host, c, why)
	default:
		return fmt.Errorf("%s answered HTTP %d: %s", u.Host, c, why)
	}
}

// notice is what b's notification of it says: the first ask that b wants to know
// of, and how many more there are.
func (p *Pusher) notice(it inbox.Item, b *browser) Notice {
	a := it.Agent
	title := a.Title
	for _, or := range []string{a.Where, a.Folder, a.Harness, "An agent"} {
		if title == "" {
			title = or
		}
	}
	first := max(0, slices.IndexFunc(it.Asks, func(a inbox.Ask) bool { return !slices.Contains(b.SkipKinds, a.Kind) }))
	text, more := strings.TrimSpace(it.Asks[first].Text), ""
	if n := len(it.Asks) - 1; n > 0 {
		more = fmt.Sprintf(" (+%d more)", n)
	}
	return Notice{Machine: strings.ToLower(p.machine), Agent: a.Name, Card: it.ID, Title: cut(title, maxTitle), Body: cut(text, maxBody) + more}
}

func cut(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}
