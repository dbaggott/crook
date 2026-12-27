// The inbox queue: one card for each agent that needs the operator, from
// `crook ls --json` on every machine with agents or cards. Navigate actions and
// Snooze run here; effect actions run `crook act` on the agent's machine.
// Docked by `crook setup` as a panel beside Files and Changes (props {part:
// "panel"}), with a second copy (props {part: "button"}) as the tab-row
// button that opens and closes it. The button copy fetches, posts the
// banners and sets the badge, and publishes what it fetched for the panel to
// draw; a copy with no part does both, as a block of its own.

import { View, div, image, svg } from "gpui-kit";
import { v_flex, h_flex, Popover, ScrollHandle, Textarea, TextareaState, TextView } from "gpui-base";
import { appHome, exec, readTextFile, run, panes, machines as herdrMachines, terminals, theme, setBadge, checking, home, window, props, layout, shared, setShared, settings, spaces } from "herdr";
import { aboveKey, actArgs, actionWeight, actOutcome, agentsKey, agentTitle, answerText, askKey, askPieces, awake, badgeText, bannerGroup, bannerMachines, bannerPlan, boxPlan, buttonBlock, canSend, CARD_GAP, cardLayout, cardsLeft, categoryColor, categoryOf, chooseOption, contextMarkdown, contextText, debugInfo, dismissSaid, dismissUnsent, fencedParts, filledIn, hasChoices, HOLD_MS, leftUnsent, linkedPiece, messageText, liveSettled, liveSnoozes, knownMachines, machineKey, machinesToAsk, messageColor, modVersion, moveFormer, navigation, needsAll, needsHold, newSpace, nextAsk, notifierFor, openAction, orderActions, outside, PANEL_ID, panelState, panelsWithInbox, parseBannerList, parseItemList, part, placeCards, placeLine, placeSlots, PRESS_HOLD_MS, PRESS_TIMEOUT_MS, plainMarkdown, pressEnded, pressStarted, pruneMarks, reactArgs, reactFailure, reactionsTo, requestKey, saidAt, sayDone, ScrollArea, sendLabel, sendOf, SETTLE_MS, shownFacts, settledBy, settledDue, setReaction, showCommand, showShellCommand, SNOOZE_LENGTHS, snoozeFor, STRIP_SHARE, subjectLine, subjectRef, tellArgs, textMarkdown, tickOf, toCards, toldOutcome, unavailableText, unaware, unsentHeadline, unsentOn, unsettled, versionReminder, viewPieces, withoutEnter, pickSuggestion, SUGGESTS } from "./inbox.js";

// For the facts the core reads from GitHub, which no terminal change announces.
const SLOW_REFRESH_MS = 60000;
// Herdr may stop rendering a window the operator is not looking at, which is
// when a banner matters, so the agents' change is also checked on a timer.
const AGENTS_CHECK_MS = 2000;
// How long `crook outside` may run, which ends by itself after a minute, and
// how long after a failure it is run again, as on a machine that is offline or
// whose crook is missing or older than it.
const OUTSIDE_TIMEOUT_MS = 90000;
const OUTSIDE_RETRY_MS = 60000;
// How long a copy button says it copied.
const COPIED_MS = 2000;
// How long a button let go too soon says to hold it.
const HINT_MS = 1500;
// How long the fill of a button let go takes to drain.
const HOLD_DRAIN_MS = 150;
// Between the blocks of a card.
const BLOCK_GAP = 14;
// How many lines a box grows to before it scrolls, as in the Android app.
const BOX_LINES = 8;
// Above a card's first block and beneath its last.
const CARD_PAD = 10;
// What a card's box adds to the height of its blocks: its padding and borders.
const CARD_BOX = 2 * CARD_PAD + 2;
// What the list and the strip draw above and beneath their blocks.
const LIST_PAD = { above: 0, beneath: 10 };
const STRIP_PAD = { above: 8, beneath: 8 };
// Herdr started from the Dock runs programs with the login shell's PATH, not
// an interactive shell's.
const NOT_STARTED_HINT = "If crook is not installed there, install it there with brew or the curl installer, as crook's README says.";
// The version `crook setup` stamped into the mod it wrote; a mod linked with
// --dev has none.
const STAMP_FILE = "mods/crook/version";
const HERDR_APP_MISSING = "Banners can't show their agent: herdr-app is not on the login-shell PATH.";
// What the running copy last fetched, for the drawing copies: { cards, failures,
// notices, asked, read, crook, reactions, machines, version }, or null before the
// first answer. By machineKey, asked is the refresh request that the machine's
// last fetch started after, read when its last good one began, crook the version
// of the crook that answered it, and reactions those its core takes. machines is { total,
// unavailable }: how many machines were asked and how many could not be read
// or not whole, and
// version is the stamp the pane prints.
const STATE_KEY = "crook.state";
// A drawing copy's request for a fetch, a number it counts up.
const REFRESH_KEY = "crook.refresh";
// The snoozes, as snoozeFor makes them. A drawing copy adds one, and the
// running copy takes out those that ended, so they end in every copy at once.
const SNOOZES_KEY = "crook.snoozes";

// The cards a press settled, as settledBy makes them, kept as the snoozes are.
const SETTLED_KEY = "crook.settled";

// The request each agent's card belongs to that the operator knows waits on
// them, by agentKey, as bannerPlan keeps it: the running copy adds what it
// alerts for, and the copy that takes a press or a snooze takes its agent out.
const AWARE_KEY = "crook.aware";

// The presses running on cards of a turn's asks, each { key, request }, which
// keep their request from alerting until they end.
const PRESSING_KEY = "crook.pressing";

// The operator's reactions that their cores kept, as setReaction has them.
const REACTED_KEY = "crook.reacted";

// The spaces the operator has been shown, as newSpace keeps them.
const SPACES_KEY = "crook.spaces";

// How long after a new space is shown its panel opens: Herdr's tab row first
// hides the panel of a space it has no choice for, and keeps what is shown
// after that as the space's choice.
const NEW_SPACE_MS = 100;

// How long keeping a reaction may take.
const REACT_TIMEOUT_MS = 20000;

const keptReactions = () => shared(REACTED_KEY) ?? {};
const snoozes = () => shared(SNOOZES_KEY) ?? [];
const settled = () => shared(SETTLED_KEY) ?? [];
const aware = () => shared(AWARE_KEY) ?? {};
const pressing = () => shared(PRESSING_KEY) ?? [];

// Window pixels as the lengths that elements take.
const unzoomed = (px) => px / settings().zoom;

// The cards to show and count.
const shown = (cards, read) => awake(unsettled(cards, settled(), read), snoozes());

// The pending action of a card whose Snooze was pressed.
const SNOOZE = { id: "snooze" };

// Text to select, shown as it was typed. It takes its size and color from the
// element around it.
const plainText = (id, text) => TextView.markdown(id, plainMarkdown(text)).selectable(true).raw_html(false);

// The block of a card's context, of its Send row and of its footer, and its info.
const contextKey = (card) => `${card.key}-said`;
const sendKey = (card) => `${card.key}-send-row`;
const footerKey = (card) => `${card.key}-footer`;
const infoKey = (card) => `${card.key}-info`;
// The block of the line of what a press said.
const saidKey = (entry) => `said-${entry.number}`;
// The block of a slot whose card left.
const emptyKey = (slot) => `${slot.key}-empty`;

// Whether a card's footer, as footer() gives it, has anything to show.
const footerShown = (footer) => footer.info || footer.messages.length > 0;

// A box to type in, starting with `value`. Enter adds a line, and Cmd+Enter, or
// Ctrl+Enter on Linux, calls onSend with the text as it was. onChange is
// called as it is typed in.
export class Box {
  constructor({ placeholder, value = "" }, onSend, onChange = () => {}) {
    this.state = TextareaState.new({ placeholder });
    this.state.set_auto_grow(1, BOX_LINES);
    this.set_value(value);
    this.state.on("change", (_e, cx) => { this.before = this.now; this.now = this.value(); onChange(cx); });
    this.state.on("submit", (e, cx) => {
      if (!e.secondary) return;
      const text = withoutEnter(this.before, this.value(), this.state.selected_range().end);
      if (text !== this.value()) this.set_value(text);
      onSend(cx);
    });
  }

  value() { return this.state.value(); }

  // The kit leaves the cursor at the start.
  set_value(text) {
    this.state.set_value(text);
    this.state.set_selected_range({ start: text.length, end: text.length });
    this.before = this.now = text;
  }

  focus() { this.state.focus(); }

  release() { this.state.release(); }
}

// Runs `crook` with args on card's machine, for its outcome.
async function crookOutcome(card, args) {
  try {
    return actOutcome(await exec("crook", args, { on: card.machine, timeout: PRESS_TIMEOUT_MS }));
  } catch (e) {
    return { result: "error", refetch: false, message: String(e?.message ?? e) };
  }
}

// Runs a press and then tells its agent what the press left untold, keeping the
// shared values in line. Its task belongs to no view, so that closing the panel
// does not leave the agent untold. Resolves once the press has ended, with its
// outcome and, when the agent is still to be told, `told`, that run's.
function runPress(cx, card, press) {
  const settle = (...entry) => setShared(SETTLED_KEY, [...settled().filter((s) => s.key !== card.key), ...entry]);
  if (card.request) setShared(PRESSING_KEY, [...pressing(), { key: card.key, request: card.request }]);
  return new Promise((resolve) => {
    cx.spawn(async () => {
      const outcome = await crookOutcome(card, actArgs(card.item.id, press));
      const told = outcome.untold ? crookOutcome(card, tellArgs(card.item.id, outcome.untold)) : null;
      // The card is off while its agent is told, and back if that is cut short.
      if (told) settle(settledBy(card, Date.now() + PRESS_TIMEOUT_MS));
      resolve({ outcome, told });
      const ended = told ? await told : outcome;
      if (card.request) setShared(PRESSING_KEY, pressing().filter((p) => p.key !== card.key));
      if (ended.result === "ok") settle(settledBy(card, Date.now()));
      else if (told) settle();
    }, { owner: null });
  });
}

