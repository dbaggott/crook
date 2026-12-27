// What the mod makes of the core's output, kept free of `herdr` imports so
// `node --test` can load it: the item list's parsing, the snoozes, the cards a
// press settled, the answers on a card, the argv of a press, what an `act` result means for the view,
// what the operator has not got through, the badge's text,
// and what a card's info shows.
// The protocol is protocol/; nothing here decides what an agent
// needs.

export const PROTOCOL_VERSION = 7;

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

// The machines to ask `crook ls`: those with an agent among Herdr's
// terminals. A terminal is an agent when its program reports a status.
export function agentMachines(terminals) {
  const machines = new Set();
  for (const t of terminals) if (t.status) machines.add(machineOf(t.address));
  return [...machines];
}

// The names of the machines Herdr has, from its `machines` and its
// `terminals`: those on its connection, and those an agent terminal is on.
export function knownMachines(machines, terminals) {
  return [...machines.map((m) => m.name), ...agentMachines(terminals)];
}

// Whether Herdr has a machine, `known` naming those it has; it always has
// this computer, null.
const herdrHas = (known, machine) => machine === null || known.has(machine);

// The machines to ask `crook ls`: this computer, which may hold a decision whose
// agent has ended, those in `due`, whose cards outside Herdr changed since they
// were asked, those with an agent among Herdr's terminals, those whose last answer, in `answered` by machine, still has cards, and
// those in `bannered` that a banner showing belongs to, so that a card, and its
// banner, leaves only when its own machine's answer no longer has it, or when
// Herdr no longer has its machine. `known` names the machines Herdr has, null
// for this computer.
export function machinesToAsk(terminals, answered, known, bannered = [], due = []) {
  const machines = new Set([null, ...agentMachines(terminals)]);
  const has = new Set(known);
  for (const [machine, items] of answered) if (items.length && herdrHas(has, machine)) machines.add(machine);
  for (const machine of [...bannered, ...due]) if (herdrHas(has, machine)) machines.add(machine);
  return [...machines];
}

// What, in Herdr's terminals, a fresh `ls` could answer differently: each
// agent's status and turn, and its labels, one of which the core changes with
// its record of the agent, when the terminal carries them (`hc ls --json` does
// not). This surface's
// own presses fetch again on their result regardless.
export function agentsKey(terminals) {
  return JSON.stringify(terminals.filter((t) => t.status).map((t) => [t.address, t.status, t.turn ?? null, t.labels ?? null]));
}

// An `ls --json`: its items, the reactions its core takes, none for one older
// than them, the version of the crook that sent it, or
// null when it names none, and `unread`, a line for the integrations that its
// core could not read, null when it read them all. Its error says which side to update when the
// protocol versions differ.
export function parseItemList(stdout) {
  const list = JSON.parse(stdout);
  const version = list?.protocolVersion;
  if (!Number.isInteger(version)) throw new Error("not an item list");
  if (version > PROTOCOL_VERSION) throw new Error("its crook is newer than this mod. Upgrade crook on this computer with brew or the curl installer, then run crook setup.");
  if (version < PROTOCOL_VERSION) throw new Error("its crook is older than this mod. Upgrade crook there with brew or the curl installer.");
  if (!Array.isArray(list.items)) throw new Error("not an item list");
  const unread = (list.unreadable ?? []).map((u) => `could not read ${u.title}: ${u.error}`).join("\n") || null;
  return { items: list.items, reactions: list.reactions ?? [], crookVersion: typeof list.crookVersion === "string" ? list.crookVersion : null, unread };
}

// What an agent is called: its title, or else the place it runs in.
export function agentTitle({ title, address, folder, name }) {
  return title || address || folder?.split("/").filter(Boolean).at(-1) || name;
}

// Compares two strings with their runs of digits as numbers, so `t2` comes
// before `t12`.
function naturalCompare(a, b) {
  const runs = (s) => s.match(/\d+|\D+/g) ?? [];
  const x = runs(a), y = runs(b);
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    if (x[i] === y[i]) continue;
    const numeric = /^\d/.test(x[i]) && /^\d/.test(y[i]);
    if (numeric && Number(x[i]) !== Number(y[i])) return Number(x[i]) - Number(y[i]);
    return x[i] < y[i] ? -1 : 1;
  }
  return x.length - y.length;
}

// The machines' items as cards: this computer's first, then each machine's by
// name, and within a machine by agent address or else name, none of which moves when
// Herdr's terminals change order. Keys are machine-qualified, since two
// machines' cores can both have a `t2`.
export function toCards(results) {
  const cards = results.flatMap(({ machine, items }) => items.map((item) => (
    { key: qualify(machine, item.id), agentKey: qualify(machine, item.agent.name), request: item.request ? qualify(machine, item.request) : null, machine, item })));
  const place = ({ item: { agent } }) => agent.address ?? agent.name;
  const byMachine = (a, b) => (a.machine !== null) - (b.machine !== null) || naturalCompare(a.machine ?? "", b.machine ?? "");
  for (const card of cards) if (card.item.former) card.former = formerOf(card).key;
  return cards.sort((a, b) => byMachine(a, b) || naturalCompare(place(a), place(b)));
}

// Slots, { key, shown, least }, brought in line with `entries`: the entry that
// `keyOf` gives a slot's key keeps the slot, and one without a slot gets the
// next at the end, so none arrives before another. `held` is null, or, while
// nothing may move, the height each slot's entry was drawn at, by slot key: an
// entry that left then leaves its slot empty, its `shown` null, and `least` is
// the height that the slot keeps for whatever its key shows next.
export function placeSlots(slots, entries, held, keyOf = (entry) => entry.key) {
  const byKey = new Map(entries.map((e) => [keyOf(e), e]));
  const kept = slots.flatMap((slot) => {
    const shown = byKey.get(slot.key) ?? null;
    byKey.delete(slot.key);
    if (held === null) return shown ? [{ key: slot.key, shown, least: 0 }] : [];
    const left = slot.shown !== null && slot.shown.key !== shown?.key;
    return [{ key: slot.key, shown, least: left ? Math.max(slot.least, held.get(slot.key) ?? 0) : slot.least }];
  });
  return [...kept, ...[...byKey].map(([key, shown]) => ({ key, shown, least: 0 }))];
}

// The card list's slots, one for each agent. With no card left there are none,
// so that the empty inbox shows.
export function placeCards(slots, cards, held) {
  return cards.length === 0 ? [] : placeSlots(slots, cards, held, (card) => card.agentKey);
}

// What crook 6 called a card, as `key`, which its key then began with, and
// `agentKey` do now, with
// `prefix`, what its agent's ids and requests began with, or null for a card that
// crook 6 never listed.
function formerOf({ machine, item: { agent, former } }) {
  if (!former) return null;
  const at = (id) => qualify(machine, id);
  return { key: at(former.id), agentKey: at(former.agent), prefix: at(`${former.agent}:${agent.pid}:`) };
}

// The snoozes and `aware` with what crook 6 left there moved to the cards'
// names. What is of an agent with no card yet stays, for the card to come.
export function moveFormer(cards, snoozes, aware) {
  for (const card of cards) {
    const was = formerOf(card);
    if (!was) continue;
    const moved = (id) => (id?.startsWith(was.key) ? card.key : id?.startsWith(was.prefix) ? `${card.agentKey}:${id.slice(was.prefix.length)}` : id);
    snoozes = snoozes.map((s) => (s.agentKey === was.agentKey ? { ...s, key: moved(s.key), agentKey: card.agentKey, request: moved(s.request) } : s));
    const { [was.agentKey]: request, ...rest } = aware;
    if (request !== undefined) aware = { [card.agentKey]: moved(request), ...rest };
  }
  return { snoozes, aware };
}

// The key of one ask of a card.
export const askKey = (card, ask) => `${card.key}/${ask.key}`;

