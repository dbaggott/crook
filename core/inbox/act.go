package inbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/store"
)

// Press is one button press: an action on an item, with the operator's input.
type Press struct {
	ItemID   string
	ActionID string
	// Ask is the key of the ask whose button it is, empty for a button of the
	// card.
	Ask string
	// Text is the text of an action whose input is InputText.
	Text string
	// Answers are those of an action whose input is InputAnswers or
	// InputChoices.
	Answers []Answer
	// TellLater has a press that merged return at once, with what the agent
	// has yet to be told as the result's Untold, for Tell.
	TellLater bool
	// Standing is set on a press that the operator's assistant makes for them.
	Standing *Standing
}

// Press checks a request and returns the press it asks for.
func (r ActRequest) Press() (Press, error) {
	if _, _, _, err := ParseItemID(r.Item); err != nil {
		return Press{}, err
	}
	if r.Action == "" {
		return Press{}, errors.New("the press names no action")
	}
	return Press{ItemID: r.Item, ActionID: r.Action, Ask: r.Ask, Text: r.Text, Answers: r.Answers}, nil
}

// StartsTurn reports whether the press types to the agent, so
// that its card goes only once the agent has started on what was typed.
func (p Press) StartsTurn() bool {
	return p.ActionID == ActReply || p.Merges() || p.drivesPicker()
}

// Merges reports whether the press merges a pull request.
func (p Press) Merges() bool {
	return isMergeID(p.ActionID) || p.ticks()
}

// ticks reports whether the press carries out ticked actions.
func (p Press) ticks() bool {
	return slices.ContainsFunc(p.Answers, func(a Answer) bool { return a.Action != "" })
}

// drivesPicker reports whether the press works a picker on the agent's screen.
func (p Press) drivesPicker() bool {
	return p.ActionID == ActAnswer || strings.HasPrefix(p.ActionID, optionPrefix)
}

// Failed is the result of a press that could not run or failed.
func Failed(err error) ActResult {
	return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultError, Message: err.Error()}
}

