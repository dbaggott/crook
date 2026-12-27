// The web app: every machine's cards as one queue, in a browser or on an
// iPhone's Home Screen. inbox.js and page.js hold what can be tested without
// a DOM. Text from an agent reaches the page only as text.

import {
  CATEGORIES, PRESS_HOLD_MS, SETTLE_MS, SNOOZE_LENGTHS, PRESS_TIMEOUT_MS, TURN_DELAY_MS,
  agentTitle, answerText, askKey, awake, canSend, cardLayout, cardsLeft, categoryOf, chooseOption, contextBlocks, contextPieces, contextText, debugInfo, dismissSaid, dismissUnsent,
  SUGGESTS, filledIn, leftUnsent, liveSettled, liveSnoozes, needsHold, actionWeight, openAction, pickSuggestion, placeCards, placeLine, pressEnded, pressStarted,
  reactArgs, reactionsTo, reactFailure, requestKey, saidAt, sayDone, sendLabel, sendOf, setReaction, settledBy, shownFacts, snoozeFor, snoozeOf, subjectLine,
  tickOf, toCards, undoneReason, unsentHeadline, unsentOn, unsettled, messageText, textPieces,
} from "./inbox.js";
import {
  CAN_WAIT, HIDDEN_READ_MS, MACHINES_READ_MS, NO_ANSWER, READ_MS, SAVED_CARDS_MS, actBody, allActs, allAnswered, anyOn, assistantLine, diagnose, fromBase64url, health, listToSave, machineLabel, newestSetting, nextMorning, pressOutcome, readList, registration, reposIn, sameWait, sameWords, savedList, seenSince, settledSince,
} from "./page.js";
import { ICONS } from "./icons.js";

const HEADERS = { "Crook-Client": "web" };
const READ_TIMEOUT_MS = 15000;
// How long a machine may take to show that anything answers there.
const REACH_TIMEOUT_MS = 5000;
// The window that the page is in: the browser's own, or the one it is popped out
// to. Whatever a window has its own of, such as focus, scrolling and timers, is
// this one's.
let view = window;
const $ = (id) => view.document.getElementById(id);
// Popped out, the page is over every other window, whatever a browser says of
// it while another tab is in front.
const isHidden = () => view === window && document.hidden;

// Runs something later by the clock of the window the page is in now, since a
// browser slows that of a tab behind another. Returns what cancels it.
function later(ms, run) {
  const of = view, id = of.setTimeout(run, ms);
  return () => of.clearTimeout(id);
}

// Puts back later what shows only briefly, or as soon as the page leaves its
// window, whose clock ends with it.
const passing = new Set();
function putBack(ms, run) {
  const once = () => { if (passing.delete(once)) run(); };
  passing.add(once);
  later(ms, once);
}

// What the page keeps across visits, as far as the browser lets it. Each
// machine's last list, which can be large, gives way to all else.
const LIST = "list.";
const kept = {
  get(key, or) {
    try { return JSON.parse(localStorage.getItem(`crook.${key}`)) ?? or; } catch { return or; }
  },
  set(key, value) {
    const write = () => { try { localStorage.setItem(`crook.${key}`, JSON.stringify(value)); return true; } catch { return false; /* it holds until the page ends */ } };
    if (write()) return true;
    if (key.startsWith(LIST)) return false;
    try { for (const k of Object.keys(localStorage)) if (k.startsWith(`crook.${LIST}`)) localStorage.removeItem(k); } catch { return false; }
    return write();
  },
  remove(key) {
    try { localStorage.removeItem(`crook.${key}`); } catch { /* nothing was kept */ }
  },
};

// The machines, the one this page is from first.
let machines = kept.get("machines", [{ name: location.hostname, url: location.origin }]);
// Each machine's last good list, and how its reads went, by name; and the
// machines that the operator asked to try again, until that read ends.
const lists = new Map(), reads = new Map(), trying = new Set();
// Each machine's list as it is saved for the next visit, by name. Until the
// machine answers, it is the one of the last visit.
const savedKey = (name) => `${LIST}${name}`;
const saved = new Map(machines.map((m) => [m.name, savedList(kept.get(savedKey(m.name), null))]).filter(([, list]) => list));
const savedCards = toCards([...saved].map(([machine, { items }]) => ({ machine, items })));
const savedKeys = new Set(savedCards.map((c) => c.key));
// Whether the machines had their time to answer before their saved cards show.
let overdue = false;
// The cards of those lists, and their places on the page.
// Those of a machine that has not answered yet are its saved ones, and the ones
// that something kept refers to, which wait for its answer.
let cards = [...savedCards, ...(kept.get("filled", {}).cards ?? []).filter((c) => !savedKeys.has(c.key))], slots = [];
// The machines still to answer before the spaces that cards left are closed.
const returning = new Set();
let snoozes = kept.get("snoozes", []), reacted = kept.get("reacted", {});
let settled = [], unsent = kept.get("unsent", []), said = [];
// The cards with a press running, the cards whose info is open, and what a
// reaction that failed said, by card key; and by requestKey, whether
// the operator opened or closed a card's context, which holds when the agent
// repeats its asks.
const running = new Set(), infoOpen = new Set(), contextOpen = new Map(), reactFailed = new Map();
// What is filled in, which outlives the page: chosen labels, by askKey; the asks
// whose tick is off; and what is typed, by askKey, or by askKey and action for
// an action's own box. And those boxes.
const choices = new Map(kept.get("filled", {}).choices), unticked = new Set(kept.get("filled", {}).unticked), texts = new Map(kept.get("filled", {}).texts);
const boxes = new Map();
// Each card's element and what it was drawn from; the space of each slot whose
// card left; and until when a button that
// came or moved takes no press, by the name it has in data-press.
const drawn = new Map(), spaces = new Map(), restless = new Map();
// The agent a tapped notification was of, until its card shows.
let wanted = null;
// When a notification of each machine was last tapped, by the machine's name,
// until a later read of it, or the operator, puts that away.
let tapped = kept.get("tapped", {});
// When the operator last came to the page, by a tap or otherwise.
let cameAt = Date.now();

function el(tag, props = {}, ...children) {
  const { className, dataset, ...rest } = props;
  const e = document.createElement(tag);
  if (className) e.className = className;
  for (const [k, v] of Object.entries(rest)) k in e && !k.startsWith("aria-") ? (e[k] = v) : e.setAttribute(k, v);
  Object.assign(e.dataset, dataset);
  e.append(...children.flat().filter((c) => c !== null && c !== undefined && c !== false));
  return e;
}

function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  for (const [k, v] of Object.entries({ viewBox: "0 0 24 24", "aria-hidden": "true", class: "icon" })) svg.setAttribute(k, v);
  svg.innerHTML = ICONS[name];
  return svg;
}

const iconButton = (name, label, onclick, props = {}) => {
  const { className = "", ...rest } = props;
  return el("button", { type: "button", onclick, title: label, "aria-label": label, className: `tool ${className}`, ...rest }, icon(name));
};

const button = (label, onclick, props = {}) => el("button", { type: "button", onclick, ...props }, label);

const urlOf = (name) => {
  const m = machines.find((m) => m.name === name);
  return m === machines[0] ? "" : m.url;
};

// Whether a card is on the page: its machine listed it since the page opened, or
// is overdue and had it when last read.
const isListed = (card) => lists.has(card.machine) || (overdue && savedKeys.has(card.key));
const listOf = (card) => lists.get(card.machine) ?? saved.get(card.machine);
const lastRead = (name) => reads.get(name)?.at ?? saved.get(name)?.at;

const answersOf = (card) => filledIn(card, choices, texts, unticked);

// Whether the window is wide enough for a card's context beside its asks, as
// style.css has it.
let wide;
const showsContext = (card) => contextOpen.get(requestKey(card)) ?? (wide.matches && Boolean(card.item.context));

// ---- Reading the machines

// What cancels each machine's next read, by its name.
const nextReads = new Map();

function schedule(machine, wait) {
  nextReads.get(machine.name)?.();
  nextReads.set(machine.name, later(wait, () => read(machine)));
}

// Whether anything answers at a machine. The page may not read what, but the
// request fails only when nothing does. The service worker answers for the
// page's own files, so it asks for none of them.
const reaches = (machine) => fetch(`${machine.url}/v3/machines`, { mode: "no-cors", cache: "no-store", signal: AbortSignal.timeout(REACH_TIMEOUT_MS) }).then(() => true, () => false);

