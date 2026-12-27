// The page itself in a headless Chrome, against stand-ins for two machines'
// servers that answer with the protocol's examples. It holds the page to the
// layouts that the other surfaces follow, and to what ARCHITECTURE.md asks of
// every surface.

import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { createServer } from "node:http";
import { after, afterEach, before, beforeEach, test } from "node:test";

import { chromePath, openChrome, sleep } from "./chrome.js";

const root = new URL("../", import.meta.url);
const json = (path) => JSON.parse(readFileSync(new URL(path, root), "utf8"));
const TYPES = { html: "text/html", css: "text/css", js: "text/javascript", png: "image/png", webmanifest: "application/manifest+json" };
// The server's own policy, but that the stand-ins have no https.
const POLICY = readFileSync(new URL("../../core/serve/web.go", root), "utf8").match(/"Content-Security-Policy", "([^"]+)"/)[1].replace("https:", "http:");
// How often the page under test reads its machines.
const READ_MS = 100;

if (!chromePath() && process.env.CI) throw new Error("no Chrome to test the page in");
const skip = !chromePath() && "no Chrome here; set CHROME to one";

let chrome, page, machines;

// A stand-in for a machine's server: its cards, the presses it got, and whether
// it answers, or refuses the page as one that does not know its machine does.
function machine(name) {
  const m = { name, items: [], reactions: [{ id: "unneeded", label: "Didn't need me" }], pressed: [], presses: [], registrations: [], old: false, version: "1.2.3", result: { result: "ok" }, delay: 0, down: false, refuses: false, worker: false, fresh: 0 };
  m.server = createServer(async (req, res) => {
    if (m.down) return req.socket.destroy();
    if (m.refuses) return res.writeHead(403).end();
    const { pathname, search } = new URL(req.url, "http://x");
    const headers = { "Access-Control-Allow-Origin": req.headers.origin ?? "*", "Access-Control-Allow-Headers": "Crook-Client, Content-Type" };
    const answer = (body) => res.writeHead(200, { ...headers, "Content-Type": "application/json" }).end(JSON.stringify({ protocolVersion: 7, ...body }));
    if (req.method === "OPTIONS") return res.writeHead(204, headers).end();
    if (pathname === "/v3/cards" && search === "?fresh") m.fresh++;
    if (pathname === "/v3/cards") await sleep(m.delay);
    if (pathname === "/v3/cards") return answer({ crookVersion: m.version, items: m.items, pressed: m.pressed, reactions: m.reactions });
    if (pathname === "/v3/machines") return answer({ machines: machines.map((o) => ({ name: o.name, url: o.url })) });
    if (pathname === "/v3/assistant") {
      if (!m.assistant) return res.writeHead(404, { ...headers, "Content-Type": "application/json" }).end(JSON.stringify({ protocolVersion: 7, result: "error", message: "no request" }));
      if (req.method === "GET") { m.assistantReads = (m.assistantReads ?? 0) + 1; await sleep(m.assistantDelay ?? 0); }
      if (req.method === "POST") {
        let body = "";
        for await (const part of req) body += part;
        if (m.holds) return;
        const set = JSON.parse(body);
        if (set.mergeRepos?.includes("bad")) return res.writeHead(400, { ...headers, "Content-Type": "application/json" }).end(JSON.stringify({ protocolVersion: 7, result: "error", message: '"bad" is no repo' }));
        m.assistant.setting = { ...m.assistant.setting, ...set, ...("instructions" in set && { changedAtMs: Date.now() }) };
      }
      return answer(m.assistant);
    }
    if (pathname === "/v3/web/register") {
      let body = "";
      for await (const part of req) body += part;
      const asked = JSON.parse(body);
      m.registrations.push(asked);
      if (m.old && asked.skipKinds) return res.writeHead(400, { ...headers, "Content-Type": "application/json" }).end(JSON.stringify({ protocolVersion: 7, result: "error", message: "unknown field" }));
      return answer({ result: "ok" });
    }
    if (pathname === "/v3/act") {
      let body = "";
      for await (const part of req) body += part;
      m.presses.push(JSON.parse(body));
      if (m.result.result === "ok") m.items = m.items.filter((i) => i.id !== m.presses.at(-1).item);
      return answer(m.result);
    }
    // Without its worker, but for a test of what needs one.
    const file = pathname === "/" ? "index.html" : pathname.slice(1);
    if ((file === "sw.js" && !m.worker) || !readdirSync(root).includes(file)) return res.writeHead(404).end();
    let data = readFileSync(new URL(file, root));
    if (file === "page.js") {
      data = data.toString().replace(/\bREAD_MS = 3000/, `READ_MS = ${READ_MS}`).replace("MACHINES_READ_MS = 30000", `MACHINES_READ_MS = ${READ_MS}`);
      assert.equal(data.split(`READ_MS = ${READ_MS}`).length, 3);
    }
    res.writeHead(200, { "Content-Type": TYPES[file.split(".").pop()], "Content-Security-Policy": POLICY }).end(data);
  });
  return new Promise((r) => m.server.listen(0, "127.0.0.1", () => { m.url = `http://127.0.0.1:${m.server.address().port}`; r(m); }));
}

const question = (pid, text, more = {}) => ({
  id: `${pid}-1:w1:turn`, agent: { name: `${pid}-1`, title: `Agent ${pid}`, harness: "claude-code", status: "idle", pid, turn: 1 }, source: "report", request: `${pid}-1:w1`, digest: "d",
  asks: [{ key: "a", kind: "question", text, actions: [], ...more }],
  actions: [{ id: "reply", label: "Reply", kind: "effect", input: "answers" }, { id: "dismiss", label: "Dismiss", kind: "effect" }],
});
const options = { options: [{ label: "Red" }, { label: "Blue" }] };

const card = (n) => `[...document.querySelectorAll(".card")].find((c) => c.querySelector("h2").innerText === "Agent ${n}")`;
const named = (n, label) => `[...${card(n)}.querySelectorAll("button")].find((b) => (b.innerText || b.ariaLabel).startsWith("${label}"))`;
const click = (n, label) => page.js(`${named(n, label)}.click()`);
const type = (n, text) => page.js(`(() => { const t = ${card(n)}.querySelector("textarea"); t.focus(); t.value = "${text}"; t.dispatchEvent(new Event("input", { bubbles: true })); })()`);
const context = (n) => page.js(`${card(n)}.querySelector("[data-part=context]").click()`);
const chosen = (n) => page.js(`[...${card(n)}.querySelectorAll("[aria-pressed=true]")].map((b) => b.innerText).join()`);
const top = (n) => page.js(`${card(n)}.getBoundingClientRect().top`);
const settle = () => sleep(600);

async function open(...items) {
  machines[0].items = items;
  page = await chrome.open(machines[0].url);
  await page.until(`document.querySelectorAll(".card").length === ${machines.reduce((n, m) => n + m.items.length, 0)} && /^[^…]+$/.test(document.querySelector("#machines").innerText)`);
}

