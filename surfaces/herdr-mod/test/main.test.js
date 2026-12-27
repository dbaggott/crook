import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { readFileSync } from "node:fs";
import { agentTitle, askKey, askPieces, bannerGroup, cardLayout, parseItemList, plainMarkdown, toCards } from "../inbox.js";

// What main.js imports from Herdr, for plain Node: an element keeps what it is
// given to draw and its event handlers, and ignores its styling.
const HOST = `
  const element = (column) => {
    const el = { column, drawn: [], on: {}, name: null };
    const proxy = new Proxy(el, { get: (_, name) => {
      if (name in el) return el[name];
      if (name === "id") return (id) => { el.name = id; return proxy; };
      if (name === "child") return (c) => { el.drawn.push(c); return proxy; };
      if (name === "trigger" || name === "content") return (c) => { el.drawn.push(c); return proxy; };
      if (name === "children") return (cs) => { el.drawn.push(...cs); return proxy; };
      if (name === "when") return (on, draw) => (on ? draw(proxy) : proxy);
      return (...args) => { if (name.startsWith("on_")) el.on[name] = args.at(-1); return proxy; };
    } });
    return proxy;
  };
  export class View {}
  export const div = () => element(false), h_flex = div, v_flex = () => element(true);
  export const theme = () => ({});
  export const image = div, svg = div, Textarea = null, TextareaState = { new: () => globalThis.host.textarea() }, Popover = { new: (id) => element(false).id(id) }, ScrollHandle = null, TextView = { markdown: (id, text) => element(false).id(id).child(text) };
  export const appHome = null, exec = (...args) => globalThis.host.exec(...args), readTextFile = null, run = (...args) => globalThis.host.run(...args), panes = null, machines = () => globalThis.host.machines ?? [],
    terminals = () => globalThis.host.terminals, setBadge = () => {}, checking = () => !globalThis.host.live, home = () => "/x", window = () => globalThis.host.window, props = () => ({ part: "panel" }), layout = () => globalThis.host.layout, spaces = () => globalThis.host.spaces,
    shared = (key) => globalThis.host.shared.get(key), setShared = (key, value) => globalThis.host.shared.set(key, value), settings = () => ({ zoom: globalThis.host.zoom ?? 1 });
`;
const hostUrl = `data:text/javascript,${encodeURIComponent(HOST)}`;
registerHooks({
  resolve: (specifier, context, next) => (["gpui-kit", "gpui-base", "herdr"].includes(specifier)
    ? { url: hostUrl, format: "module", shortCircuit: true }
    : next(specifier, context)),
});
const { Box, default: Inbox } = await import("../main.js");

const texts = (el) => (typeof el === "string" ? [el] : el.drawn.flatMap(texts));
// The texts of each column in an element, from top to bottom.
const columns = (el) => (typeof el === "string" ? [] : [...(el.column ? [texts(el)] : []), ...el.drawn.flatMap(columns)]);

test("an ask's options that nothing can answer are text, with no control", () => {
  const [ended] = toCards([{ machine: null, items: parseItemList(readFileSync(new URL("../../../protocol/examples/item-list.no-integration.json", import.meta.url), "utf8")).items }]);
  const view = Object.assign(inbox(), { boxes: new Map(), texts: new Map(), unsent: [], pending: null });
  const el = view.ask(ended, ended.item.asks[0], cardLayout(ended.item).asks[0]);
  assert.deepEqual(texts(el), ["1", "Which database should the tests use\\?\\\n\\\nAnswer it in the agent\\'s terminal\\.", "The shared one", "Slower to start", "One for each run"]);
  const clicks = (e) => (typeof e === "string" ? 0 : (e.on.on_click ? 1 : 0) + e.drawn.reduce((n, c) => n + clicks(c), 0));
  assert.equal(clicks(el), 0);
});

test("Send is one control, the same one while it is disabled, so that it keeps the keyboard", () => {
  const controls = (e) => (typeof e === "string" ? [] : [...(e.on.on_click ? [e.name] : []), ...e.drawn.flatMap(controls)]);
  const view = inbox(), press = () => {};
  assert.deepEqual(controls(view.sendButton("send", "Send", press, false)), ["send"]);
  assert.equal(view.sendButton("send", "Send", press, true).name, "send");
});

