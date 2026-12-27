package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/store"
)

// host is an integration with one agent, this test's process, which keeps what
// it is sent.
type host struct {
	integration.Integration
	sent []string
	fail error
}

func (h *host) agent() integration.Agent {
	return integration.Agent{Address: "t1", Title: "Fix the build", Pid: os.Getpid(), Harness: "claude-code", State: "idle", Turn: 1, Can: integration.SendText}
}
func (h *host) Name() string                   { return "host" }
func (h *host) Title() string                  { return "Host" }
func (h *host) Hosts(func(string) string) bool { return false }
func (h *host) Agents(context.Context) ([]integration.Agent, []integration.Unread, error) {
	return []integration.Agent{h.agent()}, nil, nil
}
func (h *host) Find(context.Context, int) (integration.Agent, bool, error) {
	return h.agent(), true, nil
}
func (h *host) At(context.Context, integration.Agent) (integration.Agent, bool, error) {
	return h.agent(), true, nil
}
func (h *host) Changed(context.Context, integration.Agent) error { return nil }
func (h *host) Send(_ context.Context, _ integration.Agent, text string) error {
	if h.fail == nil {
		h.sent = append(h.sent, text)
	}
	return h.fail
}

const (
	pull = "https://github.com/o/r/pull/1"
	sha  = "1111111111111111111111111111111111111111"
)

// pulls claims pull requests and merges them, or says why not.
type pulls struct {
	head string
	why  string
	// never is that why does not pass.
	never  bool
	merged []string
	// unread is that GitHub can't be read.
	unread bool
}

func (p *pulls) Claim(url string) (string, []inbox.Action, bool) {
	return inbox.SubjectGitHubPR, nil, strings.Contains(url, "/pull/")
}
func (p *pulls) Facts(context.Context, string) []inbox.Fact { return nil }
func (p *pulls) Merged(context.Context, string) (string, time.Time, error) {
	return "", time.Time{}, nil
}
func (p *pulls) Compose(context.Context, string, inbox.MergePin) (inbox.MergeCommand, error) {
	if p.unread {
		return inbox.MergeCommand{}, errors.New("no answer")
	}
	return inbox.MergeCommand{Form: "plain", Pin: inbox.MergePin{Head: p.head, Method: "squash"}}, nil
}
func (p *pulls) Merge(_ context.Context, url string, pin inbox.MergePin, standing *inbox.Standing) (inbox.MergeResult, error) {
	if err := standing.Allows("o/r"); err != nil {
		return inbox.MergeResult{Why: err.Error()}, nil
	}
	if p.why != "" {
		return inbox.MergeResult{Why: p.why, Later: !p.never}, nil
	}
	p.merged = append(p.merged, url+"@"+pin.Head)
	return inbox.MergeResult{State: inbox.MergeDone, Base: "main"}, nil
}

const words = "naming is yours"

// trip is an autopilot that is on, whose judge gives verdicts in turn.
type trip struct {
	*Autopilot
	t     *testing.T
	host  *host
	pulls *pulls
	// meanwhile runs while the assistant judges.
	meanwhile func()
	verdicts  []Verdict
	asked     []Request
	now       time.Time
	// others is what the operator's other machines say, when there are any.
	others func(inbox.AssistantSetting) []Heard
	turn   uint64
	// request is the turn that first raised what is asked.
	request uint64
	// pane is the tmux pane that the agent reports from.
	pane string
}

func newTrip(t *testing.T, verdicts ...Verdict) *trip {
	tr := &trip{t: t, host: &host{}, pulls: &pulls{head: sha}, meanwhile: func() {}, verdicts: verdicts, now: time.Now()}
	in := inbox.New(store.Open(t.TempDir()+"/agents"), []integration.Integration{tr.host})
	in.Providers, in.Merger = []inbox.SubjectProvider{tr.pulls}, tr.pulls
	tr.start(in, File(t.TempDir()+"/assistant.json"))
	in.WaitFor = func(it inbox.Item) time.Duration { return tr.Setting.WaitFor(it, tr.now) }
	tr.set(Setting{On: true, Instructions: words, MergeRepos: []string{"O/R"}})
	return tr
}

