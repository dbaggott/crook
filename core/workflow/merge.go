// Package workflow runs dnbg-workflow's merge script, merge-pr.sh, for the
// Merge action, and turns what it prints into an `act` result.
package workflow

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/github"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
)

// ScriptsEnv names a dnbg-workflow scripts directory to use in place of the
// newest installed one.
const ScriptsEnv = "DNBG_INBOX_WORKFLOW_SCRIPTS"

// MergeScript is the script's file name in that directory.
const MergeScript = "merge-pr.sh"

// pluginCache is where Claude Code installs dnbg-workflow's versions, under
// the home directory.
var pluginCache = filepath.Join(".claude", "plugins", "cache", "dnbg", "dnbg-workflow")

// Runner runs the program at path with args and returns what it printed on
// stdout.
type Runner interface {
	Run(ctx context.Context, path string, args ...string) ([]byte, error)
}

// ExecRunner runs the program.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, path string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return out, fmt.Errorf("%s: %w: %s", filepath.Base(path), err, msg)
		}
		return out, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return out, nil
}

// Merger merges a PR by running merge-pr.sh.
type Merger struct {
	Runner Runner
	// Scripts returns the dnbg-workflow scripts directory.
	Scripts func() (string, error)
}

// NewMerger is the Merger for this machine, finding the scripts with
// FindScripts.
func NewMerger(r Runner) Merger {
	return Merger{Runner: r, Scripts: func() (string, error) {
		home, err := os.UserHomeDir()
		if err != nil && os.Getenv(ScriptsEnv) == "" {
			return "", fmt.Errorf("no home directory to find dnbg-workflow in (%w); set %s", err, ScriptsEnv)
		}
		return FindScripts(os.Getenv, home)
	}}
}

// FindScripts returns the dnbg-workflow scripts directory: $ScriptsEnv when
// it is set, otherwise the scripts of the newest version installed under
// home's plugin cache.
func FindScripts(getenv func(string) string, home string) (string, error) {
	if dir := getenv(ScriptsEnv); dir != "" {
		return dir, nil
	}
	cache := filepath.Join(home, pluginCache)
	entries, err := os.ReadDir(cache)
	if err != nil {
		return "", fmt.Errorf("no dnbg-workflow is installed (%w); install it, or set %s", err, ScriptsEnv)
	}
	var newest []int
	name := ""
	for _, e := range entries {
		v, ok := parseVersion(e.Name())
		if e.IsDir() && ok && newer(v, newest) {
			newest, name = v, e.Name()
		}
	}
	if name == "" {
		return "", fmt.Errorf("no dnbg-workflow version is installed under %s; install it, or set %s", cache, ScriptsEnv)
	}
	return filepath.Join(cache, name, "scripts"), nil
}

// parseVersion reads a version directory's name, such as 2026.12.47.
func parseVersion(name string) ([]int, bool) {
	parts := strings.Split(name, ".")
	v := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		v[i] = n
	}
	return v, true
}

func newer(v, than []int) bool {
	for i := 0; i < len(v) && i < len(than); i++ {
		if v[i] != than[i] {
			return v[i] > than[i]
		}
	}
	return len(v) > len(than)
}

// Merge runs merge-pr.sh on prURL and reports its result: ok when it merged,
// turned auto-merge on or queued a stack's merge, and an error otherwise,
// including when the PR is not ready to merge now.
func (m Merger) Merge(ctx context.Context, prURL string) inbox.ActResult {
	if !github.IsPR(prURL) {
		return failed("%q is not a pull request URL", prURL)
	}
	dir, err := m.Scripts()
	if err != nil {
		return failed("%v", err)
	}
	script := filepath.Join(dir, MergeScript)
	if _, err := os.Stat(script); err != nil {
		return failed("no dnbg-workflow merge script: %v; update dnbg-workflow, or set %s", err, ScriptsEnv)
	}
	out, err := m.Runner.Run(ctx, script, "--pr="+prURL)
	if err != nil {
		return failed("%v", err)
	}
	return result(string(out))
}

// result reads merge-pr.sh's output: its `pr=` line, if any, then its
// `result=` line.
func result(out string) inbox.ActResult {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	pr := fields("")
	if len(lines) > 1 && strings.HasPrefix(lines[0], "pr=") {
		pr = fields(lines[0])
	}
	last := lines[len(lines)-1]
	switch {
	case last == "result=MERGED":
		return ok("Merged.")
	case last == "result=AUTO-MERGE":
		return ok("Auto-merge is on: GitHub merges the PR once its required checks pass.")
	case last == "result=QUEUED":
		return ok("Merge requested: GitHub accepted the stack's merge and is still running it.")
	case last == "result=NOT-READY":
		return failed("Not merged: the PR is not ready to merge now (form %s, reason %s).", pr["form"], pr["reason"])
	case strings.HasPrefix(last, "result=ERROR "):
		return failed("Not merged: the merge script failed (%s).", fields(last)["reason"])
	}
	return failed("the merge script printed no result: %q", out)
}

// fields splits a line of space-separated key=value pairs.
func fields(line string) map[string]string {
	m := map[string]string{}
	for _, kv := range strings.Fields(line) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

func ok(msg string) inbox.ActResult {
	return inbox.ActResult{Version: inbox.ProtocolVersion, Result: inbox.ResultOK, Message: msg}
}

func failed(format string, args ...any) inbox.ActResult {
	return inbox.ActResult{Version: inbox.ProtocolVersion, Result: inbox.ResultError, Message: fmt.Sprintf(format, args...)}
}

var _ inbox.Merger = Merger{}
