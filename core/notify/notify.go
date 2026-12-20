// Package notify is `crook notify`: desktop notifications on Linux, through
// org.freedesktop.Notifications on the session bus, with terminal-notifier's
// shape, so the Herdr mod posts, removes and lists them by group on Linux as
// it does banners on macOS. It decides no notification; the mod does.
//
//	crook notify post --group <g> --title <t> --message <m> [--execute <cmd>]
//	crook notify remove <g>
//	crook notify list
//
// The notification service has no list call, and its notifications outlive
// the process that posted them, so post starts a detached copy of crook that
// lives as long as the notification: it runs the click command, and keeps a
// file named for the group holding the notification's id, which list reads
// and remove closes.
package notify

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

// Env is what crook notify needs from the process, passed in so a test can
// give it another runtime directory and run a copy of itself.
type Env struct {
	Getenv func(string) string
	// Self is the command that runs `crook notify` again, for post's
	// detached copy.
	Self           []string
	Stdout, Stderr io.Writer
}

const usage = `usage:
  crook notify post --group <group> --title <title> --message <message> [--execute <command>]
  crook notify remove <group>
  crook notify list
`

// detachedEnv marks the process post starts as the detached copy, which
// reports on the file descriptor after stderr whether it posted.
const detachedEnv = "CROOK_NOTIFY_DETACHED"

// callTimeout bounds each call to the notification service: a service that
// takes the call and never answers would otherwise hold post, and the mod's
// run of it, until D-Bus gives up.
const callTimeout = 10 * time.Second

// Main runs `crook notify` with args, the words after `notify`, and returns
// its exit code: 0 when it did what was asked, 1 on an error, 2 on a usage
// error.
func Main(ctx context.Context, env Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, usage)
		return 2
	}
	c := &cmd{Env: env}
	switch args[0] {
	case "post":
		return c.post(ctx, args[1:])
	case "remove":
		if len(args) != 2 {
			break
		}
		return c.remove(ctx, args[1])
	case "list":
		if len(args) != 1 {
			break
		}
		return c.list()
	}
	fmt.Fprint(env.Stderr, usage)
	return 2
}

type cmd struct{ Env }

func (c *cmd) fail(err error) int {
	fmt.Fprintf(c.Stderr, "crook notify: %v\n", err)
	return 1
}

// Dir is the folder of the files naming the notifications showing, one per
// group. It is under $XDG_RUNTIME_DIR, which is cleared at logout, so an id
// from an earlier login, which may now be another app's notification, is
// never used.
func Dir(getenv func(string) string) (string, error) {
	run := getenv("XDG_RUNTIME_DIR")
	if run == "" {
		return "", errors.New("$XDG_RUNTIME_DIR is not set, so this is not a desktop session to notify in")
	}
	return filepath.Join(run, "crook", "notify"), nil
}

type postArgs struct {
	group, title, message, execute string
}

func (c *cmd) parsePost(args []string) (postArgs, bool) {
	fs := flag.NewFlagSet("notify post", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	var p postArgs
	fs.StringVar(&p.group, "group", "", "the group: a post for a group already showing replaces it")
	fs.StringVar(&p.title, "title", "", "the notification's title")
	fs.StringVar(&p.message, "message", "", "the notification's text")
	fs.StringVar(&p.execute, "execute", "", "a shell command to run when the notification is clicked")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return p, false
	}
	if err := checkGroup(p.group); err != nil || p.message == "" {
		if err == nil {
			err = errors.New("--message is needed")
		}
		fmt.Fprintf(c.Stderr, "crook notify post: %v\n%s", err, usage)
		return p, false
	}
	return p, true
}

// checkGroup refuses a group that is not a plain file name in Dir, or that
// starts with a dot, which Dir's own files do.
func checkGroup(g string) error {
	if g == "" || strings.ContainsAny(g, "/\x00") || strings.HasPrefix(g, ".") {
		return fmt.Errorf("the group %q is not a name without slashes that does not start with a dot", g)
	}
	return nil
}

