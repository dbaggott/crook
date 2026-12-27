package assistant

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

var errUnsent = errors.New("unsent")

// shows fails the test unless the operator sees shown cards and waiting ones
// wait for the assistant.
func (tr *trip) shows(when string, shown, waiting int) {
	tr.t.Helper()
	l, err := tr.Inbox.Items(tr.t.Context())
	if err != nil || len(l.Items) != shown || len(l.Waiting) != waiting {
		tr.t.Errorf("%s: %d cards show and %d wait, %v; want %d and %d", when, len(l.Items), len(l.Waiting), err, shown, waiting)
	}
}

// waits has a card wait for d.
func (tr *trip) waits(d time.Duration) {
	tr.t.Helper()
	seconds := int(d / time.Second)
	if _, err := tr.Setting.Change(inbox.AssistantRequest{WaitSeconds: &seconds}, tr.now); err != nil {
		tr.t.Fatal(err)
	}
}

// timesOut has the time of the agent's card be up.
func (tr *trip) timesOut() {
	tr.t.Helper()
	all, err := tr.Inbox.Store.All()
	for a := range all {
		err = tr.Inbox.Store.Update(a, func(r *store.Record, _ bool) error {
			if r.WaitsUntilMs == 0 {
				tr.t.Error("it did not wait")
			}
			r.WaitsUntilMs = 1
			return nil
		})
	}
	if err != nil {
		tr.t.Fatal(err)
	}
}

func TestAnAnsweredCardIsNeverShown(t *testing.T) {
	tr := newTrip(t, red)
	tr.meanwhile = func() { tr.shows("while it is judged", 0, 1) }
	tr.asks(question)
	tr.shows("once asked", 0, 1)
	tr.look()
	// Until the agent starts its turn.
	tr.shows("once answered", 0, 1)
	if len(tr.host.sent) != 1 || len(tr.logged(store.EventPressed)) != 1 {
		t.Errorf("sent %q, logged %+v", tr.host.sent, tr.logged(store.EventPressed))
	}
}

func TestACardIsShownAsSoonAsItIsLeft(t *testing.T) {
	leave := Verdict{Do: DoLeave, Why: "a product choice"}
	for name, c := range map[string]struct {
		ask     inbox.ReportAsk
		verdict []Verdict
		prepare func(*trip)
	}{
		"by its verdict":                {question, []Verdict{leave}, func(*trip) {}},
		"since it fails":                {question, nil, func(*trip) {}},
		"since GitHub can't be read":    {merge, nil, func(tr *trip) { tr.pulls.unread = true }},
		"since the checks still run":    {merge, []Verdict{doMerge}, func(tr *trip) { tr.pulls.why = "checks run" }},
		"since the merge can't be made": {merge, []Verdict{doMerge}, func(tr *trip) { tr.pulls.why, tr.pulls.never = "closed", true }},
		"since the agent can't be told": {question, []Verdict{red}, func(tr *trip) { tr.host.fail = errUnsent }},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTrip(t, c.verdict...)
			tr.asks(c.ask)
			tr.shows("once asked", 0, 1)
			c.prepare(tr)
			tr.now = tr.now.Add(time.Second)
			tr.look()
			tr.shows("once left", 1, 0)
			tr.repeats(c.ask)
			tr.shows("once repeated", 1, 0)
		})
	}
}

func TestWhyTheAssistantAnswersNothing(t *testing.T) {
	silent := func(inbox.AssistantSetting) []Heard { return []Heard{{Err: errUnsent}} }
	for name, stop := range map[string]func(*trip){
		"turned off":              func(tr *trip) { tr.set(Setting{Instructions: words}) },
		"a setting it can't read": func(tr *trip) { _ = os.WriteFile(string(tr.Setting), []byte("{"), 0o600) },
		"a log it can't read": func(tr *trip) {
			_ = os.Remove(tr.Inbox.Store.LogFile())
			_ = os.Mkdir(tr.Inbox.Store.LogFile(), 0o700)
			tr.set(Setting{On: true, Instructions: "other"})
		},
		"asleep": func(tr *trip) { tr.now = tr.now.Add(maxGap + time.Second) },
		"a peer that doesn't answer": func(tr *trip) {
			tr.others = silent
			tr.now = tr.now.Add(maxGap + time.Second)
			tr.Sharing.ask(t.Context())
		},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTrip(t)
			tr.follow()
			if err := tr.Stopped(); err != nil {
				t.Fatalf("before: %v", err)
			}
			stop(tr)
			tr.follow()
			if tr.Stopped() == nil {
				t.Error("it says that it works")
			}
		})
	}
}

func TestAnAnsweredAgentHasTimeToStart(t *testing.T) {
	tr := newTrip(t, red)
	tr.waits(2 * time.Second)
	tr.asks(question)
	tr.look()
	l, err := tr.Inbox.Items(t.Context())
	if err != nil || len(l.Waiting) != 1 || time.Until(l.NextShown()) < 5*time.Second {
		t.Errorf("the answered card shows at %v, %v", l.NextShown(), err)
	}
}

func TestAFailureLeavesTimeToTryAgain(t *testing.T) {
	tr := newTrip(t)
	tr.waits(5 * time.Minute)
	tr.asks(question)
	tr.look()
	tr.shows("after a failure", 0, 1)
	tr.now = tr.now.Add(tryAgain)
	tr.look()
	tr.shows("after one whose next try would be too late", 1, 0)
}

