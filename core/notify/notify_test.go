package notify

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// selfEnv makes the test binary run `crook notify` with its arguments, so
// that post's detached copy is a copy of the code under test.
const selfEnv = "CROOK_NOTIFY_TEST_SELF"

func TestMain(m *testing.M) {
	if os.Getenv(selfEnv) != "" {
		os.Exit(Main(context.Background(), Env{Getenv: os.Getenv, Self: []string{os.Args[0]}, Stdout: os.Stdout, Stderr: os.Stderr}, os.Args[1:]))
	}
	os.Exit(m.Run())
}

const busConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:tmpdir=/tmp</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

// privateBus starts a session bus of the test's own, with no service on it
// and no service it can start, and points this process and the copies of
// crook it runs at it, with a runtime directory of the test's own.
func privateBus(t *testing.T) {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("CI needs dbus-daemon for these tests")
		}
		t.Skip("no dbus-daemon here")
	}
	conf := filepath.Join(t.TempDir(), "bus.conf")
	if err := os.WriteFile(conf, []byte(busConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(daemon, "--config-file="+conf, "--nofork", "--print-address=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("dbus-daemon printed no address: %v", err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(addr))
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
}

// fakeService is a notification service on the private bus. Like GNOME 46's,
// it closes or replaces a notification only for the connection that posted
// it.
type fakeService struct {
	conn *dbus.Conn
	// markup is whether it says it reads bodies as markup.
	markup bool
	// onClose runs as it takes a close, before it answers.
	onClose func()

	mu     sync.Mutex
	last   uint32
	posted []posted
	closed []uint32
	poster map[uint32]dbus.Sender
}

type posted struct {
	replaces    uint32
	title, body string
	actions     []string
	id          uint32
}

func startService(t *testing.T, f *fakeService) *fakeService {
	t.Helper()
	conn, err := sessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	f.conn = conn
	if err := conn.Export(f, objectPath, iface); err != nil {
		t.Fatal(err)
	}
	if reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("could not own %s: %v %v", busName, reply, err)
	}
	return f
}

func (f *fakeService) GetCapabilities() ([]string, *dbus.Error) {
	caps := []string{"actions", "body"}
	if f.markup {
		caps = append(caps, "body-markup")
	}
	return caps, nil
}

var invalidID = dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"Invalid notification ID"})

func (f *fakeService) Notify(sender dbus.Sender, app string, replaces uint32, icon, title, body string, actions []string, hints map[string]dbus.Variant, timeout int32) (uint32, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := replaces
	if id != 0 && f.poster[id] != sender {
		return 0, invalidID
	}
	if id == 0 {
		f.last++
		id = f.last
	}
	if f.poster == nil {
		f.poster = map[uint32]dbus.Sender{}
	}
	f.poster[id] = sender
	f.posted = append(f.posted, posted{replaces, title, body, actions, id})
	return id, nil
}

func (f *fakeService) CloseNotification(sender dbus.Sender, id uint32) *dbus.Error {
	f.mu.Lock()
	if f.poster[id] != sender {
		f.mu.Unlock()
		return invalidID
	}
	delete(f.poster, id)
	f.closed = append(f.closed, id)
	f.mu.Unlock()
	if f.onClose != nil {
		f.onClose()
	}
	f.emit("NotificationClosed", id, uint32(3))
	return nil
}

func (f *fakeService) closedIDs() []uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]uint32(nil), f.closed...)
}

func (f *fakeService) emit(name string, args ...any) {
	_ = f.conn.Emit(objectPath, iface+"."+name, args...)
}

func (f *fakeService) posts() []posted {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]posted(nil), f.posted...)
}

