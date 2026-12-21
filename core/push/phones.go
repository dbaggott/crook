package push

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/tink-crypto/tink-go/v2/keyset"
)

// Check reports why r can't be registered, if it can't.
func Check(r inbox.RegisterRequest) error {
	if r.Phone == "" || r.Token == "" {
		return errors.New("the registration lacks the phone's id or push token")
	}
	_, err := Seal(r.PublicKey, nil)
	return err
}

// CheckRoster reports why r can't be kept, if it can't.
func CheckRoster(r inbox.RosterRequest) error {
	if r.Phone == "" {
		return errors.New("the roster lacks the phone's id")
	}
	for _, p := range r.Peers {
		if p.ID == "" || p.Address == "" {
			return errors.New("a machine in the roster lacks its id or address")
		}
		if _, err := keyset.ReadWithNoSecrets(keyset.NewBinaryReader(bytes.NewReader(p.PublicKey))); err != nil {
			return fmt.Errorf("the public key of machine %s in the roster is not valid: %w", p.ID, err)
		}
	}
	return nil
}

// ErrUnknownPhone is a roster from a phone that is not registered.
var ErrUnknownPhone = errors.New("the phone is not registered")

// Phones are the registered phones, each with the roster it sent last, kept
// in a file that only this user can read. They are all that the server
// stores, apart from its identity.
type Phones struct {
	path string

	mu  sync.Mutex
	all []phone
}

// phone is a registered phone, and its roster once it has sent one.
type phone struct {
	inbox.RegisterRequest
	Roster *roster `json:"roster,omitempty"`
}

// roster is a phone's latest roster, and when it arrived.
type roster struct {
	Peers []inbox.Peer `json:"peers"`
	At    time.Time    `json:"at"`
}

// phonesFile is the file's form. A file of the branch's earlier design has
// more fields, which are ignored.
type phonesFile struct {
	Phones []phone `json:"phones"`
}

// OpenPhones returns the phones kept in the file at path, none when there is
// no file. With an error it returns none, and the app registers its phone
// again when it is next opened.
func OpenPhones(path string) (*Phones, error) {
	p := &Phones{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	var f phonesFile
	if err := json.Unmarshal(data, &f); err != nil {
		return p, fmt.Errorf("%s: %w", path, err)
	}
	p.all = f.Phones
	return p, nil
}

// Register adds r's phone, or replaces its registration and keeps its roster.
// On an error nothing changes.
func (p *Phones) Register(r inbox.RegisterRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := slices.Clone(p.all)
	switch i := p.index(r.Phone); {
	case i < 0:
		next = append(next, phone{RegisterRequest: r})
	case next[i].Token == r.Token && slices.Equal(next[i].PublicKey, r.PublicKey):
		return nil
	default:
		next[i].RegisterRequest = r
	}
	return p.replace(next)
}

// SetRoster keeps r as its phone's roster, which arrived at at, in place of
// the one before. It refuses one from a phone that is not registered with
// ErrUnknownPhone. On an error nothing changes.
func (p *Phones) SetRoster(r inbox.RosterRequest, at time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := p.index(r.Phone)
	if i < 0 {
		return ErrUnknownPhone
	}
	next := slices.Clone(p.all)
	next[i].Roster = &roster{Peers: r.Peers, At: at}
	return p.replace(next)
}

// Peers returns the machines in every phone's roster, once each by id,
// without self, this machine's id. Where two rosters give one machine
// different addresses or keys, the roster that arrived last wins.
func (p *Phones) Peers(self string) []inbox.Peer {
	p.mu.Lock()
	var rosters []*roster
	for _, ph := range p.all {
		if ph.Roster != nil {
			rosters = append(rosters, ph.Roster)
		}
	}
	p.mu.Unlock()
	slices.SortStableFunc(rosters, func(a, b *roster) int { return a.At.Compare(b.At) })
	byID := map[string]inbox.Peer{}
	for _, r := range rosters {
		for _, peer := range r.Peers {
			byID[peer.ID] = peer
		}
	}
	delete(byID, self)
	peers := slices.Collect(maps.Values(byID))
	slices.SortFunc(peers, func(a, b inbox.Peer) int { return strings.Compare(a.ID, b.ID) })
	return peers
}

// Unregister drops the phone with this id, and its roster, if there is one.
func (p *Phones) Unregister(id string) error {
	return p.drop(func(ph phone) bool { return ph.Phone == id })
}

// dropToken drops the phone with this push token, and its roster, unless it
// has registered with another since.
func (p *Phones) dropToken(token string) error {
	return p.drop(func(ph phone) bool { return ph.Token == token })
}

// index returns the place of the phone with this id, or -1. The caller holds
// mu.
func (p *Phones) index(id string) int {
	return slices.IndexFunc(p.all, func(ph phone) bool { return ph.Phone == id })
}

func (p *Phones) drop(which func(phone) bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(p.all), which)
	if len(next) == len(p.all) {
		return nil
	}
	return p.replace(next)
}

func (p *Phones) list() []inbox.RegisterRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	all := make([]inbox.RegisterRequest, len(p.all))
	for i, ph := range p.all {
		all[i] = ph.RegisterRequest
	}
	return all
}

// replace saves next as the phones, and keeps them once that worked. The
// caller holds mu.
func (p *Phones) replace(next []phone) error {
	if err := p.save(next); err != nil {
		return err
	}
	p.all = next
	return nil
}

// save replaces the file whole with all.
func (p *Phones) save(all []phone) error {
	data, err := json.Marshal(phonesFile{all})
	if err != nil {
		return err
	}
	dir := filepath.Dir(p.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// CreateTemp's file is readable by this user only.
	next, err := os.CreateTemp(dir, filepath.Base(p.path)+".*")
	if err != nil {
		return err
	}
	_, err = next.Write(data)
	if err = errors.Join(err, next.Close()); err == nil {
		err = os.Rename(next.Name(), p.path)
	}
	if err != nil {
		os.Remove(next.Name())
	}
	return err
}
