package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/serve"
)

const (
	// serverExitTimeout is how long the service manager gives the server to
	// finish a running press before it kills it: far longer than a merge
	// takes.
	serverExitTimeout = 300 * time.Second
	// serverStartTimeout bounds the wait for a started server to answer.
	serverStartTimeout = 10 * time.Second
)

// A serviceManager runs `crook serve` as a service of this OS.
type serviceManager interface {
	// check reports, as a step left, what this machine lacks for the server
	// to run as a service, and is false when it can't run as one at all.
	check(ctx context.Context, s *run) bool
	// installed says whether the server's service is installed.
	installed(ctx context.Context, s *run) bool
	// start writes the service's definition, running crook, and starts the
	// service, or restarts it with a running press let finish. It returns once
	// the server answers.
	start(ctx context.Context, s *run, crook string) error
	// remove stops the server, letting a running press finish, and removes the
	// service.
	remove(ctx context.Context, s *run) error
	// variable is what the service's definition sets the variable name to for
	// the server, empty when it does not.
	variable(ctx context.Context, s *run, name string) (string, error)
	// starts says when the service manager starts the server.
	starts(ctx context.Context, s *run) string
	// log is where the server logs.
	log(s *run) string
}

// serviceManagerFor is the service manager of goos, or nil where crook has
// none yet.
func serviceManagerFor(goos string) serviceManager {
	switch goos {
	case "darwin":
		return launchd{}
	case "linux":
		return systemd{}
	}
	return nil
}

// setUpServer sets the server up, or takes it down, as the operator answered:
// now, or in an earlier run. Unless this run was told to set it up, one that is
// installed keeps its recorded access: it is restarted, so that it runs the
// crook on the login PATH as it is now, and published if it is not.
func (s *run) setUpServer(ctx context.Context) {
	mgr := serviceManagerFor(s.OS)
	installed := mgr != nil && mgr.installed(ctx, s)
	want, known := s.wantServer(mgr != nil, installed)
	if !known {
		return
	}
	if !want {
		if installed || s.opts.Phone != nil {
			s.takeDownServer(ctx, mgr, installed)
		}
		return
	}
	if mgr == nil {
		s.todo("the server can't be set up on %s yet", s.OS)
		return
	}
	record := !installed || s.opts.Phone != nil
	if record {
		// So that rerun names it.
		s.opts.Phone = &want
	}
	if !mgr.check(ctx, s) {
		return
	}
	// The crook on the login PATH survives an upgrade, where the running
	// binary's own path may not.
	crook, ok := s.look("crook")
	if !ok {
		s.todo("the server was not set up, as crook is not on your login shell's PATH")
		return
	}
	var ts string
	var self tailnetSelf
	if record {
		if ts, ok = s.tailscale(); !ok {
			s.todo("the server needs Tailscale; install it and run %s", s.rerun())
			return
		}
		if self, ok = s.tailnetSelf(ctx, ts); !ok {
			s.todoSignIn()
			return
		}
		path := config.Path(s.Getenv, s.Home)
		err := config.SetServer(path, config.Server{Login: self.login, Host: self.host})
		if err == nil {
			err = config.SetPhone(path, true)
		}
		if err != nil {
			s.todo("could not record the server's access in %s: %v", path, err)
			return
		}
	}
	if err := mgr.start(ctx, s, crook); err != nil {
		s.todo("the server did not start: %v; see %s, then run %s", err, mgr.log(s), s.rerun())
		return
	}
	s.say("the server runs %s", crook)
	if record {
		s.publish(ctx, ts, self)
	} else {
		s.republish(ctx)
	}
}

