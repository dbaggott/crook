// Package setup installs crook on this machine: it checks that the core is on
// the login shell's PATH and that its parts read one state folder, writes out the mod this build carries, links it into
// Herdr's mods folder, docks it and sets up banners, sets up the server for a
// phone, or restarts the one set up before, and installs crook's hooks in the
// agent harnesses here. Every step is safe to repeat, so it is run again after
// each upgrade. Status reports what is there, changing nothing.
package setup

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Options are the choices `crook setup` takes.
type Options struct {
	// Layout is the Herdr layout to dock the mod in.
	Layout string
	// Dev, when set, is a crook source tree whose mod is linked in place of
	// the one this build carries, and no version is stamped.
	Dev string
	// Phone, when set, is whether to have the server for a phone here,
	// whatever was answered before. Setting it up records this machine's
	// Tailscale login as the operator's, runs `crook serve` as a service and
	// publishes it on the tailnet.
	Phone *bool
	// Hooks, when set, is whether to have crook's hooks in the agent harnesses
	// here, whatever was answered before.
	Hooks *bool
}

// Env is the machine setup works on, passed in so a test can give it a
// temporary home, fake commands and another OS.
type Env struct {
	// OS is runtime.GOOS on a real run.
	OS     string
	Getenv func(string) string
	Home   string
	// Version is this build's, stamped into the mod it writes.
	Version string
	// Executable is the running crook.
	Executable string
	// LoginPath is the login shell's PATH, which Herdr runs programs with
	// when it is started from the Dock or Finder.
	LoginPath string
	// Shell is the login shell.
	Shell string
	// Mod is the mod this build carries.
	Mod    fs.FS
	Runner Runner
	// HTTP asks the server on localhost whether it is up.
	HTTP *http.Client
	// Ask asks the operator a yes-or-no question, or is nil when setup is
	// not run where they can answer.
	Ask func(question string) (yes, answered bool)
	Out io.Writer
	Err io.Writer
}

// Result is what a program run by a Runner printed and how it exited.
type Result struct {
	Stdout, Stderr string
	Code           int
}

// Runner runs the program at path. Its error is for a program that could
// not be started; one that ran and failed is a Result with a nonzero Code.
type Runner interface {
	Run(ctx context.Context, path string, args ...string) (Result, error)
}

// ExecRunner runs programs for real.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, path string, args ...string) (Result, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		res.Code = exit.ExitCode()
		return res, nil
	}
	return res, err
}

// TerminalAsk asks on out and reads the answer from in, a line that starts
// with y or Y being a yes and any other a no. The end of in is no answer.
func TerminalAsk(in io.Reader, out io.Writer) func(string) (yes, answered bool) {
	lines := bufio.NewReader(in)
	return func(question string) (yes, answered bool) {
		fmt.Fprintf(out, "crook setup: %s [y/N] ", question)
		line, _ := lines.ReadString('\n')
		return strings.HasPrefix(strings.TrimSpace(strings.ToLower(line)), "y"), line != ""
	}
}

// LoginPath asks the login shell for its PATH.
func LoginPath(ctx context.Context, r Runner, shell string) (string, error) {
	return loginVariable(ctx, r, "PATH", shell)
}

// loginVariable is the variable name of a login shell, which command starts.
// It reads the value between markers, so that what the shell's startup files
// print is not taken for part of it.
func loginVariable(ctx context.Context, r Runner, name string, command ...string) (string, error) {
	args := append(command[1:len(command):len(command)], "-lc", `printf '\n<value>%s</value>\n' "$`+name+`"`)
	res, err := r.Run(ctx, command[0], args...)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(res.Stdout) {
		line = strings.TrimRight(line, "\n")
		if v, ok := strings.CutPrefix(line, "<value>"); ok {
			if v, ok := strings.CutSuffix(v, "</value>"); ok {
				return v, nil
			}
		}
	}
	return "", fmt.Errorf("%s printed no %s (exit %d)", command[len(command)-1], name, res.Code)
}

// Run sets this machine up, prints its Status, and returns the exit code: 0
// when every step is done, 1 when one is left, each having printed what to do.
func Run(ctx context.Context, env Env, opts Options) int {
	s := &run{Env: env, opts: opts}
	s.setUp(ctx)
	fmt.Fprintln(s.Out)
	Status(ctx, env)
	if s.left {
		return 1
	}
	return 0
}

type run struct {
	Env
	opts Options
	left bool
}

func (s *run) say(format string, args ...any) {
	fmt.Fprintf(s.Out, "crook setup: "+format+"\n", args...)
}

// todo reports a step left for the operator, with what to do about it.
func (s *run) todo(format string, args ...any) {
	fmt.Fprintf(s.Err, "crook setup: TODO: "+format+"\n", args...)
	s.left = true
}

