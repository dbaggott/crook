package inbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// shownPrompt returns the page of p, a prompt from the agent's own report, that
// is on screen, as h reads it, or false when none is.
func shownPrompt(h harness, p *Prompt, screen string) (promptPage, bool) {
	if p == nil {
		return promptPage{}, false
	}
	return h.page(screen, p.Questions)
}

// fillable reports whether one Send can answer all of questions qs, which
// differ in their text and each of which h can fill in. One question with one
// answer needs no Send: its options are buttons.
func fillable(h harness, qs []PromptQuestion) bool {
	if len(qs) == 0 || len(qs) == 1 && !qs[0].MultiSelect {
		return false
	}
	return distinct(qs) && !slices.ContainsFunc(qs, func(q PromptQuestion) bool { return !h.fills(q) })
}

// distinct reports whether the questions qs differ in their text.
func distinct(qs []PromptQuestion) bool {
	texts := map[string]bool{}
	for _, q := range qs {
		if texts[squash(q.Text)] {
			return false
		}
		texts[squash(q.Text)] = true
	}
	return true
}

// promptKey is the key of the card of prompt p, whatever the card shows, so
// that it is the same card on every page of the prompt, however far that is
// filled in.
func promptKey(p Prompt) string { return KindBlocked + "-" + p.ID }

// promptCard is the card of a whole prompt, with an ask for each question.
func promptCard(p Prompt) card {
	c := card{source: SourceStatus, key: promptKey(p), prompt: p.Questions}
	for _, q := range p.Questions {
		parts := []string{q.Header, q.Text}
		for _, o := range q.Options {
			parts = append(parts, o.Label)
		}
		c.asks = append(c.asks, Ask{Key: digest(parts...), Kind: KindBlocked, Text: q.Text, Options: q.Options, MultiSelect: q.MultiSelect})
	}
	return c
}

// promptPage is the page of a prompt that a screen shows.
type promptPage struct {
	// at is the index of the page's question, or the number of questions on
	// the page that submits the prompt.
	at int
	// kept is whether the typed option keeps a text sent before, which its box
	// holds as a draft once it is open.
	kept bool
	// A question that takes several answers has a button beneath its options,
	// which goes on to the next page. The cursor is past the typed option when
	// it is on that button. In a harness that draws none it is never past it.
	drawnPicker
}

// onButton reports whether the cursor is on the button of a question that
// takes several answers.
func (p promptPage) onButton() bool { return p.ticks != nil && p.cursor > p.typed }

// box is what the page draws of its typed option, which changes with the
// draft in it.
func (p promptPage) box() string { return strings.Join(p.drawn[p.typed-1], "\n") }

// squash is s without white space.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// askAnswer is the answer to one ask: the numbers of the options chosen, or a
// text, or both where it takes several answers.
type askAnswer struct {
	options []int
	text    string
}

func (a askAnswer) empty() bool { return len(a.options) == 0 && a.text == "" }

// askAnswers returns the answer to each of asks, in order, empty for one that
// has none. It fails on an answer that does not fit its ask, which takes one
// option it has or a text, or when it takes several answers, any of its
// options, a text, or both. A blank text is none.
func askAnswers(asks []Ask, answers []Answer) ([]askAnswer, error) {
	given := make([]askAnswer, len(asks))
	for _, a := range answers {
		if strings.TrimSpace(a.Text) == "" {
			a.Text = ""
		}
		i := slices.IndexFunc(asks, func(ask Ask) bool { return ask.Key == a.Ask })
		n, ask := i+1, asks[i]
		switch {
		case !given[i].empty():
			return nil, fmt.Errorf("two answers to question %d", n)
		case !ask.MultiSelect && len(a.Options) > 1:
			return nil, fmt.Errorf("question %d takes one option, not %d", n, len(a.Options))
		case !ask.MultiSelect && len(a.Options) > 0 && a.Text != "":
			return nil, fmt.Errorf("question %d has both an option and a text, and takes one answer", n)
		}
		for _, label := range a.Options {
			o := slices.IndexFunc(ask.Options, func(o Option) bool { return o.Label == label })
			if o < 0 {
				return nil, fmt.Errorf("question %d has no option %q", n, label)
			}
			given[i].options = append(given[i].options, o+1)
		}
		given[i].text = a.Text
	}
	return given, nil
}

// promptAnswers returns the answer to each ask of item, in order. It fails
// unless every ask has one.
func promptAnswers(item Item, answers []Answer) ([]askAnswer, error) {
	given, err := askAnswers(item.Asks, answers)
	if err != nil {
		return nil, err
	}
	for i, a := range given {
		if a.empty() {
			return nil, fmt.Errorf("question %d has no answer, and the prompt takes all of them at once", i+1)
		}
		given[i].text = strings.TrimSpace(a.text)
	}
	return given, nil
}

