import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { test } from "node:test";

import { PROTOCOL_VERSION, filledIn, sendOf, toCards } from "../inbox.js";
import { ICONS } from "../icons.js";
import { CAN_WAIT, actBody, allAnswered, anyOn, diagnose, health, listToSave, nextMorning, pressOutcome, readList, registration, savedList, seenSince, settledSince } from "../page.js";

const examples = new URL("../../../protocol/examples/", import.meta.url);
const read = (name) => readFileSync(new URL(name, examples), "utf8");

test("every example list reads", () => {
  for (const name of readdirSync(examples).filter((n) => n.startsWith("item-list"))) {
    assert.ok(readList(200, read(name)).items.length > 0, name);
  }
  assert.ok(readList(200, read("item-list.pressed.json")).pressed.length > 0);
});

test("a list is saved again once it changed, or its time is a minute old", () => {
  const list = readList(200, read("item-list.pressed.json")), was = listToSave(undefined, list, 1000);
  assert.equal(was.at, 1000);
  assert.deepEqual(savedList(JSON.parse(JSON.stringify(was))), was);
  assert.equal(listToSave(was, structuredClone(list), 2000), was);
  assert.equal(listToSave(was, list, 61000).at, 61000);
  assert.deepEqual(listToSave(was, { ...list, items: [] }, 2000).items, []);
});

test("a saved list of another protocol version is not read", () => {
  const list = listToSave(undefined, readList(200, read("item-list.pressed.json")), 1000);
  assert.equal(savedList({ ...list, protocolVersion: PROTOCOL_VERSION + 1 }), null);
  assert.equal(savedList(null), null);
});

test("an answer without a list says why", () => {
  assert.throws(() => readList(502, "Bad Gateway"), /not running/);
  assert.throws(() => readList(503, '{"result":"error","message":"the first list is not ready yet"}'), /not ready/);
  assert.throws(() => readList(200, JSON.stringify({ protocolVersion: PROTOCOL_VERSION + 1, items: [] })), /newer than this page/);
  assert.throws(() => readList(200, JSON.stringify({ protocolVersion: PROTOCOL_VERSION - 1, items: [] })), /older than this page/);
});

test("a press is the body that the server takes", () => {
  const expected = JSON.parse(read("act-request.several-merges.json"));
  const [card] = toCards([{ machine: "m", items: JSON.parse(read("item-list.several-merges.json")).items }]);
  const answers = filledIn(card, new Map(), new Map(), new Set());
  const body = actBody(card.item.id, { action: sendOf(card), answers });
  assert.deepEqual(Object.keys(body).sort(), Object.keys(expected).sort());
  assert.ok(body.answers.length > 0 && body.answers.every((a) => a.action && !("tick" in a)));
  assert.deepEqual(actBody("i", { ask: "a", action: { id: "x" }, text: "t" }), { item: "i", action: "x", ask: "a", text: "t" });
});

test("a press's answer is its outcome", () => {
  assert.equal(pressOutcome(200, read("act-result.json")).result, "ok");
  assert.equal(pressOutcome(200, read("act-result.stale.json")).result, "stale");
  assert.match(pressOutcome(502, "").message, /502/);
});

test("nothing waits only once every machine has answered with all it has", () => {
  const machines = [{ name: "a" }, { name: "b" }], good = { at: 1, failures: 0, unread: null };
  assert.equal(allAnswered(machines, new Map([["a", good]])), false);
  assert.equal(allAnswered(machines, new Map([["a", good], ["b", { ...good, unread: "Herdr" }]])), false);
  assert.equal(allAnswered(machines, new Map([["a", good], ["b", { ...good, failures: 1 }]])), true);
  assert.equal(allAnswered(machines, new Map([["a", good], ["b", { ...good, failures: 2 }]])), false);
  assert.equal(health({ failures: 1 }).state, "connecting");
  assert.equal(health({ failures: 2, answers: false }).mark, "○");
  assert.equal(health({ failures: 2, answers: true }).mark, "!");
});