// start has a new autopilot take over, as when the server starts again.
func (tr *trip) start(in *inbox.Inbox, f File) {
	now, log := func() time.Time { return tr.now }, slog.New(slog.DiscardHandler)
	tr.Autopilot = &Autopilot{Inbox: in, Setting: f, Sharing: NewSharing(f, tr, now, log), Judge: tr, Now: now, Log: log}
}

// set makes s the setting, a moment later than any before.
func (tr *trip) set(s Setting) {
	tr.t.Helper()
	tr.now = tr.now.Add(time.Millisecond)
	if _, err := tr.Setting.Change(all(s), tr.now); err != nil {
		tr.t.Fatal(err)
	}
}

// all is the change that makes s the setting, whatever it was.
func all(s Setting) inbox.AssistantRequest {
	return inbox.AssistantRequest{On: &s.On, Instructions: &s.Instructions, MergeRepos: &s.MergeRepos}
}

func (tr *trip) Missing() error { return nil }

func (tr *trip) TellSetting(_ context.Context, s inbox.AssistantSetting) ([]Heard, error) {
	if tr.others == nil {
		return nil, nil
	}
	return tr.others(s), nil
}

func (tr *trip) Judge(_ context.Context, r Request) (Verdict, error) {
	tr.meanwhile()
	tr.asked = append(tr.asked, r)
	if len(tr.verdicts) == 0 {
		return Verdict{}, errors.New("boom")
	}
	v := tr.verdicts[0]
	tr.verdicts = tr.verdicts[1:]
	return v, nil
}

// asks has the agent end a turn on asks.
func (tr *trip) asks(asks ...inbox.ReportAsk) {
	tr.t.Helper()
	tr.turn++
	tr.request = tr.turn
	tr.reports(asks)
}

// repeats has it end another turn on asks it raised before.
func (tr *trip) repeats(asks ...inbox.ReportAsk) {
	tr.t.Helper()
	tr.turn++
	tr.reports(asks)
}

func (tr *trip) reports(asks []inbox.ReportAsk) {
	tr.t.Helper()
	tr.take(inbox.Report{Version: inbox.ReportVersion, Writer: "test", Time: tr.now.UnixMilli(), Turn: tr.turn, Ended: true, Asks: asks, Request: &tr.request})
}

func (tr *trip) take(rep inbox.Report) {
	tr.t.Helper()
	report, err := json.Marshal(rep)
	if err != nil {
		tr.t.Fatal(err)
	}
	r, err := tr.Inbox.Reporter(tr.t.Context(), os.Getpid(), "")
	if err == nil {
		err = tr.Inbox.Take(tr.t.Context(), r.In(tr.pane), func(store.Record) (inbox.Told, error) { return inbox.Told{Report: string(report)}, nil })
	}
	if err != nil {
		tr.t.Fatal(err)
	}
}

func (tr *trip) look() {
	tr.t.Helper()
	tr.Sharing.ask(tr.t.Context())
	if tr.follow(); tr.setting.On {
		tr.pass(tr.t.Context())
	}
}

// logged are the events of the kind that say the assistant did them.
func (tr *trip) logged(kind store.EventKind) []store.Event {
	events, _, err := tr.Inbox.Store.Events()
	if err != nil {
		tr.t.Fatal(err)
	}
	return slices.DeleteFunc(events, func(e store.Event) bool { return e.Kind != kind || e.By != store.ByAssistant })
}