// What a press on the link `url` of each text view in an element does.
const views = (el) => (typeof el === "string" ? [] : [...(el.on.on_link_click ? [el] : []), ...el.drawn.flatMap(views)]);
const pressing = (did) => ({ write_to_clipboard: (t) => did.push(["copy", t]), open_url: (u) => did.push(["open", u]), notify: () => {}, stop_propagation: () => {}, timer: { after: () => {} } });

test("a press in an ask's text copies what was in backticks and opens a web link, and nothing just after the text changed", () => {
  globalThis.host = { live: true, shared: new Map() };
  const view = Object.assign(inbox(), { movedAt: new Map(), texts: new Map() });
  const draw = (text) => view.pressText("k-text", "k", askPieces(text), (pieces, copied) => plainMarkdown(text, pieces, copied));
  const text = "Run `gh auth login`, see https://example.com/a.", did = [];
  const drawn = draw(text);
  for (const url of ["crook:1", "crook:3", "crook:0", "crook:9", "file:///etc/passwd", "javascript:x"]) drawn.on.on_link_click(url, pressing(did));
  assert.deepEqual(did, [["copy", "gh auth login"], ["open", "https://example.com/a"]]);
  assert.match(texts(draw(text)).join(""), /`gh auth login`\[✓\]/);
  draw("Run `gh auth logout`");
  drawn.on.on_link_click("crook:1", pressing(did));
  assert.equal(did.length, 2);
});

test("the context's code blocks copy whole, beside its Markdown, whose code copies and web links open", () => {
  globalThis.host = { live: true, shared: new Map() };
  const view = Object.assign(inbox(), { movedAt: new Map(), texts: new Map() });
  const el = view.contextBlock({ ...card, item: { ...card.item, context: "**Run** `a`, or [this](https://example.com/a):\n\n```sh\nmake `x`\n  y\n```" } });
  assert.deepEqual(texts(el), ["**Run** `a`[⧉](crook:1), or [this](https://example.com/a):\n", "```\nmake `x`\n  y\n```"]);
  const did = [], [said] = views(el);
  for (const url of ["crook:1", "https://example.com/a", "/etc/passwd"]) said.on.on_link_click(url, pressing(did));
  const find = (e) => (typeof e === "string" ? undefined : e.name?.endsWith("-copy") ? e : e.drawn.map(find).find(Boolean));
  find(el).on.on_click({}, pressing(did));
  assert.deepEqual(did, [["copy", "a"], ["open", "https://example.com/a"], ["copy", "make `x`\n  y"]]);
  view.contextBlock({ ...card, item: { ...card.item, context: "Then\n```\nmake z\n```" } });
  find(el).on.on_click({}, pressing(did));
  assert.equal(did.length, 3);
});

test("the panel opens once in each new space, after the tab row had its turn, and not in one already left or with a panel restored", () => {
  const ran = [], timers = [];
  const layout = { id: "root", children: [{ id: "panel", hidden: true, children: [{ id: "panel-body", active: "files", children: [{ id: "inbox" }] }] }] };
  globalThis.host = { live: true, shared: new Map(), machines: [{ name: null, layout: "ready" }], layout, run: (name) => ran.push(name) };
  const view = new Inbox();
  const cx = { timer: { after: (_ms, fire) => { timers.push(fire); return { cancel: () => timers.splice(timers.indexOf(fire), 1) }; } } };
  const show = (active, ...ids) => {
    globalThis.host.spaces = ids.map((id) => ({ id, machine: null, active: id === active }));
    view.openInNewSpace(cx);
  };
  const fire = () => { for (const f of timers.splice(0)) f(); };
  show("a", "a");
  assert.equal(timers.length, 0);
  show("b", "a", "b");
  show("b", "a", "b");
  assert.deepEqual([timers.length, ran], [1, []]);
  fire();
  assert.deepEqual(ran, ["layout.select", "layout.show"]);
  show("b", "a", "b");
  show("c", "a", "b", "c");
  show("a", "a", "b", "c");
  assert.equal(timers.length, 0, "leaving the space ends its wait");
  show("c", "a", "b", "c");
  fire();
  assert.equal(ran.length, 4);
  layout.children[0].hidden = false;
  show("d", "a", "b", "c", "d");
  fire();
  show("d", "a", "b", "c", "d");
  assert.deepEqual([ran.length, timers.length], [4, 0]);
});

