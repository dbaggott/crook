// Package assistant answers agents for the operator, within what they set. An
// assistant, which is another program, says what to do with each card, and this
// package alone does it, once it has checked the setting. Only the operator's
// surfaces and `crook assistant` write that, and nothing here does.
package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/dbaggott/crook/core/github"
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
	// maxTries is how often the assistant is asked about a card when it fails,
	// and maxChanges how often when the card changed before its verdict was
	// carried out.
	maxTries   = 2
	maxChanges = 5
)

// Autopilot answers the cards of one machine while the setting is on.
type Autopilot struct {
	Inbox   *inbox.Inbox
	Setting File
	Judge   Judge
	Now     func() time.Time
	Log     *slog.Logger

	// setting is what the cards are judged by, and unread why the setting could
	// not be read last.
	setting Setting
	unread  string
	cards   map[string]*card
	// left are the decisions that were left to the operator under this setting
	// before cards had them, as before a restart.
	left map[string]bool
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
	// merge is the verdict to merge, and action the one that merges the commit
	// it was given for, tried until the time until.
	merge  *Verdict
	action string
	until  time.Time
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
// by which every card that still waits is judged anew.
func (p *Autopilot) follow() bool {
	s, err := p.Setting.Read()
	unread := ""
	if err != nil {
		// It is off then.
		unread = err.Error()
	}
	if unread != "" && unread != p.unread {
		p.Log.Warn("could not read the assistant's setting, so the assistant is off; set it again", "error", err)
	}
	p.unread = unread
	if p.cards != nil && s.ChangedAtMs == p.setting.ChangedAtMs && s.same(p.setting) {
		return false
	}
	p.setting, p.cards, p.left = s, map[string]*card{}, map[string]bool{}
	if p.clarified == nil {
		p.clarified = map[string]string{}
	}
	if !s.On {
		return true
	}
	events, _, err := p.Inbox.Store.Events()
	if err != nil {
		p.Log.Warn("could not read the log of decisions, so the assistant judges again what it left to the operator", "error", err)
	}
	for _, e := range events {
		if e.Kind == store.EventHeld && e.TimeMs >= s.ChangedAtMs {
			p.left[e.Decision] = true
		}
	}
	return true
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
	for _, it := range l.Items {
		if p.over(ctx) != nil {
			return
		}
		if c := p.card(it); !c.settled && !p.Now().Before(c.next) {
			p.handle(ctx, c)
		}
	}
}

// card returns how far the autopilot is with it. Asks that an agent repeats are
// one card, but what was judged is what it had said by then, so a verdict not
// carried out yet goes when it says more.
func (p *Autopilot) card(it inbox.Item) *card {
	c := p.cards[it.Dismissed()]
	if c == nil {
		c = &card{settled: p.left[it.Logged()]}
		p.cards[it.Dismissed()] = c
	}
	if c.item.ID != it.ID {
		c.merge, c.action, c.next = nil, "", time.Time{}
	}
	c.item = it
	return c
}

// asks reports whether it wants anything of the operator.
func asks(it inbox.Item) bool {
	return slices.ContainsFunc(it.Asks, func(a inbox.Ask) bool { return a.Kind != inbox.KindDone && a.Kind != inbox.KindLimited })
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
	if why := p.outside(c.item); why != "" {
		p.hold(c, why)
		return
	}
	c.item = inbox.WithReadings([]inbox.Item{c.item}, p.Inbox.Read(ctx, inbox.Subjects([]inbox.Item{c.item})))[0]
	ask, action, mergeable := c.item.Merge()
	if ask != nil && !mergeable {
		c.next = p.Now().Add(mergeAgain)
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
		if c.tries++; c.tries >= maxTries {
			p.hold(c, "the assistant failed: "+clean(err.Error()))
		}
		return
	}
	switch v.Do {
	case DoLeave:
		p.hold(c, v.Why)
	case DoMerge:
		c.merge, c.until = &v, p.Now().Add(mergeWait)
		p.merge(ctx, c)
	case DoClarify:
		p.clarify(ctx, c, v)
	case DoAnswer:
		p.answer(ctx, c, v)
	}
}

// outside is why the assistant is not asked about it, or empty.
func (p *Autopilot) outside(it inbox.Item) string {
	has := func(kind string) bool {
		return slices.ContainsFunc(it.Asks, func(a inbox.Ask) bool { return a.Kind == kind })
	}
	switch {
	case has(inbox.KindBlocked):
		return "a prompt in its terminal takes only your own answer"
	case it.Source != inbox.SourceReport:
		return "it stopped or failed without a question"
	case has(inbox.KindCheck):
		return "it asks you to do or check something"
	case !it.Replies():
		return "crook can't reply to this agent"
	case !has(inbox.KindMerge):
		return ""
	}
	ask, _, _ := it.Merge()
	if ask == nil {
		return "it asks for a merge together with something else, or names no one pull request"
	}
	if repo, _ := github.RepoOf(ask.Subject.URL); !p.setting.allowsMerge(repo) {
		return "you did not allow merges in " + repo
	}
	return ""
}

// over is why what was judged is not carried out any more, or nil: the setting
// it was judged by must still be the operator's.
func (p *Autopilot) over(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch s, err := p.Setting.Read(); {
	case err != nil:
		return fmt.Errorf("the assistant's setting can't be read: %w", err)
	case !s.On:
		return errors.New("the operator turned the assistant off")
	case !s.same(p.setting):
		return errors.New("the operator changed the assistant's setting")
	}
	return nil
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
		return nil
	}
}