var (
	question = inbox.ReportAsk{Kind: inbox.KindQuestion, Text: "red or blue?", ID: "q", Options: []string{"red", "blue"}}
	merge    = inbox.ReportAsk{Kind: inbox.KindMerge, Text: "merge " + pull, ID: "m", Subject: pull}
	red      = Verdict{Do: DoAnswer, Answers: []Answer{{Ask: "q", Text: "red"}}, Why: "naming"}
	doMerge  = Verdict{Do: DoMerge, Why: "ready"}
)

func TestAnAnswerIsTheAssistants(t *testing.T) {
	tr := newTrip(t, red)
	tr.asks(question)
	tr.look()
	tr.look()
	if want := []string{inbox.AssistantIntro + "red"}; !slices.Equal(tr.host.sent, want) {
		t.Errorf("sent %q, want %q", tr.host.sent, want)
	}
	if len(tr.asked) != 1 || tr.asked[0].Words != "naming is yours" || !slices.Equal(tr.asked[0].May, []string{DoAnswer, DoLeave, DoClarify}) {
		t.Errorf("asked %+v, want once", tr.asked)
	}
	if e := tr.logged(store.EventPressed); len(e) != 1 || e[0].Why != "naming" || e[0].Answers[0].Text != "red" {
		t.Errorf("logged %+v", e)
	}
}

func TestSeveralAnswersSayWhoseTheyAre(t *testing.T) {
	two := inbox.ReportAsk{Kind: inbox.KindQuestion, Text: "how big?", ID: "s"}
	tr := newTrip(t, Verdict{Do: DoAnswer, Why: "w", Answers: []Answer{{"q", "red"}, {"s", "small"}}})
	tr.asks(question, two)
	tr.look()
	if len(tr.host.sent) != 1 || strings.Contains(tr.host.sent[0], "operator's answer") || strings.Count(tr.host.sent[0], "The assistant's answer:") != 2 {
		t.Errorf("sent %q", tr.host.sent)
	}
}

func TestADecisionIsSettledByTheAssistant(t *testing.T) {
	tr := newTrip(t, Verdict{Do: DoAnswer, Answers: []Answer{{"decision", "red"}}, Why: "naming"})
	id, err := tr.Inbox.Ask(t.Context(), inbox.Reporter{}, store.Decision{Question: "red?", About: "x"}, tr.now)
	if err != nil {
		t.Fatal(err)
	}
	tr.look()
	d, err := tr.Inbox.Store.Decision(id, tr.now)
	if err != nil || d.State != store.Answered || d.Answer != "red" || d.SettledBy != store.ByAssistant || d.Why != "naming" {
		t.Errorf("decision = %+v, %v", d, err)
	}
	if slices.Contains(tr.asked[0].May, DoClarify) {
		t.Error("a decision can be asked back, which would settle it")
	}
}

func TestWhatIsLeftToTheOperator(t *testing.T) {
	other := merge
	other.Subject, other.Text = "https://github.com/o/other/pull/1", "merge https://github.com/o/other/pull/1"
	for name, c := range map[string]struct {
		asks     []inbox.ReportAsk
		verdicts []Verdict
		judged   int
		why      string
	}{
		"left by the assistant": {[]inbox.ReportAsk{question}, []Verdict{{Do: DoLeave, Why: "a product choice"}}, 1, "a product choice"},
		"another repo":          {[]inbox.ReportAsk{other}, nil, 0, "you did not allow merges in o/other"},
		"a merge and more":      {[]inbox.ReportAsk{merge, question}, nil, 0, "together with something else"},
		"a check":               {[]inbox.ReportAsk{{Kind: inbox.KindCheck, Text: "look at it"}}, nil, 0, "check something"},
		"a failing assistant":   {[]inbox.ReportAsk{question}, nil, 2, "tries again later: boom"},
		"no reason":             {[]inbox.ReportAsk{question}, []Verdict{{Do: DoLeave}, {Do: DoLeave}}, 2, "no reason"},
		"merging a question":    {[]inbox.ReportAsk{question}, []Verdict{doMerge, doMerge}, 2, "not possible here"},
		"half an answer":        {[]inbox.ReportAsk{question}, []Verdict{{Do: DoAnswer, Why: "w"}, {Do: DoAnswer, Why: "w"}}, 2, "did not answer everything"},
		"answering a merge":     {[]inbox.ReportAsk{merge}, []Verdict{red, red}, 2, "not possible here"},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTrip(t, c.verdicts...)
			tr.asks(c.asks...)
			for range 4 {
				tr.look()
				tr.now = tr.now.Add(tryAgain)
			}
			held := tr.logged(store.EventHeld)
			if len(tr.host.sent)+len(tr.pulls.merged) != 0 || len(tr.asked) != c.judged || len(held) != 1 || !strings.Contains(held[0].Why, c.why) {
				t.Errorf("sent %q, merged %q, judged %d times, held %+v", tr.host.sent, tr.pulls.merged, len(tr.asked), held)
			}
			if l, err := tr.Inbox.Items(t.Context()); err != nil || len(l.Items) != 1 {
				t.Errorf("the card is gone: %+v, %v", l, err)
			}
		})
	}
}