async function read(machine, fresh = false) {
  nextReads.get(machine.name)?.();
  const began = Date.now(), was = reads.get(machine.name) ?? { failures: 0 };
  // A read asked for since is the newer one.
  was.latest = began;
  reads.set(machine.name, was);
  try {
    const answer = await fetch(`${urlOf(machine.name)}/v3/cards${fresh ? "?fresh" : ""}`, { headers: HEADERS, signal: AbortSignal.timeout(READ_TIMEOUT_MS) });
    const list = readList(answer.status, await answer.text());
    if (was.latest !== began || !machines.some((m) => m.name === machine.name)) return;
    lists.set(machine.name, list);
    Object.assign(was, { at: began, failures: 0, error: null, answers: true, unread: list.unread });
    saveList(machine.name);
    register(machine);
  } catch (error) {
    const hidden = error instanceof TypeError || error.name === "TimeoutError";
    const answers = !hidden || await reaches(machine);
    if (was.latest !== began || !machines.some((m) => m.name === machine.name)) return;
    was.failures++;
    Object.assign(was, { error: hidden ? null : error.message, answers });
  }
  trying.delete(machine.name);
  if (returning.delete(machine.name) && returning.size === 0 && view === window) closeSpaces();
  update();
  schedule(machine, isHidden() ? HIDDEN_READ_MS : READ_MS);
}

async function readMachines() {
  try {
    const answer = await fetch("/v3/machines", { headers: HEADERS, signal: AbortSignal.timeout(READ_TIMEOUT_MS) });
    if (!answer.ok) return;
    const now = (await answer.json()).machines, before = machines;
    kept.set("machines", now);
    machines = now;
    for (const m of before) if (!now.some((n) => n.name === m.name)) { lists.delete(m.name); reads.delete(m.name); returning.delete(m.name); trying.delete(m.name); registerErrors.delete(m.name); registered.delete(m.name); unfiltered.delete(m.name); forgetList(m.name); forgetTap(m.name); nextReads.get(m.name)?.(); }
    for (const m of now) if (!before.some((b) => b.name === m.name)) read(m, true);
    update();
  } catch { /* the reads of the cards say how the machine is doing */ }
}

// Saves a machine's list for the next visit. One that can't be saved leaves
// none, rather than an older one.
function saveList(name) {
  const list = lists.get(name), was = saved.get(name);
  const items = unsettled(toCards([{ machine: name, items: list.items }]), settled, readTimes()).map((c) => c.item);
  const now = listToSave(was, { ...list, items }, reads.get(name).at);
  if (now === was) return;
  saved.set(name, now);
  if (!kept.set(savedKey(name), now)) forgetList(name);
}

function forgetList(name) {
  saved.delete(name);
  kept.remove(savedKey(name));
}

function readAll() {
  for (const m of machines) returning.add(m.name);
  readMachines();
  for (const m of machines) read(m, true);
}

// ---- What the lists change

function update() {
  const now = Date.now();
  // What a running press sends is not left unsent.
  const drafts = cards.filter((c) => !running.has(c.key)).flatMap(draftsOf);
  const listedNow = toCards(machines.filter((m) => lists.has(m.name)).map((m) => ({ machine: m.name, items: lists.get(m.name).items })));
  cards = [...listedNow, ...cards.filter((c) => !lists.has(c.machine) && machines.some((m) => m.name === c.machine))];
  unsent = cardsLeft(unsent, cards, drafts);
  const live = liveSnoozes(snoozes, listedNow, now);
  if (live.length !== snoozes.length) kept.set("snoozes", snoozes = live);
  settled = liveSettled(settled, readTimes());
  for (const [name, at] of Object.entries(tapped)) if (reads.get(name)?.at >= at) forgetTap(name);
  const asks = new Set(cards.flatMap((c) => c.item.asks.map((a) => askKey(c, a))));
  const listed = (key) => asks.has(key.split("\n")[0]);
  for (const map of [choices, unticked, texts, boxes]) for (const key of [...map.keys()]) if (!listed(key)) map.delete(key);
  render();
  // Popped out, the page never comes to the front, which would close them.
  if (view !== window && !view.document.documentElement.matches(":hover")) closeSpaces();
}

// Keeps what is filled in and what was not sent, with every card that either is
// on, since a phone can end the page at any time in the background.
function keepFilled() {
  const some = cards.filter((c) => unsent.some((e) => e.on === c.key) || c.item.asks.some((a) => {
    const key = askKey(c, a);
    return choices.has(key) || unticked.has(key) || [...texts.keys()].some((k) => k.split("\n")[0] === key);
  }));
  for (const [key, value] of Object.entries({ unsent, filled: { cards: some, choices: [...choices], unticked: [...unticked], texts: [...texts] } })) {
    const now = JSON.stringify(value);
    if (keepFilled[key] !== now) kept.set(key, value);
    keepFilled[key] = now;
  }
}

const readTimes = () => Object.fromEntries([...reads].filter(([, r]) => r.at).map(([name, r]) => [name, r.at]));

// What is filled in on a card and not sent.
function draftsOf(card) {
  const send = sendOf(card), out = [];
  const answers = send ? answersOf(card).filter((a) => a.tick === undefined) : [];
  if (answers.length > 0) out.push({ card, press: { action: send, answers } });
  for (const ask of card.item.asks) for (const action of ask.actions) {
    const text = action.input === "text" ? texts.get(boxKey(card, ask, action)) ?? "" : "";
    if (text.trim() !== "") out.push({ card, press: { ask: ask.key, action, text } });
  }
  return out;
}

// Empties what a press sent. What else is filled in on its card stays, and is
// shown as not sent once the card leaves.
function forget(card, { ask, action, answers }) {
  for (const { ask: key } of answers ?? []) {
    choices.delete(askKey(card, { key }));
    unticked.delete(askKey(card, { key }));
    clearText(askKey(card, { key }));
  }
  if (action.input === "text") clearText(boxKey(card, { key: ask }, action));
}

function clearText(key) {
  texts.delete(key);
  if (boxes.has(key)) boxes.get(key).value = "";
}

// ---- Pressing

async function press(card, what) {
  if (running.has(card.key)) return;
  running.add(card.key);
  unsent = pressStarted(unsent, card, what);
  render();
  let outcome;
  try {
    const answer = await fetch(`${urlOf(card.machine)}/v3/act`, {
      method: "POST", headers: { ...HEADERS, "Content-Type": "application/json" }, body: JSON.stringify(actBody(card.item.id, what)),
      signal: AbortSignal.timeout(PRESS_TIMEOUT_MS),
    });
    outcome = pressOutcome(answer.status, await answer.text());
  } catch {
    outcome = NO_ANSWER;
  }
  running.delete(card.key);
  if (undoneReason(outcome) === null) {
    forget(card, what);
    settled = [...settled.filter((s) => s.key !== card.key), settledBy(card, Date.now())];
    if (lists.has(card.machine)) saveList(card.machine);
    takeSlot(card);
    const layout = cardLayout(card.item);
    said = sayDone(said, card, outcome.message && messageText(layout, what.ask, outcome.message));
  }
  unsent = pressEnded(unsent, card, what, outcome, cards);
  render();
  const machine = machines.find((m) => m.name === card.machine);
  if (machine) schedule(machine, TURN_DELAY_MS + 50);
}

async function react(card, id, on) {
  let failure;
  try {
    const [, body] = reactArgs(card, id, on);
    const answer = await fetch(`${urlOf(card.machine)}/v3/react`, { method: "POST", headers: { ...HEADERS, "Content-Type": "application/json" }, body, signal: AbortSignal.timeout(READ_TIMEOUT_MS) });
    failure = reactFailure({ code: answer.status, stdout: await answer.text(), stderr: "" });
  } catch {
    failure = { reason: "no answer came, so it may not have been kept" };
  }
  if (failure) reactFailed.set(card.key, failure.reason);
  else {
    reactFailed.delete(card.key);
    kept.set("reacted", reacted = setReaction(reacted, card, id, on));
  }
  render();
}

// The snoozes a card offers, by their labels, each as when one made at `now`
// ends. No label names a day, since a card may be drawn long before the press.
const SNOOZES = {
  ...Object.fromEntries(Object.entries(SNOOZE_LENGTHS).map(([label, length]) => [label, (now) => now + length])),
  [`Until ${new Date(nextMorning(Date.now())).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })}`]: nextMorning,
};