// maxDraftKeys bounds the keys that empty a text box, each of which takes away
// a line or a line break.
const maxDraftKeys = 100

// fillPrompt answers the questions qs of the prompt on a's screen, from
// whichever of its pages that shows, and submits it. Every key goes by the
// page the screen shows then, because once the prompt is gone the same key
// does something else, and because a number pressed in a text box is typed
// into it. At any other page than the expected one it stops.
func (in *Inbox) fillPrompt(ctx context.Context, a agent, qs []PromptQuestion, answers []askAnswer) error {
	h := harnessOf(a.harness())
	f := promptFill{in: in, ctx: ctx, a: a, h: h, keys: h.keys(), qs: qs}
	answered, err := f.run(answers)
	if err == nil {
		return nil
	}
	name := func(from, to int) string {
		var names []string
		for i := from; i < to; i++ {
			names = append(names, fmt.Sprintf("%d (%s)", i+1, qs[i].Text))
		}
		if names == nil {
			return "none"
		}
		return strings.Join(names, ", ")
	}
	return fmt.Errorf("the prompt was not submitted. Answered: %s. Not answered: %s. %w", name(0, answered), name(answered, len(qs)), err)
}

// promptFill is one fillPrompt, and the page it last saw.
type promptFill struct {
	in   *Inbox
	ctx  context.Context
	a    agent
	h    harness
	keys promptKeys
	qs   []PromptQuestion
	page promptPage
}

// run returns how many questions it answered.
func (f *promptFill) run(answers []askAnswer) (answered int, err error) {
	if err := f.await("a page of the prompt", func(promptPage) bool { return true }); err != nil {
		return 0, err
	}
	for f.page.at > 0 {
		if err := f.leaveBox(); err != nil {
			return 0, err
		}
		if err := f.press(f.keys.back, f.page.at-1); err != nil {
			return 0, err
		}
	}
	for i, a := range answers {
		if err := f.answer(a); err != nil {
			return i, err
		}
	}
	if !f.submits(len(f.qs)) {
		if err := f.a.terminal().Keys(f.ctx, f.a.seen, f.keys.submit); err != nil {
			return len(answers), err
		}
	}
	err = f.in.awaitScreen(f.ctx, f.a, func(screen string) bool {
		_, shown := f.h.page(screen, f.qs)
		return !shown
	})
	if err != nil {
		return len(answers), fmt.Errorf("the prompt did not go from the agent's screen: %w", err)
	}
	return len(answers), nil
}

// answer answers the question on the page and goes on to the next one. A draft
// in its text box goes first, also when the answer is an option, with which
// Claude Code would send the draft as a note.
func (f *promptFill) answer(a askAnswer) error {
	next := f.page.at + 1
	if f.page.draft {
		if err := f.emptyBox(); err != nil {
			return err
		}
	}
	if f.page.ticks != nil {
		return f.answerSeveral(a)
	}
	if len(a.options) > 0 {
		if err := f.leaveBox(); err != nil {
			return err
		}
		return f.goOn(strconv.Itoa(a.options[0]), next)
	}
	if err := f.openBox(); err != nil {
		return err
	}
	return f.sendOn(a.text, next)
}

// submits reports whether going on to page next submits the prompt: there is
// no page after the only question, nor after the last one of a harness with no
// page that submits.
func (f *promptFill) submits(next int) bool {
	return next == len(f.qs) && (len(f.qs) == 1 || f.keys.submit == "")
}

// goOn presses key, which goes on to page next or submits the prompt.
func (f *promptFill) goOn(key string, next int) error {
	if f.submits(next) {
		return f.a.terminal().Keys(f.ctx, f.a.seen, key)
	}
	return f.press(key, next)
}

// sendOn sends text in the open text box, which goes on as goOn does.
func (f *promptFill) sendOn(text string, next int) error {
	if err := f.a.terminal().Answer(f.ctx, f.a.seen, text); err != nil || f.submits(next) {
		return err
	}
	return f.await(f.name(next), func(p promptPage) bool { return p.at == next })
}

// openBox opens the page's text box and empties it, also when it looks empty:
// a harness may draw only the last lines of a draft, and those can be blank.
func (f *promptFill) openBox() error {
	if !f.page.open {
		// A number is text in a box that is open.
		if err := f.do([]string{strconv.Itoa(f.page.typed)}, "an open text box", func(p promptPage) bool { return p.open }); err != nil {
			return err
		}
	}
	if err := f.do(f.keys.clear, "an open text box", func(p promptPage) bool { return p.open }); err != nil {
		return err
	}
	return f.emptyBox()
}