// panes is a tmux pane with the host's agent.
type panes struct{ *host }

func (p panes) At(context.Context, string, int) (integration.Agent, bool) { return p.agent(), true }
func (p panes) Screen(context.Context, integration.Agent) (string, error) { return "", nil }

func TestAnAgentInATmuxPaneIsLeftToTheOperator(t *testing.T) {
	for name, ask := range map[string]inbox.ReportAsk{"question": question, "merge": merge} {
		t.Run(name, func(t *testing.T) {
			tr := newTrip(t, red, doMerge)
			in := inbox.New(tr.Inbox.Store, nil)
			in.Providers, in.Merger, in.Panes = tr.Inbox.Providers, tr.pulls, panes{tr.host}
			tr.start(in, tr.Setting)
			tr.pane = "s,%1"
			tr.asks(ask)
			tr.look()
			tr.look()
			l, err := in.Items(t.Context())
			if err != nil || len(l.Items) != 1 || !slices.ContainsFunc(l.Items[0].Actions, func(a inbox.Action) bool { return a.ID == inbox.ActReply }) {
				t.Fatalf("the operator can't reply: %+v, %v", l, err)
			}
			held := tr.logged(store.EventHeld)
			if len(tr.asked)+len(tr.host.sent)+len(tr.pulls.merged) != 0 || len(held) != 1 || !strings.Contains(held[0].Why, "can't reply") {
				t.Errorf("judged %d times, sent %q, merged %q, held %+v", len(tr.asked), tr.host.sent, tr.pulls.merged, held)
			}
		})
	}
}

func TestAMergeTellsTheAgentWhoMerged(t *testing.T) {
	tr := newTrip(t, doMerge)
	tr.asks(merge)
	tr.look()
	if want := []string{pull + "@" + sha}; !slices.Equal(tr.pulls.merged, want) {
		t.Errorf("merged %q, want %q", tr.pulls.merged, want)
	}
	if want := []string{inbox.AssistantIntro + "I merged " + pull + "."}; !slices.Equal(tr.host.sent, want) {
		t.Errorf("sent %q, want %q", tr.host.sent, want)
	}
	if e := tr.logged(store.EventPressed); len(e) != 1 || e[0].Merged != pull {
		t.Errorf("logged %+v", e)
	}
}

func TestAMergeWaitsForGitHubAndKeepsItsCommit(t *testing.T) {
	tr := newTrip(t, doMerge)
	tr.pulls.why = "checks run"
	tr.asks(merge)
	tr.look()
	tr.look()
	// A commit pushed since is not what was judged.
	tr.pulls.why, tr.pulls.head = "", strings.Repeat("2", 40)
	tr.look()
	if len(tr.pulls.merged) != 0 {
		t.Fatalf("merged %q before it was time to try again", tr.pulls.merged)
	}
	tr.now = tr.now.Add(mergeAgain)
	tr.look()
	if want := []string{pull + "@" + sha}; !slices.Equal(tr.pulls.merged, want) || len(tr.asked) != 1 {
		t.Errorf("merged %q, want %q, judged %d times", tr.pulls.merged, want, len(tr.asked))
	}
}

