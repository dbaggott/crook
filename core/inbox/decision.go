package inbox

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/store"
)

// decisionKey is the key of a decision's card and of its one ask.
const decisionKey = "decision"

// decisionName names what a decision's card is about, where an agent's card
// has its agent: pid 0, which no agent has, and the decision's id.
func decisionName(id string) store.Agent {
	return store.Agent{Process: process.Process{Pid: 0, Start: id}}
}

// decisionOf returns the id of the decision that name names, or false for an
// agent's name.
func decisionOf(name store.Agent) (string, bool) { return name.Start, name.Pid == 0 }

// IsDecision reports whether it is a decision's card.
func IsDecision(it Item) bool {
	name, _, _, err := ParseItemID(it.ID)
	if err != nil {
		return false
	}
	_, ok := decisionOf(name)
	return ok
}

// Asking finds the agent that runs a command, given the processes the command
// runs in, nearest first. It is the zero Reporter when crook knows none.
func (in *Inbox) Asking(ctx context.Context, pids []int) Reporter {
	records, _ := in.Store.All()
	for _, pid := range pids {
		name, ok, err := in.nameOf(pid, "", records)
		if !ok || err != nil {
			continue
		}
		// What can't be read is not found.
		if a, _ := in.find(ctx, name); a.recorded || a.in != nil && a.seen.Harness != "" {
			return Reporter{agent: a}
		}
	}
	return Reporter{}
}

// Ask keeps d, a decision that by asks, as open, and returns its id.
func (in *Inbox) Ask(ctx context.Context, by Reporter, d store.Decision, now time.Time) (string, error) {
	recommends := d.Recommended != ""
	switch {
	case strings.TrimSpace(d.Question) == "":
		return "", errors.New("the decision asks nothing")
	case strings.TrimSpace(d.About) == "":
		return "", errors.New("the decision does not say what work it is about")
	case slices.Contains(d.Options, ""):
		return "", errors.New("an option is empty")
	case recommends && len(d.Options) > 0 && !slices.Contains(d.Options, d.Recommended):
		return "", fmt.Errorf("the recommendation %q is none of the options", d.Recommended)
	case d.GoingAhead && !recommends:
		return "", errors.New("going ahead needs a recommendation to go ahead with")
	}
	if by.Name() != "" {
		folder := d.Asker.Folder
		d.Asker = by.asker()
		d.Asker.Folder = cmp.Or(d.Asker.Folder, folder)
	}
	if until := in.waitUntil(in.decisionItem(d, by.agent), now); d.ExpiresAtMs == 0 || until < d.ExpiresAtMs {
		d.WaitsUntilMs = until
	}
	id, err := in.Store.Ask(d, now)
	if err == nil {
		in.changed(ctx, by.agent)
	}
	return id, err
}

// Withdraw settles the decision with id as one that by, an agent, no longer
// needs.
func (in *Inbox) Withdraw(ctx context.Context, by Reporter, id string, now time.Time) error {
	return in.settle(ctx, id, store.Settlement{State: store.Withdrawn, SettledBy: cmp.Or(by.Name(), store.ByUnknownAgent)}, now)
}

// settle settles the decision with id, and tells the integration of the agent
// that asked it, whose surface learns of changes there.
func (in *Inbox) settle(ctx context.Context, id string, as store.Settlement, now time.Time) error {
	if err := in.Store.Settle(id, as, now); err != nil {
		return err
	}
	if d, err := in.Store.Decision(id, now); err == nil {
		in.changed(ctx, in.asker(ctx, d))
	}
	return nil
}

// asker is the agent that asked d as it is now, or the zero agent once it has
// ended.
func (in *Inbox) asker(ctx context.Context, d store.Decision) agent {
	name, err := store.ParseAgent(d.Asker.Agent)
	if err != nil || !in.Processes.Runs(name.Process) {
		return agent{}
	}
	a, _ := in.find(ctx, name)
	return a
}

// decisionItem is the card of the open decision d, which a asked, the zero
// agent when that has ended.
func (in *Inbox) decisionItem(d store.Decision, a agent) Item {
	ask := Ask{Key: decisionKey, Kind: KindQuestion, Text: quotable(decisionText(d)), Options: asOptions(d.Options), Suggestions: d.Suggested}
	title := d.About
	if subjectURL.MatchString(d.About) {
		ask.Subject = &Subject{URL: d.About}
		title = d.Asker.Title
	}
	ask.Actions = append([]Action{}, in.claim(&ask)...)
	state, _ := a.status()
	name := decisionName(d.ID).String()
	c := card{source: SourceReport, key: decisionKey, asks: []Ask{ask}, decision: true}
	return Item{
		ID: ItemID(name, CountedTurn(0), c.key),
		Agent: Agent{
			Name: name, Integration: d.Asker.Integration, Where: a.seen.Where, Folder: d.Asker.Folder,
			Title: title, Harness: d.Asker.Harness, Status: cmp.Or(state, StateIdle), Pid: d.Asker.Pid,
		},
		Asks:    c.asks,
		Actions: cardActions(a, c),
		Source:  c.source,

		waitsUntilMs: d.WaitsUntilMs,
	}
}

// decisionText is what d asks, with what its agent recommends and does until
// it is answered.
func decisionText(d store.Decision) string {
	switch {
	case d.GoingAhead:
		return d.Question + "\n\nRecommended: " + d.Recommended + "\nThe agent goes ahead with that until you answer."
	case d.Recommended != "":
		return d.Question + "\n\nRecommended: " + d.Recommended + "\nThe agent waits for your answer."
	}
	return d.Question + "\n\nThe agent waits for your answer."
}

// pressDecision carries out press p on the card of the decision with id. It
// needs neither the agent that asked nor any integration.
func (in *Inbox) pressDecision(ctx context.Context, id string, p Press) ActResult {
	now := time.Now()
	d, err := in.Store.Decision(id, now)
	switch {
	case errors.Is(err, store.ErrNoDecision) || err == nil && d.State != store.Unsettled:
		return stale()
	case err != nil:
		return Failed(err)
	}
	item := in.decisionItem(d, agent{})
	if item.ID != p.ItemID || item.button(p.Ask, p.ActionID) == nil ||
		slices.ContainsFunc(p.Answers, func(a Answer) bool { return item.ask(a.Ask) == nil }) {
		return stale()
	}
	as := store.Settlement{State: store.Withdrawn, SettledBy: store.ByOperator}
	if p.Standing != nil {
		if p.ActionID != ActReply {
			return Failed(errNotStanding)
		}
		if err := p.Standing.allows(""); err != nil {
			return Failed(err)
		}
		as.SettledBy, as.Why = store.ByAssistant, p.Standing.Why
	}
	switch p.ActionID {
	case ActReply:
		as.State = store.Answered
		// Who settled it says whose answer it is.
		if as.Answer, err = (Press{}).replyText(item.Asks, p.Answers); err != nil {
			return Failed(err)
		}
	case ActDismiss:
	default:
		return Failed(fmt.Errorf("%s is a navigate action, which the surface runs", p.ActionID))
	}
	switch err := in.settle(ctx, id, as, now); {
	case errors.Is(err, store.ErrSettled):
		return stale()
	case err != nil:
		return Failed(err)
	}
	return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultOK}
}
