// The service worker, against a browser that never again lists a notification it
// is asked for right after it was shown, as Chrome on a Mac.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const code = readFileSync(new URL("../sw.js", import.meta.url), "utf8");

function worker() {
  const on = {}, badges = [];
  let shown = [];
  const registration = {
    getNotifications: async () => { shown = shown.filter((n) => n.stored); return [...shown]; },
    showNotification: async (title, { data }) => {
      const n = { title, data, stored: false, close: () => { shown = shown.filter((o) => o !== n); } };
      shown.push(n);
    },
  };
  const self = { addEventListener: (type, f) => { on[type] = f; }, registration, navigator: { setAppBadge: async (n) => { badges.push(n); } } };
  vm.runInNewContext(code, { self });
  const push = async (agent, title) => {
    let done;
    on.push({ data: { json: () => ({ title, body: "Which?", machine: "alder.example.ts.net", agent, card: `${agent}:w1:turn` }) }, waitUntil: (p) => { done = p; } });
    await done;
    for (const n of shown) n.stored = true;
  };
  return { push, badges, titles: () => shown.map((n) => n.title) };
}

test("each agent's latest notification stays listed, and the badge counts them", async () => {
  const w = worker();
  await w.push("7-1", "first");
  await w.push("8-1", "second");
  await w.push("7-1", "third");
  assert.deepEqual(w.titles(), ["second", "third"]);
  assert.deepEqual(w.badges, [1, 2, 2]);
});

test("pushes that overlap count each other's notifications", async () => {
  const w = worker();
  await Promise.all([w.push("7-1", "first"), w.push("8-1", "second")]);
  assert.equal(w.badges.at(-1), 2);
  await w.push("8-1", "third");
  assert.deepEqual(w.titles(), ["first", "third"]);
  assert.equal(w.badges.at(-1), 2);
});
