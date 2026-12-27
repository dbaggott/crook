// Package assistant answers agents for the operator, within what they set. An
// assistant, which is another program, says what to do with each card, and this
// package alone does it, once it has checked the setting. Only what the operator
// set, on this machine or another of theirs, changes that.
package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

const (
	// readSetting is how often the setting is read, which any process may
	// change.
	readSetting = 2 * time.Second
	// lookAgain is how often the cards are listed when no record changes, since
	// a change that only an integration knows of changes none.
	lookAgain = 30 * time.Second
	// mergeAgain is how long after a merge that may work later it is tried again:
	// its checks may still run. mergeWait is how long it is tried at most.
	mergeAgain = time.Minute
	mergeWait  = 2 * time.Hour
	// pressTimeout ends a press that hangs, and is no longer than a stopping
	// server is given for the presses it runs.
	pressTimeout = 4 * time.Minute
	// tryAgain is how long after the assistant failed it is asked again, and
	// slower how many times longer each next wait is.
	tryAgain = time.Minute
	slower   = 5
	// maxTries is how often the assistant is asked about a card when it fails,
	// and maxChanges how often when the card changed before its verdict was
	// carried out.
	maxTries   = 6
	maxChanges = 5
)

// Autopilot answers the cards of one machine while the setting is on.
type Autopilot struct {
	Inbox   *inbox.Inbox
	Setting File
	// Sharing keeps Setting as it is on the operator's other machines.
	Sharing *Sharing
	Judge   Judge
	Now     func() time.Time
	Log     *slog.Logger

	// setting is what the cards are judged by, and unread why it or the log
	// could not be read last, or empty.
	setting Setting
	unread  atomic.Value
	// wordsAt is since when this machine has the setting's words, by its clock
	// as the log's times are.
	wordsAt int64
	cards   map[string]*card
	// settled are the cards, by what they are dismissed as, that the log says
	// there is nothing more to do about.
	settled map[string]bool
	// problem is what keeps cards from being judged now, or empty.
	problem atomic.Value
	// clarified is what each agent, by name, was last asked to make clear, until
	// it is answered or its pull request merged.
	clarified map[string]string
}

// card is how far the autopilot is with what a card asks.
type card struct {
	item inbox.Item
	// settled is that there is nothing more to do about it.
	settled bool
	// tries and changes are how often the assistant failed, and how often the
	// card was another by the time of the press.
	tries, changes int
	// failing is why the assistant failed last, while it is to be asked again.
	failing string
	// merge is the verdict to merge, and action the one that merges the commit
	// it was given for.
	merge  *Verdict
	action string
	// until is when to give up on its merge, once that waits for GitHub.
	until time.Time
	// next is when to go on with it.
	next time.Time
}

// Run answers cards while the setting is on, until ctx ends and the press it
// is at, if any, is done.
func (p *Autopilot) Run(ctx context.Context) {
	changed := make(chan struct{}, 1)
	// What it misses, or all when it fails, the next look finds.
	go p.Inbox.Store.Watch(ctx, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { p.Sharing.run(ctx) })
	setting, look := time.NewTicker(readSetting), time.NewTicker(lookAgain)
	defer setting.Stop()
	defer look.Stop()
	for {
		due := false
		select {
		case <-ctx.Done():
			return
		case <-setting.C:
		case <-changed:
			due = true
		case <-look.C:
			due = true
		}
		if another := p.follow(); (another || due) && p.setting.On {
			p.pass(ctx)
		}
	}
}

// follow takes the setting as it is now, and reports whether it is another one,
// by which every card that still waits is judged anew. It is off while it, or
// the log that says what was done already, can't be read.
func (p *Autopilot) follow() bool {
	s, err := p.Setting.Read()
	var l local
	if err == nil {
		l, err = p.Setting.local()
	}
	if err == nil && p.cards != nil && l.WordsAtMs == p.wordsAt && s.same(p.setting) {
		return false
	}
	var events []store.Event
	if err == nil && s.On {
		events, _, err = p.Inbox.Store.Events()
	}
	if err != nil {
		// Read again at the next look.
		p.setting, p.cards = Setting{}, nil
		if why := err.Error(); why != p.unreadable() {
			p.Log.Warn("the assistant answers nothing, since what it goes by can't be read", "error", err)
			p.unread.Store(why)
		}
		p.problem.Store("what it goes by can't be read, so it answers nothing: " + err.Error())
		return false
	}
	p.unread.Store("")
	p.problem.Store("")
	p.setting, p.wordsAt, p.cards, p.settled, p.clarified = s, l.WordsAtMs, map[string]*card{}, map[string]bool{}, map[string]string{}
	p.remember(events)
	return true
}

