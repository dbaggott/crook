// Package peer keeps this machine's peers, the operator's other machines that
// were introduced to it with `crook peer`, and the one-time invite that
// introduces one.
package peer

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/tink-crypto/tink-go/v2/keyset"
	"github.com/tink-crypto/tink-go/v2/signature"
)

// InviteLife is how long an invite can be accepted.
const InviteLife = 10 * time.Minute

// Peer is another machine that was introduced to this one.
type Peer struct {
	inbox.PeerIdentity
	AddedAt time.Time `json:"addedAt"`
}

// Store is this machine's peers and its open invite, each in a file that
// only this user can read. The server and the `crook peer` commands both
// change them, each under a lock on a file beside the peers.
type Store struct {
	peers, invite string
}

// Open returns the store whose peers are in the file at peers, and whose
// invite is in the file at invite. Neither needs to exist yet.
func Open(peers, invite string) *Store { return &Store{peers: peers, invite: invite} }

// openInvite is the invite file's form: what checks the secret, not the
// secret, and the machine the invite is bound to once one introduced itself.
type openInvite struct {
	SecretSHA256 []byte    `json:"secretSha256"`
	Address      string    `json:"address"`
	Expires      time.Time `json:"expires"`
	// Bound is the machine whose introduction the invite took, which alone
	// may repeat it or confirm it, and Committed whether its confirm kept it.
	Bound     *inbox.PeerIdentity `json:"bound,omitempty"`
	Committed bool                `json:"committed,omitempty"`
}

// peersFile is the peers file's form.
type peersFile struct {
	Peers []Peer `json:"peers"`
}

// Errors of a step of the handshake that the invite refuses.
var (
	ErrNoInvite    = errors.New("this machine has no open invite; run crook peer invite on it")
	ErrExpired     = errors.New("the invite has expired; run crook peer invite again")
	ErrWrongSecret = errors.New("the invite's secret does not match this machine's open invite")
	ErrTaken       = errors.New("the invite was taken by another machine; run crook peer invite again")
	ErrSignature   = errors.New("the confirm's signature does not match the machine that introduced itself")
	ErrRemoved     = errors.New("this invite's machine was kept and then removed here; run crook peer invite again")
	// ErrInvalid is an introduction whose machine can't be kept. It leaves
	// the invite as it was.
	ErrInvalid = errors.New("the introduction can't be kept")
)

// Check reports why id can't be kept as a peer, if it can't.
func Check(id inbox.PeerIdentity) error {
	if id.ID == "" || id.Address == "" {
		return errors.New("the machine's id or address is missing")
	}
	if _, err := keyset.ReadWithNoSecrets(keyset.NewBinaryReader(bytes.NewReader(id.PublicKey))); err != nil {
		return fmt.Errorf("the machine's public key is not valid: %w", err)
	}
	return nil
}

// List returns the peers, by id.
func (s *Store) List() ([]Peer, error) {
	var peers []Peer
	err := s.locked(func() error {
		var err error
		peers, err = s.read()
		return err
	})
	return peers, err
}

// Get returns the peer with this id, and whether there is one.
func (s *Store) Get(id string) (Peer, bool, error) {
	var p Peer
	var found bool
	err := s.locked(func() error {
		var err error
		p, found, err = s.get(id)
		return err
	})
	return p, found, err
}

// get is Get. The caller holds the lock.
func (s *Store) get(id string) (Peer, bool, error) {
	peers, err := s.read()
	if err != nil {
		return Peer{}, false, err
	}
	i := slices.IndexFunc(peers, func(p Peer) bool { return p.ID == id })
	if i < 0 {
		return Peer{}, false, nil
	}
	return peers[i], true, nil
}

// Add keeps p, in place of a peer with its id.
func (s *Store) Add(p Peer) error {
	return s.locked(func() error { return s.add(p) })
}

