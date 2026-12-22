// Package presence tells whether someone is at this machine, from the time
// since its last keyboard or mouse input and whether its screen is locked.
package presence

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"github.com/dbaggott/crook/core/inbox"
)

const (
	// AwayAfter is how long without input before the machine reports away.
	// Each phone counts the operator as away only after its own "Away after",
	// from the last input the report carries, so this stays at or below the
	// smallest of the phone's choices: a choice below it behaves as it.
	AwayAfter = 2 * time.Minute
	// Lease is how long a report that someone is at the machine holds unless
	// renewed, so that a machine that sleeps or stops can't keep it for good.
	Lease = 30 * time.Minute
	// RenewEvery is how often the report is renewed while someone stays.
	RenewEvery = 10 * time.Minute
	// ReadEvery is how often the machine's input is read.
	ReadEvery = 15 * time.Second
)

// Reading is what the machine says of its input.
type Reading struct {
	// Idle is the time since the last keyboard or mouse input.
	Idle time.Duration
	// Locked is whether the screen is locked.
	Locked bool
}

// Reader reads the machine's input.
type Reader func(ctx context.Context) (Reading, error)

// Report says whether someone is at the machine, as of At.
type Report struct {
	At      time.Time
	Present bool
	// Until is when a Present report ends unless another one renews it.
	Until time.Time
	// Input is when the last input was.
	Input time.Time
	// Locked is whether an away report is sent because the screen is locked.
	Locked bool
}

// Entry is r as a card and a peer carry it.
func (r Report) Entry() inbox.PresenceEntry {
	e := inbox.PresenceEntry{Present: r.Present, LastInputAtMs: r.Input.UnixMilli(), Locked: r.Locked, ObservedAtMs: r.At.UnixMilli()}
	if r.Present {
		e.PresentUntilMs = r.Until.UnixMilli()
	}
	return e
}

// Watch reads the machine's input with read every ReadEvery until ctx ends,
// and has send each report: once after the first read, when someone comes to
// or leaves the machine or its screen locks, and every RenewEvery while they
// stay. A read that fails sends nothing.
func Watch(ctx context.Context, read Reader, send func(Report), log *slog.Logger) {
	var t tracker
	failing := false
	for {
		r, err := read(ctx)
		switch {
		case err != nil && ctx.Err() != nil:
			return
		case err != nil:
			if !failing {
				log.Warn("could not read whether someone is at the machine; phones are not told until a read works", "error", err)
			}
			failing = true
		default:
			if failing {
				log.Info("read whether someone is at the machine again")
			}
			failing = false
			if report, ok := t.next(r, time.Now()); ok {
				send(report)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(ReadEvery):
		}
	}
}

// state is what a reading says of the machine.
type state int

const (
	// stateUnread is before the first reading, so that the first one sends.
	stateUnread state = iota
	statePresent
	stateAway
	stateLocked
)

// tracker turns readings into reports.
type tracker struct {
	// last is what the last reading said.
	last state
	// renewAt is when the report that someone is at the machine is renewed.
	renewAt time.Time
}

// next returns the report reading r at now makes, if any.
func (t *tracker) next(r Reading, now time.Time) (Report, bool) {
	// Locking leaves the idle time near zero, and input at the lock screen may
	// reset it, so a locked screen is nobody at the machine whatever the idle
	// time.
	said := stateAway
	switch {
	case r.Locked:
		said = stateLocked
	case r.Idle < AwayAfter:
		said = statePresent
	}
	report := Report{At: now, Present: said == statePresent, Input: now.Add(-r.Idle), Locked: said == stateLocked}
	send := said != t.last
	if said == statePresent {
		send = send || !now.Before(t.renewAt)
		if send {
			report.Until = now.Add(Lease)
			t.renewAt = now.Add(RenewEvery)
		}
	}
	t.last = said
	return report, send
}

// IOReg returns the reader of macOS's ioreg, or nil where the machine has
// none.
func IOReg() Reader {
	if _, err := exec.LookPath("ioreg"); err != nil {
		return nil
	}
	return readIOReg
}

func readIOReg(ctx context.Context) (Reading, error) {
	hid, err := exec.CommandContext(ctx, "ioreg", "-r", "-c", "IOHIDSystem", "-d", "1").Output()
	if err != nil {
		return Reading{}, fmt.Errorf("ioreg IOHIDSystem: %w", err)
	}
	root, err := exec.CommandContext(ctx, "ioreg", "-n", "Root", "-d", "1").Output()
	if err != nil {
		return Reading{}, fmt.Errorf("ioreg Root: %w", err)
	}
	return parseIOReg(hid, root)
}

var (
	idleTime = regexp.MustCompile(`"HIDIdleTime" = (\d+)`)
	locked   = regexp.MustCompile(`"IOConsoleLocked" = (Yes|No)`)
)

// parseIOReg reads the idle time, in nanoseconds, from ioreg's IOHIDSystem
// and the lock from its Root.
func parseIOReg(hid, root []byte) (Reading, error) {
	m := idleTime.FindSubmatch(hid)
	if m == nil {
		return Reading{}, errors.New("ioreg shows no HIDIdleTime")
	}
	idle, err := strconv.ParseInt(string(m[1]), 10, 64)
	if err != nil {
		return Reading{}, fmt.Errorf("ioreg's HIDIdleTime: %w", err)
	}
	l := locked.FindSubmatch(root)
	if l == nil {
		return Reading{}, errors.New("ioreg shows no IOConsoleLocked")
	}
	return Reading{Idle: time.Duration(idle), Locked: string(l[1]) == "Yes"}, nil
}