test("the cards already waiting at the first whole list post no banner, and a later one does", async () => {
  const list = (names, unreadable) => JSON.stringify({ protocolVersion: 7, items: names.map((name) => ({
    ...card.item, id: `${name}:w1:turn`, request: `${name}:w1`, agent: { ...card.item.agent, integration: "herdr", name } })), ...(unreadable ? { unreadable } : {}) });
  let printed;
  globalThis.host = { live: false, shared: new Map(), terminals: [{ address: "t1", status: { app: "x" } }], window: { active: false } };
  const spawned = [], seeds = [];
  const cx = { notify() {}, spawn: (run) => spawned.push(run(cx)) };
  const view = Object.assign(new Inbox(), { bannerSeen: new Set() });
  view.startRunning(cx);
  Object.assign(view, { versionHere: async () => null, banners: (_cx, cards, seeding) => seeds.push([cards.length, seeding.size]) });
  globalThis.host.live = true;
  globalThis.host.exec = async () => ({ code: 0, stdout: printed, stderr: "" });
  for (printed of [list(["1-1"], [{ integration: "herdr", title: "Herdr", error: "no hc" }]), list(["1-1", "2-1"]), list(["1-1", "2-1", "3-1"])]) {
    view.refresh(cx);
    await Promise.all(spawned);
  }
  assert.deepEqual(seeds, [[1, 1], [2, 1], [3, 0]]);
});

test("a card outside Herdr on a machine with no agent in it shows once it comes, with a banner, and again once Herdr has the machine again, and what can't be followed is no failure", async () => {
  const outside = parseItemList(readFileSync(new URL("../../../protocol/examples/item-list.no-integration.json", import.meta.url), "utf8")).items;
  const waits = [], asked = [], spawned = [], seeds = [];
  const cards = { "": [], vps: [] };
  globalThis.host = {
    live: false, shared: new Map(), terminals: [], machines: [{ name: null }, { name: "vps" }, { name: "bare" }], window: { active: false },
    exec: (_command, args, { on }) => {
      if (args[0] === "outside") return on === "bare" ? Promise.reject(new Error("no crook")) : new Promise((resolve) => waits.push({ on, args, says: (mark) => resolve({ code: 0, stdout: `${mark}\n`, stderr: "" }) }));
      asked.push(on);
      return Promise.resolve({ code: 0, stdout: JSON.stringify({ protocolVersion: 7, items: cards[on ?? ""] }), stderr: "" });
    },
  };
  const cx = { notify() {}, spawn: (run) => spawned.push(run(cx)) };
  const view = Object.assign(new Inbox(), { bannerSeen: new Set() });
  view.startRunning(cx);
  Object.assign(view, { versionHere: async () => null, banners: (_cx, shown, seeding) => seeds.push([shown.length, [...seeding]]) });
  globalThis.host.live = true;
  view.follow(cx);
  assert.deepEqual(waits.map((w) => [w.on, w.args]), [[null, ["outside"]], ["vps", ["outside"]]]);
  waits[1].says("a");
  await turn();
  await turn();
  assert.deepEqual([asked, new Set(seeds.map(String))], [[null, "vps"], new Set(["0,", "0,vps"])]);
  view.refresh(cx);
  await turn();
  assert.deepEqual(asked.slice(2), [null]);
  view.follow(cx);
  assert.deepEqual([waits.length, waits[2].on, waits[2].args], [3, "vps", ["outside", "a"]]);
  cards.vps = outside;
  waits[2].says("b");
  await turn();
  await turn();
  assert.deepEqual(asked.slice(3), [null, "vps"]);
  assert.deepEqual(seeds.at(-1), [outside.length, []]);
  assert.deepEqual(view.failures, []);
  const machines = globalThis.host.machines;
  globalThis.host.machines = [{ name: null }];
  view.refresh(cx);
  await turn();
  assert.equal(seeds.at(-1)[0], 0);
  globalThis.host.machines = machines;
  view.follow(cx);
  assert.deepEqual(waits.at(-1).args, ["outside"]);
  waits.at(-1).says("b");
  await turn();
  await turn();
  assert.equal(seeds.at(-1)[0], outside.length);
});