// The reactions on their way to their cards' cores, in the order pressed, each
// { card, id, on, run }.
let reacting = [];

// The reactions to show: those kept, with those on their way.
const reacted = () => reacting.reduce((all, r) => setReaction(all, r.card, r.id, r.on), keptReactions());

// Has a card's core keep a reaction, and resolves with its reactFailure. One
// without an answer is sent again, which sets the same.
async function sendReaction(card, id, on, tries = 2) {
  let failure;
  try {
    failure = reactFailure(await exec("crook", reactArgs(card, id, on), { on: card.machine, timeout: REACT_TIMEOUT_MS }));
  } catch (e) {
    failure = { reason: String(e?.message ?? e), sure: false };
  }
  return failure === null || failure.sure || tries === 1 ? failure : sendReaction(card, id, on, tries - 1);
}

// Sets a reaction on a card, or takes it back, and resolves with its
// reactFailure. An agent's reactions go one after another, so that the last
// pressed is the last kept. As with a press, closing the panel does not stop it.
function runReaction(cx, card, id, on) {
  const before = reacting.findLast((r) => r.card.agentKey === card.agentKey)?.run;
  const reaction = { card, id, on };
  reaction.run = (async () => {
    await before;
    const failure = await sendReaction(card, id, on);
    if (failure === null) setShared(REACTED_KEY, setReaction(keptReactions(), card, id, on));
    reacting = reacting.filter((r) => r !== reaction);
    return failure;
  })();
  reacting = [...reacting, reaction];
  cx.spawn(() => reaction.run, { owner: null });
  return reaction.run;
}

export default class Inbox extends View {
  init(_props, cx) {
    this.part = part(props());
    this.runs = this.part !== "panel";
    this.draws = this.part !== "button";
    if (this.part === "button") {
      const panels = panelsWithInbox(shared("workspace.panels"));
      if (panels && !checking()) setShared("workspace.panels", panels);
    }
    if (this.draws) {
      // What the last press on a card is doing, by the card's key:
      // { action?, pressing?, settling? }. action is the id of the button
      // pressed; pressing is a press whose act has not returned; settling is the
      // refresh request made by a press that may have changed the list and left
      // the card, whose buttons stay disabled until a fetch started after it is
      // published. pruneMarks drops an entry once its card is gone and it is
      // idle.
      this.marks = new Map();
      // What the operator has not got through, as pressEnded and cardsLeft keep it.
      this.unsent = [];
      // What the presses that went through said, as sayDone and saidAt keep it.
      this.said = [];
      // The answer boxes' text states, by askKey, kept for as long as the ask
      // is in the list.
      this.boxes = new Map();
      // The labels of the options chosen for an ask, by askKey, kept as long as its box.
      this.choices = new Map();
      // The askKeys of the asks whose tick the operator took off, or answered
      // otherwise.
      this.unticked = new Set();
      // The keys of the cards whose info is open, and by requestKey, those whose
      // context is, so that it is open again when the agent repeats its asks.
      this.info = new Set();
      this.context = new Set();
      // The key of the card whose reactions are open, or null, and, by
      // requestKey, those not kept, each { agent, machine, reason }.
      this.choosing = null;
      this.unkept = new Map();
      // What was just copied, { key } of an ask's command or a piece of its text, or null.
      this.copied = null;
      // The button waiting on the operator: { card, ask?, action, input? }, a
      // picker's option that takes text, with its box, or the card's Snooze.
      this.pending = null;
      // The button being held down, { id, key, at, width, scrolled, drawn }:
      // its block's key, when and at which scroll offset the hold began, the
      // button's width, and whether the last render drew it enabled. Only a
      // drawn button hears its release.
      this.hold = null;
      // The button just let go too soon, { id }, which says to hold it, or null.
      this.hinted = null;
      // The card list and, beneath it, the strip of notices: their blocks, a
      // card's header, asks and Send row in the one and each notice in the
      // other, and when a button of each block last moved.
      this.movedAt = new Map();
      // The text of each ask, by its block's key, as last drawn.
      this.texts = new Map();
      // The list's and the pane's heights in window pixels, which a zoom leaves as they are.
      this.listSize = 0;
      this.paneSize = 0;
      const handle = () => (checking() ? null : ScrollHandle.new());
      this.list = new ScrollArea(handle(), LIST_PAD, () => ({ viewport: unzoomed(this.listSize), edge: 0 }));
      // Its bottom is fixed, so it starts higher the taller it is.
      this.strip = new ScrollArea(handle(), STRIP_PAD, (height) => {
        const viewport = Math.min(height, this.stripCap());
        return { viewport, edge: unzoomed(this.paneSize) - viewport };
      });
      // The slots of the list and of the strip, as placeSlots keeps them, when
      // the pointer last held them, and the height of each card drawn, by agentKey.
      this.slots = [];
      this.noticeSlots = [];
      this.heldAt = 0;
      this.cardHeights = new Map();
      if (!checking()) cx.timer.every(1000, (cx) => { if (!this.holding() && [...this.slots, ...this.noticeSlots].some((s) => s.least > 0)) cx.notify(); });
      if (!checking()) cx.timer.every(1000, (cx) => this.ageSaid(cx));
      // The published cards, and the published state the marks were last brought in line with.
      this.listed = [];
      this.synced = undefined;
    }
    if (this.runs) this.startRunning(cx);
  }

  startRunning(cx) {
    // Shared values persist; a state left by an earlier run is stale.
    if (!checking()) { setShared(STATE_KEY, null); setShared(SETTLED_KEY, []); setShared(PRESSING_KEY, []); }
    this.published = null;
    this.requested = shared(REFRESH_KEY) ?? 0;
    // Each machine's last good answer, kept while a fetch of it fails.
    this.answered = new Map();
    // The machines that gave a whole answer since. The cards that were waiting
    // when the inbox started may first show in that one.
    this.wholeOnce = new Set();
    // What is known of each machine's cards outside Herdr: { mark, listed,
    // running, retryAt }, mark being what `crook outside` last printed there,
    // and listed what it was when the last good fetch of the machine began.
    this.outside = new Map();
    this.cards = [];
    // The machines whose last good answer was whole.
    this.cardsFrom = new Set();
    this.failures = [];
    // Why each machine's last answer could not be read, or not whole.
    this.errors = new Map();
    this.asked = {};
    this.read = {};
    this.crook = {};
    this.reactions = {};
    // When the last refresh began.
    this.fetchedAt = 0;
    this.badge = undefined;
    // The snoozes and the settled cards that the badge and the banners last
    // went by, or null before the first fetch.
    this.away = null;
    this.seen = null;
    // The machines the last refresh asked, and those with an answer still to
    // come, each { again }: whether to ask it once more after.
    this.wanted = new Set();
    this.fetching = new Map();
    // Banners: the inbox's showing, read on the first fetch
    // and kept as they are posted and removed; the card keys accounted for;
    // the one queue every notifier run goes through, so a remove never
    // overtakes its post; and the line, if any, saying why banners fail.
    this.delivered = null;
    this.bannerSeen = new Set();
    this.notifierQueue = Promise.resolve();
    this.notifierError = null;
    this.notifier = notifierFor(process.platform, home());
    this.herdrApp = undefined;
    // The stamp, and what `crook version` last printed on this computer.
    this.stamp = undefined;
    this.crookHere = null;
    this.machines = { total: 0, unavailable: 0 };
    if (checking()) return;
    cx.spawn(async (cx) => {
      try { this.stamp = await readTextFile(`${appHome()}/${STAMP_FILE}`); } catch { this.stamp = null; }
      this.publish();
      cx.notify();
    });
    cx.timer.every(SLOW_REFRESH_MS, (cx) => this.refresh(cx));
    cx.timer.every(AGENTS_CHECK_MS, (cx) => { this.check(cx); this.follow(cx); this.checkAway(cx); });
  }

  // Fetches again when the agents changed, a drawing copy asked, or a settled
  // card waits for it.
  check(cx) {
    const key = agentsKey(terminals());
    const requested = shared(REFRESH_KEY) ?? 0;
    if (key === this.seen && requested === this.requested && !settledDue(settled(), this.fetchedAt, Date.now())) return;
    this.seen = key;
    this.requested = requested;
    this.refresh(cx);
  }

  // Waits, on each machine Herdr has, for its cards outside Herdr to change,
  // which nothing in Herdr tells, and fetches then. A machine that can't tell
  // is no failure to show: the cards it is known to have are fetched all the same.
  follow(cx) {
    for (const machine of new Set([null, ...knownMachines(herdrMachines(), terminals())])) {
      const at = this.outside.get(machine) ?? { mark: null, listed: null, running: false, retryAt: 0 };
      if (at.running || Date.now() < at.retryAt) continue;
      this.outside.set(machine, at);
      at.running = true;
      cx.spawn(async (cx) => {
        try {
          const r = await exec("crook", ["outside", ...(at.mark ? [at.mark] : [])], { on: machine, timeout: OUTSIDE_TIMEOUT_MS });
          const mark = r.stdout.trim();
          if (r.code !== 0 || !mark) throw new Error(r.stderr);
          at.mark = mark;
          if (mark !== at.listed) this.refresh(cx);
        } catch {
          Object.assign(at, { mark: null, retryAt: Date.now() + OUTSIDE_RETRY_MS });
        } finally {
          at.running = false;
        }
      });
    }
  }

