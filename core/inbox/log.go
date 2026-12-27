package inbox

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// asker is the agent as the decisions it puts to the operator name it.
func (a agent) asker() store.Asker {
	w := a.wire()
	return store.Asker{
		Agent: w.Name, Pid: w.Pid, Integration: w.Integration, Folder: w.Folder,
		Title: cmp.Or(w.Title, a.record.Title), Harness: cmp.Or(w.Harness, a.record.Harness),
	}
}

// waiting are the decisions that wait on the operator by r, the record of the
// agent with name, as they would be logged once asked, but for when and by whom.
func waiting(name string, r store.Record) []store.Event {
	state, rep, _ := readReport(r)
	if state != reportStarted && state != reportEnded {
		return nil
	}
	var out []store.Event
	if request, ok := rep.unanswered(); ok {
		if logged := loggedAsks(rep.waiting()); len(logged) > 0 {
			out = append(out, store.Event{Decision: RequestID(name, request), From: store.FromTurn, Asks: logged})
		}
	}
	if !rep.Ended && r.Turn == store.Stopped {
		out = append(out, store.Event{Decision: stopID(name, rep.Turn), From: store.FromStop})
	}
	if p := rep.Prompt; p != nil {
		e := store.Event{Decision: promptID(name, promptKey(*p)), From: store.FromPrompt}
		for _, q := range p.Questions {
			e.Asks = append(e.Asks, loggedAsk(KindQuestion, q.Text, labels(q.Options)))
		}
		out = append(out, e)
	}
	return out
}

// stopID names the turn of the agent with name that ended without saying what
// it needs. The turn can go on, and end again with asks of its own.
func stopID(name string, turn uint64) string { return RequestID(name, turn) + ":" + KindStopped }

// promptID names the prompt whose card has key, of the agent with name.
func promptID(name, key string) string { return name + ":" + key }

// loggedAsks are those of asks that want something decided or done.
func loggedAsks(asks []ReportAsk) []store.LoggedAsk {
	var out []store.LoggedAsk
	for _, a := range DistinctAsks(asks) {
		if a.Kind == KindDone || a.Kind == KindLimited {
			continue
		}
		l := loggedAsk(a.Kind, a.Text, a.Options)
		l.Subject, l.Command = a.Subject, a.Command
		out = append(out, l)
	}
	return out
}

// recommendedMark is how agents mark the option they recommend, in its label.
const recommendedMark = "(recommended)"

func loggedAsk(kind, text string, options []string) store.LoggedAsk {
	l := store.LoggedAsk{Kind: kind, Text: text, Options: options}
	marked := func(o string) bool { return strings.Contains(strings.ToLower(o), recommendedMark) }
	if i := slices.IndexFunc(options, marked); i >= 0 {
		l.Recommended = options[i]
	}
	return l
}

func labels(options []Option) []string {
	var out []string
	for _, o := range options {
		out = append(out, o.Label)
	}
	return out
}

// logTold logs what told changed of the decisions that wait on the operator,
// from a's record last to now.
func (in *Inbox) logTold(a agent, last, now store.Record, told Told) {
	name := a.name.String()
	before, after := waiting(name, last), waiting(name, now)
	has := func(events []store.Event, decision string) bool {
		return slices.ContainsFunc(events, func(e store.Event) bool { return e.Decision == decision })
	}
	at := time.Now().UnixMilli()
	var events []store.Event
	for _, e := range before {
		if has(after, e.Decision) {
			continue
		}
		over := store.Event{TimeMs: at, Decision: e.Decision, Kind: store.EventLeft}
		if !told.ByAgent && operatorSpoke(last, now) {
			over.Kind, over.Said = store.EventSaid, told.Said
		}
		events = append(events, over)
	}
	a.record = now
	for _, e := range after {
		if has(before, e.Decision) {
			continue
		}
		by := a.asker()
		e.TimeMs, e.Kind, e.Asker, e.Message = at, store.EventAsked, &by, cmp.Or(now.Final, told.Final)
		events = append(events, e)
	}
	in.Store.Log(events...)
}