if (!skip) {
  before(async () => { chrome = await openChrome(); });
  after(() => chrome.close());
  beforeEach(async () => { machines = [await machine("alder.example.ts.net")]; });
  afterEach(async () => {
    await page.close();
    for (const m of machines) { m.server.closeAllConnections(); m.server.close(); }
    assert.deepEqual(chrome.thrown.splice(0), []);
  });
}

test("every example card has each part of its golden layout, in order, but Jump, with the info in the first menu", { skip }, async () => {
  const lists = readdirSync(new URL("../../protocol/examples/", root)).filter((n) => n.startsWith("item-list"));
  for (const name of lists) {
    const { items } = json(`../../protocol/examples/${name}`);
    await open(...items);
    for (const { item, layout } of json(`../card-layout/${name.replace("item-list", "card-layout")}`)) {
      const at = items.findIndex((i) => i.id === item);
      const got = await page.js(`(() => {
        const c = [...document.querySelectorAll(".card")].find((c) => c.querySelector(".corner").innerHTML.includes("${item}"));
        const parts = (e) => [...e.querySelectorAll("[data-part]")].map((p) => p.dataset.part);
        return { corner: parts(c.querySelector(".corner")), info: c.querySelector("[data-part=react]")?.innerText.includes("What crook read") ?? false, asks: [...c.querySelectorAll(".ask")].map(parts), bottom: parts(c.querySelector(".bottom") ?? document.createElement("i")) };
      })()`);
      assert.ok(at >= 0);
      assert.deepEqual(got.corner, layout.corner.filter((id) => id !== "jump" && id !== "info"), `${name} ${item}`);
      assert.deepEqual(got.asks, layout.asks.map((a) => a.parts), `${name} ${item}`);
      assert.equal(got.info, layout.corner.includes("info"), `${name} ${item}`);
      if (layout.bottom.length > 0) assert.deepEqual(got.bottom, layout.bottom, `${name} ${item}`);
    }
    await page.close();
  }
  await open();
});

test("a suggestion fills the box in place of a choice, can be edited, and is sent as typed", { skip }, async () => {
  await open(question(1, "Which?", { ...options, suggestions: ["Green, as before"] }));
  await settle();
  const text = () => page.js(`${card(1)}.querySelector("textarea").value`);
  assert.match(await page.js(`${card(1)}.querySelector("[data-part=suggestions]").innerText`), /^Your assistant suggests\s+Green, as before$/);
  await click(1, "Red");
  await click(1, "Green");
  assert.deepEqual([await chosen(1), await text()], ["Green, as before", "Green, as before"]);
  await page.js(`window.held = ${card(1)}.querySelector("textarea").closest(".card")`);
  await type(1, "Green");
  assert.equal(await chosen(1), "");
  assert.equal(await page.js(`held === ${card(1)}`), true, "the box stays in place while it is typed in");
  await click(1, "Green");
  await click(1, "Green");
  assert.deepEqual([await chosen(1), await text()], ["", ""]);
  await click(1, "Green");
  await type(1, "");
  assert.equal(await chosen(1), "");
  await click(1, "Green");
  await click(1, "Blue");
  assert.deepEqual([await chosen(1), await text()], ["Blue", ""]);
  await click(1, "Green");
  assert.equal(machines[0].presses.length, 0);
  await settle();
  await click(1, "Send");
  await page.until(`!${card(1)}`);
  assert.deepEqual(machines[0].presses[0].answers, [{ ask: "a", text: "Green, as before" }]);
});

test("a card's own link shows in its corner", { skip }, async () => {
  const item = question(1, "Which?");
  item.actions.unshift({ id: "docs", label: "Docs", kind: "navigate", target: { url: "https://example.com/docs" } });
  await open(item);
  assert.equal(await page.js(`${card(1)}.querySelector(".corner a").href`), "https://example.com/docs");
});

test("an agent's text is never markup", { skip }, async () => {
  await open(question(1, "<img src=x onerror=alert(1)><b>bold</b>"));
  assert.equal(await page.js(`${card(1)}.querySelectorAll("img, b").length`), 0);
  assert.match(await page.js(`${card(1)}.innerText`), /<b>bold<\/b>/);
});

test("a press copies what a text has in backticks and opens its links, but not one that ends a selection or lands on a text that moved", { skip }, async () => {
  const text = "Run `gh auth login --web`, then open https://example.com/a.\nThen `x`";
  await open(question(1, text));
  await settle();
  await page.js(`window.copied = []; navigator.clipboard.writeText = async (t) => { copied.push(t); }`);
  const piece = (tag) => `${card(1)}.querySelector(".text ${tag}")`;
  assert.equal(await page.js(`${card(1)}.querySelector(".text").textContent`), text);
  assert.deepEqual(await page.js(`(() => { const a = ${piece("a")}; return [a.href, a.target, a.rel]; })()`), ["https://example.com/a", "_blank", "noopener noreferrer"]);
  const press = (tag) => page.js(`${piece(tag)}.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, detail: 1 }))`);
  await press(".copy");
  assert.deepEqual(await page.js("copied"), ["gh auth login --web"]);
  assert.equal(await page.js(`${piece(".copy")}.title`), "Copied");
  await page.js(`getSelection().selectAllChildren(${piece(".copy")})`);
  await press(".copy");
  assert.deepEqual(await page.js("copied"), ["gh auth login --web"]);
  await page.js("getSelection().removeAllRanges()");
  machines[0].items = [question(1, `One more line.\n${text}`)];
  await page.until(`${card(1)}.innerText.includes("One more line")`);
  await press(".copy");
  assert.equal(await press("a"), false);
  assert.deepEqual(await page.js("copied"), ["gh auth login --web"]);
  machines[0].items = [question(1, "Run `make test`")];
  await page.until(`${card(1)}.innerText.includes("make test")`);
  await settle();
  machines[0].items = [question(1, "Run `make deploy`")];
  await page.until(`${card(1)}.innerText.includes("make deploy")`);
  await press(".copy");
  assert.deepEqual(await page.js("copied"), ["gh auth login --web"]);
  await settle();
  await page.js("navigator.clipboard.writeText = async () => { throw new Error('no'); }");
  await press(".copy");
  await page.until(`${piece(".copy")}.className === "copy failed"`);
});