function snooze(card, until) {
  kept.set("snoozes", snoozes = [...snoozes.filter((s) => s.agentKey !== card.agentKey), snoozeFor(card, until)]);
  takeSlot(card);
  render();
}

const pressName = (card, ask, id) => JSON.stringify([card.key, ask?.key ?? null, id]);

// A press handler that does nothing just after its button came or moved, so
// that a change of the list puts no other button under a finger.
const steady = (run) => (e) => {
  if (performance.now() >= (restless.get(e.currentTarget.dataset.press) ?? 0)) run(e);
};

// Where each named control is on the page, however far that is scrolled.
const places = () => new Map([...$("cards").querySelectorAll("[data-press]")].map((b) => {
  const { left, top } = b.getBoundingClientRect();
  return [b.dataset.press, `${Math.round(left + view.scrollX)},${Math.round(top + view.scrollY)}`];
}));

// The control in `element`, a card drawn anew, that takes the focus of `active`,
// which was in the card before; the card itself when that is gone or off.
function refocus(element, active) {
  const same = active.isConnected ? active : [...element.querySelectorAll("[data-press]")].find((b) => b.dataset.press === active.dataset.press);
  (same && !same.disabled ? same : element).focus({ preventScroll: true });
}

// ---- Drawing

// A card that the operator put away leaves no space.
function takeSlot(card) {
  slots = slots.filter((s) => s.key !== card.agentKey);
}

// The heights of the agents' slots as they are drawn.
const heights = () => new Map(slots.map((s) => [s.key, (s.shown ? drawn.get(s.shown.key)?.element : spaces.get(s.key))?.getBoundingClientRect().height ?? 0]));

// Closes the spaces that cards left, once nothing under a finger can move by it.
function closeSpaces() {
  if (!slots.some((s) => s.shown === null || s.least > 0)) return;
  slots = slots.filter((s) => s.shown !== null).map((s) => ({ ...s, least: 0 }));
  render();
}

// `chosen` is the key of the card that the operator just changed something on,
// whose own buttons may move under their finger.
function render(chosen = null) {
  const now = Date.now();
  const shown = awake(unsettled(cards.filter(isListed), settled, readTimes()), snoozes);
  slots = placeCards(slots, shown, heights());
  const list = $("cards"), before = places();
  const keys = new Set(slots.map((s) => s.shown?.key));
  for (const [key, d] of [...drawn]) if (!keys.has(key)) { d.element.remove(); drawn.delete(key); }
  const empty = new Set(slots.filter((s) => !s.shown).map((s) => s.key));
  for (const [key, space] of [...spaces]) if (!empty.has(key)) { space.remove(); spaces.delete(key); }
  let last = null;
  for (const { key, shown: card, least } of slots) {
    const from = card && signature(card), was = card && drawn.get(card.key);
    let element = was?.element;
    if (!card) {
      if (!spaces.has(key)) spaces.set(key, el("div", { className: "space" }));
      element = spaces.get(key);
    } else if (was?.signature !== from) {
      const active = view.document.activeElement, held = was?.element.contains(active);
      element = drawCard(card);
      const read = was?.element.querySelector(".context")?.scrollTop;
      if (was) was.element.replaceWith(element);
      if (read) element.querySelector(".context")?.scrollTo(0, read);
      if (held) refocus(element, active);
      drawn.set(card.key, { element, signature: from });
    }
    element.style.minHeight = least > 0 ? `${least}px` : "";
    // Moving an element takes its focus, so only one out of place is moved.
    const place = last ? last.nextSibling : list.firstChild;
    if (place !== element) list.insertBefore(element, place);
    last = element;
  }
  drawMachines();
  drawPairing();
  drawEmpty(shown.length);
  drawTabs(shown.length);
  drawUnsent();
  drawSnoozed();
  said = saidAt(said, () => !isHidden(), now);
  drawSaid();
  const after = places(), until = performance.now() + SETTLE_MS;
  for (const name of [...restless.keys()]) if (!after.has(name)) restless.delete(name);
  for (const [name, place] of after) if (before.get(name) !== place && JSON.parse(name)[0] !== chosen) restless.set(name, until);
  document.title = shown.length > 0 ? `(${shown.length}) Crook` : "Crook";
  (shown.length > 0 ? navigator.setAppBadge?.(shown.length) : navigator.clearAppBadge?.())?.catch(() => {});
  tidyNotifications();
  keepFilled();
  if (wanted && tab === "inbox") find(shown);
}

// Everything a card is drawn from but what is typed.
function signature(card) {
  return JSON.stringify([
    card.item, listOf(card).reactions, disabled(card), unreached(card) && timeText(lastRead(card.machine)), running.has(card.key), infoOpen.has(card.key), showsContext(card), wide.matches, health(reads.get(card.machine)), reactFailed.get(card.key) ?? null,
    card.item.asks.map((a) => [choices.get(askKey(card, a)) ?? [], unticked.has(askKey(card, a))]),
    unsent.filter((e) => e.on === card.key).map((e) => [e.ask, e.reason]), reactionsTo(reacted, card),
  ]);
}

const unreached = (card) => !lists.has(card.machine) || reads.get(card.machine).failures > 1;
const disabled = (card) => running.has(card.key) || unreached(card) || lists.get(card.machine).pressed.includes(card.item.id);

const boxKey = (card, ask, action) => `${askKey(card, ask)}${action ? `\n${action.id}` : ""}`;

// A text box, which outlives the drawings of its card.
function box(card, ask, action, label) {
  const key = boxKey(card, ask, action);
  if (!boxes.has(key)) {
    boxes.set(key, el("textarea", { rows: 1, placeholder: label, "aria-label": label, value: texts.get(key) ?? "", oninput: (e) => {
      texts.set(key, e.target.value);
      typed(card, ask, action);
    } }));
  }
  return boxes.get(key);
}

// An ask that takes one answer has the last one given: what is typed takes the
// place of an option or a tick, and either of those empties the box.
function typed(card, ask, action) {
  const key = askKey(card, ask);
  if (!action && texts.get(key).trim() !== "") {
    if (!ask.multiSelect) choices.delete(key);
    if (tickOf(card, ask)) unticked.add(key);
    render(card.key);
  }
  if (!action) markSuggestions(card, ask);
  drawSend(card);
  keepFilled();
}

// Marks the suggestion that the ask's box holds, on the card as it is drawn, so
// that the box stays in place while it is typed in.
function markSuggestions(card, ask) {
  for (const reply of ask.suggestions ?? []) {
    drawn.get(card.key)?.element.querySelector(`[data-press="${CSS.escape(suggestionName(card, ask, reply))}"]`)?.setAttribute("aria-pressed", texts.get(askKey(card, ask)) === reply);
  }
}

const suggestionName = (card, ask, reply) => pressName(card, ask, `suggestion ${reply}`);

function emptyBox(card, ask) {
  if (!ask.multiSelect) clearText(askKey(card, ask));
}

function drawCard(card) {
  const { item } = card, layout = cardLayout(item), off = disabled(card);
  const root = el("article", { className: `card ${CATEGORIES.includes(categoryOf(item.asks)) ? categoryOf(item.asks) : ""}${unreached(card) ? " away" : ""}`, tabIndex: -1 });
  const place = placeLine(item.agent), { state } = health(reads.get(card.machine));
  const main = el("div", { className: "main" },
    el("header", {},
      el("div", { className: "name" },
        el("h2", {}, agentTitle(item.agent)),
        el("p", { className: "where" }, place && `${place} · `, el("span", { className: `dot ${healthClass(card.machine)}`, title: state }),
          [machineLabel(card.machine), unreached(card) && `as of ${timeText(lastRead(card.machine))}`].filter(Boolean).join(" · "))),
      drawCorner(card, layout, off)),
    showsContext(card) && !wide.matches && drawContext(card),
    layout.asks.map((l, i) => drawAsk(card, item.asks[i], l, off)));
  const send = sendOf(card);
  const bottom = layout.bottom.map((id) => item.actions.find((a) => a.id === id));
  if (bottom.length > 0) main.append(el("div", { className: "row bottom" }, bottom.map((action) => part(action.id, action === send
    ? button("", steady(() => {
      const answers = answersOf(card);
      if (canSend(card, answers)) press(card, { action, answers });
    }), { className: "primary send", dataset: { press: pressName(card, null, action.id) } })
    : actionButton(card, undefined, action, off)))));
  for (const e of unsentOn(unsent, card)) if (e.reason) main.append(el("p", { className: "error", role: "alert" }, e.reason));
  if (unreached(card)) main.append(el("p", { className: "where" }, `${machineLabel(card.machine)} gives no answer to this page now, so this may have changed. Its buttons work again once it answers.`));
  if (reactFailed.has(card.key)) main.append(el("p", { className: "error" }, `Reaction: ${reactFailed.get(card.key)}`));
  root.append(main);
  if (showsContext(card) && wide.matches) root.append(drawContext(card));
  if (infoOpen.has(card.key)) {
    const info = debugInfo(item, { fetched: lastRead(card.machine), crookVersion: listOf(card).crookVersion }, Date.now());
    root.append(el("div", { className: "info" }, el("p", { className: "where text" }, info.lines.join("\n")), info.report && el("pre", {}, info.report), el("pre", {}, info.card)));
  }
  drawSend(card, root);
  return root;
}

