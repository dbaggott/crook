// Command crook lists what each agent asks of the operator, takes the agents'
// reports of it, and carries out the operator's presses on those asks.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/assistant"
	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/github"
	"github.com/dbaggott/crook/core/identity"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/notify"
	"github.com/dbaggott/crook/core/peer"
	"github.com/dbaggott/crook/core/presence"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/push"
	"github.com/dbaggott/crook/core/selfupgrade"
	"github.com/dbaggott/crook/core/serve"
	"github.com/dbaggott/crook/core/setup"
	"github.com/dbaggott/crook/core/store"
	"github.com/dbaggott/crook/core/webpush"
	"github.com/dbaggott/crook/core/writer"
	herdrmod "github.com/dbaggott/crook/surfaces/herdr-mod"
	"github.com/tink-crypto/tink-go/v2/tink"
)

// version is this build's release version, which a release sets with
// -ldflags "-X main.version=<version>".
var version = "dev"

const usage = `usage: crook <command>

  setup         sets crook up on this machine: adds it to Herdr (if installed)
                and your coding agents, and runs the service your phone
                connects to. See also: crook setup --help
  status        shows details of the current installation
  peer          introduces this machine to your other machines, and lists
                and removes them. See also: crook peer --help
  decisions     looks back at what your agents asked of you on this machine
                and what came of it: crook decisions [<words>...] [--last <n>]
                [--reacted] [--json], or crook decisions <id> for all of one.
                --reacted has those whose card you reacted to, and counts them
  assistant     answers your agents for you, within what you tell it:
                crook assistant on "<what it may answer>"
                [--merge <owner/repo>]... [--wait <duration>] turns it on,
                --wait being how long a card may wait for it before you see
                it, 0 to 10m, and 60s until you say; crook assistant off
                turns it off, both on all your machines that crook peer
                introduced, and crook assistant shows what you set and what it
                did here. on without words keeps them
  self-upgrade  upgrades crook and runs crook setup
  version       prints crook's version

Commands for agents:

  ask <question> --about <work> [--option <answer>]... [--recommend <answer>]
      [--go-ahead] [--expires <duration>]
      puts a decision to the operator and prints its id at once. --about is
      the work it is about, best as a URL. --go-ahead says that you act on
      your recommendation until you are told otherwise; without it, you wait.
      It stays open until it is settled, or for --expires, such as 48h
  wait <id> [--timeout <duration>]
      ends when the decision is settled, and prints it as JSON: its state,
      answered, withdrawn or expired, the answer, and settledBy. Any agent
      may wait on it, also after the one that asked has ended. After
      --timeout, 0 to only look, it prints the open decision and exits 3
  withdraw <id>
      settles a decision that no longer needs an answer

Low-level commands, used by crook itself and by scripts:

  ls [--json]
      prints the cards
  act <item-id> <action-id> [--ask <key>] [--text <text>]
      [--answer <key>=<text>]... [--choose <key>=<option>]...
      [--tick <key>=<action-id>]... [--tell-later]
      presses a card's button, both named as in ls --json
  outside [<mark>]
      prints a mark of the cards that no change in Herdr announces, once it is
      not <mark>, or after a minute as it is, for the Herdr mod to follow them
  tell <item-id> <text>
      tells a card's agent what act --tell-later left untold
  react <request>
      keeps a reaction to a card for crook decisions, and tells no agent: the
      JSON of protocol/react-request.schema.json
  judge
      judges one card for the assistant: a request on standard input, a verdict
      on standard output, as protocol/assistant.md says
  serve
      serves the cards to your phone; setup runs it as a service
  report <pid> [--session <id>]
      tells crook what the agent whose process has that pid needs: a report
      on standard input, as protocol/contract.md says. --session names one
      session of a process that runs several at once
  report --last <pid> [--session <id>]
      prints what crook has of the agent, for the next report to go on from
  hook <harness> <pid>
      tells crook what an agent needs, from the agent's hooks
  await-reply <harness> <pid>
      waits, as a hook in the background, for your reply to the agent's turn
  notify post --group <group> --title <title> --message <message>
      [--execute <command>]
      shows a desktop banner
  notify remove <group>
      removes a group's banner
  notify list
      lists the banners showing
`