func TestARepeatedAskIsJudgedAgain(t *testing.T) {
	// The agent's own background work ends while the assistant judges, and it
	// repeats itself.
	tr := newTrip(t, red, red)
	tr.asks(question)
	tr.meanwhile = func() {
		if len(tr.asked) == 0 {
			tr.repeats(question)
		}
	}
	tr.look()
	if len(tr.host.sent) != 0 {
		t.Fatalf("sent %q for a card that changed", tr.host.sent)
	}
	tr.look()
	if len(tr.host.sent) != 1 || len(tr.asked) != 2 {
		t.Errorf("sent %q, judged %d times", tr.host.sent, len(tr.asked))
	}
}

func TestAWaitingMergeIsJudgedAgainOnceRepeated(t *testing.T) {
	tr := newTrip(t, doMerge, doMerge)
	tr.pulls.why = "checks failed"
	tr.asks(merge)
	tr.look()
	tr.pulls.why, tr.pulls.head = "", strings.Repeat("2", 40)
	tr.repeats(merge)
	tr.look()
	if want := []string{pull + "@" + tr.pulls.head}; !slices.Equal(tr.pulls.merged, want) || len(tr.asked) != 2 {
		t.Errorf("merged %q, want %q, judged %d times", tr.pulls.merged, want, len(tr.asked))
	}
}

func TestAMergeTheAgentWasNotToldOfIsDone(t *testing.T) {
	tr := newTrip(t, doMerge)
	tr.host.fail = errors.New("no")
	tr.asks(merge)
	tr.look()
	tr.host.fail, tr.now = nil, tr.now.Add(mergeAgain)
	tr.look()
	if held := tr.logged(store.EventHeld); len(held) != 1 || len(tr.host.sent) != 0 || len(tr.pulls.merged) != 1 {
		t.Errorf("held %+v, sent %q, merged %q, want it told of once", held, tr.host.sent, tr.pulls.merged)
	}
}

func TestAMergeThatCanNeverWorkIsLeft(t *testing.T) {
	tr := newTrip(t, doMerge)
	tr.pulls.why, tr.pulls.never = "head-moved", true
	tr.asks(merge)
	tr.look()
	if held := tr.logged(store.EventHeld); len(held) != 1 || !strings.Contains(held[0].Why, "head-moved") {
		t.Errorf("held %+v", held)
	}
}

func TestAMergeIsNotTriedForEver(t *testing.T) {
	tr := newTrip(t, doMerge)
	tr.pulls.why = "checks run"
	tr.asks(merge)
	tr.look()
	tr.now = tr.now.Add(mergeWait)
	tr.look()
	tr.pulls.why, tr.now = "", tr.now.Add(mergeAgain)
	tr.look()
	if held := tr.logged(store.EventHeld); len(tr.pulls.merged) != 0 || len(held) != 1 || !strings.Contains(held[0].Why, "checks run") {
		t.Errorf("merged %q, held %+v", tr.pulls.merged, held)
	}
}

func TestAPullRequestThatCantBeReadIsNotTriedForEver(t *testing.T) {
	tr := newTrip(t)
	tr.pulls.unread = true
	tr.asks(merge)
	tr.look()
	tr.now = tr.now.Add(mergeWait)
	tr.look()
	if held := tr.logged(store.EventHeld); len(held) != 1 || !strings.Contains(held[0].Why, "could not be read") {
		t.Errorf("held %+v", held)
	}
}