// Act recomputes the pressed item and, if it and the action still exist,
// carries out the action's effect. Every command it runs is built from typed
// fields. Text an agent wrote reaches a command only as Merge's PR URL,
// head and method, which the Merger checks, as it does a head and a method from
// the press, as the same PR URL in what a Merge tells the agent, and as the
// asks that a Reply to several, or a Merge on a card of several, quotes back to
// the agent that wrote them. Other text typed
// into a terminal is the operator's own, and a picker option's key is the
// number its harness's reader read.
func (in *Inbox) Act(ctx context.Context, p Press) ActResult {
	name, _, _, err := ParseItemID(p.ItemID)
	if err != nil {
		return Failed(err)
	}
	if id, ok := decisionOf(name); ok {
		return in.pressDecision(ctx, id, p)
	}
	if p.drivesPicker() {
		in.picking.Lock()
		defer in.picking.Unlock()
	}
	if p.Standing != nil && p.ActionID != ActReply && !isMergeID(p.ActionID) || p.Standing != nil && p.ticks() {
		return Failed(errNotStanding)
	}
	if !in.Processes.Runs(name.Process) {
		return stale()
	}
	a, unread := in.find(ctx, name)
	if !a.recorded && a.in == nil {
		if unread != nil {
			return Failed(unread)
		}
		return stale()
	}
	in.seat(ctx, &a)
	// While the agent's integration can't be read, what its record alone does
	// not offer may be there all the same.
	refuse := func(hidden bool) ActResult {
		if unread != nil {
			return Failed(unread)
		}
		return in.refuse(ctx, a, p, hidden)
	}
	pressed := time.Now()
	item, ok := in.AgentItem(ctx, a)
	dismissed := ok && a.record.Dismissed == item.Dismissed()
	if !ok || item.ID != p.ItemID || dismissed {
		return refuse(dismissed)
	}
	if p.Standing != nil && !item.AssistantReplies() {
		return Failed(errNoReply)
	}
	if ask := item.ask(p.Ask); ask != nil && in.Merger != nil {
		// Act reads no facts, so the recomputed ask lacks the Merge that
		// WithReadings adds.
		if pin, ok := ask.pressedMerge(p.ActionID); ok {
			return in.merge(ctx, a, item, "Merge", []askedMerge{{*ask, pin}}, nil, p, pressed)
		}
	}
	action := item.button(p.Ask, p.ActionID)
	if action == nil {
		return refuse(false)
	}
	if action.Kind != ActionEffect {
		return Failed(fmt.Errorf("%s is a navigate action, which the surface runs", action.ID))
	}
	if action.Input == InputText && strings.TrimSpace(p.Text) == "" {
		return Failed(fmt.Errorf("%s needs --text", action.Label))
	}
	for _, a := range p.Answers {
		if item.ask(a.Ask) == nil {
			return refuse(false)
		}
	}
	if p.ticks() {
		merges, answers, ok := item.ticked(p.Answers)
		if !ok || action.ID != ActReply || in.Merger == nil {
			return refuse(false)
		}
		return in.merge(ctx, a, item, action.Label, merges, answers, p, pressed)
	}
	if a.in == nil && item.Asks[0].Kind == KindBlocked && !item.inPane {
		said, err := in.answerPrompt(ctx, a, item, *action, p)
		if err != nil {
			return Failed(err)
		}
		return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultOK, Message: said}
	}
	// What the card offers, something can carry out.
	var logged []store.LoggedAnswer
	var came store.Event
	switch action.ID {
	case ActAnswer:
		var answers []askAnswer
		if answers, err = promptAnswers(item, p.Answers); err == nil {
			logged = loggedAnswers(item.Asks, answers)
			err = in.fillPrompt(ctx, a, item.prompt, answers)
		}
	case ActReply:
		var text string
		if text, err = p.replyText(item.Asks, item.withUnmerged(p.Answers, nil)); err == nil {
			given, _ := askAnswers(item.Asks, p.Answers)
			logged, came.Sent = loggedAnswers(item.Asks, given), text
			if err = p.Standing.allows(""); err == nil {
				err = in.send(ctx, a, text)
			}
		}
	case ActDismiss:
		err = in.dismiss(ctx, a, item)
	case ActExit:
		err = in.exitAgent(ctx, a)
	case ActClose:
		err = a.in.Close(ctx, a.seen)
	default:
		o, ok := item.option(action.ID)
		if !ok {
			return Failed(fmt.Errorf("no effect for action %s", action.ID))
		}
		logged = optionAnswer(item, o, p.Text)
		err = in.pressOption(ctx, a, *item.picker, o, p.Text)
	}
	if err == nil && item.inPane {
		err = in.answeredInPane(ctx, a, item)
	}
	if err != nil {
		return Failed(err)
	}
	in.logPress(a, item, pressed, action.Label, logged, p.Standing.sign(came, item))
	return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultOK}
}

// answeredInPane returns once the prompt of item, which was answered in a's tmux
// pane, has gone from there, and keeps that it waits no longer. No integration
// says so, and the harness's hooks may only once the tool has run.
func (in *Inbox) answeredInPane(ctx context.Context, a agent, item Item) error {
	if item.picker != nil {
		err := in.awaitScreen(ctx, a, func(screen string) bool {
			p, ok := ReadPicker(a.harness(), screen)
			return !ok || p.Digest != item.picker.Digest
		})
		if err != nil {
			return fmt.Errorf("the option was chosen, but that the prompt went from the agent's terminal was %w; look there", err)
		}
	}
	// The answer is given, whatever becomes of the record: hooks put that right.
	_ = in.PromptsOver(Reporter{agent: a}, func(w store.Waiting) bool { return w.ID == item.waited })
	if len(a.record.Shown()) > 1 {
		// The next list is read right away, and nothing says when the next prompt
		// is drawn.
		_ = in.awaitScreen(ctx, a, func(screen string) bool { _, ok := ReadPicker(a.harness(), screen); return ok })
	}
	return nil
}

// dismiss has a's record name item, its card, as the one the operator
// dismissed.
func (in *Inbox) dismiss(ctx context.Context, a agent, item Item) error {
	err := in.Store.Update(a.name, func(r *store.Record, exists bool) error {
		if !exists {
			*r = a.first()
		}
		r.Dismissed = item.Dismissed()
		return nil
	})
	if err == nil {
		in.changed(ctx, a)
	}
	return err
}

// askedMerge is a merge to make: the ask for it, and what it is held to.
type askedMerge struct {
	ask Ask
	pin MergePin
}

