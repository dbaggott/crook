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
	"sync"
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
		if len(args) != 2 || args[1] == "" {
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

// Dir is the folder of the files naming the notifications posted and not
// yet closed, an expired one included, one per group. It is under $XDG_RUNTIME_DIR, which is cleared at logout, so an id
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
	if p.group == "" || p.message == "" {
		fmt.Fprintf(c.Stderr, "crook notify post: --group and --message are needed\n%s", usage)
		return p, false
	}
	return p, true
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
	if _, err := Dir(c.Getenv); err != nil {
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
// clicked, and closes it when asked, until it closes. It acts for the group
// only while the group's file names it: a later post for the group closes its
// notification through it, and from then on the file is the later copy's.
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
	if err := conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, busName)); err != nil {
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
	var actions []string
	if p.execute != "" {
		actions = []string{"default", "Show"}
	}
	// Under the lock from reading the group's record to writing the new one,
	// so that two posts for a group don't both post anew.
	unlock, err := lock(dir)
	if err != nil {
		say(fmt.Sprintf("could not keep the notification's id: %v", err))
		return 1
	}
	if old, ok := readRecord(dir, p.group); ok {
		if err := closeThrough(ctx, conn, old); err != nil {
			unlock()
			say(fmt.Sprintf("could not close the group's notification to replace it: %v", err))
			return 1
		}
	}
	id, err := svc.notify(ctx, p.title, body, actions)
	if err != nil {
		unlock()
		say(err.Error())
		return 1
	}
	cl := &closer{svc: svc, id: id, done: make(chan struct{})}
	if err := conn.Export(cl, closerPath, closerIface); err != nil {
		unlock()
		_ = svc.close(ctx, id)
		say(fmt.Sprintf("could not offer to close the notification: %v", err))
		return 1
	}
	me := record{id: id, pid: os.Getpid(), bus: conn.Names()[0]}
	err = writeRecord(dir, p.group, me)
	unlock()
	if err != nil {
		_ = svc.close(ctx, id)
		say(fmt.Sprintf("could not keep the notification's id: %v", err))
		return 1
	}
	// Signals are taken only from the service that posted the notification:
	// one that replaces it starts its ids again.
	var owner string
	if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, busName).Store(&owner); err != nil {
		_ = deleteRecord(dir, p.group, &me)
		_ = svc.close(ctx, id)
		say(fmt.Sprintf("could not tell which process is the notification service: %v", err))
		return 1
	}
	say(postedPrefix + strconv.FormatUint(uint64(id), 10))
	// From here on the copy ends with its notification: when it closes, when
	// it has closed it on request, when the service that showed it goes
	// away, or when the session bus does.
	// Replaced or removed, it leaves the group's file to whoever did that.
	defer deleteRecord(dir, p.group, &me)
	var token string
	for {
		var sig *dbus.Signal
		select {
		case sig = <-signals:
		case <-cl.done:
			return 0
		}
		if sig == nil {
			return 0
		}
		if sig.Name == "org.freedesktop.DBus.NameOwnerChanged" {
			if len(sig.Body) == 3 && sig.Body[0] == busName && sig.Body[1] == owner {
				return 0
			}
			continue
		}
		if sig.Sender != owner || len(sig.Body) < 2 {
			continue
		}
		if sigID, _ := sig.Body[0].(uint32); sigID != id {
			continue
		}
		if rec, ok := readRecord(dir, p.group); !ok || rec != me {
			return 0
		}
		switch sig.Name {
		case iface + ".ActivationToken":
			token, _ = sig.Body[1].(string)
		case iface + ".ActionInvoked":
			if action, _ := sig.Body[1].(string); action == "default" && p.execute != "" {
				click := exec.Command("/bin/sh", "-c", p.execute)
				// The token lets the program the click starts raise its
				// window, under a compositor that asks for one.
				if token != "" {
					click.Env = append(os.Environ(), "XDG_ACTIVATION_TOKEN="+token, "DESKTOP_STARTUP_ID="+token)
				}
				// The copy has nobody to tell that the click failed.
				_ = click.Run()
			}
		case iface + ".NotificationClosed":
			// Plasma keeps an expired notification in its history, which
			// only a close through this copy clears.
			if reason, _ := sig.Body[1].(uint32); reason == closedExpired {
				continue
			}
			return 0
		}
	}
}

