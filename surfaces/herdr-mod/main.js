// The dnbg-inbox queue: one group per agent, its cards beneath, from
// `dnbg-inbox ls --json` on every machine with agents. Navigate actions run
// here; effect actions run `dnbg-inbox act` on the agent's machine.

import { View, div } from "gpui-kit";
import { v_flex, h_flex, InputState, Input } from "gpui-base";
import { exec, run, panes, terminals, theme, setBadge, checking } from "herdr";
import { actArgs, actOutcome, agentMachines, agentsKey, badgeText, groupByAgent, messageColor, navigation, parseItemList, showCommand, statusColor } from "./inbox.js";

// For the facts the core reads from GitHub, which no terminal change announces.
const SLOW_REFRESH_MS = 60000;
const SNOOZE_LENGTHS = ["15m", "1h", "4h"];
// Herdr started from the Dock runs programs with the login shell's PATH, not
// an interactive shell's.
const NOT_STARTED_HINT = "If dnbg-inbox is not installed there, install it into a folder on that machine's login-shell PATH, as dnbg-inbox/README.md says.";

export default class Inbox extends View {
  init(_props, cx) {
    this.groups = [];
    this.failures = [];
    // What a card or group header shows beyond its item, by key:
    // { message?, pressing?, settling? }. pressing is a press whose act has
    // not returned; settling is the fetch count at a press that succeeded,
    // whose buttons stay disabled until a fetch started after it has drawn
    // the list. refresh drops an entry once its key is gone and it is idle.
    this.marks = new Map();
    this.fetches = 0;
    // Each machine's last good answer, kept while a fetch of it fails.
    this.answered = new Map();
    // The press waiting on the operator: { key, itemId, machine, action, input? }.
    this.pending = null;
    this.badge = undefined;
    this.seen = null;
    this.fetching = false;
    this.again = false;
    if (checking()) return;
    cx.timer.every(SLOW_REFRESH_MS, (cx) => this.refresh(cx));
  }