func (p *Autopilot) unreadable() string {
	why, _ := p.unread.Load().(string)
	return why
}

// Stopped is why the assistant answers nothing on this machine now, or nil. It
// can be asked while a card is judged.
func (p *Autopilot) Stopped() error {
	if why := p.unreadable(); why != "" {
		return errors.New(why)
	}
	return p.Setting.stopped(p.Now())
}

// remember takes from the log what holds beyond this process: which cards have
// nothing more to do, and what each agent was asked to make clear.
func (p *Autopilot) remember(events []store.Event) {
	agents := map[string]string{}
	for _, e := range events {
		if e.Asker != nil {
			agents[e.Decision] = e.Asker.Agent
		}
		if e.By != store.ByAssistant {
			continue
		}
		// Another setting may have it judge otherwise, but not send twice.
		if e.Kind == store.EventPressed || e.Held == store.HeldHalfSent || (e.Held == store.HeldByJudgment && e.TimeMs >= p.wordsAt) {
			p.settled[e.Card] = true
		}
		switch {
		case e.Kind != store.EventPressed:
		case strings.HasSuffix(e.Sent, restate):
			p.clarified[agents[e.Decision]] = strings.TrimSuffix(strings.TrimPrefix(e.Sent, inbox.AssistantIntro), restate)
		default:
			delete(p.clarified, agents[e.Decision])
		}
	}
}

// pass goes over the cards once, one after the other.
func (p *Autopilot) pass(ctx context.Context) {
	l, err := p.Inbox.Items(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.Log.Info("the assistant could not list the cards", "error", err)
		}
		return
	}
	failing := ""
	// Those the operator does not see yet first.
	for _, it := range slices.Concat(l.Waiting, l.Items) {
		if p.over(ctx) != nil {
			return
		}
		c := p.card(it)
		if !c.settled && !p.Now().Before(c.next) {
			p.handle(ctx, c)
		}
		if !c.settled && c.failing != "" {
			failing = "it could not judge a card, and tries again: " + c.failing
		}
	}
	p.problem.Store(failing)
}

// show has it, which the assistant is done with for now, wait no longer, with
// the replies suggested to its asks, by their keys. It reports whether the card
// shows those.
func (p *Autopilot) show(ctx context.Context, it inbox.Item, replies map[string][]string) bool {
	suggested, err := p.Inbox.EndWait(ctx, it, replies)
	if err != nil {
		p.Log.Warn("could not have a card shown that the assistant left; it is once its time is up", "card", it.ID, "error", err)
	}
	return suggested
}

// done keeps that c is settled as the assistant said.
func (p *Autopilot) done(c *card) {
	c.settled = true
	if err := p.Inbox.Answered(c.item); err != nil {
		p.Log.Info("a card that the assistant settled may show until its agent goes on", "card", c.item.ID, "error", err)
	}
}

// later has c gone on with after d, and shown if it would not wait that long.
func (p *Autopilot) later(ctx context.Context, c *card, d time.Duration) {
	c.next = p.Now().Add(d)
	if !c.item.WaitsPast(c.next) {
		p.show(ctx, c.item, nil)
	}
}

// card returns how far the autopilot is with it. Asks that an agent repeats are
// one card, but what was judged is what it had said by then, so a verdict not
// carried out yet goes when it says more.
func (p *Autopilot) card(it inbox.Item) *card {
	c := p.cards[it.Dismissed()]
	if c == nil {
		c = &card{settled: p.settled[it.Dismissed()]}
		p.cards[it.Dismissed()] = c
	}
	if c.item.ID != it.ID {
		c.merge, c.action, c.next, c.until = nil, "", time.Time{}, time.Time{}
	}
	c.item = it
	return c
}

