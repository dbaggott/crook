# dnbg-inbox

An operator inbox for coding agents running under [Herdr](https://herdr.dev):
a queue of cards, one per thing an agent's current turn asks of the operator,
with buttons that act on it. The design is
https://github.com/dbaggott/dnbg-plugins/issues/214.

It is not a Claude Code plugin, and the marketplace does not list it.

## Layout

- `core/`: the Go module `github.com/dbaggott/dnbg-plugins/dnbg-inbox/core`,
  whose `dnbg-inbox` command runs on the machine the agents run on.
- `protocol/`: JSON Schemas, with example files under `protocol/examples/`,
  for what crosses the boundary between the core and the agents and surfaces
  around it:
  - `item-list.schema.json`: what `dnbg-inbox ls --json` prints.
  - `act-result.schema.json`: what `dnbg-inbox act` prints.
  - `ask-label.schema.json`: the `inbox.ask` label an agent's workflow writes
    on its terminal to say what its turn asks.

## Install

On the agent machine, with Go and Herdr's `hc` on `PATH`:

```bash
go install github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/cmd/dnbg-inbox@<commit>
```

`<commit>` is a commit of this repo: its tags name plugin releases, not Go
module versions.

## Use

```bash
dnbg-inbox ls [--json]
dnbg-inbox act <item-id> <action-id> [--text <text>] [--for <duration>]
```

`ls` computes the items from Herdr's terminals each time it runs; the inbox
keeps no state of its own. A `blocked` agent gets an item that jumps to it; a
`done` or `idle` agent gets one item per ask in its `inbox.ask` label for its
current turn, or, with no such label, an item showing the last lines of its
screen.

`act` carries out an effect action from an item: `reply` (`--text`),
`dismiss`, `snooze` and `snooze-agent` (`--for`, Go duration syntax such as
`15m` or `4h`, default `1h`). It recomputes the item first and prints
`"result":"stale"` without acting when the item or the action is gone.
Dismiss and snooze are labels on the agent's terminal, keyed to its turn, so
the agent's next turn brings its cards back. Navigate actions, such as `jump`,
are the surface's to run.

## Develop

```bash
cd dnbg-inbox/core && go vet ./... && go test ./...
```

The tests run against a fake `hc` and validate the examples and `ls` output
against the schemas.
