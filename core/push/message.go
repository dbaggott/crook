package push

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"sort"
	"strings"

	"github.com/dbaggott/crook/core/inbox"
)

const (
	// maxPayload is Firebase's limit on a message's data, its keys included.
	maxPayload = 4096
	// maxLabel is the longest that an agent's title, its place and a button's
	// label are sent, in characters.
	maxLabel = 40
	// maxText is the longest that a card's asks are sent, together, in
	// characters. Android keeps no more of a notification's text.
	maxText = 1024
)

// sealer makes the messages of one phone.
type sealer struct {
	publicKey []byte
	// room is how many bytes an event can take before it is sealed.
	room int
}

func newSealer(publicKey []byte) (sealer, error) {
	// Sealing adds the same number of bytes to every text.
	empty, err := Seal(publicKey, nil)
	if err != nil {
		return sealer{}, err
	}
	return sealer{publicKey, base64.StdEncoding.DecodedLen((maxPayload-len(DataKey))/4*4) - len(empty)}, nil
}

// data returns e sealed, as a message's data carries it.
func (s sealer) data(e inbox.Event) (string, error) {
	plain, err := plain(e)
	if err != nil {
		return "", err
	}
	if len(plain) > s.room {
		return "", fmt.Errorf("a %s event takes %d bytes, and a push has room for %d", e.Kind, len(plain), s.room)
	}
	sealed, err := Seal(s.publicKey, plain)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func (s sealer) fits(e inbox.Event) bool {
	plain, err := plain(e)
	return err == nil && len(plain) <= s.room
}

func plain(e inbox.Event) ([]byte, error) {
	var b bytes.Buffer
	err := inbox.WriteJSON(&b, e)
	return b.Bytes(), err
}

// withCard returns e with it as its card and reports as its presence. The
// card's asks are cut as far as it takes to fit, and it goes without its
// options, and then its buttons, when they alone do not. When the card cut to its least still does
// not fit, the reports go from the last: a card is never refused for its
// presence.
func (s sealer) withCard(e inbox.Event, it inbox.Item, reports []inbox.PresenceEntry) inbox.Event {
	for n := len(reports); ; n-- {
		e.Presence = reports[:n]
		if e = s.cutCard(e, it); n == 0 || s.fits(e) {
			return e
		}
	}
}

// cutCard returns e with it as its card, its asks cut as far as it takes to
// fit, and without its options, and then its buttons, when they alone do not.
func (s sealer) cutCard(e inbox.Event, it inbox.Item) inbox.Event {
	for _, with := range []extras{{buttons: true, options: true}, {buttons: true}, {}} {
		less := sort.Search(maxText, func(less int) bool {
			e.Card = eventCard(it, with, maxText-less)
			return s.fits(e)
		})
		e.Card = eventCard(it, with, maxText-less)
		if s.fits(e) {
			break
		}
	}
	return e
}

// extras are what a card is sent with beside its asks' texts: its buttons that
// take effect, and its asks' options.
type extras struct{ buttons, options bool }

// eventCard returns what the notification of it needs: its asks at most limit
// characters long together, and what with says. A command, a description, a subject and its facts are left
// out: the app's card shows them, and Merge needs none of them (D26).
func eventCard(it inbox.Item, with extras, limit int) *inbox.Item {
	c := &inbox.Item{
		ID: it.ID,
		Agent: inbox.Agent{
			Name:        it.Agent.Name,
			Integration: it.Agent.Integration,
			Address:     it.Agent.Address,
			Where:       cut(it.Agent.Where, maxLabel),
			Folder:      cutStart(it.Agent.Folder, maxLabel),
			Title:       cut(it.Agent.Title, maxLabel),
			Harness:     it.Agent.Harness,
			Status:      it.Agent.Status,
			Pid:         it.Agent.Pid,
			Turn:        it.Agent.Turn,
		},
		Asks:    []inbox.Ask{},
		Actions: effects(it.Actions, with.buttons),
		Source:  it.Source,
		Unread:  it.Unread,
		Request: it.Request,
		Digest:  it.Digest,
		Former:  it.Former,
	}
	for _, a := range it.Asks {
		whole := strings.TrimSpace(a.Text)
		text := cutAsk(whole, limit)
		limit -= len([]rune(text))
		// Nobody can allow what they can't read whole. The app's card shows it.
		answerable := a.Kind != inbox.KindBlocked || text == whole
		ask := inbox.Ask{Key: a.Key, Kind: a.Kind, Text: text, Actions: effects(a.Actions, with.buttons && answerable)}
		// An answer names the options chosen, so their labels go whole.
		if with.options {
			ask.MultiSelect = a.MultiSelect
			for _, o := range a.Options {
				ask.Options = append(ask.Options, inbox.Option{Label: o.Label})
			}
		}
		c.Asks = append(c.Asks, ask)
	}
	return c
}

// effects returns the actions that take effect, their labels cut, or none
// unless keep is set.
func effects(actions []inbox.Action, keep bool) []inbox.Action {
	out := []inbox.Action{}
	for _, a := range actions {
		if keep && a.Kind == inbox.ActionEffect {
			a.Label, a.Description = cut(a.Label, maxLabel), ""
			out = append(out, a)
		}
	}
	return out
}

// cutAsk is cut for an ask's text, which keeps the line that says where to
// answer it.
func cutAsk(text string, limit int) string {
	const where = "\n\n" + inbox.InTerminal
	if said, ok := strings.CutSuffix(text, where); ok && limit > len(where) {
		return cut(said, limit-len(where)) + where
	}
	return cut(text, limit)
}

// cut returns s, or its start and an ellipsis when it is longer than limit
// characters.
func cut(s string, limit int) string {
	r := []rune(s)
	switch {
	case len(r) <= limit:
		return s
	case limit <= 0:
		return ""
	}
	return string(r[:limit-1]) + "…"
}

// cutStart returns s, or an ellipsis and its end when it is longer than limit
// characters: the end of a folder's path tells it from others.
func cutStart(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return "…" + string(r[len(r)-limit+1:])
}