// republish publishes an installed server that Tailscale says is not
// published, if this machine still has the login and name recorded for it.
func (s *run) republish(ctx context.Context) {
	c, err := config.Read(config.Path(s.Getenv, s.Home))
	ts, ok := s.tailscale()
	if err != nil || !ok {
		return
	}
	if held, err := s.portHolder(ctx, ts, c.Server.Host); err != nil || held == heldByUs {
		return
	}
	self, ok := s.tailnetSelf(ctx, ts)
	if !ok {
		s.todoSignIn()
		return
	}
	if self.login != c.Server.Login || self.host != c.Server.Host {
		s.todo("the server was not published, as this machine's Tailscale name or login has changed; to use the present ones, run crook setup --phone")
		return
	}
	s.publish(ctx, ts, self)
}

func (s *run) todoSignIn() {
	s.todo("Tailscale gave no login and machine name; sign in to it and run %s", s.rerun())
}

// wantServer is whether the operator wants the server here, and whether that
// is known: from this run's flag, an earlier answer, a server already
// installed, or else the answer they give now. A no is recorded here, and a
// yes once the server is being set up, so that one that could not be is asked
// about again.
func (s *run) wantServer(available, installed bool) (want, known bool) {
	path := config.Path(s.Getenv, s.Home)
	c, err := config.Read(path)
	unreadable := err != nil && !errors.Is(err, fs.ErrNotExist)
	if s.opts.Phone != nil {
		want = *s.opts.Phone
	} else {
		switch {
		case unreadable:
			// Setting the server up would replace the file.
			return installed, installed
		case c.Phone != nil:
			return *c.Phone, true
		case installed:
			return true, true
		case !available || s.Ask == nil:
			return false, false
		}
		var answered bool
		if want, answered = s.Ask("Set up access from your phone and browser? This runs a server here and publishes it on your tailnet with tailscale serve."); !answered {
			return false, false
		}
	}
	if !want {
		// Recording it would replace an unreadable file.
		if !unreadable {
			err = config.SetPhone(path, false)
		}
		if err != nil {
			s.todo("could not record in %s that you don't want the server for a phone: %v", path, err)
		}
	}
	return want, true
}

// takeDownServer stops the server, removes its service, and removes its entry
// from this machine's `tailscale serve`.
func (s *run) takeDownServer(ctx context.Context, mgr serviceManager, installed bool) {
	no := false
	s.opts.Phone = &no
	if installed {
		if err := mgr.remove(ctx, s); err != nil {
			s.todo("could not remove the server: %v; run %s", err, s.rerun())
			return
		}
		s.say("stopped the server for your phone and removed it")
	}
	ts, ok := s.tailscale()
	if !ok {
		return
	}
	self, signedIn := s.tailnetSelf(ctx, ts)
	held, err := s.portHolder(ctx, ts, self.host)
	if err != nil {
		s.todo("could not read this machine's tailscale serve entries: %v; run %s", err, s.rerun())
		return
	}
	port := "--https=" + strconv.Itoa(serve.HTTPSPort)
	var res Result
	switch held {
	case free, heldByOther:
		return
	case heldUnderOtherName:
		// Without this machine's name, an entry under it reads as another's.
		if !signedIn {
			s.todoSignIn()
			return
		}
		// Tailscale turns off only an entry under the machine's present name,
		// and closes the port with it, so the entry is first published there.
		// Without certificates that would wait, as in publish.
		if !self.certificates {
			s.todo("the server's tailscale serve entry is under another name of this machine; remove it with tailscale serve reset, which removes your other entries too")
			return
		}
		res, err = s.Runner.Run(ctx, ts, "serve", "--bg", port, serverTarget)
	}
	if err == nil && res.Code == 0 {
		res, err = s.Runner.Run(ctx, ts, "serve", port, "off")
	}
	if err == nil && s.refusedNonOperator(res) {
		s.todo("Tailscale lets only root and its operator publish; run sudo tailscale set --operator=$USER, then %s", s.rerun())
		return
	}
	if err = failure(res, err); err != nil {
		s.todo("could not remove the server's tailscale serve entry: %v; run %s", err, s.rerun())
		return
	}
	s.say("removed the server's tailscale serve entry")
}