test("Context shows the agent's whole message as text, between the header and the asks, and is open again when it repeats its asks", { skip }, async () => {
  const said = "<b>Red</b> is louder.\n\nWhich?";
  await open({ ...question(1, "Which?", options), context: said }, question(2, "Second?"));
  const unread = `${card(2)}.querySelector(".context")?.innerText`, quiet = (n) => page.js(`${card(n)}.querySelector("[data-part=context]").classList.contains("quiet")`);
  assert.deepEqual([await quiet(1), await quiet(2)], [false, true]);
  await context(2);
  assert.match(await page.js(unread), /can't tell/);
  machines[0].items = [machines[0].items[0], { ...question(2, "Second?"), contextRead: true }];
  await page.until(`${unread}.includes("nothing more")`);
  await context(2);
  const text = `${card(1)}.querySelector(".context")?.innerText`, red = `${named(1, "Red")}.getBoundingClientRect().top`;
  await context(1);
  assert.equal(await page.js(text), said);
  const edge = (of, side) => page.js(`${card(1)}.querySelector("${of}").getBoundingClientRect().${side}`);
  assert.ok(await edge("header", "bottom") <= await edge(".context", "top"));
  assert.ok(await edge(".context", "bottom") <= await page.js(red));
  await click(1, "Red");
  assert.equal(await chosen(1), "", "a press just after the context moved the asks does nothing");
  await settle();
  await click(1, "Red");
  assert.equal(await chosen(1), "Red");
  machines[0].items = [question(2, "Second?")];
  await page.until(`!${card(1)}`);
  machines[0].items = [{ ...question(1, "Which?", options), id: "1-1:w3:turn", context: `${said} Still.` }, question(2, "Second?")];
  await page.until(`${text} === ${JSON.stringify(`${said} Still.`)}`);
  await context(1);
  assert.equal(await page.js(`Boolean(${card(1)}.querySelector(".context"))`), false);
});

test("Context is formatted, its code copies, its links open, and none of it is markup", { skip }, async () => {
  const said = "## Found\n**Two** ways, see [the docs](https://example.com/docs) <b>x</b>:\n- run `make a`\n  1. or\n\n```sh\nmake `b`\n  c\n```\n\n| A | B |\n|--|--|\n| 1 | https://example.com/t |\n[no](javascript:alert(1))";
  await open({ ...question(1, "Which?", options), context: said });
  await context(1);
  await settle();
  await page.js(`window.copied = []; navigator.clipboard.writeText = async (t) => { copied.push(t); }`);
  const all = (tag, of) => page.js(`[...${card(1)}.querySelectorAll(".context ${tag}")].map((e) => e.${of})`);
  assert.deepEqual([await all("h3", "textContent"), await all("strong", "textContent"), await all("b, script", "textContent")], [["Found"], ["Two"], []]);
  assert.deepEqual(await all("a", "href"), ["https://example.com/docs", "https://example.com/t"]);
  assert.deepEqual(await all(".item", "innerText.replaceAll('\\n', '')"), ["• run `make a`", "1. or"]);
  assert.deepEqual(await all("pre", "textContent"), ["make `b`\n  c", "A   | B\n--- | ---------------------\n1   | https://example.com/t"]);
  await page.js(`${card(1)}.querySelectorAll(".context .copy, .context .command button").forEach((b) => b.click())`);
  assert.deepEqual(await page.js("copied"), ["make a", "make `b`\n  c"]);
});

test("the last answer given to a question is the one sent", { skip }, async () => {
  await open(question(1, "Which?", options));
  await settle();
  await click(1, "Red");
  await type(1, "neither");
  assert.equal(await chosen(1), "");
  await click(1, "Blue");
  assert.equal(await page.js(`${card(1)}.querySelector("textarea").value`), "");
  await settle();
  await click(1, "Send");
  await page.until(`document.querySelectorAll(".card").length === 0`);
  assert.deepEqual(machines[0].presses, [{ item: "1-1:w1:turn", action: "reply", answers: [{ ask: "a", options: ["Blue"] }] }]);
});

test("typing in a merge's box takes its tick off, and ticking it again empties the box", { skip }, async () => {
  const item = question(1, "Merge it", { kind: "merge", actions: [{ id: "merge", label: "Merge", kind: "effect", tick: true }] });
  await open(item);
  await type(1, "not yet");
  assert.equal(await page.js(`${card(1)}.querySelector("input").checked`), false);
  await page.js(`${card(1)}.querySelector("input").click()`);
  assert.equal(await page.js(`${card(1)}.querySelector("textarea").value`), "");
  assert.equal(await page.js(`${card(1)}.querySelector(".send").innerText`), "Merge 1");
});

test("a button that a change of its card moved ignores a press at first", { skip }, async () => {
  await open(question(1, "Which?", options));
  await settle();
  await page.js(`new MutationObserver(() => { if (!window.early && ${card(1)}?.innerText.includes("more")) { window.early = true; setTimeout(() => ${named(1, "Red")}.click(), 50); } }).observe(document.querySelector("#cards"), { childList: true, subtree: true })`);
  machines[0].items = [question(1, "Which?\nmore\nmore", options)];
  await page.until("window.early");
  await settle();
  assert.equal(await chosen(1), "");
  await click(1, "Red");
  assert.equal(await chosen(1), "Red");
  assert.equal(await page.js("document.activeElement.tagName"), "BODY");
});

test("a control keeps the focus when its card is drawn again", { skip }, async () => {
  await open(question(1, "Which?", options));
  await settle();
  await page.js(`${named(1, "Blue")}.focus()`);
  await click(1, "Blue");
  assert.equal(await page.js("document.activeElement.innerText"), "Blue");
});

test("the cards beneath one that left by itself do not move until the list is dragged", { skip }, async () => {
  await open(question(1, "First?"), question(2, "Second?"));
  const was = await top(2);
  machines[0].items = [question(2, "Second?")];
  await page.until(`!${card(1)}`);
  assert.equal(await top(2), was);
  machines[0].items = [question(1, "Again?"), question(2, "Second?"), question(3, "Third?")];
  await page.until(`${card(3)}`);
  assert.equal(await top(2), was);
  assert.ok(await top(1) < was && await top(3) > was);
  machines[0].items = [question(2, "Second?")];
  await page.until(`!${card(1)}`);
  await page.js(`dispatchEvent(new Event("wheel"))`);
  assert.ok(await top(2) < was);
});

test("a card the operator puts away leaves no space", { skip }, async () => {
  await open(question(1, "First?"), question(2, "Second?"));
  const first = await top(1);
  await settle();
  await click(1, "Dismiss");
  await page.until(`!${card(1)}`);
  assert.equal(await top(2), first);
});

test("what is typed survives a restart, and shows as not sent when its card left meanwhile", { skip }, async () => {
  await open(question(1, "First?"), question(2, "Second?"));
  await type(1, "a long answer");
  await type(2, "another");
  await page.on("Page.navigate", { url: "about:blank" });
  machines[0].items = [question(1, "First?")];
  await page.on("Page.navigate", { url: machines[0].url });
  await page.until(`${card(1)}`);
  assert.equal(await page.js(`${card(1)}.querySelector("textarea").value`), "a long answer");
  assert.equal(await page.js(`${card(1)}.querySelector(".send").disabled`), false);
  assert.match(await page.js(`document.querySelector("#unsent").innerText`), /Agent 2[^]*not sent[^]*another/);
});

test("a press that failed says why on its card, after a restart too", { skip }, async () => {
  await open(question(1, "First?"));
  machines[0].result = { result: "failed", message: "the terminal is busy" };
  await settle();
  await click(1, "Dismiss");
  await page.until(`${card(1)}.innerText.includes("the terminal is busy")`);
  // Long enough that the page draws itself before its machine answers.
  machines[0].delay = 1500;
  await page.on("Page.navigate", { url: `${machines[0].url}/?again` });
  await sleep(1200);
  assert.equal(await page.js("document.querySelectorAll('.card').length"), 0);
  await page.until(`${card(1)}?.innerText.includes("the terminal is busy")`);
  assert.equal(await page.js(`document.querySelector("#unsent").innerText`), "");
});

test("a peer that comes while the page is open shows, and what is typed stays", { skip }, async () => {
  await open(question(1, "Mine?"));
  await type(1, "half an ans");
  await page.js("window.same = true");
  const peer = await machine("birch.example.ts.net");
  peer.items = [question(2, "Theirs?")];
  machines.push(peer);
  await page.until(`${card(2)}`);
  assert.equal(await page.js("window.same"), true);
  assert.equal(await page.js(`${card(1)}.querySelector("textarea").value`), "half an ans");
  machines.pop();
  await page.until(`!${card(2)}`);
  peer.server.closeAllConnections();
  peer.server.close();
});

test("a browser that refuses storage still shows cards and takes presses", { skip }, async () => {
  machines.push(await machine("birch.example.ts.net"));
  machines[1].items = [question(3, "Theirs?")];
  await open(question(1, "First?"));
  await page.on("Page.addScriptToEvaluateOnNewDocument", { source: `Storage.prototype.setItem = Storage.prototype.getItem = () => { throw new Error("refused"); }` });
  await page.on("Page.navigate", { url: `${machines[0].url}/?again` });
  await page.until(`${card(1)} && ${card(3)}`);
  await page.js("window.same = true");
  machines[0].items.push(question(2, "Second?"));
  await page.until(`${card(2)}`);
  await settle();
  await click(1, "Dismiss");
  await page.until(`!${card(1)}`);
  assert.equal(machines[0].presses.length, 1);
  assert.equal(await page.js("window.same"), true);
});

test("a press leaves what was typed for another ask as not sent", { skip }, async () => {
  await open(question(1, "First?"));
  await type(1, "keep me");
  await settle();
  await click(1, "Dismiss");
  await page.until(`document.querySelector("#unsent").innerText.includes("keep me")`);
});

test("Close terminal runs only once held, and not when its card is drawn again meanwhile", { skip }, async () => {
  const closing = (text) => {
    const item = question(1, text);
    item.actions.push({ id: "close", label: "Close terminal", kind: "effect" });
    return item;
  };
  await open(closing("Done"));
  await settle();
  const at = () => page.js(`(() => { ${named(1, "Close")}.scrollIntoView({ block: "center" }); const r = ${named(1, "Close")}.getBoundingClientRect(); return [r.x + 20, r.y + 10]; })()`);
  await page.mouse("mousePressed", ...await at());
  await sleep(100);
  await page.mouse("mouseReleased", ...await at());
  assert.deepEqual(await page.js(`[${named(1, "Close")}.dataset.hint, ${named(1, "Close")}.ariaLabel]`), ["Hold to close", "Close terminal"]);
  await page.mouse("mousePressed", ...await at());
  machines[0].items = [closing("Done, again")];
  await page.until(`${card(1)}.innerText.includes("again")`);
  await page.mouse("mouseReleased", ...await at());
  await sleep(800);
  assert.deepEqual(machines[0].presses, []);
  await page.mouse("mousePressed", ...await at());
  await page.until(`!${card(1)}`);
  assert.equal(machines[0].presses[0].action, "close");
});

test("two machines are one queue, and one that is down keeps its cards with their buttons off", { skip }, async () => {
  machines.push(await machine("birch.example.ts.net"));
  machines[1].items = [question(1, "Theirs?", options)];
  machines[1].items[0].agent.title = "Agent 2";
  // The first load learns of the peer.
  await open(question(1, "Mine?"));
  await settle();
  machines[1].down = true;
  await page.until(`${named(2, "Red")}.disabled`);
  assert.equal(await page.js(`${named(1, "Dismiss")}.disabled`), false);
  machines[1].down = false;
  await page.until(`!${named(2, "Red")}.disabled`);
  await click(2, "Red");
  await click(2, "Send");
  await page.until(`!${card(2)}`);
  assert.equal(machines[1].presses.length, 1);
  assert.equal(machines[0].presses.length, 0);
});

// Two machines with a card each, and the page opened again, as `meanwhile` left them.
async function reopen(meanwhile) {
  machines.push(await machine("birch.example.ts.net"));
  machines[1].items = [question(2, "Theirs?", options)];
  await open(question(1, "Mine?", options));
  await settle();
  await meanwhile();
  await page.on("Page.navigate", { url: `${machines[0].url}/?again` });
  await page.until(`location.search === "?again" && ${card(1)}`);
}

test("a machine that sleeps when the page is opened again has its last cards, with their time and their buttons off", { skip }, async () => {
  await reopen(() => { machines[1].down = true; });
  assert.equal(await page.js(`!!${card(2)}`), false);
  const first = await top(1);
  await page.until(`${card(2)}`);
  assert.equal(await top(1), first);
  assert.match(await page.js(`${card(2)}.innerText`), /birch · as of \d[^]*Theirs\?[^]*may have changed/);
  assert.equal(await page.js(`[${named(2, "Red")}, ${named(2, "Dismiss")}].every((b) => b.disabled)`), true);
  await page.js(`document.querySelector("#machines").click()`);
  assert.match(await page.js(`document.querySelectorAll("#machine-list > li")[1].innerText`), /○[^]*birch[^]*not reached · last answered \d/);
  await type(2, "for later");
  machines[1].down = false;
  await page.until(`!${named(2, "Red")}.disabled`);
  assert.doesNotMatch(await page.js(`${card(2)}.innerText`), /as of|may have changed/);
  assert.equal(await page.js(`${card(2)}.querySelector("textarea").value`), "for later");
});

test("a saved card that its machine no longer has goes once that answers", { skip }, async () => {
  await reopen(() => { machines[1].down = true; });
  await page.until(`${card(2)}`);
  machines[1].items = [];
  machines[1].down = false;
  await page.until(`!${card(2)}`);
});

test("a tapped notification of a machine that sleeps leaves a note, on a later visit too, until it answers with the card", { skip }, async () => {
  machines.push(await machine("birch.example.ts.net"));
  machines[1].down = true;
  const note = `document.querySelector("#said").innerText.includes("birch sent the notification you tapped")`;
  page = await chrome.open(`${machines[0].url}/#${encodeURIComponent("birch.example.ts.net/7-1")}`);
  await page.until(note);
  await page.on("Page.navigate", { url: `${machines[0].url}/?again` });
  await page.until(`location.search === "?again" && ${note}`);
  machines[1].items = [question(7, "Which?")];
  machines[1].down = false;
  await page.until(`${card(7)} && !${note}`);
  assert.equal(await page.js(`localStorage.getItem("crook.tapped")`), "{}");
});

test("a dismissed note of a tapped notification stays away when the page is loaded again", { skip }, async () => {
  machines.push(await machine("birch.example.ts.net"));
  machines[1].down = true;
  page = await chrome.open(`${machines[0].url}/#${encodeURIComponent("birch.example.ts.net/7-1")}`);
  await page.until(`document.querySelector("#said .note")`);
  await page.js(`document.querySelector("#said button").click()`);
  assert.equal(await page.js(`document.querySelector("#said").innerText`), "");
  await page.js(`window.before = true`);
  await page.on("Page.reload");
  await page.until(`!window.before && document.querySelector("#trouble .error")`);
  await sleep(3500);
  assert.equal(await page.js(`document.querySelector("#said").innerText`), "");
});

test("a notification tapped while the page is open has its machine read at once", { skip }, async () => {
  machines[0].worker = true;
  await open(question(7, "Which?"));
  await page.until(`navigator.serviceWorker.ready.then(() => navigator.serviceWorker.onmessage !== null)`);
  const before = machines[0].fresh;
  await page.js(`navigator.serviceWorker.dispatchEvent(new MessageEvent("message", { data: { agent: "alder.example.ts.net/7-1" } }))`);
  await page.until(`localStorage.getItem("crook.tapped") === "{}" && ${card(7)}.classList.contains("found")`);
  assert.equal(machines[0].fresh, before + 1);
});

test("the page in front closes the notifications of machines that answer, and that of one that sleeps once it does", { skip }, async () => {
  machines[0].worker = true;
  machines.push(await machine("birch.example.ts.net"));
  await open();
  machines[1].down = true;
  await page.on("Emulation.setFocusEmulationEnabled", { enabled: true });
  await page.allow("notifications");
  await page.until(`document.querySelector("#machines").innerText.includes("○birch")`);
  await page.js(`navigator.serviceWorker.ready.then((w) => Promise.all(JSON.parse(localStorage.getItem("crook.machines")).map(({ name: machine }) => w.showNotification(machine, { tag: machine, data: { machine, agent: machine + "/7-1", card: machine + "/7-1:w1:turn", at: Date.now() } }))))`);
  const left = `navigator.serviceWorker.ready.then((w) => w.getNotifications()).then((all) => all.map((n) => n.title).join())`;
  await page.until(`${left}.then((t) => t === "birch.example.ts.net")`);
  await sleep(1200);
  assert.equal(await page.js(left), "birch.example.ts.net");
  await page.js(`document.querySelector("[data-tab=settings]").click()`);
  machines[1].items = [question(7, "Which?")];
  machines[1].down = false;
  await page.until(`!!${card(7)}`);
  await sleep(1200);
  assert.equal(await page.js(left), "birch.example.ts.net");
  await page.js(`document.querySelector("[data-tab=inbox]").click()`);
  await page.until(`${left}.then((t) => t === "")`);
  assert.ok(await page.js(`!!${card(7)}`));
});

test("a card answered or snoozed just before its machine slept is not shown again", { skip }, async () => {
  await reopen(async () => {
    machines[1].items.push(question(3, "Snoozed?"));
    await page.until(`${card(3)}`);
    await settle();
    await page.js(`(() => { const s = ${card(3)}.querySelector("select[aria-label=Snooze]"); s.value = "1h"; s.dispatchEvent(new Event("change")); })()`);
    await click(2, "Dismiss");
    await page.until(`!${card(2)}`);
    machines[1].down = true;
  });
  await page.until(`document.querySelector("#snoozed").innerText.includes("Snoozed (1)")`);
  assert.equal(await page.js(`document.querySelectorAll(".card").length`), 1);
});

test("the snoozed cards say when each returns, the soonest first, and one snoozed until the morning returns then", { skip }, async () => {
  await open(question(1, "First?"), question(2, "Second?"));
  const snooze = (n, option) => page.js(`(() => { const s = ${card(n)}.querySelector("select[aria-label=Snooze]"); s.value = ${option}; s.dispatchEvent(new Event("change")); })()`);
  // Noon, so that an hour ends today and the morning is tomorrow's.
  await page.js(`(() => { const now = Date.now, noon = new Date().setHours(12, 0, 0, 0) - now(); Date.now = () => now() + noon + (window.ahead ?? 0); })()`);
  await snooze(1, `[...s.options].find((o) => o.value.startsWith("Until")).value`);
  await snooze(2, `"1h"`);
  const rows = await page.js(`[...document.querySelectorAll("#snoozed-cards li")].map((li) => li.textContent)`);
  assert.equal(rows.length, 2);
  assert.match(rows[0], /^Agent 2.*Until 1:00/);
  assert.match(rows[1], /^Agent 1.*Until .*9:00/);
  await page.js(`window.ahead = 20 * 3600000`);
  await page.until(`${card(2)}`);
  assert.equal(await page.js(`Boolean(${card(1)})`), false);
  await page.js(`window.ahead = 22 * 3600000`);
  await page.until(`${card(1)} && document.querySelector("#snoozed").hidden`);
});

test("a machine that is no longer a peer leaves no saved cards", { skip }, async () => {
  await reopen(() => {});
  assert.equal(await page.js(`Object.keys(localStorage).filter((k) => k.startsWith("crook.list.")).length`), 2);
  const [peer] = machines.splice(1);
  await page.until(`!localStorage.getItem("crook.list.birch.example.ts.net")`);
  peer.server.closeAllConnections();
  peer.server.close();
});

test("what is typed, and a snooze, are kept before the saved cards where storage is short", { skip }, async () => {
  await open(question(1, "x".repeat(2000)));
  await page.js(`(() => {
    const set = Storage.prototype.setItem;
    Storage.prototype.setItem = function (key, value) {
      const others = Object.entries(this).reduce((n, [k, v]) => n + (k === key ? 0 : v.length), 0);
      if (others + value.length > 4000) throw new Error("full");
      set.call(this, key, value);
    };
  })()`);
  await type(1, "keep me");
  assert.match(await page.js(`localStorage.getItem("crook.filled")`), /keep me/);
  assert.equal(await page.js(`localStorage.getItem("crook.list.alder.example.ts.net")`), null);
  await page.js(`localStorage.setItem("crook.filled", "{}"); localStorage.setItem("crook.list.alder.example.ts.net", "x".repeat(3900 - Object.values(localStorage).join("").length))`);
  await page.js(`(() => { const s = ${card(1)}.querySelector("select[aria-label=Snooze]"); s.value = "1h"; s.dispatchEvent(new Event("change")); })()`);
  assert.match(await page.js(`localStorage.getItem("crook.snoozes")`), /until/);
});

test("an empty inbox says that nothing waits only once every machine has answered", { skip }, async () => {
  machines.push(await machine("birch.example.ts.net"));
  await open();
  await page.until(`document.querySelector("#empty").innerText.includes("There are no messages for you")`);
  machines[1].down = true;
  await page.until(`document.querySelector("#empty").innerText.includes("Cards may be missing: 1 of 2")`);
});

test("Machines says how each machine is doing, and what to do about one that fails", { skip }, async () => {
  machines.push(await machine("birch.example.ts.net"));
  await open();
  await page.js(`document.querySelector("#machines").click()`);
  const row = (n) => `document.querySelectorAll("#machine-list > li")[${n}]`;
  const says = (n, text) => page.until(`${row(n)}.textContent.includes("${text}")`);
  await says(1, "crook 1.2.3");
  assert.match(await page.js(`${row(1)}.innerText`), /birch[^]*answered · last answered/);
  assert.equal(await page.js(`${row(1)}.querySelector(".error")`), null);
  machines[1].refuses = true;
  await says(1, "it is up, but its crook does not answer this page");
  await says(1, "crook self-upgrade");
  assert.match(await page.js(`document.querySelector("#trouble").innerText`), /birch: it is up/);
  machines[1].refuses = false;
  machines[1].down = true;
  await says(1, "nothing answers there");
  machines[0].down = true;
  await says(1, "likely on this device");
  machines[0].down = machines[1].down = false;
  await page.until(`!document.querySelector("#machine-list .error")`);
});

test("Try now reads a machine at once, and keeps the focus", { skip }, async () => {
  await open();
  await page.js(`document.querySelector("#machines").click()`);
  const again = `document.querySelector("#machine-list button")`;
  await page.until(`${again}?.innerText === "Try now" && document.querySelector("#machine-list").innerText.includes("last answered")`);
  machines[0].delay = 400;
  await page.js(`${again}.focus(); ${again}.click()`);
  assert.equal(await page.js(`${again}.innerText`), "Trying…");
  assert.equal(await page.js(`document.activeElement === ${again}`), true);
  await page.until(`${again}.innerText === "Try now"`);
  assert.equal(await page.js(`document.activeElement === ${again}`), true);
});

test("a clock that moves on leaves the commands of a machine that fails in place", { skip }, async () => {
  machines.push(await machine("birch.example.ts.net"));
  await open();
  await page.js(`document.querySelector("#machines").click()`);
  machines[1].refuses = true;
  await page.until(`document.querySelector("#machine-list pre")`);
  await page.js(`window.was = document.querySelector("#machine-list pre"); const now = Date.now; Date.now = () => now() + 120000`);
  const time = await page.js(`document.querySelector("#machine-list .at").textContent`);
  await page.until(`document.querySelector("#machine-list .at").textContent !== "${time}"`);
  assert.equal(await page.js(`window.was.isConnected`), true);
});

test("each machine learns what can wait, and one with an older crook sends everything until it is updated", { skip }, async () => {
  machines.push(Object.assign(await machine("birch.example.ts.net"), { old: true }));
  await open();
  const bytes = `new Uint8Array([4, 1]).buffer`;
  await page.on("Page.addScriptToEvaluateOnNewDocument", { source: `{
    let made = null;
    const pushManager = {
      getSubscription: async () => made,
      subscribe: async (options) => (made = { options, unsubscribe: async () => { made = null; }, toJSON: () => ({ endpoint: "https://push.example.com/x", keys: { p256dh: "AQID", auth: "AQID" } }) }),
    };
    const worker = { pushManager, getNotifications: async () => [] };
    Object.defineProperty(navigator, "serviceWorker", { value: { register: async () => worker, ready: Promise.resolve(worker) } });
    window.PushManager = class {};
    window.Notification = { permission: "granted", requestPermission: async () => "granted" };
  }` });
  await page.on("Page.reload");
  const box = (label) => `[...document.querySelectorAll("#settings label")].find((l) => l.innerText.startsWith("${label}"))?.querySelector("input")`;
  await page.until(`${box("Notify me")} && document.querySelector("#machines").innerText.includes("birch")`);
  await page.js(`document.querySelector("[data-tab=settings]").click()`);
  assert.equal(await page.js(`${box("Also when it can wait")}.checked`), true);
  await page.js(`${box("Notify me")}.click()`);
  const last = (m) => m.registrations.at(-1);
  const until = async (is) => { for (const end = Date.now() + 5000; !is(); await sleep(25)) assert.ok(Date.now() < end, `never came true: ${is}`); };
  await until(() => last(machines[0]) && last(machines[1]));
  assert.ok(machines.every((m) => !("skipKinds" in last(m))));

  await page.js(`${box("Also when it can wait")}.click()`);
  await until(() => last(machines[0]).skipKinds);
  await page.until(`document.querySelector("#settings").innerText.includes("birch: notifies of everything")`);
  assert.deepEqual(last(machines[0]).skipKinds.toSorted(), ["done", "limited", "merge"]);
  assert.ok(!("skipKinds" in last(machines[1])));
  assert.equal(await page.js(`document.querySelector("[data-tab=settings] .badge")`), null);

  Object.assign(machines[1], { old: false, version: "1.3.0" });
  await until(() => last(machines[1]).skipKinds);
  await page.until(`!document.querySelector("#settings").innerText.includes("birch")`);
});

test("one tab shows at a time, each as far down as it was left, and a tapped notification shows the inbox", { skip }, async () => {
  await open(...[1, 2, 3, 4, 5, 6, 7].map((n) => question(n, "Which?", options)));
  const shown = `[...document.querySelectorAll("main")].filter((m) => m.checkVisibility()).map((m) => m.id).join()`;
  const go = (tab) => page.js(`document.querySelector("[data-tab=${tab}]").click()`);
  assert.equal(await page.js(shown), "inbox");
  assert.match(await page.js(`document.querySelector("[data-tab=inbox]").innerText`), /7/);
  await page.js("scrollTo(0, 500)");
  await go("machines");
  assert.equal(await page.js(shown), "machine-panel");
  assert.equal(await page.js("scrollY"), 0);
  await go("settings");
  assert.equal(await page.js(shown), "settings");
  await go("inbox");
  assert.deepEqual([await page.js(shown), await page.js("scrollY")], ["inbox", 500]);
  await page.js("scrollTo(0, 0)");
  await go("settings");
  await page.on("Page.navigate", { url: `${machines[0].url}/?again#${encodeURIComponent("alder.example.ts.net/7-1")}` });
  await page.js(`document.querySelector("[data-tab=machines]")?.click()`);
  await page.until(`document.querySelectorAll(".card").length === 7`);
  await sleep(READ_MS * 3);
  await go("inbox");
  await page.until(`${card(7)}.classList.contains("found")`);
  const { y, height } = await page.js(`(({ y }) => ({ y, height: innerHeight }))(${card(7)}.getBoundingClientRect())`);
  assert.ok(y >= 0 && y < height, `${y}`);
});

test("a wide window has a card's context beside its asks, and a narrow one behind its button", { skip }, async () => {
  const said = "because\n".repeat(80);
  await open({ ...question(1, "Which?", options), context: said }, question(2, "Second?"));
  const context = (n) => `${card(n)}.querySelector(".context")`;
  assert.equal(await page.js(context(1)), null);
  await page.on("Emulation.setDeviceMetricsOverride", { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });
  await page.until(context(1));
  assert.equal(await page.js(`${context(1)}.getBoundingClientRect().left > ${card(1)}.querySelector(".main").getBoundingClientRect().right`), true);
  assert.equal(await page.js(context(2)), null);
  await settle();
  await page.js(`${context(1)}.scrollTo(0, 90)`);
  await click(1, "Red");
  assert.deepEqual([await chosen(1), await page.js(`${context(1)}.scrollTop`)], ["Red", 90]);
  machines[0].items = [machines[0].items[0], question(3, "Third?")];
  await page.until(`${card(3)} && !${card(2)}`);
  const third = await top(3);
  await page.js(`${context(1)}.dispatchEvent(new Event("wheel", { bubbles: true }))`);
  assert.equal(await top(3), third);
  await page.js(`${card(3)}.dispatchEvent(new Event("wheel", { bubbles: true }))`);
  assert.ok(await top(3) < third);
  await page.js(`${card(1)}.querySelector("[data-part=context]").click()`);
  assert.equal(await page.js(context(1)), null);
});

test("the page pops out to a window above the others and comes back, with what is typed and its presses", { skip }, async () => {
  await open(question(1, "Which?", options), question(2, "Second?"));
  await type(1, "half an answer");
  const pip = "documentPictureInPicture.window";
  const inPip = (code) => code.replaceAll("document.", `${pip}.document.`);
  await page.js(`document.querySelector("#pop-out").click()`);
  await page.until(`${pip} && ${inPip(card(1))}`);
  assert.equal(await page.js(`${pip}.document.compatMode`), "CSS1Compat");
  assert.equal(await page.js(`${inPip(card(1))}.querySelector("textarea").value`), "half an answer");
  assert.deepEqual(await page.js(`[document.querySelectorAll(".card").length, document.querySelector("#popped").hidden, ${pip}.document.querySelector("#pop-out").hidden]`), [0, false, true]);
  assert.equal(await page.js(`${pip}.getComputedStyle(${inPip(card(1))}).borderRadius`), "12px");
  await settle();
  await page.js(`${inPip(named(2, "Dismiss"))}.click()`);
  await page.until(`!${inPip(card(2))}`);
  assert.equal(machines[0].presses.length, 1);
  machines[0].items = [...machines[0].items, question(3, "Third?")];
  await page.until(inPip(card(3)));
  await page.js(`document.querySelector("#pop-in").click()`);
  await page.until(`!${pip} && ${card(1)} && ${card(3)}`);
  assert.deepEqual(await page.js(`[${card(1)}.querySelector("textarea").value, document.querySelector("#popped").hidden, document.querySelector("#pop-out").hidden]`), ["half an answer", true, false]);
  machines[0].items = [question(4, "Fourth?")];
  await page.until(card(4));
  await page.js(`document.querySelector("#pop-out").click()`);
  await page.until(`${pip} && ${inPip(card(4))}`);
});

test("a second press on Pop out leaves the page in one window, and its cards close up there with no pointer over it", { skip }, async () => {
  await open(question(1, "Which?"), question(2, "Second?"));
  const pip = "documentPictureInPicture.window";
  await page.js(`window.popOut = document.querySelector("#pop-out"); popOut.click()`);
  await page.js(`popOut.click()`);
  await sleep(500);
  const at = (n) => `${pip}.document.querySelectorAll(".card")[${n}]`;
  assert.deepEqual(await page.js(`[${pip}.document.querySelectorAll(".card").length, document.querySelectorAll(".card").length, document.querySelector("#popped").hidden]`), [2, 0, false]);
  const first = await page.js(`${at(0)}.getBoundingClientRect().top`);
  machines[0].items = [question(2, "Second?")];
  await page.until(`${pip}.document.querySelectorAll(".card").length === 1 && ${at(0)}.getBoundingClientRect().top === ${first}`);
  await page.js(`${pip}.document.querySelector("[data-tab=settings]").click()`);
});

test("a card that left the pop-out keeps its space while the pointer is over it, also when the tab it came from is shown", { skip }, async () => {
  await open(question(1, "Which?"), question(2, "Second?"));
  const pip = "documentPictureInPicture.window";
  await page.js(`document.querySelector("#pop-out").click()`);
  await page.until(`${pip}?.document.querySelectorAll(".card").length === 2`);
  await page.mouseInPopOut(100, 100);
  await page.until(`${pip}.document.documentElement.matches(":hover")`);
  machines[0].items = [question(2, "Second?")];
  await page.until(`${pip}.document.querySelectorAll(".card").length === 1`);
  const spaces = () => page.js(`${pip}.document.querySelectorAll(".space").length`);
  await sleep(1500);
  assert.equal(await spaces(), 1);
  await page.js(`document.dispatchEvent(new Event("visibilitychange"))`);
  await sleep(1500);
  assert.equal(await spaces(), 1);
});

test("the pop-out has notifications turned on from the page, where the browser would ask", { skip }, async () => {
  await open();
  await page.on("Page.addScriptToEvaluateOnNewDocument", { source: `
    const worker = { pushManager: { getSubscription: async () => null }, getNotifications: async () => [] };
    Object.defineProperty(navigator, "serviceWorker", { value: { register: async () => worker, ready: Promise.resolve(worker) } });
    window.PushManager = class {};
    window.Notification = { permission: "default" };` });
  await page.on("Page.reload");
  const box = (root) => `${root}.document.querySelector("#settings input[type=checkbox]")`, pip = "documentPictureInPicture.window";
  await page.until(box("window"));
  await page.js(`document.querySelector("#pop-out").click()`);
  await page.until(`${pip}?.document.querySelector("#settings")`);
  await page.js(`${pip}.document.querySelector("[data-tab=settings]").click()`);
  assert.match(await page.js(`${pip}.document.querySelector("#settings").innerText`), /To turn on notifications, first close this window/);
  assert.equal(await page.js(box(pip)), null);
  await page.js(`${pip}.close()`);
  await page.until(box("window"));
});

test("a browser that can't keep a window above the others offers no pop-out", { skip }, async () => {
  machines[0].items = [];
  page = await chrome.open("about:blank");
  await page.on("Page.addScriptToEvaluateOnNewDocument", { source: "delete window.documentPictureInPicture" });
  await page.on("Page.navigate", { url: machines[0].url });
  await page.until(`document.querySelector("#tabs button")`);
  assert.equal(await page.js(`document.querySelector("#pop-out").hidden`), true);
  await page.js(`document.querySelector("[data-tab=settings]").click()`);
  assert.doesNotMatch(await page.js(`document.querySelector("#settings").innerText`), /Pop out/);
});

test("Settings offers to install the page as an app, by the browser's own offer where it makes one", { skip }, async () => {
  await open();
  await page.js(`document.querySelector("[data-tab=settings]").click()`);
  const install = `[...document.querySelectorAll("#settings button")].find((b) => b.innerText === "Install Crook")`;
  assert.equal(await page.js(`Boolean(${install})`), false);
  await page.js(`dispatchEvent(Object.assign(new Event("beforeinstallprompt", { cancelable: true }), { prompt() { window.prompted = true; } }))`);
  await page.js(`${install}.click()`);
  assert.deepEqual(await page.js(`[window.prompted, Boolean(${install})]`), [true, false]);
});

test("the assistant is one setting on every machine, and shows what it did on each", { skip }, async () => {
  const example = json("../../protocol/examples/assistant-state.json");
  const [did, left] = example.acts;
  machines.push(await machine("birch.example.ts.net"), await machine("cedar.example.ts.net"));
  const [alder, birch] = machines;
  const off = { on: false, instructions: "", mergeRepos: [], changedAtMs: 0 };
  alder.assistant = { setting: off, acts: [left] };
  birch.assistant = { setting: off, acts: [{ ...did, did: "<b>readTurn</b>" }] };
  await open();
  await page.js(`document.querySelector("[data-tab=assistant]").click()`);
  const lines = `document.querySelector("#assistant-machines").innerText`;
  await page.until(`${lines} === "alder: off\\nbirch: off\\ncedar: its crook has no assistant yet; run crook self-upgrade there"`);
  const acts = await page.js(`[...document.querySelectorAll("#acts > li")].map((li) => li.innerText)`);
  assert.match(acts[0], /Fix the parser · birch[^]*parseTurn or readTurn[^]*<b>readTurn<\/b>[^]*You left naming to me/);
  assert.match(acts[1], /New landing page · alder[^]*Left for you[^]*A product choice/);

  const fill = (id, text) => page.js(`(() => { const t = document.querySelector("#assistant-${id}"); t.focus(); t.value = "${text}"; t.dispatchEvent(new Event("input", { bubbles: true })); })()`);
  const flip = () => page.js(`document.querySelector("#assistant-on").click()`);
  const save = `[...document.querySelectorAll("#assistant button")].find((b) => b.innerText === "Save")`;
  await fill("instructions", "naming is yours");
  await fill("repos", "bad");
  await flip();
  await page.until(`document.querySelector("#assistant-error").innerText.includes("no repo") && !document.querySelector("#assistant-on").checked`);
  await fill("repos", "o/r o/s");
  await sleep(READ_MS * 3);
  assert.equal(await page.js(`document.querySelector("#assistant-repos").value`), "o/r o/s", "a read empties what is typed");
  await flip();
  await page.until(`${lines}.startsWith("alder: on\\nbirch: on")`);
  for (const m of [alder, birch]) assert.deepEqual({ ...m.assistant.setting, changedAtMs: 0 }, { on: true, instructions: "naming is yours", mergeRepos: ["o/r", "o/s"], changedAtMs: 0 });

  await fill("instructions", "nothing yet");
  await flip();
  await page.until(`${lines}.startsWith("alder: off\\nbirch: off")`);
  assert.equal(alder.assistant.setting.instructions, "naming is yours", "turning it off saves what is still being typed");
  assert.equal(await page.js(`document.querySelector("#assistant-instructions").value`), "nothing yet");
  await page.js(`${save}.click()`);
  await page.until(`${save}.checkVisibility() === false`);
  assert.equal(birch.assistant.setting.instructions, "nothing yet");

  // One that slept through a change wakes with the setting it had.
  birch.assistant.setting = { on: true, instructions: "all", mergeRepos: [], changedAtMs: 1 };
  await page.until(`${lines}.includes("birch: on, with other instructions") && document.querySelector("#assistant-on").checked && ${save}.checkVisibility()`);
  await fill("instructions", "tests are yours ");
  await fill("repos", "o/r, o/s");
  // Turned off elsewhere since the page last read it.
  birch.assistant.setting.on = false;
  await page.js(`${save}.click()`);
  await page.until(`${lines}.startsWith("alder: off\\nbirch: off\\n") && !${save}.checkVisibility()`);
  assert.deepEqual([alder, birch].map((m) => m.assistant.setting.on), [false, false], "Save turned one on");
  await flip();
  await page.until(`${lines}.startsWith("alder: on\\nbirch: on")`);
  alder.assistant.setting = { ...alder.assistant.setting, instructions: "set elsewhere", changedAtMs: Date.now() + 1000 };
  await page.until(`document.querySelector("#assistant-instructions").value === "set elsewhere"`);

  // Off leaves each its words, and those shown stay the last ones written.
  birch.assistant.setting = { ...birch.assistant.setting, instructions: "older and wider", changedAtMs: 1 };
  await page.until(`${lines}.includes("birch: on, with other")`);
  await flip();
  await page.until(`${lines}.startsWith("alder: off\\nbirch: off, with other")`);
  await flip();
  await page.until(`${lines}.startsWith("alder: on\\nbirch: on\\n")`);
  assert.equal(birch.assistant.setting.instructions, "set elsewhere");

  // One that gives no answer holds up no turning off.
  await flip();
  await page.until(`${lines}.startsWith("alder: off\\nbirch: off")`);
  birch.holds = true;
  await flip();
  await page.until(`${lines}.startsWith("alder: on")`);
  await flip();
  await page.until(`${lines}.startsWith("alder: off")`);
  assert.equal(alder.assistant.setting.on, false);
});

test("how long a card waits for the assistant is one setting on every machine that has it", { skip }, async () => {
  machines.push(await machine("birch.example.ts.net"));
  const [alder, birch] = machines;
  const setting = { on: true, instructions: "all", mergeRepos: [], changedAtMs: 1 };
  alder.assistant = { setting: { ...setting, waitSeconds: 60 }, acts: [] };
  birch.assistant = { setting, acts: [] };
  await open();
  await page.js(`document.querySelector("[data-tab=assistant]").click()`);
  const wait = `document.querySelector("#assistant-wait")`, save = `[...document.querySelectorAll("#assistant button")].find((b) => b.innerText === "Save")`;
  await page.until(`${wait}.value === "60" && ${wait}.checkVisibility() && !${save}.checkVisibility()`);
  await page.js(`(() => { const t = ${wait}; t.focus(); t.value = "90"; t.dispatchEvent(new Event("input", { bubbles: true })); })()`);
  await page.js(`${save}.click()`);
  await page.until(`${save}.checkVisibility() === false`);
  assert.equal(alder.assistant.setting.waitSeconds, 90);
  assert.ok(!("waitSeconds" in birch.assistant.setting), "a crook without the wait was sent one, which it refuses");
  const fill = (id, text) => page.js(`(() => { const t = document.querySelector("#assistant-${id}"); t.focus(); t.value = "${text}"; t.dispatchEvent(new Event("input", { bubbles: true })); })()`);
  await fill("wait", "700");
  await fill("instructions", "wider");
  await page.js(`${save}.click()`);
  await page.until(`document.querySelector("#assistant-error").innerText.includes("0 to 600")`);
  assert.equal(birch.assistant.setting.instructions, "all", "one machine took what another would refuse");
  await fill("wait", "90");
  // Set last on another machine than the words, while those are edited.
  birch.assistant.setting = { ...birch.assistant.setting, waitSeconds: 30, waitChangedAtMs: 5 };
  await page.until(`${wait}.value === "30" && document.querySelector("#assistant-machines").innerText.startsWith("alder: on, with another wait")`);
});

test("an assistant read that takes longer than the time between reads still counts", { skip }, async () => {
  await open();
  const [alder] = machines;
  alder.assistant = { setting: { on: true, instructions: "all", mergeRepos: [], changedAtMs: 1 }, acts: [] };
  await page.js(`document.querySelector("[data-tab=assistant]").click()`);
  const shown = `document.querySelector("#assistant-on").checked`;
  await page.until(shown);
  alder.assistantDelay = 3500;
  alder.assistant.setting.on = false;
  const reads = alder.assistantReads;
  for (let i = 0; alder.assistantReads === reads && i < 200; i++) await sleep(25);
  await page.until(`!${shown}`);
});

test("the assistant's form takes nothing before a machine has answered", { skip }, async () => {
  await open();
  machines[0].down = true;
  await page.js(`document.querySelector("[data-tab=assistant]").click()`);
  assert.ok(await page.js(`[...document.querySelectorAll("#assistant-form input, #assistant-form textarea")].every((f) => f.disabled)`));
});