// A running inbox on this computer and on "vps", both with an agent. Each `crook
// ls` waits in `asked` until it is given its cards' names, by `says`, or fails.
const twoMachines = (delivered = []) => {
  const asked = [], posted = [], removed = [];
  globalThis.host = {
    live: false, shared: new Map(), machines: [{ name: null }, { name: "vps" }], window: { active: false },
    terminals: [{ address: "t1", status: { app: "x" } }, { address: "vps/t1", status: { app: "x" } }],
    exec: (_command, _args, { on }) => new Promise((resolve, reject) => asked.push({ on, reject, says: (...names) => resolve({ code: 0, stderr: "", stdout: JSON.stringify({ protocolVersion: 7, items: names.map((name) => ({
      ...card.item, id: `${name}:w1:turn`, request: `${name}:w1`, agent: { ...card.item.agent, name } })) }) }) })),
  };
  const cx = { notify() {}, spawn: (run) => run(cx) };
  const view = new Inbox();
  view.startRunning(cx);
  Object.assign(view, {
    versionHere: async () => null, clickCommand: async () => null, runNotifier: async (run) => run(),
    notifier: { list: () => ({ stdout: "" }), post: (c) => () => { posted.push(c.key); return true; }, remove: (group) => () => { removed.push(group); return true; } },
    delivered: new Set(delivered.map(bannerGroup)),
  });
  globalThis.host.live = true;
  const refresh = async () => { view.refresh(cx); await settle(); };
  const says = async (fetch, ...names) => { fetch.says(...names); await settle(); };
  return { view, asked, posted, removed, refresh, says, shown: () => globalThis.host.shared.get("crook.state").cards.map((c) => c.key) };
};

test("a machine that never answers holds up no card of another, nor the one after, and keeps its own", async () => {
  const { view, asked, posted, removed, refresh, says, shown } = twoMachines();
  await refresh();
  await says(asked[0]);
  await says(asked[1], "far");
  await refresh();
  const silent = asked[3];
  await says(asked[2], "a");
  assert.deepEqual(shown(), ["vps/far:w1:turn", "a:w1:turn"]);
  await refresh();
  await says(asked[4], "a", "b");
  assert.deepEqual(shown(), ["vps/far:w1:turn", "a:w1:turn", "b:w1:turn"]);
  assert.deepEqual([posted, removed], [["a:w1:turn", "b:w1:turn"], []]);
  assert.deepEqual(asked.map((a) => a.on), [null, "vps", null, "vps", null]);
  assert.deepEqual(view.failures, []);
  silent.reject(new Error("no answer"));
  await settle();
  assert.equal(shown().length, 3);
  assert.deepEqual([view.failures.map((f) => f.machine), view.machines], [["vps"], { total: 2, unavailable: 1 }]);
  // It was wanted again meanwhile, so it alone is asked once more.
  assert.deepEqual(asked.slice(5).map((a) => a.on), ["vps"]);
  await says(asked[5]);
  assert.deepEqual([shown(), view.failures], [["a:w1:turn", "b:w1:turn"], []]);
});

test("a machine whose first answer is late posts no banner for the cards waiting there, and keeps those an earlier run posted", async () => {
  const { view, asked, posted, removed, refresh, says, shown } = twoMachines(["vps/far:w1:turn", "vps/old:w1:turn"]);
  // Both answer before the banners of the first are planned.
  let plan;
  view.notifierQueue = new Promise((resolve) => { plan = resolve; });
  await refresh();
  await says(asked[0], "a");
  await says(asked[1], "far", "new");
  plan();
  await settle();
  assert.deepEqual(shown().length, 3);
  assert.deepEqual([posted, removed], [[], [bannerGroup("vps/old:w1:turn")]]);
});

test("a machine that Herdr drops takes its cards along, also when it answers after that", async () => {
  const { view, asked, refresh, says, shown } = twoMachines();
  await refresh();
  await says(asked[1], "far");
  await refresh();
  globalThis.host.machines = [{ name: null }];
  globalThis.host.terminals = globalThis.host.terminals.slice(0, 1);
  await says(asked[0], "a");
  assert.deepEqual(shown(), ["a:w1:turn"]);
  await says(asked[2], "far");
  assert.deepEqual([shown(), view.answered.has("vps")], [["a:w1:turn"], false]);
});

const inbox = () => Object.assign(new Inbox(), { marks: new Map(), choices: new Map() });
const [card] = toCards([{
  machine: null,
  items: parseItemList(readFileSync(new URL("../../../protocol/examples/item-list.several-answers.json", import.meta.url), "utf8")).items,
}]);