const isBlocked = (card) => card.item.asks[0].kind === "blocked";

export const SNOOZE_LENGTHS = { "15m": 15 * 60000, "1h": 60 * 60000, "4h": 240 * 60000 };

// A card's snooze until a time in Unix milliseconds. A snooze of a card made
// from a turn's asks is of their request, and holds over its repeats.
export function snoozeFor(card, until) {
  return { key: card.key, agentKey: card.agentKey, request: card.request, blocked: isBlocked(card), until };
}

// Whether a snooze keeps a card away: a card of its request, or its own card,
// and, for a blocked card's, one whose screen could not be read, since that may
// be the snoozed prompt.
const covers = (snooze, card) => (snooze.request ? card.request === snooze.request : card.key === snooze.key)
  || (snooze.blocked && card.item.unread === true && card.agentKey === snooze.agentKey);

// Whether a card ends a snooze of its agent that does not cover it: any card
// ends a status card's, and only a card of a turn's asks ends a request's.
const ends = (snooze, card) => card.agentKey === snooze.agentKey && !covers(snooze, card) && (!snooze.request || card.request !== null);

// The snoozes that go on: those whose time is not up and whose agent has no
// card that ends them. A card that is only missing ends none, because the
// core leaves out an agent it could not read, and the agent of a request
// has none while its own turn runs.
export function liveSnoozes(snoozes, cards, now) {
  return snoozes.filter((s) => s.until > now && !cards.some((c) => ends(s, c)));
}

// The snooze that keeps a card away, or undefined.
export const snoozeOf = (card, snoozes) => snoozes.find((s) => covers(s, card));

// The cards no snooze keeps away.
export function awake(cards, snoozes) {
  return cards.filter((c) => !snoozeOf(c, snoozes));
}

// How long after a press the agent may take to start its turn, the server's
// turnDelay: until then a list can still have the card as it was.
export const TURN_DELAY_MS = 1000;

// How long a press, or telling its agent what came of it, may run, the
// server's pressTimeout.
export const PRESS_TIMEOUT_MS = 4 * 60000;

// Whether an action is Merge, whose id goes on with the commit when the agent
// named none.
export const isMerge = (action) => action.id === "merge" || action.id.startsWith("merge-");

// The name of a machine in `read`, the time the last good fetch of each began.
export const machineKey = (machine) => machine ?? "";

// A card that a press which ended at `now` settled, with the time from which a
// fetch that begins reflects the press.
export function settledBy(card, now) {
  return { key: card.key, machine: machineKey(card.machine), from: now + TURN_DELAY_MS };
}

// The settled cards that no fetch reflects yet. Once one does, its list decides
// about the card, also when it still has it.
export function liveSettled(settled, read) {
  return settled.filter((s) => !(read[s.machine] >= s.from));
}

// The cards that no press has settled.
export function unsettled(cards, settled, read) {
  const away = new Set(liveSettled(settled, read).map((s) => s.key));
  return cards.filter((c) => !away.has(c.key));
}

// Whether a settled card waits for a fetch that can begin now: none has since
// the press could show, `last` being when the last one began.
export function settledDue(settled, last, now) {
  return settled.some((s) => s.from <= now && last < s.from);
}

// The card's button that sends what the operator filled in, or undefined.
export const sendOf = (card) => card.item.actions.find((a) => a.input === "answers" || a.input === "choices");

// Whether Send needs an answer to every ask of the card, as a prompt does.
export const needsAll = (card) => sendOf(card)?.input === "choices";

// The action of an ask that the card's Send carries out while it is ticked, or undefined.
export const tickOf = (card, ask) => (sendOf(card) ? ask.actions.find((a) => a.tick) : undefined);

// What is filled in on a card, an answer for each ask that has one, from the
// labels of the options chosen and the texts typed, by askKey, and the keys of
// the asks whose tick the operator took off. An ask that takes one answer has
// its choice before its text, and either before its tick.
export function filledIn(card, choices, texts, unticked = new Set()) {
  return card.item.asks.flatMap((ask) => {
    const key = askKey(card, ask), options = choices.get(key) ?? [], text = texts.get(key) ?? "";
    const tick = tickOf(card, ask);
    if (tick && !unticked.has(key) && text.trim() === "" && options.length === 0) return [{ ask: ask.key, tick: tick.id }];
    const typed = text.trim() !== "" && (ask.multiSelect || options.length === 0);
    return typed || options.length > 0 ? [{ ask: ask.key, ...(options.length > 0 && { options }), ...(typed && { text }) }] : [];
  });
}

// Whether an ask of `card` has options to choose from, which it has only where
// Send can deliver one.
export const hasChoices = (card, ask) => ask.options?.length > 0 && sendOf(card) !== undefined;

// The options chosen for an ask, `chosen` by label, once option `label` is
// pressed: it is taken back when it was chosen, and otherwise chosen, beside the
// others, in the ask's order, where the ask takes several, or in their place.
export function chooseOption(ask, chosen, label) {
  if (chosen.includes(label)) return chosen.filter((o) => o !== label);
  if (!ask.multiSelect) return [label];
  return ask.options.map((o) => o.label).filter((o) => o === label || chosen.includes(o));
}

// What marks the replies the operator's assistant suggests to an ask.
export const SUGGESTS = "Your assistant suggests";

// The text of an ask's box, which holds `text`, once the suggestion `reply` is
// pressed: that, or nothing when it was picked already.
export const pickSuggestion = (text, reply) => (text === reply ? "" : reply);

// An answer as the operator reads it: its options, then its text.
export const answerText = ({ options, text, tick }) => [...(tick === undefined ? [] : ["Merge"]), ...(options ?? []), ...(text === undefined ? [] : [text])].join("\n");

// What Send says it does with these answers: the merges ticked, and whether it
// sends anything else.
export function sendLabel(answers) {
  const ticks = answers.filter((a) => a.tick !== undefined).length;
  if (ticks === 0) return "Send";
  return `Merge ${ticks}${answers.length > ticks ? " and send" : ""}`;
}

// Whether Send can send these answers.
export function canSend(card, answers) {
  return answers.length >= (needsAll(card) ? card.item.asks.length : 1);
}

// Which answer boxes to make, and which of those there are, `have` by askKey,
// to free: there is one for each ask that Send answers, for as long as the ask
// is in the list, so that what is typed in it outlives any other change.
export function boxPlan(have, cards) {
  const asks = cards.filter(sendOf).flatMap((card) => card.item.asks.map((ask) => ({ key: askKey(card, ask), card, ask })));
  const now = new Set(asks.map((a) => a.key));
  return { make: asks.filter((a) => !have.has(a.key)), free: [...have.keys()].filter((key) => !now.has(key)) };
}

// The ask whose box the key that sends goes to from that of ask `from`: the first one after
// it without an answer, round to the start, or undefined when every ask has one
// and the key sends them.
export function nextAsk(card, answers, from) {
  const asks = card.item.asks, at = asks.findIndex((a) => a.key === from);
  return [...asks.slice(at + 1), ...asks.slice(0, at + 1)].find((a) => !answers.some((b) => b.ask === a.key));
}