// failure is err, or else the failure of a program that exited nonzero.
func failure(res Result, err error) error {
	if err == nil && res.Code != 0 {
		return fmt.Errorf("exit %d: %s", res.Code, strings.TrimSpace(res.Stderr))
	}
	return err
}

// tailscale is the tailscale command on the login PATH, or the Tailscale
// app's own.
func (s *run) tailscale() (string, bool) {
	if ts, ok := s.look("tailscale"); ok {
		return ts, true
	}
	app := s.getenv("CROOK_TAILSCALE_APP", "/Applications/Tailscale.app/Contents/MacOS/Tailscale")
	return app, isExecutable(app)
}

// tailnetSelf is what Tailscale says of this machine.
type tailnetSelf struct {
	login, host string
	// certificates says whether the tailnet has HTTPS certificates enabled.
	certificates bool
}

// tailnetSelf reads this machine's Tailscale login and name. A tagged machine
// has no user, so its login is nobody's.
func (s *run) tailnetSelf(ctx context.Context, ts string) (tailnetSelf, bool) {
	res, err := s.Runner.Run(ctx, ts, "status", "--json")
	if err != nil || res.Code != 0 {
		return tailnetSelf{}, false
	}
	var status struct {
		Self struct {
			UserID  json.Number
			DNSName string
			Tags    []string
		}
		User        map[string]struct{ LoginName string }
		CertDomains []string
	}
	if json.Unmarshal([]byte(res.Stdout), &status) != nil || len(status.Self.Tags) > 0 {
		return tailnetSelf{}, false
	}
	self := tailnetSelf{
		login:        status.User[status.Self.UserID.String()].LoginName,
		host:         strings.TrimSuffix(status.Self.DNSName, "."),
		certificates: len(status.CertDomains) > 0,
	}
	return self, self.login != "" && self.host != ""
}

// publish adds the server's own entry to this machine's `tailscale serve`,
// unless another entry has the port.
func (s *run) publish(ctx context.Context, ts string, self tailnetSelf) {
	// Without certificates, `tailscale serve` would wait for someone to
	// enable them.
	if !self.certificates {
		s.todo("HTTPS certificates are not enabled for your tailnet; enable them at https://login.tailscale.com/admin/dns, which puts your machines' tailnet names in public certificate logs, and run %s", s.rerun())
		return
	}
	held, err := s.portHolder(ctx, ts, self.host)
	if err != nil {
		s.todo("could not read this machine's tailscale serve entries: %v; run %s", err, s.rerun())
		return
	}
	switch held {
	case heldByOther:
		s.todo("another tailscale serve entry has port %d; remove it and run %s", serve.HTTPSPort, s.rerun())
		return
	case free, heldUnderOtherName:
		res, err := s.Runner.Run(ctx, ts, "serve", "--bg", "--https="+strconv.Itoa(serve.HTTPSPort), serverTarget)
		if err == nil && s.refusedNonOperator(res) {
			s.todo("Tailscale lets only root and its operator publish; run sudo tailscale set --operator=$USER, then %s", s.rerun())
			return
		}
		if err = failure(res, err); err != nil {
			s.todo("tailscale serve failed: %v; run %s", err, s.rerun())
			return
		}
	}
	s.say("the server is published at https://%s:%d; open that on an iPhone or in a browser for the web app, or add %s in the Android app", self.host, serve.HTTPSPort, self.host)
}

// refusedNonOperator says whether Tailscale refused a change because the
// user is neither root nor Tailscale's operator, which on Linux it reports as
// "Access denied:".
func (s *run) refusedNonOperator(res Result) bool {
	return s.OS == "linux" && res.Code != 0 && strings.Contains(res.Stderr, "Access denied:")
}

// serverTarget is what Tailscale proxies the server's entry to.
var serverTarget = "http://127.0.0.1:" + strconv.Itoa(serve.Port)