// What the agent said before it asked, its Markdown formatted.
function drawContext(card) {
  const pieces = (found, i) => found.map((p, n) => {
    const drawn = pressable(p, pressName(card, null, `context ${i} ${n} ${p.text}`));
    return p.bold ? el("strong", {}, drawn) : drawn;
  });
  return el("div", { className: "text context", tabIndex: 0, role: "region", "aria-label": "What the agent said" }, contextBlocks(contextText(card.item)).map((b, i) => ({
    heading: () => el("h3", {}, pieces(contextPieces(b.text), i)),
    item: () => el("div", { className: "item", style: `--depth: ${b.depth}` }, el("span", {}, `${b.marker} `), el("div", {}, pieces(contextPieces(b.text), i))),
    text: () => el("p", {}, pieces(contextPieces(b.text), i)),
    code: () => el("div", { className: "command" }, el("pre", {}, b.text), copyButton(b.text, pressName(card, null, `context ${i} ${b.text}`))),
    table: () => el("pre", { className: "table" }, pieces(textPieces(b.text), i)),
  })[b.kind]()));
}

// The card's Send, brought in line with what is filled in.
function drawSend(card, root = drawn.get(card.key)?.element) {
  const send = root?.querySelector(".send");
  if (!send) return;
  card = cards.find((c) => c.key === card.key) ?? card;
  const answers = answersOf(card);
  send.textContent = running.has(card.key) ? "Sending…" : sendLabel(answers);
  send.disabled = disabled(card) || !canSend(card, answers);
}

// An element that draws the part of a card that its layout calls `name`, or
// nothing for one this page can't offer.
function part(name, element) {
  if (element) element.dataset.part = name;
  return element;
}

// The corner row, with the reactions and the info in one menu, as the Android
// app has them.
function drawCorner(card, { corner }, off) {
  const { item } = card, reactions = listOf(card).reactions, set = reactionsTo(reacted, card);
  const info = corner.includes("info"), toggleInfo = () => { infoOpen.has(card.key) ? infoOpen.delete(card.key) : infoOpen.add(card.key); render(card.key); };
  const draw = {
    react: () => (reactions.length > 0 || info) && pick("more", "More", [
      reactions.length > 0 && el("optgroup", { label: "React: only crook sees it" }, reactions.map((r) => choice(`${set.includes(r.id) ? "✓ " : ""}${r.label}`, () => react(card, r.id, !set.includes(r.id)), { disabled: unreached(card) }))),
      info && choice(infoOpen.has(card.key) ? "Hide what crook read" : "What crook read", toggleInfo),
    ], pressName(card, null, "react"), set.length > 0 ? "lit" : "quiet"),
    context: () => {
      const open = showsContext(card), label = open ? "Hide the context" : item.context ? "Context" : "Context: nothing to read";
      return iconButton(item.context ? "context" : "context-empty", label, () => { contextOpen.set(requestKey(card), !open); render(); },
        { className: open ? "lit" : item.context ? "" : "quiet", "aria-expanded": open, dataset: { press: pressName(card, null, "context") } });
    },
    snooze: () => pick("snooze", "Snooze", Object.entries(SNOOZES).map(([label, until]) => choice(label, () => snooze(card, until(Date.now())))), pressName(card, null, "snooze")),
    dismiss: () => iconButton("dismiss", "Dismiss", steady(() => press(card, { action: item.actions.find((a) => a.id === "dismiss") })), { disabled: off, dataset: { press: pressName(card, null, "dismiss") } }),
  };
  return el("div", { className: "corner" }, corner.filter((id) => id !== "info").map((id) => part(id, draw[id] ? draw[id]() : actionButton(card, undefined, item.actions.find((a) => a.id === id), off))));
}

// One entry of a menu, and what it runs.
const choice = (label, run, props = {}) => Object.assign(el("option", { value: label, ...props }, label), { run });

// A menu behind an icon, which runs what is chosen. The browser's own, so that
// it works as menus do on the device, and stays open while the page is drawn.
function pick(name, label, options, press, className = "") {
  const select = el("select", { "aria-label": label, title: label, dataset: { press } }, el("option", { value: "", hidden: true, disabled: true, selected: true }, label), options);
  select.onchange = () => { const { run } = select.selectedOptions[0]; select.value = ""; run?.(); };
  return el("span", { className: `tool ${className}` }, icon(name), select);
}

function drawAsk(card, ask, layout, off) {
  const key = askKey(card, ask), chosen = choices.get(key) ?? [], open = openAction(ask.actions);
  const draw = {
    subject: () => {
      const { subject } = ask, title = subject.facts?.find((f) => f.name === "title")?.value;
      return el("p", { className: "subject" }, title && el("strong", {}, title),
        open ? el("a", { href: open.target.url, target: "_blank", rel: "noopener noreferrer" }, subjectLine(subject), icon("open")) : el("span", {}, subjectLine(subject)));
    },
    text: () => el("p", { className: "text" }, textPieces(ask.text).map((p, i) => pressable(p, pressName(card, ask, `text ${i} ${p.text}`)))),
    choices: () => el("div", { className: `choices${ask.multiSelect ? " any" : ""}`, role: "group", "aria-label": ask.multiSelect ? "Choose any" : "Choose one" }, ask.options.map((o) =>
      button([el("span", { className: "pick" }), el("span", {}, o.label, o.description && el("span", { className: "description" }, o.description))], steady(() => {
        choices.set(key, chooseOption(ask, choices.get(key) ?? [], o.label));
        emptyBox(card, ask);
        if (tickOf(card, ask)) unticked.add(key);
        render(card.key);
      }), { "aria-pressed": chosen.includes(o.label), disabled: off, dataset: { press: pressName(card, ask, `option ${o.label}`) } }))),
    options: () => el("ul", {}, ask.options.map((o) => el("li", {}, o.label, o.description && el("span", { className: "description" }, o.description)))),
    command: () => el("div", { className: "command" }, el("pre", {}, ask.command), copyButton(ask.command, pressName(card, ask, "copy"))),
    facts: () => el("dl", { className: "facts" }, shownFacts(ask.subject).flatMap((f) => [el("dt", {}, f.name), el("dd", {}, f.value)])),
    suggestions: () => el("div", { className: "choices", role: "group", "aria-label": SUGGESTS }, el("p", { className: "where" }, SUGGESTS), ask.suggestions.map((reply) =>
      button([el("span", { className: "pick" }), el("span", {}, reply)], steady(() => {
        const text = pickSuggestion(texts.get(key) ?? "", reply);
        box(card, ask).value = text;
        texts.set(key, text);
        typed(card, ask);
      }), { "aria-pressed": texts.get(key) === reply, disabled: off, dataset: { press: suggestionName(card, ask, reply) } }))),
    tick: () => el("label", { className: "check" }, el("input", {
      type: "checkbox", checked: !unticked.has(key), disabled: off, dataset: { press: pressName(card, ask, "tick") },
      onchange: (e) => {
        if (e.target.checked) {
          unticked.delete(key);
          choices.delete(key);
          emptyBox(card, ask);
        } else unticked.add(key);
        render(card.key);
      },
    }), tickOf(card, ask).label),
    buttons: () => el("div", { className: "row" }, layout.buttons.map((id) => actionButton(card, ask, ask.actions.find((a) => a.id === id), off))),
    box: () => box(card, ask, null, ask.options?.length > 0 ? "Another answer" : "Answer"),
  };
  const drawn = layout.parts.map((name) => part(name, draw[name]())), beside = (p) => ["subject", "text"].includes(p.dataset.part);
  return el("section", { className: "ask" },
    el("div", { className: "asked" }, layout.number !== undefined && el("span", { className: "number" }, String(layout.number)), el("div", {}, drawn.filter(beside))),
    drawn.filter((p) => !beside(p)),
    unsentOn(unsent, card, ask.key).filter((e) => e.reason).map((e) => el("p", { className: "error", role: "alert" }, e.reason)));
}

