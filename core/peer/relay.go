package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/tink-crypto/tink-go/v2/tink"
)

// PresencePath is the path on a server of a peer's presence report.
const PresencePath = "/v3/peer/presence"

const (
	// firstPause and maxPause bound the waits between the tries of a send.
	firstPause = 2 * time.Second
	maxPause   = 5 * time.Minute
)

// Errors of what a peer signed that the receiver refuses.
var (
	ErrUnknownPeer  = errors.New("the sending machine is not a peer of this one")
	ErrBadSignature = errors.New("the signature is not the sending machine's")
)

// PresenceMessage is what the machine from signs to send report, a
// PresenceEntry's JSON, to its peers.
func PresenceMessage(from string, report []byte) []byte {
	return append([]byte("crook peer presence\n"+from+"\n"), report...)
}

// Relay sends this machine's presence reports to its peers, signed, and keeps
// the latest report each peer sent it, in memory only. It leaves deciding
// which reports still count to the phones.
type Relay struct {
	store  *Store
	self   string
	signer tink.Signer
	client *http.Client
	// port is the one each peer's server is published at.
	port int
	log  *slog.Logger
	// firstPause and maxPause are those of the package, but in tests.
	firstPause, maxPause time.Duration

	// wake holds at most one pending start of the queued sends.
	wake chan struct{}

	mu sync.Mutex
	// queue are the sends that Run has yet to start.
	queue []send
	// latest counts this machine's reports, so that a send can tell that a
	// newer one replaced it.
	latest int
	// held is the latest report from each peer, by its id.
	held map[string]inbox.PresenceEntry
	// logged is the kind of failure last logged of each peer, by its id and the
	// path sent to, so that a peer that keeps failing alike is logged once.
	logged map[string]string
}

// send is one report for one peer, the latest when it was queued.
type send struct {
	to   Peer
	body []byte
	n    int
}

// NewRelay returns the relay of the machine whose id is self, which signs
// with signer and keeps its peers in store, and reaches each peer's server at
// port with client.
func NewRelay(store *Store, self string, signer tink.Signer, client *http.Client, port int, log *slog.Logger) *Relay {
	return &Relay{
		store: store, self: self, signer: signer, client: client, port: port, log: log,
		firstPause: firstPause, maxPause: maxPause,
		wake:   make(chan struct{}, 1),
		held:   map[string]inbox.PresenceEntry{},
		logged: map[string]string{},
	}
}