test("a machine that fails is told by what answered, here and elsewhere", () => {
  const two = [{ name: "a.ts.net" }, { name: "b.ts.net" }], up = { at: 1, failures: 0, error: null, answers: true, unread: null };
  const down = { failures: 2, error: null, answers: false }, of = (machines, a, b) => diagnose(machines.at(-1).name, machines, new Map([["a.ts.net", a], ["b.ts.net", b]]));
  const commands = (wrong) => wrong.steps.map((s) => s.command).filter(Boolean);
  assert.equal(of(two, up, up), null);
  assert.equal(of(two, up, { ...down, failures: 1 }), null);
  assert.equal(of(two, up, undefined), null);
  assert.equal(of(two, up, { ...up, unread: "could not read Herdr" }).text, "could not read Herdr");
  assert.equal(of(two, up, { failures: 2, error: "its crook is older", answers: true }).text, "its crook is older");
  const refuses = of(two, up, { ...down, answers: true });
  assert.match(refuses.text, /is up/);
  assert.deepEqual(commands(refuses), ["crook self-upgrade", "crook setup --phone", "crook peer ls"]);
  assert.match(of(two, up, down).text, /nothing answers there/);
  assert.match(of(two, down, down).text, /likely on this device/);
  assert.match(of(two, { ...up, failures: 1, answers: false }, down).text, /nothing answers there/);
  assert.match(of(two, undefined, down).text, /nothing answers there/);
  assert.deepEqual(commands(of(two.slice(0, 1), { ...down, answers: true })), ["crook setup --phone"]);
  assert.match(of(two.slice(0, 1), down).text, /or this device/);
});

test("only a read since a notification was shown can say that its card left", () => {
  const data = { machine: "m", card: "m/a", at: 10 }, reads = (at) => new Map([["m", { at }]]);
  assert.equal(settledSince(data, reads(9), []), false);
  assert.equal(settledSince(data, new Map(), []), false);
  assert.equal(settledSince(data, reads(11), [{ key: "m/a" }]), false);
  assert.equal(settledSince(data, reads(11), []), true);
  assert.equal(settledSince(undefined, reads(11), []), false);
});

test("a notification is seen once its machine was read after it, or is none of the page's", () => {
  const data = { machine: "m", at: 10 }, machines = [{ name: "m" }], reads = (at) => new Map([["m", { at }]]);
  assert.equal(seenSince(data, machines, new Map()), false);
  assert.equal(seenSince(data, machines, reads(undefined)), false);
  assert.equal(seenSince(data, machines, reads(9)), false);
  assert.equal(seenSince(data, machines, reads(11)), true);
  assert.equal(seenSince(data, [], new Map()), true);
  assert.equal(seenSince(null, machines, new Map()), true);
});

test("a registration carries the bytes in plain base64", () => {
  const got = registration("b", { endpoint: "e", keys: { p256dh: "-_8", auth: "AAA" } }, { d: "_-4" }, true, []);
  assert.deepEqual(got, { browser: "b", endpoint: "e", publicKey: "+/8=", auth: "AAA=", signingKey: "/+4=", quiet: true });
  assert.deepEqual(registration("b", { endpoint: "e", keys: { p256dh: "-_8", auth: "AAA" } }, { d: "_-4" }, true, CAN_WAIT).skipKinds.toSorted(), ["done", "limited", "merge"]);
});

test("a snooze until the morning ends when the clock next shows 9, also where it changes overnight", () => {
  const was = process.env.TZ;
  process.env.TZ = "America/New_York";
  try {
    const at = (...parts) => new Date(2026, ...parts).getTime(), HOUR = 3600000;
    assert.equal(nextMorning(at(5, 10, 2)), at(5, 10, 9));
    assert.equal(nextMorning(at(5, 10, 9)), at(5, 11, 9));
    assert.equal(nextMorning(at(5, 30, 20)), at(6, 1, 9));
    assert.equal(nextMorning(at(2, 7, 20)) - at(2, 7, 20), 12 * HOUR);
    assert.equal(nextMorning(at(9, 31, 20)) - at(9, 31, 20), 14 * HOUR);
  } finally {
    if (was === undefined) delete process.env.TZ;
    else process.env.TZ = was;
  }
});

test("an icon that the Herdr mod has too is the same drawing", () => {
  const mod = new URL("../../herdr-mod/", import.meta.url), have = readdirSync(mod);
  const shared = Object.keys(ICONS).filter((name) => have.includes(`${name}.svg`));
  assert.ok(shared.includes("snooze"));
  for (const name of shared) {
    const drawing = readFileSync(new URL(`${name}.svg`, mod), "utf8").replace(/^<svg[^>]*>|<\/svg>\s*$/g, "").replace(/\s*\n\s*/g, "");
    assert.equal(ICONS[name].replace(/> </g, "><"), drawing, name);
  }
});

test("one assistant that is on needs turning off, but not one that gives no answer while another does", () => {
  const a = (on, error) => ({ state: { setting: { on } }, error });
  assert.equal(anyOn([a(false), a(true), {}]), true);
  assert.equal(anyOn([a(false), a(true, "no answer")]), false);
  assert.equal(anyOn([a(true, "no answer"), { error: "no answer" }]), true);
});
