// Package selfupgrade upgrades crook by the route that installed the running
// copy, brew or the curl installer, and then runs the new build's
// `crook setup`, so that the mod and the server match it.
package selfupgrade

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/dbaggott/crook/core/setup"
)

const (
	// Formula is the Homebrew formula crook's releases publish.
	Formula = "dbaggott/tap/crook"
	// LatestRelease redirects to the page of the latest release's tag.
	LatestRelease = "https://github.com/dbaggott/crook/releases/latest"
)

// Installer is the URL of the curl installer at a release's tag.
func Installer(tag string) string {
	return "https://raw.githubusercontent.com/dbaggott/crook/" + tag + "/install.sh"
}

const routes = "crook self-upgrade upgrades a copy installed by brew (brew install " + Formula + ") " +
	"or by the curl installer into a folder you can write; reinstall crook one of those ways, " +
	"as README.md's Install says"

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// Env is the machine the upgrade works on, passed in so a test can give it
// fake commands and a fake release server.
type Env struct {
	// Version is the running build's.
	Version string
	// Executable is the running crook's path, symlinks unresolved.
	Executable string
	// LoginPath is the login shell's PATH, where brew and the upgraded
	// crook are found.
	LoginPath string
	// Environ is the environment the programs it runs start from.
	Environ []string
	// LatestRelease redirects to the page of the latest release's tag.
	LatestRelease string
	// Installer is the URL of the curl installer at a release's tag.
	Installer func(tag string) string
	HTTP      *http.Client
	// The programs it runs read Stdin and write to Out and Err, so that the
	// operator sees their progress and can answer setup's questions.
	Stdin io.Reader
	Out   io.Writer
	Err   io.Writer
}

// route is how the running copy was installed: by the Homebrew whose prefix
// is brewPrefix, or by the curl installer into prefix's bin folder.
type route struct {
	brewPrefix string
	prefix     string
}

// Run upgrades crook and runs the new build's setup, returning setup's exit
// code, or 1 when the upgrade could not be made.
func Run(ctx context.Context, env Env) int {
	failed := func(err error) int {
		fmt.Fprintf(env.Err, "crook self-upgrade: %v\n", err)
		return 1
	}
	exe, err := filepath.EvalSymlinks(env.Executable)
	if err != nil {
		return failed(err)
	}
	r, err := env.route(exe)
	if err != nil {
		return failed(err)
	}
	crook, err := env.loginCrook(exe)
	if err != nil {
		return failed(err)
	}
	if r.brewPrefix != "" {
		err = env.brewUpgrade(ctx, r.brewPrefix)
	} else {
		err = env.reinstall(ctx, r.prefix)
	}
	if err != nil {
		return failed(err)
	}
	// The running process is the old build, carrying the old mod; the crook
	// on the login shell's PATH now leads to the upgraded copy.
	fmt.Fprintf(env.Out, "crook self-upgrade: running %s setup\n", crook)
	code, err := env.run(ctx, nil, crook, "setup")
	if err != nil {
		return failed(err)
	}
	return code
}

// loginCrook is the crook on the login shell's PATH, which setup runs as
// (D10), when it is the running copy exe, so that the setup after the
// upgrade is the upgraded build's.
func (env Env) loginCrook(exe string) (string, error) {
	crook, ok := setup.Look(env.LoginPath, "crook")
	if !ok {
		return "", errors.New("crook is not on your login shell's PATH; put the folder it is in on that PATH and run crook self-upgrade again")
	}
	resolved, err := filepath.EvalSymlinks(crook)
	if err != nil {
		return "", err
	}
	if resolved != exe {
		return "", fmt.Errorf("this crook (%s) is not the one on your login shell's PATH (%s), whose setup would run after the upgrade; run %s self-upgrade, or put this one's folder first on that PATH", exe, crook, crook)
	}
	return crook, nil
}

