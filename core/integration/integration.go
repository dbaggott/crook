// Package integration holds what crook asks of a program that agents run in,
// such as Herdr, and a definition for each one it knows. An integration adds
// what it sees of an agent and can do for it. It decides no card.
package integration

import (
	"context"
	"errors"

	"github.com/dbaggott/crook/core/herdr"
)

// Integrations are the definitions crook knows. This is the one place that
// lists them.
func Integrations() []Integration {
	return []Integration{NewHerdr(herdr.ExecRunner{})}
}

// ErrNotInstalled is why Agents, Find and Watch fail where the integration's
// program is not on the machine.
var ErrNotInstalled = errors.New("not installed")

// Integration is a program that agents run in, each at a place of its own that
// the integration has an address for, such as a terminal.
type Integration interface {
	Terminal
	// Name names it on cards and in records.
	Name() string
	// Title is its name as the operator knows it.
	Title() string
	// Hosts reports whether getenv is that of a program started in one of its
	// places.
	Hosts(getenv func(string) string) bool
	// Agents returns what runs in each of its places on this machine, and the
	// places that could not be read.
	Agents(ctx context.Context) ([]Agent, []Unread, error)
	// Find returns what runs as the process group that pid leads, in the
	// foreground of one of its places.
	Find(ctx context.Context, pid int) (Agent, bool, error)
	// At returns what runs at a's place now, whatever that is, or false once
	// the place is gone.
	At(ctx context.Context, a Agent) (Agent, bool, error)
	// Watch calls changed once it follows the integration, and then whenever
	// what Agents returns may have changed in a way that changes a card, until
	// ctx or its events end.
	Watch(ctx context.Context, changed func()) error
	// Changed tells whoever follows the integration that crook's record of a
	// changed.
	Changed(ctx context.Context, a Agent) error
	// Forget removes what a's Former has Kept.
	Forget(ctx context.Context, a Agent) error
	// Close ends what runs at a's place and removes the place.
	Close(ctx context.Context, a Agent) error
}

// Terminal reads and types at the places of agents.
type Terminal interface {
	// Screen returns the text on a's screen.
	Screen(ctx context.Context, a Agent) (string, error)
	// Send gives the text to an agent that waits for its next prompt. One that
	// knows the agent's status refuses a blocked one.
	Send(ctx context.Context, a Agent, text string) error
	// Answer types text where a blocked agent's screen was seen to take it.
	Answer(ctx context.Context, a Agent, text string) error
	// Keys presses named keys.
	Keys(ctx context.Context, a Agent, keys ...string) error
}

// Ability is something an integration may be able to do for an agent.
type Ability uint

const (
	// ReadScreen is Screen, SendText Send and Answer, PressKeys Keys, and
	// ClosePlace Close.
	ReadScreen Ability = 1 << iota
	SendText
	PressKeys
	// EndAgent is that the agent's place outlives the agent, so that crook may
	// end its process.
	EndAgent
	ClosePlace
	// GoTo is that a surface can take the operator to the agent's address.
	GoTo
)

// Agent is what an integration sees at one of its places.
type Agent struct {
	// Address names the place, Where says where that is, and Title what the
	// agent there is about, both for the operator.
	Address, Where, Title string
	// Pid leads the process group in the foreground of the place: the agent's
	// process. It is 0 when nothing runs there.
	Pid int
	// Harness is the agent's, empty when what runs there reports no status
	// and so is no agent.
	Harness string
	// State is the agent's status, Kind what a blocked one waits for, when it
	// said, and Message what it says of it.
	State, Kind, Message string
	// Turn is how many turns the integration has counted at the place.
	Turn uint64
	// Can are the abilities the integration has for it.
	Can Ability
	// Former is what an earlier crook called the agent and kept at its place,
	// or nil.
	Former *Former
}

// Former is what an earlier crook, which kept its state in the integration
// itself, left at an agent's place.
type Former struct {
	// Prefix is what the ids of the agent's cards began with.
	Prefix string
	// Kept is what is still there, for Forget to remove, or nil.
	Kept *Kept
}

// Kept is what an earlier crook kept of an agent.
type Kept struct {
	// Pid is the agent's process, which may be behind the one at the place now,
	// or have ended, and Prefix what the ids of its cards began with.
	Pid    int
	Prefix string
	// Report is its report, as this crook reads it, and Dismissed and Refused
	// what the record of an agent has by those names, with ids of that prefix.
	Report, Dismissed, Refused string
}

// Unread is a place of the named integration that could not be read, and why.
type Unread struct {
	Integration, Address string
	Err                  error
}

func (u Unread) Error() string { return u.Address + ": " + u.Err.Error() }

func (u Unread) Unwrap() error { return u.Err }