  refresh(cx) {
    if (checking()) return;
    if (this.fetching) { this.again = true; return; }
    this.fetching = true;
    const fetch = ++this.fetches;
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
            const answer = { machine, items: parseItemList(r.stdout) };
            this.answered.set(machine, answer.items);
            return answer;
          } catch (e) {
            return this.failed(machine, String(e?.message ?? e));
          }
        }));
        for (const m of this.answered.keys()) if (!machines.includes(m)) this.answered.delete(m);
        this.groups = groupByAgent(answers);
        this.failures = answers.filter((a) => a.error);
        const cards = this.groups.flatMap((g) => g.cards.map((c) => c.key));
        const live = new Set([...cards, ...this.groups.map((g) => g.key)]);
        for (const [key, m] of this.marks) {
          if (m.settling !== undefined && m.settling < fetch) delete m.settling;
          if (!m.pressing && (!live.has(key) || (m.message === undefined && m.settling === undefined))) this.marks.delete(key);
        }
        if (this.pending && !live.has(this.pending.key)) this.cancel();
        const badge = badgeText(cards.length);
        if (badge !== this.badge) { this.badge = badge; setBadge(badge); }
      } finally {
        this.fetching = false;
        cx.notify();
        if (this.again) { this.again = false; this.refresh(cx); }
      }
    });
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
      const input = InputState.new({ placeholder: "Reply" });
      input.on("submit", (_e, cx) => this.submitText(cx));
      this.pending.input = input;
      input.focus();
    }
    cx.notify();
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
        m.settling = this.fetches;
        this.refresh(cx);
      }
      cx.notify();
    });
  }

  button(id, label, onClick, disabled) {
    const t = theme();
    // A label wider than the row, such as a long picker option, wraps within
    // it. The fill is a tint, so a button stands out from whichever surface
    // holds it, a card or a group header.
    return h_flex().id(id).min_h(22).py(3).px(8).max_w_full().min_w_0().items_center().rounded(6).border_1().border_color(t.input)
      .bg(t.hover).text_size(11.5).text_color(disabled ? t.dim : t.foreground)
      .when(!disabled, (el) => el.cursor_pointer().hover((s) => s.bg(t.selected)).on_click(onClick))
      .child(div().min_w_0().child(label));
  }

  // The buttons of one card or group header, with what a pending press of
  // theirs asks for beneath them.
  actions(key, itemId, machine, actions) {
    const t = theme();
    const m = this.marks.get(key);
    const busy = Boolean(m?.pressing) || m?.settling !== undefined;
    const row = h_flex().gap(6).flex_wrap().children(actions.map((a) =>
      this.button(`${key}-${a.id}`, a.label, (_e, cx) => { cx.stop_propagation(); this.press(cx, key, itemId, machine, a); }, busy)));
    const p = this.pending?.key === key ? this.pending : null;
    if (!p) return row;
    const close = this.button(`${key}-cancel`, "Cancel", (_e, cx) => { this.cancel(); cx.notify(); });
    if (p.action.input === "duration") {
      return v_flex().gap(6).child(row).child(h_flex().gap(6).items_center()
        .child(div().text_size(11.5).text_color(t.muted).child(`${p.action.label} for`))
        .children(SNOOZE_LENGTHS.map((d) => this.button(`${key}-for-${d}`, d, (_e, cx) => { this.cancel(); this.act(cx, key, itemId, machine, p.action, d); })))
        .child(close));
    }
    return v_flex().gap(6).child(row).child(h_flex().gap(6).items_center()
      .child(Input.new(p.input).flex_1().h(26).px(8).rounded(6).border_1().border_color(t.accent).bg(t.background).text_size(12).text_color(t.foreground))
      .child(this.button(`${key}-send`, "Send", (_e, cx) => this.submitText(cx)))
      .child(close));
  }

  // The ask's kind as a label in the color of what it needs: an agent
  // waiting on a prompt, an idle one, or an ask its workflow wrote.
  kindLabel(kind) {
    const t = theme();
    const color = kind === "blocked" ? t.blocked : kind === "idle" ? t.done : t.accent;
    return h_flex().child(div().px(6).py(1).rounded(4).border_1().border_color(color)
      .text_size(10.5).font_medium().text_color(color).child(kind.toUpperCase()));
  }

  // The message the last press on a key left, beneath what it pressed.
  message(el, key) {
    const m = this.marks.get(key);
    return el.when(m?.message !== undefined, (el) => el.child(div().text_size(11.5)
      .text_color(messageColor(theme(), m.result)).child(m.message)));
  }

  card(group, card) {
    const t = theme();
    const { item } = card;
    const lines = (text) => text.split("\n").map((line) => div().child(line || " "));
    return this.message(v_flex().id(card.key).gap(8).p(10).rounded(8).border_1().border_color(t.input).bg(t.popover).shadow_sm()
      .child(this.kindLabel(item.ask.kind))
      .child(v_flex().text_size(12.5).text_color(t.foreground).children(lines(item.ask.text)))
      .when(Boolean(item.ask.options?.length), (el) => el.child(v_flex().text_size(12).text_color(t.muted)
        .children(item.ask.options.map((o, i) => div().child(`${i + 1}. ${o}`)))))
      .when(Boolean(item.ask.command), (el) => el.child(div().p(6).rounded(4).bg(t.canvas).text_size(11.5).text_color(t.muted).child(item.ask.command)))
      .when(Boolean(item.subject), (el) => el.child(v_flex().text_size(11.5).text_color(t.muted)
        .child(div().truncate().child(item.subject.url))
        .children((item.subject.facts ?? []).map((f) => div().child(`${f.name}: ${f.value}`))))), card.key)
      .child(div().pt(8).border_t_1().border_color(t.border)
        .child(this.actions(card.key, item.id, group.machine, card.actions)));
  }

  // Three surfaces, each set apart from the next: the group's header a
  // raised band, its cards lifted off the recessed body beneath it.
  group(group) {
    const t = theme();
    return v_flex().rounded(10).border_1().border_color(t.input).bg(t.canvas)
      .child(this.message(v_flex().gap(4).px(10).py(8).rounded_t(9).bg(t.raised).border_b_1().border_color(t.input)
        .child(h_flex().gap(6).items_center()
          .child(div().w(8).h(8).rounded(4).bg(statusColor(t, group.agent.status)))
          .child(div().flex_1().truncate().text_size(13.5).font_bold().text_color(t.foreground).child(group.agent.title || group.agent.address)))
        .child(div().truncate().text_size(11).text_color(t.muted).child(group.agent.where)), group.key)
        .child(div().pt(2).child(this.actions(group.key, group.actionItem, group.machine, group.actions))))
      .child(v_flex().gap(12).p(10).children(group.cards.map((c) => this.card(group, c))));
  }

  render(cx) {
    const key = agentsKey(terminals());
    if (key !== this.seen) { this.seen = key; this.refresh(cx); }
    const t = theme();
    const where = (m) => m ?? "this computer";
    const count = this.groups.reduce((n, g) => n + g.cards.length, 0);
    return v_flex().id("dnbg-inbox").size_full().bg(t.chrome)
      .child(h_flex().px(12).py(10).gap(6).items_center()
        .child(div().text_size(13).font_semibold().text_color(t.foreground).child("Inbox"))
        .when(count > 0, (el) => el.child(div().text_size(12).text_color(t.muted).child(String(count)))))
      .child(v_flex().id("dnbg-inbox-list").flex_1().min_h(0).px(10).pb(10).gap(20).overflow_y_scrollbar()
        .children(this.failures.map((f) => div().text_size(11.5).text_color(t.blocked).child(`${where(f.machine)}: ${f.error}`)))
        .when(!this.groups.length && !this.failures.length, (el) => el.child(div().text_size(12).text_color(t.dim).child("Nothing waiting")))
        .children(this.groups.map((g) => this.group(g))));
  }

  async close() {
    this.cancel();
    setBadge(null);
  }
}
