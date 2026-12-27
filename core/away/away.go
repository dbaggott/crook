// Package away answers agents for the operator while they are away, within the
// limits they set as they left: `crook away`. An assistant, which is another
// program, says what to do with each card, and this package alone does it, once
// it has checked the limits. They live in the running process and nowhere else,
// so nothing an agent writes can change them, and ending it takes them back.
package away

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/dbaggott/crook/core/github"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/process"
)

// Bounds are the limits the operator set.
type Bounds struct {
	// Words are theirs, on what is fine without them.
	Words string
	// Repos are those, as owner/name, whose pull requests may be merged.
	Repos []string
	Until time.Time
}

// allowsMerge reports whether pull requests of repo may be merged.
func (b Bounds) allowsMerge(repo string) bool {
	return slices.ContainsFunc(b.Repos, func(r string) bool { return strings.EqualFold(r, repo) })
}

const (
	// lookAgain is how often the cards are listed when no record changes, since
	// a change that only an integration knows of changes none.
	lookAgain = 30 * time.Second
	// mergeAgain is how long after a merge that did not go through it is tried
	// again: its checks may still run.
	mergeAgain = time.Minute
	// pressTimeout ends a press that hangs.
	pressTimeout = 4 * time.Minute
	// maxTries is how often the assistant is asked about a card when it fails,
	// and maxChanges how often when the card changed before its verdict was
	// carried out.
	maxTries   = 2
	maxChanges = 5
	// lastLook bounds the listing at the end.
	lastLook = 15 * time.Second
)

// Autopilot answers the cards of one machine.
type Autopilot struct {
	Inbox  *inbox.Inbox
	Bounds Bounds
	// Judge asks the assistant.
	Judge func(context.Context, Request) (Verdict, error)
	// Out is where it tells the operator what it does.
	Out io.Writer
	Now func() time.Time

	cards map[string]*card
	// clarified is what each agent, by name, was last asked to make clear, until
	// it is answered or its pull request merged.
	clarified map[string]string
	did, held []string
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
	// it was given for.
	merge  *Verdict
	action string
	// merged is that it is merged, though the agent has yet to be told.
	merged bool
	// waits is why it is not merged yet, and next when to try again.
	waits string
	next  time.Time
}