// The button of an action, or nothing for one that goes to a terminal, which
// no browser can show.
function actionButton(card, ask, action, off) {
  if (action.kind === "navigate") {
    return action.target.url && el("a", { className: "open", href: action.target.url, target: "_blank", rel: "noopener noreferrer" }, action.label);
  }
  const label = [el("span", {}, action.label), action.description && el("span", { className: "description" }, action.description)];
  const run = () => press(card, { ...(ask && { ask: ask.key }), action }), dataset = { press: pressName(card, ask, action.id) };
  if (action.input === "text") {
    const typed = box(card, ask, action, action.label);
    return el("div", { className: "typed" }, typed, el("div", { className: "row" }, button(label, steady(() => {
      if (typed.value.trim() !== "") press(card, { ask: ask.key, action, text: typed.value });
    }), { disabled: off, dataset })));
  }
  if (needsHold(action)) return holdButton(label, run, { disabled: off, dataset });
  return button(label, steady(run), { disabled: off, dataset, className: actionWeight(action) === "primary" ? "primary" : "" });
}

// How long a button that was let go too soon says to hold it.
const HINT_MS = 1500;

// A button that runs only once held down, or, from a keyboard or a screen
// reader, which can't hold it, once confirmed.
function holdButton(label, run, props) {
  let cancel = null, pointer = false;
  const b = button(label, steady((e) => {
    const tapped = pointer && e.detail !== 0;
    pointer = false;
    if (tapped) return;
    if (view.confirm("Close the terminal? This ends the agent, and can't be undone.")) run();
  }), { ...props, className: "hold", title: "Hold to close", "aria-label": label[0].textContent });
  const stop = () => { cancel?.(); b.classList.remove("holding"); };
  const hint = () => {
    if (!b.classList.contains("holding")) return;
    b.dataset.hint = "Hold to close";
    putBack(HINT_MS, () => { delete b.dataset.hint; });
  };
  b.onpointerdown = (e) => { pointer = true; steady(() => { b.classList.add("holding"); cancel = later(PRESS_HOLD_MS, () => {
      stop();
      // A card drawn anew meanwhile has another button, and this one no longer
      // learns that it was let go.
      if (b.isConnected) run();
    }); })(e); };
  b.onpointerup = () => { hint(); stop(); };
  b.onpointerleave = b.onpointercancel = stop;
  b.oncontextmenu = (e) => e.preventDefault();
  return b;
}

// A piece of an agent's text: a web link opens, and what was in backticks is
// copied, unless the press ended a selection.
function pressable({ text, press, url = text }, name) {
  if (press === null) return text;
  if (press === "open") {
    const a = el("a", { href: url, title: url === text ? "" : url, target: "_blank", rel: "noopener noreferrer", dataset: { press: name } }, text);
    a.onclick = (e) => { let still = false; steady(() => { still = true; })(e); if (!still) e.preventDefault(); };
    return a;
  }
  const code = el("span", { className: "copy", role: "button", tabIndex: 0, title: "Copy", dataset: { press: name } }, text, icon("copy"));
  code.onclick = steady(async (e) => {
    if (e.detail !== 0 && !view.getSelection().isCollapsed) return;
    const say = (title, name) => { code.title = title; code.className = `copy ${name}`; code.lastChild.replaceWith(icon(name === "copied" ? "copied" : "copy")); };
    try { await view.navigator.clipboard.writeText(text); say("Copied", "copied"); } catch { say("Could not copy", "failed"); }
    putBack(2000, () => say("Copy", ""));
  });
  code.onkeydown = (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); code.click(); } };
  return code;
}

function copyButton(text, name) {
  const b = iconButton("copy", "Copy", async () => {
    const say = (label, face) => { b.title = label; b.setAttribute("aria-label", label); b.replaceChildren(face); };
    try { await view.navigator.clipboard.writeText(text); say("Copied", icon("copied")); } catch { say("Could not copy", "Could not copy"); }
    putBack(2000, () => say("Copy", icon("copy")));
  }, name ? { dataset: { press: name } } : {});
  return b;
}

// Draws what `make` gives into the element `id` when `from` changed, so that
// nothing under a finger or a selection is replaced by its like.
function redraw(id, from, make) {
  const root = $(id), now = JSON.stringify(from);
  if (root.dataset.from === now) return;
  root.dataset.from = now;
  root.replaceChildren(...make());
}

function drawMachines() {
  const doing = machines.map((m) => {
    const read = reads.get(m.name), at = lastRead(m.name);
    return {
      name: m.name, label: machineLabel(m.name), ...health(read), at: at ? timeText(at) : null, version: (lists.get(m.name) ?? saved.get(m.name))?.crookVersion ?? null,
      trying: trying.has(m.name), wrong: diagnose(m.name, machines, reads),
    };
  });
  redraw("machines", doing.map(({ label, mark, state }) => [label, mark, state]), () => doing.map(({ label, mark, state }) =>
    el("span", { title: state }, markOf(mark), label, el("span", { className: "spoken" }, ` ${state}. `))));
  for (const { at, ...of } of doing) {
    const from = JSON.stringify(of), was = machineRows.get(of.name);
    if (was?.from !== from) {
      const row = drawMachine(of), focused = was?.row.contains(view.document.activeElement);
      was?.row.replaceWith(row);
      if (focused) row.querySelector("button").focus({ preventScroll: true });
      machineRows.set(of.name, { row, from });
    }
    const time = machineRows.get(of.name).row.querySelector(".at"), text = at ? ` · last answered ${at}` : "";
    if (time.textContent !== text) time.textContent = text;
  }
  for (const name of machineRows.keys()) if (!doing.some((m) => m.name === name)) machineRows.delete(name);
  const rows = doing.map((m) => machineRows.get(m.name).row), list = $("machine-list");
  if (list.children.length !== rows.length || rows.some((row, i) => list.children[i] !== row)) list.replaceChildren(...rows);
  // Beneath the cards, so that it moves none.
  const trouble = machines.flatMap((m) => {
    const wrong = diagnose(m.name, machines, reads);
    return wrong ? [`${machineLabel(m.name)}: ${wrong.text}`] : [];
  });
  redraw("trouble", trouble, () => trouble.map((text) => el("p", { className: "error" }, text)));
}

// A time today as the clock shows it, and another with its date.
const timeText = (at) => new Date(at).toLocaleString([], {
  hour: "numeric", minute: "2-digit", ...(new Date(at).toDateString() !== new Date().toDateString() && { month: "short", day: "numeric" }),
});

// The class that colors a machine by the mark of its health, in the order the
// Machines tab's bars have them.
const HEALTH_CLASS = { "✓": "up", "…": "connecting", "!": "partly", "○": "off" };
const healthClass = (name) => HEALTH_CLASS[health(reads.get(name)).mark];

// All as wide, so that a machine that goes or comes back moves no card.
const markOf = (mark) => el("span", { className: `mark ${HEALTH_CLASS[mark]}`, "aria-hidden": "true" }, mark);

// Each machine's row and what it was drawn from. The time of its last answer
// changes in place, so that a command being copied stays.
const machineRows = new Map();

function drawMachine({ name, label, mark, state, version, trying: again, wrong }) {
  return el("li", { className: HEALTH_CLASS[mark] },
    el("div", { className: "machine" },
      el("div", {}, el("strong", {}, markOf(mark), label),
        el("p", { className: "where" }, state, el("span", { className: "at" }), version && ` · crook ${version}`)),
      button(again ? "Trying…" : "Try now", () => {
        const machine = machines.find((m) => m.name === name);
        if (!machine || trying.has(name)) return;
        trying.add(name);
        read(machine, true);
        drawMachines();
      }, { "aria-label": `${again ? "Trying" : "Try"} ${label} ${again ? "" : "now"}`.trim() })),
    wrong && el("p", { className: "error" }, wrong.text),
    wrong && drawSteps("ul", wrong.steps));
}

const drawSteps = (list, steps) => steps.length > 0 && el(list, { className: "steps" }, steps.map(({ text, command }) =>
  el("li", {}, text, command && el("div", { className: "command" }, el("pre", {}, command), copyButton(command)))));