func TestAnOutageOfTheJudgePasses(t *testing.T) {
	tr := newTrip(t)
	tr.asks(question)
	tr.look()
	tr.now = tr.now.Add(tryAgain)
	tr.look()
	if st, _ := tr.State(); !strings.Contains(st.Problem, "boom") {
		t.Errorf("problem %q", st.Problem)
	}
	tr.verdicts, tr.now = []Verdict{red}, tr.now.Add(slower*tryAgain)
	tr.look()
	if st, _ := tr.State(); len(tr.host.sent) != 1 || st.Problem != "" {
		t.Errorf("sent %q, problem %q", tr.host.sent, st.Problem)
	}
}

func TestWhatMayHaveBeenSentIsNeverSentAgain(t *testing.T) {
	tr := newTrip(t, red, red, red)
	tr.host.fail = errors.New("no")
	tr.asks(question)
	tr.look()
	tr.host.fail = nil
	tr.start(tr.Inbox, tr.Setting)
	tr.look()
	tr.set(Setting{On: true, Instructions: "colours too"})
	tr.look()
	if len(tr.host.sent) != 0 || len(tr.asked) != 1 {
		t.Errorf("sent %q, judged %d times", tr.host.sent, len(tr.asked))
	}
}

func TestWhatWasSentIsNotSentAgainWhileItsCardStays(t *testing.T) {
	for name, asked := range map[string]struct {
		ask     inbox.ReportAsk
		verdict Verdict
	}{"answer": {question, red}, "merge": {merge, doMerge}} {
		tr := newTrip(t, asked.verdict, asked.verdict, asked.verdict)
		tr.asks(asked.ask)
		tr.look()
		tr.start(tr.Inbox, tr.Setting)
		tr.look()
		tr.set(Setting{On: true, Instructions: "more", MergeRepos: []string{"o/r"}})
		tr.look()
		if len(tr.host.sent) != 1 || len(tr.asked) != 1 {
			t.Errorf("%s: sent %q, judged %d times", name, tr.host.sent, len(tr.asked))
		}
	}
}

func TestGivingUpLeavesNoProblem(t *testing.T) {
	tr := newTrip(t)
	tr.asks(question)
	for range maxTries {
		tr.look()
		tr.now = tr.now.Add(24 * time.Hour)
	}
	if st, _ := tr.State(); len(tr.asked) != maxTries || st.Problem != "" || !strings.Contains(st.Acts[0].Why, "gave up") {
		t.Errorf("judged %d times, state %+v", len(tr.asked), st)
	}
}

func TestNothingIsDoneWithoutTheLog(t *testing.T) {
	tr := newTrip(t, red, red)
	tr.asks(question)
	log := tr.Inbox.Store.LogFile()
	if err := os.Chmod(log, 0o200); err != nil {
		t.Fatal(err)
	}
	tr.look()
	if st, _ := tr.State(); len(tr.asked) != 0 || st.Problem == "" {
		t.Errorf("judged %d times without what it did, problem %q", len(tr.asked), st.Problem)
	}
	if err := os.Chmod(log, 0o400); err != nil {
		t.Fatal(err)
	}
	tr.look()
	if len(tr.asked) != 1 || len(tr.host.sent) != 0 {
		t.Errorf("judged %d times, sent %q, with a log that takes no line", len(tr.asked), tr.host.sent)
	}
}

func TestAnAgentIsAskedBackOnce(t *testing.T) {
	unclear := Verdict{Do: DoClarify, Text: "is it installed?", Why: "a condition"}
	tr := newTrip(t, unclear, unclear, unclear)
	tr.asks(merge)
	tr.look()
	again := merge
	again.Text += " now"
	tr.asks(again)
	// The server starts again meanwhile.
	tr.start(tr.Inbox, tr.Setting)
	tr.look()
	tr.look()
	if want := []string{inbox.AssistantIntro + "is it installed?" + restate}; !slices.Equal(tr.host.sent, want) {
		t.Errorf("sent %q, want %q", tr.host.sent, want)
	}
	if last := tr.asked[len(tr.asked)-1]; last.Clarified != "is it installed?" || slices.Contains(last.May, DoClarify) {
		t.Errorf("then asked %+v", last)
	}
}