test("a card's Context opens the agent's message, by the request, so that a repeat of its asks shows it open", () => {
  const view = Object.assign(inbox(), { context: new Set(), info: new Set(), boxes: new Map(), unticked: new Set(), texts: new Map(), unsent: [], pending: null, movedAt: new Map() });
  const said = { ...card, request: "a request", item: { ...card.item, context: "Red is louder." } };
  const drawn = (c) => texts(view.card({ shown: c, least: 0 }, {}, {}, {}, new Set()));
  const open = (c) => drawn(c).includes("Red is louder.");
  const press = (c) => {
    const find = (el) => (typeof el === "string" ? undefined : el.name === `${c.key}-context` ? el : el.drawn.map(find).find(Boolean));
    find(view.corner(c, cardLayout(c.item).corner, [])).on.on_click({}, { stop_propagation() {}, notify() {} });
  };
  assert.equal(open(said), false);
  press(said);
  assert.equal(open(said), true);
  const at = (text) => drawn(said).findIndex((s) => s.includes(text));
  assert.ok(at(agentTitle(said.item.agent)) < at("Red is louder."));
  assert.ok(at("Red is louder.") < drawn(said).indexOf("1"), "it is above the asks");
  assert.equal(open({ ...said, key: "a later turn's card" }), true);
  assert.equal(view.reading(card), false);
  press(said);
  assert.equal(open(said), false);
});

test("an option to choose shows its description beneath its label, and one without a description its label alone", () => {
  for (const multiSelect of [true, false]) {
    const ask = { ...card.item.asks[0], multiSelect, options: [{ label: "Cheese", description: "Melted" }, { label: "Olives" }] };
    const options = inbox().options("ask", card, ask).drawn;
    assert.deepEqual(options.map(columns), [[["Cheese", "Melted"]], [["Olives"]]]);
  }
});

test("a suggestion shows as the assistant's, and pressing it fills the box in place of a choice", () => {
  const [, both] = toCards([{ machine: null, items: parseItemList(readFileSync(new URL("../../../protocol/examples/item-list.suggestions.json", import.meta.url), "utf8")).items }]);
  const [ask] = both.item.asks, key = askKey(both, ask);
  const box = { text: "", value: () => box.text, set_value: (text) => { box.text = text; } };
  const view = Object.assign(inbox(), { boxes: new Map([[key, box]]), unticked: new Set(), unsent: [], pending: null, movedAt: new Map() });
  const cx = { notify() {} };
  const drawn = () => view.suggestions(key, both, ask).drawn;
  const press = () => drawn()[1].on.on_click({}, { ...cx, stop_propagation() {} });
  assert.deepEqual(drawn().flatMap(texts), ["Your assistant suggests", "Neither, keep it in memory"]);
  view.choose(cx, both, ask, "Files");
  press();
  assert.deepEqual(view.given(both), [{ ask: "decision", text: "Neither, keep it in memory" }]);
  view.choose(cx, both, ask, "Files");
  assert.deepEqual(view.given(both), [{ ask: "decision", options: ["Files"] }]);
  press();
  press();
  assert.deepEqual(view.given(both), []);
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
  act.resolve({ code: 0, stdout: '{"protocolVersion":7,"result":"ok","message":"Merged into main.","untold":"I merged it."}', stderr: "" });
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
  runs[1].resolve({ code: 0, stdout: '{"protocolVersion":7,"result":"ok"}', stderr: "" });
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
  runs[1].resolve({ code: 0, stdout: '{"protocolVersion":7,"result":"ok"}', stderr: "" });
  await turn();
  assert.ok(settled()[0].from < held);
});

// A hold button's drawing, its timers, run by `pass`, and how often it ran.
const holding = () => {
  const view = Object.assign(inbox(), { hold: null, hinted: null, heldAt: 0, movedAt: new Map(), list: { view: () => ({ offset: 0, height: 0 }) } });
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
    (view) => view.movedAt.set("row", Date.now()), (view) => { view.list.view = () => ({ offset: 40, height: 0 }); },
  ]) {
    const button = holding();
    button.send("on_mouse_down");
    away(button.view);
    button.pass();
    assert.equal(button.ran, 0);
  }
});

