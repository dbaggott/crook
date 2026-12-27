package assistant

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/decisions"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

var (
	open     = inbox.ReportAsk{Kind: inbox.KindQuestion, Text: "what name?", ID: "o"}
	suggests = Verdict{Do: DoLeave, Why: "a product choice", Suggestions: []Answer{{"o", "parseTurn"}, {"o", "readTurn"}}}
	names    = []string{"parseTurn", "readTurn"}
)

// card is the only card made from a report or a decision that the operator
// sees, and its first ask.
func (tr *trip) card() (inbox.Item, inbox.Ask) {
	tr.t.Helper()
	l, err := tr.Inbox.Items(tr.t.Context())
	l.Items = slices.DeleteFunc(l.Items, func(it inbox.Item) bool { return it.Source != inbox.SourceReport })
	if err != nil || len(l.Items) != 1 {
		tr.t.Fatalf("%d cards show, %v; want one", len(l.Items), err)
	}
	return l.Items[0], l.Items[0].Asks[0]
}

// came is what the log says came of the only decision in it.
func (tr *trip) came() string {
	tr.t.Helper()
	events, _, err := tr.Inbox.Store.Events()
	ds := decisions.From(events)
	if err != nil || len(ds) != 1 {
		tr.t.Fatalf("%d decisions, %v; want one", len(ds), err)
	}
	var out []string
	for _, c := range ds[0].Came() {
		out = append(out, c.What)
	}
	return strings.Join(out, "\n")
}

// starts has the agent start a turn, its asks answered.
func (tr *trip) starts() {
	tr.t.Helper()
	tr.turn++
	tr.take(inbox.Report{Version: inbox.ReportVersion, Writer: "test", Time: tr.now.UnixMilli(), Turn: tr.turn, Asks: []inbox.ReportAsk{}})
}

func TestASuggestionIsAnsweredAsTheOperator(t *testing.T) {
	for name, c := range map[string]struct{ text, came string }{
		"picked": {"readTurn", "pressed Reply on its card: readTurn (suggested by your assistant)"},
		"edited": {"readTurns", "pressed Reply on its card: readTurns"},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTrip(t, suggests)
			tr.asks(open)
			// The log has the times of the other events by the system's clock.
			tr.now = time.Now()
			tr.look()
			it, ask := tr.card()
			if !slices.Equal(ask.Suggestions, names) || len(ask.Options) != 0 {
				t.Fatalf("suggestions %q, options %+v", ask.Suggestions, ask.Options)
			}
			res := tr.Inbox.Act(t.Context(), inbox.Press{ItemID: it.ID, ActionID: inbox.ActReply, Answers: []inbox.Answer{{Ask: ask.Key, Text: c.text}}})
			if res.Result != inbox.ResultOK || !slices.Equal(tr.host.sent, []string{c.text}) {
				t.Errorf("%+v, sent %q", res, tr.host.sent)
			}
			if got := tr.came(); !strings.HasSuffix(got, "\n"+c.came) || !strings.Contains(got, "and suggested: ") {
				t.Errorf("the log says %q, want %q", got, c.came)
			}
		})
	}
}

func TestADecisionShowsSuggestions(t *testing.T) {
	v := suggests
	v.Suggestions = []Answer{{"decision", "parseTurn"}}
	tr := newTrip(t, v)
	if _, err := tr.Inbox.Ask(t.Context(), inbox.Reporter{}, store.Decision{Question: "what name?", About: "x"}, tr.now); err != nil {
		t.Fatal(err)
	}
	tr.now = time.Now()
	tr.look()
	it, ask := tr.card()
	if !slices.Equal(ask.Suggestions, names[:1]) {
		t.Fatalf("suggestions %q", ask.Suggestions)
	}
	if res := tr.Inbox.Act(t.Context(), inbox.Press{ItemID: it.ID, ActionID: inbox.ActReply, Answers: []inbox.Answer{{Ask: ask.Key, Text: "parseTurn"}}}); res.Result != inbox.ResultOK {
		t.Fatal(res)
	}
	if got := tr.came(); !strings.HasSuffix(got, "answered on its card: parseTurn (suggested by your assistant)") {
		t.Errorf("the log says %q", got)
	}
}