// The text of a box as the key that sends, Enter with Cmd or Ctrl, found it. The
// kit's box puts a new line at the cursor, in place of a selection, before it
// says that the key was pressed: `before` is the text at the change before that, `now` the text with
// the line, and `cursor` where the cursor is then. Any other change stays.
export function withoutEnter(before, now, cursor) {
  const added = now[cursor - 1] === "\n" && before.length >= now.length - 1
    && before.startsWith(now.slice(0, cursor - 1)) && before.endsWith(now.slice(cursor));
  return added ? before : now;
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

// The argv for `crook act`. A press is { ask?, action, text?, answers? }:
// the key of the ask whose button it is, what the operator typed for a button
// that takes text, and the answers Send delivers, as filledIn has them. An
// action that can leave telling the agent for later does.
export function actArgs(itemId, { ask, action, text, answers }) {
  const args = ["act", itemId, action.id];
  if (ask !== undefined) args.push("--ask", ask);
  if (text !== undefined) args.push("--text", text);
  if (action.tellLater) args.push("--tell-later");
  for (const { ask: key, text: answer, options, tick } of answers ?? []) {
    if (tick !== undefined) args.push("--tick", `${key}=${tick}`);
    for (const option of options ?? []) args.push("--choose", `${key}=${option}`);
    if (answer !== undefined) args.push("--answer", `${key}=${answer}`);
  }
  return args;
}

// The argv for `crook tell`, with what an `act` left untold.
export const tellArgs = (itemId, untold) => ["tell", itemId, untold];

// What an `act` run means for the view: the run's `result`, `refetch` when the
// list may have changed, which a stale result says outright and an ok one
// implies, the message to show, if any, and `untold`, what the agent has yet to
// be told of it. A run that printed no result is an error whose message is what
// it said on stderr; any result but ok or stale is an error.
export function actOutcome({ code, stdout, stderr }) {
  let result;
  try {
    result = JSON.parse(stdout);
  } catch {
    result = null;
  }
  if (typeof result !== "object" || result === null) {
    return { result: "error", refetch: false, message: stderr.trim() || `crook act exited ${code}` };
  }
  if (result.result === "stale") return { result: "stale", refetch: true, message: result.message ?? null };
  const ok = result.result === "ok";
  return { result: ok ? "ok" : "error", refetch: ok, message: result.message ?? null, ...(ok && result.untold && { untold: result.untold }) };
}

// The outcome of a press that went through, as `done`, once telling its agent
// ended as `told`: an error that says both when that failed. A run that was cut
// short may still deliver its message.
export function toldOutcome(done, told) {
  if (told.result === "ok") return done;
  return { result: "error", refetch: true, message: `${done.message} But the agent may not have been told: ${undoneReason(told)}` };
}

// Why a press with this outcome did nothing, or null when it went through.
export function undoneReason({ result, message }) {
  if (result === "ok") return null;
  return message ?? (result === "stale" ? "nothing was done, because the card had changed" : "the press failed");
}

// What a surface keeps a reaction to a card by, and whether its context is open:
// its request, which the repeats of its asks keep, or else the card.
export const requestKey = (card) => card.request ?? card.key;

// The argv for `crook react`, which sets the reaction with `id` on a card, or
// takes it back. It says what the card was, since it can leave meanwhile.
export function reactArgs({ item }, id, on) {
  const { title, folder, harness, integration } = item.agent;
  const asks = item.asks.map((a) => ({
    key: a.key, kind: a.kind, text: a.text, ...(a.options && { options: a.options.map((o) => o.label) }), ...(a.subject && { subject: a.subject.url }),
  }));
  return ["react", JSON.stringify({ item: item.id, request: item.request, reaction: id, on, card: { title, folder, harness, integration, asks } })];
}

// `reacted` with the reaction `id` to a card set or taken back. It has the last
// card reacted to of each agent, by agentKey, as { of, ids }: its requestKey and
// the ids set. A card that leaves keeps its own, as the same asks can return.
export function setReaction(reacted, card, id, on) {
  const { [card.agentKey]: _, ...rest } = reacted;
  const of = requestKey(card), was = reactionsTo(reacted, card);
  if (!on && !was.includes(id)) return reacted;
  const ids = [...was.filter((i) => i !== id), ...(on ? [id] : [])];
  return ids.length > 0 ? { ...rest, [card.agentKey]: { of, ids } } : rest;
}

// The ids of the reactions in `reacted` to a card.
export function reactionsTo(reacted, card) {
  const last = reacted[card.agentKey];
  return last?.of === requestKey(card) ? last.ids : [];
}

// Why the core did not keep a reaction, by what `crook react` gave, or null when
// it did, and whether that is sure: without an answer it may have kept it.
export function reactFailure(run) {
  const done = actOutcome(run);
  return done.result === "ok" ? null : { reason: done.message, sure: run.stdout.trim() !== "" };
}

// What the operator has not got through, as the Android app's Unsent has it: what
// they filled in on a button and did not send, or a press of theirs that did
// nothing. An entry is { number, agent, machine, ask, action, label, text,
// answers, reason, on }: the key of the ask whose button it is, null for the
// card's own; what was typed, for a button that takes text; the answers, each
// with its ask's text, for Send; why its press did nothing, null when it was
// not pressed with this input; and the key of its card, null once the card has
// left the list. Each change below returns a new list.
function unsentEntry(card, { ask, action, text, answers }, reason) {
  const question = (key) => card.item.asks.find((a) => a.key === key)?.text ?? "";
  return {
    agent: agentTitle(card.item.agent),
    machine: card.machine,
    ask: ask ?? null,
    action: action.id,
    label: action.label,
    text: action.input === "text" ? text ?? null : null,
    answers: (answers ?? []).map((a) => ({ ...a, question: question(a.ask) })),
    reason,
    on: card.key,
  };
}

const onButton = (entry, card, ask, actionId) => entry.on === card.key && entry.ask === (ask ?? null) && entry.action === actionId;
const filled = (entry) => entry.text !== null || entry.answers.length > 0;
const sameInput = (a, b) => a.text === b.text && JSON.stringify(a.answers) === JSON.stringify(b.answers);

// The list with `entry` in place of what was there for its button on its card.
// An entry whose card has left is a line of its own.
function keepUnsent(unsent, entry) {
  const earlier = entry.on !== null && unsent.find((e) => e.on === entry.on && e.ask === entry.ask && e.action === entry.action);
  const number = earlier?.number ?? Math.max(0, ...unsent.map((e) => e.number)) + 1;
  return [...unsent.filter((e) => e.number !== number), { number, ...entry }];
}

// A press on `card` starts: what it sends is no longer unsent, and what came of
// an earlier press on the card is past.
export function pressStarted(unsent, card, press) {
  return unsent.filter((e) => !(e.on === card.key && (onButton(e, card, press.ask, press.action.id) || !filled(e))));
}

// A press on `card` ended with `outcome`, as actOutcome has it: one that did
// nothing is kept with its reason, on its card while `cards` lists it.
export function pressEnded(unsent, card, press, outcome, cards) {
  const reason = undoneReason(outcome);
  if (reason === null) return unsent;
  const entry = unsentEntry(card, press, reason);
  return keepUnsent(unsent, cards.some((c) => c.key === card.key) ? entry : { ...entry, on: null });
}

// A newly published list of `cards`, or null when none has been read: each
// entry whose card, or whose ask, it no longer lists has left. `drafts` is what
// is filled in on the cards so far, each { card, press } with a press as
// actArgs takes it; what was filled in for an ask that left is kept, together
// with the reason its last press did nothing when it holds the same input, and
// in place of that press's entry when it does not. Answers whose asks left a
// Send still listed are a line of their own.
export function cardsLeft(unsent, cards, drafts) {
  if (cards === null) return unsent;
  const byKey = new Map(cards.map((c) => [c.key, c]));
  const listed = (key, ask) => byKey.get(key)?.item.asks.some((a) => ask === null || ask === undefined || a.key === ask) ?? false;
  let kept = unsent;
  for (const { card, press } of drafts) {
    const lost = press.answers ? { ...press, answers: press.answers.filter((a) => !listed(card.key, a.ask)) } : press;
    if (press.answers ? lost.answers.length === 0 : listed(card.key, press.ask)) continue;
    const draft = unsentEntry(card, lost, null);
    const earlier = kept.find((e) => onButton(e, card, draft.ask, draft.action));
    // A draft has no ticks, which a press that failed keeps.
    if (earlier && sameInput({ ...earlier, answers: earlier.answers.filter((a) => a.tick === undefined) }, draft)) continue;
    kept = keepUnsent(kept, listed(card.key, draft.ask) ? { ...draft, on: null } : draft);
  }
  return kept.map((e) => (e.on === null || listed(e.on, e.ask) ? e : { ...e, on: null }));
}

export const dismissUnsent = (unsent, number) => unsent.filter((e) => e.number !== number);

// The entries whose cards have left, each a line of its own until dismissed.
export const leftUnsent = (unsent) => unsent.filter((e) => e.on === null);

// The entries on a card's button of ask `ask`, or of the card itself when that is undefined.
export function unsentOn(unsent, card, ask) {
  return unsent.filter((e) => e.on === card.key && e.ask === (ask ?? null));
}

// What a left entry says about itself: its button, and why what it holds was not sent.
export function unsentHeadline(entry) {
  return `${entry.label}: ${entry.reason ?? "not sent before the card left the list"}`;
}

// How long what a press said stays in view before it goes by itself.
export const SAID_MS = 10000;

// `said`, what the presses that went through said once their cards had left,
// with `message`, of a press on `card`, added: { number, agent, machine, text,
// since }, since being when it last came into view, null while it is out of it.
export function sayDone(said, card, message) {
  if (!message) return said;
  const number = Math.max(0, ...said.map((e) => e.number)) + 1;
  return [...said, { number, agent: agentTitle(card.item.agent), machine: card.machine, text: message, since: null }];
}

// `said` at `now`, `visible` telling whether an entry is in view: without
// those in view for SAID_MS.
export function saidAt(said, visible, now) {
  return said.map((e) => ({ ...e, since: visible(e) ? e.since ?? now : null }))
    .filter((e) => e.since === null || now - e.since < SAID_MS);
}

export const dismissSaid = (said, number) => said.filter((e) => e.number !== number);

// What an agent put in backticks, on one line, and the web links outside them.
const PRESSABLE = /(?<!`)(`+)(?!`)(.+?)(?<!`)\1(?!`)|https?:\/\/[^\s\p{Z}<>"`]+/giu;

// A web link without what only follows it in its sentence or its Markdown.
function trimLink(found) {
  let [link] = found.split("](");
  const count = (c) => link.split(c).length;
  while (/[.,;:!?'’”*_~]$/u.test(link) || (link.endsWith(")") && count(")") > count("(")) || (link.endsWith("]") && count("]") > count("["))) {
    link = link.slice(0, -1);
  }
  return link;
}

// An agent's text in pieces, each { text, press }: `press` is "copy" for what
// was in backticks, "open" for a web link, and null for the rest. Joined, they
// are the text as it was. The Android app finds the same ones, by
// surfaces/card-layout/text-spans.json.
export function textPieces(text) {
  const pieces = [];
  let from = 0;
  const add = (to, press) => { if (to > from) pieces.push({ text: text.slice(from, to), press }); from = Math.max(from, to); };
  const find = new RegExp(PRESSABLE);
  for (let m; (m = find.exec(text)) !== null;) {
    const ticks = m[1]?.length ?? 0;
    const found = ticks > 0 ? m[2] : trimLink(m[0]);
    if (/^https?:\/*$/i.test(found) && ticks === 0) continue;
    add(m.index + ticks, null);
    add(from + found.length, ticks > 0 ? "copy" : "open");
    find.lastIndex = from + ticks;
  }
  add(text.length, null);
  return pieces;
}

// Text of a table's cell, in which a bar has a backslash before it.
const unbarred = (cell) => cell.replaceAll("\\|", "|");

// A table row's cells, without the bars at its ends.
const cellsOf = (row) => row.trim().replace(/^\||(?<!\\)\|$/g, "").split(/(?<!\\)\|/).map((c) => unbarred(c.trim()));

// A table's rows as lines whose columns line up in a fixed-width font.
function tableText(rows) {
  const width = [];
  for (const row of rows) row.forEach((c, i) => { width[i] = Math.max(width[i] ?? 3, c.length); });
  const line = (row, fill) => width.map((w, i) => (row[i] ?? "").padEnd(w, fill)).join(" | ").trimEnd();
  return [line(rows[0], " "), line([], "-"), ...rows.slice(1).map((r) => line(r, " "))].join("\n");
}

// The longest line of a table, in characters, that a card on a phone has room for.
const TABLE_WIDTH = 35;

// A cell's text with its line breaks, which agents write as <br>, but for those in code.
const brokenCell = (cell) => cell.replace(/(`+)[^`]+\1|\s*<br\s*\/?>\s*/gi, (found, ticks) => (ticks ? found : "\n"));

// A table's blocks: one "table" where a phone has room for it, or it is empty.
// Any other has each row as a text, its first cell, and an item for each further
// one, all under their column's name, since those wrap.
function tableBlocks([head, , ...body]) {
  const rows = [head, ...body].map((row) => cellsOf(row).map(brokenCell)), text = tableText(rows);
  if (rows.slice(1).flat().every((c) => c === "") || (!rows.flat().some((c) => c.includes("\n")) && text.split("\n").every((l) => l.length <= TABLE_WIDTH))) return [{ kind: "table", text }];
  const names = rows[0].map((n) => n.replaceAll("**", "").replaceAll("\n", " "));
  return rows.slice(1).flatMap((row) => row.map((c, i) => (c && names[i] ? `**${names[i]}:** ${c}` : c)).filter((c) => c !== "")
    .map((said, i) => (i === 0 ? { kind: "text", text: said } : { kind: "item", marker: "•", depth: 0, text: said })));
}

const FENCE = /^(\s*)(`{3,}(?=[^`]*$)|~{3,})/;
const TABLE_RULE = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;

// An agent's Markdown cut at its fenced code: { kind: "code", text } for what a
// fence holds, without its indent, and { kind: "markdown", text } for the rest.
// A fence that is never closed runs to the end.
export function fencedParts(text) {
  const parts = [], lines = text.split("\n");
  let rest = [];
  const flush = () => { if (rest.some((l) => l.trim() !== "")) parts.push({ kind: "markdown", text: rest.join("\n") }); rest = []; };
  for (let i = 0; i < lines.length; i++) {
    const [, indent, fence] = lines[i].match(FENCE) ?? [];
    if (fence === undefined) { rest.push(lines[i]); continue; }
    flush();
    const code = [];
    const closes = (line) => { const l = line.trim(); return l.length >= fence.length && l === fence[0].repeat(l.length); };
    while (++i < lines.length && !closes(lines[i])) {
      const own = lines[i].length - lines[i].trimStart().length;
      code.push(lines[i].slice(Math.min(own, indent.length)));
    }
    parts.push({ kind: "code", text: code.join("\n") });
  }
  flush();
  return parts;
}

// An agent's Markdown as the blocks to draw, for a surface with no Markdown view
// of its own: { kind, text }, `kind` being "heading", "item", with its `marker`
// and `depth`, "text", or, in a fixed-width font, "code" and "table". What
// agents seldom write, such as a quote, stays as typed. The Android app makes
// the same ones, by surfaces/card-layout/context-blocks.json.
export function contextBlocks(text) {
  return fencedParts(text).flatMap((part) => {
    if (part.kind === "code") return [part];
    const blocks = [], lines = part.text.split("\n");
    // The block that the next line may go on with.
    let open = null;
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i].trimEnd();
      const heading = line.match(/^ {0,3}#{1,6}\s+(.+?)(\s+#+)?$/);
      const item = line.match(/^(\s*)([-*+]|\d{1,9}[.)])\s+(.+)$/);
      if (line === "") open = null;
      else if (line.includes("|") && lines[i + 1]?.includes("|") && TABLE_RULE.test(lines[i + 1])) {
        const from = i;
        while (lines[i + 1]?.includes("|")) i++;
        blocks.push(...tableBlocks(lines.slice(from, i + 1)));
        open = null;
      } else if (heading) {
        blocks.push({ kind: "heading", text: heading[1] });
        open = null;
      } else if (item) {
        const depth = Math.min(4, Math.floor(item[1].replace(/\t/g, "  ").length / 2));
        blocks.push(open = { kind: "item", marker: /\d/.test(item[2]) ? item[2] : "•", depth, text: item[3] });
      } else if (open?.kind === "text") open.text += `\n${line}`;
      else if (open?.kind === "item" && /^\s/.test(line)) open.text += `\n${line.trim()}`;
      else blocks.push(open = { kind: "text", text: line });
    }
    return blocks;
  });
}