// remove closes the group's notification, if one is showing.
func (c *cmd) remove(ctx context.Context, group string) int {
	dir, err := Dir(c.Getenv)
	if err != nil {
		return c.fail(err)
	}
	rec, ok := readRecord(dir, group)
	var only *record
	if ok {
		conn, err := sessionBus()
		if err != nil {
			return c.fail(err)
		}
		defer conn.Close()
		if err := closeThrough(ctx, conn, rec); err != nil {
			return c.fail(fmt.Errorf("the notification service did not close it: %v", err))
		}
		// A post for the group may have replaced it since.
		only = &rec
	}
	if err := deleteRecord(dir, group, only); err != nil {
		return c.fail(err)
	}
	return 0
}

// A copy closes its notification when asked over the bus, through closer:
// GNOME's notification service takes a close, or a replace, only from the
// connection that posted the notification.
const (
	closerPath  = dbus.ObjectPath("/app/dnbg/crook/notify")
	closerIface = "app.dnbg.crook.Notify"
)

type closer struct {
	svc service
	id  uint32
	// done is closed once the service has answered a close: then the
	// notification is gone, also on a service that keeps no expired ones and
	// so answers a close of one with an error and no NotificationClosed.
	done chan struct{}
	once sync.Once
}

func (c *closer) Close() *dbus.Error {
	reply := closeReply(c.svc.close(context.Background(), c.id))
	if reply == nil || reply.Name != noAnswer {
		c.once.Do(func() { close(c.done) })
	}
	return reply
}

// noAnswer is closer's error when the notification service did not answer its
// close, which leaves open whether the notification still shows.
const noAnswer = closerIface + ".Error.NoAnswer"

// closeReply is closer's answer to a close that ended in err: the service's
// own answer, which closedAlready reads, or noAnswer when it gave none.
func closeReply(err error) *dbus.Error {
	if err == nil {
		return nil
	}
	var e dbus.Error
	if errors.As(err, &e) && !unanswered(e) {
		return &e
	}
	return dbus.NewError(noAnswer, []any{err.Error()})
}

// closeThrough has the copy of rec close its notification. Nil when it is
// closed, or was not showing.
func closeThrough(ctx context.Context, conn *dbus.Conn, rec record) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err := conn.Object(rec.bus, closerPath).CallWithContext(ctx, closerIface+".Close", 0).Err
	if err == nil || closedAlready(err) {
		return nil
	}
	// The copy ends with its notification, which may be before its answer
	// to the close is sent.
	var owned bool
	if conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, rec.bus).Store(&owned) == nil && !owned {
		return nil
	}
	return err
}

// closedAlready reports whether an error from a close means the notification
// is not showing: its copy is gone, and with it the connection that alone may
// close it, or the service is gone, or, as the spec has it do, the service
// answered that it has no such notification. Only a call that got no answer,
// from the copy or from the service it asked, leaves that open.
func closedAlready(err error) bool {
	var e dbus.Error
	return errors.As(err, &e) && !unanswered(e) && e.Name != noAnswer
}

func unanswered(e dbus.Error) bool {
	return e.Name == "org.freedesktop.DBus.Error.NoReply" || e.Name == "org.freedesktop.DBus.Error.Timeout"
}

// list prints the groups posted and not yet closed in the shape of `terminal-notifier -list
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
		if g, ok := groupOf(e.Name()); ok {
			if _, ok := readRecord(dir, g); ok {
				fmt.Fprintln(c.Stdout, g)
			}
		}
	}
	return 0
}

// closedExpired is NotificationClosed's reason for a notification that
// expired.
const closedExpired = 1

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
// entry and icon, which Herdr's Linux installer installs, and returns its id.
// The service picks how long it shows.
func (s service) notify(ctx context.Context, title, body string, actions []string) (uint32, error) {
	hints := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant("herdr-app")}
	var id uint32
	if err := s.call(ctx, "Notify", "Crook", uint32(0), "herdr-app", title, body, actions, hints, int32(-1)).Store(&id); err != nil {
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
