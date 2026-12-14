package inbox

import (
	"os"
	"strings"
	"testing"
)

// screen-claude-code-done.txt and screen-codex-done.txt are `hc read` of a
// Claude Code and a Codex agent that had just finished a turn, captured from
// Herdr.
func readScreen(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAgentOutputTrimsClaudeCodeInterface(t *testing.T) {
	screen := readScreen(t, "screen-claude-code-done.txt")
	got := LastLines(AgentOutput("claude-code", screen), ScreenLines)

	lines := strings.Split(got, "\n")
	if last := lines[len(lines)-1]; last != "  Done: there's nothing you need to do." {
		t.Errorf("last line = %q, want the agent's last output", last)
	}
	for _, chrome := range []string{"context 5%", "[-]", "───", "❯", "bypass permissions", "Opus 5.5  dnbg-plugins", "Cooked for"} {
		if strings.Contains(got, chrome) {
			t.Errorf("trimmed text still has %q:\n%s", chrome, got)
		}
	}
	if !strings.Contains(got, "I waited 5 seconds and then asked the question.") {
		t.Errorf("trimmed text lost the agent's output:\n%s", got)
	}
}

func TestAgentOutputLeavesUnknownHarnessWhole(t *testing.T) {
	screen := readScreen(t, "screen-claude-code-done.txt")
	for _, app := range []string{"", "pi"} {
		if got := AgentOutput(app, screen); got != screen {
			t.Errorf("AgentOutput(%q) changed the screen", app)
		}
	}
}

func TestAgentOutputLeavesClaudeCodeScreenWithoutInputBoxWhole(t *testing.T) {
	screen := "⏺ Done.\n───────\nsome other view\n"
	if got := AgentOutput("claude-code", screen); got != screen {
		t.Errorf("got %q, want the screen unchanged", got)
	}
}

func TestAgentOutputKeepsDeeperIndentedLastOutput(t *testing.T) {
	screen := "⏺ Next steps:\n  1. Run the migration on staging, then check the\n     dashboard before merging\n\n✻ Cooked for 5s\n         [-]\nstatus line\n\n─────\n❯ \n─────\n  footer\n"
	want := "⏺ Next steps:\n  1. Run the migration on staging, then check the\n     dashboard before merging"
	if got := AgentOutput("claude-code", screen); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAgentOutputKeepsClaudeCodeReplyBlankLines(t *testing.T) {
	screen := "⏺ First paragraph.\n\n  Second paragraph.\n\n─────\n❯ \n─────\n  footer\n"
	want := "⏺ First paragraph.\n\n  Second paragraph."
	if got := LastLines(AgentOutput("claude-code", screen), ScreenLines); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLastLinesTrimsOnlyTrailingBlankLinesOfUnknownHarness(t *testing.T) {
	screen := "first\n\nsecond\n\n\n\n"
	want := "first\n\nsecond"
	if got := LastLines(AgentOutput("pi", screen), ScreenLines); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAgentOutputTrimsCodexInterface(t *testing.T) {
	screen := readScreen(t, "screen-codex-done.txt")
	got := LastLines(AgentOutput("codex", screen), ScreenLines)

	lines := strings.Split(got, "\n")
	if last := lines[len(lines)-1]; last != "  • Created hello.txt containing hi." {
		t.Errorf("last line = %q, want the agent's last output", last)
	}
	for _, chrome := range []string{"Ask Codex", "GPT-6-Luna", "for shortcuts"} {
		if strings.Contains(got, chrome) {
			t.Errorf("trimmed text still has %q:\n%s", chrome, got)
		}
	}
	if !strings.Contains(got, "• • Ready.") {
		t.Errorf("trimmed text lost the agent's output:\n%s", got)
	}
}

func TestAgentOutputDropsCodexTurnLines(t *testing.T) {
	screen := "• Done.\n\n─ Worked for 1m 05s ─────\n\n  └ Tip: try /review\n\n› Ask Codex to do anything\n\n  footer\n"
	if got := AgentOutput("codex", screen); got != "• Done." {
		t.Errorf("got %q, want %q", got, "• Done.")
	}
}

func TestAgentOutputKeepsCodexReplyLineStartingWorkedFor(t *testing.T) {
	screen := "• All done.\n  Worked for the team on X.\n\n› Ask Codex to do anything\n\n  footer\n"
	want := "• All done.\n  Worked for the team on X."
	if got := AgentOutput("codex", screen); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAgentOutputLeavesCodexPickerScreensWhole(t *testing.T) {
	for _, name := range []string{"screen-codex-question.txt", "screen-codex-permission.txt"} {
		screen := readScreen(t, name)
		if got := AgentOutput("codex", screen); got != screen {
			t.Errorf("AgentOutput changed %s, whose bottom is a picker", name)
		}
	}
}