  // Moves the snoozes and what the operator knows of to the cards' names.
  takeFormer() {
    const was = { snoozes: snoozes(), aware: aware() };
    const now = moveFormer(this.cards, was.snoozes, was.aware);
    if (JSON.stringify(now.snoozes) !== JSON.stringify(was.snoozes)) setShared(SNOOZES_KEY, now.snoozes);
    if (JSON.stringify(now.aware) !== JSON.stringify(was.aware)) setShared(AWARE_KEY, now.aware);
  }

  // Takes out the snoozes that are over, and the settled cards that the list
  // now decides about.
  endAway() {
    const keep = (key, all, live) => { if (live.length !== all.length) setShared(key, live); };
    keep(SNOOZES_KEY, snoozes(), liveSnoozes(snoozes(), this.cards, Date.now()));
    keep(SETTLED_KEY, settled(), liveSettled(settled(), this.read));
  }

  // Brings the badge and the banners in line when a card went away or came
  // back without a fetch.
  checkAway(cx) {
    if (this.away === null) return;
    this.endAway();
    if (JSON.stringify([snoozes(), settled(), pressing()]) !== this.away) this.announce(cx, new Set());
  }

  // Sets the badge and the banners to the cards shown.
  announce(cx, seeding) {
    this.away = JSON.stringify([snoozes(), settled(), pressing()]);
    const cards = shown(this.cards, this.read);
    const badge = badgeText(cards.length);
    if (badge !== this.badge) { this.badge = badge; setBadge(badge); }
    this.banners(cx, cards, seeding, window()?.active ?? false);
  }

  // Asks each machine that may have something new.
  refresh(cx) {
    if (checking()) return;
    this.fetchedAt = Date.now();
    const due = [...this.outside].filter(([, at]) => at.mark !== null && at.mark !== at.listed).map(([machine]) => machine);
    this.wanted = new Set(machinesToAsk(terminals(), this.answered, knownMachines(herdrMachines(), terminals()), bannerMachines(this.delivered ?? []), due));
    for (const machine of this.wanted) this.fetchFrom(cx, machine);
  }

  // Asks one machine for its cards and shows its answer, waiting for no other
  // machine. One still being asked is asked once more after.
  fetchFrom(cx, machine) {
    const running = this.fetching.get(machine);
    if (running) { running.again = true; return; }
    const call = { again: false };
    this.fetching.set(machine, call);
    const asked = shared(REFRESH_KEY) ?? 0, began = Date.now();
    const at = this.outside.get(machine), mark = at?.mark;
    cx.spawn(async (cx) => {
      try {
        // An upgrade under a running mod shows at the next list of this computer.
        const version = machine === null ? this.versionHere() : null;
        const { list, error } = await this.readCards(machine);
        if (version) this.crookHere = await version;
        const key = machineKey(machine);
        let first = false;
        if (list) {
          first = !this.answered.has(machine) || (!list.unread && !this.wholeOnce.has(machine));
          this.answered.set(machine, list.items);
          if (list.unread) this.cardsFrom.delete(machine);
          else { this.cardsFrom.add(machine); this.wholeOnce.add(machine); }
          if (mark) at.listed = mark;
          this.read[key] = began;
          this.crook[key] = list.crookVersion;
          this.reactions[key] = list.reactions;
        }
        const failure = error ?? list.unread;
        if (failure) this.errors.set(machine, failure);
        else this.errors.delete(machine);
        this.asked[key] = asked;
        this.showAnswers(cx, new Set(first ? [machine] : []));
      } finally {
        this.fetching.delete(machine);
        cx.notify();
        if (call.again) this.fetchFrom(cx, machine);
      }
    });
  }

  // What `crook ls` printed on a machine, { list }, or why it can't be read, { error }.
  async readCards(machine) {
    let r;
    try {
      r = await exec("crook", ["ls", "--json"], { on: machine });
    } catch (e) {
      return { error: `${e?.message ?? e}. ${NOT_STARTED_HINT}` };
    }
    try {
      if (r.code !== 0) throw new Error(r.stderr.trim() || `exited ${r.code}`);
      return { list: parseItemList(r.stdout) };
    } catch (e) {
      return { error: String(e?.message ?? e) };
    }
  }

  // Shows every machine's last good answer, those of `seeding` being its first.
  // A machine that fails keeps its cards, under its error, for as long as Herdr
  // has it.
  showAnswers(cx, seeding) {
    const known = knownMachines(herdrMachines(), terminals());
    // One that Herdr has again later starts anew.
    for (const kept of [this.answered, this.cardsFrom, this.wholeOnce, this.outside]) for (const m of kept.keys()) if (m !== null && !known.includes(m)) kept.delete(m);
    for (const m of this.errors.keys()) if (!this.wanted.has(m)) this.errors.delete(m);
    // In the order they arrived, which a pane opened later starts from.
    const answers = [...this.answered].map(([machine, items]) => ({ machine, items }));
    this.cards = placeCards(this.cards.map((card) => ({ key: card.agentKey, shown: card, least: 0 })), toCards(answers), null).map((s) => s.shown);
    this.failures = [...this.errors].map(([machine, error]) => ({ machine, error }));
    this.machines = { total: this.wanted.size, unavailable: this.errors.size };
    this.takeFormer();
    this.publish();
    this.endAway();
    this.announce(cx, seeding);
  }

  // Brings the inbox's banners in line with the cards shown, through the
  // notifier queue.
  banners(cx, cards, seeding, active) {
    const byKey = new Map(cards.map((c) => [c.key, c]));
    const seed = new Set(cards.filter((c) => seeding.has(c.machine)).map((c) => c.key));
    // As they are now: a machine that answers while this waits its turn has its
    // cards in a later one.
    const answered = new Set(this.cardsFrom), known = knownMachines(herdrMachines(), terminals());
    this.notifierQueue = this.notifierQueue.then(async () => {
      try {
        if (this.delivered === null) {
          const r = await this.runNotifier(this.notifier.list);
          if (r) this.delivered = parseBannerList(r.stdout);
        }
        const before = aware();
        const plan = bannerPlan({ delivered: this.delivered ?? new Set(), seen: this.bannerSeen, cards, aware: before, pressing: new Set(pressing().map((p) => p.request)), answered, known, seed, active });
        this.bannerSeen = plan.seen;
        if (JSON.stringify(plan.aware) !== JSON.stringify(before)) setShared(AWARE_KEY, plan.aware);
        for (const group of plan.remove) {
          if (await this.runNotifier(this.notifier.remove(group))) this.delivered.delete(group);
        }
        for (const key of plan.post) {
          const card = byKey.get(key);
          if (await this.runNotifier(this.notifier.post(card, await this.clickCommand(card)))) this.delivered?.add(bannerGroup(key));
        }
      } catch (e) {
        this.notifierError = String(e?.message ?? e);
      }
    });
    const queued = this.notifierQueue;
    cx.spawn(async (cx) => { await queued; this.publish(); cx.notify(); });
  }

  // Shares the last fetch and why banners fail, when either changed; setting
  // it re-renders every copy.
  publish() {
    const notices = [versionReminder(this.stamp, this.crookHere), this.notifierError, this.herdrApp === null ? HERDR_APP_MISSING : null].filter(Boolean);
    const state = {
      cards: this.cards,
      failures: this.failures,
      notices,
      asked: { ...this.asked },
      read: { ...this.read },
      crook: { ...this.crook },
      reactions: { ...this.reactions },
      machines: this.machines,
      version: this.stamp === undefined ? null : modVersion(this.stamp),
    };
    const json = JSON.stringify(state);
    if (json === this.published) return;
    this.published = json;
    setShared(STATE_KEY, state);
  }

  // What `crook version` prints on this computer, or null when it printed
  // nothing it could be compared by.
  async versionHere() {
    try {
      const r = await exec("crook", ["version"]);
      return r.code === 0 ? r.stdout : null;
    } catch {
      return null;
    }
  }

  // Runs the notifier, keeping the inbox's line about why banners fail
  // current. Its result when it succeeded, and otherwise null.
  async runNotifier(args) {
    let r;
    try {
      r = await exec(this.notifier.command, args);
    } catch {
      this.notifierError = this.notifier.missing;
      return null;
    }
    this.notifierError = this.notifier.failure(r);
    return this.notifierError === null ? r : null;
  }

  // The shell command a click on a card's banner runs to show its agent,
  // decided when the banner is posted; null when herdr-app can't be found,
  // which is looked up again for the next banner.
  async clickCommand(card) {
    if (!this.herdrApp) {
      try {
        const r = await exec("/bin/sh", ["-c", "command -v herdr-app"]);
        this.herdrApp = r.code === 0 ? r.stdout.trim() : null;
      } catch {
        this.herdrApp = null;
      }
    }
    const jump = card.item.actions.find((a) => a.kind === "navigate" && a.target.terminal);
    if (!this.herdrApp || !jump) return null;
    const { terminal } = navigation(card.machine, jump);
    return showShellCommand(this.herdrApp, showCommand(terminal, panes()), terminal);
  }

  // Presses a button of a card, or of its ask `ask`.
  press(cx, card, ask, action) {
    if (action.kind === "navigate") {
      const to = navigation(card.machine, action);
      if (to.terminal) run(showCommand(to.terminal, panes()), { terminal: to.terminal });
      else cx.open_url(to.url);
      return;
    }
    if (action.input !== "text") { this.act(cx, card, { ask: ask?.key, action }); return; }
    this.cancel();
    this.openInput(cx, card, ask, action);
    this.pending.input.focus();
  }

  // Opens the box of a button that takes text, with what is unsent for it.
  openInput(cx, card, ask, action) {
    const value = unsentOn(this.unsent, card, ask?.key).find((e) => e.action === action.id)?.text ?? "";
    const input = new Box({ placeholder: action.label, value }, (cx) => this.submitText(cx));
    this.pending = { card, ask, action, input };
    cx.notify();
  }

