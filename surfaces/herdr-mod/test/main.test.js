import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { readFileSync } from "node:fs";
import { parseItemList, toCards } from "../inbox.js";

// What main.js imports from Herdr, for plain Node: an element keeps what it is
// given to draw and its event handlers, and ignores its styling.
const HOST = `
  const element = (column) => {
    const el = { column, drawn: [], on: {} };
    const proxy = new Proxy(el, { get: (_, name) => {
      if (name in el) return el[name];
      if (name === "child") return (c) => { el.drawn.push(c); return proxy; };
      if (name === "children") return (cs) => { el.drawn.push(...cs); return proxy; };
      if (name === "when") return (on, draw) => (on ? draw(proxy) : proxy);
      return (...args) => { if (name.startsWith("on_")) el.on[name] = args.at(-1); return proxy; };
    } });
    return proxy;
  };
  export class View {}
  export const div = () => element(false), h_flex = div, v_flex = () => element(true);
  export const theme = () => ({});
  export const image = null, svg = null, InputState = null, Input = null, ScrollHandle = null, TextView = null;
  export const appHome = null, exec = (...args) => globalThis.host.exec(...args), readTextFile = null, run = null, panes = null, machines = null,
    terminals = null, setBadge = null, checking = null, home = null, window = () => globalThis.host.window, props = null, layout = null,
    shared = (key) => globalThis.host.shared.get(key), setShared = (key, value) => globalThis.host.shared.set(key, value), settings = () => ({ zoom: 1 });
`;
const hostUrl = `data:text/javascript,${encodeURIComponent(HOST)}`;
registerHooks({
  resolve: (specifier, context, next) => (["gpui-kit", "gpui-base", "herdr"].includes(specifier)
    ? { url: hostUrl, format: "module", shortCircuit: true }
    : next(specifier, context)),
});
const { default: Inbox } = await import("../main.js");

const texts = (el) => (typeof el === "string" ? [el] : el.drawn.flatMap(texts));
// The texts of each column in an element, from top to bottom.
const columns = (el) => (typeof el === "string" ? [] : [...(el.column ? [texts(el)] : []), ...el.drawn.flatMap(columns)]);

const inbox = () => Object.assign(new Inbox(), { marks: new Map(), choices: new Map() });
const [card] = toCards([{
  machine: null,
  items: parseItemList(readFileSync(new URL("../../../protocol/examples/item-list.several-answers.json", import.meta.url), "utf8")).items,
}]);

test("an option to choose shows its description beneath its label, and one without a description its label alone", () => {
  for (const multiSelect of [true, false]) {
    const ask = { ...card.item.asks[0], multiSelect, options: [{ label: "Cheese", description: "Melted" }, { label: "Olives" }] };
    const options = inbox().options("ask", card, ask).drawn;
    assert.deepEqual(options.map(columns), [[["Cheese", "Melted"]], [["Olives"]]]);
  }
});

test("a picker option's button shows its description beneath its label, and one without a description its label alone", () => {
  const actions = [{ id: "option-1", label: "Red", description: "Warm" }, { id: "option-2", label: "Blue" }];
  const buttons = inbox().buttons("ask", card, card.item.asks[0], actions).drawn;
  assert.deepEqual(buttons.map(texts), [["Red", "Warm"], ["Blue"]]);
  assert.deepEqual(columns(buttons[0]), [["Red", "Warm"]]);
});

// Presses Merge on a card whose `act` leaves its agent untold, and returns the
// view, each `crook` run and the settled cards. With `closed`, the view closes
// while the merge runs.
const pressMerge = async ({ closed = false } = {}) => {
  const runs = [];
  globalThis.host = {
    shared: new Map(),
    exec: (_command, args, options) => new Promise((resolve, reject) => runs.push({ args, options, resolve, reject })),
  };
  const view = Object.assign(inbox(), { unsent: [], said: [], listed: [card], pending: null });
  // Closing the view cancels the tasks it owns.
  const cx = { notify() {}, spawn: (run, opts) => { if (opts?.owner === null || !closed) run(cx); } };
  view.act(cx, card, { ask: card.item.asks[0].key, action: { id: "merge", label: "Merge", kind: "effect", tellLater: true } });
  const [act] = runs;
  act.resolve({ code: 0, stdout: '{"protocolVersion":6,"result":"ok","message":"Merged into main.","untold":"I merged it."}', stderr: "" });
  await turn();
  return { view, runs, settled: () => globalThis.host.shared.get("crook.settled") ?? [] };
};
const turn = () => new Promise((resolve) => setImmediate(resolve));