// How to pair a machine with the one the page is from, whose name is all that
// changes of it.
function drawPairing() {
  const here = machineLabel(machines[0].name);
  redraw("pairing", here, () => [
    el("details", {}, el("summary", {}, "Add a machine"), drawSteps("ol", [
      { text: "Install crook and Tailscale on it. Then, on it, run:", command: "crook setup --phone" },
      { text: `On ${here}, run:`, command: "crook peer invite" },
      { text: "On the new machine, run this with the invite that printed:", command: "crook peer add '<invite>'" },
    ])),
    el("details", {}, el("summary", {}, "Remove a machine"), drawSteps("ol", [
      { text: `On ${here}, find its id:`, command: "crook peer ls" },
      { text: `On ${here}, run this with that id:`, command: "crook peer remove <id>" },
      { text: `On the other machine, do the same for ${here}. That also ends its notifications here.` },
    ])),
  ]);
}

// ---- The tabs

const TABS = { inbox: "Inbox", machines: "Machines", assistant: "Assistant", settings: "Settings" };
const PANELS = { inbox: "inbox", machines: "machine-panel", assistant: "assistant", settings: "settings" };
let tab = "inbox";
// How far each tab was scrolled when it was left.
const scrolled = {};

function showTab(name) {
  if (name === tab) return;
  scrolled[tab] = view.scrollY;
  tab = name;
  for (const [t, id] of Object.entries(PANELS)) $(id).hidden = t !== tab;
  // First, since a tapped notification's card is then scrolled to.
  view.scrollTo(0, scrolled[tab] ?? 0);
  if (tab === "inbox") closeSpaces();
  if (tab === "assistant") { drawAssistant(); readAssistants(); }
  render();
}

function drawTabs(waiting) {
  const bars = machines.map((m) => healthClass(m.name)).sort((a, b) => Object.values(HEALTH_CLASS).indexOf(a) - Object.values(HEALTH_CLASS).indexOf(b));
  const failed = notificationsFail();
  const more = {
    inbox: () => waiting > 0 && el("span", { className: "badge" }, String(waiting), el("span", { className: "spoken" }, " waiting")),
    machines: () => el("span", { className: "bars", "aria-hidden": "true" }, bars.map((c) => el("i", { className: c }))),
    settings: () => failed && el("span", { className: "badge" }, "!", el("span", { className: "spoken" }, " notifications have a problem")),
  };
  const focused = view.document.activeElement?.dataset?.tab;
  redraw("tabs", [tab, waiting, bars, failed], () => Object.entries(TABS).map(([name, label]) =>
    el("button", { type: "button", title: label, "aria-current": name === tab ? "page" : "false", dataset: { tab: name }, onclick: () => showTab(name) },
      el("span", { className: "face" }, icon(name)), el("span", { className: "label" }, label), more[name]?.())));
  if (focused) view.document.querySelector(`[data-tab=${focused}]`).focus({ preventScroll: true });
}

function drawEmpty(count) {
  $("empty").hidden = count > 0;
  if (count > 0) return;
  const all = allAnswered(machines, reads);
  const missing = machines.filter((m) => health(reads.get(m.name)).state !== "answered").length;
  const text = all ? "There are no messages for you" : `Cards may be missing: ${missing} of ${machines.length} machines ${missing === 1 ? "has" : "have"} not answered with everything`;
  redraw("empty", text, () => [el("img", { src: "/icon-192.png", alt: "" }), el("h2", { hidden: !all }, "Baa-ram-ewe, baa-ram-ewe"), el("p", {}, text)]);
}

function drawUnsent() {
  redraw("unsent", leftUnsent(unsent), () => leftUnsent(unsent).map((e) => {
    const text = e.text ?? e.answers.map(answerText).join("\n");
    return el("div", { className: "note" }, el("div", {}, el("strong", {}, `${e.agent} · ${machineLabel(e.machine)}`), el("p", {}, unsentHeadline(e)), text && el("pre", {}, text)),
      el("div", { className: "row" }, text && copyButton(text), iconButton("dismiss", "Dismiss", () => { unsent = dismissUnsent(unsent, e.number); render(); })));
  }));
}

function drawSnoozed() {
  const away = cards.filter(isListed).map((card) => ({ card, until: snoozeOf(card, snoozes)?.until })).filter((a) => a.until).sort((a, b) => a.until - b.until);
  const root = $("snoozed");
  root.hidden = away.length === 0;
  root.querySelector("summary").textContent = `Snoozed (${away.length})`;
  redraw("snoozed-cards", away.map(({ card: c, until }) => [c.agentKey, c.item.agent.title, timeText(until)]), () => away.map(({ card: c, until }) => el("li", {},
    el("div", {}, `${agentTitle(c.item.agent)} · ${machineLabel(c.machine)}`, el("p", { className: "where" }, `Until ${timeText(until)}`)),
    iconButton("wake", "Wake", () => { kept.set("snoozes", snoozes = snoozes.filter((s) => s.agentKey !== c.agentKey)); render(); }))));
}

// What presses said, and the machines whose tapped notification has no answer
// yet. One that is awake answers sooner than its note shows.
function drawSaid() {
  const silent = Date.now() - cameAt < SAVED_CARDS_MS ? [] : machines.map((m) => m.name).filter((name) => tapped[name]);
  const note = (text, dismiss) => el("div", { className: "note" }, text, iconButton("dismiss", "Dismiss", () => { dismiss(); render(); }));
  redraw("said", [silent, said.map((e) => e.number)], () => [
    ...silent.map((name) => note(`${machineLabel(name)} sent the notification you tapped, but gives no answer now. Once it answers, its request shows here if it still waits.`, () => forgetTap(name))),
    ...said.map((e) => note(`${e.agent}: ${e.text}`, () => { said = dismissSaid(said, e.number); })),
  ]);
}

// Takes the page to the agent whose notification was tapped, its machine's name
// and its own with a slash between.
function tap(agent) {
  wanted = agent;
  showTab("inbox");
  cameAt = Date.now();
  const [machine] = agent.split("/");
  if (machine) kept.set("tapped", tapped = { ...tapped, [machine]: cameAt });
}

function forgetTap(name) {
  if (!(name in tapped)) return;
  const { [name]: _, ...rest } = tapped;
  kept.set("tapped", tapped = rest);
}

// Scrolls to the card of the agent whose notification was tapped. A saved card
// may be an earlier one than the notification is of.
function find(shown) {
  const card = shown.find((c) => c.agentKey === wanted && lists.has(c.machine));
  if (!card) return;
  wanted = null;
  const { element } = drawn.get(card.key);
  element.scrollIntoView({ block: "start" });
  element.classList.add("found");
  putBack(2000, () => element.classList.remove("found"));
}

// ---- The assistant

// What each machine said last of its assistant, by name: its state, and an
// error when the last request failed; and how many requests to it began.
const assistants = new Map(), asked = new Map();
// The instructions, repos and wait the operator filled in and has not saved, or
// null.
let draft = null, assistantError = null;
// The most seconds that a card can wait, as crook has it.
const MAX_WAIT = 600;
// Ends the change being made, or null when none is.
let changing = null;

const shownSetting = () => newestSetting(machines.map((m) => assistants.get(m.name) ?? {}));

// Has a machine say how its assistant is, once it has the change given, if
// any. Only the request begun last counts, so that a read from before a change
// does not undo what the page shows of it.
async function askAssistant({ name }, change, signal) {
  // A crook that has no wait refuses a change that names one.
  if (change && assistants.get(name)?.state?.setting.waitSeconds === undefined) change = { ...change, waitSeconds: undefined };
  const turn = (asked.get(name) ?? 0) + 1;
  asked.set(name, turn);
  let next;
  try {
    const timeout = AbortSignal.timeout(READ_TIMEOUT_MS);
    const answer = await fetch(`${urlOf(name)}/v3/assistant`, {
      headers: { ...HEADERS, ...(change && { "Content-Type": "application/json" }) }, signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
      ...(change && { method: "POST", body: JSON.stringify(change) }),
    });
    const body = await answer.json();
    next = answer.ok ? { state: body } : { error: answer.status === 404 ? "its crook has no assistant yet; run crook self-upgrade there" : body.message, refused: answer.status === 400 };
  } catch {
    // Nothing says whether a change reached it.
    next = { error: "no answer, so it may still have the setting from before" };
  }
  if (asked.get(name) === turn) assistants.set(name, { state: assistants.get(name)?.state, ...next });
  return next;
}

