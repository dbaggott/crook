// What the mod makes of the core's output, kept free of `herdr` imports so
// `node --test` can load it: the item list's parsing and grouping, the argv of
// a press, what an `act` result means for the view, an agent's status color,
// and the badge's text.
// The protocol is dnbg-inbox/protocol/; nothing here decides what an agent
// needs.

export const PROTOCOL_VERSION = 1;

// Herdr names a terminal on another machine `<machine>/<id>`; null is this
// computer, which is how `exec`'s `on` names it too.
export function machineOf(address) {
  const slash = address.indexOf("/");
  return slash < 0 ? null : address.slice(0, slash);
}

// The core on a machine knows its terminals by their bare ids; Herdr here
// knows them by the machine-qualified address.
export function qualify(machine, address) {
  return machine == null ? address : `${machine}/${address}`;
}

// The machines to ask `dnbg-inbox ls`: those with an agent among Herdr's
// terminals. A terminal is an agent when its program reports a status.
export function agentMachines(terminals) {
  const machines = new Set();
  for (const t of terminals) if (t.status) machines.add(machineOf(t.address));
  return [...machines];
}

// What, in Herdr's terminals, a fresh `ls` could answer differently: each
// agent's status and turn, and its labels, where dismiss and snooze are kept,
// when the terminal carries them (`hc ls --json` does not). This surface's
// own presses fetch again on their result regardless.
export function agentsKey(terminals) {
  return JSON.stringify(terminals.filter((t) => t.status).map((t) => [t.address, t.status, t.turn ?? null, t.labels ?? null]));
}

export function parseItemList(stdout) {
  const list = JSON.parse(stdout);
  if (list?.version !== PROTOCOL_VERSION || !Array.isArray(list.items)) {
    throw new Error(`not a version ${PROTOCOL_VERSION} item list`);
  }
  return list.items;
}

// One group per agent, in the order the machines and then their items came:
// the agent's `scope: agent` actions once on the group, taken from its first
// item since every item of an agent carries the same ones, and each item a
// card with its `scope: item` actions. Keys are machine-qualified, since two
// machines' cores can both have a `t2`.
export function groupByAgent(results) {
  const groups = new Map();
  for (const { machine, items } of results) {
    for (const item of items) {
      const key = qualify(machine, item.agent.address);
      let group = groups.get(key);
      if (!group) {
        group = {
          key,
          machine,
          agent: item.agent,
          actions: item.actions.filter((a) => a.scope === "agent"),
          actionItem: item.id,
          cards: [],
        };
        groups.set(key, group);
      }
      group.cards.push({
        key: qualify(machine, item.id),
        item,
        actions: item.actions.filter((a) => a.scope === "item"),
      });
    }
  }
  return [...groups.values()];
}

// Where a navigate action goes, as Herdr here names it.
export function navigation(machine, action) {
  if (action.target.terminal) return { terminal: qualify(machine, action.target.terminal) };
  return { url: action.target.url };
}

// The Herdr command that shows a terminal: agent.focus when a pane shows it,
// and otherwise terminal.peek. Herdr documents agent.focus as showing
// sub-agents too, but on 0.1.21 it succeeds and shows nothing on any terminal
// without a pane, a sub-agent's included.
export function showCommand(terminal, panes) {
  return panes.some((p) => p.terminal === terminal) ? "agent.focus" : "terminal.peek";
}

// The argv for `dnbg-inbox act`: the operator's text as --text, a duration as
// --for.
export function actArgs(itemId, action, input) {
  const args = ["act", itemId, action.id];
  if (action.input === "text") args.push("--text", input);
  if (action.input === "duration") args.push("--for", input);
  return args;
}

// What an `act` run means for the view: the run's `result`, `refetch` when the
// list may have changed, which a stale result says outright and an ok one
// implies, and the message to show on the card, if any. A run that printed no
// result is an error whose message is what it said on stderr; any result but
// ok or stale is an error.
export function actOutcome({ code, stdout, stderr }) {
  let result;
  try {
    result = JSON.parse(stdout);
  } catch {
    result = null;
  }
  if (typeof result !== "object" || result === null) {
    return { result: "error", refetch: false, message: stderr.trim() || `dnbg-inbox act exited ${code}` };
  }
  if (result.result === "stale") return { result: "stale", refetch: true, message: null };
  const ok = result.result === "ok";
  return { result: ok ? "ok" : "error", refetch: ok, message: result.message ?? null };
}

// The color of the message a press left: the theme's error color unless the
// press succeeded.
export function messageColor(theme, result) {
  return result === "ok" ? theme.done : theme.blocked;
}

// An agent's status in the theme's color for it. The theme has none for
// `error`, which wants attention as `blocked` does.
export function statusColor(theme, status) {
  return theme[status === "error" ? "blocked" : status] ?? theme.unknown;
}

// A card's kind in the theme's color for what it needs: an agent blocked or
// failed wants attention, one that stopped without declaring is done, and an
// ask its workflow wrote is the accent.
export function kindColor(theme, kind) {
  if (kind === "blocked" || kind === "error") return theme.blocked;
  return kind === "stopped" ? theme.done : theme.accent;
}

export function badgeText(count) {
  return count > 0 ? String(count) : null;
}
