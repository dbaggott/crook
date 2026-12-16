package push

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
)

// Check reports why r can't be registered, if it can't.
func Check(r inbox.RegisterRequest) error {
	if r.Phone == "" || r.Token == "" {
		return errors.New("the registration lacks the phone's id or push token")
	}
	_, err := Seal(r.PublicKey, nil)
	return err
}

// Phones are the registered phones, kept in a file that only this user can
// read. They are all that the server stores.
type Phones struct {
	path string

	mu  sync.Mutex
	all []inbox.RegisterRequest
}

// phonesFile is the file's form. A file of the branch's earlier design has
// more fields, which are ignored.
type phonesFile struct {
	Phones []inbox.RegisterRequest `json:"phones"`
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

// Register adds r's phone, or replaces it. On an error nothing changes.
func (p *Phones) Register(r inbox.RegisterRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := slices.Clone(p.all)
	switch i := slices.IndexFunc(next, func(ph inbox.RegisterRequest) bool { return ph.Phone == r.Phone }); {
	case i < 0:
		next = append(next, r)
	case next[i].Token == r.Token && slices.Equal(next[i].PublicKey, r.PublicKey):
		return nil
	default:
		next[i] = r
	}
	return p.replace(next)
}

// Unregister drops the phone with this id, if there is one.
func (p *Phones) Unregister(id string) error {
	return p.drop(func(ph inbox.RegisterRequest) bool { return ph.Phone == id })
}

// dropToken drops the phone with this push token, unless it has registered
// with another since.
func (p *Phones) dropToken(token string) error {
	return p.drop(func(ph inbox.RegisterRequest) bool { return ph.Token == token })
}

func (p *Phones) drop(which func(inbox.RegisterRequest) bool) error {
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
	return slices.Clone(p.all)
}

// replace saves next as the phones, and keeps them once that worked. The
// caller holds mu.
func (p *Phones) replace(next []inbox.RegisterRequest) error {
	if err := p.save(next); err != nil {
		return err
	}
	p.all = next
	return nil
}

// save replaces the file whole with all.
func (p *Phones) save(all []inbox.RegisterRequest) error {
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
