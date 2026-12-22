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

func TestASecretIsAcceptedOnceAndOnlyInTime(t *testing.T) {
	enoki := machine(t, "enoki.example.ts.net")
	invite := func(s *Store, at time.Time) Token {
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

	s := newStore(t)
	token := invite(s, noon)
	if _, err := s.Accept("wrong", enoki, noon); !errors.Is(err, ErrWrongSecret) {
		t.Errorf("a wrong secret: %v", err)
	}
	address, err := s.Accept(token.Secret, enoki, noon.Add(time.Minute))
	if err != nil || address != "cremini.example.ts.net" {
		t.Fatalf("after a wrong secret, the right one: %q, %v", address, err)
	}
	if got := ids(t, s); len(got) != 1 || got[0] != enoki.ID {
		t.Errorf("kept %v", got)
	}
	if _, err := s.Accept(token.Secret, machine(t, "shiitake"), noon); !errors.Is(err, ErrNoInvite) {
		t.Errorf("the same secret again: %v", err)
	}

	s = newStore(t)
	token = invite(s, noon)
	if _, err := s.Accept(token.Secret, enoki, noon.Add(InviteLife)); !errors.Is(err, ErrExpired) {
		t.Errorf("after the expiry: %v", err)
	}

	s = newStore(t)
	old := invite(s, noon)
	newer := invite(s, noon)
	if _, err := s.Accept(old.Secret, enoki, noon); !errors.Is(err, ErrWrongSecret) {
		t.Errorf("a replaced invite's secret: %v", err)
	}
	bad := enoki
	bad.PublicKey = []byte("not a key")
	if _, err := s.Accept(newer.Secret, bad, noon); !errors.Is(err, ErrInvalid) {
		t.Errorf("a machine that can't be kept: %v", err)
	}
	if _, err := s.Accept(newer.Secret, enoki, noon); !errors.Is(err, ErrNoInvite) {
		t.Errorf("a refused body left the invite open: %v", err)
	}
	if got := ids(t, s); len(got) != 0 {
		t.Errorf("refused introductions kept %v", got)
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

// inviter is a server that answers an introduction as the machine answering
// would, and records the requests.
func inviter(t *testing.T, answering inbox.PeerIdentity) (*httptest.Server, *[]inbox.PeerIntroduceRequest) {
	t.Helper()
	var got []inbox.PeerIntroduceRequest
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req inbox.PeerIntroduceRequest
		json.NewDecoder(r.Body).Decode(&req)
		got = append(got, req)
		json.NewEncoder(w).Encode(inbox.PeerIntroduceResult{ActResult: inbox.ActResult{ProtocolVersion: inbox.ProtocolVersion, Result: inbox.ResultOK}, PeerIdentity: answering})
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func TestJoinKeepsTheInviterOnlyWhenItAnswersAsTheInvite(t *testing.T) {
	cremini, enoki := machine(t, "cremini"), machine(t, "enoki")
	token := Token{PeerIdentity: cremini, Secret: "s3cret"}

	srv, got := inviter(t, cremini)
	s := newStore(t)
	p, err := Join(context.Background(), srv.Client(), s, token, enoki, srv.URL+IntroducePath, noon)
	if err != nil || p.ID != cremini.ID {
		t.Fatalf("join: %+v, %v", p, err)
	}
	if len(*got) != 1 || (*got)[0].Secret != "s3cret" || (*got)[0].ID != enoki.ID || (*got)[0].Address != "enoki" {
		t.Errorf("sent %+v", *got)
	}
	if ids := ids(t, s); len(ids) != 1 || ids[0] != cremini.ID {
		t.Errorf("kept %v", ids)
	}

	if _, err := Join(context.Background(), srv.Client(), newStore(t), token, cremini, srv.URL+IntroducePath, noon); err == nil || len(*got) != 1 {
		t.Errorf("joined a machine to its own invite: %v, after %d requests", err, len(*got))
	}

	impostor, _ := inviter(t, machine(t, "cremini"))
	s = newStore(t)
	if _, err := Join(context.Background(), impostor.Client(), s, token, enoki, impostor.URL+IntroducePath, noon); err == nil || !strings.Contains(err.Error(), "crook peer remove "+enoki.ID) {
		t.Errorf("joined a machine that answered as another, or did not say how to start over: %v", err)
	}
	if ids := ids(t, s); len(ids) != 0 {
		t.Errorf("kept %v from another machine's answer", ids)
	}
}

func TestEndpoint(t *testing.T) {
	for address, want := range map[string]string{
		"cremini.example.ts.net":      "https://cremini.example.ts.net:8738/v2/peer/introduce",
		"cremini.example.ts.net:9000": "https://cremini.example.ts.net:9000/v2/peer/introduce",
	} {
		if got := Endpoint(address, 8738); got != want {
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
	self := machine(t, "")
	env := Env{
		Store: newStore(t),
		Self:  func() (inbox.PeerIdentity, error) { return self, nil },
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
	if code, out, _ := run(t, env, "ls"); code != 0 || !strings.Contains(out, cremini.ID+"  cremini  added ") {
		t.Errorf("ls: %d %q", code, out)
	}
	if code, out, _ := run(t, env, "remove", cremini.ID); code != 0 || out != "removed "+cremini.ID+"\n" {
		t.Errorf("remove: %d %q", code, out)
	}
	if code, out, _ := run(t, env, "ls"); code != 0 || out != "" {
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
