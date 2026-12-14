// Package workflow is the merge performer ARCHITECTURE.md describes: it finds
// the installed one, runs its merge-command.sh to compose a merge card's
// command and its merge-pr.sh for the Merge action, and turns what they print
// into the card's command and an `act` result.
package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/github"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
)

// ScriptsEnv names a performer directory to use in place of the one setup
// recorded or the newest installed one.
const ScriptsEnv = "DNBG_INBOX_WORKFLOW_SCRIPTS"

// The performer's two scripts, by file name in its directory.
const (
	CommandScript = "merge-command.sh"
	MergeScript   = "merge-pr.sh"
)

// RecordFile is the file dnbg-workflow's setup records the performer in,
// under the user's config directory, as a JSON object whose `performer` key
// names the directory.
var RecordFile = filepath.Join("dnbg-inbox", "config.json")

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
	// A child the script leaves holding the pipes open, such as its gh, would
	// otherwise keep Output waiting past ctx's deadline.
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	// A script that exited 0 succeeded, whatever child still holds its pipes.
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState.Success() {
		return out, nil
	}
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return out, fmt.Errorf("%s: %w: %s", filepath.Base(path), err, msg)
		}
		return out, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return out, nil
}

// Performer runs the installed merge performer's scripts.
type Performer struct {
	Runner Runner
	// Scripts returns the installed performer's directory.
	Scripts func() (string, error)
}

// NewPerformer is the Performer for this machine, finding the directory with
// FindScripts.
func NewPerformer(r Runner) Performer {
	return Performer{Runner: r, Scripts: func() (string, error) {
		home, err := os.UserHomeDir()
		if err != nil && os.Getenv(ScriptsEnv) == "" {
			return "", fmt.Errorf("no home directory to find the merge performer in (%w); set %s", err, ScriptsEnv)
		}
		return FindScripts(os.Getenv, home)
	}}
}

// FindScripts returns the installed performer's directory: the one
// $ScriptsEnv names when it is set, and otherwise the first of the one setup
// recorded in RecordFile and the scripts of the newest dnbg-workflow version
// in home's plugin cache that is installed. A directory is installed when it
// holds both scripts, executable.
func FindScripts(getenv func(string) string, home string) (string, error) {
	if dir := getenv(ScriptsEnv); dir != "" {
		if err := installed(dir); err != nil {
			return "", fmt.Errorf("%s names no merge performer: %w", ScriptsEnv, err)
		}
		return dir, nil
	}
	var why []string
	for _, find := range []func(func(string) string, string) (string, error){recorded, newestCached} {
		dir, err := find(getenv, home)
		if err == nil {
			err = installed(dir)
		}
		if err == nil {
			return dir, nil
		}
		why = append(why, err.Error())
	}
	return "", fmt.Errorf("no merge performer is installed (%s); run dnbg-workflow's setup, or set %s", strings.Join(why, "; "), ScriptsEnv)
}

// installed reports why dir is not an installed performer, if it is not.
func installed(dir string) error {
	for _, name := range []string{CommandScript, MergeScript} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return fmt.Errorf("%s is not an executable file", path)
		}
	}
	return nil
}

// recorded returns the directory setup recorded in RecordFile, under
// $XDG_CONFIG_HOME, or home's .config when that is unset.
func recorded(getenv func(string) string, home string) (string, error) {
	base := getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	path := filepath.Join(base, RecordFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var record struct {
		Performer string `json:"performer"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if record.Performer == "" {
		return "", fmt.Errorf("%s names no performer", path)
	}
	return record.Performer, nil
}

// newestCached returns the scripts of the newest dnbg-workflow version in
// home's plugin cache.
func newestCached(_ func(string) string, home string) (string, error) {
	cache := filepath.Join(home, pluginCache)
	entries, err := os.ReadDir(cache)
	if err != nil {
		return "", err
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
		return "", fmt.Errorf("no dnbg-workflow version under %s", cache)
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

// Installed reports whether a performer is installed.
func (p Performer) Installed() bool {
	_, err := p.Scripts()
	return err == nil
}

// Compose runs merge-command.sh on prURL and returns the merge it composes
// from GitHub's state.
func (p Performer) Compose(ctx context.Context, prURL string) (inbox.MergeCommand, error) {
	if !github.IsPR(prURL) {
		return inbox.MergeCommand{}, fmt.Errorf("%q is not a pull request URL", prURL)
	}
	dir, err := p.Scripts()
	if err != nil {
		return inbox.MergeCommand{}, err
	}
	out, err := p.Runner.Run(ctx, filepath.Join(dir, CommandScript), "--pr="+prURL)
	// A script killed at the context's end reports only the kill, so say why.
	switch {
	case err == nil:
		return composed(string(out))
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return inbox.MergeCommand{}, fmt.Errorf("%s did not answer in time: %w", CommandScript, ctx.Err())
	case ctx.Err() != nil:
		return inbox.MergeCommand{}, fmt.Errorf("%s was stopped: %w", CommandScript, ctx.Err())
	}
	return inbox.MergeCommand{}, err
}

// commandHeader is the line merge-command.sh prints above the command.
const commandHeader = "── command ──"

// composed reads merge-command.sh's output for one PR: its `pr=` line's form
// and reason, and the lines between the command header and its `result=OK`.
func composed(out string) (inbox.MergeCommand, error) {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	last := lines[len(lines)-1]
	switch {
	case strings.HasPrefix(last, "result=ERROR "):
		return inbox.MergeCommand{}, fmt.Errorf("%s failed (%s)", CommandScript, fields(last)["reason"])
	case last != "result=OK":
		return inbox.MergeCommand{}, fmt.Errorf("%s printed no result: %q", CommandScript, out)
	}
	var mc inbox.MergeCommand
	var command []string
	in := false
	for _, l := range lines[:len(lines)-1] {
		switch {
		case in:
			command = append(command, l)
		case l == commandHeader:
			in = true
		case strings.HasPrefix(l, "pr=") && mc.Form == "":
			f := fields(l)
			mc.Form, mc.Reason = f["form"], f["reason"]
		}
	}
	mc.Command = strings.Join(command, "\n")
	switch mc.Form {
	case inbox.FormNone:
	case "plain", "auto", "after-checks", "stack":
		if mc.Command == "" {
			return inbox.MergeCommand{}, fmt.Errorf("%s printed form %s and no command", CommandScript, mc.Form)
		}
	default:
		return inbox.MergeCommand{}, fmt.Errorf("%s printed no known form: %q", CommandScript, out)
	}
	return mc, nil
}

// Merge runs merge-pr.sh on prURL and reports its result: ok when it merged,
// turned auto-merge on or queued a stack's merge, and an error otherwise,
// including when the PR is not ready to merge now.
func (p Performer) Merge(ctx context.Context, prURL string) inbox.ActResult {
	if !github.IsPR(prURL) {
		return failed("%q is not a pull request URL", prURL)
	}
	dir, err := p.Scripts()
	if err != nil {
		return failed("%v", err)
	}
	out, err := p.Runner.Run(ctx, filepath.Join(dir, MergeScript), "--pr="+prURL)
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

var _ inbox.Performer = Performer{}