// operatorSpoke reports whether now, the record after last, is of a turn that
// the operator started or typed into: its writer carries no asks over then.
func operatorSpoke(last, now store.Record) bool {
	_, was, err := readReport(last)
	state, is, _ := readReport(now)
	return err == nil && state == reportStarted && now.Turn == store.Running && is.Turn > was.Turn && is.Open == nil
}

// permissionPrefix starts the id of every permission's prompt.
const permissionPrefix = "permission-"

// LogPermission logs that the agent's harness is about to ask the operator for
// permission: for what, in text. It returns an id for that prompt.
func (in *Inbox) LogPermission(r Reporter, text string) (id string) {
	at, by := time.Now().UnixMilli(), r.asker()
	id = permissionPrefix + CountedTurn(uint64(at)) + "-" + digest(text)
	in.Store.Log(store.Event{
		TimeMs: at, Decision: promptID(r.Name(), id),
		Kind: store.EventAsked, From: store.FromPermission, Asker: &by,
		Asks: []store.LoggedAsk{{Kind: store.FromPermission, Text: text}},
	})
	return id
}

// LogAnswers logs the answers that the agent's harness says its prompt with id
// got.
func (in *Inbox) LogAnswers(r Reporter, id string, answers []store.LoggedAnswer) {
	in.Store.Log(store.Event{
		TimeMs: time.Now().UnixMilli(), Decision: promptID(r.Name(), promptKey(Prompt{ID: id})),
		Kind: store.EventAnswered, Answers: answers,
	})
}

// logPress logs a press on item, the card of a, that did what it does: button
// at the time at, which gave answers and, of came, the
// Result, Merged and Sent. A card that asks for no
// decision has none to log.
func (in *Inbox) logPress(a agent, item Item, at time.Time, button string, answers []store.LoggedAnswer, came store.Event) {
	e := came
	e.TimeMs, e.Kind, e.Button, e.Answers = at.UnixMilli(), store.EventPressed, button, answers
	_, turn, key, err := ParseItemID(item.ID)
	if err != nil {
		return
	}
	_, rep, _ := readReport(a.record)
	switch kind := item.Asks[0].Kind; {
	case item.Request != "":
		if !slices.ContainsFunc(item.Asks, func(k Ask) bool { return k.Kind != KindDone && k.Kind != KindLimited }) {
			return
		}
		e.Decision = item.Request
	case kind == KindStopped && strings.HasPrefix(turn, "w"):
		e.Decision = stopID(a.name.String(), rep.Turn)
	case kind == KindBlocked && rep.Prompt != nil && key == promptKey(*rep.Prompt):
		e.Decision = promptID(a.name.String(), key)
	case kind == KindBlocked && strings.HasPrefix(item.Asks[0].Key, permissionPrefix):
		e.Decision = promptID(a.name.String(), item.Asks[0].Key)
	case kind == KindBlocked:
		// Nothing told crook of this prompt, so the press says what it was.
		by := a.asker()
		e.Card = item.ID
		e.Decision, e.From, e.Asker = promptID(a.name.String(), key+"-"+CountedTurn(uint64(at.UnixMilli()))), store.FromScreen, &by
		for _, k := range item.Asks {
			options := labels(k.Options)
			for _, o := range k.Actions {
				if strings.HasPrefix(o.ID, optionPrefix) {
					options = append(options, o.Label)
				}
			}
			e.Asks = append(e.Asks, store.LoggedAsk{Kind: k.Kind, Text: k.Text, Options: options})
		}
	default:
		return
	}
	in.Store.Log(e)
}

// loggedAnswers are the answers given, one for each of asks, that hold any.
func loggedAnswers(asks []Ask, given []askAnswer) []store.LoggedAnswer {
	var out []store.LoggedAnswer
	for i, g := range given {
		if !g.empty() {
			out = append(out, store.LoggedAnswer{Ask: asks[i].Text, Text: g.typed(asks[i])})
		}
	}
	return out
}

// optionAnswer is the answer that pressing option o of item gives, or the text
// typed with it.
func optionAnswer(item Item, o PickerOption, typed string) []store.LoggedAnswer {
	return []store.LoggedAnswer{{Ask: item.Asks[0].Text, Text: cmp.Or(typed, o.Label)}}
}
