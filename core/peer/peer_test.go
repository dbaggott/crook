package peer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/identity"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/tink-crypto/tink-go/v2/tink"
)

var noon = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

// machine returns a new identity at address.
func machine(t *testing.T, address string) inbox.PeerIdentity {
	t.Helper()
	id, err := identity.Open(filepath.Join(t.TempDir(), "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	return inbox.PeerIdentity{ID: id.ID, PublicKey: id.PublicKey, Address: address}
}

func newStore(t *testing.T) *Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "crook")
	return Open(filepath.Join(dir, "peers.json"), filepath.Join(dir, "invite.json"))
}

func ids(t *testing.T, s *Store) []string {
	t.Helper()
	peers, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range peers {
		got = append(got, p.ID)
	}
	return got
}

func TestAnInviteCarriesTheMachineAndASecret(t *testing.T) {
	s, cremini := newStore(t), machine(t, "cremini.example.ts.net")
	text, err := s.Invite(cremini, noon)
	if err != nil {
		t.Fatal(err)
	}
	token, err := ParseToken("  " + text + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if token.ID != cremini.ID || !bytes.Equal(token.PublicKey, cremini.PublicKey) || token.Address != cremini.Address {
		t.Errorf("the token carries %+v, not %+v", token.PeerIdentity, cremini)
	}
	if raw, err := decodeSecret(token.Secret); err != nil || len(raw) != 32 {
		t.Errorf("the secret %q is not 256 bits (%v)", token.Secret, err)
	}
	if data, _ := os.ReadFile(s.invite); bytes.Contains(data, []byte(token.Secret)) {
		t.Error("the invite file holds the secret itself")
	}
	for name, bad := range map[string]string{
		"no prefix": strings.TrimPrefix(text, tokenPrefix),
		"cut short": text[:len(text)-10],
	} {
		if _, err := ParseToken(bad); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
}

// signing returns a new identity at address, and what signs as it.
func signing(t *testing.T, address string) (inbox.PeerIdentity, tink.Signer) {
	t.Helper()
	id, err := identity.Open(filepath.Join(t.TempDir(), "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := id.Signer()
	if err != nil {
		t.Fatal(err)
	}
	return inbox.PeerIdentity{ID: id.ID, PublicKey: id.PublicKey, Address: address}, signer
}

func sign(t *testing.T, signer tink.Signer, inviter, joiner, secret string) []byte {
	t.Helper()
	sig, err := signer.Sign(ConfirmMessage(inviter, joiner, secret))
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

// invite opens an invite on s for a new machine at cremini, and returns the
// token and the inviting machine.
func invite(t *testing.T, s *Store, at time.Time) Token {
	t.Helper()
	text, err := s.Invite(machine(t, "cremini.example.ts.net"), at)
	if err != nil {
		t.Fatal(err)
	}
	token, err := ParseToken(text)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestTheHandshakeKeepsAMachineOnlyOnceItConfirms(t *testing.T) {
	enoki, enokiSigner := signing(t, "enoki.example.ts.net")
	s := newStore(t)
	token := invite(t, s, noon)

	if _, err := s.Introduce("wrong", enoki, noon); !errors.Is(err, ErrWrongSecret) {
		t.Errorf("a wrong secret: %v", err)
	}
	address, err := s.Introduce(token.Secret, enoki, noon)
	if err != nil || address != "cremini.example.ts.net" {
		t.Fatalf("introduce after a wrong secret: %q, %v", address, err)
	}
	if got := ids(t, s); len(got) != 0 {
		t.Errorf("introduce alone kept %v", got)
	}
	if bound, _, _ := s.Pending(noon); bound == nil || bound.ID != enoki.ID {
		t.Errorf("pending: %+v", bound)
	}
	// The bound machine may repeat it; no other may take the invite.
	if address, err := s.Introduce(token.Secret, enoki, noon); err != nil || address != "cremini.example.ts.net" {
		t.Errorf("introduce again: %q, %v", address, err)
	}
	other, otherSigner := signing(t, "shiitake")
	if _, err := s.Introduce(token.Secret, other, noon); !errors.Is(err, ErrTaken) {
		t.Errorf("another machine's introduce: %v", err)
	}
	rekeyed := other
	rekeyed.ID = enoki.ID
	if _, err := s.Introduce(token.Secret, rekeyed, noon); !errors.Is(err, ErrTaken) {
		t.Errorf("the bound id with another key: %v", err)
	}
	if err := s.Confirm(token.Secret, other.ID, sign(t, otherSigner, token.ID, other.ID, token.Secret), token.ID, noon); !errors.Is(err, ErrTaken) {
		t.Errorf("another machine's confirm: %v", err)
	}
	if err := s.Confirm(token.Secret, enoki.ID, sign(t, otherSigner, token.ID, enoki.ID, token.Secret), token.ID, noon); !errors.Is(err, ErrSignature) {
		t.Errorf("a confirm signed by another key: %v", err)
	}
	if got := ids(t, s); len(got) != 0 {
		t.Errorf("refused confirms kept %v", got)
	}

	sig := sign(t, enokiSigner, token.ID, enoki.ID, token.Secret)
	if err := s.Confirm(token.Secret, enoki.ID, sig, token.ID, noon.Add(time.Minute)); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if p, ok, _ := s.Get(enoki.ID); !ok || p.Address != enoki.Address || !p.AddedAt.Equal(noon.Add(time.Minute)) {
		t.Errorf("after the confirm: %+v, %v", p, ok)
	}
	if bound, _, _ := s.Pending(noon); bound != nil {
		t.Errorf("still pending after the confirm: %+v", bound)
	}
	// Each step repeated after the commit answers again and changes nothing.
	if err := s.Confirm(token.Secret, enoki.ID, sig, token.ID, noon.Add(2*time.Minute)); err != nil {
		t.Errorf("confirm again: %v", err)
	}
	if _, err := s.Introduce(token.Secret, enoki, noon); err != nil {
		t.Errorf("introduce after the commit: %v", err)
	}
	if p, _, _ := s.Get(enoki.ID); !p.AddedAt.Equal(noon.Add(time.Minute)) {
		t.Errorf("a repeated confirm changed the peer: %+v", p)
	}
	// Removed here after the commit, it is not kept again by a repeat.
	if _, err := s.Remove(enoki.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Confirm(token.Secret, enoki.ID, sig, token.ID, noon); !errors.Is(err, ErrRemoved) {
		t.Errorf("a repeated confirm after the peer was removed: %v", err)
	}
	if got := ids(t, s); len(got) != 0 {
		t.Errorf("kept %v", got)
	}
}

func TestARepeatedIntroduceTakesANewAddressUntilTheConfirm(t *testing.T) {
	enoki, signer := signing(t, "wrong.host")
	s := newStore(t)
	token := invite(t, s, noon)
	if _, err := s.Introduce(token.Secret, enoki, noon); err != nil {
		t.Fatal(err)
	}
	enoki.Address = "enoki.example.ts.net"
	if _, err := s.Introduce(token.Secret, enoki, noon); err != nil {
		t.Fatal(err)
	}
	if err := s.Confirm(token.Secret, enoki.ID, sign(t, signer, token.ID, enoki.ID, token.Secret), token.ID, noon); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := s.Get(enoki.ID); p.Address != "enoki.example.ts.net" {
		t.Errorf("kept the address %q", p.Address)
	}
	enoki.Address = "later.host"
	if _, err := s.Introduce(token.Secret, enoki, noon); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := s.Get(enoki.ID); p.Address != "enoki.example.ts.net" {
		t.Errorf("an introduce after the commit changed the peer's address to %q", p.Address)
	}
}

func TestAnInviteRefusesOnceExpiredOrReplaced(t *testing.T) {
	enoki, signer := signing(t, "enoki")

	s := newStore(t)
	token := invite(t, s, noon)
	if _, err := s.Introduce(token.Secret, enoki, noon.Add(InviteLife)); !errors.Is(err, ErrExpired) {
		t.Errorf("introduce after the expiry: %v", err)
	}

	// A bound machine that never confirms is not a peer once the invite expires.
	s = newStore(t)
	token = invite(t, s, noon)
	if _, err := s.Introduce(token.Secret, enoki, noon); err != nil {
		t.Fatal(err)
	}
	if bound, _, _ := s.Pending(noon.Add(InviteLife)); bound != nil {
		t.Errorf("pending after the expiry: %+v", bound)
	}
	if err := s.Confirm(token.Secret, enoki.ID, sign(t, signer, token.ID, enoki.ID, token.Secret), token.ID, noon.Add(InviteLife)); !errors.Is(err, ErrExpired) {
		t.Errorf("confirm after the expiry: %v", err)
	}
	if got := ids(t, s); len(got) != 0 {
		t.Errorf("kept %v", got)
	}

	s = newStore(t)
	old := invite(t, s, noon)
	newer := invite(t, s, noon)
	if _, err := s.Introduce(old.Secret, enoki, noon); !errors.Is(err, ErrWrongSecret) {
		t.Errorf("a replaced invite's secret: %v", err)
	}
	bad := enoki
	bad.PublicKey = []byte("not a key")
	if _, err := s.Introduce(newer.Secret, bad, noon); !errors.Is(err, ErrInvalid) {
		t.Errorf("a machine that can't be kept: %v", err)
	}
	if _, err := s.Introduce(newer.Secret, enoki, noon); err != nil {
		t.Errorf("a refused body did not leave the invite as it was: %v", err)
	}
}

func TestThePeersOutliveTheStoreAndTakeEveryWriter(t *testing.T) {
	s := newStore(t)
	enoki := machine(t, "enoki")
	if err := s.Add(Peer{PeerIdentity: enoki, AddedAt: noon}); err != nil {
		t.Fatal(err)
	}
	moved := enoki
	moved.Address = "enoki.lan"
	if err := s.Add(Peer{PeerIdentity: moved, AddedAt: noon}); err != nil {
		t.Fatal(err)
	}
	reopened := Open(s.peers, s.invite)
	if p, ok, err := reopened.Get(enoki.ID); err != nil || !ok || p.Address != "enoki.lan" {
		t.Errorf("after introducing it again: %+v, %v, %v", p, ok, err)
	}
	info, err := os.Stat(s.peers)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the peers file's mode: %v (%v)", info.Mode(), err)
	}

	// Two processes' writers, each with a store of its own, all land.
	var wg sync.WaitGroup
	want := []string{enoki.ID}
	for i := range 8 {
		p := machine(t, "m"+string(rune('a'+i)))
		want = append(want, p.ID)
		wg.Go(func() {
			if err := Open(s.peers, s.invite).Add(Peer{PeerIdentity: p, AddedAt: noon}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := ids(t, s); len(got) != len(want) {
		t.Errorf("kept %d of %d peers: %v", len(got), len(want), got)
	}

	if found, err := s.Remove(enoki.ID); err != nil || !found {
		t.Fatalf("remove: %v, %v", found, err)
	}
	if _, ok, _ := Open(s.peers, s.invite).Get(enoki.ID); ok {
		t.Error("a removed peer is still found")
	}
	if found, _ := s.Remove(enoki.ID); found {
		t.Error("removed a peer twice")
	}
}

// inviting is a server that takes the handshake's steps on store as the
// machine self, as crook serve does, but drops the connection, after taking
// the step, as many times as drop says for its path.
type inviting struct {
	*httptest.Server
	store *Store
	self  inbox.PeerIdentity
	mu    sync.Mutex
	drop  map[string]int
	// answerAs, when set, is the identity the introduce step answers with.
	answerAs *inbox.PeerIdentity
}

func newInviting(t *testing.T) *inviting {
	t.Helper()
	in := &inviting{store: newStore(t), self: machine(t, "cremini.example.ts.net"), drop: map[string]int{}}
	in.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var answer any
		var err error
		switch r.URL.Path {
		case IntroducePath:
			var req inbox.PeerIntroduceRequest
			json.NewDecoder(r.Body).Decode(&req)
			var address string
			address, err = in.store.Introduce(req.Secret, req.PeerIdentity, time.Now())
			as := in.self
			if in.answerAs != nil {
				as = *in.answerAs
			}
			as.Address = address
			answer = inbox.PeerIntroduceResult{ActResult: ok(), PeerIdentity: as}
		case ConfirmPath:
			var req inbox.PeerConfirmRequest
			json.NewDecoder(r.Body).Decode(&req)
			err = in.store.Confirm(req.Secret, req.ID, req.Signature, in.self.ID, time.Now())
			answer = ok()
		}
		in.mu.Lock()
		dropping := in.drop[r.URL.Path] > 0
		in.drop[r.URL.Path]--
		in.mu.Unlock()
		if dropping {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			json.NewEncoder(w).Encode(inbox.Failed(err))
			return
		}
		json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(in.Close)
	return in
}

func ok() inbox.ActResult {
	return inbox.ActResult{ProtocolVersion: inbox.ProtocolVersion, Result: inbox.ResultOK}
}

// token opens an invite on the inviting machine.
func (in *inviting) token(t *testing.T) Token {
	t.Helper()
	text, err := in.store.Invite(in.self, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token, err := ParseToken(text)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (in *inviting) joiner(t *testing.T, s *Store) Joiner {
	t.Helper()
	self, signer := signing(t, "enoki.example.ts.net")
	return Joiner{Client: in.Client(), Store: s, Self: self, Signer: signer, Retry: Retry{For: 2 * time.Second, First: 10 * time.Millisecond}, Now: func() time.Time { return noon }}
}

func TestJoinKeepsBothSidesOnlyOnceTheHandshakeCompletes(t *testing.T) {
	in := newInviting(t)
	s := newStore(t)
	j := in.joiner(t, s)
	token := in.token(t)
	// One lost answer at each step is tried again.
	in.drop[IntroducePath], in.drop[ConfirmPath] = 1, 1
	p, err := Join(context.Background(), j, token, in.URL)
	if err != nil || p.ID != in.self.ID {
		t.Fatalf("join: %+v, %v", p, err)
	}
	if got := ids(t, s); len(got) != 1 || got[0] != in.self.ID {
		t.Errorf("the joiner kept %v", got)
	}
	if q, ok, _ := in.store.Get(j.Self.ID); !ok || q.Address != "enoki.example.ts.net" {
		t.Errorf("the inviter kept %+v, %v", q, ok)
	}
	// Running the same add again finds both steps done and changes nothing.
	if _, err := Join(context.Background(), j, token, in.URL); err != nil {
		t.Errorf("join again: %v", err)
	}
}

func TestAJoinThatCantFinishKeepsNothing(t *testing.T) {
	in := newInviting(t)
	s := newStore(t)
	j := in.joiner(t, s)
	// The inviter is already a peer here, being introduced again.
	known := Peer{PeerIdentity: in.self, AddedAt: noon.Add(-time.Hour)}
	if err := s.Add(known); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(s.peers)
	if err != nil {
		t.Fatal(err)
	}
	token := in.token(t)
	in.drop[ConfirmPath] = 1 << 20
	done := make(chan error)
	go func() {
		_, err := Join(context.Background(), j, token, in.URL)
		done <- err
	}()
	for waiting := true; waiting; {
		select {
		case err = <-done:
			waiting = false
		default:
			if _, ok, _ := s.Get(in.self.ID); !ok {
				t.Fatal("a peer being introduced again could not be found during the add")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if err == nil {
		t.Fatal("joined without a confirm's answer")
	}
	for _, says := range []string{"run this same crook peer add again within the invite's 10 minutes", "crook peer remove " + j.Self.ID} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the error does not say %q: %v", says, err)
		}
	}
	if after, _ := os.ReadFile(s.peers); !bytes.Equal(after, before) {
		t.Errorf("a failed add changed the peers file:\n%s\nto\n%s", before, after)
	}
}

func TestJoinRefusesAnotherMachinesAnswerAndItsOwnInvite(t *testing.T) {
	in := newInviting(t)
	s := newStore(t)
	j := in.joiner(t, s)
	impostor := machine(t, "cremini")
	in.answerAs = &impostor
	if _, err := Join(context.Background(), j, in.token(t), in.URL); err == nil || !strings.Contains(err.Error(), "another machine") {
		t.Errorf("joined a machine that answered as another: %v", err)
	}
	if got := ids(t, s); len(got) != 0 {
		t.Errorf("kept %v", got)
	}
	in.answerAs = nil

	own := in.token(t)
	j.Self = in.self
	if _, err := Join(context.Background(), j, own, in.URL); err == nil || !strings.Contains(err.Error(), "own") {
		t.Errorf("joined a machine to its own invite: %v", err)
	}
	if bound, _, _ := in.store.Pending(time.Now()); bound != nil {
		t.Errorf("its own invite was sent: bound to %+v", bound)
	}
}

func TestBaseURL(t *testing.T) {
	for address, want := range map[string]string{
		"cremini.example.ts.net":      "https://cremini.example.ts.net:8738",
		"cremini.example.ts.net:9000": "https://cremini.example.ts.net:9000",
	} {
		if got := BaseURL(address, 8738); got != want {
			t.Errorf("%s: %s", address, got)
		}
	}
}

func run(t *testing.T, env Env, args ...string) (int, string, string) {
	t.Helper()
	var out, errs strings.Builder
	env.Stdout, env.Stderr = &out, &errs
	code := Main(context.Background(), env, args)
	return code, out.String(), errs.String()
}

func TestTheCommands(t *testing.T) {
	self, signer := signing(t, "")
	env := Env{
		Store: newStore(t),
		Self:  func() (inbox.PeerIdentity, tink.Signer, error) { return self, signer, nil },
		Port:  8738,
		Now:   func() time.Time { return noon },
	}
	for _, args := range [][]string{{"invite"}, {"add", "crook-invite:x"}} {
		if code, _, errs := run(t, env, args...); code != 1 || !strings.Contains(errs, "crook setup --phone") {
			t.Errorf("%v without a server set up: %d %q", args, code, errs)
		}
	}

	code, out, _ := run(t, env, "invite", "--address", "enoki.lan")
	token, err := ParseToken(out)
	if code != 0 || err != nil || token.Address != "enoki.lan" || token.ID != self.ID {
		t.Errorf("invite --address: %d %v %+v", code, err, token)
	}
	env.Host = "enoki.example.ts.net"
	code, out, _ = run(t, env, "invite")
	if token, err := ParseToken(out); code != 0 || err != nil || token.Address != "enoki.example.ts.net" {
		t.Errorf("invite: %d %v %+v", code, err, token)
	}

	cremini := machine(t, "cremini")
	if err := env.Store.Add(Peer{PeerIdentity: cremini, AddedAt: noon}); err != nil {
		t.Fatal(err)
	}
	token, err = ParseToken(out)
	if err != nil {
		t.Fatal(err)
	}
	shiitake := machine(t, "shiitake")
	if _, err := env.Store.Introduce(token.Secret, shiitake, noon); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := run(t, env, "ls"); code != 0 || !strings.Contains(out, cremini.ID+"  cremini  added ") || !strings.Contains(out, shiitake.ID+"  shiitake  pending until ") {
		t.Errorf("ls: %d %q", code, out)
	}
	if code, out, _ := run(t, env, "remove", cremini.ID); code != 0 || out != "removed "+cremini.ID+"\n" {
		t.Errorf("remove: %d %q", code, out)
	}
	if code, out, _ := run(t, env, "ls"); code != 0 || strings.Contains(out, cremini.ID) {
		t.Errorf("ls after remove: %d %q", code, out)
	}
	if code, _, errs := run(t, env, "remove", cremini.ID); code != 1 || !strings.Contains(errs, "no peer") {
		t.Errorf("remove again: %d %q", code, errs)
	}
	for _, args := range [][]string{{}, {"invite", "extra"}, {"add"}, {"ls", "x"}, {"remove"}, {"nope"}} {
		if code, _, _ := run(t, env, args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}

func decodeSecret(secret string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(secret) }