// route is how exe, the running copy with its symlinks resolved, was
// installed.
func (env Env) route(exe string) (route, error) {
	if !releaseVersion.MatchString(env.Version) {
		return route{}, fmt.Errorf("this crook is a %s build, not a release; %s", env.Version, routes)
	}
	if brewPrefix, _, ok := strings.Cut(exe, "/Cellar/crook/"); ok {
		return route{brewPrefix: brewPrefix}, nil
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) != "bin" {
		return route{}, fmt.Errorf("%s is not in a bin folder; %s", exe, routes)
	}
	if unix.Access(dir, unix.W_OK) != nil {
		return route{}, fmt.Errorf("you cannot write to %s; %s", dir, routes)
	}
	return route{prefix: filepath.Dir(dir)}, nil
}

// brewUpgrade upgrades crook through the brew of the Homebrew at prefix, the
// one that installed it, which need not be the first on PATH.
func (env Env) brewUpgrade(ctx context.Context, prefix string) error {
	brew, ok := setup.Look(filepath.Join(prefix, "bin"), "brew")
	if !ok {
		return fmt.Errorf("this crook was installed by the Homebrew in %s, but %s is not there", prefix, filepath.Join(prefix, "bin", "brew"))
	}
	fmt.Fprintf(env.Out, "crook self-upgrade: running brew upgrade %s\n", Formula)
	// brew updates its taps once a day before an upgrade by default, so a
	// release from the last day would not be seen; 0 makes it update now.
	code, err := env.run(ctx, []string{"HOMEBREW_AUTO_UPDATE_SECS=0"}, brew, "upgrade", Formula)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("brew upgrade %s exited %d", Formula, code)
	}
	return nil
}

// reinstall runs the curl installer of the latest release into prefix, so
// that it replaces the running copy rather than adding another.
func (env Env) reinstall(ctx context.Context, prefix string) error {
	tag, err := env.latestTag(ctx)
	if err != nil {
		return err
	}
	if tag == "v"+env.Version {
		fmt.Fprintf(env.Out, "crook self-upgrade: crook %s is the latest release\n", env.Version)
		return nil
	}
	script, err := env.get(ctx, env.Installer(tag))
	if err != nil {
		return fmt.Errorf("could not download the installer: %w", err)
	}
	fmt.Fprintf(env.Out, "crook self-upgrade: upgrading crook %s to %s in %s\n", env.Version, tag, prefix)
	// The installer is told the tag, so that it installs the release whose
	// installer it is even if another is published meanwhile.
	code, err := env.run(ctx, []string{"PREFIX=" + prefix, "CROOK_VERSION=" + tag}, "/bin/sh", "-c", script)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("the installer exited %d", code)
	}
	return nil
}

// latestTag follows the latest-release redirect to the tag it names.
func (env Env) latestTag(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, env.LatestRelease, nil)
	if err != nil {
		return "", err
	}
	resp, err := env.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not find the latest release: %w", err)
	}
	_ = resp.Body.Close()
	tag := filepath.Base(resp.Request.URL.Path)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(tag, "v") || !releaseVersion.MatchString(tag[1:]) {
		return "", fmt.Errorf("could not find the latest release: %s led to %s (%s)", env.LatestRelease, resp.Request.URL, resp.Status)
	}
	return tag, nil
}

func (env Env) get(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := env.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

// run runs the program at path with env.Environ, and vars in place of the
// same variables there, at the operator's terminal. Its error is for a
// program that could not be started; one that ran returns its exit code.
func (env Env) run(ctx context.Context, vars []string, path string, args ...string) (int, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = slices.DeleteFunc(slices.Clone(env.Environ), func(kv string) bool {
		return slices.ContainsFunc(vars, func(v string) bool {
			name, _, _ := strings.Cut(v, "=")
			return strings.HasPrefix(kv, name+"=")
		})
	})
	cmd.Env = append(cmd.Env, vars...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = env.Stdin, env.Out, env.Err
	err := cmd.Run()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("could not run %s: %w", path, err)
	}
	return 0, nil
}