// post starts the detached copy and waits until it reports. The copy has its
// own session, so it outlives the caller, and none of the caller's output,
// so a caller that reads to the end of it is not held for the copy's life.
func (c *cmd) post(ctx context.Context, args []string) int {
	if c.Getenv(detachedEnv) != "" {
		return c.hold(ctx, args)
	}
	if _, ok := c.parsePost(args); !ok {
		return 2
	}
	dir, err := Dir(c.Getenv)
	if err != nil {
		return c.fail(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return c.fail(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return c.fail(err)
	}
	defer r.Close()
	detached := exec.Command(c.Self[0], append(append(c.Self[1:len(c.Self):len(c.Self)], "post"), args...)...)
	detached.Env = append(os.Environ(), detachedEnv+"=1")
	detached.ExtraFiles = []*os.File{w}
	detached.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = detached.Start()
	w.Close()
	if err != nil {
		return c.fail(err)
	}
	_ = detached.Process.Release()
	report, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil {
		return c.fail(err)
	}
	line := strings.TrimSpace(string(report))
	if strings.HasPrefix(line, postedPrefix) {
		return 0
	}
	if line == "" {
		line = "the process that posts it exited without saying whether it did"
	}
	return c.fail(errors.New(line))
}

const postedPrefix = "posted, id "

// hold is the detached copy: it posts the notification, says on the report
// pipe whether it did, then runs the click command when the notification is
// clicked, until it closes. It acts for the group only while the group's file
// names it: a later post for the group replaces its notification, keeping the
// id on a server that follows the spec, and from then on the clicks and the
// file are the later copy's.
func (c *cmd) hold(ctx context.Context, args []string) int {
	report := os.NewFile(3, "report")
	// The click command is not the copy.
	os.Unsetenv(detachedEnv)
	say := func(line string) {
		if report != nil {
			fmt.Fprintln(report, line)
			report.Close()
			report = nil
		}
	}
	defer say("")
	p, ok := c.parsePost(args)
	if !ok {
		say("crook notify post: usage error")
		return 2
	}
	dir, err := Dir(c.Getenv)
	if err != nil {
		say(err.Error())
		return 1
	}
	conn, err := sessionBus()
	if err != nil {
		say(err.Error())
		return 1
	}
	defer conn.Close()
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	// Matched before the notification is posted, so that a click or a close
	// right after it is not missed.
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(objectPath), dbus.WithMatchInterface(iface)); err != nil {
		say(fmt.Sprintf("could not watch the notification service: %v", err))
		return 1
	}
	svc := service{conn}
	markup, err := svc.bodyMarkup(ctx)
	if err != nil {
		say(err.Error())
		return 1
	}
	body := p.message
	if markup {
		body = escapeMarkup(body)
	}
	var replaces uint32
	if rec, ok := readRecord(dir, p.group); ok {
		replaces = rec.id
	}
	var actions []string
	if p.execute != "" {
		actions = []string{"default", "Show"}
	}
	id, err := svc.notify(ctx, replaces, p.title, body, actions)
	if err != nil {
		say(err.Error())
		return 1
	}
	me := record{id: id, pid: os.Getpid()}
	if err := writeRecord(dir, p.group, me); err != nil {
		_ = svc.close(ctx, id)
		say(fmt.Sprintf("could not keep the notification's id: %v", err))
		return 1
	}
	say(postedPrefix + strconv.FormatUint(uint64(id), 10))
	for sig := range signals {
		if len(sig.Body) < 2 {
			continue
		}
		if sigID, _ := sig.Body[0].(uint32); sigID != id {
			continue
		}
		if rec, ok := readRecord(dir, p.group); !ok || rec != me {
			// Replaced, or removed.
			return 0
		}
		switch sig.Name {
		case iface + ".ActionInvoked":
			if action, _ := sig.Body[1].(string); action == "default" && p.execute != "" {
				click := exec.Command("/bin/sh", "-c", p.execute)
				_ = click.Run()
			}
		case iface + ".NotificationClosed":
			_ = deleteRecord(dir, p.group, &me)
			return 0
		}
	}
	// The session bus went away, as at logout.
	return 0
}

// remove closes the group's notification, if one is showing.
func (c *cmd) remove(ctx context.Context, group string) int {
	if err := checkGroup(group); err != nil {
		return c.fail(err)
	}
	dir, err := Dir(c.Getenv)
	if err != nil {
		return c.fail(err)
	}
	rec, ok := readRecord(dir, group)
	if !ok {
		return 0
	}
	conn, err := sessionBus()
	if err != nil {
		return c.fail(err)
	}
	defer conn.Close()
	svc := service{conn}
	if _, err := svc.bodyMarkup(ctx); err != nil {
		return c.fail(err)
	}
	// With the service answering, an error here is the one the spec has it
	// send for a notification that is no longer showing.
	_ = svc.close(ctx, rec.id)
	if err := deleteRecord(dir, group, nil); err != nil {
		return c.fail(err)
	}
	return 0
}

// list prints the groups showing in the shape of `terminal-notifier -list
// ALL`: a header row, then a group to a row.
func (c *cmd) list() int {
	dir, err := Dir(c.Getenv)
	if err != nil {
		return c.fail(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return c.fail(err)
	}
	fmt.Fprintln(c.Stdout, "GroupID")
	for _, e := range entries {
		if checkGroup(e.Name()) == nil {
			fmt.Fprintln(c.Stdout, e.Name())
		}
	}
	return 0
}

const (
	busName    = "org.freedesktop.Notifications"
	objectPath = dbus.ObjectPath("/org/freedesktop/Notifications")
	iface      = "org.freedesktop.Notifications"
)

// sessionBus connects to the desktop session's bus, never starting one: a
// bus crook started would have no notification service on it.
func sessionBus() (*dbus.Conn, error) {
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err == nil {
		if err = conn.Auth(nil); err == nil {
			err = conn.Hello()
		}
		if err != nil {
			conn.Close()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("no D-Bus session bus (%v); notifications need a desktop session", err)
	}
	return conn, nil
}

// service is the notification service on a connection.
type service struct{ conn *dbus.Conn }

func (s service) call(ctx context.Context, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return s.conn.Object(busName, objectPath).CallWithContext(ctx, iface+"."+method, 0, args...)
}

// bodyMarkup asks the service whether it reads a body as markup, which also
// says whether one answers.
func (s service) bodyMarkup(ctx context.Context) (bool, error) {
	var caps []string
	if err := s.call(ctx, "GetCapabilities").Store(&caps); err != nil {
		return false, fmt.Errorf("no notification service answers on the session bus (%v); notifications need the desktop's notification daemon", err)
	}
	for _, c := range caps {
		if c == "body-markup" {
			return true, nil
		}
	}
	return false, nil
}

// notify posts a notification shown as Herdr's, through Herdr's launcher
// entry and icon, which Herdr's Linux installer installs, replacing the one
// with id replaces unless that is 0, and returns its id. The service picks
// how long it shows.
func (s service) notify(ctx context.Context, replaces uint32, title, body string, actions []string) (uint32, error) {
	hints := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant("herdr-app")}
	var id uint32
	if err := s.call(ctx, "Notify", "Crook", replaces, "herdr-app", title, body, actions, hints, int32(-1)).Store(&id); err != nil {
		return 0, fmt.Errorf("the notification service did not post it: %v", err)
	}
	return id, nil
}

func (s service) close(ctx context.Context, id uint32) error {
	return s.call(ctx, "CloseNotification", id).Err
}

// escapeMarkup keeps a body's text as text on a service that reads markup.
func escapeMarkup(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
