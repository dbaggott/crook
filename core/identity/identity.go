// Package identity is this machine's identity among the operator's machines: a
// stable id and a signing key pair, made the first time the server starts.
package identity

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/tink-crypto/tink-go/v2/insecurecleartextkeyset"
	"github.com/tink-crypto/tink-go/v2/keyset"
	"github.com/tink-crypto/tink-go/v2/signature"
	"github.com/tink-crypto/tink-go/v2/tink"
)

// Identity is this machine's id and key pair. Its private key is a secret: no
// error or log line carries any part of it.
type Identity struct {
	// ID is random rather than derived from the key, so that it outlives a
	// change of key.
	ID string
	// PublicKey is the public half of the key pair, a Tink public keyset in its
	// binary form.
	PublicKey []byte
	keys      *keyset.Handle
}

// file is the identity file's form.
type file struct {
	ID string `json:"id"`
	// Keyset is the Tink keyset in its binary form, the private key in the clear.
	Keyset []byte `json:"keyset"`
}

// Open returns the identity in the file at path, which it makes, readable by
// this user only, when there is none. It never replaces a file that is there,
// and it refuses one that other users can read.
func Open(path string) (*Identity, error) {
	id, err := read(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return id, err
	}
	if err := create(path); err != nil {
		return nil, err
	}
	return read(path)
}

func read(path string) (*Identity, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("other users can read this machine's identity %s; run: chmod 600 %[1]q", path)
	}
	var stored file
	// A decoding error can quote the file, so it is not passed on.
	if err := json.NewDecoder(f).Decode(&stored); err != nil || stored.ID == "" {
		return nil, fmt.Errorf("%s is not a crook identity; move it away and start the server again to make a new one", path)
	}
	keys, err := insecurecleartextkeyset.Read(keyset.NewBinaryReader(bytes.NewReader(stored.Keyset)))
	if err != nil {
		return nil, fmt.Errorf("%s holds no valid key; move it away and start the server again to make a new one", path)
	}
	public, err := keys.Public()
	if err != nil {
		return nil, fmt.Errorf("%s holds no valid key pair: %w", path, err)
	}
	var buf bytes.Buffer
	if err := public.WriteWithNoSecrets(keyset.NewBinaryWriter(&buf)); err != nil {
		return nil, err
	}
	return &Identity{ID: stored.ID, PublicKey: buf.Bytes(), keys: keys}, nil
}

// create makes a new identity at path, unless a file is already there.
func create(path string) error {
	keys, err := keyset.NewHandle(signature.ED25519KeyTemplate())
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := insecurecleartextkeyset.Write(keys, keyset.NewBinaryWriter(&buf)); err != nil {
		return err
	}
	id := make([]byte, 16)
	rand.Read(id)
	data, err := json.Marshal(file{ID: hex.EncodeToString(id), Keyset: buf.Bytes()})
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// CreateTemp's file is readable by this user only. Link, unlike Rename,
	// fails when path exists, so that a server started twice at once keeps the
	// one identity the first made.
	next, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(next.Name())
	_, err = next.Write(data)
	if err = errors.Join(err, next.Sync(), next.Close()); err != nil {
		return err
	}
	if err := os.Link(next.Name(), path); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// Signer returns what signs as this machine.
func (i *Identity) Signer() (tink.Signer, error) { return signature.NewSigner(i.keys) }