// crook runs `crook notify` with args as a process of its own, failing the
// test if anything it started holds its output after it exits.
func crook(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Env = append(os.Environ(), selfEnv+"=1")
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("crook notify %q exited, but something it started still holds its output", args)
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("crook notify %q: %v", args, err)
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

func post(t *testing.T, group, execute string) {
	t.Helper()
	args := []string{"post", "--group", group, "--title", "agent " + group, "--message", "asks <you> & waits"}
	if execute != "" {
		args = append(args, "--execute", execute)
	}
	if _, stderr, code := crook(t, args...); code != 0 {
		t.Fatalf("post %s: exit %d: %s", group, code, stderr)
	}
}

func recordOf(t *testing.T, group string) (record, bool) {
	t.Helper()
	dir, err := Dir(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	return readRecord(dir, group)
}

// eventually waits for cond, failing the test when it does not hold within a
// few seconds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting until %s", what)
}

func exited(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func TestPostShowsTheNotificationAndKeepsItsIdWhileItShows(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	post(t, "crook-a", "true")
	posts := f.posts()
	if len(posts) != 1 {
		t.Fatalf("posted %d notifications, want 1", len(posts))
	}
	p := posts[0]
	if p.title != "agent crook-a" || p.body != "asks <you> & waits" || p.replaces != 0 || strings.Join(p.actions, ",") != "default,Show" {
		t.Errorf("posted %+v", p)
	}
	rec, ok := recordOf(t, "crook-a")
	if !ok || rec.id != p.id {
		t.Fatalf("the group's file holds %+v (%v), want id %d", rec, ok, p.id)
	}
	if exited(rec.pid) {
		t.Errorf("no copy stays to act for the notification")
	}
}

func TestABodyIsEscapedForAServiceThatReadsMarkup(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{markup: true})
	post(t, "crook-a", "")
	if p := f.posts()[0]; p.body != "asks &lt;you&gt; &amp; waits" || len(p.actions) != 0 {
		t.Errorf("posted %+v", p)
	}
}

func TestPostFailsWithoutANotificationService(t *testing.T) {
	privateBus(t)
	_, stderr, code := crook(t, "post", "--group", "crook-a", "--title", "t", "--message", "m")
	if code == 0 || !strings.Contains(stderr, "no notification service answers") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if _, ok := recordOf(t, "crook-a"); ok {
		t.Errorf("a file was kept for a notification never posted")
	}
}

func TestPostFailsWithoutASessionBus(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "none"))
	_, stderr, code := crook(t, "post", "--group", "crook-a", "--title", "t", "--message", "m")
	if code == 0 || !strings.Contains(stderr, "no D-Bus session bus") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestEveryCommandNeedsTheRuntimeDirectory(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	for _, args := range [][]string{{"post", "--group", "crook-a", "--message", "m"}, {"remove", "crook-a"}, {"list"}} {
		if _, stderr, code := crook(t, args...); code != 1 || !strings.Contains(stderr, "$XDG_RUNTIME_DIR is not set") {
			t.Errorf("%q: exit %d, stderr %q", args, code, stderr)
		}
	}
}

func TestAGroupIsAnyText(t *testing.T) {
	privateBus(t)
	startService(t, &fakeService{})
	for _, g := range []string{"crook-vps/t8:1:2:x", ".lock", "..", "100%"} {
		post(t, g, "")
	}
	if stdout, _, _ := crook(t, "list"); stdout != "GroupID\n..\n.lock\n100%\ncrook-vps/t8:1:2:x\n" {
		t.Errorf("list: %q", stdout)
	}
	for _, g := range []string{"crook-vps/t8:1:2:x", ".lock", "..", "100%"} {
		if _, stderr, code := crook(t, "remove", g); code != 0 {
			t.Errorf("remove %q: exit %d: %s", g, code, stderr)
		}
	}
	if stdout, _, _ := crook(t, "list"); stdout != "GroupID\n" {
		t.Errorf("after removing them all, list: %q", stdout)
	}
	if _, _, code := crook(t, "post", "--group", "", "--message", "m"); code != 2 {
		t.Errorf("post with no group: exit %d, want 2", code)
	}
}

func TestAClickRunsTheCommand(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	clicked := filepath.Join(t.TempDir(), "clicked")
	post(t, "crook-a", "echo clicked >> "+clicked)
	f.emit("ActionInvoked", f.posts()[0].id, "default")
	eventually(t, "the click command ran", func() bool {
		b, _ := os.ReadFile(clicked)
		return string(b) == "clicked\n"
	})
}