type portHolder int

const (
	free portHolder = iota
	heldByUs
	// heldUnderOtherName is the server's own entry, published under a name
	// this machine does not have now.
	heldUnderOtherName
	heldByOther
)

// portHolder reads who holds serve.HTTPSPort on this machine, whose tailnet name is
// host.
func (s *run) portHolder(ctx context.Context, ts, host string) (portHolder, error) {
	res, err := s.Runner.Run(ctx, ts, "serve", "status", "--json")
	if err = failure(res, err); err != nil {
		return free, err
	}
	return portHeld(res.Stdout, host, serverTarget)
}

// portHeld says who holds serve.HTTPSPort in `tailscale serve status --json`.
func portHeld(statusJSON, host, target string) (portHolder, error) {
	type tcp map[string]json.RawMessage
	var status struct {
		TCP tcp
		Web map[string]struct {
			Handlers map[string]map[string]any
		}
		Foreground map[string]struct{ TCP tcp }
	}
	if err := json.Unmarshal([]byte(statusJSON), &status); err != nil {
		return 0, err
	}
	port := strconv.Itoa(serve.HTTPSPort)
	has := func(t tcp) bool {
		v, ok := t[port]
		return ok && string(v) != "null"
	}
	for _, session := range status.Foreground {
		if has(session.TCP) {
			return heldByOther, nil
		}
	}
	if !has(status.TCP) {
		return free, nil
	}
	ours, on := false, false
	for hostPort, web := range status.Web {
		if !strings.HasSuffix(hostPort, ":"+port) {
			continue
		}
		on = true
		root, ok := web.Handlers["/"]
		if len(web.Handlers) != 1 || !ok || len(root) != 1 || root["Proxy"] != target {
			return heldByOther, nil
		}
		ours = ours || hostPort == host+":"+port
	}
	switch {
	case !on:
		return heldByOther, nil
	case ours:
		return heldByUs, nil
	}
	return heldUnderOtherName, nil
}

// launchd runs the server as the launchd agent serverLabel.
type launchd struct{}

const (
	serverLabel = "app.dnbg.crook-server"
	launchctl   = "/bin/launchctl"
)

func (launchd) plist(s *run) string {
	return filepath.Join(s.Home, "Library", "LaunchAgents", serverLabel+".plist")
}

func (launchd) check(context.Context, *run) bool { return true }

func (launchd) log(s *run) string {
	return filepath.Join(s.Home, "Library", "Logs", "crook-server.log")
}

func (l launchd) installed(_ context.Context, s *run) bool {
	_, err := os.Stat(l.plist(s))
	return err == nil
}

func (launchd) starts(context.Context, *run) string { return "when you log in" }

func (l launchd) remove(ctx context.Context, s *run) error {
	if err := l.stop(ctx, s); err != nil {
		return err
	}
	return os.Remove(l.plist(s))
}

func (launchd) domain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

// stop unloads the agent. bootout stops a running server with SIGTERM, which
// lets a running press finish, where kickstart -k would kill it.
func (l launchd) stop(ctx context.Context, s *run) error {
	service := l.domain() + "/" + serverLabel
	_, _ = s.Runner.Run(ctx, launchctl, "bootout", service)
	unloaded := func() bool {
		res, err := s.Runner.Run(ctx, launchctl, "print", service)
		return err != nil || res.Code != 0
	}
	if !poll(ctx, serverExitTimeout+10*time.Second, unloaded) {
		return errors.New("the old server did not stop")
	}
	return nil
}

// start writes the agent's plist and loads it again.
func (l launchd) start(ctx context.Context, s *run, crook string) error {
	if err := l.writePlist(s, crook); err != nil {
		return err
	}
	if err := l.stop(ctx, s); err != nil {
		return err
	}
	res, err := s.Runner.Run(ctx, launchctl, "bootstrap", l.domain(), l.plist(s))
	if err == nil && res.Code != 0 {
		err = fmt.Errorf("launchctl bootstrap failed (exit %d): %s", res.Code, strings.TrimSpace(res.Stderr))
	}
	if err != nil {
		return err
	}
	if !poll(ctx, serverStartTimeout, func() bool { return serverAnswers(ctx, s.HTTP) }) {
		return errors.New("it did not answer on localhost")
	}
	return nil
}

