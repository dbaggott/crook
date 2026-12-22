import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { readFileSync } from "node:fs";
import { parseItemList, toCards } from "../inbox.js";

// What main.js imports from Herdr, for plain Node: an element keeps what it is
// given to draw and ignores its styling.
const HOST = `
  const element = (column) => {
    const el = { column, drawn: [] };
    const proxy = new Proxy(el, { get: (_, name) => {
      if (name in el) return el[name];
      if (name === "child") return (c) => { el.drawn.push(c); return proxy; };
      if (name === "children") return (cs) => { el.drawn.push(...cs); return proxy; };
      if (name === "when") return (on, draw) => (on ? draw(proxy) : proxy);
      return () => proxy;
    } });
    return proxy;
  };
  export class View {}
  export const div = () => element(false), h_flex = div, v_flex = () => element(true);
  export const theme = () => ({});
  export const image = null, svg = null, InputState = null, Input = null, ScrollHandle = null, TextView = null;
  export const appHome = null, exec = null, readTextFile = null, run = null, panes = null, machines = null,
    terminals = null, setBadge = null, checking = null, home = null, window = null, props = null, layout = null,
    shared = null, setShared = null, settings = null;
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