// ticked splits the answers of a Reply into the merges ticked, in the order of
// the card, and the other answers. It is false when an answer ticks what its
// ask does not have, or an ask is both ticked and answered.
func (it *Item) ticked(answers []Answer) (merges []askedMerge, others []Answer, ok bool) {
	if !it.ticksMerges() {
		return nil, nil, false
	}
	pins := map[string]MergePin{}
	for _, a := range answers {
		if a.Action == "" {
			others = append(others, a)
			continue
		}
		pin, ok := it.ask(a.Ask).pressedMerge(a.Action)
		if _, twice := pins[a.Ask]; !ok || twice || a.Text != "" || len(a.Options) > 0 {
			return nil, nil, false
		}
		pins[a.Ask] = pin
	}
	if slices.ContainsFunc(others, func(a Answer) bool { _, both := pins[a.Ask]; return both }) {
		return nil, nil, false
	}
	for _, ask := range it.Asks {
		if pin, ok := pins[ask.Key]; ok {
			merges = append(merges, askedMerge{ask, pin})
		}
	}
	return merges, others, true
}

// withUnmerged is the answers the operator gave, with those that made says came
// of merges, and on a card whose merges are ticked, that none was made for each merge
// ask without either, so that the agent hears of all of them. It adds nothing
// to no answers.
func (it *Item) withUnmerged(answers, made []Answer) []Answer {
	out := slices.Concat(answers, made)
	out = slices.DeleteFunc(out, func(a Answer) bool { return strings.TrimSpace(a.Text) == "" && len(a.Options) == 0 })
	if len(out) == 0 || !it.ticksMerges() {
		return out
	}
	for i := range it.Asks {
		ask := &it.Asks[i]
		if ask.isMerge() && !slices.ContainsFunc(out, func(a Answer) bool { return a.Ask == ask.Key }) {
			out = append(out, Answer{Ask: ask.Key, Text: "I did not merge " + ask.Subject.URL + " from this card. crook did not check whether it is merged."})
		}
	}
	return out
}

const (
	// mergesFor bounds how long after a press it still starts another merge.
	mergesFor = 2 * time.Minute
	// mergesEnd is how long after a press any merge but its first is given up
	// on, so that what came of the others is told within the time that a
	// surface gives a press.
	mergesEnd = 3 * time.Minute
)

// merge makes merges, of asks on item, the card of agent a, whose button was
// pressed at the time pressed, one after the other. The first that
// GitHub does not take, or that can't be confirmed, is the last it tries.
// Unless nothing went through, it sends the agent what came of each, with the
// operator's other answers, as one reply, or with p's TellLater leaves that to
// the caller. An agent that nothing can tell is not told, which the result says.
func (in *Inbox) merge(ctx context.Context, a agent, item Item, button string, merges []askedMerge, answers []Answer, p Press, pressed time.Time) ActResult {
	given, err := askAnswers(item.Asks, answers)
	if err != nil {
		return Failed(err)
	}
	var said []string
	var made []Answer
	var events []store.Event
	why := ""
	for i, m := range merges {
		url := m.ask.Subject.URL
		if i > 0 && why == "" && time.Since(pressed) > mergesFor {
			why = "the merges before it took too long"
		}
		if why != "" {
			said = append(said, "Not tried, since "+why)
			made = append(made, Answer{Ask: m.ask.Key, Text: "I did not try to merge " + url + ", since " + why + "."})
			continue
		}
		mergeCtx, cancel := ctx, func() {}
		if i > 0 {
			mergeCtx, cancel = context.WithDeadline(ctx, pressed.Add(mergesEnd))
		}
		res, err := in.Merger.Merge(mergeCtx, url, m.pin, p.Standing)
		cancel()
		var operator, agent string
		switch {
		case err != nil && i == 0:
			res := Failed(fmt.Errorf("could not confirm the merge%s: %w", ofMore(len(merges)+len(answers), url), err))
			res.later = true
			return res
		case err != nil:
			operator, agent = "Could not confirm the merge: "+err.Error(), "I asked GitHub to merge "+url+", but crook could not confirm whether it merged."
		case res.State == MergeNone && i == 0:
			failed := Failed(fmt.Errorf("Not merged%s: %s", ofMore(len(merges)+len(answers), url), res.Why))
			failed.later = res.Later
			return failed
		case res.State == MergeNone:
			operator, agent = "Not merged: "+res.Why, "I tried to merge "+url+", but it was not merged."
		default:
			operator, agent = res.sentences(url)
		}
		if err != nil || res.State == MergeNone {
			why = url + " did not go through"
		}
		e := store.Event{Result: operator + ": " + url}
		if err == nil && res.State == MergeDone {
			e.Merged = url
		}
		said, made, events = append(said, operator), append(made, Answer{Ask: m.ask.Key, Text: agent}), append(events, e)
	}
	operator := said[0]
	if len(merges) > 1 {
		for i, m := range merges {
			said[i] = m.ask.Subject.URL + ": " + said[i]
		}
		operator = strings.Join(said, ".\n")
	}
	text, err := p.replyText(item.Asks, item.withUnmerged(answers, made))
	untellable := !a.unreadable && !a.can(integration.SendText)
	sent := text
	if untellable {
		sent = ""
	}
	// The press that sent the text is the last one logged.
	logged := loggedAnswers(item.Asks, given)
	for i, e := range events {
		if i == len(events)-1 && len(logged) == 0 {
			e.Sent = sent
		}
		in.logPress(a, item, pressed, "Merge", nil, p.Standing.sign(e, item))
	}
	if len(logged) > 0 {
		in.logPress(a, item, pressed, button, logged, store.Event{Sent: sent})
	}
	done := ActResult{ProtocolVersion: ProtocolVersion, Result: ResultOK, Message: operator + "."}
	untold := done
	untold.Message = operator + ", and " + errUntellable.Error() + "."
	if untellable {
		return untold
	}
	if err == nil && p.TellLater {
		done.Untold = text
		return done
	}
	if err == nil {
		err = in.tell(ctx, a.name, text, p.Standing == nil)
	}
	if errors.Is(err, errUntellable) {
		return untold
	}
	if err != nil {
		res := Failed(fmt.Errorf("%s, but the agent could not be told: %w", operator, err))
		res.merged = true
		return res
	}
	return done
}