const setupUsage = `usage: crook setup [flags]

Sets crook up on this machine, then prints crook status:

  Herdr   adds crook's mod to Herdr's app, if the app is installed here
  Hooks   installs hooks in your coding agents, so that they tell crook what
          they need from you
  Phone   runs a server for crook's phone app and publishes it on your tailnet
          with tailscale serve, where only your Tailscale login can use it,
          apart from the one-time introduction of crook peer.
          Needs Tailscale, with HTTPS certificates enabled

It asks about the hooks and the phone, and remembers your answers. Every run
does all of it, bringing what is installed up to date, so run it again after
an upgrade.

  --hooks, --no-hooks   install the hooks, or remove them, without asking
  --phone, --no-phone   set up the server, or stop and remove it, without
                        asking. Give --phone again after this machine's
                        Tailscale name or login changes
  --layout <name>       the Herdr layout to show crook in (default "crook")
  --dev <dir>           use the mod in the crook source tree <dir>, for
                        working on crook
`

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "crook: %v\n", err)
		os.Exit(1)
	}
	in := newInbox(store.Open(config.AgentsPath(os.Getenv, home)), integration.Integrations(), github.ExecRunner{})
	in.Panes = integration.NewTmux()
	setting := assistant.File(config.AssistantPath(os.Getenv, home))
	in.WaitFor = func(it inbox.Item) time.Duration { return setting.WaitFor(it, time.Now()) }
	os.Exit(run(context.Background(), in, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// newInbox is the inbox with every subject provider registered, and the merge.
func newInbox(s *store.Store, integrations []integration.Integration, gh github.Runner) *inbox.Inbox {
	in := inbox.New(s, integrations)
	in.Providers = []inbox.SubjectProvider{github.PRProvider{Runner: gh}}
	in.Merger = github.Merger{Runner: gh}
	return in
}

// run is the command with its dependencies passed in; it returns the exit
// code: 0 when it did what was asked, or found the item stale; 1 on an
// error; 2 on a usage error; exitOpen when a wait ran out of time.
func run(ctx context.Context, in *inbox.Inbox, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "ls":
		return ls(ctx, in, args[1:], stdout, stderr)
	case "outside":
		return outside(ctx, in, args[1:], stdout, stderr)
	case "act":
		return act(ctx, in, args[1:], stdout, stderr)
	case "tell":
		if len(args) != 3 {
			fmt.Fprint(stderr, usage)
			return 2
		}
		return writeResult(stdout, stderr, in.Tell(ctx, args[1], args[2]))
	case "react":
		return react(in, args[1:], stdout, stderr)
	case "ask":
		return ask(ctx, in, args[1:], stdout, stderr)
	case "wait":
		return wait(ctx, in, args[1:], stdout, stderr)
	case "withdraw":
		return withdraw(ctx, in, args[1:], stderr)
	case "decisions":
		return lookBack(ctx, in, args[1:], stdout, stderr)
	case "assistant":
		return setAssistant(in, args[1:], stdout, stderr)
	case assistant.JudgeCommand:
		if err := assistant.Claude(ctx, stdin, stdout); err != nil {
			fmt.Fprintf(stderr, "crook judge: %v\n", err)
			return 1
		}
		return 0
	case "serve":
		return serveCards(ctx, in, args[1:], stderr)
	case "setup":
		return setUp(ctx, args[1:], stdout, stderr)
	case "status":
		return status(ctx, args[1:], stdout, stderr)
	case "report":
		return report(ctx, in, args[1:], stdin, stdout, stderr)
	case "hook":
		// Claude Code stops the hook of a prompt that was refused.
		ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
		defer stop()
		writer.Main(ctx, hookEnv(in, stdin, stdout, stderr), args[1:])
		return 0
	case writer.PreludeCommand:
		if err := writer.ReadPrelude(ctx, hookEnv(in, stdin, stdout, stderr), args[1:]); err != nil {
			fmt.Fprintf(stderr, "crook %s: %v\n", args[0], err)
			return 1
		}
		return 0
	case writer.WatchCommand:
		if err := writer.WatchPrompt(ctx, hookEnv(in, stdin, stdout, stderr), args[1:]); err != nil {
			fmt.Fprintf(stderr, "crook %s: %v\n", args[0], err)
			return 1
		}
		return 0
	case "await-reply":
		ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
		defer stop()
		return writer.AwaitReply(ctx, hookEnv(in, stdin, stdout, stderr), args[1:])
	case "notify":
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintf(stderr, "crook notify: %v\n", err)
			return 1
		}
		return notify.Main(ctx, notify.Env{Getenv: os.Getenv, Self: []string{exe, "notify"}, Stdout: stdout, Stderr: stderr}, args[1:])
	case "peer":
		return peers(ctx, args[1:], stdout, stderr)
	case "self-upgrade":
		return selfUpgrade(ctx, args[1:], stdout, stderr)
	case "version":
		if len(args) != 1 {
			fmt.Fprint(stderr, usage)
			return 2
		}
		fmt.Fprintln(stdout, version)
		return 0
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "crook: unknown command %q\n%s", args[0], usage)
	return 2
}

