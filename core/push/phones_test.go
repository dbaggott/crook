package push

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
)

func openPhones(t *testing.T, path string, ids ...string) *Phones {
	t.Helper()
	phones, err := OpenPhones(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := phones.Register(newPhone(t, id).RegisterRequest); err != nil {
			t.Fatal(err)
		}
	}
	return phones
}

func peer(id, address string) inbox.Peer {
	return inbox.Peer{ID: id, PublicKey: []byte("key of " + id), Address: address}
}

var noon = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func TestARosterIsKeptUntilItsPhoneIsDropped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phones.json")
	phones := openPhones(t, path, "p")
	cremini := peer("c", "cremini.example.ts.net")
	if err := phones.SetRoster(inbox.RosterRequest{Phone: "p", Peers: []inbox.Peer{cremini}}, noon); err != nil {
		t.Fatal(err)
	}
	if err := phones.SetRoster(inbox.RosterRequest{Phone: "q", Peers: []inbox.Peer{peer("x", "x")}}, noon); !errors.Is(err, ErrUnknownPhone) {
		t.Errorf("a roster from an unknown phone: %v", err)
	}
	reopened := openPhones(t, path)
	if got := reopened.Peers("e"); !reflect.DeepEqual(got, []inbox.Peer{cremini}) {
		t.Errorf("after reopening, the peers are %+v", got)
	}

	// Registering again, as with a new push token, keeps the roster.
	renewed := newPhone(t, "p").RegisterRequest
	renewed.Token = "renewed"
	if err := reopened.Register(renewed); err != nil {
		t.Fatal(err)
	}
	if got := reopened.Peers("e"); len(got) != 1 {
		t.Errorf("registering again dropped the roster: %+v", got)
	}

	if err := reopened.Unregister("p"); err != nil {
		t.Fatal(err)
	}
	if got := openPhones(t, path).Peers("e"); len(got) != 0 {
		t.Errorf("unregistering kept the peers %+v", got)
	}

	dropped := openPhones(t, path, "p")
	if err := dropped.SetRoster(inbox.RosterRequest{Phone: "p", Peers: []inbox.Peer{cremini}}, noon); err != nil {
		t.Fatal(err)
	}
	if err := dropped.dropToken(newPhone(t, "p").Token); err != nil {
		t.Fatal(err)
	}
	if got := openPhones(t, path).Peers("e"); len(got) != 0 {
		t.Errorf("dropping the token kept the peers %+v", got)
	}
}

func TestPeersAreTheRostersTogether(t *testing.T) {
	phones := openPhones(t, filepath.Join(t.TempDir(), "phones.json"), "p", "q")
	set := func(phone string, at time.Time, peers ...inbox.Peer) {
		t.Helper()
		if err := phones.SetRoster(inbox.RosterRequest{Phone: phone, Peers: peers}, at); err != nil {
			t.Fatal(err)
		}
	}
	set("q", noon.Add(time.Minute), peer("c", "cremini-new"), peer("e", "enoki"))
	set("p", noon, peer("c", "cremini-old"), peer("s", "shiitake"))
	want := []inbox.Peer{peer("c", "cremini-new"), peer("s", "shiitake")}
	if got := phones.Peers("e"); !reflect.DeepEqual(got, want) {
		t.Errorf("the peers are %+v, want %+v", got, want)
	}

	// The phone that sends last wins, also when it sent first before.
	set("p", noon.Add(2*time.Minute), peer("c", "cremini-old"))
	if got := phones.Peers("e"); got[0].Address != "cremini-old" {
		t.Errorf("the later roster lost: %+v", got)
	}
}

func TestCheckRoster(t *testing.T) {
	key := newPhone(t, "c").PublicKey
	good := inbox.RosterRequest{Phone: "p", Peers: []inbox.Peer{{ID: "c", PublicKey: key, Address: "cremini"}}}
	if err := CheckRoster(good); err != nil {
		t.Errorf("a good roster: %v", err)
	}
	if err := CheckRoster(inbox.RosterRequest{Phone: "p", Peers: []inbox.Peer{}}); err != nil {
		t.Errorf("an empty roster: %v", err)
	}
	for name, bad := range map[string]inbox.RosterRequest{
		"no phone":   {Peers: good.Peers},
		"no id":      {Phone: "p", Peers: []inbox.Peer{{PublicKey: key, Address: "cremini"}}},
		"no address": {Phone: "p", Peers: []inbox.Peer{{ID: "c", PublicKey: key}}},
		"bad key":    {Phone: "p", Peers: []inbox.Peer{{ID: "c", PublicKey: []byte("no"), Address: "cremini"}}},
	} {
		if CheckRoster(bad) == nil {
			t.Errorf("%s: taken", name)
		}
	}
}
