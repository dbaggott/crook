// The dnbg-inbox queue: one group per agent, its cards beneath, from
// `dnbg-inbox ls --json` on every machine with agents. Navigate actions run
// here; effect actions run `dnbg-inbox act` on the agent's machine.
// Docked by dock.sh as a panel beside Files and Changes (props {part:
// "panel"}), with a second copy (props {part: "button"}) as the tab-row
// button that opens and closes it. The button copy fetches, posts the
// banners and sets the badge, and publishes what it fetched for the panel to
// draw; a copy with no part does both, as a block of its own.

import { View, div, svg } from "gpui-kit";
import { v_flex, h_flex, InputState, Input, ScrollHandle } from "gpui-base";
import { exec, run, panes, terminals, theme, setBadge, checking, home, window, props, layout, shared, setShared, settings } from "herdr";
import { aboveKey, actArgs, actionWeight, actOutcome, agentMachines, agentsKey, badgeText, bannerArgs, bannerGroup, bannerPlan, buttonBlock, groupByAgent, kindColor, listPlaces, liveKeys, messageColor, movedBlocks, navigation, notifierFailure, PANEL_ID, panelState, panelsWithInbox, parseBannerList, parseItemList, part, pruneMarks, SETTLE_MS, showCommand, showShellCommand, statusColor, subjectLine, subjectRef, orderActions, openAction, whereLine } from "./inbox.js";