func TestWhatIsNotJudgedDoesNotWait(t *testing.T) {
	check := inbox.ReportAsk{Kind: inbox.KindCheck, Text: "look at it"}
	for name, c := range map[string]struct {
		asks    []inbox.ReportAsk
		prepare func(*trip)
	}{
		"a check":                       {[]inbox.ReportAsk{check}, func(*trip) {}},
		"done":                          {[]inbox.ReportAsk{{Kind: inbox.KindDone, Text: "all done"}}, func(*trip) {}},
		"a merge and more":              {[]inbox.ReportAsk{merge, question}, func(*trip) {}},
		"another repo":                  {[]inbox.ReportAsk{merge}, func(tr *trip) { tr.set(Setting{On: true, Instructions: words}) }},
		"the assistant is off":          {[]inbox.ReportAsk{question}, func(tr *trip) { tr.set(Setting{Instructions: words}) }},
		"the operator set no wait":      {[]inbox.ReportAsk{question}, func(tr *trip) { tr.waits(0) }},
		"the server does not run":       {[]inbox.ReportAsk{question}, func(tr *trip) { tr.now = tr.now.Add(maxGap + time.Second) }},
		"it has yet to hear of changes": {[]inbox.ReportAsk{question}, func(tr *trip) { tr.now = tr.now.Add(maxGap + time.Second); _, _ = tr.Sharing.attend() }},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTrip(t)
			c.prepare(tr)
			tr.asks(c.asks...)
			tr.shows("once asked", 1, 0)
		})
	}
}

func TestACardWaitsOnce(t *testing.T) {
	tr := newTrip(t)
	tr.asks(question)
	tr.repeats(question)
	tr.shows("repeated in time", 0, 1)
	tr.timesOut()
	tr.shows("its time up", 1, 0)
	tr.repeats(question)
	tr.shows("repeated after", 1, 0)
	// As a writer that does not say that it repeats itself.
	tr.asks(question)
	tr.shows("asked again with nothing in between", 1, 0)
	other := question
	other.Text = "how big?"
	tr.asks(other)
	tr.shows("asked something else", 0, 1)
}

func TestTurningItOnHidesNoCard(t *testing.T) {
	tr := newTrip(t)
	tr.set(Setting{Instructions: words})
	tr.asks(question)
	tr.set(Setting{On: true, Instructions: words})
	tr.shows("turned on", 1, 0)
	tr.repeats(question)
	tr.shows("repeated since", 1, 0)
}

func TestTheNextCardGoesByANewWait(t *testing.T) {
	tr := newTrip(t)
	until := func() time.Duration {
		l, err := tr.Inbox.Items(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return time.Until(l.NextShown()).Round(10 * time.Second)
	}
	tr.asks(question)
	if got := until(); got != defaultWait*time.Second {
		t.Errorf("waits %s", got)
	}
	tr.waits(5 * time.Minute)
	if got := until(); got != defaultWait*time.Second {
		t.Errorf("the one that waits already waits %s now", got)
	}
	other := question
	other.Text = "how big?"
	tr.asks(other)
	if got := until(); got != 5*time.Minute {
		t.Errorf("the next one waits %s", got)
	}
}

func TestADecisionWaits(t *testing.T) {
	ask := func(tr *trip, d store.Decision) {
		t.Helper()
		d.Question, d.About = "red?", "x"
		if _, err := tr.Inbox.Ask(t.Context(), inbox.Reporter{}, d, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	tr := newTrip(t, Verdict{Do: DoLeave, Why: "a product choice"})
	ask(tr, store.Decision{})
	// The agent, which has made no report, has a card of its own.
	tr.shows("once asked", 1, 1)
	tr.look()
	tr.shows("once left", 2, 0)

	tr = newTrip(t)
	ask(tr, store.Decision{ExpiresAtMs: time.Now().Add(10 * time.Second).UnixMilli()})
	tr.shows("one that expires before its wait is over", 2, 0)
}

func TestTheWaitIsShared(t *testing.T) {
	tr := newTrip(t)
	give := func(o Setting) Setting {
		t.Helper()
		if _, err := tr.Sharing.Receive(inbox.AssistantSetting(o)); err != nil {
			t.Fatal(err)
		}
		s, err := tr.Setting.Read()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	mine, _ := tr.Setting.Read()
	older := mine
	older.WaitSeconds, older.ChangedAtMs = 0, mine.ChangedAtMs+1
	if s := give(older); s.WaitSeconds != defaultWait {
		t.Errorf("a crook that knows of no wait made it %d", s.WaitSeconds)
	}
	newer := mine
	newer.WaitSeconds, newer.WaitChangedAtMs = 90, 5
	if s := give(newer); s.WaitSeconds != 90 || !s.On {
		t.Errorf("took %+v", s)
	}
	far := mine
	far.On, far.SwitchedAtMs, far.WaitSeconds, far.WaitChangedAtMs = false, mine.SwitchedAtMs+1, 1<<30, 6
	if s := give(far); s.WaitSeconds != maxWait || s.On {
		t.Errorf("a wait out of bounds made it %+v", s)
	}
	tooLong := maxWait + 1
	if _, err := tr.Setting.Change(inbox.AssistantRequest{WaitSeconds: &tooLong}, tr.now); err == nil {
		t.Error("the operator can set a wait out of bounds")
	}
}