// The machines whose assistant is being read. One that is slow to answer, or
// asleep, takes longer than the time between reads, and another would discard
// what comes of it.
const reading = new Set();

async function readAssistants() {
  if (changing) return;
  await Promise.all(machines.filter((m) => !reading.has(m.name)).map(async (m) => {
    reading.add(m.name);
    await askAssistant(m);
    reading.delete(m.name);
    drawAssistant();
  }));
}

// Changes on every machine what `change` has of the setting. A change still being
// made, as one a machine that sleeps holds up, gives way.
async function changeAssistants(change) {
  // Checked here too, since a crook that has no wait takes the rest of a change
  // that the others refuse.
  if (change.waitSeconds !== undefined && !(Number.isInteger(change.waitSeconds) && change.waitSeconds >= 0 && change.waitSeconds <= MAX_WAIT)) {
    assistantError = `A card can wait 0 to ${MAX_WAIT} whole seconds`;
    drawAssistant();
    return;
  }
  changing?.abort();
  const mine = changing = new AbortController();
  assistantError = null;
  drawAssistant();
  const answers = await Promise.all(machines.map(async (m) => {
    const answer = await askAssistant(m, change, mine.signal);
    drawAssistant();
    return answer;
  }));
  if (changing !== mine) return;
  changing = null;
  // What one refuses, all do, and what is filled in stays to be put right.
  assistantError = answers.find((a) => a.refused)?.error ?? null;
  const now = shownSetting();
  if (draft && now && sameWords(filled(now), now) && sameWait(filled(now), now)) draft = null;
  drawAssistant();
}

const fields = {
  // Off is at once, whatever else is filled in.
  on: el("input", { type: "checkbox", id: "assistant-on", disabled: true, onchange: (e) => changeAssistants(e.target.checked ? { on: true, ...filled(shownSetting()) } : { on: false }) }),
  instructions: el("textarea", { id: "assistant-instructions", rows: 5, disabled: true, placeholder: "Use your judgment on naming and tests. Leave product choices to me.", oninput: edited }),
  repos: el("textarea", { id: "assistant-repos", rows: 2, disabled: true, placeholder: "owner/name", autocapitalize: "off", spellcheck: false, oninput: edited }),
  wait: el("input", { type: "number", id: "assistant-wait", min: 0, max: MAX_WAIT, disabled: true, oninput: edited }),
  // Only the switch turns a machine's assistant on or off.
  save: button("Save", () => changeAssistants(filled(shownSetting())), { className: "primary", hidden: true }),
};

function edited() {
  // What is as it was follows the setting again.
  const was = textsOf(shownSetting());
  // A wait that is not edited follows what is set elsewhere meanwhile.
  draft = { instructions: fields.instructions.value, repos: fields.repos.value, wait: fields.wait.value === was.wait ? undefined : fields.wait.value };
  if (draft.instructions === was.instructions && draft.repos === was.repos && draft.wait === undefined) draft = null;
  drawAssistant();
}

const textsOf = (setting) => ({ instructions: setting.instructions, repos: setting.mergeRepos.join("\n"), wait: String(setting.waitSeconds ?? "") });

// The instructions, repos and wait as the page has them filled in, over those
// shown. An empty wait changes none.
const filled = (shown) => ({
  instructions: (draft?.instructions ?? shown.instructions).trim(), mergeRepos: draft ? reposIn(draft.repos) : shown.mergeRepos,
  waitSeconds: draft?.wait === undefined ? shown.waitSeconds : draft.wait === "" ? undefined : Number(draft.wait),
});

$("assistant-form").append(
  el("label", { className: "check" }, fields.on, "Answer my agents for me, on all my machines"),
  el("label", { htmlFor: "assistant-instructions" }, "What it may answer, and how"), fields.instructions,
  el("label", { htmlFor: "assistant-repos" }, "Repos where it may merge what an agent asks to merge, one on each line"), fields.repos,
  el("div", { id: "assistant-waits" }, el("label", { htmlFor: "assistant-wait" }, `Seconds a card may wait for it before you see it, up to ${MAX_WAIT}`), fields.wait),
  el("p", { className: "where" }, "It answers a card only where your words cover it, and leaves the rest to you. Agents are told that the answer is not yours. Each card, with what the agent said, goes to Claude under your login and counts as your usage, unless you named another program in crook's config."),
  fields.save, el("p", { className: "error", id: "assistant-error", role: "alert" }), el("ul", { id: "assistant-machines" }),
);

function drawAssistant() {
  const now = machines.map((m) => ({ name: m.name, ...assistants.get(m.name) }));
  const shown = shownSetting();
  for (const f of Object.values(fields)) f.disabled = !shown;
  if (shown) {
    if (!changing) fields.on.checked = anyOn(now);
    const texts = { ...textsOf(shown), ...JSON.parse(JSON.stringify(draft ?? {})) };
    for (const name of ["instructions", "repos", "wait"]) if (fields[name].value !== texts[name]) fields[name].value = texts[name];
    const words = filled(shown);
    fields.save.hidden = now.every((a) => !a.state || (sameWords(a.state.setting, words) && sameWait(a.state.setting, words)));
    $("assistant-waits").hidden = shown.waitSeconds === undefined;
    fields.save.disabled = Boolean(changing);
  }
  $("assistant-error").textContent = assistantError ?? "";
  redraw("assistant-machines", now.map((a) => [a.name, assistantLine(a, shown)]), () => now.map((a) => el("li", {}, `${machineLabel(a.name)}: ${assistantLine(a, shown)}`)));
  const acts = allActs(now.map((a) => [a.name, a]));
  $("acts-title").hidden = acts.length === 0;
  redraw("acts", acts, () => acts.map((a) => el("li", { className: a.did ? "" : "left" },
    el("p", { className: "where" }, `${a.about} · ${machineLabel(a.machine)} · ${timeText(a.atMs)}`),
    el("p", { className: "question" }, a.asked.join("\n")),
    el("p", {}, el("strong", {}, a.did ? a.did : "Left for you")),
    el("p", {}, a.why))));
}

// ---- Notifications

let worker = null, notify = { canWait: true, ...kept.get("notify", { on: false, quiet: matchMedia("(pointer: coarse)").matches }) };
let notifyError = null;
// The machines that have this page's subscription as it is, each with the crook
// it ran then; and those whose crook can't tell what can wait from the rest.
const registered = new Map(), registerErrors = new Map(), unfiltered = new Set();
let subscription = null;

const browserId = () => {
  if (!kept.get("browser")) kept.set("browser", [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, "0")).join(""));
  return kept.get("browser");
};

async function signingKey() {
  if (!kept.get("signingKey")) {
    const pair = await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, ["sign"]);
    kept.set("signingKey", await crypto.subtle.exportKey("jwk", pair.privateKey));
  }
  return kept.get("signingKey");
}

async function subscribe() {
  const jwk = await signingKey();
  const applicationServerKey = new Uint8Array([4, ...fromBase64url(jwk.x), ...fromBase64url(jwk.y)]);
  // One made for a key this page no longer has is of no use.
  const was = await worker.pushManager.getSubscription();
  if (was && String(new Uint8Array(was.options.applicationServerKey)) !== String(applicationServerKey)) await was.unsubscribe();
  subscription = await worker.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey });
}

// Has the browser's subscription ready while notifications are on. One that
// can't be had now is tried again when the page is next looked at.
async function resume() {
  if (!worker || !notify.on || subscription) return;
  notifyError = null;
  if (Notification.permission !== "granted") {
    notifyError = "notifications are no longer allowed; turn them on again";
    kept.set("notify", notify = { ...notify, on: false });
  } else {
    try { await subscribe(); } catch (error) { notifyError = error.message; }
  }
  drawSettings();
  for (const m of machines) if (reads.get(m.name)?.at) register(m);
}

async function setNotify(next) {
  notifyError = null;
  try {
    if (next.on && !notify.on) {
      if (await Notification.requestPermission() !== "granted") throw new Error("notifications are not allowed; allow them for Crook in this device's or browser's settings");
      await subscribe();
    }
    if (!next.on && notify.on) {
      await (await worker.pushManager.getSubscription())?.unsubscribe();
      subscription = null;
      registerErrors.clear();
      for (const m of machines) post(m, "/v3/web/unregister", { browser: browserId() }).catch(() => {});
    }
    kept.set("notify", notify = next);
    registered.clear();
    unfiltered.clear();
    await Promise.all(machines.map(register));
  } catch (error) {
    notifyError = error.message;
  }
  drawSettings();
}

