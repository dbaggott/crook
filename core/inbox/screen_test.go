package inbox

import (
	"os"
	"strings"
	"testing"
)

// screen-claude-code-done.txt is `hc read` of a Claude Code agent that had
// just finished a turn, captured from Herdr.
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
	for _, app := range []string{"codex", "", "pi"} {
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
