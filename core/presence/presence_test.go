package presence

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// say describes a report as `present until +<lease> input -<idle>`, or `away`
// with ` locked` when it says so.
func say(r Report) string {
	if r.Present {
		return fmt.Sprintf("present until +%v input -%v", r.Until.Sub(r.At), r.At.Sub(r.Input))
	}
	if r.Locked {
		return "away locked"
	}
	return "away"
}

func TestReports(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	idle := func(d time.Duration) Reading { return Reading{Idle: d} }
	lockedAt := func(d time.Duration) Reading { return Reading{Idle: d, Locked: true} }
	for _, c := range []struct {
		name  string
		steps []Reading
		want  []string
	}{
		{"at the start, someone at the machine", []Reading{idle(time.Second)}, []string{"present until +30m0s input -1s"}},
		{"at the start, nobody", []Reading{idle(6 * time.Minute)}, []string{"away"}},
		{"at the start, locked", []Reading{lockedAt(time.Second)}, []string{"away locked"}},
		{
			"nothing more while someone stays, until the renewal",
			[]Reading{idle(0), idle(time.Minute), idle(0), idle(time.Minute)},
			[]string{"present until +30m0s input -0s", "", "", "present until +30m0s input -1m0s"},
		},
		{
			"leaving after 2 minutes without input, and coming back",
			[]Reading{idle(0), idle(time.Minute + 59*time.Second), idle(2 * time.Minute), idle(6 * time.Minute), idle(2 * time.Second)},
			[]string{"present until +30m0s input -0s", "", "away", "", "present until +30m0s input -2s"},
		},
		{
			// The lock leaves the idle time near zero, and a renewal falls due
			// while it holds.
			"a lock while input is recent, then a renewal due and input at the lock screen",
			[]Reading{idle(0), lockedAt(time.Second), lockedAt(0), lockedAt(0), idle(0)},
			[]string{"present until +30m0s input -0s", "away locked", "", "", "present until +30m0s input -0s"},
		},
		{
			"a lock after leaving without one",
			[]Reading{idle(0), idle(3 * time.Minute), lockedAt(0), lockedAt(4 * time.Minute)},
			[]string{"present until +30m0s input -0s", "away", "away locked", ""},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			var tr tracker
			now := start
			for i, r := range c.steps {
				got := ""
				if report, ok := tr.next(r, now); ok {
					got = say(report)
				}
				if got != c.want[i] {
					t.Errorf("step %d (%+v): got %q, want %q", i, r, got, c.want[i])
				}
				now = now.Add(4 * time.Minute)
			}
		})
	}
}

func TestRenewsEveryTenMinutesWhileSomeoneStays(t *testing.T) {
	var tr tracker
	now := time.Unix(1_800_000_000, 0)
	var sent []time.Duration
	for elapsed := time.Duration(0); elapsed <= 25*time.Minute; elapsed += ReadEvery {
		if r, ok := tr.next(Reading{Idle: time.Second}, now.Add(elapsed)); ok {
			sent = append(sent, elapsed)
			if want := now.Add(elapsed + Lease); !r.Until.Equal(want) {
				t.Errorf("until %v, want %v", r.Until, want)
			}
		}
	}
	if fmt.Sprint(sent) != "[0s 10m0s 20m0s]" {
		t.Errorf("sent at %v", sent)
	}
}

func TestWatchReadsUntilStoppedAndSkipsAFailedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		readings := []Reading{{Idle: time.Second}}
		read := func(context.Context) (Reading, error) {
			mu.Lock()
			defer mu.Unlock()
			if len(readings) == 0 {
				return Reading{}, errors.New("no ioreg")
			}
			r := readings[0]
			readings = readings[1:]
			return r, nil
		}
		var got []string
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			Watch(ctx, read, func(r Report) { got = append(got, say(r)) }, slog.New(slog.DiscardHandler))
			close(done)
		}()
		synctest.Wait()
		time.Sleep(ReadEvery)
		synctest.Wait()
		mu.Lock()
		readings = []Reading{{Idle: 6 * time.Minute}}
		mu.Unlock()
		time.Sleep(ReadEvery)
		synctest.Wait()
		cancel()
		<-done
		if strings.Join(got, ", ") != "present until +30m0s input -1s, away" {
			t.Errorf("sent %q", got)
		}
	})
}

func TestParsesIOReg(t *testing.T) {
	hid := []byte(`+-o IOHIDSystem  <class IOHIDSystem>
    {
      "HIDIdleTime" = 6541634166
    }`)
	for _, c := range []struct {
		root string
		want Reading
	}{
		{`  "IOConsoleLocked" = No`, Reading{Idle: 6541634166, Locked: false}},
		{`  "IOConsoleLocked" = Yes`, Reading{Idle: 6541634166, Locked: true}},
	} {
		got, err := parseIOReg(hid, []byte(c.root))
		if err != nil || got != c.want {
			t.Errorf("%s: got %+v, %v", c.root, got, err)
		}
	}
	if _, err := parseIOReg(nil, []byte(`"IOConsoleLocked" = No`)); err == nil {
		t.Error("no idle time read")
	}
	if _, err := parseIOReg(hid, nil); err == nil {
		t.Error("no lock read")
	}
}