// hookEnv is what a hook of an agent's harness runs with here. It goes on
// without a config it cannot read.
func hookEnv(in *inbox.Inbox, stdin io.Reader, stdout, stderr io.Writer) writer.Env {
	home, _ := os.UserHomeDir()
	c, _ := config.Read(config.Path(os.Getenv, home))
	hosted := in.Hosted(os.Getenv)
	return writer.Env{
		In: stdin, Out: stdout, Err: stderr,
		Inbox: in, Agent: writer.AgentProcess, Detached: writer.Detached,
		Getenv: os.Getenv, Args: process.Args, Children: process.Children,
		Settle: writer.Settle(hosted), Hosted: hosted, Limited: c.Limited(), Now: time.Now,
		Lives: process.Lives, Detach: detach,
	}
}

// detach starts this crook with args in a session of its own, so that the
// harness neither waits for it nor stops it with the hook.
func detach(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	c := exec.Command(exe, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

func ls(ctx context.Context, in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the item list as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	l, err := in.Items(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "crook ls: %v\n", err)
		return 1
	}
	for _, u := range l.Unread {
		fmt.Fprintf(stderr, "crook ls: could not read an agent: %v\n", u)
	}
	for _, u := range l.Unreadable {
		fmt.Fprintf(stderr, "crook ls: could not read %s: %s\n", u.Title, u.Error)
	}
	if *asJSON {
		items := inbox.WithReadings(l.Items, in.Read(ctx, inbox.Subjects(l.Items)))
		return writeJSON(stdout, stderr, inbox.ItemList{ProtocolVersion: inbox.ProtocolVersion, CrookVersion: version, Items: items, Unreadable: l.Unreadable, Reactions: inbox.Reactions})
	}
	for _, it := range l.Items {
		for _, a := range it.Asks {
			first, _, _ := strings.Cut(a.Text, "\n")
			fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\n", it.ID, cmp.Or(it.Agent.Where, it.Agent.Folder), a.Key, a.Kind, first)
		}
	}
	return 0
}

// outsideWait is how long outside waits for a change at most. Whoever ran it
// may have gone, and nothing else ends it then.
const outsideWait = time.Minute

// outside waits for the cards that no change in Herdr announces to change.
func outside(ctx context.Context, in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	if len(args) > 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	was := ""
	if len(args) == 1 {
		was = args[0]
	}
	ctx, stop := context.WithTimeout(ctx, outsideWait)
	defer stop()
	mark, err := in.AwaitOutside(ctx, was)
	if err != nil {
		fmt.Fprintf(stderr, "crook outside: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, mark)
	return 0
}

// lastReport is what report --last prints: the agent's last report as it was
// written, and what the operator's presses left since.
type lastReport struct {
	Report    string `json:"report,omitempty"`
	Dismissed string `json:"dismissed,omitempty"`
	Refused   string `json:"refused,omitempty"`
}

// report takes an agent's report, or prints its last one.
func report(ctx context.Context, in *inbox.Inbox, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	session := fs.String("session", "", "the session, in a process that runs several at once")
	last := fs.Bool("last", false, "print the agent's last report")
	pos, ok := parse(fs, args)
	if !ok {
		return 2
	}
	pid := 0
	if len(pos) == 1 {
		pid, _ = strconv.Atoi(pos[0])
	}
	if pid <= 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	failed := func(err error) int {
		fmt.Fprintf(stderr, "crook report: %v\n", err)
		return 1
	}
	r, err := in.Reporter(ctx, pid, *session)
	if r.Name() == "" {
		return failed(err)
	}
	if *last {
		rec := r.Record()
		return writeJSON(stdout, stderr, lastReport{rec.Report, rec.Dismissed, rec.Refused})
	}
	// An integration that can't be read costs the report nothing: it is kept
	// all the same.
	text, err := io.ReadAll(stdin)
	if err != nil {
		return failed(err)
	}
	if err := in.Take(ctx, r.In(integration.PaneOf(os.Getenv)), func(store.Record) (inbox.Told, error) {
		return inbox.Told{Report: strings.TrimSpace(string(text))}, nil
	}); err != nil {
		return failed(err)
	}
	return 0
}

// parse parses args with fs, whose flags may follow the positional arguments,
// which the flag package alone would not parse, and returns those.
func parse(fs *flag.FlagSet, args []string) (pos []string, ok bool) {
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, false
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	return pos, true
}

func act(ctx context.Context, in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("act", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ask := fs.String("ask", "", "the key of the ask whose button it is, for a button of one ask")
	text := fs.String("text", "", "the text to send, for a button that takes text, such as a picker's typed option")
	tellLater := fs.Bool("tell-later", false, "leave telling the agent of a merge to crook tell, with the result's untold")
	var answers []inbox.Answer
	// An --answer and each --choose for one ask are one answer.
	each := func(add func(a *inbox.Answer, value string) error) func(string) error {
		return func(v string) error {
			key, value, ok := strings.Cut(v, "=")
			if !ok || key == "" {
				return errors.New("want <ask key>=<answer>")
			}
			i := slices.IndexFunc(answers, func(a inbox.Answer) bool { return a.Ask == key })
			if i < 0 {
				i, answers = len(answers), append(answers, inbox.Answer{Ask: key})
			}
			return add(&answers[i], value)
		}
	}
	fs.Func("answer", "the answer to one ask, as <ask key>=<text>, for Reply and Answer; give it once for each ask to answer",
		each(func(a *inbox.Answer, text string) error {
			if a.Text != "" {
				return fmt.Errorf("two answers to the ask %s", a.Ask)
			}
			a.Text = text
			return nil
		}))
	fs.Func("choose", "the option that answers one ask, as <ask key>=<option>, for Reply and Answer; give it once for each option, several for an ask that takes several",
		each(func(a *inbox.Answer, option string) error {
			a.Options = append(a.Options, option)
			return nil
		}))
	fs.Func("tick", "the ticked action of one ask, as <ask key>=<action id>, for Reply to carry out; give it once for each",
		each(func(a *inbox.Answer, action string) error {
			if a.Action != "" {
				return fmt.Errorf("two actions ticked for the ask %s", a.Ask)
			}
			a.Action = action
			return nil
		}))
	pos, ok := parse(fs, args)
	if !ok {
		return 2
	}
	if len(pos) != 2 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	return writeResult(stdout, stderr, in.Act(ctx, inbox.Press{ItemID: pos[0], ActionID: pos[1], Ask: *ask, Text: *text, Answers: answers, TellLater: *tellLater}))
}

// react keeps the operator's reaction to a card.
func react(in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var r inbox.ReactRequest
	var e store.Event
	err := json.Unmarshal([]byte(args[0]), &r)
	if err == nil {
		e, err = r.Event(time.Now())
	}
	if err == nil {
		err = in.Store.Append(e)
	}
	if err != nil {
		return writeResult(stdout, stderr, inbox.Failed(err))
	}
	return writeResult(stdout, stderr, inbox.ActResult{ProtocolVersion: inbox.ProtocolVersion, Result: inbox.ResultOK})
}

// writeResult prints res and returns the exit code it calls for.
func writeResult(stdout, stderr io.Writer, res inbox.ActResult) int {
	if code := writeJSON(stdout, stderr, res); code != 0 {
		return code
	}
	if res.Result == inbox.ResultError {
		return 1
	}
	return 0
}

// serveCards runs the server until the process is told to stop.
func serveCards(ctx context.Context, in *inbox.Inbox, args []string, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	failed := func(err error) int {
		fmt.Fprintf(stderr, "crook serve: %v\n", err)
		return 1
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return failed(err)
	}
	c, err := config.Read(config.Path(os.Getenv, home))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return failed(err)
	}
	var level slog.Level
	if c.Log != "" {
		if err := level.UnmarshalText([]byte(c.Log)); err != nil {
			return failed(fmt.Errorf("the config's log level: %w", err))
		}
	}
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))
	id, err := identity.Open(config.IdentityPath(os.Getenv, home))
	if err != nil {
		return failed(err)
	}
	signer, err := id.Signer()
	if err != nil {
		return failed(err)
	}
	peers := peerStore(home)
	relay := peer.NewRelay(peers, id.ID, signer, &http.Client{Timeout: 10 * time.Second}, serve.HTTPSPort, log)
	pusher := newPusher(config.PhonesPath(os.Getenv, home), config.KeyPath(os.Getenv, home), c.Server.Host, relay.Held, log)
	browsers, err := webpush.Open(config.BrowsersPath(os.Getenv, home), c.Server.Host, &http.Client{}, relay.Held, peers.Has, time.Now, log)
	if err != nil {
		log.Warn("could not read the registered browsers; each registers again when its page is opened", "error", err)
	}
	in.Panes = integration.NewTmux()
	setting := assistant.File(config.AssistantPath(os.Getenv, home))
	helper := &assistant.Autopilot{Inbox: in, Setting: setting, Sharing: assistant.NewSharing(setting, relay, time.Now, log), Judge: assistant.Judging(c.Assistant), Now: time.Now, Log: log}
	srv, err := serve.New(in, c.Server, id, peers, pusher, browsers, presence.IOReg(), relay, helper, version, time.Now, log)
	if err != nil {
		return failed(err)
	}
	l, err := serve.Listen(serve.Port)
	if err != nil {
		return failed(err)
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := srv.Run(ctx, l); err != nil {
		return failed(err)
	}
	return 0
}

// setUp sets this machine up as package setup says, asking on a terminal.
func setUp(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	var opts setup.Options
	fs.StringVar(&opts.Layout, "layout", setup.DefaultLayout, "")
	fs.StringVar(&opts.Dev, "dev", "", "")
	hooks, noHooks := fs.Bool("hooks", false, ""), fs.Bool("no-hooks", false, "")
	phone, noPhone := fs.Bool("phone", false, ""), fs.Bool("no-phone", false, "")
	// The Android app names --serve, which crooks from before --phone take too.
	fs.BoolVar(phone, "serve", false, "")
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, setupUsage)
		return 0
	}
	if err != nil || fs.NArg() != 0 {
		fmt.Fprint(stderr, setupUsage)
		return 2
	}
	for _, choice := range []struct {
		name    string
		yes, no *bool
		opt     **bool
	}{
		{"hooks", hooks, noHooks, &opts.Hooks},
		{"phone", phone, noPhone, &opts.Phone},
	} {
		if *choice.yes && *choice.no {
			fmt.Fprintf(stderr, "crook setup: give --%s or --no-%s, not both\n", choice.name, choice.name)
			return 2
		}
		if *choice.yes || *choice.no {
			*choice.opt = choice.yes
		}
	}
	env, err := setupEnv(ctx, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "crook setup: %v\n", err)
		return 1
	}
	if isTerminal(os.Stdin) && isTerminal(os.Stdout) {
		env.Ask = setup.TerminalAsk(os.Stdin, stdout)
	}
	return setup.Run(ctx, env, opts)
}