// Share sends report, this machine's latest, to every peer, in place of any
// earlier report still being sent.
func (r *Relay) Share(report inbox.PresenceEntry) {
	data, err := json.Marshal(report)
	if err == nil {
		var sig []byte
		if sig, err = r.signer.Sign(PresenceMessage(r.self, data)); err == nil {
			data, err = json.Marshal(inbox.PeerPresenceRequest{From: r.self, Report: data, Signature: sig})
		}
	}
	var peers []Peer
	if err == nil {
		peers, err = r.store.List()
	}
	if err != nil {
		r.log.Warn("could not send this machine's presence to its peers", "error", err)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.latest++
	for _, p := range peers {
		r.queue = append(r.queue, send{p, data, r.latest})
	}
	if len(r.queue) > 0 {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

// Run sends what Share queues, each send on its own so that a peer that fails
// or hangs holds up no other, until ctx ends.
func (r *Relay) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
		r.mu.Lock()
		queue := r.queue
		r.queue = nil
		r.mu.Unlock()
		for _, s := range queue {
			wg.Go(func() { r.deliver(ctx, s) })
		}
	}
}

// deliver sends s, trying again with growing pauses until the peer answers,
// a newer report replaces it, the peer leaves the peers, or ctx ends. A peer
// that refuses it is not tried again: the next report tries it.
func (r *Relay) deliver(ctx context.Context, s send) {
	pause := r.firstPause
	for {
		if !r.isLatest(s) {
			return
		}
		var answer inbox.ActResult
		status, err := r.post(ctx, s.to, PresencePath, s.body, &answer)
		switch {
		case err == nil && status == http.StatusOK:
			r.logOnce(s.to, PresencePath, "", "")
			return
		case err == nil && status < 500:
			// A crook older than the peer presence refuses it as it refuses
			// any request without the operator's login.
			r.logOnce(s.to, PresencePath, fmt.Sprint(status), "a peer refused this machine's presence: upgrade crook on it, or, if crook peer ls on either machine lacks the other, introduce them again",
				"status", status, "answer", answer.Message)
			return
		case err == nil:
			err = fmt.Errorf("HTTP %d", status)
		}
		if ctx.Err() != nil {
			return
		}
		r.logOnce(s.to, PresencePath, "unreachable", "could not send this machine's presence to a peer; trying again", "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(2*pause, r.maxPause)
	}
}

// logOnce logs msg of peer p, with args, unless the last send to path on p
// that failed was logged with the same kind. An empty kind is a send that
// worked, which logs nothing.
func (r *Relay) logOnce(p Peer, path, kind, msg string, args ...any) {
	r.mu.Lock()
	logged := r.logged[p.ID+path] == kind
	r.logged[p.ID+path] = kind
	r.mu.Unlock()
	if logged || kind == "" {
		return
	}
	args = append(args, "peer", p.ID, "address", p.Address)
	if kind == "unreachable" {
		r.log.Info(msg, args...)
	} else {
		r.log.Warn(msg, args...)
	}
}

// post sends body to path on p once, and returns the status of its answer,
// which it reads into answer where it can.
func (r *Relay) post(ctx context.Context, p Peer, path string, body []byte, answer any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURL(p.Address, r.port)+path, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(answer)
	return resp.StatusCode, nil
}

// isLatest reports whether s is still to be sent: the latest report, for a
// peer still kept at the same address.
func (r *Relay) isLatest(s send) bool {
	r.mu.Lock()
	latest := r.latest == s.n
	r.mu.Unlock()
	if !latest {
		return false
	}
	p, found, err := r.store.Get(s.to.ID)
	return err == nil && found && p.Address == s.to.Address
}

// verify returns why message is not one that the peer whose id is from signed
// with signature, or nil.
func (r *Relay) verify(from string, signature, message []byte) error {
	p, found, err := r.store.Get(from)
	switch {
	case err != nil:
		return err
	case !found:
		return ErrUnknownPeer
	case verify(p.PublicKey, signature, message) != nil:
		return ErrBadSignature
	}
	return nil
}

// Receive keeps the report in req when its machine is a peer, it is signed
// with that peer's key, and it is newer than the report held from that peer.
// A report that is not newer changes nothing, and is not refused, so that a
// retry of one whose answer was lost ends.
func (r *Relay) Receive(req inbox.PeerPresenceRequest) error {
	if err := r.verify(req.From, req.Signature, PresenceMessage(req.From, req.Report)); err != nil {
		return err
	}
	var e inbox.PresenceEntry
	dec := json.NewDecoder(bytes.NewReader(req.Report))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil || e.ObservedAtMs <= 0 || e.Machine != "" || e.Address != "" {
		return fmt.Errorf("%w: the report is not a presence report", ErrInvalid)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if held, ok := r.held[req.From]; !ok || e.ObservedAtMs > held.ObservedAtMs {
		r.held[req.From] = e
	}
	return nil
}

// Held returns the latest report held from each peer that is still kept,
// each with the peer's id and address. It forgets those of removed peers.
func (r *Relay) Held() []inbox.PresenceEntry {
	peers, err := r.store.List()
	if err != nil {
		r.log.Warn("could not read this machine's peers, so cards carry none of their presence", "error", err)
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := map[string]bool{}
	var out []inbox.PresenceEntry
	for _, p := range peers {
		kept[p.ID] = true
		if e, ok := r.held[p.ID]; ok {
			e.Machine, e.Address = p.ID, p.Address
			out = append(out, e)
		}
	}
	for id := range r.held {
		if !kept[id] {
			delete(r.held, id)
		}
	}
	return out
}