// answerSeveral answers the question on the page, which takes several answers
// and whose text box holds no draft. A number ticks an option or takes its
// tick away, so it presses those alone whose tick is not as a has it. In a
// harness with a button, a text sent in the box ticks it and moves the cursor
// there.
func (f *promptFill) answerSeveral(a askAnswer) error {
	if err := f.leaveBox(); err != nil {
		return err
	}
	want := make([]bool, len(f.page.ticks))
	for _, o := range a.options {
		want[o-1] = true
	}
	for i := range want {
		if f.page.ticks[i] == want[i] {
			continue
		}
		ticks := slices.Clone(f.page.ticks)
		ticks[i] = want[i]
		if err := f.do([]string{strconv.Itoa(i + 1)}, "the options ticked as chosen", func(p promptPage) bool { return slices.Equal(p.ticks, ticks) }); err != nil {
			return err
		}
	}
	next := f.page.at + 1
	if !f.keys.button {
		if a.text != "" || f.page.kept {
			if err := f.openBox(); err != nil {
				return err
			}
		} else if f.page.cursor == f.page.typed {
			// There confirm would open the text box.
			if err := f.moveTo(f.page.typed - 1); err != nil {
				return err
			}
		}
		if !slices.Equal(f.page.ticks, want) {
			return errOtherTicks
		}
		if a.text != "" {
			return f.sendOn(a.text, next)
		}
		return f.goOn(f.keys.confirm, next)
	}
	if a.text != "" {
		if err := f.moveTo(f.page.typed); err != nil {
			return err
		}
		if f.page.draft {
			return errors.New("the text box in the agent's terminal is not empty")
		}
		if err := f.a.terminal().Answer(f.ctx, f.a.seen, a.text); err != nil {
			return err
		}
		want[f.page.typed-1] = true
		at := f.page.at
		if err := f.await("the text in its box", func(p promptPage) bool { return p.at == at && p.draft && p.onButton() }); err != nil {
			return err
		}
	}
	if err := f.moveTo(f.page.typed + 1); err != nil {
		return err
	}
	if !slices.Equal(f.page.ticks, want) {
		return errOtherTicks
	}
	return f.goOn(f.keys.confirm, next)
}

var errOtherTicks = errors.New("the options ticked in the agent's terminal are not the ones chosen")

// moveTo moves the cursor to option n of the page, or past the typed one to
// its button.
func (f *promptFill) moveTo(n int) error {
	for f.page.cursor != n {
		key, to := f.keys.down, f.page.cursor+1
		if f.page.cursor > n {
			key, to = f.keys.up, f.page.cursor-1
		}
		if err := f.do([]string{key}, "the cursor on the next option", func(p promptPage) bool { return p.cursor == to }); err != nil {
			return err
		}
	}
	return nil
}

// emptyBox moves the cursor to the page's text box and empties it.
func (f *promptFill) emptyBox() error {
	if err := f.moveTo(f.page.typed); err != nil {
		return err
	}
	for range maxDraftKeys {
		if !f.page.draft {
			return nil
		}
		before := f.page.box()
		if err := f.do(f.keys.clear, "a shorter draft in the text box", func(p promptPage) bool { return p.open && p.box() != before }); err != nil {
			return err
		}
	}
	return errors.New("the text box could not be emptied")
}

// leaveBox moves the cursor from the page's button or out of its text box, if
// it is on either, to the options. It empties the box first: a key that leaves
// it moves within a draft of several lines.
func (f *promptFill) leaveBox() error {
	if f.page.onButton() {
		if err := f.moveTo(f.page.typed); err != nil {
			return err
		}
	}
	if !f.page.open {
		return nil
	}
	if f.page.draft {
		if err := f.emptyBox(); err != nil {
			return err
		}
	}
	return f.do([]string{f.keys.leave}, "a closed text box", func(p promptPage) bool { return !p.open })
}

// do presses keys and waits for the same page in the state want asks for, which
// what names.
func (f *promptFill) do(keys []string, what string, want func(promptPage) bool) error {
	if err := f.a.terminal().Keys(f.ctx, f.a.seen, keys...); err != nil {
		return err
	}
	at := f.page.at
	return f.await(what, func(p promptPage) bool { return p.at == at && want(p) })
}

// press presses key and waits for page at.
func (f *promptFill) press(key string, at int) error {
	if err := f.a.terminal().Keys(f.ctx, f.a.seen, key); err != nil {
		return err
	}
	return f.await(f.name(at), func(p promptPage) bool { return p.at == at })
}

func (f *promptFill) name(at int) string {
	if at == len(f.qs) {
		return "the page that submits the answers"
	}
	return fmt.Sprintf("question %d", at+1)
}

// await waits for a page that want accepts, which what names, and keeps it.
func (f *promptFill) await(what string, want func(promptPage) bool) error {
	err := f.in.awaitScreen(f.ctx, f.a, func(screen string) bool {
		p, ok := f.h.page(screen, f.qs)
		if !ok || !want(p) {
			return false
		}
		f.page = p
		return true
	})
	if err != nil {
		return fmt.Errorf("the agent's terminal did not show %s: %w", what, err)
	}
	return nil
}