func status(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	env, err := setupEnv(ctx, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "crook status: %v\n", err)
		return 1
	}
	return setup.Status(ctx, env)
}

// setupEnv is this machine, with nobody to ask.
func setupEnv(ctx context.Context, stdout, stderr io.Writer) (setup.Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return setup.Env{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return setup.Env{}, err
	}
	runner := setup.ExecRunner{}
	loginPath, err := loginPath(ctx, runner)
	if err != nil {
		return setup.Env{}, err
	}
	return setup.Env{
		OS: runtime.GOOS, Getenv: os.Getenv, Home: home, Version: version, Executable: exe,
		LoginPath: loginPath, Shell: loginShell(), Mod: herdrmod.Files, Runner: runner,
		// Proxy unset: the server is on localhost.
		HTTP: &http.Client{Transport: &http.Transport{}},
		Out:  stdout, Err: stderr,
	}, nil
}

// selfUpgrade upgrades crook the way it was installed and runs the new
// build's setup.
func selfUpgrade(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	failed := func(err error) int {
		fmt.Fprintf(stderr, "crook self-upgrade: %v\n", err)
		return 1
	}
	exe, err := os.Executable()
	if err != nil {
		return failed(err)
	}
	loginPath, err := loginPath(ctx, setup.ExecRunner{})
	if err != nil {
		return failed(err)
	}
	return selfupgrade.Run(ctx, selfupgrade.Env{
		Version: version, Executable: exe, LoginPath: loginPath, Environ: os.Environ(),
		LatestRelease: selfupgrade.LatestRelease, Installer: selfupgrade.Installer,
		HTTP:  &http.Client{Timeout: time.Minute},
		Stdin: os.Stdin, Out: stdout, Err: stderr,
	})
}