  snooze(cx, card, length) {
    this.cancel();
    setShared(AWARE_KEY, unaware(aware(), card));
    setShared(SNOOZES_KEY, [...snoozes().filter((s) => s.agentKey !== card.agentKey), snoozeFor(card, Date.now() + SNOOZE_LENGTHS[length])]);
    cx.notify();
  }

  // Makes and frees answer boxes. Text state can't be made while rendering, so
  // render leaves it to this.
  keepBoxes(cx) {
    const { make, free } = boxPlan(this.boxes, this.listed);
    for (const key of free) { this.boxes.get(key).release(); this.boxes.delete(key); this.choices.delete(key); this.unticked.delete(key); }
    for (const { key, card, ask } of make) {
      const box = new Box({ placeholder: hasChoices(card, ask) ? "Another answer" : "Answer" }, (cx) => this.sendFrom(cx, card.key, ask.key), (cx) => this.typed(cx, key, ask));
      this.boxes.set(key, box);
    }
    cx.notify();
  }

  // Has what an ask's box holds, if anything, take the place of its tick, and
  // of a choice where the ask takes one answer.
  typed(cx, key, ask) {
    if (this.boxes.get(key)?.value().trim()) {
      this.unticked.add(key);
      if (!ask.multiSelect) this.choices.delete(key);
    }
    cx.notify();
  }

  // Fills an ask's box with what the operator's assistant suggests, to edit or
  // to send, or empties it of that.
  suggest(cx, card, ask, reply) {
    const key = askKey(card, ask), box = this.boxes.get(key);
    if (!box) return;
    box.set_value(pickSuggestion(box.value(), reply));
    this.typed(cx, key, ask);
  }

  // What is filled in on a card, by filledIn.
  given(card) {
    const texts = new Map([...this.boxes].map(([key, box]) => [key, box.value()]));
    return filledIn(card, this.choices, texts, this.unticked);
  }

  // Whether the action of an ask that Send carries out is ticked.
  ticked(card, ask) {
    return this.given(card).some((a) => a.ask === ask.key && a.tick !== undefined);
  }

  // Takes the tick of an ask off, or puts it back instead of what is filled in
  // for the ask.
  toggleTick(cx, card, ask) {
    const key = askKey(card, ask);
    if (this.ticked(card, ask)) {
      this.unticked.add(key);
    } else {
      this.unticked.delete(key);
      this.choices.delete(key);
      this.boxes.get(key)?.set_value("");
    }
    cx.notify();
  }

  // Chooses an option of an ask, or takes the choice back, instead of what is
  // typed for it where the ask takes one answer.
  choose(cx, card, ask, option) {
    const key = askKey(card, ask);
    const chosen = chooseOption(ask, this.choices.get(key) ?? [], option);
    this.choices.set(key, chosen);
    this.unticked.add(key);
    if (chosen.length > 0 && !ask.multiSelect) this.boxes.get(key)?.set_value("");
    cx.notify();
  }

  // The key that sends, in an answer box: to the next one without an answer, or
  // Send, but a merge takes a press of the button that says so.
  sendFrom(cx, cardKey, from) {
    const card = this.listed.find((c) => c.key === cardKey);
    if (!card) return;
    const given = this.given(card);
    const next = nextAsk(card, given, from);
    if (next) this.boxes.get(askKey(card, next))?.focus();
    else if (!given.some((a) => a.tick !== undefined)) this.send(cx, card);
  }

  // Carries out what is ticked on a card and sends the answers given on it, and keeps them until they have reached
  // the agent.
  send(cx, card) {
    if (this.busy(card)) return;
    const answers = this.given(card);
    if (!canSend(card, answers)) { this.boxes.get(askKey(card, nextAsk(card, answers)))?.focus(); return; }
    this.act(cx, card, { action: sendOf(card), answers });
  }

  // Notes that the buttons of these blocks moved.
  moved(keys) {
    const now = Date.now();
    for (const key of keys) this.movedAt.set(key, now);
  }

  // The blocks render is about to draw in the list and in the strip.
  setBlocks(cards, notices) {
    this.moved([...this.list.draw(cards), ...this.strip.draw(notices)]);
    const drawn = new Set([...cards, ...notices].map((b) => b.key));
    for (const key of this.movedAt.keys()) if (!drawn.has(key)) this.movedAt.delete(key);
    for (const [id, { key }] of this.texts) if (!drawn.has(key)) this.texts.delete(id);
  }

  stripCap() {
    return Math.floor(unzoomed(this.paneSize) * STRIP_SHARE);
  }

  // Whether the operator can see the list: Herdr is active and the panel open.
  watched() {
    return (window()?.active ?? false) && (this.part !== "panel" || panelState(layout()).open);
  }

  // Takes out what a press said once the operator had it in view long enough.
  ageSaid(cx) {
    if (!this.said.length) return;
    const watched = this.watched();
    const said = saidAt(this.said, (e) => watched && this.strip.shows(saidKey(e)), Date.now());
    const changed = said.length !== this.said.length;
    this.said = said;
    if (changed) cx.notify();
  }

  holding() {
    return this.choosing !== null || Date.now() - this.heldAt < HOLD_MS;
  }

  // Calls `keep` with an element's height, at first and when it changes, in
  // the pixels the gaps and the scroll area's place are in.
  onHeight(el, keep) {
    return el.on_size_change((size) => keep(unzoomed(size.height)));
  }

  // Keeps the height of a block of `area`, or of its part above the buttons, current.
  measured(el, key, area = this.list) {
    return this.onHeight(el, (height) => this.moved(area.keepHeight(key, height)));
  }

  // A click handler that ignores a press just after a button of its block
  // moved, which may have been meant for what was there before.
  ifStill(key, handler) {
    return (e, cx) => {
      this.heldAt = Date.now();
      if (Date.now() - (this.movedAt.get(key) ?? 0) < SETTLE_MS) { cx.stop_propagation(); return; }
      handler(e, cx);
    };
  }

  submitText(cx) {
    const { card, ask, action, input } = this.pending;
    const text = input.value();
    if (!text.trim()) return;
    this.cancel();
    this.act(cx, card, { ask: ask?.key, action, text });
  }

  cancel() {
    this.pending?.input?.release();
    this.pending = null;
  }

  mark(key) {
    if (!this.marks.has(key)) this.marks.set(key, {});
    return this.marks.get(key);
  }

  act(cx, card, press) {
    this.choosing = null;
    this.marks.set(card.key, { action: press.action.id, pressing: true });
    this.unsent = pressStarted(this.unsent, card, press);
    // At the touch, whatever comes of the press.
    setShared(AWARE_KEY, unaware(aware(), card));
    const pressed = runPress(cx, card, press);
    cx.notify();
    cx.spawn(async (cx) => {
      const { outcome: done, told } = await pressed;
      if (done.result === "ok") this.said = sayDone(this.said, card, done.message);
      cx.notify();
      const outcome = told ? toldOutcome(done, await told) : done;
      if (outcome.result === "ok") {
        this.marks.delete(card.key);
        this.empty(card, press.answers ?? []);
        cx.notify();
        return;
      }
      const m = this.mark(card.key);
      delete m.pressing;
      this.unsent = pressEnded(this.unsent, card, press, outcome, this.listed);
      if (outcome.refetch) {
        m.settling = (shared(REFRESH_KEY) ?? 0) + 1;
        setShared(REFRESH_KEY, m.settling);
      }
      // A text that did nothing goes back in its box, for the next attempt,
      // without taking the keyboard from wherever the operator now types.
      const listed = this.listed.find((c) => c.key === card.key);
      const ask = listed?.item.asks.find((a) => a.key === press.ask);
      if (press.action.input === "text" && this.pending === null && ask) {
        this.openInput(cx, listed, ask, press.action);
      }
      cx.notify();
    });
  }

  // Takes the answers that were sent off a card, since the same prompt asked
  // again is the same card.
  empty(card, answers) {
    for (const { ask, text, options } of answers) {
      const key = askKey(card, { key: ask }), box = this.boxes.get(key);
      if (options !== undefined && String(this.choices.get(key)) === String(options)) this.choices.delete(key);
      if (text !== undefined && box?.value() === text) box.set_value("");
    }
  }

  // A primary button is solid, a quiet one bare until
  // hovered, a plain one a tint, so it stands out from the card that holds it.
  // A label wider than the row, such as a long picker option, wraps within it.
  // `description` is a line of its own beneath the label.
  button(id, label, onClick, disabled, weight = "plain", description = undefined) {
    const t = theme();
    const primary = weight === "primary" && !disabled;
    const plain = weight === "plain" || (weight === "primary" && disabled);
    return h_flex().id(id).min_h(24).py(3).px(9).max_w_full().min_w_0().items_center().rounded(6).text_size(11.5)
      .when(plain, (el) => el.border_1().border_color(t.input).bg(t.hover))
      .when(primary, (el) => el.bg(t.solid).font_medium())
      .text_color(disabled ? t.dim : primary ? t.solid_foreground : weight === "quiet" ? t.muted : t.foreground)
      .when(!disabled, (el) => el.cursor_pointer()
        .hover((s) => primary ? s.opacity(0.85) : s.bg(t.selected).text_color(t.foreground)).on_click(onClick))
      .child(description === undefined ? div().min_w_0().child(label)
        : v_flex().min_w_0().child(div().child(label)).child(div().text_size(11).text_color(disabled ? t.dim : t.muted).child(description)));
  }

