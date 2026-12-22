package identity

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tink-crypto/tink-go/v2/keyset"
	"github.com/tink-crypto/tink-go/v2/signature"
)

func TestOpenKeepsTheIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crook", "identity.json")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("the identity file's mode is %o, not 600", perm)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == "" || again.ID != first.ID || !bytes.Equal(again.PublicKey, first.PublicKey) {
		t.Errorf("the identity changed: %s then %s", first.ID, again.ID)
	}
	if len(first.ID) != 32 {
		t.Errorf("the id %q is not 128 bits in hex", first.ID)
	}
}

func TestTheSignerSignsForThePublicKey(t *testing.T) {
	id, err := Open(filepath.Join(t.TempDir(), "identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := id.Signer()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := s.Sign([]byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	public, err := keyset.ReadWithNoSecrets(keyset.NewBinaryReader(bytes.NewReader(id.PublicKey)))
	if err != nil {
		t.Fatal(err)
	}
	v, err := signature.NewVerifier(public)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Verify(sig, []byte("hello")); err != nil {
		t.Errorf("the public key does not verify the signer's signature: %v", err)
	}
}

func TestOpenRefusesAFileOthersCanRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.json")
	if _, err := Open(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("an identity others can read: %v, want an error naming the file and chmod 600", err)
	}
}

func TestOpenNeverReplacesAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "move it away") {
		t.Errorf("a file that is not an identity: %v, want an error naming the file and to move it away", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "not json" {
		t.Errorf("the file was replaced: %q", data)
	}
}