async function post(machine, path, body) {
  const answer = await fetch(`${urlOf(machine.name)}${path}`, { method: "POST", headers: { ...HEADERS, "Content-Type": "application/json" }, body: JSON.stringify(body), signal: AbortSignal.timeout(READ_TIMEOUT_MS) });
  const reason = undoneReason(pressOutcome(answer.status, await answer.text()));
  if (reason !== null) throw Object.assign(new Error(reason), { status: answer.status });
}

// Gives a machine this page's subscription, once for each visit, and again when
// its crook is another one, which may take what the last did not.
async function register(machine) {
  const version = lists.get(machine.name)?.crookVersion ?? "", wanted = notify;
  if (!notify.on || !subscription || registered.get(machine.name) === version) return;
  registered.set(machine.name, version);
  const give = async (skipKinds) => post(machine, "/v3/web/register", registration(browserId(), subscription.toJSON(), await signingKey(), wanted.quiet, skipKinds));
  try {
    unfiltered.delete(machine.name);
    try {
      await give(wanted.canWait ? [] : CAN_WAIT);
    } catch (error) {
      if (wanted.canWait || error.status !== 400) throw error;
      // The operator may have chosen again meanwhile.
      if (notify !== wanted) return;
      await give([]);
      if (notify === wanted) unfiltered.add(machine.name);
    }
    registerErrors.delete(machine.name);
  } catch (error) {
    if (!notify.on) return;
    registered.delete(machine.name);
    registerErrors.set(machine.name, error.message);
  }
  drawSettings();
}

async function startNotifications() {
  if (!("serviceWorker" in navigator)) return;
  await navigator.serviceWorker.register("/sw.js");
  worker = await navigator.serviceWorker.ready;
  navigator.serviceWorker.onmessage = (e) => { tap(e.data.agent); render(); for (const m of machines) if (m.name in tapped) read(m, true); };
  await resume();
  drawSettings();
}

// Whoever looks at the cards has seen what its notifications say, once their
// machines answered.
async function tidyNotifications() {
  if (!worker || isHidden()) return;
  const looking = view.document.hasFocus() && tab === "inbox";
  for (const n of await worker.getNotifications()) if (looking ? seenSince(n.data, machines, reads) : settledSince(n.data, reads, cards)) n.close();
}

const notificationsFail = () => Boolean(notifyError) || registerErrors.size > 0;

// The browser's offer to install the page as an app, while it stands.
let install = null;
addEventListener("beforeinstallprompt", (e) => { e.preventDefault(); install = e; drawSettings(); });
addEventListener("appinstalled", () => { install = null; drawSettings(); });

// How to have the page in a window of its own, or nothing where it is in one,
// or where a phone has its own way to say so.
function drawInstall() {
  if (matchMedia("(display-mode: standalone)").matches || !(install || matchMedia("(pointer: fine)").matches)) return [];
  const offer = install;
  return [el("h1", {}, "A window of its own"), el("div", { className: "panel" },
    el("p", {}, "As an app, Crook has its own window, which you can put beside your terminal or editor. A narrow one looks as it does on a phone."),
    offer ? button("Install Crook", () => { offer.prompt(); install = null; drawSettings(); }, { className: "primary" })
      : el("p", { className: "where" }, "In Chrome or Edge, use Install in the address bar or the browser's menu. In Safari on a Mac, use File, then Add to Dock."))];
}

function drawPopOut() {
  if (!canPopOut || view !== window) return [];
  return [el("h1", {}, "Above your other windows"), el("div", { className: "panel" },
    el("p", {}, "Pop Crook out to a small window that stays above the others, for as long as this page is open."),
    button("Pop out", popOut, { className: "primary" }))];
}

function drawSettings() {
  render();
  $("settings").replaceChildren(el("h1", {}, "Notifications"), el("div", { className: "panel" }, drawNotifications()), ...drawPopOut(), ...drawInstall());
}

function drawNotifications() {
  const can = worker && "PushManager" in window && "Notification" in window;
  const apple = /iPhone|iPad/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  if (!can) {
    return [el("p", {}, apple
      ? "To be notified, add this page to your Home Screen: tap Share, then Add to Home Screen. Open Crook from there and come back here."
      : "This browser can't show notifications.")];
  }
  // The browser would ask in the tab the page came from, out of sight.
  if (view !== window && Notification.permission === "default") return [el("p", {}, "To turn on notifications, first close this window, which takes Crook back to its page.")];
  const check = (label, name) => el("label", { className: "check" }, el("input", {
    type: "checkbox", checked: notify[name], onchange: (e) => setNotify({ ...notify, [name]: e.target.checked }),
  }), label);
  return [
    check("Notify me when an agent needs me", "on"),
    check("Also when it can wait: finished, ready to merge, or at its usage limit", "canWait"),
    check("Quiet while I'm at a computer: wait until I've been away 5 minutes or locked it", "quiet"),
    ...[notifyError, ...[...registerErrors].map(([name, why]) => `${machineLabel(name)}: ${why}`)].filter(Boolean).map((t) => el("p", { className: "error", role: "alert" }, t)),
    ...[...unfiltered].map((name) => el("p", {}, `${machineLabel(name)}: notifies of everything until you run crook self-upgrade there`)),
  ];
}

$("machines").onclick = () => showTab("machines");

// ---- Start

document.addEventListener("visibilitychange", () => { if (document.hidden || view !== window) return; cameAt = Date.now(); readAll(); resume(); });
// Dragging the list moves it under the finger anyway, but a context that scrolls
// by itself does not move it.
const scrollsAlone = (e) => { const context = e.target.closest?.(".context"); return context && context.scrollHeight > context.clientHeight; };
const dragged = (e) => { if (!scrollsAlone(e)) closeSpaces(); };
let beats = [];

// Has the page follow the window it is in.
function follow() {
  wide = view.matchMedia("(min-width: 64rem)");
  wide.onchange = () => render();
  for (const drag of ["wheel", "touchmove"]) view.addEventListener(drag, dragged, { passive: true });
  const every = (ms, run) => view.setInterval(() => { if (!isHidden()) run(); }, ms);
  beats = [
    // A peer can come or go while the page is open.
    every(MACHINES_READ_MS, readMachines),
    every(READ_MS, () => { if (tab === "assistant") readAssistants(); }),
    // Snoozes and what presses said end by time.
    every(1000, update),
  ];
}

// ---- Popping out

const canPopOut = "documentPictureInPicture" in window;
const popped = $("popped"), parts = [...document.body.children].filter((e) => e !== popped);

// Takes the page to another window, with all that it shows and has filled in.
function moveTo(next) {
  const top = view.scrollY;
  for (const cancel of nextReads.values()) cancel();
  nextReads.clear();
  for (const once of [...passing]) once();
  for (const id of beats) view.clearInterval(id);
  wide.onchange = null;
  view = next;
  view.document.body.append(...parts);
  popped.hidden = view === window;
  $("pop-out").hidden = !canPopOut || view !== window;
  follow();
  drawSettings();
  view.scrollTo(0, top);
  readAll();
}

async function popOut() {
  const next = await documentPictureInPicture.requestWindow({ width: 400, height: 640 });
  // Copied rather than linked, so that it needs no answer from the machine.
  const style = new next.CSSStyleSheet();
  style.replaceSync([...document.styleSheets].flatMap((s) => [...s.cssRules]).map((r) => r.cssText).join("\n"));
  next.document.adoptedStyleSheets = [style];
  next.document.documentElement.lang = document.documentElement.lang;
  next.addEventListener("pagehide", () => { if (view === next) moveTo(window); }, { once: true });
  moveTo(next);
}

$("pop-out").append(icon("pop-out"));
$("pop-out").onclick = popOut;
$("pop-out").hidden = !canPopOut;
$("pop-in").onclick = () => view.close();

follow();
drawSettings();
startNotifications().catch((error) => { notifyError = error.message; drawSettings(); });
setTimeout(() => { overdue = true; render(); }, SAVED_CARDS_MS);
// The address keeps no tap, so that a reload is not taken for another one.
if (location.hash.length > 1) {
  tap(decodeURIComponent(location.hash.slice(1)));
  history.replaceState(null, "", "/");
}
render();
readAll();