// The panel, drawn with `state` published, and a way to draw it again.
const panel = (state) => {
  const published = (more) => ({ cards: [], failures: [], notices: [], asked: {}, read: {}, crook: {}, machines: { total: 1, unavailable: 0 }, version: null, ...more });
  globalThis.host = { window: { active: true }, shared: new Map([["crook.state", published(state)]]) };
  const cx = { notify() {} };
  const view = new Inbox();
  view.init({}, cx);
  const find = (el, name) => (typeof el === "string" ? undefined : el.name === name ? el : el.drawn.map((c) => find(c, name)).find(Boolean));
  const drawnAs = (el) => ({ strip: find(el, "crook-notices"), list: find(el, "crook-list"), empty: find(el, "crook-empty") });
  return { view, cx, draw: (more = state) => { globalThis.host.shared.set("crook.state", published(more)); return drawnAs(view.render(cx)); } };
};
const measure = (strip) => { for (const el of strip.drawn) el.on.on_size_change({ height: 40 }, { notify() {} }); };

test("notices are drawn in the strip, newest kind on top, and none in the list", () => {
  const { view, draw } = panel({ failures: [{ machine: "mac", error: "no answer" }], notices: ["Run crook setup."] });
  view.said = [{ number: 1, agent: "plugins", machine: null, text: "Merged into main.", since: null }];
  view.unsent = [{ number: 1, on: null, reason: "nothing was done", agent: "plugins", machine: null, label: "Reply", text: "Yes", answers: [] }];
  const { strip, list, empty } = draw();
  assert.deepEqual(strip.drawn.map((el) => el.name), ["unsent-1", "said-1", "failure-mac", "notice-Run crook setup."]);
  assert.deepEqual(list.drawn.map((el) => el.name), ["crook-empty"]);
  assert.ok(empty);
});

test("with nothing to say there is no strip", () => {
  assert.equal(panel({}).draw().strip, undefined);
});

test("while the pointer holds, a notice that goes leaves its space, and the strip closes after", () => {
  const { view, draw } = panel({ notices: ["Run crook setup."] });
  measure(draw().strip);
  view.heldAt = Date.now();
  assert.deepEqual(draw({}).strip.drawn.map((el) => [el.name, texts(el)]), [["notice-Run crook setup.-empty", []]]);
  view.heldAt = 0;
  assert.equal(draw({}).strip, undefined);
});

test("the strip's cap is 40% of the pane at any zoom", () => {
  const { view, draw } = panel({ notices: ["Run crook setup."] });
  view.paneSize = 800;
  assert.equal(view.stripCap(), 320);
  globalThis.host.zoom = 2;
  assert.equal(view.stripCap(), 160);
  assert.ok(draw().strip);
});

const choices = [{ id: "context", label: "Needed more context" }];
const reactPanel = () => {
  const runs = [];
  const it = panel({});
  globalThis.host.exec = (_command, args) => new Promise((resolve) => runs.push({ args, resolve }));
  Object.assign(it.cx, { spawn: (run) => run(it.cx), stop_propagation() {} });
  return { ...it, runs, kept: () => Object.values(globalThis.host.shared.get("crook.reacted") ?? {}).flatMap((r) => r.ids) };
};

test("a card offers the reactions its machine's core takes, and none for an older one", () => {
  const { view } = reactPanel();
  const names = (el) => (typeof el === "string" ? [] : [el.name, ...el.drawn.flatMap(names)]);
  const corner = (reactions) => names(view.corner(card, cardLayout(card.item).corner, reactions));
  assert.ok(corner(choices).includes(`${card.key}-react-context`));
  assert.ok(!corner([]).some((name) => name?.includes("-react")));
});

const reactOk = { code: 0, stdout: '{"protocolVersion":7,"result":"ok"}', stderr: "" };
const reactRefused = { code: 1, stdout: '{"protocolVersion":7,"result":"error","message":"disk full"}', stderr: "" };
const settle = async () => { for (let i = 0; i < 5; i++) await turn(); };

test("reactions to a card reach its core in the order they were pressed, and one refused leaves what was kept", async () => {
  const { view, cx, runs, kept } = reactPanel();
  const of = { ...card, machine: null };
  view.react(cx, of, choices[0]);
  view.react(cx, of, choices[0]);
  await settle();
  assert.equal(runs.length, 1);
  assert.deepEqual(kept(), []);
  runs[0].resolve(reactOk);
  await settle();
  assert.deepEqual(runs.map((r) => JSON.parse(r.args[1]).on), [true, false]);
  assert.deepEqual(kept(), ["context"]);
  runs[1].resolve(reactRefused);
  await settle();
  assert.deepEqual(kept(), ["context"]);
  assert.match([...view.unkept.values()][0].reason, /was not taken back: disk full/);
});

