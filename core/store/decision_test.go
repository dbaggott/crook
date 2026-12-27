package store

import (
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

var askedAt = time.UnixMilli(1766490000000)

func mustAsk(t *testing.T, s *Store, d Decision) string {
	t.Helper()
	id, err := s.Ask(d, askedAt)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestDecisionsAskedAtOnceHaveIDsOfTheirOwn(t *testing.T) {
	s := Open(t.TempDir())
	a, b := mustAsk(t, s, Decision{Question: "a"}), mustAsk(t, s, Decision{Question: "b"})
	open, _, err := s.OpenDecisions(askedAt)
	if err != nil || a == b || len(open) != 2 || open[0].ID != a || open[1].Question != "b" {
		t.Errorf("open = %+v, %v; want %s and %s", open, err, a, b)
	}
}

func TestTheFirstToSettleADecisionWins(t *testing.T) {
	s := Open(t.TempDir())
	id := mustAsk(t, s, Decision{Question: "a"})
	results := make([]error, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() { results[i] = s.Settle(id, Settlement{State: Answered, SettledBy: ByOperator}, askedAt) })
	}
	wg.Wait()
	won := 0
	for _, err := range results {
		if err == nil {
			won++
		} else if !errors.Is(err, ErrSettled) {
			t.Error(err)
		}
	}
	if won != 1 {
		t.Errorf("%d settled it", won)
	}
}

func TestADecisionExpires(t *testing.T) {
	s := Open(t.TempDir())
	id := mustAsk(t, s, Decision{Question: "a", ExpiresAtMs: askedAt.Add(time.Hour).UnixMilli()})
	if d, err := s.Decision(id, askedAt.Add(time.Hour-1)); err != nil || d.State != Unsettled {
		t.Errorf("before: %+v, %v", d, err)
	}
	if err := s.Settle(id, Settlement{State: Answered}, askedAt.Add(time.Hour)); !errors.Is(err, ErrSettled) {
		t.Errorf("an answer once its time was up: %v", err)
	}
	if d, err := s.Decision(id, askedAt); err != nil || d.State != Expired || d.SettledBy != ByTime {
		t.Errorf("after: %+v, %v", d, err)
	}
}

// Agents' records and decisions share a folder.
func TestDecisionsAndRecordsLeaveEachOtherAlone(t *testing.T) {
	s := Open(t.TempDir())
	id := mustAsk(t, s, Decision{Question: "a"})
	if err := s.Prune(func(Agent) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if all, err := s.All(); err != nil || len(all) != 0 {
		t.Errorf("records = %v, %v", all, err)
	}
	if d, err := s.Decision(id, askedAt); err != nil || d.State != Unsettled {
		t.Errorf("%+v, %v", d, err)
	}
}

func TestOnlyDecisionsSettledLongAgoAreDropped(t *testing.T) {
	s := Open(t.TempDir())
	open, settled := mustAsk(t, s, Decision{Question: "open"}), mustAsk(t, s, Decision{Question: "settled"})
	if err := s.Settle(settled, Settlement{State: Withdrawn}, askedAt); err != nil {
		t.Fatal(err)
	}
	first, err1 := s.EndWait(settled, nil)
	again, err2 := s.EndWait(settled, []string{"late"})
	if err := errors.Join(err1, err2); err != nil || !first || again {
		t.Fatal(err)
	}
	for _, c := range []struct {
		after time.Duration
		kept  bool
	}{{settledKept - time.Minute, true}, {settledKept + time.Minute, false}} {
		now := time.Now().Add(c.after)
		if all, _, err := s.OpenDecisions(now); err != nil || len(all) != 1 || all[0].ID != open {
			t.Errorf("open = %+v, %v", all, err)
		}
		if _, err := s.Decision(settled, now); (err == nil) != c.kept {
			t.Errorf("after %v: %v, want kept %v", c.after, err, c.kept)
		}
	}
	if _, err := os.Stat(s.leftFile(settled)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("that it was left stays: %v", err)
	}
}

func TestADecisionsIDIsNoPath(t *testing.T) {
	if _, err := Open(t.TempDir()).Decision("../x", askedAt); err == nil {
		t.Error("read it")
	}
}

// One that never can be read must not hold up the list for good.
func TestADamagedDecisionHidesNoOther(t *testing.T) {
	s := Open(t.TempDir())
	good, bad := mustAsk(t, s, Decision{Question: "a"}), mustAsk(t, s, Decision{Question: "b"})
	if err := os.WriteFile(s.decisionFile(bad), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if open, _, err := s.OpenDecisions(askedAt); err != nil || len(open) != 1 || open[0].ID != good {
		t.Errorf("open = %+v, %v", open, err)
	}
	if _, err := s.Decision(bad, askedAt); err == nil {
		t.Error("read a damaged one")
	}
}

// unreadable has the file at path be one that can't be read as a file.
func unreadable(t *testing.T, path string) {
	t.Helper()
	if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
		t.Fatal(err)
	}
}

func TestADecisionOnceListedNeedsNoOtherRead(t *testing.T) {
	s := Open(t.TempDir())
	id := mustAsk(t, s, Decision{Question: "a", ExpiresAtMs: askedAt.Add(time.Hour).UnixMilli()})
	listed := func(s *Store, now time.Time) (open, unread int) {
		t.Helper()
		o, u, err := s.OpenDecisions(now)
		if err != nil {
			t.Fatal(err)
		}
		return len(o), len(u)
	}
	if open, unread := listed(s, askedAt); open != 1 || unread != 0 {
		t.Fatalf("%d open, %d unread", open, unread)
	}
	unreadable(t, s.decisionFile(id))
	if open, unread := listed(s, askedAt); open != 1 || unread != 0 {
		t.Errorf("one listed before: %d open, %d unread", open, unread)
	}
	if open, unread := listed(Open(s.dir), askedAt); open != 0 || unread != 1 {
		t.Errorf("one never listed: %d open, %d unread", open, unread)
	}
	if open, unread := listed(s, askedAt.Add(time.Hour)); open != 0 || unread != 0 {
		t.Errorf("its time up: %d open, %d unread", open, unread)
	}
}

// That it was settled is known from the settlement's name alone.
func TestASettledDecisionIsNotOpenWhateverCanBeRead(t *testing.T) {
	s := Open(t.TempDir())
	id := mustAsk(t, s, Decision{Question: "a"})
	if err := s.Settle(id, Settlement{State: Answered}, askedAt); err != nil {
		t.Fatal(err)
	}
	unreadable(t, s.decisionFile(id))
	unreadable(t, s.settledFile(id))
	if open, unread, err := s.OpenDecisions(askedAt); err != nil || len(open) != 0 || len(unread) != 0 {
		t.Errorf("open = %v, unread = %v, %v", open, unread, err)
	}
}