// For the facts the core reads from GitHub, which no terminal change announces.
const SLOW_REFRESH_MS = 60000;
// Herdr may stop rendering a window the operator is not looking at, which is
// when a banner matters, so the agents' change is also checked on a timer.
const AGENTS_CHECK_MS = 2000;
// Between an agent's header and cards, and between agents and status lines.
const CARD_GAP = 8;
const GROUP_GAP = 20;
const SNOOZE_LENGTHS = ["15m", "1h", "4h"];
// Herdr started from the Dock runs programs with the login shell's PATH, not
// an interactive shell's.
const NOT_STARTED_HINT = "If dnbg-inbox is not installed there, install it into a folder on that machine's login-shell PATH, as dnbg-inbox/README.md says.";
const NOTIFIER_MISSING = "No banners: the notifier is not installed. Run dnbg-inbox/surfaces/herdr-mod/notifier.sh, as dnbg-inbox/README.md says.";
const HERDR_APP_MISSING = "Banners can't show their agent: herdr-app is not on the login-shell PATH.";
// The running copy's last fetch, for the drawing copies: { groups, failures,
// notices, asked }, where asked is the refresh request the fetch started after.
const STATE_KEY = "dnbg-inbox.state";
// A drawing copy's request for a fetch, a number it counts up.
const REFRESH_KEY = "dnbg-inbox.refresh";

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
      // What a card or group header shows beyond its item, by key:
      // { message?, pressing?, settling? }. pressing is a press whose act has
      // not returned; settling is the refresh request a press that succeeded
      // made, whose buttons stay disabled until a fetch started after it is
      // published. pruneMarks drops an entry once its key is gone and it is idle.
      this.marks = new Map();
      // The press waiting on the operator: { key, itemId, machine, action, input? }.
      this.pending = null;
      // The list's blocks, each status line, group header and card, as
      // listPlaces takes them, the measured heights, the places those give,
      // and when a button of each block last moved.
      this.blocks = [];
      this.heights = new Map();
      this.places = listPlaces([], this.heights);
      this.movedAt = new Map();
      this.scroll = checking() ? null : ScrollHandle.new();
      // The published state the marks were last brought in line with.
      this.synced = undefined;
    }
    if (this.runs) this.startRunning(cx);
  }

  startRunning(cx) {
    // Shared values persist; a state left by an earlier run is stale.
    if (!checking()) setShared(STATE_KEY, null);
    this.published = null;
    this.requested = shared(REFRESH_KEY) ?? 0;
    // Each machine's last good answer, kept while a fetch of it fails.
    this.answered = new Map();
    this.groups = [];
    this.failures = [];
    this.asked = 0;
    this.badge = undefined;
    this.seen = null;
    this.fetching = false;
    this.again = false;
    // Banners: the inbox's in Notification Center, read on the first fetch
    // and kept as they are posted and removed; the card keys accounted for;
    // the one queue every notifier run goes through, so a remove never
    // overtakes its post; and the line, if any, saying why banners fail.
    this.delivered = null;
    this.bannerSeen = new Set();
    this.notifierQueue = Promise.resolve();
    this.notifierError = null;
    this.notifier = `${home()}/Applications/Herdr Inbox.app/Contents/MacOS/terminal-notifier`;
    this.herdrApp = undefined;
    if (checking()) return;
    cx.timer.every(SLOW_REFRESH_MS, (cx) => this.refresh(cx));
    cx.timer.every(AGENTS_CHECK_MS, (cx) => this.check(cx));
  }

  // Fetches again when the agents changed or a drawing copy asked.
  check(cx) {
    const key = agentsKey(terminals());
    const requested = shared(REFRESH_KEY) ?? 0;
    if (key === this.seen && requested === this.requested) return;
    this.seen = key;
    this.requested = requested;
    this.refresh(cx);
  }

  refresh(cx) {
    if (checking()) return;
    if (this.fetching) { this.again = true; return; }
    this.fetching = true;
    const asked = shared(REFRESH_KEY) ?? 0;
    const machines = agentMachines(terminals());
    cx.spawn(async (cx) => {
      try {
        const answers = await Promise.all(machines.map(async (machine) => {
          let r;
          try {
            r = await exec("dnbg-inbox", ["ls", "--json"], { on: machine });
          } catch (e) {
            return this.failed(machine, `${e?.message ?? e}. ${NOT_STARTED_HINT}`);
          }
          try {
            if (r.code !== 0) throw new Error(r.stderr.trim() || `exited ${r.code}`);
            const answer = { machine, items: parseItemList(r.stdout), first: !this.answered.has(machine) };
            this.answered.set(machine, answer.items);
            return answer;
          } catch (e) {
            return this.failed(machine, String(e?.message ?? e));
          }
        }));
        for (const m of this.answered.keys()) if (!machines.includes(m)) this.answered.delete(m);
        this.groups = groupByAgent(answers);
        this.failures = answers.filter((a) => a.error).map(({ machine, error }) => ({ machine, error }));
        this.asked = asked;
        const badge = badgeText(this.groups.reduce((n, g) => n + g.cards.length, 0));
        if (badge !== this.badge) { this.badge = badge; setBadge(badge); }
        this.publish();
        const seeding = new Set(answers.filter((a) => a.first).map((a) => a.machine));
        this.banners(cx, this.groups, seeding, window()?.active ?? false);
      } finally {
        this.fetching = false;
        cx.notify();
        if (this.again) { this.again = false; this.refresh(cx); }
      }
    });
  }

  // Brings the inbox's banners in line with the cards a fetch found, through
  // the notifier queue.
  banners(cx, groups, seeding, active) {
    const cards = new Map(groups.flatMap((g) => g.cards.map((c) => [c.key, { group: g, card: c }])));
    const seed = new Set(groups.filter((g) => seeding.has(g.machine)).flatMap((g) => g.cards.map((c) => c.key)));
    this.notifierQueue = this.notifierQueue.then(async () => {
      try {
        if (this.delivered === null) {
          const r = await this.runNotifier(["-list", "ALL"]);
          if (r) this.delivered = parseBannerList(r.stdout);
        }
        const plan = bannerPlan({ delivered: this.delivered ?? new Set(), seen: this.bannerSeen, keys: [...cards.keys()], seed, active });
        this.bannerSeen = plan.seen;
        for (const group of plan.remove) {
          if (await this.runNotifier(["-remove", group])) this.delivered.delete(group);
        }
        for (const key of plan.post) {
          const { group, card } = cards.get(key);
          if (await this.runNotifier(bannerArgs(group, card, await this.clickCommand(group)))) this.delivered?.add(bannerGroup(key));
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
    const notices = [this.notifierError, this.herdrApp === null ? HERDR_APP_MISSING : null].filter(Boolean);
    const state = { groups: this.groups, failures: this.failures, notices, asked: this.asked };
    const json = JSON.stringify(state);
    if (json === this.published) return;
    this.published = json;
    setShared(STATE_KEY, state);
  }

  // Runs the notifier, keeping the inbox's line about why banners fail
  // current. Its result when it succeeded, and otherwise null.
  async runNotifier(args) {
    let r;
    try {
      r = await exec(this.notifier, args);
    } catch {
      this.notifierError = NOTIFIER_MISSING;
      return null;
    }
    this.notifierError = notifierFailure(r);
    return this.notifierError === null ? r : null;
  }

  // The shell command a click on the group's banner runs to show its agent,
  // decided when the banner is posted; null when herdr-app can't be found,
  // which is looked up again for the next banner.
  async clickCommand(group) {
    if (!this.herdrApp) {
      try {
        const r = await exec("/usr/bin/which", ["herdr-app"]);
        this.herdrApp = r.code === 0 ? r.stdout.trim() : null;
      } catch {
        this.herdrApp = null;
      }
    }
    const jump = group.actions.find((a) => a.kind === "navigate" && a.target.terminal);
    if (!this.herdrApp || !jump) return null;
    const { terminal } = navigation(group.machine, jump);
    return showShellCommand(this.herdrApp, showCommand(terminal, panes()), terminal);
  }

  // A machine whose fetch failed keeps its last good items, under its error.
  failed(machine, error) {
    return { machine, items: this.answered.get(machine) ?? [], error };
  }

  press(cx, key, itemId, machine, action) {
    if (action.kind === "navigate") {
      const to = navigation(machine, action);
      if (to.terminal) run(showCommand(to.terminal, panes()), { terminal: to.terminal });
      else cx.open_url(to.url);
      return;
    }
    if (!action.input) { this.act(cx, key, itemId, machine, action, null); return; }
    this.cancel();
    this.pending = { key, itemId, machine, action };
    if (action.input === "text") {
      const input = InputState.new({ placeholder: action.label });
      input.on("submit", (_e, cx) => this.submitText(cx));
      this.pending.input = input;
      input.focus();
    }
    cx.notify();
  }

  // Notes which blocks' buttons moved now that the list's blocks or their heights changed.
  place() {
    const places = listPlaces(this.blocks, this.heights);
    if (places === null) return;
    const view = { offset: this.scroll?.offset().y ?? 0, height: this.scroll?.viewport_size().height ?? 0 };
    const now = Date.now();
    for (const key of movedBlocks(this.places, places, view)) this.movedAt.set(key, now);
    for (const key of this.movedAt.keys()) if (!this.blocks.some((b) => b.key === key)) this.movedAt.delete(key);
    this.places = places;
  }

  // The blocks render is about to draw.
  setBlocks(blocks) {
    this.blocks = blocks;
    const drawn = new Set(blocks.flatMap(({ key }) => [key, aboveKey(key)]));
    for (const key of this.heights.keys()) if (!drawn.has(key)) this.heights.delete(key);
    this.place();
  }

  // Keeps the height of a block, or of its part above the buttons, current, in
  // the pixels the gaps and the scroll area's place are in.
  measured(el, key) {
    return el.on_size_change((size) => {
      const height = size.height / settings().zoom;
      if (this.heights.get(key) === height) return;
      this.heights.set(key, height);
      this.place();
    });
  }

  // A click handler that ignores a press just after a button of its block
  // moved, which may have been meant for what was there before.
  ifStill(key, handler) {
    return (e, cx) => {
      if (Date.now() - (this.movedAt.get(key) ?? 0) < SETTLE_MS) { cx.stop_propagation(); return; }
      handler(e, cx);
    };
  }

  submitText(cx) {
    const p = this.pending;
    const text = p.input.value();
    if (!text.trim()) return;
    this.cancel();
    this.act(cx, p.key, p.itemId, p.machine, p.action, text);
  }

  cancel() {
    this.pending?.input?.release();
    this.pending = null;
  }

  mark(key) {
    if (!this.marks.has(key)) this.marks.set(key, {});
    return this.marks.get(key);
  }

  act(cx, key, itemId, machine, action, input) {
    const m = this.mark(key);
    m.pressing = true;
    delete m.message;
    delete m.result;
    cx.notify();
    cx.spawn(async (cx) => {
      let outcome;
      try {
        outcome = actOutcome(await exec("dnbg-inbox", actArgs(itemId, action, input), { on: machine }));
      } catch (e) {
        outcome = { result: "error", refetch: false, message: String(e?.message ?? e) };
      }
      const m = this.mark(key);
      delete m.pressing;
      if (outcome.message) {
        m.message = outcome.message;
        m.result = outcome.result;
      }
      if (outcome.refetch) {
        m.settling = (shared(REFRESH_KEY) ?? 0) + 1;
        setShared(REFRESH_KEY, m.settling);
      }
      cx.notify();
    });
  }

  // weight is actionWeight's: a primary button solid, a quiet one bare until
  // hovered, a plain one a tint, so it stands out from the card that holds it.
  // A label wider than the row, such as a long picker option, wraps within it.
  button(id, label, onClick, disabled, weight = "plain") {
    const t = theme();
    const primary = weight === "primary" && !disabled;
    const plain = weight === "plain" || (weight === "primary" && disabled);
    return h_flex().id(id).min_h(24).py(3).px(9).max_w_full().min_w_0().items_center().rounded(6).text_size(11.5)
      .when(plain, (el) => el.border_1().border_color(t.input).bg(t.hover))
      .when(primary, (el) => el.bg(t.solid).font_medium())
      .text_color(disabled ? t.dim : primary ? t.solid_foreground : weight === "quiet" ? t.muted : t.foreground)
      .when(!disabled, (el) => el.cursor_pointer()
        .hover((s) => primary ? s.opacity(0.85) : s.bg(t.selected).text_color(t.foreground)).on_click(onClick))
      .child(div().min_w_0().child(label));
  }

  // Whether a key's buttons wait on a press, and the click handler of each.
  pressing(key, itemId, machine) {
    const m = this.marks.get(key);
    const busy = Boolean(m?.pressing) || m?.settling !== undefined;
    return { busy, onClick: (a) => this.ifStill(key, (_e, cx) => { cx.stop_propagation(); this.press(cx, key, itemId, machine, a); }) };
  }

  // The buttons of one card or group header that are not quiet, primary first.
  buttons(key, itemId, machine, actions) {
    const { busy, onClick } = this.pressing(key, itemId, machine);
    return h_flex().gap(6).flex_wrap().items_center()
      .children(orderActions(actions).filter((a) => actionWeight(a) !== "quiet")
        .map((a) => this.button(`${key}-${a.id}`, a.label, onClick(a), busy, actionWeight(a))));
  }

  // The quiet buttons as an icon each, named by a tooltip, for the card's
  // top-right corner, away from the answers.
  corner(key, itemId, machine, actions) {
    const t = theme();
    const { busy, onClick } = this.pressing(key, itemId, machine);
    return h_flex().flex_none().children(orderActions(actions).filter((a) => actionWeight(a) === "quiet")
      .map((a) => div().id(`${key}-${a.id}`).size(20).flex().items_center().justify_center().rounded(5)
        .accessibility_label(a.label).tooltip(a.label).text_color(busy ? t.dim : t.muted)
        .when(!busy, (el) => el.cursor_pointer().hover((s) => s.bg(t.selected).text_color(t.foreground)).on_click(onClick(a)))
        .child(svg(`mods/dnbg-inbox/${a.id}.svg`).size(14))));
  }

  // What a pending press of a key's buttons asks for, or null.
  pendingRow(key, itemId, machine) {
    const t = theme();
    const p = this.pending?.key === key ? this.pending : null;
    if (!p) return null;
    const close = this.button(`${key}-cancel`, "Cancel", this.ifStill(key, (_e, cx) => { this.cancel(); cx.notify(); }), false, "quiet");
    if (p.action.input === "duration") {
      return h_flex().gap(6).items_center()
        .child(div().text_size(11.5).text_color(t.muted).child(`${p.action.label} for`))
        .children(SNOOZE_LENGTHS.map((d) => this.button(`${key}-for-${d}`, d, this.ifStill(key, (_e, cx) => { this.cancel(); this.act(cx, key, itemId, machine, p.action, d); }))))
        .child(close);
    }
    return h_flex().gap(6).items_center()
      .child(Input.new(p.input).flex_1().h(26).px(8).rounded(6).border_1().border_color(t.accent).bg(t.background).text_size(12).text_color(t.foreground))
      .child(this.button(`${key}-send`, "Send", this.ifStill(key, (_e, cx) => this.submitText(cx)), false, "primary"))
      .child(close);
  }

  // The message the last press on a key left, beneath what it pressed.
  message(el, key) {
    const m = this.marks.get(key);
    return el.when(m?.message !== undefined, (el) => el.child(div().text_size(11.5)
      .text_color(messageColor(theme(), m.result)).child(m.message)));
  }

  // A card: a stripe down its left edge in the color of how much it needs;
  // its subject's title as the headline, when the subject has one, over the
  // subject's reference and the issues it closes, with the agent's ask beneath
  // and Dismiss and Snooze in the top-right corner; the rest of the subject's
  // facts, laid out as label and value; the buttons.
  card(group, card) {
    const t = theme();
    const { item } = card;
    const color = kindColor(t, item.ask.kind);
    const lines = (text) => text.split("\n").map((line) => div().child(line || " "));
    const facts = item.subject?.facts ?? [];
    const title = facts.find((f) => f.name === "title");
    const shown = facts.filter((f) => f !== title && f.name !== "closes");
    const ask = v_flex().children(lines(item.ask.text));
    // The subject's reference is its Open: a click opens it in the browser.
    const open = openAction(card.actions);
    const ref = h_flex().id(`${card.key}-open`).gap(4).items_center().min_w_0().text_size(11).text_color(t.dim)
      .child(div().min_w_0().truncate().child(item.subject ? subjectLine(item.subject) : ""))
      .when(Boolean(open), (el) => el.flex_none().max_w_full().cursor_pointer().tooltip("Open in the browser")
        .hover((s) => s.text_color(t.accent))
        .on_click(this.ifStill(card.key, (_e, cx) => { cx.stop_propagation(); this.press(cx, card.key, item.id, group.machine, open); }))
        .child(svg("mods/dnbg-inbox/open.svg").size(11).flex_none()));
    const pending = this.pendingRow(card.key, item.id, group.machine);
    const actions = card.actions.filter((a) => a !== open);
    // The card's first block, its title, subject or ask, shares a row with the
    // corner's icons.
    const head = v_flex().flex_1().min_w_0().gap(8)
      .when(Boolean(title), (el) => el.child(v_flex().gap(2)
        .child(div().text_size(13.5).font_semibold().text_color(t.foreground).child(title.value))
        .child(ref)))
      .when(!title && Boolean(item.subject), (el) => el.child(ref))
      .child(ask.text_size(title ? 12.5 : 13).text_color(title ? t.muted : t.foreground));
    // Right padding 7: a corner icon's glyph sits 3 inside its box, so the
    // glyph is 10 from the edge, as the text is from the stripe.
    const above = this.measured(v_flex().id(aboveKey(card.key)), aboveKey(card.key)).gap(8)
      .child(h_flex().gap(6).items_start().child(head).child(this.corner(card.key, item.id, group.machine, actions)))
      .when(Boolean(item.ask.options?.length), (el) => el.child(v_flex().gap(2).text_size(12).text_color(t.muted)
        .children(item.ask.options.map((o, i) => h_flex().gap(6)
          .child(div().flex_none().text_color(t.dim).child(`${i + 1}.`)).child(div().min_w_0().child(o))))))
      .when(Boolean(item.ask.command), (el) => el.child(div().px(8).py(6).rounded(5).bg(t.canvas)
        .font_family(settings().font_family ?? "JetBrains Mono").text_size(11.5).text_color(t.muted).child(item.ask.command)))
      .when(shown.length > 0, (el) => el.child(v_flex().gap(3).px(8).py(6).rounded(5).bg(t.canvas).text_size(11.5)
        .children(shown.map((f) => h_flex().gap(8).items_start()
          .child(div().w(64).flex_none().text_color(t.dim).child(f.name))
          .child(div().flex_1().min_w_0().text_color(t.muted).child(subjectRef(f.value)))))));
    const body = v_flex().flex_1().min_w_0().gap(8).py(10).pl(10).pr(7)
      .child(above)
      .child(this.buttons(card.key, item.id, group.machine, actions))
      .when(pending !== null, (el) => el.child(pending));
    return this.measured(h_flex().id(card.key), card.key).items_stretch().rounded(8).border_1().border_color(t.input).bg(t.popover).shadow_sm().overflow_hidden()
      .child(div().w(3).flex_none().bg(color))
      .child(this.message(body, card.key));
  }

  // An agent's cards under a header on the panel itself: its status, title
  // and where it runs, with its own buttons beside them.
  group(group) {
    const t = theme();
    const pending = this.pendingRow(group.key, group.actionItem, group.machine);
    return v_flex().gap(CARD_GAP)
      .child(this.message(this.measured(v_flex().id(group.key), group.key).gap(6).px(2)
        .child(this.measured(h_flex().id(aboveKey(group.key)), aboveKey(group.key)).gap(8).flex_wrap().items_center()
          .child(div().w(8).h(8).flex_none().rounded(4).bg(statusColor(t, group.agent.status)))
          .child(v_flex().flex_1().min_w(120)
            .child(div().truncate().text_size(13).font_semibold().text_color(t.foreground).child(group.agent.title || group.agent.address))
            .child(div().truncate().text_size(11).text_color(t.dim).child(whereLine(group.agent.where, group.agent.title))))
          .child(div().flex_none().child(this.buttons(group.key, group.actionItem, group.machine, group.actions))))
        .when(pending !== null, (el) => el.child(pending)), group.key))
      .children(group.cards.map((c) => this.card(group, c)));
  }

  // The tab-row button, styled as Herdr's Files and Changes buttons are, with
  // the card count beside its label.
  renderButton() {
    const t = theme();
    const { present, open } = panelState(layout());
    const count = badgeText(this.groups.reduce((n, g) => n + g.cards.length, 0));
    const toggle = (_e, cx) => {
      cx.stop_propagation();
      if (open) { run("layout.hide", { id: "panel" }); return; }
      run("layout.select", { stack: "panel-body", child: PANEL_ID });
      run("layout.show", { id: "panel" });
    };
    return h_flex().id("dnbg-inbox-button-row").size_full().items_end()
      .child(h_flex().h(35).items_center().when(present, (el) => el
        .child(h_flex().id("panel-inbox").h(28).px(9).gap(6).flex_none().items_center().rounded(7)
          .accessibility_label("Inbox").text_size(12.5)
          .when(open, (el) => el.bg(t.selected)).text_color(open ? t.foreground : t.muted)
          .hover((s) => s.bg(t.hover)).on_mouse_down("left", (_e, cx) => cx.stop_propagation()).on_click(toggle)
          .child(svg("mods/dnbg-inbox/inbox.svg").size(14)).child("Inbox")
          .when(count !== null, (el) => el.child(div().px(6).rounded(8).bg(t.accent).text_size(11).font_medium()
            .text_color(t.background).child(count))))));
  }

  // The published state, with the marks and any pending press brought in
  // line with it when it changed.
  sync() {
    const state = shared(STATE_KEY) ?? { groups: [], failures: [], notices: [], asked: 0 };
    const json = JSON.stringify(state);
    if (json !== this.synced) {
      this.synced = json;
      const live = liveKeys(state.groups);
      pruneMarks(this.marks, live, state.asked);
      if (this.pending && !live.has(this.pending.key)) this.cancel();
    }
    return state;
  }

  render(cx) {
    if (this.runs) this.check(cx);
    if (this.part === "button") return this.renderButton();
    const { groups, failures, notices } = this.sync();
    const t = theme();
    const where = (m) => m ?? "this computer";
    const count = groups.reduce((n, g) => n + g.cards.length, 0);
    const lines = [
      ...failures.map((f) => ({ key: `failure-${f.machine ?? ""}`, text: `${where(f.machine)}: ${f.error}` })),
      ...notices.map((text) => ({ key: `notice-${text}`, text })),
    ];
    this.setBlocks([
      ...lines.map(({ key }) => ({ key, gap: GROUP_GAP })),
      ...groups.flatMap((g) => [buttonBlock(g.key, GROUP_GAP, g.actions), ...g.cards.map((c) => buttonBlock(c.key, CARD_GAP, c.actions))]),
    ]);
    // Bare, as Herdr's panels are in its main layout: no fill of its own and a
    // 32 pt header, the count where Files shows its folder.
    const bare = props()?.bare === true;
    return v_flex().id("dnbg-inbox").size_full().when(!bare, (el) => el.bg(t.chrome))
      .child(bare
        ? h_flex().h(32).flex_none().px(14).gap(8).items_center().text_size(12.5)
          .child(div().font_medium().text_color(t.foreground).child("Inbox"))
          .child(div().flex_1().text_right().text_color(t.dim).child(count > 0 ? String(count) : ""))
        : h_flex().px(12).py(10).gap(6).items_center()
          .child(div().text_size(13).font_semibold().text_color(t.foreground).child("Inbox"))
          .when(count > 0, (el) => el.child(div().text_size(12).text_color(t.muted).child(String(count)))))
      .child(v_flex().id("dnbg-inbox-list").flex_1().min_h(0).px(bare ? 14 : 10).pb(10).gap(GROUP_GAP).overflow_y_scrollbar().when(this.scroll !== null, (el) => el.track_scroll(this.scroll))
        .children(lines.map(({ key, text }) => this.measured(div().id(key), key).text_size(11.5).text_color(t.blocked).child(text)))
        .when(!groups.length && !failures.length, (el) => el.child(div().text_size(12).text_color(t.dim).child("Nothing waiting")))
        .children(groups.map((g) => this.group(g))));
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
      this.scroll?.release();
    }
    if (this.runs) {
      setBadge(null);
      setShared(STATE_KEY, null);
    }
  }
}
