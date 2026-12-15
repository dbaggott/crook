package herdr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A stream's lines are passed on whatever their length, and its exit code
// ends it.
func TestStream(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nhead -c 200000 /dev/zero | tr '\\0' x\necho\necho \"$*\"\necho gone >&2\nexit 3\n"
	if err := os.WriteFile(filepath.Join(dir, "hc"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	var lines []string
	err := ExecRunner{}.Stream(t.Context(), func(l []byte) { lines = append(lines, strings.TrimSpace(string(l))) }, "events", "--json")
	if len(lines) != 2 || len(lines[0]) != 200000 || lines[1] != "events --json" {
		t.Errorf("got %d lines", len(lines))
	}
	if err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("err = %v, want the exit and its stderr", err)
	}
}