func (s *run) getenv(key, fallback string) string {
	if v := s.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// look finds an executable on the login shell's PATH.
func (s *run) look(name string) (string, bool) {
	return Look(s.LoginPath, name)
}

// Look finds the executable name in the folders of path, a PATH value.
func Look(path, name string) (string, bool) {
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		if p := filepath.Join(dir, name); isExecutable(p) {
			return p, true
		}
	}
	return "", false
}

func isExecutable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0
}

func (s *run) appHome() string {
	return s.getenv("HERDR_APP_HOME", filepath.Join(s.Home, ".config", "herdr-app"))
}

func (s *run) setUp(ctx context.Context) {
	s.checkCore()
	if _, err := s.herdrCore(ctx); err != nil {
		s.todo("%v", err)
	}
	s.setUpHerdr(ctx)
	s.setUpServer(ctx)
	for _, other := range s.otherStateFolders(ctx) {
		s.todo("%s", other)
	}
	s.setUpHooks()
}

// herdrTimeout is how long Herdr may take to list its terminals.
const herdrTimeout = 3 * time.Second

// herdrCore reports whether Herdr's hc is on the login shell's PATH, and fails
// when it is and can't read Herdr.
func (s *run) herdrCore(ctx context.Context) (here bool, err error) {
	hc, here := s.look("hc")
	if !here {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, herdrTimeout)
	defer cancel()
	err = failure(s.Runner.Run(ctx, hc, "ls", "--json"))
	if ctx.Err() != nil {
		err = fmt.Errorf("no answer in %v", herdrTimeout)
	}
	if err != nil {
		return true, fmt.Errorf("Herdr can't be read: hc ls: %w", err)
	}
	return true, nil
}

// setUpHerdr installs the mod, docks it and sets up its banners, where
// Herdr's app is installed.
func (s *run) setUpHerdr(ctx context.Context) {
	app := s.herdrApp()
	// The mod runs herdr-app to show an agent from a banner's click.
	herdrApp, onPath := s.look("herdr-app")
	if !s.herdrInstalled(app, onPath) {
		return
	}
	if !onPath {
		s.todo("herdr-app is not on your login shell's PATH; put it there and run crook setup again")
		return
	}
	if !s.installMod(ctx, herdrApp) {
		return
	}
	if err := s.dock(ctx, herdrApp, s.opts.Layout); err != nil {
		s.todo("docking failed: %v; run: %s", err, s.rerun())
	} else if err := s.herdr(ctx, herdrApp, "layout.switch", map[string]string{"name": s.opts.Layout}); err != nil {
		s.say("could not switch Herdr to the layout %s (%v); open it in Herdr", s.opts.Layout, err)
	}
	bannersFor(s.OS).setUp(ctx, s, app)
}

// herdrHere is herdrInstalled, asking nobody.
func (s *run) herdrHere() bool {
	_, onPath := s.look("herdr-app")
	quiet := *s
	quiet.Ask = nil
	return quiet.herdrInstalled(s.herdrApp(), onPath)
}

// herdrInstalled reports whether Herdr's app is installed, given app, the
// folder it is installed in by default, and whether herdr-app is on the login
// shell's PATH. On macOS that is its bundle. On Linux, where it may be
// installed elsewhere, it is either of those, and failing both, the
// operator's answer when setup can ask.
func (s *run) herdrInstalled(app string, onPath bool) bool {
	if fi, err := os.Stat(app); err == nil && fi.IsDir() {
		return true
	}
	if s.OS == "darwin" {
		return false
	}
	if onPath || s.Ask == nil {
		return onPath
	}
	yes, _ := s.Ask(fmt.Sprintf("Herdr's app is not in %s, and herdr-app is not on your login shell's PATH. Is Herdr's app installed on this computer?", app))
	return yes
}

// herdrApp is the folder Herdr's app is looked for in.
func (s *run) herdrApp() string { return s.getenv("CROOK_HERDR_APP", s.herdrAppDefault()) }

// herdrAppDefault is the folder Herdr's app is installed in: its bundle on
// macOS, and on Linux the folder its installer puts it in, which is there
// whether or not the installer's herdr-app link is on the login shell's PATH.
func (s *run) herdrAppDefault() string {
	if s.OS == "darwin" {
		return "/Applications/Herdr.app"
	}
	return filepath.Join(s.dataHome(), "herdr-app")
}

func (s *run) dataHome() string {
	return s.getenv("XDG_DATA_HOME", filepath.Join(s.Home, ".local", "share"))
}

