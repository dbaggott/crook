import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import {
  actArgs, actOutcome, agentMachines, badgeText, groupByAgent, kindColor, machineOf, messageColor, navigation, parseItemList, showCommand, statusColor,
} from "../inbox.js";

const examples = fileURLToPath(new URL("../../../protocol/examples/", import.meta.url));
const read = (name) => readFileSync(examples + name, "utf8");
const named = (prefix) => readdirSync(examples).filter((f) => f.startsWith(prefix) && f.endsWith(".json"));

const itemLists = named("item-list");
const actResults = named("act-result");

test("the protocol has examples to test against", () => {
  assert.ok(itemLists.length > 0);
  assert.ok(actResults.length > 0);
});

for (const file of itemLists) {
  test(`${file}: every item lands on one card under its agent`, () => {
    const items = parseItemList(read(file));
    const groups = groupByAgent([{ machine: null, items }]);
    assert.equal(groups.flatMap((g) => g.cards).length, items.length);
    assert.equal(new Set(groups.map((g) => g.key)).size, groups.length);
    for (const g of groups) {
      for (const c of g.cards) assert.equal(c.item.agent.address, g.agent.address);
    }
  });

  test(`${file}: agent actions once on the group, item actions on the card`, () => {
    const items = parseItemList(read(file));
    for (const g of groupByAgent([{ machine: null, items }])) {
      const own = items.filter((i) => i.agent.address === g.agent.address);
      assert.deepEqual(g.actions, own[0].actions.filter((a) => a.scope === "agent"));
      assert.ok(g.actions.every((a) => a.scope === "agent"));
      assert.equal(g.cards.length, own.length);
      for (const c of g.cards) {
        assert.deepEqual(c.actions, c.item.actions.filter((a) => a.scope === "item"));
      }
    }
  });
}

test("an agent's several asks are several cards under one group", () => {
  const items = parseItemList(read("item-list.json"));
  const g = groupByAgent([{ machine: null, items }]).find((g) => g.agent.address === "t12");
  assert.deepEqual(g.cards.map((c) => c.item.id), ["t12:48810:w9:90aecfa2", "t12:48810:w9:old-flag"]);
  assert.deepEqual(g.actions.map((a) => a.id), ["jump", "snooze-agent"]);
  assert.equal(g.actionItem, "t12:48810:w9:90aecfa2");
});

test("the same terminal id on two machines is two agents", () => {
  const items = parseItemList(read("item-list.json")).filter((i) => i.agent.address === "t8");
  const groups = groupByAgent([{ machine: null, items }, { machine: "vps", items }]);
  assert.deepEqual(groups.map((g) => g.key), ["t8", "vps/t8"]);
  assert.deepEqual(groups.map((g) => g.cards[0].key), ["t8:51234:22:blocked-b8140e27", "vps/t8:51234:22:blocked-b8140e27"]);
});

test("a list of another protocol version is refused", () => {
  assert.throws(() => parseItemList(JSON.stringify({ version: 2, items: [] })), /version 1/);
  assert.throws(() => parseItemList("not json"));
});

test("machines are those with an agent, by address", () => {
  const ms = agentMachines([
    { address: "t1", status: "idle" },
    { address: "t2", status: null },
    { address: "vps/t3", status: "blocked" },
    { address: "vps/t4", status: "done" },
    { address: "lab/t5" },
  ]);
  assert.deepEqual(ms, [null, "vps"]);
  assert.equal(machineOf("vps/t3"), "vps");
  assert.equal(machineOf("t3"), null);
});

test("Jump goes to the terminal as Herdr here names it; Open to the URL", () => {
  const jump = { id: "jump", kind: "navigate", scope: "agent", target: { terminal: "t2" } };
  assert.deepEqual(navigation(null, jump), { terminal: "t2" });
  assert.deepEqual(navigation("vps", jump), { terminal: "vps/t2" });
  const open = { id: "open", kind: "navigate", scope: "item", target: { url: "https://github.com/acme/api/pull/570" } };
  assert.deepEqual(navigation("vps", open), { url: "https://github.com/acme/api/pull/570" });
});

