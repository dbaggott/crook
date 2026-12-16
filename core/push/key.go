// Package push sends a phone its push messages through Firebase Cloud
// Messaging, encrypted so that only that phone can read them.
package push

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// Key is this machine's Firebase service account key. It is a secret: no error
// or log line carries any part of it.
type Key struct {
	ProjectID    string `json:"project_id"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
	TokenURI     string `json:"token_uri"`
}

// ReadKey returns the key in the file at path. It refuses a file that other
// users can read.
func ReadKey(path string) (Key, error) {
	f, err := os.Open(path)
	if err != nil {
		return Key{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Key{}, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return Key{}, fmt.Errorf("other users can read the Firebase key %s; run: chmod 600 %[1]q", path)
	}
	var k Key
	// A decoding error can quote the file, so it is not passed on.
	if err := json.NewDecoder(f).Decode(&k); err != nil {
		return Key{}, fmt.Errorf("%s is not a service account key: it is not valid JSON", path)
	}
	if k.ProjectID == "" || k.PrivateKey == "" || k.ClientEmail == "" || k.TokenURI == "" {
		return Key{}, fmt.Errorf("%s is not a service account key: it lacks a part", path)
	}
	return k, nil
}

// ErrUnregistered is Firebase's answer for a phone whose token no longer
// works, as after the app was removed from it.
var ErrUnregistered = errors.New("the phone is no longer registered with Firebase")

// ErrRefused is a send that Firebase or Google refused for a reason that
// trying again does not change, such as a malformed token or a revoked key.
var ErrRefused = errors.New("refused")