// ofMore says which merge of a press the one of prURL is, when the press held
// more, asked of them in all, and that nothing else came of it.
func ofMore(asked int, prURL string) string {
	if asked == 1 {
		return ""
	}
	return ", and nothing else was merged or sent: " + prURL
}

// errUntellable is that crook has no way to tell the agent anything.
var errUntellable = errors.New("the agent was not told, since crook can't send it anything now")

// sentences says what came of a merge that went through: to the operator,
// without its full stop, and to the agent that asked for the merge of prURL.
// The agent's names no base, a name crook has not checked.
func (r MergeResult) sentences(prURL string) (operator, agent string) {
	switch r.State {
	case MergeDone:
		return "Merged into " + r.Base, "I merged " + prURL + "."
	case MergeAlready:
		return "Already merged", prURL + " is already merged."
	case MergeAuto:
		return "Auto-merge is on: GitHub merges the PR once its required checks pass",
			"I turned on auto-merge for " + prURL + ". It is not merged yet: GitHub merges it once its required checks pass."
	}
	return "GitHub accepted the merge into " + r.Base + ", but crook has not seen it merged yet",
		"I asked GitHub to merge " + prURL + ". GitHub accepted, but it may not be merged yet, as when it waits in a merge queue."
}

// Tell sends the agent whose card was itemID the text that a press with
// TellLater left untold.
func (in *Inbox) Tell(ctx context.Context, itemID, text string) ActResult {
	name, _, _, err := ParseItemID(itemID)
	if err == nil && text == "" {
		err = errors.New("there is no text to tell the agent")
	}
	if err == nil {
		err = in.tell(ctx, name, text, true)
	}
	if err != nil {
		return Failed(err)
	}
	return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultOK}
}

// tell sends text to the agent, whatever its card is now. When it has gone,
// there is no one to tell.
// typed is whether text may be typed in the agent's tmux pane, which that of the
// assistant may not, also when what listened for it ended during a merge.
func (in *Inbox) tell(ctx context.Context, name store.Agent, text string, typed bool) error {
	if !in.Processes.Runs(name.Process) {
		return nil
	}
	a, err := in.find(ctx, name)
	if typed {
		in.seat(ctx, &a)
	}
	switch {
	case a.in == nil && err != nil && !a.can(integration.SendText):
		return err
	case a.in == nil && (a.left() || !a.recorded):
		return nil
	}
	if !a.can(integration.SendText) {
		return errUntellable
	}
	return in.send(ctx, a, text)
}

// ask returns the item's ask with key, or nil.
func (it *Item) ask(key string) *Ask {
	for i := range it.Asks {
		if it.Asks[i].Key == key {
			return &it.Asks[i]
		}
	}
	return nil
}

