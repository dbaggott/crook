package writer

import (
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
)

// wantContext checks the context of the one card that the agent has.
func (f *fakeHC) wantContext(t *testing.T, want string) {
	t.Helper()
	items := f.cards(t)
	if len(items) != 1 || items[0].Context != want {
		t.Errorf("cards = %+v, want one with the context %q", items, want)
	}
}

func TestACardHasTheWholeMessageThatEndedTheTurn(t *testing.T) {
	for _, d := range drivers(t) {
		t.Run(d.name, func(t *testing.T) {
			f := newPlain(t)
			f.run(t, d.name, d.start)
			message := "Red is louder, blue is calmer.\n\n" + asked
			f.run(t, d.name, d.end(t, message))
			f.wantContext(t, message)
			f.run(t, d.name, d.start)
			f.run(t, d.name, d.end(t, another))
			f.wantContext(t, "")
		})
	}
}

func TestRepeatedAsksKeepTheMessageThatRaisedThem(t *testing.T) {
	f := newPlain(t)
	run := func(input string) { t.Helper(); f.run(t, "claude", input) }
	end := func(message string) { t.Helper(); run(drivers(t)[0].end(t, message)) }
	first := "Red is louder, blue is calmer.\n\n" + asked
	run(byOperator)
	end(first)
	for _, news := range []string{"The build finished.\n\n", "The review finished.\n\n"} {
		run(byTask)
		end(news + reworded)
		f.wantContext(t, first+"\n\n— Since then —\n\n"+news+reworded)
	}
	run(byTask)
	end("Staging is up.\n\n" + another)
	f.wantContext(t, "Staging is up.\n\n"+another)
}

func TestARepeatThatExplainsNothingLeavesTheContext(t *testing.T) {
	f := newPlain(t)
	first := "Red is louder, blue is calmer.\n\n" + asked
	f.run(t, "claude", byOperator)
	f.run(t, "claude", drivers(t)[0].end(t, first))
	f.run(t, "claude", byTask)
	f.run(t, "claude", drivers(t)[0].end(t, asked))
	f.wantContext(t, first)
}

func TestAMessageRepeatedWholeIsShownOnce(t *testing.T) {
	f := newPlain(t)
	first := "Red is louder, blue is calmer.\n\n" + asked
	f.run(t, "claude", byOperator)
	f.run(t, "claude", drivers(t)[0].end(t, first))
	f.run(t, "claude", byTask)
	f.run(t, "claude", drivers(t)[0].end(t, first))
	f.wantContext(t, first)
}

func TestOnlyAMessageThatSaysMoreThanItsAsksExplainsThem(t *testing.T) {
	for message, more := range map[string]bool{
		asked: false,
		"**Your move:** which colour?\n- Red\n- Blue":                         false,
		"**Your move:** run it:\n```bash\nmake check\n```":                    false,
		"**Your move:**\n- merge it\n- try it":                                false,
		"**Your move:**\n- merge it\n\nNote: the migration drops the table.":  true,
		"**Your move:** run it:\n```\nmake check\n```\n```\nmake deploy\n```": true,
		"Red is louder.\n\n" + asked:                                          true,
	} {
		asks, _ := closingAsks(message)
		if got := explained(message, asks) != ""; got != more {
			t.Errorf("%q: explains = %v, want %v", message, got, more)
		}
	}
}

func TestAnAgentAskedForItsClosingLineKeepsWhatItSaidBefore(t *testing.T) {
	d := drivers(t)[0]
	f := newPlain(t)
	f.run(t, d.name, d.start)
	f.run(t, d.name, d.end(t, "Red is louder. Which one?"))
	f.run(t, d.name, goneOn(t, d.end(t, asked)))
	f.wantContext(t, "Red is louder. Which one?\n\n"+asked)
}

func TestAQuestionAskedAgainWithItsClosingLineExplainsNothing(t *testing.T) {
	d := drivers(t)[0]
	f := newPlain(t)
	f.run(t, d.name, d.start)
	f.run(t, d.name, d.end(t, "Which colour?"))
	f.run(t, d.name, goneOn(t, d.end(t, "**Your move:** Which colour?")))
	f.wantContext(t, "")
}

func TestTheFallbackCardHasTheMessageItCutShort(t *testing.T) {
	d := drivers(t)[0]
	long := strings.TrimSpace(strings.Repeat("word ", 400))
	for message, want := range map[string]string{"Shall I?": "", long: long} {
		f := newPlain(t)
		f.run(t, d.name, d.start)
		f.run(t, d.name, goneOn(t, d.end(t, message)))
		f.wantCard(t, inbox.KindStopped, "without declaring")
		f.wantContext(t, want)
	}
}