// serverEnv is the environment a service manager gives the server, which is
// not the login shell's: the login shell's PATH, for hc, gh and claude, where
// the config and the server's own state are, and where Claude Code's login is
// when the operator moved it.
func (s *run) serverEnv() [][2]string {
	env := [][2]string{
		{"PATH", s.LoginPath},
		{"XDG_CONFIG_HOME", s.getenv("XDG_CONFIG_HOME", filepath.Join(s.Home, ".config"))},
		{"XDG_STATE_HOME", s.getenv("XDG_STATE_HOME", filepath.Join(s.Home, ".local", "state"))},
	}
	if dir := s.getenv("CLAUDE_CONFIG_DIR", ""); dir != "" {
		env = append(env, [2]string{"CLAUDE_CONFIG_DIR", dir})
	}
	return env
}

// writePlist writes the agent's plist, with the server's environment.
func (l launchd) writePlist(s *run, crook string) error {
	logFile := l.log(s)
	for _, dir := range []string{filepath.Dir(l.plist(s)), filepath.Dir(logFile)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	str := func(v string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(v))
		return "<string>" + b.String() + "</string>"
	}
	var env strings.Builder
	for _, kv := range s.serverEnv() {
		env.WriteString("\n    <key>" + kv[0] + "</key>" + str(kv[1]))
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>` + str(serverLabel) + `
  <key>ProgramArguments</key>
  <array>` + str(crook) + str("serve") + `</array>
  <key>EnvironmentVariables</key>
  <dict>` + env.String() + `
  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ExitTimeOut</key><integer>` + strconv.Itoa(int(serverExitTimeout/time.Second)) + `</integer>
  <key>StandardErrorPath</key>` + str(logFile) + `
</dict>
</plist>
`
	return os.WriteFile(l.plist(s), []byte(plist), 0o644)
}

// variable reads the plist, in which a dict's key comes just before its value.
func (l launchd) variable(_ context.Context, s *run, name string) (string, error) {
	data, err := os.ReadFile(l.plist(s))
	if err != nil {
		return "", err
	}
	d, key := xml.NewDecoder(bytes.NewReader(data)), ""
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("%s: %w", l.plist(s), err)
		}
		e, ok := token.(xml.StartElement)
		if !ok || e.Name.Local != "key" && e.Name.Local != "string" {
			continue
		}
		var text string
		if err := d.DecodeElement(&text, &e); err != nil {
			return "", fmt.Errorf("%s: %w", l.plist(s), err)
		}
		if e.Name.Local == "string" && key == name {
			return text, nil
		}
		key = ""
		if e.Name.Local == "key" {
			key = text
		}
	}
}

// poll checks done once a second until it holds, and gives up after
// timeout.
func poll(ctx context.Context, timeout time.Duration, done func() bool) bool {
	deadline := time.Now().Add(timeout)
	for !done() {
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return true
}

// serverAnswers says whether the server on localhost answers.
func serverAnswers(ctx context.Context, client *http.Client) bool {
	_, ok := runningServer(ctx, client)
	return ok
}

// runningServer is the Server header of the server on localhost, empty from
// one that sends none, and whether it answers. It refuses a request without a
// login, and in refusing shows it is up.
func runningServer(ctx context.Context, client *http.Client) (name string, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(serve.Port)+"/v3/cards", nil)
	if err != nil {
		return "", false
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	var body struct{ Result string }
	return resp.Header.Get("Server"), json.NewDecoder(resp.Body).Decode(&body) == nil && body.Result == "error"
}
