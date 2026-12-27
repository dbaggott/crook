package inbox

// harness is the definition of one agent harness: what the inbox reads of its
// screen, and the keys it presses there. Shared code asks it for what differs
// between harnesses, and never compares their names. A definition embeds
// noHarness for every answer it does not give itself.
type harness interface {
	// picker is how the harness draws a picker, or nil when none is read.
	picker() *pickerLayout
	// fills reports whether Send can fill in question q of a prompt.
	fills(q PromptQuestion) bool
	// page returns the page of the prompt with questions qs that screen shows,
	// or false when it shows none that the harness can tell.
	page(screen string, qs []PromptQuestion) (promptPage, bool)
	// keys are the keys that fill in a prompt.
	keys() promptKeys
	// quitKey is the key that, pressed again until the harness ends, quits it
	// at its prompt, for a harness that leaves the terminal unusable for the
	// shell when SIGTERM ends it, and empty for any other.
	quitKey() string
	// ownsCommands reports whether a command that the operator runs in the
	// harness itself is a process that process.Table's StartedSince finds, which
	// takes a harness seen to do so: one with a server can run it anywhere.
	ownsCommands() bool
}

// promptKeys are the names of the keys, besides an option's number, that fill
// in a prompt.
type promptKeys struct {
	// back goes to the page before. up and down move the cursor between
	// options. leave leaves an open text box for the options, as it does the
	// button of a question that takes several answers. confirm goes on from a
	// question that takes several answers. submit submits the prompt from the
	// page that does, and is empty for a harness with no such page, where the
	// last answer submits it.
	back, up, down, leave, confirm, submit string
	// clear are pressed in turn to take one line or more out of an open text box
	// whose cursor is at its end.
	clear []string
	// button is whether a question that takes several answers has a button
	// beneath its options that goes on, where the cursor also goes once a text
	// is sent. Without one, confirm goes on from any of its options, and a sent
	// text goes on by itself.
	button bool
}

// noHarness is the default definition: it draws no picker that is read, and
// Send fills in none of its prompts.
type noHarness struct{}

func (noHarness) picker() *pickerLayout                            { return nil }
func (noHarness) fills(PromptQuestion) bool                        { return false }
func (noHarness) page(string, []PromptQuestion) (promptPage, bool) { return promptPage{}, false }
func (noHarness) keys() promptKeys                                 { return promptKeys{} }
func (noHarness) quitKey() string                                  { return "" }
func (noHarness) ownsCommands() bool                               { return false }

// pickerHarness is a harness of which the inbox reads pickers and no other
// screen, with its quit key, if it needs one.
type pickerHarness struct {
	noHarness
	layout *pickerLayout
	quit   string
}

func (h pickerHarness) picker() *pickerLayout { return h.layout }
func (h pickerHarness) quitKey() string       { return h.quit }

// harnesses are the definitions of the harnesses the inbox knows, keyed by the
// app an agent's status names.
var harnesses = map[string]harness{
	"claude-code": claudeCode{},
	// SIGTERM ends Codex with the terminal still in raw mode (observed with
	// Codex 0.179.0).
	"codex":       pickerHarness{layout: &codexPicker, quit: "ctrl+c"},
	"antigravity": antigravity{},
	"opencode":    pickerHarness{layout: &openCodePicker},
}

// harnessOf is the definition of the harness of an agent whose status names
// app.
func harnessOf(app string) harness {
	if h, ok := harnesses[app]; ok {
		return h
	}
	return noHarness{}
}
