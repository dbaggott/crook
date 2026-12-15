import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import {
  aboveKey, actArgs, actionWeight, actOutcome, agentMachines, badgeText, bannerArgs, bannerGroup, bannerPlan, buttonBlock, groupByAgent, kindColor, machineOf, messageColor, navigation,
  listPlaces, liveKeys, movedBlocks, notifierFailure, notifierValue, openAction, orderActions, part, pruneMarks, subjectLine, panelState, panelsWithInbox, parseBannerList, parseItemList, showCommand, showShellCommand, statusColor, subjectRef, whereLine,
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

test("the badge is the item count up to nine, 9+ past it, and null at zero", () => {
  assert.equal(badgeText(0), null);
  assert.equal(badgeText(1), "1");
  assert.equal(badgeText(9), "9");
  assert.equal(badgeText(10), "9+");
  assert.equal(badgeText(120), "9+");
  const items = parseItemList(read("item-list.json"));
  assert.equal(badgeText(groupByAgent([{ machine: null, items }]).flatMap((g) => g.cards).length), String(items.length));
});

test("an agent's status picks its theme color, error taking blocked's", () => {
  const theme = { blocked: "red", done: "green", unknown: "grey" };
  assert.equal(statusColor(theme, "done"), "green");
  assert.equal(statusColor(theme, "error"), "red");
  assert.equal(statusColor(theme, "working"), "grey");
});

test("a card's kind picks its theme color: blocked and error are stuck, stopped recedes", () => {
  const theme = { blocked: "red", dim: "grey", accent: "blue" };
  assert.equal(kindColor(theme, "blocked"), "red");
  assert.equal(kindColor(theme, "error"), "red");
  assert.equal(kindColor(theme, "stopped"), "grey");
  for (const kind of ["question", "check", "merge"]) assert.equal(kindColor(theme, kind), "blue");
});

const plan = (delivered, seen, keys, active, seed = []) =>
  bannerPlan({ delivered: new Set(delivered.map(bannerGroup)), seen: new Set(seen), keys, seed: new Set(seed), active });

test("a card new while Herdr is not active gets a banner", () => {
  const p = plan([], ["a"], ["a", "b"], false);
  assert.deepEqual(p.post, ["b"]);
  assert.deepEqual(p.remove, []);
});

test("a card new while Herdr is active gets none, then or after switching away", () => {
  const p = plan([], ["a"], ["a", "b"], true);
  assert.deepEqual(p.post, []);
  assert.deepEqual(plan([], [...p.seen], ["a", "b"], false).post, []);
});

test("the first fetch posts nothing for the cards already there", () => {
  const p = plan([], [], ["a", "b"], false, ["a", "b"]);
  assert.deepEqual(p.post, []);
  assert.deepEqual([...p.seen], ["a", "b"]);
});

test("a machine answering for the first time posts nothing for its cards, while another's new card posts", () => {
  assert.deepEqual(plan([], ["a"], ["a", "b", "vps/c"], false, ["vps/c"]).post, ["b"]);
});

test("a banner whose card is gone is removed, and one whose card is there kept", () => {
  assert.deepEqual(plan(["a", "b"], ["a", "b"], ["b"], false).remove, [bannerGroup("a")]);
});

test("on the first fetch, a banner from an earlier run whose card is gone is removed", () => {
  const p = plan(["gone", "kept"], [], ["kept"], false, ["kept"]);
  assert.deepEqual(p.remove, [bannerGroup("gone")]);
  assert.deepEqual(p.post, []);
});

test("a card that leaves and returns is new again", () => {
  const p = plan([], ["a", "b"], ["a"], false);
  assert.deepEqual(plan([], [...p.seen], ["a", "b"], false).post, ["b"]);
});

test("the inbox's banners are the groups of the list with its prefix", () => {
  const out = "GroupID\tTitle\tSubtitle\tMessage\tDelivered At\n"
    + `${bannerGroup("vps/t8:1:2:x")}\tagent\t\tMerge?\t2026-12-14 10:00:00 +0000\n`
    + "build\tTerminal\t\tdone\t2026-12-14 10:00:00 +0000\n";
  assert.deepEqual([...parseBannerList(out)], [bannerGroup("vps/t8:1:2:x")]);
  assert.equal(parseBannerList("").size, 0);
});

test("a value starting with a property-list character is escaped, and nothing else changes", () => {
  for (const c of ["[", "(", "{", "<", '"', "\\"]) assert.equal(notifierValue(`${c}WIP] x`), `\\${c}WIP] x`);
  assert.equal(notifierValue("  (draft) x"), "\\  (draft) x");
  assert.equal(notifierValue("'quoted' x"), "'quoted' x");
  assert.equal(notifierValue(" plain"), " plain");
  assert.equal(notifierValue("plain [x]"), "plain [x]");
});

test("a banner shows the agent, where it runs and the ask's first line, under the card's group", () => {
  const items = parseItemList(read("item-list.json"));
  const g = groupByAgent([{ machine: "vps", items }])[0];
  const c = g.cards[0];
  const args = bannerArgs({ ...g, agent: { ...g.agent, title: "[bot] fix" } }, { ...c, item: { ...c.item, ask: { kind: "question", text: "Merge?\nmore" } } }, "click");
  const opt = (name) => args[args.indexOf(name) + 1];
  assert.equal(opt("-title"), "\\[bot] fix");
  assert.equal(opt("-message"), "Merge?");
  assert.equal(opt("-subtitle"), g.agent.where);
  assert.equal(opt("-group"), bannerGroup(c.key));
  assert.equal(opt("-activate"), "dev.herdr.app");
  assert.equal(opt("-execute"), "click");
  assert.ok(!bannerArgs(g, c, null).includes("-execute"));
});

test("a banner's click shows the terminal through herdr-app, quoted for the shell", () => {
  assert.equal(showShellCommand("/opt/h a/herdr-app", "agent.focus", "vps/t'8"),
    `'/opt/h a/herdr-app' 'do' 'agent.focus' '{"terminal":"vps/t'\\''8"}'`);
});

test("a refused notifier says to allow it, another failure says what it printed", () => {
  assert.equal(notifierFailure({ code: 0, stderr: "" }), null);
  assert.match(notifierFailure({ code: 3, stderr: "" }), /System Settings → Notifications → Herdr Inbox/);
  assert.equal(notifierFailure({ code: 5, stderr: "refused\n" }), "refused");
  assert.equal(notifierFailure({ code: 5, stderr: "" }), "the notifier exited 5");
});

const tree = (hidden, active) => ({ id: "root", children: [{ id: "panel", hidden, children: [
  { id: "panel-body", active, children: [{ id: "files" }, { id: "changes" }, { id: "inbox" }] }] }] });

test("the inbox panel is open only when its column is shown with it active", () => {
  assert.deepEqual(panelState(tree(false, "inbox")), { present: true, open: true });
  assert.deepEqual(panelState(tree(true, "inbox")), { present: true, open: false });
  assert.deepEqual(panelState(tree(false, "files")), { present: true, open: false });
  assert.deepEqual(panelState({ id: "root", children: [] }), { present: false, open: false });
});

test("the inbox joins the shared panels once, after Herdr's defaults when unset", () => {
  assert.deepEqual(panelsWithInbox(undefined), ["files", "changes", "inbox"]);
  assert.deepEqual(panelsWithInbox([]), ["inbox"]);
  assert.equal(panelsWithInbox(["files", "inbox"]), null);
});

test("a copy's part is its props' button or panel, and whole otherwise", () => {
  assert.equal(part({ part: "button" }), "button");
  assert.equal(part({ part: "panel", bare: true }), "panel");
  assert.equal(part({ bare: true }), "whole");
  assert.equal(part(undefined), "whole");
});

test("a published inbox's live keys are its groups' and their cards'", () => {
  const groups = [{ key: "g1", cards: [{ key: "c1" }, { key: "c2" }] }, { key: "g2", cards: [] }];
  assert.deepEqual([...liveKeys(groups)].sort(), ["c1", "c2", "g1", "g2"]);
});

test("a press settles once a fetch after its refresh request is published", () => {
  const marks = new Map([
    ["waiting", { settling: 3 }],
    ["settled", { settling: 2 }],
    ["said", { message: "done", settling: 2 }],
    ["gone", { message: "done" }],
    ["running", { pressing: true }],
  ]);
  pruneMarks(marks, new Set(["waiting", "settled", "said"]), 2);
  assert.deepEqual(Object.fromEntries(marks), {
    waiting: { settling: 3 },
    said: { message: "done" },
    running: { pressing: true },
  });
});

test("a GitHub subject reads as owner/repo #n, any other URL as itself", () => {
  assert.equal(subjectRef("https://github.com/acme/api/pull/570"), "acme/api #570");
  assert.equal(subjectRef("https://github.com/acme/api/issues/561"), "acme/api #561");
  assert.equal(subjectRef("https://example.com/x"), "https://example.com/x");
  assert.equal(subjectRef("https://github.com/acme/api/pull/570/files"), "acme/api #570");
  assert.equal(subjectRef("https://github.com/acme/api/pull/570 is open"), "https://github.com/acme/api/pull/570 is open");
});

test("Merge is the primary button, Dismiss and Snooze quiet", () => {
  assert.equal(actionWeight({ id: "merge" }), "primary");
  assert.equal(actionWeight({ id: "dismiss" }), "quiet");
  assert.equal(actionWeight({ id: "snooze" }), "quiet");
  assert.equal(actionWeight({ id: "reply" }), "plain");
});

test("Merge comes first and the quiet buttons last, Snooze then Dismiss, the rest in the core's order", () => {
  const ids = (xs) => orderActions(xs.map((id) => ({ id }))).map((a) => a.id);
  assert.deepEqual(ids(["reply", "dismiss", "snooze", "open", "merge"]), ["merge", "reply", "open", "snooze", "dismiss"]);
  assert.deepEqual(ids(["snooze", "reply", "dismiss"]), ["reply", "snooze", "dismiss"]);
});

test("a subject's line names the issues it closes, by number in its own repository", () => {
  const url = "https://github.com/acme/api/pull/572";
  const closes = (value) => ({ url, facts: [{ name: "closes", value }] });
  assert.equal(subjectLine({ url }), "acme/api #572");
  assert.equal(subjectLine(closes("none")), "acme/api #572");
  assert.equal(subjectLine(closes("https://github.com/acme/api/issues/569")), "acme/api #572 · closes #569");
  assert.equal(subjectLine(closes("https://github.com/acme/api/issues/1, https://github.com/acme/web/issues/2")),
    "acme/api #572 · closes #1, acme/web #2");
});

test("an agent's place drops the space when it repeats the title", () => {
  assert.equal(whereLine("dnbg-plugins / 1", "dnbg-plugins"), "tab 1");
  assert.equal(whereLine("dnbg-plugins / fix login", "dnbg-plugins"), "fix login");
  assert.equal(whereLine("dnbg-plugins / 1", "Herdr inbox"), "dnbg-plugins / 1");
  assert.equal(whereLine("a / b / 2", "a / b"), "tab 2");
  assert.equal(whereLine("", "x"), "");
});

test("Open is found among a card's actions only as a navigate action", () => {
  assert.equal(openAction([{ id: "reply", kind: "effect" }]), undefined);
  assert.deepEqual(openAction([{ id: "open", kind: "navigate" }]), { id: "open", kind: "navigate" });
});

const REPLY = { id: "reply", label: "Reply" }, MERGE = { id: "merge", label: "Merge" };
// Each block is [key, gap, height, height above its buttons, buttons].
const list = (...blocks) => listPlaces(
  blocks.map(([key, gap, , , actions = [REPLY]]) => buttonBlock(key, gap, actions)),
  new Map(blocks.flatMap(([key, , height, above = height - 40]) => [[key, height], [aboveKey(key), above]])),
);
const A = ["agent", 20, 40], C1 = ["c1", 8, 100], C2 = ["c2", 8, 80], C3 = ["c3", 8, 80];
const top = { offset: 0, height: 1000 };

test("a list change moves the cards and headers beneath it, and none above", () => {
  const before = list(A, C1, C2, C3);
  assert.deepEqual(movedBlocks(before, list(A, C1, C2, C3), top), []);
  assert.deepEqual(movedBlocks(before, list(A, C2, C3), top), ["c2", "c3"]);
  assert.deepEqual(movedBlocks(before, list(A, C1, ["c2", 8, 95], C3), top), ["c2", "c3"]);
  assert.deepEqual(movedBlocks(before, list(A, C1, ["new", 8, 50], C2, C3), top), ["new", "c2", "c3"]);
  assert.deepEqual(movedBlocks(before, list(["failure-mac", 20, 15], A, C1, C2, C3), top), ["failure-mac", "agent", "c1", "c2", "c3"]);
  assert.deepEqual(movedBlocks(list(["failure-mac", 20, 15], A, C1), list(A, C1), top), ["agent", "c1"]);
});

test("a card that takes another's place counts as moved, with what its height moves", () => {
  assert.deepEqual(movedBlocks(list(A, C1, C2), list(A, ["new", 8, 100], C2), top), ["new"]);
  assert.deepEqual(movedBlocks(list(A, C1, C2), list(A, ["new", 8, 60], C2), top), ["new", "c2"]);
});

test("a card whose buttons change or shift while it stays put has moved buttons", () => {
  const before = list(A, C1, C2);
  assert.deepEqual(movedBlocks(before, list(A, ["c1", 8, 100, 60, [REPLY, MERGE]], C2), top), ["c1"]);
  assert.deepEqual(movedBlocks(before, list(A, ["c1", 8, 100, 50], C2), top), ["c1"]);
  // A row opened beneath its buttons makes a card taller, and moves the next.
  assert.deepEqual(movedBlocks(before, list(A, ["c1", 8, 130, 60], C2), top), ["c2"]);
});

test("a list has no places until every height is known", () => {
  const block = buttonBlock("a", 8, [REPLY]);
  assert.equal(listPlaces([block], new Map()), null);
  assert.equal(listPlaces([block], new Map([["a", 100]])), null);
  assert.notEqual(listPlaces([block], new Map([["a", 100], [aboveKey("a"), 60]])), null);
  assert.notEqual(listPlaces([{ key: "failure-mac", gap: 20 }], new Map([["failure-mac", 15]])), null);
});

test("a list that gets shorter at its end is pulled down with every block", () => {
  const before = list(A, C1, C2, C3), after = list(A, C1, C2);
  assert.deepEqual(movedBlocks(before, after, { offset: before.height - 150, height: 150 }), ["agent", "c1", "c2"]);
  assert.deepEqual(movedBlocks(before, after, { offset: 10, height: 150 }), []);
});
