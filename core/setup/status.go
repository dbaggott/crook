package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/serve"
)

// Status prints how crook is set up on this machine, as found there, changing
// nothing. It returns the exit code: 0 when all that is set up works, 1 when
// something needs the operator, which it says.
func Status(ctx context.Context, env Env) int {
	env.Ask = nil
	r := &report{run: run{Env: env}}
	r.core()
	r.stateFolders(ctx)
	r.herdrParts(ctx)
	r.hooks()
	r.server(ctx)
	if r.wrong {
		return 1
	}
	return 0
}

// report prints each part of crook under its name.
type report struct {
	run
	wrong bool
}

// line prints text for the part name, which is empty on its later lines.
func (r *report) line(name, format string, args ...any) {
	fmt.Fprintf(r.Out, "%-7s %s\n", name, fmt.Sprintf(format, args...))
}

// problem is a line about something the operator has to put right.
func (r *report) problem(name, format string, args ...any) {
	r.line(name, format, args...)
	r.wrong = true
}

func (r *report) core() {
	r.line("crook", "version %s", r.Version)
	for _, lack := range r.coreLacks() {
		r.problem("", "%s", lack)
	}
}

func (r *report) stateFolders(ctx context.Context) {
	for _, other := range r.otherStateFolders(ctx) {
		r.problem("", "%s", other)
	}
}

func (r *report) herdrParts(ctx context.Context) {
	name := "Herdr"
	_, onPath := r.look("herdr-app")
	app := r.herdrHere()
	switch hc, err := r.herdrCore(ctx); {
	case !hc && !app:
		r.line(name, "not here; crook works without it")
		return
	case !hc:
		r.line(name, "its hc is not on your login shell's PATH, so crook shows none of its agents")
		name = ""
	case err != nil:
		r.problem(name, "%v", err)
		name = ""
	}
	if !app {
		r.line(name, "Herdr's app is not installed here, so there is no mod to add to it")
		return
	}
	if !onPath {
		r.problem(name, "herdr-app is not on your login shell's PATH; put it there and run crook setup")
		return
	}
	target, err := os.Readlink(r.modLink())
	if err != nil {
		r.problem(name, "crook's mod is not installed; run crook setup")
		return
	}
	if _, err := os.Stat(filepath.Join(target, "mod.json")); err != nil {
		r.problem(name, "crook's mod is missing from %s; run crook setup", target)
		return
	}
	if !r.docked() {
		r.problem(name, "crook's mod is in none of your Herdr layouts; run crook setup with a Herdr window open")
		return
	}
	if target != r.modCopy() {
		r.line(name, "crook's mod is linked from %s", target)
		return
	}
	stamp, _ := os.ReadFile(filepath.Join(target, StampFile))
	if version := strings.TrimSpace(string(stamp)); version != r.Version {
		r.problem(name, "crook's mod is from crook %s; run crook setup", version)
		return
	}
	r.line(name, "crook's mod is installed")
}

func (r *report) hooks() {
	const name = "Hooks"
	c, err := r.config()
	if err != nil {
		r.problem(name, "crook's config could not be read: %v", err)
		return
	}
	var in, missing []string
	unread := false
	for _, h := range r.hookHosts() {
		there, current, err := hooksIn(h)
		switch {
		case err != nil:
			unread = true
			r.problem(name, "could not read %s's: %v", h.title, err)
		case there && current:
			in = append(in, h.title)
		case there || r.harnessHere(h):
			missing = append(missing, h.title)
		}
	}
	if len(in) > 0 {
		r.line(name, "installed in %s", strings.Join(in, ", "))
	}
	switch {
	case c.Hooks != nil && *c.Hooks && len(missing) > 0:
		r.problem(name, "missing or out of date in %s; run crook setup", strings.Join(missing, ", "))
	case len(in) > 0:
	case len(missing) > 0:
		r.line(name, "off; crook setup --hooks installs them in %s", strings.Join(missing, ", "))
	case !unread:
		r.line(name, "no coding agent found here to install them in")
	}
}

func (r *report) server(ctx context.Context) {
	const name = "Phone"
	mgr := serviceManagerFor(r.OS)
	if mgr == nil {
		r.line(name, "the server can't be set up on %s yet", r.OS)
		return
	}
	c, err := r.config()
	if !mgr.installed(ctx, &r.run) {
		if c.Phone != nil && *c.Phone {
			r.problem(name, "the server is not installed; run crook setup --phone")
			return
		}
		if ts, ok := r.tailscale(); ok {
			if held, err := r.portHolder(ctx, ts, ""); err == nil && held == heldUnderOtherName {
				r.problem(name, "off, but still published on your tailnet; run crook setup --no-phone")
				return
			}
		}
		r.line(name, "off; crook setup --phone sets it up")
		return
	}
	if err != nil {
		r.problem(name, "crook's config could not be read: %v", err)
		return
	}
	switch running, ok := runningServer(ctx, r.HTTP); {
	case ok && running == serve.ServerName(r.Version):
		r.line(name, "the server is running")
	case ok:
		r.problem(name, "the server is running another version of crook; run crook setup to restart it")
	default:
		r.problem(name, "the server is not answering; see %s, then run crook setup to restart it", mgr.log(&r.run))
	}
	r.line("", "it starts %s", mgr.starts(ctx, &r.run))
	ts, ok := r.tailscale()
	if !ok {
		r.problem("", "Tailscale, which publishes it, is not installed")
		return
	}
	self, ok := r.tailnetSelf(ctx, ts)
	if !ok {
		r.problem("", "Tailscale gave no login and machine name; sign in to it")
		return
	}
	if self.host != c.Server.Host || self.login != c.Server.Login {
		r.problem("", "this machine's Tailscale name or login has changed; run crook setup --phone")
		return
	}
	held, err := r.portHolder(ctx, ts, self.host)
	switch {
	case err != nil:
		r.problem("", "could not read this machine's tailscale serve entries: %v", err)
	case held == heldByUs:
		r.line("", "published at https://%s:%d", c.Server.Host, serve.HTTPSPort)
	default:
		r.problem("", "not published on your tailnet; run crook setup --phone")
	}
}

// config is crook's config, empty when there is none.
func (r *report) config() (config.Config, error) {
	c, err := config.Read(config.Path(r.Getenv, r.Home))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	return c, err
}
