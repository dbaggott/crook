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

// Every banner the inbox posts is in a group named for its card's key, so
// the inbox's banners are the groups with this prefix, whoever posted them.
export const BANNER_GROUP_PREFIX = "dnbg-inbox-";

export function bannerGroup(key) {
  return BANNER_GROUP_PREFIX + key;
}

// The inbox's banners in `terminal-notifier -list ALL` output: tab separated,
// a header row, the group in the first column.
export function parseBannerList(stdout) {
  const groups = new Set();
  for (const row of stdout.split("\n").slice(1)) {
    const group = row.split("\t")[0];
    if (group.startsWith(BANNER_GROUP_PREFIX)) groups.add(group);
  }
  return groups;
}

// Which banners to post and which to remove after a fetch. `delivered` is the
// inbox's banners in Notification Center; `seen` is the card keys already
// accounted for; `keys` are the cards now; `seed` is the cards of machines
// answering for the first time since the mod started, or since they last had
// no agent; `active` is whether Herdr is the active app. A card new to `seen`
// gets a banner only while Herdr is not active and its machine is not
// seeding: the operator saw it arrive, or it was there before the mod could
// see it. Every banner whose card is gone is removed, those from an earlier
// run included. `seen` comes back as `keys`, so a card that leaves and returns
// is new again.
export function bannerPlan({ delivered, seen, keys, seed, active }) {
  const now = new Set(keys);
  const post = active ? [] : keys.filter((k) => !seen.has(k) && !seed.has(k));
  const remove = [...delivered].filter((g) => !now.has(g.slice(BANNER_GROUP_PREFIX.length)));
  return { post, remove, seen: now };
}

// terminal-notifier reads each value as a property list, so a value whose
// first non-blank character starts one is misread unless the value starts
// with a backslash, and a leading backslash is dropped. Nothing past the
// first character needs it.
export function notifierValue(text) {
  return /^(\s*[[({<"]|\\)/.test(text) ? `\\${text}` : text;
}

function shellQuote(s) {
  return `'${s.replaceAll("'", `'\\''`)}'`;
}

// The shell command a banner's click runs: `herdr-app do <command>` on the
// card's agent, the way a press of Jump shows it.
export function showShellCommand(herdrApp, command, terminal) {
  return [herdrApp, "do", command, JSON.stringify({ terminal })].map(shellQuote).join(" ");
}

// The terminal-notifier argv for a card's banner: the agent as title, where
// it runs as subtitle, the ask's first line as message. `click` is the shell
// command a click runs, or null when there is none; a click activates Herdr
// either way.
export function bannerArgs(group, card, click) {
  const { agent } = group;
  const args = [
    "-title", agent.title || agent.address,
    "-message", card.item.ask.text.split("\n")[0] || card.item.ask.kind,
    "-group", bannerGroup(card.key),
    "-activate", "dev.herdr.app",
  ];
  if (agent.where) args.push("-subtitle", agent.where);
  if (click) args.push("-execute", click);
  return args.map((v, i) => (i % 2 ? notifierValue(v) : v));
}

// What a notifier run that failed means for the operator, as a line for the
// inbox's failures: null when it succeeded.
export function notifierFailure({ code, stderr }) {
  if (code === 0) return null;
  if (code === 3) return "Notifications are not allowed for Herdr Inbox. Allow them in System Settings → Notifications → Herdr Inbox.";
  return stderr.trim() || `the notifier exited ${code}`;
}