// press makes press on c for the reason why. It is not cut short once begun, so
// that what came of it is known.
func (p *Autopilot) press(ctx context.Context, c *card, press inbox.Press, why string) inbox.ActResult {
	press.ItemID, press.Standing = c.item.ID, &inbox.Standing{Why: why, Allows: p.allows(ctx)}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pressTimeout)
	defer cancel()
	res := p.Inbox.Act(ctx, press)
	p.Log.Info("the assistant's press", "card", press.ItemID, "action", press.ActionID, "result", res.Result, "message", res.Message)
	return res
}

// changed has c, which was another card by the time of the press, looked at
// again if it is still there. Someone else may have been first.
func (p *Autopilot) changed(c *card) {
	c.merge = nil
	if c.changes++; c.changes >= maxChanges {
		p.hold(c, "it kept changing while it was judged")
	}
}

// reply sends answers to c's agent, and reports whether that went through.
func (p *Autopilot) reply(ctx context.Context, c *card, answers []inbox.Answer, why string) bool {
	res := p.press(ctx, c, inbox.Press{ActionID: inbox.ActReply, Answers: answers}, why)
	switch res.Result {
	case inbox.ResultOK:
		c.settled = true
		return true
	case inbox.ResultStale:
		p.changed(c)
	default:
		if p.over(ctx) != nil {
			return false
		}
		// Not tried again: it may have been sent in part.
		p.hold(c, "the answer may not have reached the agent: "+res.Message)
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
	res := p.press(ctx, c, inbox.Press{ActionID: c.action, Ask: ask.Key}, c.merge.Why)
	switch res.Result {
	case inbox.ResultOK:
		c.settled = true
		delete(p.clarified, c.item.Agent.Name)
	case inbox.ResultStale:
		p.changed(c)
	default:
		switch {
		case res.Merged():
			// Not told again: it may have been told in part.
			p.hold(c, "it is merged, but the agent may not know")
		case p.over(ctx) != nil:
		case !res.Later():
			p.hold(c, res.Message)
		case !p.Now().Before(c.until):
			p.hold(c, fmt.Sprintf("not merged within %.0f hours: %s", mergeWait.Hours(), res.Message))
		default:
			c.next = p.Now().Add(mergeAgain)
		}
	}
}

// hold leaves c to the operator.
func (p *Autopilot) hold(c *card, why string) {
	c.settled = true
	p.Inbox.LogHeld(c.item, clean(why), p.Now())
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