// The label that ends `before`, the text before a web link's address, as Markdown
// has it, followed by `after`: a match of all that stands before the address.
const labelOf = (before, after) => (after?.startsWith(")") ? before.match(/\[([^[\]\n]+)\]\($/) : null);

// `pieces` without the `length` characters they end with.
function shortened(pieces, length) {
  while (length > 0) {
    const last = pieces.pop();
    if (last.text.length > length) pieces.push({ ...last, text: last.text.slice(0, -length) });
    length -= last.text.length;
  }
}

// A block's text in pieces, as textPieces has them, but without the marks around
// bold, whose pieces are `bold`, and with a link's label in place of its
// address, its `url`.
export function contextPieces(text) {
  const found = [], all = textPieces(text).map((p) => ({ ...p, bold: false }));
  all.forEach((p, i) => {
    if (p.press !== "open") { found.push(p); return; }
    const label = labelOf(found.map((f) => f.text).join(""), all[i + 1]?.text);
    if (label) {
      shortened(found, label[0].length);
      all[i + 1].text = all[i + 1].text.slice(1);
    }
    found.push({ ...p, url: p.text, text: label ? label[1].replaceAll("`", "") : p.text });
  });
  const pieces = [], word = /[\p{L}\p{N}/]/u;
  // Where in `pieces` the bold mark stands that nothing closed yet.
  let opened = null;
  found.forEach((p, i) => {
    if (p.press !== null) { pieces.push(p); return; }
    p.text.split("**").forEach((run, n, runs) => {
      if (n > 0) {
        const before = (n === 1 && runs[0] === "" ? found[i - 1]?.text : runs[n - 1])?.at(-1) ?? " ";
        const after = (n === runs.length - 1 && run === "" ? found[i + 1]?.text : run)?.[0] ?? " ";
        if (opened !== null && /\S/.test(before)) {
          pieces.splice(opened, 1);
          for (const inside of pieces.slice(opened)) inside.bold = true;
          opened = null;
        } else {
          if (opened === null && /\S/.test(after) && !word.test(before)) opened = pieces.length;
          pieces.push({ text: "**", press: null, bold: false });
        }
      }
      if (run !== "") pieces.push({ text: run, press: null, bold: false });
    });
  });
  return pieces.filter((p) => p.text !== "");
}

// What a link in a text view leads to when it is a press on the text's piece at
// `at`, and that place in the link it has.
const pieceLink = (at) => `crook:${at}`;
export const linkedPiece = (url) => Number(url.match(/^crook:(\d+)$/)?.[1] ?? NaN);

// The sign after code that a press copies, which says for a moment that it did.
// A text view draws no image, so it is a character.
const copySign = (at, copied) => `[${copied ? "✓" : "⧉"}](${pieceLink(at)})`;

// Text as Markdown that a text view shows as it was typed, but for the pieces to
// press, by `pieces`, textPieces's: code shows as code, with the copy sign after
// it, whose piece `copied` says was just copied, and a web link as a link.
export function plainMarkdown(text, pieces = [{ text, press: null }], copied = undefined) {
  // A line's indent would make it something else, or go.
  const typed = (part, first) => part.replace(first ? /(?:^|\n)[ \t]+/g : /\n[ \t]+/g, (s) => s.replace(/[ \t]/g, "\u00a0"))
    .replace(/[!-/:-@[-`{-~]/g, "\\$&").replace(/\n/g, "\\\n");
  return pieces.map((p, i) => {
    if (p.press === "open") return `[${typed(p.text, false)}](${pieceLink(i)})`;
    if (p.press === "copy") {
      const ticks = "`".repeat(1 + Math.max(0, ...(p.text.match(/`+/g) ?? []).map((run) => run.length)));
      const pad = /^`|`$|^ .* $/.test(p.text) ? " " : "";
      return `${ticks}${pad}${p.text}${pad}${ticks}${copySign(i, copied === i)}`;
    }
    return typed(p.text, i === 0);
  }).join("");
}

// The pieces of an ask's text for plainMarkdown: textPieces's, without the
// backticks around what copies.
export function askPieces(text) {
  const pieces = textPieces(text.trimEnd());
  return pieces.map((p, i) => (p.press !== null ? p : { ...p, text: p.text
    .replace(pieces[i - 1]?.press === "copy" ? /^`+/ : "", "")
    .replace(pieces[i + 1]?.press === "copy" ? /`+$/ : "", "") }));
}

// The pieces of an agent's Markdown for contextMarkdown: textPieces's, but that
// code presses nothing where the view shows no link in it: within a web link's
// label, which another link would undo, and in an indented code block. What a
// piece in a table copies has its bars without their backslashes.
export function viewPieces(text) {
  const pieces = textPieces(text);
  const lines = text.split("\n"), indented = [];
  lines.forEach((l, n) => { indented.push(/^( {4}|\t)/.test(l) && (n === 0 || lines[n - 1].trim() === "" || indented[n - 1])); });
  let line = 0;
  const all = pieces.map((p) => {
    const at = line;
    line += p.text.split("\n").length - 1;
    if (p.press !== "copy") return p;
    if (indented[at]) return { ...p, press: null };
    return lines[at].trimStart().startsWith("|") ? { ...p, copies: unbarred(p.text) } : p;
  });
  all.forEach((p, i) => {
    if (p.press !== "open") return;
    const label = labelOf(all.slice(0, i).map((q) => q.text).join(""), all[i + 1]?.text);
    for (let left = label?.[0].length ?? 0, at = i - 1; left > 0; left -= all[at].text.length, at--) {
      if (all[at].press === "copy") all[at] = { ...all[at], press: null };
    }
  });
  return all;
}

// An agent's Markdown for a text view, with the copy sign after its code, by
// `pieces`, its viewPieces. Its lines end where the agent ended them, and an
// image, which the view would leave out, shows as typed.
export function contextMarkdown(pieces, copied = undefined) {
  return pieces.map((p, i) => {
    if (p.press !== null) return p.text;
    const text = p.text.replace(/!\[/g, "!\\[");
    return pieces[i - 1]?.press === "copy" ? text.replace(/^`+/, (ticks) => ticks + copySign(i - 1, copied === i - 1)) : text;
  }).join("").replace(/([^\n])\n(?=[^\n])/g, "$1  \n");
}

// Text as Markdown for a TextView: a code block, so that it reads and copies
// as it was typed, its fence longer than any run of backticks in it.
export function textMarkdown(text) {
  const fence = "`".repeat(Math.max(3, ...(text.match(/`+/g) ?? []).map((run) => run.length + 1)));
  return `${fence}\n${text}\n${fence}`;
}

// The color of the message a press left: the theme's error color unless the
// press succeeded.
export function messageColor(theme, result) {
  return result === "ok" ? theme.done : theme.blocked;
}

// How much a card needs of the operator, most first, as the Android app
// groups the core's kinds: waiting on them, stopped without saying what it
// needs, at the account's usage limit, and work to wrap up.
export const CATEGORIES = ["waiting", "unknown", "limited", "done"];

// The category of each kind of ask but those that wait on the operator.
export const KIND_CATEGORY = { stopped: "unknown", limited: "limited", merge: "done", done: "done" };

// A card's category: the most urgent of its asks'. A kind the mod does not
// know waits on the operator.
export function categoryOf(asks) {
  return CATEGORIES[Math.min(...asks.map((a) => CATEGORIES.indexOf(KIND_CATEGORY[a.kind] ?? "waiting")))];
}

// A category's color: waiting is stuck's, stopped recedes, the usage limit
// is a wait for time, and work to wrap up is the accent.
export function categoryColor(theme, category) {
  return { waiting: theme.blocked, unknown: theme.dim, limited: theme.working, done: theme.accent }[category];
}

// Whether the action's button runs only once held down: Close terminal ends
// the agent, and nothing brings it back.
export const needsHold = (action) => action.id === "close";

// How long such a button is held before it runs, as in the Android app.
export const PRESS_HOLD_MS = 600;

// Whether a mouse event's place, in its element's box, is outside that box.
export const outside = ({ local_position: at, bounds }) =>
  Boolean(at && bounds) && (at.x < 0 || at.y < 0 || at.x > bounds.width || at.y > bounds.height);

// Past nine the exact count tells the operator nothing more.
export function badgeText(count) {
  if (count > 9) return "9+";
  return count > 0 ? String(count) : null;
}

// Every banner the inbox posts is in a group named for its card's key, so
// the inbox's banners are the groups with this prefix, whoever posted them.
export const BANNER_GROUP_PREFIX = "crook-";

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

// The card key a banner's group is named for.
const bannerKey = (group) => group.slice(BANNER_GROUP_PREFIX.length);

// The machines the inbox's banners showing, `delivered`, belong to.
export function bannerMachines(delivered) {
  return [...new Set([...delivered].map((g) => machineOf(bannerKey(g))))];
}

// Which banners to post and which to remove. `delivered` is the inbox's
// banners showing; `seen` is the card keys already accounted for; `cards` are
// the cards shown now, each { key, agentKey, request, former? }, `former`
// being what the key that crook 6 gave it began with; `aware` is, by
// agentKey, the request the operator knows waits on them; `pressing` is the
// requests with a press running; `answered` is the machines whose answers
// those cards come from and are whole, their cores having read every
// integration; `known` is the machines Herdr has; `seed` is the
// cards of machines answering for the first time since the mod started, or
// since Herdr last did not have them; `active` is whether Herdr is the active app.
//
// A card of a turn's asks gets a banner unless the operator knows its request
// waits on them, or a press of the request runs, and then they know: from the
// banner, or because they saw it arrive, Herdr being active, or because it was
// there before the mod could see it, its machine seeding. Any other card gets
// one when it is new to `seen`, under the same conditions, and leaves `aware`
// as it is. A banner whose card is not shown is removed when its machine
// answered, or when Herdr no longer has its machine, those from an earlier run
// included; a machine not in `answered` says nothing about its missing cards.
// The banner that crook 6 posted for a card is the card's. `seen` comes back as
// the keys shown, so a card that leaves and returns is new again, and `aware` with what the operator now knows.
export function bannerPlan({ delivered, seen, cards, aware, pressing, answered, known, seed, active }) {
  const has = new Set(known);
  const gone = (key) => answered.has(machineOf(key)) || !herdrHas(has, machineOf(key));
  const now = new Set([...cards.map((c) => c.key), ...[...seen].filter((key) => !gone(key))]);
  const shows = (key) => cards.some((c) => key === c.key || (c.former && key.startsWith(c.former)));
  const post = [], knows = { ...aware };
  for (const { key, agentKey, request } of cards) {
    const alerts = request ? !pressing.has(request) && knows[agentKey] !== request : !seen.has(key);
    if (!alerts) continue;
    if (!active && !seed.has(key)) post.push(key);
    if (request) knows[agentKey] = request;
  }
  const remove = [...delivered].filter((g) => !shows(bannerKey(g)) && gone(bannerKey(g)));
  return { post, remove, seen: now, aware: knows };
}

// `aware` with the agent of `card` no longer known to wait on the operator:
// they acted on it, with a snooze or a press, so a card of its request alerts
// again unless they deal with it.
export function unaware(aware, card) {
  const { [card.agentKey]: _, ...rest } = aware;
  return rest;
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

// What a card's banner says: the agent as title, where it runs as subtitle,
// and as message the first line of its first ask and how many more there
// are.
export function bannerText(card) {
  const { agent, asks: [ask, ...more] } = card.item;
  return {
    title: agentTitle(agent),
    subtitle: agent.where || agent.folder || "",
    message: (ask.text.split("\n")[0] || ask.kind) + (more.length ? ` (+${more.length} more)` : ""),
  };
}

// The terminal-notifier argv for a card's banner. `click` is the shell
// command a click runs, or null when there is none; a click activates Herdr
// either way.
export function bannerArgs(card, click) {
  const { title, subtitle, message } = bannerText(card);
  const args = [
    "-title", title,
    "-message", message,
    "-group", bannerGroup(card.key),
    "-activate", "dev.herdr.app",
  ];
  if (subtitle) args.push("-subtitle", subtitle);
  if (click) args.push("-execute", click);
  return args.map((v, i) => (i % 2 ? notifierValue(v) : v));
}

// The `crook notify` argv for a card's banner. A desktop notification has no
// subtitle, so where the agent runs is the message's first line.
export function notifyArgs(card, click) {
  const { title, subtitle, message } = bannerText(card);
  const args = ["notify", "post", "--group", bannerGroup(card.key), "--title", title, "--message", subtitle ? `${subtitle}\n${message}` : message];
  if (click) args.push("--execute", click);
  return args;
}

// The notifier the banners go through on the OS `platform` names, as
// process.platform does, given the home folder: `crook notify` on Linux, and
// the Crook.app copy of terminal-notifier on a Mac. Each takes the same
// calls, by group, and lists in the shape parseBannerList reads. `missing` is
// the line above the cards when the notifier can't be started.
export function notifierFor(platform, home) {
  if (platform === "linux") {
    return {
      command: "crook",
      list: ["notify", "list"],
      remove: (group) => ["notify", "remove", group],
      post: notifyArgs,
      failure: ({ code, stderr }) => (code === 0 ? null : stderr.trim() || `crook notify exited ${code}`),
      missing: "No banners: crook could not be started. Install it with the curl installer, as crook's README says.",
    };
  }
  return {
    command: `${home}/Applications/Crook.app/Contents/MacOS/terminal-notifier`,
    list: ["-list", "ALL"],
    remove: (group) => ["-remove", group],
    post: bannerArgs,
    failure: notifierFailure,
    missing: "No banners: the notifier is not installed. Run crook setup.",
  };
}

// What a notifier run that failed means for the operator, as a line for the
// inbox's failures: null when it succeeded.
export function notifierFailure({ code, stderr }) {
  if (code === 0) return null;
  if (code === 3) return "Notifications are not allowed for Crook. Allow them in System Settings → Notifications → Crook.";
  return stderr.trim() || `the notifier exited ${code}`;
}

// The line above the cards while the mod and this computer's crook are from
// different builds, or null: stamp is the version `crook setup` wrote into the
// mod, null for an unstamped one, and version what `crook version` printed
// here. Equality, not order, so a downgrade and `dev` count too.
export function versionReminder(stamp, version) {
  const from = stamp?.trim(), here = version?.trim();
  if (!from || !here || from === here) return null;
  return `This mod is from crook ${from}, but crook here is ${here}: run crook setup.`;
}

// The version the mod prints at the bottom right of its pane: the stamp
// `crook setup` wrote, or dev for a mod linked with --dev, which has none.
export function modVersion(stamp) {
  return stamp?.trim() || "dev";
}

// The line under the empty inbox, or null when every machine read answered:
// how many of them did not answer, as the Android app counts its machines.
export function unavailableText(unavailable, total) {
  return unavailable > 0 ? `(${unavailable} of ${total} machines unavailable)` : null;
}

// Herdr's main layout shows Files and Changes as children of the `panel-body`
// stack in the `panel` column, toggled by its tab row; the inbox is a third
// child of that stack, under this id.
export const PANEL_ID = "inbox";

function findNode(node, id) {
  if (node?.id === id) return node;
  for (const child of node?.children ?? []) {
    const found = findNode(child, id);
    if (found) return found;
  }
  return null;
}

// Whether the layout has the inbox in its panel stack, whether that panel is
// the one shown, and whether any is.
export function panelState(layout) {
  const panel = findNode(layout, "panel"), body = findNode(layout, "panel-body");
  const present = Boolean(body?.children?.some((c) => c.id === PANEL_ID));
  const shown = Boolean(panel) && !panel.hidden;
  return { present, open: present && shown && body.active === PANEL_ID, shown };
}

// A copy's part, from its props: "button", the tab-row button; "panel", the
// panel beside Files and Changes; or "whole", a block of its own with the
// list and no button. The button and a whole copy run the inbox (fetching,
// banners, the badge), since Herdr starts a copy only once it is shown and
// a closed panel is not; the panel and a whole copy draw the list.
export function part(props) {
  return props?.part === "button" || props?.part === "panel" ? props.part : "whole";
}

// Brings a drawing copy's marks in line with a newly published inbox: a
// mark's settling, the refresh request its press made, ends once a fetch of its
// card's machine that started after that request is published (asked, by
// machineKey), and a mark goes once
// its key is gone or it has settled, unless its press is still running.
export function pruneMarks(marks, live, asked) {
  for (const [key, m] of marks) {
    if (m.settling !== undefined && m.settling <= (asked[machineKey(machineOf(key))] ?? 0)) delete m.settling;
    if (!m.pressing && (!live.has(key) || m.settling === undefined)) marks.delete(key);
  }
}

// Herdr's tab row restores each space's panel only when the panel is among
// the shared `workspace.panels`, which defaults to Files and Changes when
// unset. The list with the inbox in it, or null when it already is.
export function panelsWithInbox(panels) {
  const list = Array.isArray(panels) ? panels : ["files", "changes"];
  return list.includes(PANEL_ID) ? null : [...list, PANEL_ID];
}

// The spaces the operator has been shown, by machineKey, brought in line with
// Herdr's machines and spaces, and the id of the shown space when it is not
// among them, or null. All the spaces of a machine first read count as shown,
// and a machine that can't be read keeps those it had.
export function newSpace(known, machines, spaces) {
  const next = { ...known };
  for (const { name } of machines.filter((m) => m.layout === "ready")) {
    const key = machineKey(name);
    const ids = spaces.filter((s) => s.machine === name).map((s) => s.id);
    next[key] = known?.[key]?.filter((id) => ids.includes(id)) ?? ids;
  }
  const active = spaces.find((s) => s.active);
  const listed = active && next[machineKey(active.machine)];
  return { known: next, fresh: listed && !listed.includes(active.id) ? active.id : null };
}

// A GitHub pull request or issue URL as its short reference, owner/repo #n,
// and any other URL as itself.
export function subjectRef(url) {
  const m = /^https:\/\/github\.com\/([^/]+\/[^/]+)\/(?:pull|issues)\/(\d+)(?:[/?#]\S*)?$/.exec(url ?? "");
  return m ? `${m[1]} #${m[2]}` : url;
}

// How a card's button is drawn: Merge, the one press that changes the world,
// solid; the rest plain.
export function actionWeight(action) {
  return isMerge(action) ? "primary" : "plain";
}

// Merge first, then the others in the core's order.
export function orderActions(actions) {
  return [...actions].sort((a, b) => isMerge(b) - isMerge(a));
}

// The line under a subject's title: its short reference, and the issues it
// closes, by number alone when they are in the subject's repository.
export function subjectLine(subject) {
  const ref = subjectRef(subject.url);
  const closes = subject.facts?.find((f) => f.name === "closes")?.value;
  if (!closes || closes === "none") return ref;
  const repo = ref.replace(/ #\d+$/, "");
  const issues = closes.split(", ").map((url) => {
    const r = subjectRef(url);
    return r.startsWith(`${repo} #`) ? r.slice(repo.length + 1) : r;
  });
  return `${ref} · closes ${issues.join(", ")}`;
}

// Herdr's `where` for an agent, `space / tab`, without the space when it only
// repeats the agent's title: then the tab alone, as `tab <n>` when Herdr names
// it by its place.
export function whereLine(where, title) {
  const cut = (where ?? "").lastIndexOf(" / ");
  if (cut < 0 || where.slice(0, cut) !== title) return where;
  const tab = where.slice(cut + 3);
  return /^\d+$/.test(tab) ? `tab ${tab}` : tab;
}

// The line that says where an agent runs: its integration's place, or else its
// folder.
export const placeLine = ({ where, title, folder }) => whereLine(where, title) || folder;

// An ask's Open, which the card draws as its subject's reference rather than
// as a button, or undefined.
export function openAction(actions) {
  return actions.find((a) => a.id === "open" && a.kind === "navigate");
}

// The facts of an ask's subject that the card lays out as label and value: all
// but the title, its headline, and the issues it closes, which follow its
// reference.
export const shownFacts = (subject) => (subject?.facts ?? []).filter((f) => f.name !== "title" && f.name !== "closes");

// A press's message, led by the number of the ask it was pressed on when the
// card's layout numbers its asks.
export function messageText(layout, ask, text) {
  const number = layout.asks.find((a) => a.key === ask)?.number;
  return number === undefined ? text : `${number} · ${text}`;
}

// What an item's Context shows: what the agent said, or that it said nothing
// more, or, also for an older crook's card, that crook can't tell.
export const contextText = (item) => item.context ?? (item.contextRead
  ? "The agent said nothing more than this card shows."
  : "crook can't tell whether the agent said more. Its terminal shows it.");

// What an item's card shows and in what order, by id and kind, which each
// renderer draws in its own look: the header's lines, and beneath them, by the
// icon that opens it, the context; the corner row's
// entries, React first, furthest from Dismiss, and the card's navigate actions between info and Snooze; each ask's
// parts; the bottom row's buttons; and the footer, under every button, so a
// press's message moves none. surfaces/card-layout/ holds it in common with
// the app's cardLayout.
export function cardLayout(item) {
  const card = { item };
  const send = sendOf(card);
  const several = item.asks.length > 1;
  const ask = (a, i) => {
    const open = openAction(a.actions);
    const buttons = orderActions(a.actions.filter((b) => b !== open && b !== tickOf(card, a))).map((b) => b.id);
    const parts = [
      a.subject && "subject",
      "text",
      a.options?.length > 0 && (hasChoices(card, a) ? "choices" : "options"),
      a.command != null && "command",
      shownFacts(a.subject).length > 0 && "facts",
      tickOf(card, a) && "tick",
      buttons.length > 0 && "buttons",
      send && a.suggestions?.length > 0 && "suggestions",
      send && "box",
    ].filter(Boolean);
    return { key: a.key, ...(several && { number: i + 1 }), parts, ...(buttons.length > 0 && { buttons }) };
  };
  return {
    header: ["title", placeLine(item.agent) && "where", "machine", "context"].filter(Boolean),
    corner: [
      "react",
      "context",
      item.report && "info",
      ...item.actions.filter((a) => a.kind === "navigate").map((a) => a.id),
      "snooze",
      item.actions.some((a) => a.id === "dismiss") && "dismiss",
    ].filter(Boolean),
    asks: item.asks.map(ask),
    bottom: [...["exit", "close"].filter((id) => item.actions.some((a) => a.id === id)), send?.id].filter(Boolean),
    footer: [item.report && "info", "message"].filter(Boolean),
  };
}

// How long a button ignores presses after it moved.
export const SETTLE_MS = 500;

// The key a block's part above its buttons is measured under.
export const aboveKey = (key) => `${key}-above`;

// A block of the list, a card's header or one of its asks, with its buttons, in
// the order they are drawn, and the gap above it.
export function buttonBlock(key, gap, actions) {
  return { key, gap, buttons: JSON.stringify(orderActions(actions).map((a) => [a.id, a.label])) };
}

// How long the pointer holds the cards in place after it last moved over the
// pane or pressed in it, so that one left resting there does not hold them for good.
export const HOLD_MS = 10000;

// Between cards, status lines and empty slots.
export const CARD_GAP = 12;

// Where each block of the list sits in it, what places its buttons inside it,
// and how tall the list is, from the gap above each block and the measured
// heights. A block with a `least` starts a card, whose blocks together take up
// at least that height. The list starts a CARD_GAP above its first block, so
// that a card's box counts there as anywhere else. Null until every height is known.
export function listPlaces(blocks, heights) {
  const places = new Map();
  let y = -CARD_GAP, cardEnd = y;
  for (const { key, gap, buttons, ticks, least } of blocks) {
    if (!heights.has(key) || (buttons !== undefined && !heights.has(aboveKey(key)))) return null;
    if (least !== undefined) y = Math.max(y, cardEnd);
    y += gap;
    if (least !== undefined) cardEnd = y + least;
    places.set(key, { top: y, height: heights.get(key), above: heights.get(aboveKey(key)), buttons, ticks });
    y += heights.get(key);
  }
  return { places, height: Math.max(y, cardEnd) };
}

// How much of the pane the notice strip may take.
export const STRIP_SHARE = 0.4;

// The keys of the blocks with a button that a change of a scroll area from
// `before` to `after` moved on screen, uncovered or added, new blocks included.
// Each is { places, height, viewport, edge }: the blocks' places from
// listPlaces, the heights of the content and of the area, and where the area
// starts in the pane. The kit tells sizes and not places, so this goes by what
// decides a button's place: its block's place on screen, the height above the
// buttons, and which buttons there are. `offset` is how far the area is
// scrolled, read before or after the change is laid out: an area found at its
// end may have been pulled down to it, so it counts as at its end before too.
export function movedBlocks(before, after, offset) {
  const end = ({ height, viewport }) => Math.max(0, height - viewport);
  const from = offset >= end(after) - 1 ? Math.max(offset, end(before)) : offset;
  const start = (area) => area.edge - Math.min(from, end(area));
  // How much of a block is outside its area.
  const hidden = (area, { top, height }) => {
    const y = start(area) + top;
    return height - Math.max(0, Math.min(y + height, area.edge + area.viewport) - Math.max(y, area.edge));
  };
  const shift = start(after) - start(before);
  // An empty slot's height is measured as one and its card's as a sum, which can differ by a rounding.
  const stayed = (a, b) => a !== undefined && Math.abs(a.top - b.top - shift) < 0.5 && a.above === b.above && a.buttons === b.buttons && a.ticks === b.ticks
    && hidden(before, a) - hidden(after, b) < 0.5;
  return [...after.places].filter(([key, place]) => !stayed(before.places.get(key), place)).map(([key]) => key);
}

// A scroll area of the pane and where its blocks are: `scroll` is its kit
// handle, null while Herdr only checks the mod, `pad` what it draws { above,
// beneath } its blocks, and `box` tells its { viewport, edge }, as movedBlocks
// takes them, for the height of its content.
export class ScrollArea {
  constructor(scroll, pad, box) {
    Object.assign(this, { scroll, pad, box, blocks: [], heights: new Map() });
    this.at = this.measure();
  }

  // Where the area is scrolled to and its height, as last laid out.
  view() {
    return { offset: this.scroll?.offset().y ?? 0, height: this.scroll?.viewport_size().height ?? 0 };
  }

  // Takes the blocks about to be drawn, and returns those that moved.
  draw(blocks) {
    this.blocks = blocks;
    const drawn = new Set(blocks.flatMap(({ key }) => [key, aboveKey(key)]));
    for (const key of this.heights.keys()) if (!drawn.has(key)) this.heights.delete(key);
    return this.place();
  }

  // Takes the height a block, or its part above the buttons, was laid out at,
  // and returns the blocks that moved.
  keepHeight(key, height) {
    if (this.heights.get(key) === height) return [];
    this.heights.set(key, height);
    return this.place();
  }

  // The blocks that moved since the last call, now that the blocks, their
  // heights or the area's box changed; none until every height is known.
  place() {
    const after = this.measure();
    if (after === null) return [];
    const moved = movedBlocks(this.at, after, this.view().offset);
    this.at = after;
    return moved;
  }

  measure() {
    const list = listPlaces(this.blocks, this.heights);
    if (list === null) return null;
    const height = this.pad.above + list.height + this.pad.beneath;
    return { places: list.places, height, ...this.box(height) };
  }

  // Whether the top of the block `key` is in view.
  shows(key) {
    const { offset, height } = this.view();
    return inView(this.at, key, { offset: offset - this.pad.above, height });
  }
}

// Whether the top of the block `key` is in its scroll area, `view` being the
// area's { offset, height }, by its place in `list`, from listPlaces.
export function inView(list, key, view) {
  const top = list?.places.get(key)?.top;
  return top !== undefined && top >= view.offset && top < view.offset + view.height;
}

// What a card's info shows of what the core read of its agent, or null when
// its crook sends no report: readable lines, the report as written, laid out
// when it is JSON, and the card as listed, without the report. `list` is what
// is known of the list holding it: `fetched`, when it was asked for, and
// `crookVersion`, the crook that sent it. Times are Unix milliseconds, `now`
// the one to count back from.
export function debugInfo(item, { fetched, crookVersion } = {}, now) {
  const r = item.report;
  if (!r) return null;
  const a = item.agent;
  let report = null;
  if (r.raw !== undefined) try { report = JSON.parse(r.raw); } catch { /* shown as written */ }
  const valid = report !== null && typeof report === "object" && !Array.isArray(report);
  const lines = [];
  if (valid && Number.isInteger(report.time)) lines.push(`Agent reported ${clock(report.time)}, ${ago(now - report.time)}`);
  if (fetched !== undefined) lines.push(`Cards fetched ${clock(fetched)}, ${ago(now - fetched)}`);
  if (crookVersion) lines.push(`crook ${crookVersion}`);
  lines.push(a.address ? `Terminal pid ${a.pid}, Herdr turn ${a.turn}, ${a.status}` : `Process ${a.pid}, turn ${a.turn}, ${a.status}`);
  if (a.message) lines.push(`${a.address ? "Herdr" : "Its status"} says: ${a.message}`);
  if (r.state === "none") lines.push("The agent has reported nothing");
  else if (r.state === "refused") lines.push(`Report refused: ${r.error}`);
  const { report: _read, ...card } = item;
  return {
    lines,
    report: r.raw === undefined ? null : valid ? JSON.stringify(report, null, 2) : r.raw,
    card: JSON.stringify(card, null, 2),
  };
}

// A time as the local date and time to the second.
function clock(ms) {
  const t = new Date(ms);
  const two = (n) => String(n).padStart(2, "0");
  return `${t.getFullYear()}-${two(t.getMonth() + 1)}-${two(t.getDate())} ${two(t.getHours())}:${two(t.getMinutes())}:${two(t.getSeconds())}`;
}

// How long ago a span of milliseconds was, in its largest whole unit.
function ago(ms) {
  if (ms < 0) return "in the future";
  const s = Math.floor(ms / 1000);
  for (const [unit, size] of [["d", 86400], ["h", 3600], ["m", 60]]) if (s >= size) return `${Math.floor(s / size)}${unit} ago`;
  return `${s}s ago`;
}
