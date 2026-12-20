package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// systemd runs the server as the user unit serverUnit.
type systemd struct{}

const serverUnit = "crook-server.service"

func (systemd) unit(s *run) string {
	return filepath.Join(s.getenv("XDG_CONFIG_HOME", filepath.Join(s.Home, ".config")), "systemd", "user", serverUnit)
}

func (systemd) log(*run) string {
	return "journalctl --user -u crook-server"
}

func (d systemd) installed(s *run) bool {
	_, err := os.Stat(d.unit(s))
	return err == nil
}

// check needs `systemctl --user` to reach the user's service manager. Without
// linger, that manager, and the server with it, runs only while the user is
// logged in, which is a step left but not a stop.
func (systemd) check(ctx context.Context, s *run) bool {
	systemctl, ok := s.look("systemctl")
	if ok {
		res, err := s.Runner.Run(ctx, systemctl, "--user", "show-environment")
		ok = err == nil && res.Code == 0
	}
	if !ok {
		s.todo("the server needs a systemd user session, which systemctl --user could not reach; from a login with one, run %s", s.rerun())
		return false
	}
	if !lingers(ctx, s) {
		s.todo("the server runs only while you are logged in; to run it from boot, run sudo loginctl enable-linger $USER")
	}
	return true
}

// lingers says whether systemd starts the user's services at boot and keeps
// them running with nobody logged in.
func lingers(ctx context.Context, s *run) bool {
	loginctl, ok := s.look("loginctl")
	if !ok {
		return false
	}
	res, err := s.Runner.Run(ctx, loginctl, "show-user", strconv.Itoa(os.Getuid()), "-p", "Linger")
	return err == nil && res.Code == 0 && strings.TrimSpace(res.Stdout) == "Linger=yes"
}

// start writes the unit and restarts it. systemctl restart sends SIGTERM,
// which lets a running press finish, and waits for the old server to stop.
func (d systemd) start(ctx context.Context, s *run, crook string) error {
	systemctl, ok := s.look("systemctl")
	if !ok {
		return errors.New("systemctl is not on your login shell's PATH")
	}
	if err := d.writeUnit(s, crook); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"--user", "daemon-reload"},
		{"--user", "enable", serverUnit},
		{"--user", "restart", serverUnit},
	} {
		res, err := s.Runner.Run(ctx, systemctl, args...)
		if err == nil && res.Code != 0 {
			err = fmt.Errorf("systemctl %s failed (exit %d): %s", strings.Join(args, " "), res.Code, strings.TrimSpace(res.Stderr))
		}
		if err != nil {
			return err
		}
	}
	if !poll(ctx, serverStartTimeout, func() bool { return serverAnswers(ctx, s.HTTP) }) {
		return errors.New("it did not answer on localhost")
	}
	return nil
}

// writeUnit writes the unit. A user service gets the user manager's
// environment rather than the login shell's, so the unit carries what the
// server needs: the login shell's PATH, for hc and gh, and where the config
// and its own state are.
func (d systemd) writeUnit(s *run, crook string) error {
	if err := os.MkdirAll(filepath.Dir(d.unit(s)), 0o755); err != nil {
		return err
	}
	env := func(k, v string) string { return unitQuote(k + "=" + v) }
	unit := `[Unit]
Description=crook's inbox server, for the phone

[Service]
ExecStart=` + strings.ReplaceAll(unitQuote(crook), "$", "$$") + ` serve
Environment=` + env("PATH", s.LoginPath) + `
Environment=` + env("XDG_CONFIG_HOME", s.getenv("XDG_CONFIG_HOME", filepath.Join(s.Home, ".config"))) + `
Environment=` + env("XDG_STATE_HOME", s.getenv("XDG_STATE_HOME", filepath.Join(s.Home, ".local", "state"))) + `
Restart=on-failure
KillSignal=SIGTERM
TimeoutStopSec=` + strconv.Itoa(int(serverExitTimeout/time.Second)) + `

[Install]
WantedBy=default.target
`
	return os.WriteFile(d.unit(s), []byte(unit), 0o644)
}

// unitQuote quotes v as one word of a unit file setting: in double quotes,
// with backslash, quote and newline escaped, and % doubled so it is not a
// specifier.
func unitQuote(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "%", "%%").Replace(v) + `"`
}