  // A Send, which Tab reaches from the boxes, and Enter or Space then presses.
  // With focus its edge becomes a ring with a gap inside it, since the accent
  // hardly shows against a solid button. The ring lies within the button, so
  // that only what looks like the button takes a press.
  sendButton(id, label, onClick, disabled) {
    if (disabled) return this.button(id, label, onClick, true, "primary");
    const t = theme();
    const face = h_flex().min_w_0().min_h(18).px(7).py(1).items_center().rounded(4).bg(t.solid).child(div().min_w_0().child(label));
    return this.button(id, face, onClick, false, "primary").p(1).border_2().border_color(t.solid)
      .tab_index(0).focus((s) => s.border_color(t.accent).bg(t.popover));
  }

  // A button of the block `key` that runs `onHeld` once held for
  // PRESS_HOLD_MS, filling up meanwhile. Sliding off it, or its moving, lets
  // go of it. `about` is its tooltip.
  holdButton(id, key, label, about, onHeld, disabled) {
    const t = theme();
    const held = !disabled && this.hold?.id === id;
    if (held) this.hold.drawn = true;
    const hinted = this.hinted?.id === id;
    // The label keeps its place under the hint, so the button keeps its width.
    return this.button(id, div().relative().opacity(hinted ? 0 : 1).child(label), () => {}, disabled)
      .relative().overflow_hidden().tooltip(about)
      .when(!disabled, (el) => el
        .on_mouse_down("left", this.ifStill(key, (e, cx) => { cx.stop_propagation(); this.startHold(cx, id, key, e, onHeld); }))
        .on_window_mouse_move((e, cx) => { if (this.hold?.id === id && outside(e)) this.endHold(cx); })
        .on_window_mouse_up("left", (_e, cx) => { if (this.hold?.id === id) { this.endHold(cx); this.hint(cx, id); } }))
      .child(div().id(`${id}-fill`).absolute().left_0().top_0().bottom_0().rounded(5).bg(t.blocked).opacity(0.45)
        .w(held ? this.hold.width : 0)
        .transition("width", { duration: held ? PRESS_HOLD_MS : HOLD_DRAIN_MS, easing: "linear" }))
      .when(hinted, (el) => el.child(div().absolute().inset_0().flex().items_center().justify_center().child("Hold to close")));
  }

  startHold(cx, id, key, event, onHeld) {
    // The fill lies inside the button's border.
    const width = Math.max(0, (event.bounds?.width ?? 0) / settings().zoom - 2);
    const hold = { id, key, at: Date.now(), width, scrolled: this.list.view().offset, drawn: true };
    this.hold = hold;
    this.hinted = null;
    cx.timer.after(PRESS_HOLD_MS, (cx) => {
      if (this.hold !== hold) return;
      this.endHold(cx);
      if (hold.drawn && this.watched() && (this.movedAt.get(key) ?? 0) < hold.at && this.list.view().offset === hold.scrolled) onHeld(cx);
    });
    cx.notify();
  }

  endHold(cx) {
    this.hold = null;
    cx.notify();
  }

  // Lets go of a button the last render left out, before the next one draws.
  keepHold() {
    if (this.hold?.drawn) this.hold.drawn = false;
    else this.hold = null;
  }

  // Has the button say for a moment that it is to be held.
  hint(cx, id) {
    const hinted = { id };
    this.hinted = hinted;
    cx.timer.after(HINT_MS, (cx) => { if (this.hinted === hinted) { this.hinted = null; cx.notify(); } });
  }

  // Whether a card's buttons wait on a press of one of them.
  busy(card) {
    const m = this.marks.get(card.key);
    return Boolean(m?.pressing) || m?.settling !== undefined;
  }

  // The buttons of a card's header or of one of its asks, primary first.
  // `key` is their block's.
  buttons(key, card, ask, actions) {
    return h_flex().gap(6).flex_wrap().items_center()
      .children(orderActions(actions).map((a) => this.button(`${key}-${a.id}`, a.label,
        this.ifStill(key, (_e, cx) => { cx.stop_propagation(); this.press(cx, card, ask, a); }), this.busy(card), actionWeight(a), a.description)));
  }

  // Copies `text`, and has what `key` names say so for a moment.
  copy(cx, key, text) {
    cx.write_to_clipboard(text);
    const copy = { key };
    this.copied = copy;
    cx.timer.after(COPIED_MS, (cx) => { if (this.copied === copy) { this.copied = null; cx.notify(); } });
    cx.notify();
  }

  // Notes that `id`, in the block `key`, shows `text`. Another text has other
  // things to press in its place.
  showing(id, key, text) {
    if ((this.texts.get(id)?.text ?? text) !== text) this.moved([key]);
    this.texts.set(id, { key, text });
  }

