package setup

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A bannerBackend sets up what the mod posts its banners through on one OS.
type bannerBackend interface {
	// setUp sets it up, given Herdr's app.
	setUp(ctx context.Context, s *run, herdrApp string)
}

func bannersFor(goos string) bannerBackend {
	switch goos {
	case "darwin":
		return macNotifier{}
	case "linux":
		return crookNotify{}
	}
	return noBanners{goos: goos}
}

// noBanners is an OS whose banners crook does not set up yet.
type noBanners struct{ goos string }

func (b noBanners) setUp(_ context.Context, s *run, _ string) {
	s.say("banners on %s are not set up yet", b.goos)
}

// crookNotify is `crook notify`, which posts through the desktop's
// notification service on the session bus. It is part of crook, so there is
// nothing to install: setup posts a test notification, which shows whether a
// notification service answers.
type crookNotify struct{}

func (crookNotify) setUp(ctx context.Context, s *run, _ string) {
	res, err := s.Runner.Run(ctx, s.Executable, "notify", "post", "--group", testGroup,
		"--title", "Crook", "--message", testMessage)
	switch {
	case err != nil:
		s.todo("the test notification failed: %v", err)
	case res.Code == 0:
		s.say("posted a test notification")
	default:
		s.todo("no banners: %s", strings.TrimSpace(res.Stderr))
	}
}

const (
	testGroup   = "crook-notifier-test"
	testMessage = "Banners for new inbox cards will look like this."
)

// macNotifier is ~/Applications/Crook.app, a copy of Homebrew's
// terminal-notifier.app carrying its own bundle id, name and Herdr's icon,
// so its banners show Herdr's icon and get their own "Crook" entry in System
// Settings → Notifications. One copy per Mac: macOS resolves a banner's
// click, and its permission, by the bundle id.
type macNotifier struct{}

const (
	notifierID = "app.dnbg.crook.notifier"
	// The terminal-notifier Info.plist the copy was made from, kept in the
	// copy to tell when terminal-notifier has changed since.
	notifierSource  = "terminal-notifier-Info.plist"
	installNotifier = "brew install terminal-notifier && crook setup"
)

func (macNotifier) setUp(ctx context.Context, s *run, herdrApp string) {
	app := filepath.Join(s.Home, "Applications", "Crook.app")
	src, ok := s.terminalNotifier(ctx)
	if !ok {
		s.todo("for banners, run: %s", installNotifier)
		return
	}
	icon := filepath.Join(herdrApp, "Contents", "Resources", "Herdr.icns")
	if _, err := os.Stat(icon); err != nil {
		s.todo("for banners, Herdr's icon is needed, and %s has none; reinstall Herdr, then run crook setup", herdrApp)
		return
	}
	resources := filepath.Join(app, "Contents", "Resources")
	if sameContents(filepath.Join(src, "Contents", "Info.plist"), filepath.Join(resources, notifierSource)) &&
		sameContents(icon, filepath.Join(resources, "Herdr.icns")) {
		s.say("the banner notifier is installed")
		return
	}
	if err := buildNotifier(ctx, s.Runner, src, icon, app); err != nil {
		// A half-made copy would pass for a current one on the next run.
		_ = os.RemoveAll(app)
		s.todo("could not make the banner notifier: %v; run crook setup again", err)
		return
	}
	s.say("installed %s", app)
	res, err := s.Runner.Run(ctx, filepath.Join(app, "Contents", "MacOS", "terminal-notifier"),
		"-title", "Crook", "-message", testMessage, "-group", testGroup)
	switch {
	case err != nil:
		s.todo("the test banner failed: %v", err)
	case res.Code == 0:
		s.say("posted a test banner")
	case res.Code == 3:
		s.todo("notifications are not allowed for Crook; allow them in System Settings → Notifications → Crook")
	default:
		s.todo("the test banner failed (exit %d): %s", res.Code, strings.TrimSpace(res.Stderr))
	}
}

// terminalNotifier is Homebrew's terminal-notifier.app.
func (s *run) terminalNotifier(ctx context.Context) (string, bool) {
	brew, ok := s.look("brew")
	if !ok {
		return "", false
	}
	res, err := s.Runner.Run(ctx, brew, "--prefix", "terminal-notifier")
	if err != nil || res.Code != 0 {
		return "", false
	}
	src := filepath.Join(strings.TrimSpace(res.Stdout), "terminal-notifier.app")
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return "", false
	}
	return src, true
}

// buildNotifier replaces app with a copy of src under the notifier's own
// identity, and signs it again, as the edits break the signature.
func buildNotifier(ctx context.Context, r Runner, src, icon, app string) error {
	if err := os.MkdirAll(filepath.Dir(app), 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(app); err != nil {
		return err
	}
	if err := copyTree(src, app); err != nil {
		return err
	}
	plist := filepath.Join(app, "Contents", "Info.plist")
	resources := filepath.Join(app, "Contents", "Resources")
	// Homebrew's files are read-only.
	for _, p := range []string{plist, resources} {
		if err := addWrite(p); err != nil {
			return err
		}
	}
	steps := [][]string{
		{"plutil", "-replace", "CFBundleIdentifier", "-string", notifierID, plist},
		{"plutil", "-replace", "CFBundleName", "-string", "Crook", plist},
		{"plutil", "-replace", "CFBundleIconFile", "-string", "Herdr", plist},
	}
	for _, step := range steps {
		if err := runStep(ctx, r, step); err != nil {
			return err
		}
	}
	if err := copyFile(icon, filepath.Join(resources, "Herdr.icns"), 0o644); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(src, "Contents", "Info.plist"), filepath.Join(resources, notifierSource), 0o644); err != nil {
		return err
	}
	return runStep(ctx, r, []string{"codesign", "--force", "--sign", "-", app})
}

// runStep runs one of macOS's own tools, which are in /usr/bin.
func runStep(ctx context.Context, r Runner, step []string) error {
	res, err := r.Run(ctx, "/usr/bin/"+step[0], step[1:]...)
	if err != nil {
		return err
	}
	if res.Code != 0 {
		return fmt.Errorf("%s failed (exit %d): %s", step[0], res.Code, strings.TrimSpace(res.Stderr))
	}
	return nil
}

func addWrite(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	return os.Chmod(path, fi.Mode().Perm()|0o200)
}

func sameContents(a, b string) bool {
	x, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	y, err := os.ReadFile(b)
	return err == nil && bytes.Equal(x, y)
}

// copyTree copies the folder src to dst, keeping modes and symlinks, as an
// app bundle needs.
func copyTree(src, dst string) error {
	// Folders get their modes after their contents, which a read-only folder
	// would refuse.
	type dir struct {
		path string
		perm fs.FileMode
	}
	var dirs []dir
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		fi, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			dirs = append(dirs, dir{to, fi.Mode().Perm()})
			return os.Mkdir(to, 0o700)
		case fi.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		default:
			return copyFile(path, to, fi.Mode().Perm())
		}
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := os.Chmod(dirs[i].path, dirs[i].perm); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