func TestSuggestionsStayWithTheirCard(t *testing.T) {
	leave := Verdict{Do: DoLeave, Why: "w"}
	for name, c := range map[string]struct {
		then func(*trip)
		want []string
	}{
		"repeated":                   {func(tr *trip) { tr.repeats(open) }, names},
		"repeated with other spaces": {func(tr *trip) { tr.repeats(inbox.ReportAsk{Kind: open.Kind, Text: "what\nname?"}) }, names},
		"repeated without a request": {func(tr *trip) { tr.asks(open) }, names},
		"the same asked again once answered": {func(tr *trip) {
			tr.starts()
			tr.asks(open)
		}, nil},
		"another question":      {func(tr *trip) { tr.asks(inbox.ReportAsk{Kind: inbox.KindQuestion, Text: "which file?", ID: "o"}) }, nil},
		"changed in the repeat": {func(tr *trip) { tr.repeats(inbox.ReportAsk{Kind: inbox.KindQuestion, Text: "which file?", ID: "o"}) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTrip(t, suggests, leave)
			tr.asks(open)
			tr.look()
			c.then(tr)
			tr.look()
			if _, ask := tr.card(); !slices.Equal(ask.Suggestions, c.want) {
				t.Errorf("suggestions %q, want %q", ask.Suggestions, c.want)
			}
		})
	}
}

func TestSuggestionsToAsksThatChangedMeanwhileAreDropped(t *testing.T) {
	tr := newTrip(t, suggests)
	tr.asks(open)
	tr.meanwhile = func() { tr.repeats(inbox.ReportAsk{Kind: open.Kind, Text: "which file?", ID: "o"}) }
	tr.look()
	if _, ask := tr.card(); len(ask.Suggestions) != 0 {
		t.Errorf("suggestions %q to another question", ask.Suggestions)
	}
	if held := tr.logged(store.EventHeld); len(held) != 1 || len(held[0].Suggested) != 0 {
		t.Errorf("the log has %+v", held)
	}
}

func TestAShownCardTakesNoSuggestions(t *testing.T) {
	for name, wait := range map[string]time.Duration{"its time is up": 0, "its time is all but up": 500 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			tr := newTrip(t, suggests)
			tr.asks(open)
			tr.meanwhile = func() {
				all, err := tr.Inbox.Store.All()
				for a := range all {
					err = tr.Inbox.Store.Update(a, func(r *store.Record, _ bool) error {
						r.WaitsUntilMs = time.Now().Add(wait).UnixMilli()
						return nil
					})
				}
				if err != nil {
					t.Error(err)
				}
			}
			tr.look()
			if _, ask := tr.card(); len(ask.Suggestions) != 0 {
				t.Errorf("suggestions %q on a card that may have been shown", ask.Suggestions)
			}
			if held := tr.logged(store.EventHeld); len(held) != 1 || len(held[0].Suggested) != 0 {
				t.Errorf("the log has %+v", held)
			}
		})
	}
}

func TestWhatCanBeSuggested(t *testing.T) {
	r := Request{May: []string{DoLeave}, Card: Card{Asks: []Ask{
		{Key: "o", Kind: inbox.KindQuestion}, {Key: "q", Kind: inbox.KindQuestion, Options: []string{"Red"}}, {Key: "m", Kind: inbox.KindMerge},
	}}}
	v, err := Verdict{Do: DoLeave, Why: "w", Suggestions: []Answer{
		{"o", " a\x1b "}, {"o", "A"}, {"o", ""}, {"o", strings.Repeat("x", maxSuggestion+1)}, {"o", "b"}, {"o", "c"}, {"o", "d"},
		{"q", "red"}, {"q", "blue"}, {"m", "merge it"}, {"gone", "a"},
	}}.checked(r)
	if want := []Answer{{"o", "a"}, {"o", "b"}, {"o", "c"}, {"q", "blue"}}; err != nil || !slices.Equal(v.Suggestions, want) {
		t.Errorf("suggestions %+v, %v; want %+v", v.Suggestions, err, want)
	}
}
