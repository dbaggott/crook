package inbox

import (
	"reflect"
	"testing"
)

// repeatAt is twoAsks at turn n, raised first at turn request.
func repeatAt(n, request uint64) Label {
	l := twoAsks(n)
	l.Request = &request
	return l
}

func TestATurnsCardCarriesItsRequestAndDigest(t *testing.T) {
	f := newFakeHC(
		agent("t1", StateDone, 9, map[string]string{LabelKey: labelJSON(t, repeatAt(9, 7))}),
		agent("t2", StateDone, 9, map[string]string{LabelKey: labelJSON(t, twoAsks(9))}),
		agent("t3", StateError, 9, nil),
	)
	got := items(t, f)
	if got[0].ID != id("t1", "w9", askCardKey) || got[0].Request != RequestID("t1", agentPid, 7) {
		t.Errorf("t1: id %s, request %q, want turn 9's card of request 7", got[0].ID, got[0].Request)
	}
	if got[1].Request != RequestID("t2", agentPid, 9) {
		t.Errorf("t2: request %q, want its own turn's, as a label without one says", got[1].Request)
	}
	if got[0].Digest == "" || got[0].Digest != got[1].Digest {
		t.Errorf("digests %q and %q, want the one of the same asks", got[0].Digest, got[1].Digest)
	}
	if got[2].Request != "" || got[2].Digest != "" {
		t.Errorf("a status card has request %q and digest %q, want neither", got[2].Request, got[2].Digest)
	}
}

func TestADigestIsOfWhatTheAsksSayLaidOutAnyWay(t *testing.T) {
	asks := twoAsks(1).Asks
	spread := twoAsks(1).Asks
	spread[1].Text = "  Which?\n"
	spread[0].ID = "another"
	doubled := append(twoAsks(1).Asks, twoAsks(1).Asks[1])
	reworded := twoAsks(1).Asks
	reworded[1].Text = "Which one?"
	option := twoAsks(1).Asks
	option[1].Options = []string{"a", "c"}
	if AsksDigest(spread) != AsksDigest(asks) || AsksDigest(doubled) != AsksDigest(asks) {
		t.Error("the same asks laid out again, with other ids, or one twice, have another digest")
	}
	if AsksDigest(reworded) == AsksDigest(asks) || AsksDigest(option) == AsksDigest(asks) {
		t.Error("other words or options have the same digest")
	}
}

func TestQuestionsWithTheSameWordsAndOtherChoicesAreTwoAsks(t *testing.T) {
	asks := []LabelAsk{
		{Kind: KindQuestion, Text: "Which?", Options: []string{"Red", "Blue"}},
		{Kind: KindQuestion, Text: "Which?", Options: []string{"Cat", "Dog"}},
	}
	c := askCard(Label{Asks: append(asks, asks[0])})
	if len(c.asks) != 2 || c.asks[0].Key == c.asks[1].Key {
		t.Errorf("asks = %+v, want two with keys of their own", c.asks)
	}
}

// A dismissal holds the request and the digest, so it lasts while the agent
// repeats the same asks unanswered, and not past other words or a new request.
func TestADismissalLastsWhileItsAsksRepeat(t *testing.T) {
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: labelJSON(t, twoAsks(7))}))
	if res := f.inbox().Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActDismiss}); res.Result != ResultOK {
		t.Fatalf("dismiss = %+v", res)
	}
	labels := f.terms["t1"].Labels
	for turn := uint64(8); turn <= 10; turn++ {
		labels[LabelKey] = labelJSON(t, repeatAt(turn, 7))
		if got := items(t, f); len(got) != 0 {
			t.Errorf("turn %d repeats the asks: ids = %v, want none", turn, ids(got))
		}
	}
	reworded := repeatAt(11, 7)
	reworded.Asks[1].Text = "Which one?"
	labels[LabelKey] = labelJSON(t, reworded)
	if got := ids(items(t, f)); !reflect.DeepEqual(got, []string{id("t1", "w11", askCardKey)}) {
		t.Errorf("reworded: ids = %v, want its card", got)
	}
	labels[LabelKey] = labelJSON(t, twoAsks(12))
	if got := ids(items(t, f)); !reflect.DeepEqual(got, []string{id("t1", "w12", askCardKey)}) {
		t.Errorf("the same asks as a new request: ids = %v, want its card", got)
	}
}

// A Dismiss of an earlier card of a request whose repeat the dismissal already
// hides, from a surface that has not read the list since, leaves no mark, or
// the next identical repeat would show.
func TestADismissOfAHiddenRequestLeavesNoMark(t *testing.T) {
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: labelJSON(t, twoAsks(7))}))
	card := id("t1", "w7", askCardKey)
	f.inbox().Act(t.Context(), Press{ItemID: card, ActionID: ActDismiss})
	f.terms["t1"].Labels[LabelKey] = labelJSON(t, repeatAt(8, 7))
	written := len(f.writes())
	if res := f.inbox().Act(t.Context(), Press{ItemID: card, ActionID: ActDismiss}); res.Result != ResultStale || len(f.writes()) != written {
		t.Errorf("dismiss = %+v, writes %q, want stale and nothing more", res, f.writes()[written:])
	}
	if _, ok := f.terms["t1"].Labels[RefusedKey]; ok {
		t.Errorf("%s is set", RefusedKey)
	}
}

// A press that went through needs no mark: a Reply starts the operator's own
// turn, and a Dismiss writes crook.hidden.
func TestAPressThatWentThroughLeavesNoMark(t *testing.T) {
	for _, p := range []Press{
		{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: []Answer{{Ask: "q", Text: "a"}}},
		{ItemID: id("t1", "w7", askCardKey), ActionID: ActDismiss},
	} {
		f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: labelJSON(t, twoAsks(7))}))
		if res := f.inbox().Act(t.Context(), p); res.Result != ResultOK {
			t.Fatalf("%s = %+v", p.ActionID, res)
		}
		if _, ok := f.terms["t1"].Labels[RefusedKey]; ok {
			t.Errorf("%s: %s is set", p.ActionID, RefusedKey)
		}
	}
}