// handle takes c as far as it goes now.
func (p *Autopilot) handle(ctx context.Context, c *card) {
	if c.merge != nil {
		p.merge(ctx, c)
		return
	}
	if !asks(c.item) {
		c.settled = true
		return
	}
	if why := p.setting.outside(c.item); why != "" {
		p.hold(ctx, c, why)
		return
	}
	c.item = inbox.WithReadings([]inbox.Item{c.item}, p.Inbox.Read(ctx, inbox.Subjects([]inbox.Item{c.item})))[0]
	ask, action, mergeable := c.item.Merge()
	if ask != nil && !mergeable {
		p.wait(ctx, c, "GitHub could not be read")
		return
	}
	c.action = action
	r := p.request(c.item)
	v, err := p.Judge.Judge(ctx, r)
	if p.over(ctx) != nil {
		return
	}
	if err == nil {
		v, err = v.checked(r)
	}
	if err != nil {
		p.failed(ctx, c, clean(err.Error()))
		return
	}
	c.failing = ""
	switch v.Do {
	case DoLeave:
		p.leave(ctx, c, v.Why, v.Suggestions)
	case DoMerge:
		c.merge = &v
		p.merge(ctx, c)
	case DoClarify:
		p.clarify(ctx, c, v)
	case DoAnswer:
		p.answer(ctx, c, v)
	}
}

// failed has the assistant asked about c again later, up to a point: what keeps
// it from judging, such as a usage limit, may pass.
func (p *Autopilot) failed(ctx context.Context, c *card, why string) {
	c.failing = why
	if c.tries++; c.tries >= maxTries {
		c.settled = true
		p.show(ctx, c.item, nil)
		p.Inbox.LogHeld(c.item, store.HeldByFailure, "the assistant failed, and gave up on it: "+why, nil, p.Now())
		return
	}
	wait := tryAgain
	for range c.tries - 1 {
		wait *= slower
	}
	p.later(ctx, c, wait)
	if c.tries == 2 {
		p.Inbox.LogHeld(c.item, store.HeldByFailure, "the assistant failed, and tries again later: "+why, nil, p.Now())
	}
}

// wait has c's merge tried again soon, unless it waited too long for why.
func (p *Autopilot) wait(ctx context.Context, c *card, why string) {
	if c.until.IsZero() {
		c.until = p.Now().Add(mergeWait)
	}
	if !p.Now().Before(c.until) {
		p.hold(ctx, c, fmt.Sprintf("not merged within %.0f hours: %s", mergeWait.Hours(), why))
		return
	}
	p.later(ctx, c, mergeAgain)
}

// over is why what was judged is not carried out any more, or nil: the setting
// it was judged by must still be the operator's, as far as this machine can
// know.
func (p *Autopilot) over(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.Setting.stopped(p.Now()); err != nil {
		return err
	}
	s, err := p.Setting.Read()
	if err == nil && !s.same(p.setting) {
		err = errors.New("the operator changed the assistant's setting")
	}
	return err
}

// allows is asked right before an effect: whether the operator's permission
// still holds, for a merge in repo when that is not empty.
func (p *Autopilot) allows(ctx context.Context) func(repo string) error {
	return func(repo string) error {
		if err := p.over(ctx); err != nil {
			return err
		}
		if repo != "" && !p.setting.allowsMerge(repo) {
			return fmt.Errorf("the operator did not allow merges in %s", repo)
		}
		// With no line of it, it could be done again after a restart.
		if err := p.Inbox.Store.Append(); err != nil {
			return fmt.Errorf("the log of decisions can't be written: %w", err)
		}
		return nil
	}
}

// press makes press on c for the reason why, and reports whether its effect may
// have begun. It is not cut short once begun, so that what came of it is known.
func (p *Autopilot) press(ctx context.Context, c *card, press inbox.Press, why string) (res inbox.ActResult, begun bool) {
	// A machine that was awake but offline did not hear of a change either.
	p.Sharing.ask(ctx)
	allows := p.allows(ctx)
	press.ItemID, press.Standing = c.item.ID, &inbox.Standing{Why: why, Allows: func(repo string) error {
		err := allows(repo)
		begun = begun || err == nil
		return err
	}}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pressTimeout)
	defer cancel()
	res = p.Inbox.Act(ctx, press)
	p.Log.Info("the assistant's press", "card", press.ItemID, "action", press.ActionID, "result", res.Result, "message", res.Message)
	return res, begun
}