// Remove drops the peer with this id, and reports whether there was one.
func (s *Store) Remove(id string) (bool, error) {
	var found bool
	err := s.locked(func() error {
		peers, err := s.read()
		if err != nil {
			return err
		}
		next := slices.DeleteFunc(slices.Clone(peers), func(p Peer) bool { return p.ID == id })
		if found = len(next) < len(peers); !found {
			return nil
		}
		return s.write(next)
	})
	return found, err
}

// Invite opens an invite to this machine, whose identity is self at
// self.Address, in place of any open one, and returns its token. It lasts
// InviteLife from now.
func (s *Store) Invite(self inbox.PeerIdentity, now time.Time) (string, error) {
	raw := make([]byte, 32)
	rand.Read(raw)
	secret := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(secret))
	inv := openInvite{SecretSHA256: sum[:], Address: self.Address, Expires: now.Add(InviteLife)}
	err := s.locked(func() error { return writeJSON(s.invite, inv) })
	if err != nil {
		return "", err
	}
	return Token{PeerIdentity: self, Secret: secret}.String(), nil
}

// Introduce binds the open invite to from, when secret is its own, it has not
// expired, and it is bound to no other machine, and returns the address the
// invite gave this machine. It keeps nothing as a peer: Confirm does. From
// the machine it is bound to, it answers again, taking a new address until
// the confirm.
func (s *Store) Introduce(secret string, from inbox.PeerIdentity, now time.Time) (string, error) {
	if err := Check(from); err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	var address string
	err := s.withInvite(secret, now, func(inv *openInvite) (bool, error) {
		if inv.Bound != nil && !same(*inv.Bound, from) {
			return false, ErrTaken
		}
		address = inv.Address
		if inv.Committed || (inv.Bound != nil && inv.Bound.Address == from.Address) {
			return false, nil
		}
		inv.Bound = &from
		return true, nil
	})
	return address, err
}

// Confirm keeps the machine the open invite is bound to as a peer, at now,
// when secret is the invite's, id is that machine's, and signature is its
// key's over ConfirmMessage(self, id, secret), self being this machine's id.
// After the commit it answers again and changes nothing, unless the machine
// was removed here since, which it refuses: the invite completed once.
func (s *Store) Confirm(secret, id string, signature []byte, self string, now time.Time) error {
	return s.withInvite(secret, now, func(inv *openInvite) (bool, error) {
		if inv.Bound == nil || inv.Bound.ID != id {
			return false, ErrTaken
		}
		if err := verify(inv.Bound.PublicKey, signature, ConfirmMessage(self, id, secret)); err != nil {
			return false, ErrSignature
		}
		if inv.Committed {
			if _, kept, err := s.get(id); err != nil || !kept {
				return false, errors.Join(err, ErrRemoved)
			}
			return false, nil
		}
		if err := s.add(Peer{PeerIdentity: *inv.Bound, AddedAt: now}); err != nil {
			return false, err
		}
		inv.Committed = true
		return true, nil
	})
}

// Pending returns the machine the open invite is bound to, before its
// confirm, and when the invite expires, if there is one.
func (s *Store) Pending(now time.Time) (*inbox.PeerIdentity, time.Time, error) {
	var bound *inbox.PeerIdentity
	var expires time.Time
	err := s.locked(func() error {
		var inv openInvite
		switch err := readJSON(s.invite, &inv); {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		}
		if now.Before(inv.Expires) && !inv.Committed {
			bound, expires = inv.Bound, inv.Expires
		}
		return nil
	})
	return bound, expires, err
}

