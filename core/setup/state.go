package setup

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dbaggott/crook/core/config"
)

// stateFolder is where a crook whose XDG_STATE_HOME is value keeps the agents'
// records and the rest of its state.
func (s *run) stateFolder(value string) string {
	return filepath.Dir(config.AgentsPath(func(string) string { return value }, s.Home))
}

// otherStateFolders says which parts of crook read another state folder than
// this terminal's, where the hooks of its agents write, and what to do about
// each.
func (s *run) otherStateFolders(ctx context.Context) []string {
	here := s.stateFolder(s.Getenv(config.StateHome))
	var others []string
	differs := func(part, value, fix string) {
		if there := s.stateFolder(value); there != here && !sameFile(there, here) {
			others = append(others, fmt.Sprintf("agents started from this terminal keep their cards in %s, but %s reads %s; %s", here, part, there, fix))
		}
	}
	unknown := func(part string, err error) {
		others = append(others, fmt.Sprintf("could not tell which folder %s reads its cards from: %v", part, err))
	}
	if mgr := serviceManagerFor(s.OS); mgr != nil && mgr.installed(ctx, s) {
		const part = "the server for your phone"
		if value, err := mgr.variable(ctx, s, config.StateHome); err != nil {
			unknown(part, err)
		} else {
			differs(part, value, "run crook setup from this terminal to have it read the same")
		}
	}
	const part = "Herdr's inbox"
	_, hc := s.look("hc")
	switch app := s.herdrHere(); {
	case app && s.OS == "darwin":
		// Herdr's app runs crook with its own environment, to which it adds only
		// the login shell's PATH (observed).
		res, err := s.Runner.Run(ctx, launchctl, "getenv", config.StateHome)
		if err = failure(res, err); err != nil {
			unknown(part, err)
			return others
		}
		differs(part, strings.TrimRight(res.Stdout, "\n"), fmt.Sprintf(
			"at each login, run launchctl setenv %s %s before Herdr starts, or stop setting that variable for this terminal", config.StateHome, filepath.Dir(here)))
	case app || hc:
		value, err := loginVariable(ctx, s.Runner, config.StateHome, "/usr/bin/env", "-u", config.StateHome, s.Shell)
		if err != nil {
			unknown(part, err)
			return others
		}
		differs(part, value, fmt.Sprintf("set %s where your login shell reads it, such as its profile, restart Herdr, then run crook setup again", config.StateHome))
	}
	return others
}