// changed has c, which was another card by the time of the press, looked at
// again if it is still there. Someone else may have been first.
func (p *Autopilot) changed(ctx context.Context, c *card) {
	c.merge = nil
	if c.changes++; c.changes >= maxChanges {
		p.hold(ctx, c, "it kept changing while it was judged")
	}
}

// reply sends answers to c's agent, and reports whether that went through.
func (p *Autopilot) reply(ctx context.Context, c *card, answers []inbox.Answer, why string) bool {
	res, begun := p.press(ctx, c, inbox.Press{ActionID: inbox.ActReply, Answers: answers}, why)
	switch res.Result {
	case inbox.ResultOK:
		p.done(c)
		return true
	case inbox.ResultStale:
		p.changed(ctx, c)
	default:
		switch {
		case begun:
			p.halfSent(ctx, c, "the answer may not have reached the agent: "+res.Message)
		case p.over(ctx) == nil:
			p.hold(ctx, c, "it could not be answered: "+res.Message)
		}
	}
	return false
}

func (p *Autopilot) answer(ctx context.Context, c *card, v Verdict) {
	var answers []inbox.Answer
	for _, a := range v.Answers {
		answers = append(answers, inbox.Answer{Ask: a.Ask, Text: a.Text})
	}
	if p.reply(ctx, c, answers, v.Why) {
		delete(p.clarified, c.item.Agent.Name)
	}
}

// restate ends every request to make something clear, since only what the
// agent's next closing line says makes its next card.
const restate = "\n\nThen end your turn on the whole request again, with this made clear."

func (p *Autopilot) clarify(ctx context.Context, c *card, v Verdict) {
	if p.reply(ctx, c, []inbox.Answer{{Ask: c.item.Asks[0].Key, Text: v.Text + restate}}, v.Why) {
		p.clarified[c.item.Agent.Name] = v.Text
	}
}

func (p *Autopilot) merge(ctx context.Context, c *card) {
	ask, _, _ := c.item.Merge()
	if ask == nil {
		c.settled = true
		return
	}
	res, _ := p.press(ctx, c, inbox.Press{ActionID: c.action, Ask: ask.Key}, c.merge.Why)
	switch res.Result {
	case inbox.ResultOK:
		p.done(c)
		delete(p.clarified, c.item.Agent.Name)
	case inbox.ResultStale:
		p.changed(ctx, c)
	default:
		switch {
		case res.Merged():
			p.halfSent(ctx, c, "it is merged, but the agent may not know")
		case p.over(ctx) != nil:
		case !res.Later():
			p.hold(ctx, c, res.Message)
		default:
			p.wait(ctx, c, res.Message)
		}
	}
}

// hold leaves c to the operator.
func (p *Autopilot) hold(ctx context.Context, c *card, why string) { p.leave(ctx, c, why, nil) }

// leave leaves c to the operator with suggested replies.
func (p *Autopilot) leave(ctx context.Context, c *card, why string, suggested []Answer) {
	c.settled = true
	replies := map[string][]string{}
	for _, s := range suggested {
		replies[s.Ask] = append(replies[s.Ask], s.Text)
	}
	if !p.show(ctx, c.item, replies) {
		replies = nil
	}
	p.Inbox.LogHeld(c.item, store.HeldByJudgment, clean(why), replies, p.Now())
}

// halfSent leaves c to the operator for good, since its agent may have got what
// was sent, or a part of it.
func (p *Autopilot) halfSent(ctx context.Context, c *card, why string) {
	c.settled = true
	p.show(ctx, c.item, nil)
	p.Inbox.LogHeld(c.item, store.HeldHalfSent, clean(why), nil, p.Now())
}

// State returns what a surface shows of the assistant, as the server that runs
// it knows it.
func (p *Autopilot) State() (inbox.AssistantState, error) {
	st, err := State(p.Setting, p.Inbox.Store, p.Judge)
	if why, _ := p.problem.Load().(string); st.Setting.On && st.Problem == "" {
		st.Problem = why
	}
	return st, err
}

// clean is s without the control characters a terminal may act on, but a new
// line and a tab.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}