// rerun is the command that runs this setup again.
func (s *run) rerun() string {
	cmd := "crook setup"
	if s.opts.Dev != "" {
		cmd += " --dev " + s.opts.Dev
	}
	if s.opts.Layout != DefaultLayout {
		cmd += " --layout " + s.opts.Layout
	}
	if s.opts.Phone != nil {
		cmd += map[bool]string{true: " --phone", false: " --no-phone"}[*s.opts.Phone]
	}
	if s.opts.Hooks != nil {
		cmd += map[bool]string{true: " --hooks", false: " --no-hooks"}[*s.opts.Hooks]
	}
	return cmd
}

// DefaultLayout is the Herdr layout the mod is docked in unless another is
// named.
const DefaultLayout = "crook"

// checkCore reports, as steps left, what the core lacks.
func (s *run) checkCore() {
	for _, lack := range s.coreLacks() {
		s.todo("%s", lack)
	}
}

// coreLacks is what the core needs on the login shell's PATH and does not
// have there: Herdr, started from the Dock, runs crook and gh from there.
// What setup writes names that crook, not the running one, which under brew
// can be a versioned path an upgrade removes.
func (s *run) coreLacks() []string {
	var lacks []string
	if crook, ok := s.look("crook"); !ok {
		lacks = append(lacks, "crook is not on your login shell's PATH; put the folder it is in on that PATH and run crook setup again")
	} else if !sameFile(crook, s.Executable) {
		lacks = append(lacks, fmt.Sprintf("this crook (%s) is not the one on your login shell's PATH (%s); run %s setup, or put this one's folder first on that PATH", s.Executable, crook, crook))
	}
	if _, ok := s.look("gh"); !ok {
		lacks = append(lacks, "gh is not on your login shell's PATH; cards about pull requests need it")
	}
	return lacks
}

// sameFile compares by file, not path: the running binary's path may or may
// not have its links resolved, depending on the OS.
func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// installMod writes the mod out, or finds the --dev one, and links it from
// Herdr's mods folder. False when nothing was linked.
func (s *run) installMod(ctx context.Context, herdrApp string) bool {
	target, err := s.modFolder()
	if err != nil {
		s.todo("%v", err)
		return false
	}
	link := s.modLink()
	mods := filepath.Dir(link)
	if fi, err := os.Lstat(link); err == nil && fi.Mode()&fs.ModeSymlink == 0 {
		s.todo("%s is not a symlink; move it away and run crook setup again", link)
		return false
	}
	old, _ := os.Readlink(link)
	// Removed and made again, rather than changed, so the link is new and
	// Herdr reloads the mod.
	if err := os.MkdirAll(mods, 0o755); err != nil {
		s.todo("could not make %s: %v", mods, err)
		return false
	}
	if err := os.Remove(link); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.todo("could not replace %s: %v", link, err)
		return false
	}
	if err := os.Symlink(target, link); err != nil {
		s.todo("could not link %s: %v", link, err)
		return false
	}
	s.say("linked %s -> %s", link, target)
	// Herdr reports a mod whose link moved as missing until the layout is
	// switched away and back; setUpHerdr switches back.
	if old != "" && old != target {
		_, _ = s.Runner.Run(ctx, herdrApp, "do", "layout.switch", `{"name":"main"}`)
	}
	return true
}

// modFolder is the folder the mods-folder link points at: the --dev tree's
// mod, or this build's, written out and stamped with its version.
func (s *run) modFolder() (string, error) {
	if s.opts.Dev != "" {
		dir, err := filepath.Abs(filepath.Join(s.opts.Dev, "surfaces", "herdr-mod"))
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(filepath.Join(dir, "mod.json")); err != nil {
			return "", fmt.Errorf("%s has no mod.json, so --dev %s is not a crook source tree", dir, s.opts.Dev)
		}
		return dir, nil
	}
	dir := s.modCopy()
	if err := writeMod(s.Mod, s.Version, dir); err != nil {
		return "", fmt.Errorf("could not write the mod to %s: %v", dir, err)
	}
	s.say("wrote the mod of crook %s to %s", s.Version, dir)
	return dir, nil
}

// modLink is where Herdr's mods folder links the mod from.
func (s *run) modLink() string { return filepath.Join(s.appHome(), "mods", "crook") }

// modCopy is where setup writes this build's mod.
func (s *run) modCopy() string { return filepath.Join(s.dataHome(), "crook", "herdr-mod") }

// StampFile is the file, beside mod.json, holding the version of the crook
// that wrote the mod out.
const StampFile = "version"

// writeMod replaces dir with mod and its stamp. It writes them beside dir
// first, so that dir is never half written.
func writeMod(mod fs.FS, version, dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".herdr-mod-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	err = fs.WalkDir(mod, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		to := filepath.Join(tmp, filepath.FromSlash(path))
		if d.IsDir() {
			return os.Mkdir(to, 0o755)
		}
		b, err := fs.ReadFile(mod, path)
		if err != nil {
			return err
		}
		return os.WriteFile(to, b, 0o644)
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, StampFile), []byte(version+"\n"), 0o644); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}