// button returns the item's action id: the card's own when askKey is empty,
// and otherwise the one of that ask. It is nil when there is none.
func (it *Item) button(askKey, id string) *Action {
	actions := it.Actions
	if askKey != "" {
		ask := it.ask(askKey)
		if ask == nil {
			return nil
		}
		actions = ask.Actions
	}
	for i := range actions {
		if actions[i].ID == id {
			return &actions[i]
		}
	}
	return nil
}

// option returns the option of the item's picker whose action is id.
func (it *Item) option(id string) (PickerOption, bool) {
	if it.picker != nil {
		for _, o := range it.picker.Options {
			if it.picker.optionID(o) == id {
				return o, true
			}
		}
	}
	return PickerOption{}, false
}

// pressOption selects option o of picker p, which a's screen shows, and types
// text into it when it is a typed option. What a number key does depends on
// the screen: it selects an option, unless a text box is open, which takes it
// as text.
func (in *Inbox) pressOption(ctx context.Context, a agent, p Picker, o PickerOption, text string) error {
	if p.Typing != 0 && p.Typing != o.Number {
		if err := a.terminal().Keys(ctx, a.seen, p.leaveBox); err != nil {
			return err
		}
		if err := in.awaitPicker(ctx, a, p.Digest, func(now Picker) bool { return now.Typing == 0 }); err != nil {
			return fmt.Errorf("%q was not pressed, since the text box in the agent's terminal stayed open: %w", o.Label, err)
		}
		p.Typing = 0
	}
	if p.Typing == 0 {
		if err := a.terminal().Keys(ctx, a.seen, o.key()); err != nil {
			return err
		}
	}
	if !o.Typed {
		return nil
	}
	// The text goes wherever the terminal's focus is, so only into the box.
	ready := func(now Picker) bool { return now.Typing == o.Number && slices.Contains(now.Options, o) }
	if err := in.awaitPicker(ctx, a, p.Digest, ready); err != nil {
		return fmt.Errorf("the answer was not typed, since the agent's terminal did not show an empty text box for it: %w", err)
	}
	return a.terminal().Answer(ctx, a.seen, text)
}

const (
	// redrawTimeout bounds how long a harness may take to redraw its picker
	// after a key.
	redrawTimeout = 2 * time.Second
	redrawPoll    = 50 * time.Millisecond
)

// awaitPicker reads a's screen until it shows the picker digest names in the
// state ready wants, or fails once redrawTimeout has passed.
func (in *Inbox) awaitPicker(ctx context.Context, a agent, digest string, ready func(Picker) bool) error {
	return in.awaitScreen(ctx, a, func(screen string) bool {
		p, ok := ReadPicker(a.harness(), screen)
		return ok && p.Digest == digest && ready(p)
	})
}

// awaitScreen reads a's screen until ready accepts it, or fails once
// redrawTimeout has passed.
func (in *Inbox) awaitScreen(ctx context.Context, a agent, ready func(screen string) bool) error {
	deadline := time.Now().Add(redrawTimeout)
	for {
		screen, err := a.terminal().Screen(ctx, a.seen)
		if err != nil {
			return err
		}
		if ready(screen) {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("not seen within %s", redrawTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(redrawPoll):
		}
	}
}

const (
	// exitTimeout bounds how long Exit waits for the agent to end.
	exitTimeout = 5 * time.Second
	// quitPoll is how long Exit gives a harness to end on its quit key before
	// it presses the key again.
	quitPoll = 500 * time.Millisecond
)

// exitAgent ends agent a and leaves its place to the program that started it.
// It returns once the integration no longer reports the agent, so that the next
// list has no card for it. SIGTERM goes to the whole process group, since its
// leader can be a script that started the agent.
func (in *Inbox) exitAgent(ctx context.Context, a agent) error {
	if a.in == nil {
		return in.exitOutside(ctx, a)
	}
	key := harnessOf(a.harness()).quitKey()
	if key == "" || !a.can(integration.PressKeys) {
		key = ""
		if err := in.terminate(a.name.Pid); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("the agent could not be ended: %w", err)
		}
	}
	deadline := time.Now().Add(exitTimeout)
	var pressed time.Time
	for {
		now, there, err := a.in.At(ctx, a.seen)
		if err != nil {
			return fmt.Errorf("the agent was asked to exit, but its terminal could not be read: %w", err)
		}
		if !there {
			return nil
		}
		ended := now.Pid != a.name.Pid
		if ended && now.Harness == "" {
			return nil
		}
		if !time.Now().Before(deadline) {
			if ended {
				return fmt.Errorf("the agent ended, but %s still reported one in its terminal after %s", a.in.Title(), exitTimeout)
			}
			return fmt.Errorf("the agent was asked to exit, but was still running after %s", exitTimeout)
		}
		if key != "" && !ended && now.Harness != "" && time.Since(pressed) >= quitPoll {
			if !stopped(now.State) {
				return errors.New("the agent was not ended, since it started to work")
			}
			if err := a.terminal().Keys(ctx, a.seen, key); err != nil {
				return fmt.Errorf("the agent could not be asked to exit: %w", err)
			}
			pressed = time.Now()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(redrawPoll):
		}
	}
}