func TestAChangedSettingStopsWhatWasJudged(t *testing.T) {
	on := Setting{On: true, Instructions: words, MergeRepos: []string{"o/r"}}
	off, other, noRepo := on, on, on
	off.On, other.Instructions, noRepo.MergeRepos = false, "nothing", nil
	for name, change := range map[string]Setting{"off": off, "other words": other, "no repo": noRepo} {
		for _, asked := range []struct {
			ask     inbox.ReportAsk
			verdict Verdict
		}{{question, red}, {merge, doMerge}} {
			tr := newTrip(t, asked.verdict)
			tr.asks(asked.ask)
			tr.meanwhile = func() { tr.set(change) }
			tr.look()
			if len(tr.asked) != 1 || len(tr.host.sent)+len(tr.pulls.merged) != 0 || len(tr.logged(store.EventHeld)) != 0 {
				t.Errorf("%s: judged %d times, sent %q, merged %q", name, len(tr.asked), tr.host.sent, tr.pulls.merged)
			}
		}
	}
}

// The setting is read again right before the effect, after all that comes
// between the verdict and it.
func TestThePermissionIsCheckedRightBeforeTheEffect(t *testing.T) {
	tr := newTrip(t)
	tr.follow()
	allows := tr.allows(t.Context())
	if err := allows("o/r"); err != nil {
		t.Fatal(err)
	}
	if allows("o/other") == nil {
		t.Error("a repo that was not allowed is")
	}
	tr.set(Setting{Instructions: words, MergeRepos: []string{"o/r"}})
	if allows("") == nil || allows("o/r") == nil {
		t.Error("it may go on once it is off")
	}
	if err := os.WriteFile(string(tr.Setting), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if allows("") == nil {
		t.Error("it may go on with a setting that can't be read")
	}
}

func TestOffDoesNothing(t *testing.T) {
	tr := newTrip(t, red)
	tr.set(Setting{Instructions: words})
	tr.asks(question)
	tr.look()
	if len(tr.asked) != 0 || len(tr.logged(store.EventHeld)) != 0 {
		t.Errorf("asked %+v", tr.asked)
	}
}

func TestWhatWasLeftIsJudgedAgainOnlyByAnotherSetting(t *testing.T) {
	leave := Verdict{Do: DoLeave, Why: "a product choice"}
	tr := newTrip(t, leave, red)
	tr.asks(question)
	tr.look()
	tr.start(tr.Inbox, tr.Setting)
	tr.look()
	if len(tr.asked) != 1 {
		t.Fatalf("judged %d times after a restart, want once", len(tr.asked))
	}
	tr.set(Setting{On: true, Instructions: "colours too"})
	tr.look()
	if len(tr.asked) != 2 || tr.asked[1].Words != "colours too" || len(tr.host.sent) != 1 {
		t.Errorf("asked %+v, sent %q", tr.asked, tr.host.sent)
	}
}

func TestRunFollowsTheSetting(t *testing.T) {
	tr := newTrip(t, red)
	tr.set(Setting{Instructions: words})
	tr.asks(question)
	ctx, stop := context.WithTimeout(t.Context(), 3*readSetting)
	defer stop()
	tr.meanwhile = func() { time.AfterFunc(200*time.Millisecond, stop) }
	time.AfterFunc(100*time.Millisecond, func() {
		if _, err := tr.Setting.Change(all(Setting{On: true, Instructions: words}), time.Now().Add(time.Second)); err != nil {
			t.Error(err)
		}
	})
	tr.Run(ctx)
	if len(tr.host.sent) != 1 {
		t.Errorf("sent %q", tr.host.sent)
	}
}

func TestASettingIsKeptOnlyWhenItCanBe(t *testing.T) {
	f := File(t.TempDir() + "/assistant.json")
	now := time.UnixMilli(5)
	for name, s := range map[string]Setting{
		"on without words": {On: true, Instructions: " "},
		"no repo":          {Instructions: words, MergeRepos: []string{"--all"}},
		"too long":         {Instructions: strings.Repeat("a", maxInstructions+1)},
	} {
		if _, err := f.Change(all(s), now); err == nil {
			t.Errorf("%s: kept", name)
		}
	}
	if s, err := f.Read(); err != nil || s.On || s.ChangedAtMs != 0 {
		t.Errorf("read %+v, %v", s, err)
	}
	s := Setting{On: true, Instructions: words}
	if _, err := f.Change(all(s), now); err != nil {
		t.Fatal(err)
	}
	none := ""
	if _, err := f.Change(inbox.AssistantRequest{Instructions: &none}, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("no instructions gave %v", err)
	}
	// The page takes the words with the latest time for the newest.
	off := false
	if s, err := f.Change(inbox.AssistantRequest{On: &off}, now.Add(time.Hour)); err != nil || s.On || s.ChangedAtMs != 5 {
		t.Errorf("turned off it is %+v, %v", s, err)
	}
}

func TestStateHasWhatItDid(t *testing.T) {
	tr := newTrip(t, red, Verdict{Do: DoLeave, Why: "a product choice"})
	tr.asks(question)
	tr.look()
	tr.now = tr.now.Add(time.Second)
	tr.asks(inbox.ReportAsk{Kind: inbox.KindQuestion, Text: "which name?", ID: "n"})
	tr.look()
	st, err := State(tr.Setting, tr.Inbox.Store, tr)
	if err != nil || !st.Setting.On || len(st.Acts) != 2 {
		t.Fatalf("state %+v, %v", st, err)
	}
	if a := st.Acts[0]; a.Did != "" || a.Why != "a product choice" || !slices.Equal(a.Asked, []string{"which name?"}) {
		t.Errorf("left %+v", a)
	}
	if a := st.Acts[1]; a.Did != "red" || a.Why != "naming" || a.About != "Fix the build" {
		t.Errorf("did %+v", a)
	}
}

func TestProgram(t *testing.T) {
	r := Request{Version: Version, Words: "w"}
	sh := func(script string) (Verdict, error) {
		return Command(func() ([]string, error) { return []string{"/bin/sh", "-c", script}, nil }).Judge(t.Context(), r)
	}
	if v, err := sh(`grep -q '"words":"w"' && [ "$CROOK_OFF" = 1 ] && echo '{"do":"leave","why":"x"}'`); err != nil || v.Do != DoLeave {
		t.Errorf("verdict = %+v, %v", v, err)
	}
	if _, err := sh(`echo sorry >&2; exit 3`); err == nil || !strings.Contains(err.Error(), "sorry") {
		t.Errorf("a failure is %v", err)
	}
	short, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stop()
	left := t.TempDir() + "/left"
	hangs := Command(func() ([]string, error) {
		return []string{"/bin/sh", "-c", "(sleep 1; touch " + left + ") & wait"}, nil
	})
	if _, err := hangs.Judge(short, r); err == nil {
		t.Error("one that hangs is no error")
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(left); err == nil {
		t.Error("what it started outlived it")
	}
	if _, err := sh(`echo hello`); err == nil {
		t.Error("no verdict is no error")
	}
}

func TestAFailedClaudeSaysWhyInItsWords(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho '{\"is_error\":true,\"result\":\"Not logged in\"}'\nexit 1\n"
	if err := os.WriteFile(dir+"/claude", []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	if err := Claude(t.Context(), strings.NewReader("{}"), io.Discard); err == nil || err.Error() != "Claude Code says: Not logged in" {
		t.Errorf("it says %v", err)
	}
}