// loginShell is $SHELL or else zsh.
func loginShell() string { return cmp.Or(os.Getenv("SHELL"), "/bin/zsh") }

// loginPath is the PATH of the login shell.
func loginPath(ctx context.Context, r setup.Runner) (string, error) {
	path, err := setup.LoginPath(ctx, r, loginShell())
	if err != nil {
		return "", fmt.Errorf("could not read your login shell's PATH: %w", err)
	}
	return path, nil
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// peerStore returns this machine's peers and open invite.
func peerStore(home string) *peer.Store {
	return peer.Open(config.PeersPath(os.Getenv, home), config.InvitePath(os.Getenv, home))
}

// peers runs crook peer, as package peer says.
func peers(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(stderr, "crook peer: %v\n", err)
		return 1
	}
	c, err := config.Read(config.Path(os.Getenv, home))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stderr, "crook peer: %v\n", err)
		return 1
	}
	return peer.Main(ctx, peer.Env{
		Store: peerStore(home),
		Self: func() (inbox.PeerIdentity, tink.Signer, error) {
			id, err := identity.Open(config.IdentityPath(os.Getenv, home))
			if err != nil {
				return inbox.PeerIdentity{}, nil, err
			}
			signer, err := id.Signer()
			return inbox.PeerIdentity{ID: id.ID, PublicKey: id.PublicKey}, signer, err
		},
		Host:   c.Server.Host,
		Port:   serve.HTTPSPort,
		Client: &http.Client{Timeout: 10 * time.Second},
		Retry:  peer.DefaultRetry,
		Now:    time.Now,
		Stdout: stdout,
		Stderr: stderr,
	}, args)
}

// newPusher returns the pusher of the machine host, whose cards carry the
// peers' presence that held returns, and which sends nothing without a usable
// key: the app is useful without notifications.
func newPusher(phonesPath, keyPath, host string, held func() []inbox.PresenceEntry, log *slog.Logger) *push.Pusher {
	phones, err := push.OpenPhones(phonesPath)
	if err != nil {
		log.Warn("could not read the registered phones; each registers again when the app is opened", "error", err)
	}
	key, err := push.ReadKey(keyPath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		log.Info("no Firebase key, so phones get no notifications", "key", keyPath)
	case err != nil:
		log.Warn("phones get no notifications", "error", err)
	default:
		return push.NewPusher(phones, push.NewFirebase(key), host, held, log)
	}
	return push.NewPusher(phones, nil, host, nil, log)
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	if err := inbox.WriteJSON(stdout, v); err != nil {
		fmt.Fprintf(stderr, "crook: %v\n", err)
		return 1
	}
	return 0
}
