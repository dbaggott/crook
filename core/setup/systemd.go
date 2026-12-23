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

// manager reads the user manager's environment, and says where the unit
// goes: under the manager's XDG_CONFIG_HOME, where it looks for units, which
// need not be setup's, else under ~/.config. reached is false when systemctl
// --user could not reach the manager.
func (systemd) manager(ctx context.Context, s *run) (unit string, reached bool) {
	configHome := filepath.Join(s.Home, ".config")
	if systemctl, ok := s.look("systemctl"); ok {
		res, err := s.Runner.Run(ctx, systemctl, "--user", "show-environment")
		reached = err == nil && res.Code == 0
		for line := range strings.Lines(res.Stdout) {
			// A value systemd had to quote is not an absolute path as printed.
			if v, ok := strings.CutPrefix(strings.TrimRight(line, "\n"), "XDG_CONFIG_HOME="); ok && reached && filepath.IsAbs(v) {
				configHome = v
			}
		}
	}
	return filepath.Join(configHome, "systemd", "user", serverUnit), reached
}

func (systemd) log(*run) string {
	return "journalctl --user -u crook-server"
}

func (d systemd) installed(ctx context.Context, s *run) bool {
	unit, _ := d.manager(ctx, s)
	_, err := os.Stat(unit)
	return err == nil
}

// check needs `systemctl --user` to reach the user's service manager. Without
// linger, that manager, and the server with it, runs only while the user is
// logged in, which is a step left but not a stop.
func (d systemd) check(ctx context.Context, s *run) bool {
	if _, reached := d.manager(ctx, s); !reached {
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

// start writes the unit and restarts it. systemctl restart sends SIGTERM to
// the server alone, which lets a running press finish, and waits for the old
// server to stop.
func (d systemd) start(ctx context.Context, s *run, crook string) error {
	systemctl, ok := s.look("systemctl")
	if !ok {
		return errors.New("systemctl is not on your login shell's PATH")
	}
	unit, _ := d.manager(ctx, s)
	if err := d.writeUnit(s, unit, crook); err != nil {
		return err
	}
	if err := runSystemctl(ctx, s, systemctl, "daemon-reload"); err != nil {
		return err
	}
	if err := runSystemctl(ctx, s, systemctl, "enable", serverUnit); err != nil {
		return err
	}
	if err := runSystemctl(ctx, s, systemctl, "restart", serverUnit); err != nil {
		return err
	}
	if !poll(ctx, serverStartTimeout, func() bool { return serverAnswers(ctx, s.HTTP) }) {
		return errors.New("it did not answer on localhost")
	}
	return nil
}

// remove stops the server as restart does, and removes the unit.
func (d systemd) remove(ctx context.Context, s *run) error {
	systemctl, ok := s.look("systemctl")
	if !ok {
		return errors.New("systemctl is not on your login shell's PATH")
	}
	unit, _ := d.manager(ctx, s)
	if err := runSystemctl(ctx, s, systemctl, "disable", "--now", serverUnit); err != nil {
		return err
	}
	if err := os.Remove(unit); err != nil {
		return err
	}
	return runSystemctl(ctx, s, systemctl, "daemon-reload")
}

func runSystemctl(ctx context.Context, s *run, systemctl string, args ...string) error {
	res, err := s.Runner.Run(ctx, systemctl, append([]string{"--user"}, args...)...)
	if err = failure(res, err); err != nil {
		return fmt.Errorf("systemctl --user %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func (systemd) starts(ctx context.Context, s *run) string {
	if lingers(ctx, s) {
		return "when this machine starts"
	}
	return "when you log in, and stops when you log out"
}

// writeUnit writes the unit, with the server's environment. KillMode=mixed spares a running press's gh or git
// the SIGTERM, and the server is restarted however often it fails, as
// launchd's KeepAlive does.
func (systemd) writeUnit(s *run, path, crook string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var env strings.Builder
	for _, kv := range s.serverEnv() {
		env.WriteString("Environment=" + unitQuote(kv[0]+"="+kv[1]) + "\n")
	}
	unit := `[Unit]
Description=crook's inbox server, for the phone
StartLimitIntervalSec=0

[Service]
ExecStart=` + strings.ReplaceAll(unitQuote(crook), "$", "$$") + ` serve
` + env.String() + `Restart=on-failure
RestartSec=5
KillSignal=SIGTERM
KillMode=mixed
TimeoutStopSec=` + strconv.Itoa(int(serverExitTimeout/time.Second)) + `

[Install]
WantedBy=default.target
`
	return os.WriteFile(path, []byte(unit), 0o644)
}

func (d systemd) variable(ctx context.Context, s *run, name string) (string, error) {
	unit, _ := d.manager(ctx, s)
	data, err := os.ReadFile(unit)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), `Environment="`+name+"="); ok {
			return unitUnquote(strings.TrimSuffix(v, `"`)), nil
		}
	}
	return "", nil
}

// unitUnquote undoes what unitQuote does between the quotes.
func unitUnquote(v string) string {
	return strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\n`, "\n", "%%", "%").Replace(v)
}

// unitQuote quotes v as one word of a unit file setting: in double quotes,
// with backslash, quote and newline escaped, and % doubled so it is not a
// specifier.
func unitQuote(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "%", "%%").Replace(v) + `"`
}