test("a reaction set and taken back that never reached its core is shown as neither", async () => {
  const { view, cx, runs, kept } = reactPanel();
  const of = { ...card, machine: null };
  view.react(cx, of, choices[0]);
  view.react(cx, of, choices[0]);
  for (let i = 0; i < 4; i++) { await settle(); runs[i].resolve({ code: 255, stdout: "", stderr: "no route" }); }
  await settle();
  assert.equal(runs.length, 4);
  assert.deepEqual(kept(), []);
  assert.match([...view.unkept.values()][0].reason, /may not have been taken back: no route/);
  // Pressed again, it is set, not taken back.
  view.react(cx, of, choices[0]);
  await settle();
  assert.equal(JSON.parse(runs[4].args[1]).on, true);
  runs[4].resolve(reactOk);
  await settle();
});

// The kit's box of several lines, as Herdr 0.1.21 has it: any Enter puts a line
// in place of the selection, says "change", and then "submit" with its keys.
function textarea() {
  let text = "", at = { start: 0, end: 0 };
  const on = {}, put = (s) => { text = text.slice(0, at.start) + s + text.slice(at.end); at = { start: at.start + s.length, end: at.start + s.length }; on.change?.({}, {}); };
  return {
    value: () => text, set_value: (s) => { text = s; at = { start: 0, end: 0 }; }, set_auto_grow() {}, focus() {}, release() {},
    selected_range: () => at, set_selected_range: (range) => { at = range; }, on: (event, run) => { on[event] = run; },
    type: put, enter: (keys = {}) => { put("\n"); on.submit({ shift: false, secondary: false, ...keys }, {}); },
  };
}

test("Enter in a box adds a line, with Shift or not, and with Cmd or Ctrl sends the text as it was, also with some of it selected", () => {
  globalThis.host = { textarea };
  const sent = [], box = new Box({ placeholder: "Answer" }, () => sent.push(box.value()));
  const { state } = box;
  state.type("one");
  state.enter();
  state.enter({ shift: true });
  state.type("two");
  assert.deepEqual([box.value(), sent], ["one\n\ntwo", []]);
  state.enter({ secondary: true });
  state.set_selected_range({ start: 1, end: 5 });
  state.enter({ secondary: true });
  assert.deepEqual(sent, ["one\n\ntwo", "one\n\ntwo"]);
  box.set_value("");
  state.enter({ secondary: true });
  assert.equal(sent.at(-1), "", "what was taken out of the box stays out");
  const filled = new Box({ placeholder: "Reply", value: "kept" }, () => {});
  filled.state.type("!");
  assert.equal(filled.value(), "kept!");
});

test("typing in a merge's box takes its tick off, ticking it again empties the box, and the key that sends merges nothing", () => {
  const [merges] = toCards([{ machine: null, items: parseItemList(readFileSync(new URL("../../../protocol/examples/item-list.several-merges.json", import.meta.url), "utf8")).items }]);
  const boxes = new Map(merges.item.asks.map((a) => {
    const box = { text: "", value: () => box.text, set_value: (text) => { box.text = text; }, focus() {} };
    return [`${merges.key}/${a.key}`, box];
  }));
  const [first] = merges.item.asks;
  const view = Object.assign(inbox(), { boxes, unticked: new Set(), listed: [merges], unsent: [], pending: null });
  const sent = [];
  view.act = (_cx, _card, press) => sent.push(press);
  const cx = { notify() {} };
  const key = [...boxes.keys()].find((k) => k.endsWith(first.key));
  assert.equal(view.ticked(merges, first), true);
  assert.deepEqual(view.drafts(), [], "a tick the operator did not set is no draft");
  view.toggleTick(cx, merges, first);
  assert.equal(view.ticked(merges, first), false);
  boxes.get(key).text = "Not yet";
  view.toggleTick(cx, merges, first);
  assert.equal(view.ticked(merges, first), true);
  assert.equal(boxes.get(key).text, "");
  view.choose(cx, merges, merges.item.asks[2], "Mine");
  view.sendFrom(cx, merges.key, "email");
  assert.deepEqual(sent, []);
  view.send(cx, merges);
  assert.equal(sent[0].answers.length, 3);
});