test("Jump focuses an agent a pane shows and peeks at one no pane shows", () => {
  const shown = [{ pane: "p1", terminal: "t2" }, { pane: "p2", terminal: "vps/t9" }, { pane: "p3", terminal: null, mod: "dnbg-inbox" }];
  assert.equal(showCommand("t2", shown), "agent.focus");
  assert.equal(showCommand("vps/t9", shown), "agent.focus");
  assert.equal(showCommand("t3", shown), "terminal.peek");
  assert.equal(showCommand("t9", shown), "terminal.peek");
});

test("a press passes text as --text and a duration as --for", () => {
  assert.deepEqual(actArgs("t2:6120:4:stopped-90686715", { id: "dismiss" }, null), ["act", "t2:6120:4:stopped-90686715", "dismiss"]);
  assert.deepEqual(actArgs("t2:6120:4:stopped-90686715", { id: "reply", input: "text" }, "go on"), ["act", "t2:6120:4:stopped-90686715", "reply", "--text", "go on"]);
  assert.deepEqual(actArgs("t2:6120:4:stopped-90686715", { id: "snooze", input: "duration" }, "15m"), ["act", "t2:6120:4:stopped-90686715", "snooze", "--for", "15m"]);
});

for (const file of actResults) {
  test(`${file}: stale refetches; any other result's message goes on the card with its result`, () => {
    const stdout = read(file);
    const { result, message } = JSON.parse(stdout);
    const outcome = actOutcome({ code: result === "error" ? 1 : 0, stdout, stderr: "" });
    if (result === "stale") {
      assert.deepEqual(outcome, { result: "stale", refetch: true, message: null });
    } else {
      assert.equal(outcome.result, result);
      assert.equal(outcome.message, message ?? null);
    }
  });
}

test("a message on an ok result is kept for the card", () => {
  const outcome = actOutcome({ code: 0, stdout: '{"version":1,"result":"ok","message":"queued"}', stderr: "" });
  assert.deepEqual(outcome, { result: "ok", refetch: true, message: "queued" });
});

test("an act that printed no result is an error showing what it said on stderr", () => {
  assert.deepEqual(actOutcome({ code: 2, stdout: "", stderr: "usage: ...\n" }), { result: "error", refetch: false, message: "usage: ..." });
  assert.deepEqual(actOutcome({ code: 1, stdout: "", stderr: "" }), { result: "error", refetch: false, message: "dnbg-inbox act exited 1" });
});

test("an act whose output is not a result object is an error showing what it said on stderr", () => {
  assert.deepEqual(actOutcome({ code: 1, stdout: "null", stderr: "broken\n" }), { result: "error", refetch: false, message: "broken" });
});

test("a result outside ok and stale is an error", () => {
  const outcome = actOutcome({ code: 1, stdout: '{"version":2,"result":"refused","message":"Not merged."}', stderr: "" });
  assert.deepEqual(outcome, { result: "error", refetch: false, message: "Not merged." });
});

test("a press's message is in the done color for ok and the blocked color otherwise", () => {
  const theme = { done: "green", blocked: "red" };
  assert.equal(messageColor(theme, "ok"), "green");
  assert.equal(messageColor(theme, "error"), "red");
  assert.equal(messageColor(theme, undefined), "red");
});

test("the badge is the item count, and null at zero", () => {
  assert.equal(badgeText(0), null);
  assert.equal(badgeText(1), "1");
  assert.equal(badgeText(12), "12");
  const items = parseItemList(read("item-list.json"));
  assert.equal(badgeText(groupByAgent([{ machine: null, items }]).flatMap((g) => g.cards).length), String(items.length));
});

test("an agent's status picks its theme color, error taking blocked's", () => {
  const theme = { blocked: "red", done: "green", unknown: "grey" };
  assert.equal(statusColor(theme, "done"), "green");
  assert.equal(statusColor(theme, "error"), "red");
  assert.equal(statusColor(theme, "working"), "grey");
});

test("a card's kind picks its theme color: blocked and error want attention, stopped is done", () => {
  const theme = { blocked: "red", done: "green", accent: "blue" };
  assert.equal(kindColor(theme, "blocked"), "red");
  assert.equal(kindColor(theme, "error"), "red");
  assert.equal(kindColor(theme, "stopped"), "green");
  for (const kind of ["question", "check", "merge"]) assert.equal(kindColor(theme, kind), "blue");
});