  // Text of an agent to select, in which a press on the sign after what was in
  // backticks copies it, and one on a web link opens it. `markdown` makes the
  // view's text of `pieces`, given the piece that was just copied. `key` is the
  // block it is in.
  pressText(id, key, pieces, markdown) {
    this.showing(id, key, pieces.map((p) => p.text).join(""));
    const copied = pieces.findIndex((_, i) => this.copied?.key === `${id}-${i}`);
    return TextView.markdown(id, markdown(pieces, copied)).selectable(true).raw_html(false)
      .on_link_click(this.ifStill(key, (url, cx) => {
        const at = linkedPiece(url), piece = pieces[at];
        if (piece?.press === "copy") this.copy(cx, `${id}-${at}`, piece.copies ?? piece.text);
        else if (piece?.press === "open") cx.open_url(piece.text);
        else if (/^https?:\/\//i.test(url)) cx.open_url(url);
      }));
  }

  // Code to select, in the box the text view gives it, with its copy button
  // beside it. `key` is the block it is in.
  codeBlock(id, key, code) {
    this.showing(id, key, code);
    return h_flex().gap(4).items_start().text_size(11.5)
      .child(div().flex_1().min_w_0().child(TextView.markdown(`${id}-code`, textMarkdown(code)).selectable(true)))
      .child(this.copyButton(id, key, code));
  }

  // Copies a code block, and shows a check in place of the icon for a moment.
  copyButton(id, key, code) {
    const t = theme();
    const copied = this.copied?.key === id;
    const label = copied ? "Copied" : "Copy";
    return div().id(`${id}-copy`).size(20).flex_none().flex().items_center().justify_center().rounded(5)
      .accessibility_label(label).tooltip(label).text_color(copied ? t.done : t.foreground).cursor_pointer()
      .hover((s) => s.bg(t.selected))
      .on_click(this.ifStill(key, (_e, cx) => {
        cx.stop_propagation();
        this.copy(cx, id, code);
      }))
      .child(svg(`mods/crook/${copied ? "copied" : "copy"}.svg`).size(14));
  }

  // Sets a reaction on a card or takes it back. The card and its buttons stay
  // as they are.
  react(cx, card, { id, label }) {
    const key = requestKey(card);
    const on = !reactionsTo(reacted(), card).includes(id);
    this.unkept.delete(key);
    const run = runReaction(cx, card, id, on);
    cx.notify();
    cx.spawn(async (cx) => {
      const failed = await run;
      if (failed !== null) this.unkept.set(key, { agent: agentTitle(card.item.agent), machine: card.machine, reason: `Your reaction "${label}" ${failed.sure ? "was not" : "may not have been"} ${on ? "kept" : "taken back"}: ${failed.reason}` });
      cx.notify();
    });
  }

  // A card's React, lit while the card has a reaction, and its choices, in a
  // layer over the list, so that opening them moves nothing.
  reactButton(card, choices) {
    const t = theme();
    const id = `${card.key}-react`;
    const set = reactionsTo(reacted(), card);
    const row = (r) => {
      const on = set.includes(r.id);
      return h_flex().id(`${id}-${r.id}`).gap(8).px(8).py(5).items_center().rounded(6).text_size(12).text_color(t.foreground)
        .accessibility_label(r.label).cursor_pointer().hover((s) => s.bg(t.selected))
        .on_click(this.ifStill(card.key, (_e, cx) => { cx.stop_propagation(); this.react(cx, card, r); }))
        .child(div().size(12).flex_none().rounded(3).border_1().border_color(on ? t.accent : t.muted).when(on, (el) => el.bg(t.accent)))
        .child(r.label);
    };
    return Popover.new(id).anchor("top_right").open(this.choosing === card.key)
      .on_open_change((open, cx) => {
        this.heldAt = Date.now();
        if (open && Date.now() - (this.movedAt.get(card.key) ?? 0) < SETTLE_MS) return;
        this.choosing = open ? card.key : null;
        cx.notify();
      })
      .trigger(div().id(`${id}-icon`).size(20).flex().items_center().justify_center().rounded(5)
        .accessibility_label("React").tooltip("React: only crook sees it").text_color(set.length > 0 ? t.accent : t.muted).cursor_pointer()
        .hover((s) => s.bg(t.selected))
        .child(svg("mods/crook/react.svg").size(14)))
      .content(v_flex().p(4).gap(1).rounded(8).border_1().border_color(t.input).bg(t.popover).shadow_md().children(choices.map(row)));
  }

  // The card's corner row, its layout's `entries`, each icon named by a
  // tooltip: React; its info, quieter than the rest, which shows what crook read of
  // the agent; Jump; a link, as a text button; Snooze; and Dismiss.
  corner(card, entries, reactions) {
    const t = theme();
    const icon = (id, label, busy, onClick, glyph = id, color = t.foreground) => div().id(`${card.key}-${id}`).size(20).flex().items_center().justify_center().rounded(5)
      .accessibility_label(label).tooltip(label).text_color(busy ? t.dim : color)
      .when(!busy, (el) => el.cursor_pointer().hover((s) => s.bg(t.selected).text_color(t.foreground))
        .on_click(this.ifStill(card.key, (_e, cx) => { cx.stop_propagation(); onClick(cx); })))
      .child(svg(`mods/crook/${glyph}.svg`).size(14));
    const open = this.info.has(card.key);
    const entry = (id) => {
      if (id === "react") return this.reactButton(card, reactions);
      if (id === "context") {
        const key = requestKey(card), reading = this.reading(card);
        return icon("context", reading ? "Hide the context" : card.item.context ? "Context: what the agent said" : "Context: nothing to read", false, (cx) => {
          if (reading) this.context.delete(key); else this.context.add(key);
          cx.notify();
        }, card.item.context ? "context" : "context-empty", reading ? t.accent : card.item.context ? t.foreground : t.muted);
      }
      if (id === "info") {
        return icon("info", open ? "Hide what crook read" : "What crook read", false, (cx) => {
          if (open) this.info.delete(card.key); else this.info.add(card.key);
          cx.notify();
        }, "info", open ? t.foreground : t.muted);
      }
      if (id === "snooze") return icon("snooze", "Snooze", false, (cx) => { this.cancel(); this.pending = { card, action: SNOOZE }; cx.notify(); });
      const a = card.item.actions.find((b) => b.id === id);
      const press = (cx) => this.press(cx, card, undefined, a);
      if (a.target?.url) {
        return div().flex_none().mx(4).child(this.button(`${card.key}-${a.id}`, a.label,
          this.ifStill(card.key, (_e, cx) => { cx.stop_propagation(); press(cx); }), this.busy(card), actionWeight(a)));
      }
      return icon(a.id, a.label, this.busy(card), press, a.target ? "jump" : a.id);
    };
    return h_flex().flex_none().items_center().children(entries.filter((id) => id !== "react" || reactions.length > 0).map(entry));
  }

  // What the pending button of a card's header, or of one of its asks, waits
  // for, or null.
  pendingRow(key, card, ask) {
    const t = theme();
    const p = this.pending;
    if (p?.card.key !== card.key || p.ask?.key !== ask?.key) return null;
    const close = this.button(`${key}-cancel`, "Cancel", this.ifStill(key, (_e, cx) => { this.cancel(); cx.notify(); }), false, "quiet");
    if (p.action === SNOOZE) {
      return h_flex().gap(6).flex_wrap().items_center()
        .child(div().text_size(11.5).text_color(t.muted).child("Snooze for"))
        .children(Object.keys(SNOOZE_LENGTHS).map((d) => this.button(`${key}-for-${d}`, d, this.ifStill(key, (_e, cx) => this.snooze(cx, card, d)))))
        .child(close);
    }
    return h_flex().gap(6).items_center()
      .child(this.box(p.input))
      .child(this.sendButton(`${key}-send`, "Send", this.ifStill(key, (_e, cx) => this.submitText(cx)), false))
      .child(close);
  }

  box(input) {
    const t = theme();
    return Textarea.new(input.state).flex_1().min_h(26).px(8).py(2).rounded(6).border_1().border_color(t.input).bg(t.background).text_size(12).text_color(t.foreground);
  }

  // Whether what the agent said is open on a card.
  reading(card) {
    return this.context.has(requestKey(card));
  }

  // What a card's footer shows: what crook read, when it is open, and why the
  // last presses on the card did nothing.
  footer(card, layout) {
    return {
      info: layout.footer.includes("info") && this.info.has(card.key),
      messages: this.unsent.filter((e) => e.on === card.key && e.reason !== null).map((e) => messageText(layout, e.ask, e.reason)),
    };
  }

  // A line about a card that has left the list: the agent and where it ran,
  // `parts` beneath them, and Dismiss, which `dismiss` runs.
  leftLine(entry, key, color, parts, dismiss) {
    const t = theme();
    return h_flex().gap(8).items_start().px(10).py(8).rounded(8).border_1().border_color(color).bg(t.popover)
      .child(v_flex().flex_1().min_w_0().gap(6)
        .child(div().text_size(12.5).font_semibold().text_color(t.foreground).child(`${entry.agent} · ${entry.machine ?? "this computer"}`))
        .children(parts))
      .child(div().id(`${key}-dismiss`).size(20).flex_none().flex().items_center().justify_center().rounded(5)
        .accessibility_label("Dismiss").tooltip("Dismiss").text_color(t.muted).cursor_pointer()
        .hover((s) => s.bg(t.selected).text_color(t.foreground))
        .on_click(this.ifStill(key, (_e, cx) => { cx.stop_propagation(); dismiss(); cx.notify(); }))
        .child(svg("mods/crook/dismiss.svg").size(14)));
  }

  // The line of what a press that went through said.
  saidLine(entry, key) {
    const color = messageColor(theme(), "ok");
    return this.leftLine(entry, key, color, [v_flex().text_size(11.5).text_color(color).children(entry.text.split("\n").map((text) => div().child(text)))],
      () => { this.said = dismissSaid(this.said, entry.number); });
  }

  // The line of what was not sent: the button and why, and what was filled in,
  // selectable to copy.
  unsentLine(entry, key) {
    const t = theme();
    const selectable = (id, text) => div().text_size(12).text_color(t.foreground).child(TextView.markdown(`${key}-${id}`, textMarkdown(text)).selectable(true));
    return this.leftLine(entry, key, t.blocked, [
      div().text_size(11.5).text_color(t.blocked).child(unsentHeadline(entry)),
      ...(entry.text !== null ? [selectable("text", entry.text)] : []),
      ...entry.answers.map((a, i) => v_flex().gap(2)
        .child(div().text_size(11.5).text_color(t.muted).child(a.question))
        .child(selectable(`answer-${i}`, answerText(a)))),
    ], () => { this.unsent = dismissUnsent(this.unsent, entry.number); });
  }

  // One of a card's asks, its parts as its `layout` has them: its number, when
  // it has one, beside its subject and its text; then the rest, the box for a
  // button's text after its buttons. The part above the buttons is measured,
  // so a press just after it changed height is ignored.
  ask(card, ask, layout) {
    const t = theme();
    const key = askKey(card, ask);
    const title = ask.subject?.facts?.find((f) => f.name === "title");
    // The subject's reference is its Open: a click opens it in the browser.
    const open = openAction(ask.actions);
    const ref = () => h_flex().id(`${key}-open`).gap(4).items_center().min_w_0().text_size(11).text_color(t.dim)
      .child(div().min_w_0().truncate().child(subjectLine(ask.subject)))
      .when(Boolean(open), (el) => el.flex_none().max_w_full().cursor_pointer().tooltip("Open in the browser")
        .hover((s) => s.text_color(t.accent))
        .on_click(this.ifStill(key, (_e, cx) => { cx.stop_propagation(); this.press(cx, card, ask, open); }))
        .child(svg("mods/crook/open.svg").size(11).flex_none()));
    const box = this.boxes.get(key);
    const draw = {
      subject: () => (title ? v_flex().gap(2).child(div().text_size(13).font_semibold().text_color(t.foreground).child(plainText(`${key}-title`, title.value))).child(ref()) : ref()),
      text: () => div().child(this.pressText(`${key}-text`, key, askPieces(ask.text), (pieces, copied) => plainMarkdown(ask.text, pieces, copied))).text_size(title ? 12.5 : 13).text_color(title ? t.muted : t.foreground),
      choices: () => this.options(key, card, ask),
      options: () => v_flex().gap(4).pl(8).text_size(12).text_color(t.muted).children(ask.options.map(({ label, description }, i) => v_flex().child(div().child(plainText(`${key}-label-${i}`, label)))
        .when(description !== undefined, (el) => el.child(div().text_size(11.5).text_color(t.dim).child(plainText(`${key}-description-${i}`, description)))))),
      command: () => this.codeBlock(`${key}-command`, key, ask.command),
      facts: () => v_flex().gap(3).px(8).py(6).rounded(5).bg(t.canvas).text_size(11.5)
        .children(shownFacts(ask.subject).map((f) => h_flex().gap(8).items_start()
          .child(div().w(64).flex_none().text_color(t.dim).child(f.name))
          .child(div().flex_1().min_w_0().text_color(t.muted).child(plainText(`${key}-fact-${f.name}`, subjectRef(f.value)))))),
      tick: () => this.choiceRow(`${key}-tick`, key, card, { label: tickOf(card, ask).label }, this.ticked(card, ask), true, (cx) => this.toggleTick(cx, card, ask)),
      buttons: () => this.buttons(key, card, ask, layout.buttons.map((id) => ask.actions.find((a) => a.id === id))),
      suggestions: () => this.suggestions(key, card, ask),
      box: () => (box === undefined ? null : h_flex().child(this.box(box))),
    };
    const beside = (part) => part === "subject" || part === "text";
    // The ask's controls, its buttons and its box, start where the measured part ends.
    const controls = (part) => part === "buttons" || part === "box";
    const cut = layout.parts.some(controls) ? layout.parts.findIndex(controls) : layout.parts.length;
    const above = this.measured(v_flex().id(aboveKey(key)), aboveKey(key)).gap(8)
      .child(h_flex().gap(8).items_start()
        .when(layout.number !== undefined, (el) => el.child(div().size(18).flex_none().flex().items_center().justify_center().rounded(9).bg(t.selected)
          .text_size(11).font_medium().text_color(t.foreground).child(String(layout.number))))
        .child(v_flex().flex_1().min_w_0().gap(6).children(layout.parts.slice(0, cut).filter(beside).map((p) => draw[p]()))))
      .children(layout.parts.slice(0, cut).filter((p) => !beside(p)).map((p) => draw[p]()));
    const pending = this.pendingRow(key, card, ask);
    const rest = layout.parts.slice(cut);
    const below = rest.includes("buttons")
      ? rest.flatMap((p) => (p === "buttons" ? [draw.buttons(), pending] : [draw[p]()]))
      : [pending, ...rest.map((p) => draw[p]())];
    return this.measured(v_flex().id(key), key).gap(8)
      .child(above)
      .children(below.filter((el) => el !== null));
  }

  // The options of a question to choose from, each over its
  // description, the chosen ones marked: with a square mark where the question
  // takes several, and a round one where it takes one.
  options(key, card, ask) {
    return v_flex().gap(2).children((ask.options ?? []).map((option, i) => this.choiceRow(`${key}-option-${i}`, key, card, option,
      (this.choices.get(key) ?? []).includes(option.label), ask.multiSelect, (cx) => this.choose(cx, card, ask, option.label))));
  }

  // The replies that the operator's assistant suggests, under whose they are,
  // the one that the box holds marked.
  suggestions(key, card, ask) {
    const t = theme(), text = this.boxes.get(key)?.value();
    return v_flex().gap(2).child(div().text_size(11.5).text_color(t.muted).child(SUGGESTS))
      .children(ask.suggestions.map((reply, i) => this.choiceRow(`${key}-suggestion-${i}`, key, card, { label: reply }, text === reply, false, (cx) => this.suggest(cx, card, ask, reply))));
  }

  // One row to choose, in the block `key` of a card, marked when chosen.
  choiceRow(id, key, card, { label, description }, chosen, square, onChoose) {
    const t = theme();
    const busy = this.busy(card);
    return h_flex().id(id).gap(8).px(8).py(4).items_start().rounded(6).text_size(12)
      .accessibility_label(label).text_color(busy ? t.dim : t.foreground).when(chosen, (el) => el.bg(t.selected))
      .when(!busy, (el) => el.cursor_pointer().hover((s) => s.bg(t.selected))
        .on_click(this.ifStill(key, (_e, cx) => { cx.stop_propagation(); onChoose(cx); })))
      .child(div().size(12).mt(2).flex_none().rounded(square ? 3 : 6).border_1().border_color(chosen ? t.accent : t.muted).when(chosen, (el) => el.bg(t.accent)))
      .child(v_flex().flex_1().min_w_0().child(div().child(label))
        .when(description !== undefined, (el) => el.child(div().text_size(11.5).text_color(busy ? t.dim : t.muted).child(description))));
  }

  // An agent's card, as cardLayout lays it out: a stripe down its left edge in
  // the color of how much it needs; its header, the title over its place, with
  // its machine's dot, which says whether the last read of it failed, beside
  // the corner row; what the agent said, when it is open; what it asks;
  // the bottom row, with Send for all the answers given; and its footer, what crook read and what its presses said.
  // read, crook and reactions are the published state's; least is its slot's.
  card({ shown: card, least }, read, crook, reactions, failing) {
    const t = theme();
    const { agent, asks, actions } = card.item;
    const layout = cardLayout(card.item);
    const pending = this.pendingRow(card.key, card, undefined);
    const where = placeLine(agent);
    const down = failing.has(machineKey(card.machine));
    const place = {
      where: () => [div().flex_none().child(`${where} ·`)],
      machine: () => [div().size(6).flex_none().rounded(3).bg(down ? t.blocked : t.done), div().min_w_0().truncate().child(card.machine ?? "this computer")],
    };
    const header = this.measured(v_flex().id(card.key), card.key).gap(6)
      .child(this.measured(h_flex().id(aboveKey(card.key)), aboveKey(card.key)).gap(8).items_center()
        .child(v_flex().flex_1().min_w_0()
          .when(layout.header.includes("title"), (el) => el.child(div().truncate().text_size(13).font_semibold().text_color(t.foreground).child(agentTitle(agent))))
          .child(h_flex().min_w_0().gap(4).items_center().text_size(11).text_color(t.muted)
            .children(layout.header.flatMap((p) => place[p]?.() ?? []))))
        .child(this.corner(card, layout.corner, reactions[machineKey(card.machine)] ?? [])))
      .when(pending !== null, (el) => el.child(pending));
    const send = sendOf(card);
    const ready = !needsAll(card) || canSend(card, this.given(card));
    const bottom = (id) => {
      const a = actions.find((b) => b.id === id);
      if (a === send) return this.sendButton(`${card.key}-${a.id}`, sendLabel(this.given(card)), this.ifStill(sendKey(card), (_e, cx) => { cx.stop_propagation(); this.send(cx, card); }), this.busy(card) || !ready);
      if (needsHold(a)) {
        return this.holdButton(`${card.key}-${a.id}`, sendKey(card), a.label, "Hold to end the agent and remove its terminal. This can't be undone.", (cx) => this.press(cx, card, undefined, a), this.busy(card));
      }
      return this.button(`${card.key}-${a.id}`, a.label, this.ifStill(sendKey(card), (_e, cx) => { cx.stop_propagation(); this.press(cx, card, undefined, a); }), this.busy(card));
    };
    // Right padding 7: a corner icon's glyph sits 3 inside its box, so the
    // glyph is 10 from the edge, as the text is from the stripe.
    const footer = this.footer(card, layout);
    const foot = {
      info: () => (footer.info ? [this.infoBlock(card, debugInfo(card.item, { fetched: read[machineKey(card.machine)], crookVersion: crook[machineKey(card.machine)] }, Date.now()))] : []),
      message: () => footer.messages.map((text, i) => div().text_size(11.5).text_color(messageColor(t, "error")).child(plainText(`${card.key}-message-${i}`, text))),
    };
    const body = v_flex().flex_1().min_w_0().gap(BLOCK_GAP).py(CARD_PAD).pl(10).pr(7)
      .child(header)
      .when(this.reading(card), (el) => el.child(this.measured(v_flex().id(contextKey(card)), contextKey(card)).child(this.contextBlock(card))))
      .children(layout.asks.map((a, i) => this.ask(card, asks[i], a)))
      .when(layout.bottom.length > 0, (el) => el.child(this.measured(h_flex().id(sendKey(card)), sendKey(card)).gap(6).items_center().justify_end()
        .children(layout.bottom.map(bottom))))
      // Measured, so a message appearing here counts as moving every button below it.
      .when(footerShown(footer), (el) => el.child(this.measured(v_flex().id(footerKey(card)), footerKey(card)).gap(BLOCK_GAP)
        .children(layout.footer.flatMap((p) => foot[p]()))));
    return this.onHeight(h_flex().id(`${card.key}-card`), (height) => this.cardHeights.set(card.agentKey, height)).min_h(least).items_stretch().rounded(8).border_1().border_color(t.input).bg(t.popover).shadow_sm().overflow_hidden()
      .child(div().w(3).flex_none().bg(categoryColor(t, categoryOf(asks))))
      .child(body);
  }

  // What the agent said before it asked, its Markdown formatted.
  contextBlock(card) {
    const t = theme(), id = (i) => `${card.key}-context-${i}`, key = contextKey(card);
    return v_flex().gap(8).px(8).py(6).rounded(5).bg(t.canvas).text_size(12).text_color(t.foreground)
      .children(fencedParts(contextText(card.item)).map(({ kind, text }, i) => (kind === "code"
        ? this.codeBlock(id(i), key, text)
        : div().child(this.pressText(id(i), key, viewPieces(text), contextMarkdown)))));
  }

  // What the core read of a card's agent, as debugInfo gives it: its lines,
  // then the report and the card, each selectable to copy.
  infoBlock(card, info) {
    const t = theme();
    const raw = (id, title, text) => v_flex().gap(2)
      .child(div().text_size(11).text_color(t.dim).child(title))
      .child(div().text_size(11).text_color(t.muted).child(TextView.markdown(`${infoKey(card)}-${id}`, textMarkdown(text)).selectable(true)));
    return v_flex().id(infoKey(card)).gap(6).px(8).py(6).rounded(5).bg(t.canvas)
      .child(v_flex().gap(2).text_size(11.5).text_color(t.muted).children(info.lines.map((line) => div().child(line))))
      .when(info.report !== null, (el) => el.child(raw("report", "Agent's report", info.report ?? "")))
      .child(raw("card", "Card", info.card));
  }

  // Shows the inbox in its panel.
  openPanel() {
    run("layout.select", { stack: "panel-body", child: PANEL_ID });
    run("layout.show", { id: "panel" });
  }

  // Opens the panel in a space shown for the first time, unless Herdr's tab row
  // restored another there, chosen in another layout. From then on the tab row
  // keeps whether it is open there.
  openInNewSpace(cx) {
    if (checking() || !panelState(layout()).present) return;
    const look = () => newSpace(shared(SPACES_KEY), herdrMachines(), spaces());
    const { known, fresh } = look();
    if (JSON.stringify(known) !== JSON.stringify(shared(SPACES_KEY))) setShared(SPACES_KEY, known);
    if (fresh === (this.opening?.space ?? null)) return;
    this.opening?.timer.cancel();
    this.opening = null;
    if (fresh === null) return;
    const timer = cx.timer.after(NEW_SPACE_MS, () => {
      this.opening = null;
      const now = look();
      if (now.fresh !== fresh) return;
      const key = machineKey(spaces().find((s) => s.id === fresh).machine);
      setShared(SPACES_KEY, { ...now.known, [key]: [...now.known[key], fresh] });
      if (!panelState(layout()).shown) this.openPanel();
    });
    this.opening = { space: fresh, timer };
  }

  // The tab-row button, styled as Herdr's Files and Changes buttons are, with
  // the card count beside its label.
  renderButton() {
    const t = theme();
    const { present, open } = panelState(layout());
    const count = badgeText(shown(this.cards, this.read).length);
    const toggle = (_e, cx) => {
      cx.stop_propagation();
      if (open) { run("layout.hide", { id: "panel" }); return; }
      this.openPanel();
    };
    return h_flex().id("crook-button-row").size_full().items_end()
      .child(h_flex().h(35).items_center().when(present, (el) => el
        .child(h_flex().id("panel-inbox").h(28).px(9).gap(6).flex_none().items_center().rounded(7)
          .accessibility_label("Crook").text_size(12.5)
          .when(open, (el) => el.bg(t.selected)).text_color(open ? t.foreground : t.muted)
          .hover((s) => s.bg(t.hover)).on_mouse_down("left", (_e, cx) => cx.stop_propagation()).on_click(toggle)
          .child(svg("mods/crook/crook.svg").w(7).h(14)).child("Crook")
          .when(count !== null, (el) => el.child(div().px(6).rounded(8).bg(t.accent).text_size(11).font_medium()
            .text_color(t.background).child(count))))));
  }

  // What the operator filled in on the listed cards and did not send, each { card, press }
  // as cardsLeft takes it: the answers for each card's Send, unless a Send of
  // them is running, which keeps what did not go through itself, and the text
  // in the pending box.
  drafts() {
    const sending = (card) => this.marks.get(card.key)?.pressing && this.marks.get(card.key).action === sendOf(card).id;
    const drafts = this.listed.filter((card) => sendOf(card) && !sending(card))
      .map((card) => ({ card, press: { action: sendOf(card), answers: this.given(card).filter((a) => a.tick === undefined) } }))
      .filter(({ press }) => press.answers.length > 0);
    const p = this.pending;
    if (p?.input && p.input.value().trim()) drafts.push({ card: p.card, press: { ask: p.ask?.key, action: p.action, text: p.input.value() } });
    return drafts;
  }

  // The published state, with the unsent entries, the marks, the answer boxes
  // and any pending button brought in line with it when it changed. A state not
  // yet published changes none of them.
  sync(cx) {
    const published = shared(STATE_KEY);
    const state = published ?? { cards: [], failures: [], notices: [], asked: {}, read: {}, crook: {}, machines: { total: 0, unavailable: 0 }, version: null };
    const json = JSON.stringify(published);
    if (json !== this.synced) {
      this.synced = json;
      if (!published) return state;
      this.unsent = cardsLeft(this.unsent, state.cards, this.drafts());
      this.listed = state.cards;
      const keys = new Set(state.cards.map((c) => c.key));
      pruneMarks(this.marks, keys, state.asked);
      for (const key of this.info) if (!keys.has(key)) this.info.delete(key);
      const p = this.pending;
      if (p && !state.cards.some((c) => c.key === p.card.key && (!p.ask || c.item.asks.some((a) => a.key === p.ask.key)))) this.cancel();
      if (!checking()) cx.spawn(async (cx) => { await null; this.keepBoxes(cx); });
    }
    return state;
  }

  render(cx) {
    if (this.runs) this.check(cx);
    if (this.part === "button") {
      this.openInNewSpace(cx);
      return this.renderButton();
    }
    this.keepHold();
    const { cards: all, failures, notices, read, crook = {}, reactions = {}, machines = { total: 0, unavailable: 0 }, version = null } = this.sync(cx);
    const cards = shown(all, read);
    if (!cards.some((c) => c.key === this.choosing)) this.choosing = null;
    const held = this.holding();
    this.slots = placeCards(this.slots, cards, held ? this.cardHeights : null);
    const slotted = new Set(this.slots.map((s) => s.key));
    for (const key of this.cardHeights.keys()) if (!slotted.has(key)) this.cardHeights.delete(key);
    const left = leftUnsent(this.unsent);
    const failing = new Set(failures.map((f) => machineKey(f.machine)));
    const t = theme();
    const where = (m) => m ?? "this computer";
    const count = cards.length;
    const line = (key, text) => ({ key, draw: () => div().text_size(11.5).text_color(t.blocked).child(text) });
    const notes = [
      ...left.map((e) => ({ key: `unsent-${e.number}`, draw: () => this.unsentLine(e, `unsent-${e.number}`) })),
      ...this.said.map((e) => ({ key: saidKey(e), draw: () => this.saidLine(e, saidKey(e)) })),
      ...[...this.unkept].map(([of, e]) => ({ key: `unkept-${of}`, draw: () => this.leftLine(e, `unkept-${of}`, t.blocked,
        [div().text_size(11.5).text_color(t.blocked).child(e.reason)], () => { this.unkept.delete(of); }) })),
      ...failures.map((f) => line(`failure-${f.machine ?? ""}`, `${where(f.machine)}: ${f.error}`)),
      ...notices.map((text) => line(`notice-${text}`, text)),
    ];
    // New ones go on top, where the strip grows, and move none of the others.
    this.noticeSlots = placeSlots(this.noticeSlots, notes.reverse(), held ? this.strip.heights : null);
    const strip = [...this.noticeSlots].reverse();
    const slotBlock = (slot) => (slot.shown ? slot.key : emptyKey(slot));
    this.setBlocks(
      this.slots.flatMap((slot) => {
        const c = slot.shown;
        if (c === null) return [{ key: emptyKey(slot), gap: CARD_GAP, least: 0 }];
        const layout = cardLayout(c.item);
        return [
          // The gap also holds what is under the card before it, and both borders.
          { ...buttonBlock(c.key, CARD_GAP + CARD_BOX, c.item.actions), least: Math.max(0, slot.least - CARD_BOX) },
          ...(this.reading(c) ? [{ key: contextKey(c), gap: BLOCK_GAP }] : []),
          ...c.item.asks.map((a) => buttonBlock(askKey(c, a), BLOCK_GAP, a.actions)),
          ...(layout.bottom.length > 0 ? [{ key: sendKey(c), gap: BLOCK_GAP, ticks: JSON.stringify(c.item.asks.map((a) => tickOf(c, a)?.id)) }] : []),
          ...(footerShown(this.footer(c, layout)) ? [{ key: footerKey(c), gap: BLOCK_GAP }] : []),
        ];
      }),
      strip.map((slot) => ({ key: slotBlock(slot), gap: CARD_GAP })),
    );
    // Bare, as Herdr's panels are in its main layout: no fill of its own and a
    // 32 pt header, the count where Files shows its folder.
    const bare = props()?.bare === true;
    const pane = v_flex().id("crook").on_size_change((size, cx) => {
      this.paneSize = size.height;
      this.moved(this.strip.place());
      cx.notify();
    });
    const list = v_flex().id("crook-list").on_size_change((size) => {
      this.listSize = size.height;
      this.moved(this.list.place());
    });
    return pane.size_full()
      .on_hover((hovered, cx) => { this.heldAt = hovered ? Date.now() : 0; cx.notify(); })
      .on_mouse_move(() => { this.heldAt = Date.now(); })
      .when(!bare, (el) => el.bg(t.chrome))
      .child(bare
        ? h_flex().h(32).flex_none().px(14).gap(8).items_center().text_size(12.5)
          .child(div().font_medium().text_color(t.foreground).child("Crook"))
          .child(div().flex_1().text_right().text_color(t.dim).child(count > 0 ? String(count) : ""))
        : h_flex().px(12).py(10).gap(6).items_center()
          .child(div().text_size(13).font_semibold().text_color(t.foreground).child("Crook"))
          .when(count > 0, (el) => el.child(div().text_size(12).text_color(t.muted).child(String(count)))))
      .child(list.flex_1().min_h(0).px(bare ? 14 : 10).pb(LIST_PAD.beneath).gap(CARD_GAP).overflow_y_scrollbar().when(this.list.scroll !== null, (el) => el.track_scroll(this.list.scroll))
        .children(this.slots.map((s) => (s.shown ? this.card(s, read, crook, reactions, failing) : this.measured(div().id(emptyKey(s)), emptyKey(s)).h(s.least).flex_none())))
        .when(!cards.length, (el) => el.child(this.emptyState(machines))))
      .when(strip.length > 0, (el) => el.child(v_flex().id("crook-notices").flex_none().max_h(this.stripCap()).px(bare ? 14 : 10).pt(STRIP_PAD.above).pb(STRIP_PAD.beneath).gap(CARD_GAP)
        .overflow_y_scroll().when(this.strip.scroll !== null, (el) => el.track_scroll(this.strip.scroll))
        .children(strip.map((s) => this.measured(v_flex().id(slotBlock(s)), slotBlock(s), this.strip).flex_none().w_full().min_h(s.least)
          .when(s.shown !== null, (el) => el.child(s.shown.draw()))))))
      .when(Boolean(version), (el) => el.child(h_flex().id("crook-version").flex_none().justify_end().px(bare ? 14 : 10).pt(4).pb(7)
        .text_size(10.5).text_color(t.dim).child(version)));
  }

  // The empty inbox: the Android app's screen, its icon and line, and how many
  // of the machines read did not answer.
  emptyState(machines) {
    const t = theme();
    const unavailable = unavailableText(machines.unavailable, machines.total);
    return v_flex().id("crook-empty").flex_1().w_full().items_center().justify_center().gap(16).py(20)
      .child(div().size(112).flex_none().rounded_full().overflow_hidden().bg("#000000").flex().items_center().justify_center()
        .child(image("mods/crook/empty.png").w(168).h(168).flex_none()))
      .child(v_flex().gap(2).items_center().text_center().text_size(15).text_color(t.muted)
        .child("Baa-ram-ewe, baa-ram-ewe")
        .child("There are no messages for you"))
      .when(Boolean(unavailable), (el) => el.child(div().text_size(11.5).text_color(t.dim).child(unavailable)));
  }

  // The button copy takes the inbox out of the shared panels it added it to,
  // so a layout without the inbox never has Herdr's tab row restore it. The
  // running copy clears the badge and what it published.
  async close() {
    if (this.part === "button") {
      const panels = shared("workspace.panels");
      if (Array.isArray(panels)) setShared("workspace.panels", panels.filter((p) => p !== PANEL_ID));
    }
    if (this.draws) {
      this.cancel();
      for (const box of this.boxes.values()) box.release();
      this.list.scroll?.release();
      this.strip.scroll?.release();
    }
    if (this.runs) {
      setBadge(null);
      setShared(STATE_KEY, null);
    }
  }
}