test("a merge shows what came of it, and takes its card off, before its agent is told", async () => {
  const { view, runs, settled } = await pressMerge();
  assert.deepEqual(view.said.map((s) => s.text), ["Merged into main."]);
  assert.deepEqual(runs[1].args, ["tell", card.item.id, "I merged it."]);
  assert.deepEqual(settled().map((s) => s.key), [card.key]);
  assert.ok(runs.every((r) => r.options.timeout > 60000));
  const held = settled()[0].from;
  runs[1].resolve({ code: 0, stdout: '{"protocolVersion":6,"result":"ok"}', stderr: "" });
  await turn();
  assert.deepEqual([view.said.length, view.unsent, view.marks.size], [1, [], 0]);
  assert.ok(settled()[0].from < held);
});

test("a merge whose agent could not be told brings its card back, saying both", async () => {
  const { view, runs, settled } = await pressMerge();
  runs[1].reject(new Error("crook took longer than 240 s and was stopped"));
  await turn();
  assert.deepEqual(settled(), []);
  assert.deepEqual(view.unsent.map((e) => [e.on, e.reason]),
    [[card.key, "Merged into main. But the agent may not have been told: crook took longer than 240 s and was stopped"]]);
});

test("a merge still tells its agent when the panel closes while it runs", async () => {
  const { runs, settled } = await pressMerge({ closed: true });
  assert.equal(runs[1].args[0], "tell");
  const held = settled()[0].from;
  runs[1].resolve({ code: 0, stdout: '{"protocolVersion":6,"result":"ok"}', stderr: "" });
  await turn();
  assert.ok(settled()[0].from < held);
});

// A hold button's drawing, its timers, run by `pass`, and how often it ran.
const holding = () => {
  const view = Object.assign(inbox(), { hold: null, hinted: null, heldAt: 0, movedAt: new Map(), scroll: null });
  globalThis.host = { window: { active: true } };
  const timers = [];
  const cx = { notify() {}, stop_propagation() {}, timer: { after: (ms, run) => timers.push({ ms, run }) } };
  const it = { view, ran: 0, draw: () => view.holdButton("close", "row", "Close terminal", "", () => { it.ran += 1; }, false) };
  const bounds = { x: 0, y: 0, width: 82, height: 24 };
  it.send = (name, x = 10) => it.draw().on[name]({ local_position: { x, y: 10 }, bounds }, cx);
  it.pass = () => { for (const { run } of timers.splice(0)) run(cx); };
  return it;
};

test("a button held for its whole time runs once", () => {
  const button = holding();
  button.send("on_mouse_down");
  button.send("on_window_mouse_move", 20);
  assert.equal(button.ran, 0);
  button.pass();
  button.send("on_window_mouse_up");
  button.pass();
  assert.equal(button.ran, 1);
});

test("a held button that is drawn again meanwhile still runs", () => {
  const button = holding();
  button.send("on_mouse_down");
  for (let i = 0; i < 3; i += 1) { button.view.keepHold(); button.draw(); }
  button.pass();
  assert.equal(button.ran, 1);
});

test("a button let go too soon runs nothing, and says for a moment to hold it", () => {
  const button = holding();
  button.send("on_mouse_down");
  button.send("on_window_mouse_up");
  assert.deepEqual(texts(button.draw()), ["Close terminal", "Hold to close"]);
  button.pass();
  assert.equal(button.ran, 0);
  assert.deepEqual(texts(button.draw()), ["Close terminal"]);
});

test("sliding off a held button lets go of it, and sliding back does not take it up again", () => {
  const button = holding();
  button.send("on_mouse_down");
  button.send("on_window_mouse_move", 90);
  button.send("on_window_mouse_move", 10);
  button.pass();
  assert.equal(button.ran, 0);
});

test("a held button that moves, scrolls away, is no longer drawn or is out of sight runs nothing", () => {
  for (const away of [
    (view) => view.keepHold(), (view) => { view.keepHold(); view.keepHold(); }, () => { globalThis.host.window = { active: false }; },
    (view) => view.movedAt.set("row", Date.now()), (view) => { view.view = () => ({ offset: 40, height: 0 }); },
  ]) {
    const button = holding();
    button.send("on_mouse_down");
    away(button.view);
    button.pass();
    assert.equal(button.ran, 0);
  }
});