// withInvite runs f on the open invite under the lock, when secret is its
// own and it has not expired, and saves it when f says it changed it. An
// expired invite is removed.
func (s *Store) withInvite(secret string, now time.Time, f func(*openInvite) (bool, error)) error {
	return s.locked(func() error {
		var inv openInvite
		switch err := readJSON(s.invite, &inv); {
		case errors.Is(err, fs.ErrNotExist):
			return ErrNoInvite
		case err != nil:
			return err
		}
		if !now.Before(inv.Expires) {
			if err := os.Remove(s.invite); err != nil {
				return err
			}
			return ErrExpired
		}
		sum := sha256.Sum256([]byte(secret))
		if subtle.ConstantTimeCompare(sum[:], inv.SecretSHA256) != 1 {
			return ErrWrongSecret
		}
		changed, err := f(&inv)
		if err != nil || !changed {
			return err
		}
		return writeJSON(s.invite, inv)
	})
}

// ConfirmMessage is what the joining machine joiner signs to confirm its
// introduction to inviter with secret.
func ConfirmMessage(inviter, joiner, secret string) []byte {
	return []byte("crook peer confirm\n" + inviter + "\n" + joiner + "\n" + secret)
}

// verify reports whether sig is publicKey's over data.
func verify(publicKey, sig, data []byte) error {
	handle, err := keyset.ReadWithNoSecrets(keyset.NewBinaryReader(bytes.NewReader(publicKey)))
	if err != nil {
		return err
	}
	v, err := signature.NewVerifier(handle)
	if err != nil {
		return err
	}
	return v.Verify(sig, data)
}

func same(a, b inbox.PeerIdentity) bool {
	return a.ID == b.ID && bytes.Equal(a.PublicKey, b.PublicKey)
}

// add keeps p in place of a peer with its id. The caller holds the lock.
func (s *Store) add(p Peer) error {
	peers, err := s.read()
	if err != nil {
		return err
	}
	next := slices.DeleteFunc(slices.Clone(peers), func(q Peer) bool { return q.ID == p.ID })
	next = append(next, p)
	slices.SortFunc(next, func(a, b Peer) int { return strings.Compare(a.ID, b.ID) })
	return s.write(next)
}

// read returns the peers in the file, none when there is no file. The caller
// holds the lock.
func (s *Store) read() ([]Peer, error) {
	var f peersFile
	if err := readJSON(s.peers, &f); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return f.Peers, nil
}

// write replaces the peers file whole with peers. The caller holds the lock.
func (s *Store) write(peers []Peer) error { return writeJSON(s.peers, peersFile{peers}) }

// locked runs f while holding the lock beside the peers file, which every
// process that reads or changes the peers or the invite takes.
func (s *Store) locked(f func() error) error {
	dir := filepath.Dir(s.peers)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(s.peers+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return f()
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// writeJSON replaces the file at path whole with v, readable by this user
// only.
func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// CreateTemp's file is readable by this user only.
	next, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = next.Write(append(data, '\n'))
	if err = errors.Join(err, next.Close()); err == nil {
		err = os.Rename(next.Name(), path)
	}
	if err != nil {
		os.Remove(next.Name())
	}
	return err
}

// tokenPrefix starts every invite token, so that one pasted whole is told
// from anything else.
const tokenPrefix = "crook-invite:"

// Token is what an invite carries to the other machine: the inviter's
// identity and address, and the secret that authorizes the introduction.
type Token struct {
	inbox.PeerIdentity
	Secret string `json:"secret"`
}

// String is the token as `crook peer invite` prints it.
func (t Token) String() string {
	data, _ := json.Marshal(t)
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(data)
}

// ParseToken returns the token in text, as `crook peer invite` printed it.
func ParseToken(text string) (Token, error) {
	var t Token
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), tokenPrefix)
	if !ok {
		return t, errors.New("not an invite: it does not start with " + tokenPrefix)
	}
	data, err := base64.RawURLEncoding.DecodeString(rest)
	if err == nil {
		err = json.Unmarshal(data, &t)
	}
	if err != nil || t.Secret == "" {
		return t, errors.New("not an invite: it was cut short or changed; copy it whole")
	}
	if err := Check(t.PeerIdentity); err != nil {
		return t, fmt.Errorf("not an invite: %w", err)
	}
	return t, nil
}