// Run answers cards until ctx ends or the time is up, and then says what was
// done and what waits.
func (p *Autopilot) Run(ctx context.Context) {
	p.cards, p.clarified = map[string]*card{}, map[string]string{}
	p.say("Away until %s. Ctrl-C ends it, and takes your permission back.", p.Bounds.Until.Format("Mon 15:04"))
	p.say("Your words: %s", clean(p.Bounds.Words))
	p.say("May merge in: %s", cmp.Or(strings.Join(p.Bounds.Repos, ", "), "no repo"))
	working, stop := context.WithDeadline(ctx, p.Bounds.Until)
	defer stop()
	changed := make(chan struct{}, 1)
	// What it misses, or all when it fails, the next look finds.
	go p.Inbox.Store.Watch(working, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	look := time.NewTicker(lookAgain)
	defer look.Stop()
	unread := ""
	for working.Err() == nil && p.Now().Before(p.Bounds.Until) {
		if why := p.pass(working); why != unread && why != "" {
			p.say("\nCould not read every agent, and goes on trying: %s", why)
			unread = why
		}
		select {
		case <-working.Done():
		case <-changed:
		case <-look.C:
		}
	}
	p.finish()
}

// pass goes over the cards once, one after the other, and returns why some could
// not be read.
func (p *Autopilot) pass(ctx context.Context) (unread string) {
	l, err := p.Inbox.Items(ctx)
	if ctx.Err() != nil {
		return ""
	}
	if err != nil {
		return err.Error()
	}
	for _, u := range l.Unreadable {
		unread = u.Title + ": " + u.Error
	}
	for _, it := range l.Items {
		if ctx.Err() != nil {
			return ""
		}
		if c := p.card(it); !c.settled && !p.Now().Before(c.next) {
			p.handle(ctx, c)
		}
	}
	return unread
}

// card returns how far the autopilot is with it. Asks that an agent repeats are
// one card, but what was judged is what it had said by then, so a verdict not
// carried out yet goes when it says more.
func (p *Autopilot) card(it inbox.Item) *card {
	c := p.cards[it.Dismissed()]
	if c == nil {
		c = &card{}
		p.cards[it.Dismissed()] = c
	}
	if c.item.ID != it.ID && !c.merged {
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
		c.waits, c.next = "GitHub could not be read", p.Now().Add(mergeAgain)
		return
	}
	c.waits, c.action = "", action
	r := p.request(c.item)
	v, err := p.Judge(ctx, r)
	if ctx.Err() != nil {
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
		c.merge = &v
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
	if repo, _ := github.RepoOf(ask.Subject.URL); !p.Bounds.allowsMerge(repo) {
		return "you did not allow merges in " + repo
	}
	return ""
}

// allows is asked right before an effect: whether the operator's permission
// still holds, for a merge in repo when that is not empty.
func (p *Autopilot) allows(ctx context.Context) func(repo string) error {
	return func(repo string) error {
		switch {
		case ctx.Err() != nil || !p.Now().Before(p.Bounds.Until):
			return errors.New("the operator's permission has ended")
		case repo != "" && !p.Bounds.allowsMerge(repo):
			return fmt.Errorf("the operator did not allow merges in %s", repo)
		}
		return nil
	}
}

// press makes press on c for the reason why. It is not cut short once begun, so
// that what came of it is known.
func (p *Autopilot) press(ctx context.Context, c *card, press inbox.Press, why string) inbox.ActResult {
	press.ItemID, press.Standing = c.item.ID, &inbox.Standing{Why: why, Allows: p.allows(ctx)}
	ctx, cancel := context.WithTimeout(process.Apart(context.WithoutCancel(ctx)), pressTimeout)
	defer cancel()
	return p.Inbox.Act(ctx, press)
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
		// Not tried again: it may have been sent in part.
		p.hold(c, "the answer may not have reached the agent: "+res.Message)
	}
	return false
}

func (p *Autopilot) answer(ctx context.Context, c *card, v Verdict) {
	var answers []inbox.Answer
	var said []string
	for _, a := range v.Answers {
		answers = append(answers, inbox.Answer{Ask: a.Ask, Text: a.Text})
		said = append(said, a.Text)
	}
	if p.reply(ctx, c, answers, v.Why) {
		delete(p.clarified, c.item.Agent.Name)
		p.done(c, "answered: "+strings.Join(said, " / "), v.Why)
	}
}

// restate ends every request to make something clear, since only what the
// agent's next closing line says makes its next card.
const restate = "\n\nThen end your turn on the whole request again, with this made clear."

func (p *Autopilot) clarify(ctx context.Context, c *card, v Verdict) {
	if p.reply(ctx, c, []inbox.Answer{{Ask: c.item.Asks[0].Key, Text: v.Text + restate}}, v.Why) {
		p.clarified[c.item.Agent.Name] = v.Text
		p.done(c, "asked back: "+v.Text, v.Why)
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
		if !c.merged {
			p.done(c, res.Message, c.merge.Why)
		}
	case inbox.ResultStale:
		p.changed(c)
	default:
		if res.Merged() {
			if !c.merged {
				p.done(c, res.Message, c.merge.Why)
			}
			c.merged = true
		} else if c.waits != res.Message {
			p.tell(c, "not merged yet, and tried again each minute: "+res.Message, "")
		}
		c.waits, c.next = res.Message, p.Now().Add(mergeAgain)
	}
}

// hold leaves c to the operator.
func (p *Autopilot) hold(c *card, why string) {
	c.settled = true
	p.Inbox.LogHeld(c.item, why, p.Now())
	p.held = append(p.held, p.tell(c, "left for you: "+why, ""))
}

func (p *Autopilot) done(c *card, what, why string) {
	p.did = append(p.did, p.tell(c, what, why))
}

// tell prints what became of c, and returns it.
func (p *Autopilot) tell(c *card, what, why string) string {
	var asked []string
	for _, a := range c.item.Asks {
		asked = append(asked, a.Text)
	}
	text := fmt.Sprintf("%s  %s\n  asked: %s\n  %s", p.Now().Format("15:04"), clean(c.item.About()), indented(strings.Join(asked, "\n")), indented(what))
	if why != "" {
		text += "\n  why: " + indented(why)
	}
	p.say("\n%s", text)
	return text
}

// finish says what was done, and what waits for the operator.
func (p *Autopilot) finish() {
	p.say("\n---\nBack. Nothing is answered for you any more.")
	ctx, cancel := context.WithTimeout(context.Background(), lastLook)
	defer cancel()
	l, err := p.Inbox.Items(ctx)
	if err != nil {
		p.say("\nCould not list the cards that still wait: %v", err)
	}
	for _, it := range l.Items {
		c := p.card(it)
		switch {
		case c.settled || !asks(it):
		case c.merged:
			p.hold(c, "the agent has yet to be told of the merge")
		case c.waits != "":
			p.hold(c, "not merged: "+c.waits)
		default:
			p.hold(c, "you were back before it was judged")
		}
	}
	list := func(title string, entries []string) {
		if len(entries) > 0 {
			p.say("\n%s\n\n%s", title, strings.Join(entries, "\n\n"))
		}
	}
	list(fmt.Sprintf("Done for you (%d). To change one, tell its agent, on its next card or in its terminal:", len(p.did)), p.did)
	list(fmt.Sprintf("Left for you (%d), unless settled since:", len(p.held)), p.held)
	if len(p.did)+len(p.held) == 0 {
		p.say("No agent asked for anything.")
	}
	p.say("\ncrook decisions has all of it too.")
}

func (p *Autopilot) say(format string, args ...any) { fmt.Fprintf(p.Out, format+"\n", args...) }

func indented(s string) string { return strings.ReplaceAll(clean(s), "\n", "\n    ") }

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