func TestACloseRemovesTheFileAndEndsTheCopy(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	post(t, "crook-a", "true")
	rec, _ := recordOf(t, "crook-a")
	f.emit("NotificationClosed", rec.id, uint32(2))
	eventually(t, "the file is gone and the copy exited", func() bool {
		_, ok := recordOf(t, "crook-a")
		return !ok && exited(rec.pid)
	})
}

func TestRemoveClosesTheNotification(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	post(t, "crook-a", "true")
	rec, _ := recordOf(t, "crook-a")
	if _, stderr, code := crook(t, "remove", "crook-a"); code != 0 {
		t.Fatalf("remove: exit %d: %s", code, stderr)
	}
	if closed := f.closedIDs(); len(closed) != 1 || closed[0] != rec.id {
		t.Errorf("closed %v, want [%d]", closed, rec.id)
	}
	if _, ok := recordOf(t, "crook-a"); ok {
		t.Errorf("the group's file is still there")
	}
	eventually(t, "the copy exited", func() bool { return exited(rec.pid) })
}

// A post for the group between remove's close and its delete leaves its
// own file.
func TestRemoveLeavesTheFileOfAPostThatReplacedItsNotification(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	post(t, "crook-a", "")
	dir, err := Dir(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	later := record{id: 99, pid: os.Getpid(), bus: ":1.999"}
	f.onClose = func() {
		if err := writeRecord(dir, "crook-a", later); err != nil {
			t.Error(err)
		}
	}
	if _, stderr, code := crook(t, "remove", "crook-a"); code != 0 {
		t.Fatalf("remove: exit %d: %s", code, stderr)
	}
	if rec, ok := recordOf(t, "crook-a"); !ok || rec != later {
		t.Errorf("the group's file holds %+v (%v), want the later post's %+v", rec, ok, later)
	}
}

func TestACloseTheServiceDidNotAnswerIsNotTakenForClosed(t *testing.T) {
	for _, err := range []error{
		context.DeadlineExceeded,
		dbus.Error{Name: "org.freedesktop.DBus.Error.NoReply"},
		dbus.Error{Name: "org.freedesktop.DBus.Error.Timeout"},
	} {
		reply := closeReply(err)
		if reply == nil || closedAlready(*reply) {
			t.Errorf("the copy's answer to %v, %v, is taken for closed", err, reply)
		}
	}
	if reply := closeReply(*invalidID); reply == nil || !closedAlready(*reply) {
		t.Errorf("the service's answer that it has no such notification, %v, is not taken for closed", reply)
	}
	if closeReply(nil) != nil {
		t.Errorf("a close that worked is answered with an error")
	}
}

// Plasma reports a notification expired when its popup leaves the screen,
// and keeps it in its history until it is closed.
func TestAnExpiredNotificationIsStillClosedByRemove(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	post(t, "crook-a", "true")
	rec, _ := recordOf(t, "crook-a")
	f.emit("NotificationClosed", rec.id, uint32(closedExpired))
	if _, stderr, code := crook(t, "remove", "crook-a"); code != 0 {
		t.Fatalf("remove: exit %d: %s", code, stderr)
	}
	if closed := f.closedIDs(); len(closed) != 1 || closed[0] != rec.id {
		t.Errorf("closed %v, want [%d]", closed, rec.id)
	}
	eventually(t, "the copy exited", func() bool { return exited(rec.pid) })
}

// A service that keeps no history, as dunst, forgets a notification when it
// expires, and answers a close of it with an error and no signal.
func TestAnExpiredNotificationTheServiceForgotEndsItsCopyOnRemove(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	post(t, "crook-a", "true")
	rec, _ := recordOf(t, "crook-a")
	f.mu.Lock()
	delete(f.poster, rec.id)
	f.mu.Unlock()
	f.emit("NotificationClosed", rec.id, uint32(closedExpired))
	if _, stderr, code := crook(t, "remove", "crook-a"); code != 0 {
		t.Fatalf("remove: exit %d: %s", code, stderr)
	}
	eventually(t, "the copy exited", func() bool { return exited(rec.pid) })
}

func TestRemovingAGroupNotShowingDoesNothing(t *testing.T) {
	privateBus(t)
	if _, stderr, code := crook(t, "remove", "crook-a"); code != 0 {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

func TestListListsTheGroupsShowing(t *testing.T) {
	privateBus(t)
	startService(t, &fakeService{})
	if stdout, _, code := crook(t, "list"); code != 0 || stdout != "GroupID\n" {
		t.Errorf("before any post: exit %d, %q", code, stdout)
	}
	post(t, "crook-a", "")
	post(t, "crook-b", "")
	if _, _, code := crook(t, "remove", "crook-a"); code != 0 {
		t.Fatal("remove failed")
	}
	if stdout, _, code := crook(t, "list"); code != 0 || stdout != "GroupID\ncrook-b\n" {
		t.Errorf("exit %d, %q", code, stdout)
	}
}

func TestAPostForAGroupShowingReplacesIt(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	clicked := filepath.Join(t.TempDir(), "clicked")
	post(t, "crook-a", "echo first >> "+clicked)
	first, _ := recordOf(t, "crook-a")
	post(t, "crook-a", "echo second >> "+clicked)
	second, _ := recordOf(t, "crook-a")
	if closed := f.closedIDs(); len(closed) != 1 || closed[0] != first.id {
		t.Errorf("closed %v, want the first, %d", closed, first.id)
	}
	if second.id == first.id || second.pid == first.pid {
		t.Fatalf("the second post is %+v, after %+v", second, first)
	}
	eventually(t, "the replaced copy exited", func() bool { return exited(first.pid) })
	f.emit("ActionInvoked", second.id, "default")
	eventually(t, "the click command ran", func() bool {
		b, _ := os.ReadFile(clicked)
		return string(b) == "second\n"
	})
	if rec, ok := recordOf(t, "crook-a"); !ok || rec != second {
		t.Errorf("the group's file holds %+v (%v), want %+v", rec, ok, second)
	}
}

// A notification service that goes away takes its notifications with it,
// and the next one may give their ids to others.
func TestTheServiceGoingAwayEndsTheCopy(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	post(t, "crook-a", "true")
	rec, _ := recordOf(t, "crook-a")
	if _, err := f.conn.ReleaseName(busName); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the file is gone and the copy exited", func() bool {
		_, ok := recordOf(t, "crook-a")
		return !ok && exited(rec.pid)
	})
	if _, stderr, code := crook(t, "remove", "crook-a"); code != 0 {
		t.Errorf("remove: exit %d: %s", code, stderr)
	}
}

func TestAFileWhoseCopyIsGoneIsNotShowing(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	post(t, "crook-a", "true")
	rec, _ := recordOf(t, "crook-a")
	if err := syscall.Kill(rec.pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the copy exited", func() bool { return exited(rec.pid) })
	if stdout, _, _ := crook(t, "list"); stdout != "GroupID\n" {
		t.Errorf("list: %q", stdout)
	}
	post(t, "crook-a", "")
	if _, stderr, code := crook(t, "remove", "crook-a"); code != 0 {
		t.Errorf("remove: exit %d: %s", code, stderr)
	}
	if closed := f.closedIDs(); len(closed) != 1 || closed[0] != f.posts()[1].id {
		t.Errorf("closed %v, want only the live one", closed)
	}
}

func TestPostsForOneGroupAtOnceShowOneNotification(t *testing.T) {
	privateBus(t)
	f := startService(t, &fakeService{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { post(t, "crook-a", "") })
	}
	wg.Wait()
	showing := map[uint32]bool{}
	for _, p := range f.posts() {
		showing[p.id] = true
	}
	for _, id := range f.closedIDs() {
		delete(showing, id)
	}
	if len(showing) != 1 {
		t.Errorf("%d notifications showing for one group, of %+v", len(showing), f.posts())
	}
}