const (
	// turnEndSlack is how long after the report of a turn's end what the harness
	// runs at that end, such as its hooks, may still start.
	turnEndSlack = time.Second
	// passingFor is how long a program that an agent started since its turn ended
	// may run on, as one that draws its status line does, and be no work of the
	// operator's.
	passingFor = time.Second
)

// exitOutside is exitAgent for an agent in no integration. No hook tells crook
// of a command that the operator runs in the agent itself, so an agent that
// started a program since its turn ended is not ended.
func (in *Inbox) exitOutside(ctx context.Context, a agent) error {
	busy, err := in.busySinceTurn(ctx, a)
	if err != nil {
		return fmt.Errorf("the agent was not ended, since %w", err)
	}
	if busy {
		return errors.New("the agent was not ended, since something was started in it after it was done, which still runs; look in its terminal")
	}
	// Its turn may have started while that was waited for.
	if now, _, err := in.Store.Get(a.name); err != nil {
		return fmt.Errorf("the agent was not ended, since its record could not be read: %w", err)
	} else if now.Reports != a.record.Reports || now.Turn != a.record.Turn {
		return errors.New("the agent was not ended, since it started to work")
	}
	if err := in.terminate(a.name.Pid); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("the agent could not be ended: %w", err)
	}
	ended, err := holdsWithin(ctx, exitTimeout, func() bool { return !in.Processes.Runs(a.name.Process) })
	if err == nil && !ended {
		err = fmt.Errorf("the agent was asked to exit, but was still running after %s", exitTimeout)
	}
	return err
}

// busySinceTurn reports whether something that was started in a, an agent in no
// integration, since its last turn ended still runs, a moment later too.
func (in *Inbox) busySinceTurn(ctx context.Context, a agent) (bool, error) {
	report, err := ParseReport(a.record.Report)
	if err != nil {
		return false, fmt.Errorf("its report could not be read: %w", err)
	}
	since := time.UnixMilli(report.Time).Add(turnEndSlack)
	var unread error
	idle, err := holdsWithin(ctx, passingFor, func() bool {
		var busy bool
		busy, unread = in.Processes.StartedSince(a.name.Pid, since)
		return unread == nil && !busy
	})
	if err == nil && unread != nil {
		err = fmt.Errorf("it can't be told whether something runs in it: %w", unread)
	}
	return !idle, err
}

// holdsWithin reports whether holds does within d.
func holdsWithin(ctx context.Context, d time.Duration, holds func() bool) (bool, error) {
	for deadline := time.Now().Add(d); !holds(); {
		if !time.Now().Before(deadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(redrawPoll):
		}
	}
	return true, nil
}

// refuse refuses press p as stale. On a turn's card, any press is the
// operator's word on its request, which they think is now off their hands, so
// it leaves the card's id in a's record, for the writer to make what the agent
// asks next a new request. A Dismiss on an agent whose current card is hidden
// leaves none: that dismissal already went through, and the next identical
// repeat stays hidden.
func (in *Inbox) refuse(ctx context.Context, a agent, p Press, currentHidden bool) ActResult {
	_, _, key, _ := ParseItemID(p.ItemID)
	if key != askCardKey || p.ActionID == ActDismiss && currentHidden {
		return stale()
	}
	err := in.Store.Update(a.name, func(r *store.Record, exists bool) error {
		if exists {
			r.Refused = p.ItemID
		}
		return nil
	})
	result := stale()
	if err != nil {
		result.Message += ", and the refused press could not be recorded: " + err.Error()
		return result
	}
	in.changed(ctx, a)
	return result
}

func stale() ActResult {
	return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultStale, Message: "the card, the ask or the button no longer exists"}
}
