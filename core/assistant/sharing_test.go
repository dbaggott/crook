package assistant

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dbaggott/crook/core/inbox"
)

var unreachable = Heard{Err: errors.New("no route to host")}

// machine is one of the operator's, whose sharing reaches the others while
// both are awake.
type machine struct {
	*Sharing
	awake bool
	peers []*machine
}

func newMachine(t *testing.T, now func() time.Time) *machine {
	m := &machine{awake: true}
	m.Sharing = NewSharing(File(t.TempDir()+"/assistant.json"), m, now, slog.New(slog.DiscardHandler))
	return m
}

func (m *machine) TellSetting(_ context.Context, s inbox.AssistantSetting) (heard []Heard, _ error) {
	for _, p := range m.peers {
		if !p.awake {
			heard = append(heard, unreachable)
			continue
		}
		set, err := p.Receive(s)
		heard = append(heard, Heard{Setting: set, Err: err})
	}
	return heard, nil
}

func (m *machine) read(t *testing.T) Setting {
	t.Helper()
	s, err := m.setting.Read()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (m *machine) may(t *testing.T) bool {
	t.Helper()
	missed(t, m.Sharing)
	return m.setting.stopped(m.now()) == nil
}

// missed reports whether a change may have been missed, once the server of s has
// looked.
func missed(t *testing.T, s *Sharing) bool {
	t.Helper()
	l, err := s.attend()
	if err != nil {
		t.Fatal(err)
	}
	return l.MissedAtMs != 0
}

// fleet is machines that all know each other, on one clock.
type fleet struct {
	t   *testing.T
	now time.Time
	all []*machine
}

func newFleet(t *testing.T, n int) *fleet {
	f := &fleet{t: t, now: time.UnixMilli(1_800_000_000_000)}
	for range n {
		f.all = append(f.all, newMachine(t, func() time.Time { return f.now }))
	}
	for _, m := range f.all {
		m.peers = slices.DeleteFunc(slices.Clone(f.all), func(o *machine) bool { return o == m })
	}
	f.round()
	f.change(f.all[0], all(Setting{On: true, Instructions: words, MergeRepos: []string{"o/r"}}))
	f.round()
	return f
}

// round has each machine that is awake ask the others.
func (f *fleet) round() {
	for range f.all {
		for _, m := range f.all {
			if m.awake {
				m.ask(f.t.Context())
			}
		}
	}
}

// pass is d going by, in which those awake run on.
func (f *fleet) pass(d time.Duration) {
	f.t.Helper()
	for end := f.now.Add(d); f.now.Before(end); {
		f.now = f.now.Add(readSetting)
		for _, m := range f.all {
			if m.awake {
				if _, err := m.attend(); err != nil {
					f.t.Fatal(err)
				}
			}
		}
	}
}

func (f *fleet) change(m *machine, c inbox.AssistantRequest) {
	f.t.Helper()
	f.now = f.now.Add(time.Millisecond)
	if _, err := m.setting.Change(c, f.now); err != nil {
		f.t.Fatal(err)
	}
}

func switched(on bool) inbox.AssistantRequest { return inbox.AssistantRequest{On: &on} }

func TestASleeperLearnsOfTheChangeBeforeItActs(t *testing.T) {
	f := newFleet(t, 2)
	laptop, server := f.all[0], f.all[1]
	if !laptop.may(t) || !server.may(t) {
		t.Fatal("not both are on at first")
	}
	laptop.awake = false
	f.pass(time.Hour)
	if !server.may(t) {
		t.Error("the one awake stopped because the other sleeps")
	}
	f.change(server, switched(false))
	server.ask(t.Context())
	f.pass(time.Hour)

	server.awake, laptop.awake = false, true
	if laptop.may(t) {
		t.Error("it acts before it heard from the other")
	}
	laptop.ask(t.Context())
	f.pass(time.Hour)
	if laptop.may(t) {
		t.Error("it acts though the other did not answer")
	}
	server.awake = true
	laptop.ask(t.Context())
	if s := laptop.read(t); s.On || s.Instructions != words || missed(t, laptop.Sharing) {
		t.Errorf("after the answer it has %+v", s)
	}
}

func TestASleeperTakesOtherWords(t *testing.T) {
	f := newFleet(t, 2)
	laptop, server := f.all[0], f.all[1]
	laptop.awake = false
	f.pass(time.Hour)
	narrow, none := "nothing but typos", []string{}
	f.change(server, inbox.AssistantRequest{Instructions: &narrow, MergeRepos: &none})
	laptop.awake = true
	// Turned off there before it hears, which must not bring back its old words.
	f.change(laptop, switched(false))
	f.round()
	for _, m := range f.all {
		if s := m.read(t); s.On || s.Instructions != narrow || len(s.MergeRepos) != 0 {
			t.Errorf("a machine has %+v", s)
		}
	}
}

func TestTurningItOnAfterTheGapNeedsNoAnswer(t *testing.T) {
	f := newFleet(t, 2)
	laptop, server := f.all[0], f.all[1]
	laptop.awake = false
	f.pass(time.Hour)
	laptop.awake, server.awake = true, false
	if laptop.may(t) {
		t.Fatal("it acts before it heard")
	}
	f.change(laptop, switched(true))
	if !laptop.may(t) {
		t.Error("it waits though the operator just turned it on")
	}
	laptop.awake = false
	f.pass(time.Hour)
	laptop.awake = true
	if laptop.may(t) {
		t.Error("that holds after another gap")
	}
}

// Any of them may be the one that knows, also when another was awake all along
// but offline.
func TestAllTheOthersHaveToAnswer(t *testing.T) {
	f := newFleet(t, 3)
	a, b, c := f.all[0], f.all[1], f.all[2]
	a.awake = false
	f.pass(time.Hour)
	f.change(c, switched(false))
	a.awake, c.awake = true, false
	if a.ask(t.Context()) || a.may(t) {
		t.Error("it acts on the word of one that did not hear of it")
	}
	c.awake = true
	heard := a.ask(t.Context())
	a.ask(t.Context()) // passes on what it heard
	if !heard || a.read(t).On || b.read(t).On {
		t.Errorf("all answered, and they have %+v and %+v", a.read(t), b.read(t))
	}
}

// The time of a switch may be of a clock that is ahead, and says nothing of
// this machine's gap.
func TestASwitchFromAClockAheadCoversNoGap(t *testing.T) {
	f := newFleet(t, 2)
	laptop, server := f.all[0], f.all[1]
	ahead := f.now.Add(2 * time.Hour)
	if _, err := server.setting.Change(switched(true), ahead); err != nil {
		t.Fatal(err)
	}
	f.round()
	laptop.awake = false
	f.pass(time.Hour)
	laptop.awake, server.awake = true, false
	if laptop.may(t) {
		t.Error("it acts though it slept")
	}
}

func TestWordsGivenAgainAreTheLatest(t *testing.T) {
	f := newFleet(t, 2)
	laptop, server := f.all[0], f.all[1]
	laptop.awake = false
	wide, repos := "everything", []string{"o/r", "o/s"}
	f.change(server, inbox.AssistantRequest{Instructions: &wide, MergeRepos: &repos})
	f.change(laptop, all(Setting{On: true, Instructions: words, MergeRepos: []string{"o/r"}}))
	laptop.awake = true
	f.round()
	if s := server.read(t); s.Instructions != words || len(s.MergeRepos) != 1 {
		t.Errorf("the older words are back: %+v", s)
	}
}

func TestAStoppedServerIsAGapAndAQuickRestartIsNot(t *testing.T) {
	f := newFleet(t, 2)
	m := f.all[0]
	again := func() *Sharing { return NewSharing(m.setting, m, m.now, m.log) }
	f.now = f.now.Add(20 * time.Second)
	if missed(t, again()) {
		t.Error("a quick restart counts as a gap")
	}
	f.now = f.now.Add(time.Hour)
	if !missed(t, again()) {
		t.Error("it acts after an hour without a server")
	}
	// Another restart does not make it known.
	f.now = f.now.Add(20 * time.Second)
	if !missed(t, again()) {
		t.Error("a restart made it known")
	}
	st, err := State(m.setting, newTrip(t).Inbox.Store, &trip{})
	if err != nil || st.Problem != waiting {
		t.Errorf("shown as %+v, %v", st, err)
	}
}

func TestAnAnswerFromBeforeAnotherGapDoesNotCount(t *testing.T) {
	f := newFleet(t, 2)
	m := f.all[0]
	f.now = f.now.Add(time.Hour)
	m.others = tells(func(s inbox.AssistantSetting) []Heard {
		f.now = f.now.Add(time.Hour)
		return []Heard{{Setting: s}}
	})
	m.ask(t.Context())
	if m.may(t) {
		t.Error("it slept while it asked, and acts")
	}
}

type tells func(inbox.AssistantSetting) []Heard

func (f tells) TellSetting(_ context.Context, s inbox.AssistantSetting) ([]Heard, error) {
	return f(s), nil
}

func TestWhichSettingWins(t *testing.T) {
	set := func(on bool, switched, changed int64, words string) Setting {
		return Setting{On: on, SwitchedAtMs: switched, ChangedAtMs: changed, Instructions: words, MergeRepos: []string{}}
	}
	for name, c := range map[string]struct{ mine, theirs, want Setting }{
		"a later off":                    {set(true, 1, 1, "a"), set(false, 2, 1, "a"), set(false, 2, 1, "a")},
		"an earlier off":                 {set(true, 2, 1, "a"), set(false, 1, 1, "a"), set(true, 2, 1, "a")},
		"a later on":                     {set(false, 1, 1, "a"), set(true, 2, 1, "a"), set(true, 2, 1, "a")},
		"each part on its own":           {set(true, 1, 2, "new"), set(false, 2, 1, "old"), set(false, 2, 2, "new")},
		"off, both from an older crook":  {set(true, 0, 2, "a"), set(false, 0, 1, "b"), set(false, 0, 2, "a")},
		"on, both from an older crook":   {set(false, 0, 1, "a"), set(true, 0, 1, "a"), set(false, 0, 1, "a")},
		"one never set is no off":        {set(true, 0, 1, "a"), set(false, 0, 0, ""), set(true, 0, 1, "a")},
		"one never set takes all":        {set(false, 0, 0, ""), set(true, 0, 1, "a"), set(true, 0, 1, "a")},
		"on with no words is refused":    {set(false, 1, 0, ""), set(true, 2, 0, ""), set(false, 1, 0, "")},
		"a repo that is none is refused": {set(false, 1, 1, "a"), Setting{ChangedAtMs: 2, Instructions: "b", MergeRepos: []string{"--all"}}, set(false, 1, 1, "a")},
	} {
		m := newMachine(t, time.Now)
		if _, _, err := m.setting.merge(c.mine, time.Now()); err != nil && c.mine.Instructions != "" {
			t.Fatal(err)
		}
		_, _ = m.Receive(inbox.AssistantSetting(c.theirs))
		if got := m.read(t); !got.same(c.want) || !got.sameStamps(c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestASwitchIsLaterThanTheOneItReplaces(t *testing.T) {
	m := newMachine(t, time.Now)
	ahead := time.Now().Add(time.Hour).UnixMilli()
	if _, err := m.Receive(inbox.AssistantSetting{On: true, SwitchedAtMs: ahead, Instructions: words, ChangedAtMs: ahead}); err != nil {
		t.Fatal(err)
	}
	if s, err := m.setting.Change(switched(false), time.Now()); err != nil || s.On || s.SwitchedAtMs <= ahead {
		t.Errorf("off gave %+v, %v", s, err)
	}
	// Off again is a later off, for a machine that was turned on in between.
	was := m.read(t).SwitchedAtMs
	if s, err := m.setting.Change(switched(false), time.Now()); err != nil || s.SwitchedAtMs <= was {
		t.Errorf("off again gave %+v, %v", s, err)
	}
}

// What another machine knows by then stops a press, also here where nothing
// was missed.
func TestTheOthersAreAskedBeforeEachEffect(t *testing.T) {
	for _, asked := range []struct {
		ask     inbox.ReportAsk
		verdict Verdict
	}{{question, red}, {merge, doMerge}} {
		tr := newTrip(t, asked.verdict)
		tr.asks(asked.ask)
		tr.meanwhile = func() {
			tr.others = func(s inbox.AssistantSetting) []Heard {
				s.On, s.SwitchedAtMs = false, s.SwitchedAtMs+1
				return []Heard{{Setting: s}}
			}
		}
		tr.look()
		if len(tr.asked) != 1 || len(tr.host.sent)+len(tr.pulls.merged) != 0 {
			t.Errorf("judged %d times, sent %q, merged %q", len(tr.asked), tr.host.sent, tr.pulls.merged)
		}
	}
}

func TestACardWaitsForTheAnswerAndIsThenJudged(t *testing.T) {
	tr := newTrip(t, red)
	tr.asks(question)
	tr.look()
	tr.request++
	tr.now = tr.now.Add(time.Hour)
	tr.others = func(inbox.AssistantSetting) []Heard { return []Heard{unreachable} }
	tr.verdicts = []Verdict{red}
	tr.asks(question)
	tr.look()
	if len(tr.asked) != 1 || len(tr.logged("held")) != 0 {
		t.Fatalf("judged %d times before the answer", len(tr.asked))
	}
	tr.others = func(s inbox.AssistantSetting) []Heard { return []Heard{{Setting: s}} }
	tr.look()
	if len(tr.asked) != 2 || len(tr.host.sent) != 2 {
		t.Errorf("judged %d times, sent %q", len(tr.asked), tr.host.sent)
	}
}

// Whoever turns it on where it was on already is told that this lets it go on.
func TestTurningItOnAgainLetsTheAutopilotGoOn(t *testing.T) {
	tr := newTrip(t, red)
	tr.look()
	tr.now = tr.now.Add(time.Hour)
	tr.others = func(inbox.AssistantSetting) []Heard { return []Heard{unreachable} }
	tr.asks(question)
	tr.look()
	if len(tr.asked) != 0 {
		t.Fatal("judged before the answer")
	}
	if _, err := tr.Setting.Change(switched(true), tr.now); err != nil {
		t.Fatal(err)
	}
	tr.look()
	if len(tr.host.sent) != 1 {
		t.Errorf("sent %q", tr.host.sent)
	}
}

// A card left by the old words, after others were given elsewhere, is judged by
// those once they are here.
func TestACardLeftBeforeTheWordsCameIsJudgedAgain(t *testing.T) {
	tr := newTrip(t, Verdict{Do: DoLeave, Why: "a product choice"}, red)
	tr.asks(question)
	given := tr.now.UnixMilli() + 1
	tr.now = tr.now.Add(10 * time.Second)
	tr.look()
	tr.now = tr.now.Add(10 * time.Second)
	if _, err := tr.Sharing.Receive(inbox.AssistantSetting{Instructions: "colours too", MergeRepos: []string{}, ChangedAtMs: given}); err != nil {
		t.Fatal(err)
	}
	tr.look()
	if len(tr.asked) != 2 || len(tr.host.sent) != 1 {
		t.Errorf("judged %d times, sent %q", len(tr.asked), tr.host.sent)
	}
}

func TestAnUnkeptGapStopsIt(t *testing.T) {
	f := newFleet(t, 1)
	m := f.all[0]
	if !m.may(t) {
		t.Fatal("one alone does not act")
	}
	f.pass(readSetting)
	if err := os.WriteFile(string(m.setting)+".local", []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if m.may(t) {
		t.Error("it acts with no sign of when it ran")
	}
	m.ask(t.Context())
	if !m.may(t) {
		t.Error("one alone has nobody to wait for")
	}
}

func TestRunAsksAtAChangeAndUntilAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMachine(t, time.Now)
		var told []Setting
		m.others = tells(func(s inbox.AssistantSetting) []Heard {
			told = append(told, Setting(s))
			if len(told) < 4 {
				return []Heard{unreachable}
			}
			return []Heard{{Setting: s}}
		})
		if _, err := m.setting.Change(all(Setting{On: true, Instructions: words}), time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go m.run(ctx)
		wait := func(d time.Duration) { time.Sleep(d); synctest.Wait() }
		wait(time.Second)
		if m.may(t) {
			t.Error("it acts with no answer")
		}
		wait(time.Minute)
		if !m.may(t) || len(told) < 4 {
			t.Fatalf("after a minute it was told %d times", len(told))
		}
		before := len(told)
		wait(time.Minute)
		if len(told) > before+1 {
			t.Errorf("with nothing new it asked %d times in a minute", len(told)-before)
		}
		before = len(told)
		if _, err := m.setting.Change(switched(false), time.Now()); err != nil {
			t.Fatal(err)
		}
		wait(2 * readSetting)
		if len(told) != before+1 || told[before].On {
			t.Errorf("a change was told %d times", len(told)-before)
		}
	})
}
