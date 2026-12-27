import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import {
  sendLabel, tickOf, askPieces, contextBlocks, contextMarkdown, contextPieces, linkedPiece, plainMarkdown, viewPieces, aboveKey, actArgs, actionWeight, actOutcome, agentMachines, agentTitle, answerText, askKey, awake, badgeText, bannerArgs, bannerGroup, bannerMachines, bannerPlan, boxPlan, buttonBlock, canSend, CARD_GAP, cardLayout, cardsLeft, CATEGORIES, chooseOption, contextText, debugInfo, categoryColor, categoryOf, needsHold, outside, dismissSaid, dismissUnsent, filledIn, inView, leftUnsent, listPlaces, messageText, needsAll, liveSettled, liveSnoozes, knownMachines, machineOf, machinesToAsk, messageColor, movedBlocks, moveFormer, navigation, nextAsk,
  notifierFailure, notifierFor, notifierValue, notifyArgs, openAction, orderActions, sendOf, part, pickSuggestion, placeCards, placeSlots, pressEnded, pressStarted, pruneMarks, reactArgs, reactionsTo, setReaction, SAID_MS, saidAt, sayDone, ScrollArea, subjectLine, newSpace, panelState, panelsWithInbox, parseBannerList, parseItemList, showCommand, settledBy, settledDue, showShellCommand, SNOOZE_LENGTHS, snoozeFor, subjectRef, tellArgs, textMarkdown, textPieces, toCards, toldOutcome, TURN_DELAY_MS, unaware, undoneReason, unsentHeadline, unsentOn, unsettled, versionReminder, whereLine, modVersion, unavailableText,
} from "../inbox.js";

const examples = fileURLToPath(new URL("../../../protocol/examples/", import.meta.url));
const read = (name) => readFileSync(examples + name, "utf8");
const named = (prefix) => readdirSync(examples).filter((f) => f.startsWith(prefix) && f.endsWith(".json"));

const layouts = fileURLToPath(new URL("../../card-layout/", import.meta.url));
// card-layout.json holds item-list.json's layout, card-layout.<name>.json item-list.<name>.json's.
const layoutOf = (file) => file.replace(/^item-list/, "card-layout");

const itemLists = named("item-list");
const actResults = named("act-result");

test("the protocol has examples to test against", () => {
  assert.ok(itemLists.length > 0);
  assert.ok(actResults.length > 0);
});

for (const file of itemLists) {
  test(`${file}: every agent has one card, with its asks`, () => {
    const items = parseItemList(read(file)).items;
    const cards = toCards([{ machine: null, items }]);
    const byId = (a, b) => (a.id < b.id ? -1 : 1);
    assert.deepEqual(cards.map((c) => c.item).sort(byId), [...items].sort(byId));
    assert.equal(new Set(cards.map((c) => c.agentKey)).size, cards.length);
    for (const c of cards) {
      assert.ok(c.item.asks.length > 0);
      assert.ok(!c.item.actions.some((a) => a.id.startsWith("snooze")));
    }
  });
}

test("every golden layout is of an item list example", () => {
  const golden = readdirSync(layouts).filter((f) => f.startsWith("card-layout") && !f.endsWith(".schema.json"));
  assert.deepEqual(golden.sort(), itemLists.map(layoutOf).sort());
});

for (const file of itemLists) {
  test(`${file}: each card is laid out as ${layoutOf(file)} says`, () => {
    const want = JSON.parse(readFileSync(layouts + layoutOf(file), "utf8"));
    assert.deepStrictEqual(parseItemList(read(file)).items.map((item) => ({ item: item.id, layout: cardLayout(item) })), want);
  });
}

test("a card-level link is in the corner row, in the card's order among its navigate actions", () => {
  const [item] = parseItemList(read("item-list.json")).items;
  const link = { id: "docs", label: "Docs", kind: "navigate", target: { url: "https://example.com/docs" } };
  assert.deepEqual(cardLayout({ ...item, actions: [link, ...item.actions] }).corner, ["react", "context", "info", "docs", "jump", "snooze"]);
});

test("a press's message is led by its ask's number only on a card that numbers its asks", () => {
  const items = parseItemList(read("item-list.json")).items;
  const several = cardLayout(items.find((i) => i.asks.length > 1));
  const [first, second] = several.asks;
  assert.equal(messageText(several, second.key, "Merge: done"), "2 · Merge: done");
  assert.equal(messageText(several, first.key, "Merge: done"), "1 · Merge: done");
  assert.equal(messageText(several, null, "Dismissed"), "Dismissed");
  assert.equal(messageText(several, undefined, "Dismissed"), "Dismissed");
  const one = cardLayout(items.find((i) => i.asks.length === 1));
  assert.equal(messageText(one, one.asks[0].key, "Merge: done"), "Merge: done");
});

test("an agent's several asks are on its one card, each with its own buttons", () => {
  const c = toCards([{ machine: "vps", items: parseItemList(read("item-list.json")).items }]).find((c) => c.agentKey === "vps/48810-1766246000000000");
  assert.equal(c.key, "vps/48810-1766246000000000:w9:turn");
  assert.deepEqual(c.item.asks.map((a) => askKey(c, a)), ["vps/48810-1766246000000000:w9:turn/90aecfa2", "vps/48810-1766246000000000:w9:turn/old-flag"]);
  assert.deepEqual(c.item.asks.map((a) => a.actions.map((b) => b.id)), [["open", "merge"], []]);
});

test("the same terminal id on two machines is two agents", () => {
  const items = parseItemList(read("item-list.json")).items.filter((i) => i.agent.name === "51234-1766246000000000");
  const cards = toCards([{ machine: null, items }, { machine: "vps", items }]);
  assert.deepEqual(cards.map((c) => c.agentKey), ["51234-1766246000000000", "vps/51234-1766246000000000"]);
  assert.deepEqual(cards.map((c) => c.key), ["51234-1766246000000000:22:blocked-b8140e27", "vps/51234-1766246000000000:22:blocked-b8140e27"]);
});

test("a list of another protocol version says which side to update", () => {
  assert.throws(() => parseItemList(JSON.stringify({ protocolVersion: 4, items: [] })), /older than this mod. Upgrade crook there with brew or the curl installer/);
  assert.throws(() => parseItemList(JSON.stringify({ protocolVersion: 8, items: [] })), /newer than this mod. Upgrade crook on this computer .* then run crook setup/);
  assert.throws(() => parseItemList("{}"), /not an item list/);
  assert.throws(() => parseItemList("not json"));
});

// A card of agent t1: turn is its id's turn and key, blocked or unread as given,
// and of the request of turn `request` of the agent when one is given.
const cardOf = (turn, { blocked = false, unread, agent = "t1", request } = {}) => toCards([{ machine: null, items: [{
  id: `${agent}:7:${turn}`, agent: { name: agent, address: agent }, asks: [{ key: "k", kind: blocked ? "blocked" : "question", text: "?" }], actions: [], ...(unread && { unread }),
  ...(request && { request: `${agent}:7:${request}`, digest: "d" }),
}] }])[0];

// bannerPlan's arguments for a fetch of this computer, with Herdr in the
// background and nothing known, pressed or shown before.
const quiet = { delivered: new Set(), seen: new Set(), aware: {}, pressing: new Set(), answered: new Set([null]), known: [null], seed: new Set(), active: false };
const keys = (cards) => cards.map((c) => c.key);

const slotsOf = (slots) => slots.map((s) => [s.key, s.shown?.key ?? null, s.least]);
const agentCard = (agent, turn = "w1:turn") => cardOf(turn, { agent });
const drawn = new Map([["t1", 90], ["t2", 100], ["t3", 110]]);

test("a new agent's card goes at the end, and an agent's next card keeps its place", () => {
  const before = placeCards([], [agentCard("t1"), agentCard("t3")], null);
  const after = placeCards(before, [agentCard("t1", "w2:turn"), agentCard("t2"), agentCard("t3")], null);
  assert.deepEqual(slotsOf(after), [["t1", "t1:7:w2:turn", 0], ["t3", "t3:7:w1:turn", 0], ["t2", "t2:7:w1:turn", 0]]);
});

test("while held, a card that leaves keeps its space for its own agent alone", () => {
  const all = placeCards([], ["t1", "t2", "t3"].map((a) => agentCard(a)), null);
  const left = placeCards(all, [agentCard("t1"), agentCard("t3")], drawn);
  assert.deepEqual(slotsOf(left), [["t1", "t1:7:w1:turn", 0], ["t2", null, 100], ["t3", "t3:7:w1:turn", 0]]);
  assert.deepEqual(placeCards(left, [agentCard("t1"), agentCard("t3")], drawn), left);
  const other = placeCards(left, ["t1", "t3", "t4"].map((a) => agentCard(a)), drawn);
  assert.deepEqual(slotsOf(other).map(([a, key]) => [a, key !== null]), [["t1", true], ["t2", false], ["t3", true], ["t4", true]]);
  const back = placeCards(left, ["t1", "t2", "t3"].map((a) => agentCard(a, "w2:turn")), drawn);
  assert.deepEqual(slotsOf(back)[1], ["t2", "t2:7:w2:turn", 100]);
});

test("once no longer held, empty slots close and none keeps a height", () => {
  const all = placeCards([], ["t1", "t2", "t3"].map((a) => agentCard(a)), null);
  const held = placeCards(all, [agentCard("t1", "w2:turn"), agentCard("t3")], drawn);
  assert.deepEqual(slotsOf(held).map((s) => s[2]), [90, 100, 0]);
  assert.deepEqual(slotsOf(placeCards(held, [agentCard("t1", "w2:turn"), agentCard("t3")], null)), [["t1", "t1:7:w2:turn", 0], ["t3", "t3:7:w1:turn", 0]]);
});

test("with no card left there are no slots, held or not", () => {
  assert.deepEqual(placeCards(placeCards([], [agentCard("t1")], null), [], drawn), []);
});

test("a slot whose only entry left keeps its space while held", () => {
  const all = placeSlots([], [{ key: "said-1" }], null);
  assert.deepEqual(slotsOf(placeSlots(all, [], new Map([["said-1", 40]]))), [["said-1", null, 40]]);
  assert.deepEqual(placeSlots(all, [], null), []);
});

test("a snoozed card is away until its time is up, and no other card is", () => {
  const card = cardOf("w1:turn"), other = cardOf("w1:turn", { agent: "t2" });
  for (const [length, ms] of Object.entries(SNOOZE_LENGTHS)) {
    const s = [snoozeFor(card, 1000 + SNOOZE_LENGTHS[length])];
    assert.deepEqual(keys(awake([card, other], liveSnoozes(s, [card, other], 1000 + ms - 1))), [other.key]);
    assert.deepEqual(keys(awake([card, other], liveSnoozes(s, [card, other], 1000 + ms))), [card.key, other.key]);
  }
});

test("a snooze ends when the agent has moved on", () => {
  const card = cardOf("w1:turn"), next = cardOf("w2:turn");
  const s = [snoozeFor(card, SNOOZE_LENGTHS["4h"])];
  assert.deepEqual(keys(awake([next], s)), [next.key]);
  assert.deepEqual(liveSnoozes(s, [next], 1), []);
});

test("a snooze outlasts a list without its agent", () => {
  const s = [snoozeFor(cardOf("w1:turn"), SNOOZE_LENGTHS["4h"])];
  assert.deepEqual(liveSnoozes(s, [], 1), s);
  assert.deepEqual(liveSnoozes(s, [cardOf("w1:turn", { agent: "t2" })], 1), s);
});

test("a blocked card's snooze outlasts and hides an unread card of its agent alone", () => {
  const unread = cardOf("3:blocked-b", { blocked: true, unread: true });
  const s = [snoozeFor(cardOf("3:blocked-a", { blocked: true }), SNOOZE_LENGTHS["4h"])];
  assert.deepEqual(liveSnoozes(s, [unread], 1), s);
  assert.deepEqual(awake([unread], s), []);
  const elsewhere = cardOf("3:blocked-b", { blocked: true, unread: true, agent: "t2" });
  assert.deepEqual(awake([elsewhere], s), [elsewhere]);
  assert.deepEqual(liveSnoozes(s, [cardOf("3:blocked-c", { blocked: true })], 1), []);
  assert.deepEqual(liveSnoozes([snoozeFor(cardOf("w1:turn"), SNOOZE_LENGTHS["4h"])], [unread], 1), []);
});

test("a snoozed card loses its banner and gets one when the snooze ends", () => {
  const card = cardOf("w1:turn"), s = [snoozeFor(card, SNOOZE_LENGTHS["15m"])];
  const p = bannerPlan({ ...quiet, delivered: new Set([bannerGroup(card.key)]), seen: new Set([card.key]), cards: awake([card], s) });
  assert.deepEqual(p.remove, [bannerGroup(card.key)]);
  const ended = liveSnoozes(s, [card], SNOOZE_LENGTHS["15m"]);
  assert.deepEqual(bannerPlan({ ...quiet, seen: p.seen, cards: awake([card], ended) }).post, [card.key]);
});

test("an answer box stays through a change of the list for as long as its ask is there", () => {
  const items = parseItemList(read("item-list.json")).items;
  const of = (items) => toCards([{ machine: null, items }]);
  const first = boxPlan(new Map(), of([items[2]]));
  assert.deepEqual(first.make.map((b) => b.key), ["48810-1766246000000000:w9:turn/90aecfa2", "48810-1766246000000000:w9:turn/old-flag"]);
  const have = new Map(first.make.map((b) => [b.key, "typed"]));
  assert.deepEqual(boxPlan(have, of([items[2], { ...items[2], id: "t9:1:w1:turn" }])), {
    make: [{ key: "t9:1:w1:turn/90aecfa2", card: of([{ ...items[2], id: "t9:1:w1:turn" }])[0], ask: items[2].asks[0] },
      { key: "t9:1:w1:turn/old-flag", card: of([{ ...items[2], id: "t9:1:w1:turn" }])[0], ask: items[2].asks[1] }],
    free: [],
  });
  assert.deepEqual(boxPlan(have, of([{ ...items[2], asks: [items[2].asks[1]] }])), { make: [], free: ["48810-1766246000000000:w9:turn/90aecfa2"] });
  assert.deepEqual(boxPlan(have, []).free, [...have.keys()]);
});

const card = (file) => toCards([{ machine: "vps", items: parseItemList(read(file)).items }])[0];
const asksOf = (c) => c.item.asks.map((a) => askKey(c, a));

test("a reply sends the answers given, each with its ask, and needs one", () => {
  const c = toCards([{ machine: "vps", items: parseItemList(read("item-list.json")).items }]).find((c) => c.agentKey === "vps/48810-1766246000000000");
  const [first, second] = asksOf(c);
  assert.equal(needsAll(c), false);
  assert.equal(canSend(c, filledIn(c, new Map(), new Map([[first, " \n"]]))), false);
  const given = filledIn(c, new Map(), new Map([[first, ""], [second, "Drop it"]]));
  assert.deepEqual(given, [{ ask: "old-flag", text: "Drop it" }]);
  assert.equal(canSend(c, given), true);
  const chosen = filledIn(c, new Map([[second, ["Drop it"]]]), new Map());
  assert.equal(canSend(c, chosen), true);
  assert.deepEqual(actArgs(c.item.id, { action: sendOf(c), answers: chosen }), ["act", c.item.id, "reply", "--choose", "old-flag=Drop it"]);
});

test("a prompt takes an option or a text for each question, and is not sent while one is missing", () => {
  const c = card("item-list.prompt.json");
  const [colour, size] = asksOf(c);
  assert.equal(needsAll(c), true);
  assert.deepEqual(boxPlan(new Map(), [c]).make.map((b) => b.key), [colour, size]);
  assert.equal(canSend(c, filledIn(c, new Map([[colour, ["Red"]]]), new Map([[size, " "]]))), false);
  const given = filledIn(c, new Map([[colour, ["Red"]]]), new Map([[size, "2 metres"]]));
  assert.equal(canSend(c, given), true);
  assert.deepEqual(actArgs(c.item.id, { action: sendOf(c), answers: given }),
    ["act", c.item.id, "answer", "--choose", `${c.item.asks[0].key}=Red`, "--answer", `${c.item.asks[1].key}=2 metres`]);
});

test("a question that takes several answers takes options and a text together, and any other one alone", () => {
  const c = card("item-list.several-answers.json");
  const [toppings, layout] = c.item.asks;
  const chosen = ["Basil", "Cheese"].reduce((now, o) => chooseOption(toppings, now, o), []);
  assert.deepEqual(chosen, ["Cheese", "Basil"]);
  assert.deepEqual(chooseOption(toppings, chosen, "Cheese"), ["Basil"]);
  assert.deepEqual(chooseOption(layout, ["Stacked"], "Side by side"), ["Side by side"]);
  assert.deepEqual(chooseOption(layout, ["Stacked"], "Stacked"), []);
  const [several, one] = asksOf(c);
  const given = filledIn(c, new Map([[several, chosen], [one, ["Stacked"]]]), new Map([[several, "Capers"], [one, "Wide"]]));
  assert.deepEqual(given, JSON.parse(read("act-request.several-answers.json")).answers);
  assert.equal(canSend(c, given), true);
  assert.equal(canSend(c, filledIn(c, new Map([[several, []], [one, ["Stacked"]]]), new Map())), false);
  assert.deepEqual(actArgs(c.item.id, { action: sendOf(c), answers: given }),
    ["act", c.item.id, "answer", "--choose", `${toppings.key}=Cheese`, "--choose", `${toppings.key}=Basil`, "--answer", `${toppings.key}=Capers`, "--choose", `${layout.key}=Stacked`]);
  assert.equal(answerText(given[0]), "Cheese\nBasil\nCapers");
});

test("a suggestion fills an ask's box, and is sent as what is typed", () => {
  const c = card("item-list.suggestions.json"), [name] = asksOf(c), [reply] = c.item.asks[0].suggestions;
  assert.equal(pickSuggestion("half an ans", reply), reply);
  assert.equal(pickSuggestion(reply, reply), "");
  assert.deepEqual(filledIn(c, new Map(), new Map([[name, reply]])), [{ ask: "decision", text: reply }]);
});

test("a card's merges are ticked until the operator takes a tick off or answers otherwise", () => {
  const c = card("item-list.several-merges.json");
  const [infra, shop, email] = asksOf(c);
  const example = JSON.parse(read("act-request.several-merges.json")).answers;
  const given = filledIn(c, new Map([[email, ["Mine"]]]), new Map());
  assert.deepEqual(given.map(({ tick, ...a }) => ({ ...a, ...(tick && { action: tick }) })), example);
  assert.deepEqual(actArgs(c.item.id, { action: sendOf(c), answers: given }), ["act", c.item.id, "reply",
    "--tick", `merge-infra=${example[0].action}`, "--tick", `c41d7e02=${example[1].action}`, "--choose", "email=Mine"]);
  assert.equal(sendLabel(given), "Merge 2 and send");
  assert.equal(sendLabel(filledIn(c, new Map(), new Map())), "Merge 2");
  assert.equal(sendLabel(filledIn(c, new Map(), new Map(), new Set([infra]))), "Merge 1");
  const held = filledIn(c, new Map(), new Map([[shop, "Not yet"]]), new Set([infra]));
  assert.deepEqual(held, [{ ask: "c41d7e02", text: "Not yet" }]);
  assert.equal(sendLabel(held), "Send");
  assert.equal(canSend(c, filledIn(c, new Map(), new Map(), new Set([infra, shop]))), false);
  assert.equal(answerText(given[0]), "Merge");
  assert.equal(tickOf(card("item-list.merge.json"), card("item-list.merge.json").item.asks[0]), undefined);
});

test("a Send of ticks and answers that did nothing keeps its reason and its ticks once its card leaves", () => {
  const c = card("item-list.several-merges.json");
  const send = sendOf(c), answers = filledIn(c, new Map([[asksOf(c)[2], ["Mine"]]]), new Map());
  const failed = pressEnded([], c, { action: send, answers }, { result: "stale", message: "it changed" }, [c]);
  const left = leftUnsent(cardsLeft(failed, [], [{ card: c, press: { action: send, answers: answers.filter((a) => a.tick === undefined) } }]));
  assert.deepEqual(left.map((e) => [e.reason, e.answers.map(answerText)]), [[failed[0].reason, ["Merge", "Merge", "Mine"]]]);
  assert.ok(failed[0].reason);
});

test("Enter goes to the next ask without an answer, and sends when there is none", () => {
  const c = { item: { asks: [{ key: "a" }, { key: "b" }, { key: "c" }] } };
  const next = (given, from) => nextAsk(c, given.map((ask) => ({ ask, text: "x" })), from)?.key;
  assert.equal(next(["a"], "a"), "b");
  assert.equal(next(["a", "b"], "a"), "c");
  assert.equal(next(["b", "c"], "c"), "a");
  assert.equal(next(["a"], undefined), "b");
  assert.equal(next(["a", "b", "c"], "a"), undefined);
});

test("what a press said is a line until it was in view for SAID_MS, without a break, or is dismissed", () => {
  const card = { key: "t1:7:w1:turn", machine: "mac", item: { agent: { address: "t1", title: "api" }, asks: [] } };
  assert.deepEqual(sayDone([], card, null), []);
  let said = sayDone(sayDone([], card, "Merged into main."), card, "Already merged.");
  assert.deepEqual(said.map((e) => [e.number, e.agent, e.machine, e.text]), [[1, "api", "mac", "Merged into main."], [2, "api", "mac", "Already merged."]]);
  const first = (e) => e.number === 1;
  // Out of view, it stays however long.
  said = saidAt(said, () => false, SAID_MS * 5);
  said = saidAt(said, first, SAID_MS * 6);
  assert.equal(saidAt(said, first, SAID_MS * 7 - 1).length, 2);
  assert.deepEqual(saidAt(said, first, SAID_MS * 7).map((e) => e.number), [2]);
  // Coming back into view starts it again.
  const back = saidAt(saidAt(said, () => false, SAID_MS * 7 - 1), first, SAID_MS * 7);
  assert.equal(back.length, 2);
  assert.equal(saidAt(back, first, SAID_MS * 8 - 1).length, 2);
  assert.deepEqual(dismissSaid(said, 1).map((e) => e.number), [2]);
});

test("text typed for another ask is kept when a merge takes the card", () => {
  const send = { id: "reply", label: "Send", kind: "effect", input: "answers" };
  const card = { key: "t1:7:w1:turn", machine: null, item: { agent: { address: "t1" }, actions: [send], asks: [{ key: "q", text: "Which colour?" }, { key: "m", text: "Merge it" }] } };
  const drafts = [{ card, press: { action: send, answers: [{ ask: "q", text: "Red" }] } }];
  const merge = { ask: "m", action: { id: "merge", label: "Merge" } };
  const unsent = pressEnded(pressStarted([], card, merge), card, merge, { result: "ok", message: "Merged into main." }, [card]);
  const left = leftUnsent(cardsLeft(unsent, [], drafts));
  assert.deepEqual(left.map((e) => e.answers), [[{ ask: "q", text: "Red", question: "Which colour?" }]]);
});

test("a settled card is off before any new list, and an older list does not bring it back", () => {
  const c = cardOf("w1:turn"), other = cardOf("w1:turn", { agent: "t2" });
  const s = [settledBy(c, 5000)];
  assert.deepEqual(keys(unsettled([c, other], s, {})), [other.key]);
  // Fetches that began before the press ended, and before the agent had time to start its turn.
  for (const began of [4000, 5000, 5000 + TURN_DELAY_MS - 1]) {
    assert.deepEqual(keys(unsettled([c, other], s, { "": began })), [other.key]);
    assert.deepEqual(liveSettled(s, { "": began }), s);
  }
});

test("the first list that reflects the press decides about its card, also when it still has it", () => {
  const c = cardOf("w1:turn"), s = [settledBy(c, 5000)], read = { "": 5000 + TURN_DELAY_MS };
  assert.deepEqual(keys(unsettled([c], s, read)), [c.key]);
  assert.deepEqual(liveSettled(s, read), []);
});

test("a settled card waits for a good fetch of its own machine", () => {
  const s = [settledBy({ key: "vps/t1:7:w1:turn", machine: "vps" }, 5000)];
  assert.deepEqual(liveSettled(s, { "": 9000, lab: 9000 }), s);
  assert.deepEqual(liveSettled(s, { vps: 9000 }), []);
});

test("a settled card asks for one fetch, once that can reflect the press", () => {
  const s = [settledBy(cardOf("w1:turn"), 5000)], from = 5000 + TURN_DELAY_MS;
  assert.equal(settledDue([], 0, 9000), false);
  assert.equal(settledDue(s, 4000, from - 1), false);
  assert.equal(settledDue(s, 5500, from), true);
  assert.equal(settledDue(s, from, from + 2000), false);
});

test("a card that returns after it was settled gets a banner", () => {
  const c = cardOf("w1:turn"), s = [settledBy(c, 0)];
  const off = bannerPlan({ ...quiet, seen: new Set([c.key]), cards: unsettled([c], s, {}) });
  const back = unsettled([c], s, { "": TURN_DELAY_MS });
  assert.deepEqual(bannerPlan({ ...quiet, seen: off.seen, cards: back }).post, [c.key]);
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

test("a machine with cards is asked while Herdr lists no agent there, until its own answer has none", () => {
  const terminals = [{ address: "t1", status: "idle" }], known = [null, "vps"];
  assert.deepEqual(machinesToAsk(terminals, new Map([[null, []], ["vps", [{ id: "t3:1:w2:turn" }]]]), known), [null, "vps"]);
  assert.deepEqual(machinesToAsk([], new Map([[null, [{ id: "t1:1:w2:turn" }]]]), [null]), [null]);
  assert.deepEqual(machinesToAsk(terminals, new Map([[null, []], ["vps", []]]), known), [null]);
  assert.deepEqual(machinesToAsk([], new Map(), known), [null]);
});

test("a machine whose cards outside Herdr changed is asked, with no agent in Herdr", () => {
  assert.deepEqual(machinesToAsk([], new Map(), [null, "vps", "lab"], [], new Set(["vps", "gone"])), [null, "vps"]);
});

test("a machine Herdr no longer has is not asked for its cards", () => {
  assert.deepEqual(machinesToAsk([], new Map([["vps", [{ id: "t3:1:w2:turn" }]]]), [null]), [null]);
  assert.deepEqual(machinesToAsk([{ address: "box/t1", status: "idle" }], new Map(), [null]), [null, "box"]);
});

test("cards keep their order when Herdr's terminals change theirs", () => {
  const item = (address) => ({ id: `${address}:1:w1:turn`, agent: { name: address, address }, asks: [], actions: [] });
  const order = (results) => toCards(results).map((c) => c.agentKey);
  const want = ["t2", "t12", "lab/t1", "vps/t3", "vps/t10"];
  assert.deepEqual(order([{ machine: null, items: [item("t2"), item("t12")] }, { machine: "lab", items: [item("t1")] }, { machine: "vps", items: [item("t3"), item("t10")] }]), want);
  assert.deepEqual(order([{ machine: "vps", items: [item("t10"), item("t3")] }, { machine: "lab", items: [item("t1")] }, { machine: null, items: [item("t12"), item("t2")] }]), want);
});

test("Jump goes to the terminal as Herdr here names it; Open to the URL", () => {
  const jump = { id: "jump", kind: "navigate", target: { terminal: "t2" } };
  assert.deepEqual(navigation(null, jump), { terminal: "t2" });
  assert.deepEqual(navigation("vps", jump), { terminal: "vps/t2" });
  const open = { id: "open", kind: "navigate", target: { url: "https://github.com/acme/api/pull/570" } };
  assert.deepEqual(navigation("vps", open), { url: "https://github.com/acme/api/pull/570" });
});

test("Jump focuses an agent a pane shows and peeks at one no pane shows", () => {
  const shown = [{ pane: "p1", terminal: "t2" }, { pane: "p2", terminal: "vps/t9" }, { pane: "p3", terminal: null, mod: "crook" }];
  assert.equal(showCommand("t2", shown), "agent.focus");
  assert.equal(showCommand("vps/t9", shown), "agent.focus");
  assert.equal(showCommand("t3", shown), "terminal.peek");
  assert.equal(showCommand("t9", shown), "terminal.peek");
});

test("a press names its ask, its text and its answers", () => {
  const id = "48810-1766246000000000:w9:turn";
  assert.deepEqual(actArgs(id, { action: { id: "dismiss" } }), ["act", id, "dismiss"]);
  assert.deepEqual(actArgs(id, { ask: "a", action: { id: "merge" } }), ["act", id, "merge", "--ask", "a"]);
  assert.deepEqual(actArgs(id, { ask: "p", action: { id: "option-4-x", input: "text" }, text: "a pear" }), ["act", id, "option-4-x", "--ask", "p", "--text", "a pear"]);
  assert.deepEqual(actArgs(id, { action: { id: "reply", input: "answers" }, answers: [{ ask: "a", text: "x=1" }, { ask: "b", text: "go on" }] }),
    ["act", id, "reply", "--answer", "a=x=1", "--answer", "b=go on"]);
});

for (const file of actResults) {
  test(`${file}: its message goes on the card with its result, and stale refetches`, () => {
    const stdout = read(file);
    const { result, message, untold } = JSON.parse(stdout);
    const outcome = actOutcome({ code: result === "error" ? 1 : 0, stdout, stderr: "" });
    assert.deepEqual(outcome, { result, refetch: result !== "error", message: message ?? null, ...(untold && { untold }) });
  });
}

test("a press whose agent can be told later asks for that, and its agent is then told what was left untold", () => {
  assert.deepEqual(actArgs("t1:7:w1:turn", { ask: "m", action: { id: "merge", tellLater: true } }), ["act", "t1:7:w1:turn", "merge", "--ask", "m", "--tell-later"]);
  assert.deepEqual(tellArgs("t1:7:w1:turn", "I merged it."), ["tell", "t1:7:w1:turn", "I merged it."]);
});

test("a press that went through stays so once its agent is told, and is otherwise an error saying both", () => {
  const done = { result: "ok", refetch: true, message: "Merged into main.", untold: "I merged it." };
  assert.equal(toldOutcome(done, { result: "ok", refetch: true, message: null }), done);
  assert.deepEqual(toldOutcome(done, { result: "error", refetch: false, message: "hc send: blocked" }),
    { result: "error", refetch: true, message: "Merged into main. But the agent may not have been told: hc send: blocked" });
});

test("a message on an ok result is kept for the card", () => {
  const outcome = actOutcome({ code: 0, stdout: '{"version":1,"result":"ok","message":"queued"}', stderr: "" });
  assert.deepEqual(outcome, { result: "ok", refetch: true, message: "queued" });
});

test("an act that printed no result is an error showing what it said on stderr", () => {
  assert.deepEqual(actOutcome({ code: 2, stdout: "", stderr: "usage: ...\n" }), { result: "error", refetch: false, message: "usage: ..." });
  assert.deepEqual(actOutcome({ code: 1, stdout: "", stderr: "" }), { result: "error", refetch: false, message: "crook act exited 1" });
});

test("an act whose output is not a result object is an error showing what it said on stderr", () => {
  assert.deepEqual(actOutcome({ code: 1, stdout: "null", stderr: "broken\n" }), { result: "error", refetch: false, message: "broken" });
});

test("a result outside ok and stale is an error", () => {
  const outcome = actOutcome({ code: 1, stdout: '{"version":3,"result":"refused","message":"Not merged."}', stderr: "" });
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
});

test("a card's category is its most urgent ask's, as the app's, and picks its theme color", () => {
  const of = (...kinds) => categoryOf(kinds.map((kind) => ({ kind })));
  for (const kind of ["blocked", "error", "question", "check", "new-kind"]) assert.equal(of(kind), "waiting");
  assert.equal(of("stopped"), "unknown");
  assert.equal(of("limited"), "limited");
  assert.equal(of("merge"), "done");
  assert.equal(of("done"), "done");
  assert.equal(of("merge", "question"), "waiting");
  assert.equal(of("done", "limited"), "limited");
  assert.equal(of("merge", "stopped"), "unknown");
  const theme = { blocked: "red", dim: "grey", working: "amber", accent: "blue" };
  assert.deepEqual(CATEGORIES.map((c) => categoryColor(theme, c)), ["red", "grey", "amber", "blue"]);
});

test("only Close terminal is held down to press", () => {
  assert.equal(needsHold({ id: "close" }), true);
  for (const id of ["dismiss", "reply", "merge", "answer", "exit"]) assert.equal(needsHold({ id }), false);
});

test("a mouse event is outside its element past any edge of its box, and not when the box is unknown", () => {
  const bounds = { x: 100, y: 50, width: 80, height: 24 };
  for (const [x, y] of [[0, 0], [40, 12], [80, 24]]) assert.equal(outside({ local_position: { x, y }, bounds }), false);
  for (const [x, y] of [[-1, 12], [81, 12], [40, -1], [40, 25]]) assert.equal(outside({ local_position: { x, y }, bounds }), true);
  assert.equal(outside({}), false);
});

const plan = (delivered, seen, keys, active, seed = [], { answered = [null], known = [null, "vps"] } = {}) =>
  bannerPlan({
    delivered: new Set(delivered.map(bannerGroup)), seen: new Set(seen), cards: keys.map((key) => ({ key, agentKey: key, request: null })),
    aware: {}, pressing: new Set(), answered: new Set(answered), known, seed: new Set(seed), active,
  });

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

test("a fetch that asked no machine removes no banner", () => {
  assert.deepEqual(plan(["a", "vps/b"], [], [], false, [], { answered: [] }).remove, []);
});

test("a machine that answered without a banner's card removes it, as when its last agent closed", () => {
  const p = plan(["a", "vps/b"], ["a", "vps/b"], [], false, [], { answered: [null] });
  assert.deepEqual(p.remove, [bannerGroup("a")]);
});

test("a machine's answer leaves another machine's banners alone", () => {
  assert.deepEqual(plan(["a", "vps/b"], [], ["a"], false, ["a"], { answered: [null] }).remove, []);
  assert.deepEqual(plan(["a", "vps/b"], [], [], false, [], { answered: ["vps"] }).remove, [bannerGroup("vps/b")]);
});

test("a banner whose machine Herdr no longer has is removed", () => {
  assert.deepEqual(plan(["a", "lab/c"], [], [], false, [], { answered: [], known: [null, "vps"] }).remove, [bannerGroup("lab/c")]);
});

test("a banner stays while an agent terminal is on its machine, though Herdr's machines do not list it", () => {
  const known = knownMachines([{ name: null, layout: "ready" }], [{ address: "box/t1", status: "idle" }]);
  assert.deepEqual(known, [null, "box"]);
  assert.deepEqual(plan(["box/t1:1:w1:turn"], [], [], false, [], { answered: [], known }).remove, []);
});

test("the machines of the banners showing are asked, while Herdr has them, whether or not they have agents", () => {
  const delivered = new Set(["vps/t3:1:w2:turn", "lab/t1:1:w1:turn", "t9:1:w1:turn"].map(bannerGroup));
  const bannered = bannerMachines(delivered);
  assert.deepEqual(bannered, ["vps", "lab", null]);
  assert.deepEqual(machinesToAsk([], new Map(), [null, "vps"], bannered), [null, "vps"]);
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

test("a banner shows the agent, where it runs and the first ask's first line, under the card's group", () => {
  const c = toCards([{ machine: "vps", items: parseItemList(read("item-list.json")).items }])[0];
  const ask = { kind: "question", text: "Merge?\nmore" };
  const withAsks = (asks) => ({ ...c, item: { ...c.item, agent: { ...c.item.agent, title: "[bot] fix" }, asks } });
  const opt = (args, name) => args[args.indexOf(name) + 1];
  const args = bannerArgs(withAsks([ask]), "click");
  assert.equal(opt(args, "-title"), "\\[bot] fix");
  assert.equal(opt(args, "-message"), "Merge?");
  assert.equal(opt(bannerArgs(withAsks([ask, ask, ask]), null), "-message"), "Merge? (+2 more)");
  assert.equal(opt(args, "-subtitle"), c.item.agent.where);
  assert.equal(opt(args, "-group"), bannerGroup(c.key));
  assert.equal(opt(args, "-activate"), "dev.herdr.app");
  assert.equal(opt(args, "-execute"), "click");
  assert.ok(!bannerArgs(c, null).includes("-execute"));
});

test("a banner's click shows the terminal through herdr-app, quoted for the shell", () => {
  assert.equal(showShellCommand("/opt/h a/herdr-app", "agent.focus", "vps/t'8"),
    `'/opt/h a/herdr-app' 'do' 'agent.focus' '{"terminal":"vps/t'\\''8"}'`);
});

test("on Linux a banner is crook notify's, with where the agent runs as the message's first line", () => {
  const c = toCards([{ machine: "vps", items: parseItemList(read("item-list.json")).items }])[0];
  const card = { ...c, item: { ...c.item, agent: { ...c.item.agent, title: "[bot] fix" }, asks: [{ kind: "question", text: "Merge?\nmore" }] } };
  assert.deepEqual(notifyArgs(card, "click"), ["notify", "post", "--group", bannerGroup(c.key), "--title", "[bot] fix",
    "--message", `${c.item.agent.where}\nMerge?`, "--execute", "click"]);
  const nowhere = { ...card, item: { ...card.item, agent: { ...card.item.agent, where: "" } } };
  assert.deepEqual(notifyArgs(nowhere, null), ["notify", "post", "--group", bannerGroup(c.key), "--title", "[bot] fix", "--message", "Merge?"]);
});

test("the notifier is crook notify on Linux and the Crook.app copy of terminal-notifier on a Mac", () => {
  const linux = notifierFor("linux", "/home/me");
  assert.equal(linux.command, "crook");
  assert.deepEqual(linux.list, ["notify", "list"]);
  assert.deepEqual(linux.remove("crook-x"), ["notify", "remove", "crook-x"]);
  assert.equal(linux.post, notifyArgs);
  assert.equal(linux.failure({ code: 0, stderr: "" }), null);
  assert.equal(linux.failure({ code: 1, stderr: "crook notify: no notification service answers\n" }), "crook notify: no notification service answers");
  assert.equal(linux.failure({ code: 1, stderr: "" }), "crook notify exited 1");
  assert.match(linux.missing, /curl installer/);

  const mac = notifierFor("darwin", "/Users/me");
  assert.equal(mac.command, "/Users/me/Applications/Crook.app/Contents/MacOS/terminal-notifier");
  assert.deepEqual(mac.list, ["-list", "ALL"]);
  assert.deepEqual(mac.remove("crook-x"), ["-remove", "crook-x"]);
  assert.equal(mac.post, bannerArgs);
  assert.equal(mac.failure, notifierFailure);
  assert.match(mac.missing, /Run crook setup/);
});

test("crook notify list is read as terminal-notifier's list is", () => {
  assert.deepEqual([...parseBannerList(`GroupID\n${bannerGroup("vps/t8:1:2:x")}\n`)], [bannerGroup("vps/t8:1:2:x")]);
  assert.equal(parseBannerList("GroupID\n").size, 0);
});

test("a refused notifier says to allow it, another failure says what it printed", () => {
  assert.equal(notifierFailure({ code: 0, stderr: "" }), null);
  assert.match(notifierFailure({ code: 3, stderr: "" }), /System Settings → Notifications → Crook/);
  assert.equal(notifierFailure({ code: 5, stderr: "refused\n" }), "refused");
  assert.equal(notifierFailure({ code: 5, stderr: "" }), "the notifier exited 5");
});

const tree = (hidden, active) => ({ id: "root", children: [{ id: "panel", hidden, children: [
  { id: "panel-body", active, children: [{ id: "files" }, { id: "changes" }, { id: "inbox" }] }] }] });

test("the inbox panel is open only when its column is shown with it active", () => {
  assert.deepEqual(panelState(tree(false, "inbox")), { present: true, open: true, shown: true });
  assert.deepEqual(panelState(tree(true, "inbox")), { present: true, open: false, shown: false });
  assert.deepEqual(panelState(tree(false, "files")), { present: true, open: false, shown: true });
  assert.deepEqual(panelState({ id: "root", children: [] }), { present: false, open: false, shown: false });
});

test("the inbox joins the shared panels once, after Herdr's defaults when unset", () => {
  assert.deepEqual(panelsWithInbox(undefined), ["files", "changes", "inbox"]);
  assert.deepEqual(panelsWithInbox([]), ["inbox"]);
  assert.equal(panelsWithInbox(["files", "inbox"]), null);
});

test("a space is new once, when first shown, and those a machine already had are not", () => {
  const ready = (name) => ({ name, layout: "ready" });
  const space = (id, machine = null, active = false) => ({ id, machine, active });
  const first = newSpace(undefined, [ready(null), { name: "vps", layout: "loading" }], [space("a", null, true), space("b")]);
  assert.deepEqual(first, { known: { "": ["a", "b"] }, fresh: null });
  const { known } = first;
  assert.deepEqual(newSpace(known, [ready(null)], [space("a", null, true), space("b"), space("c")]), { known, fresh: null });
  assert.deepEqual(newSpace(known, [ready(null)], [space("a"), space("b"), space("c", null, true)]), { known, fresh: "c" });
  assert.deepEqual(newSpace(known, [ready(null), ready("vps")], [space("a"), space("v", "vps", true)]),
    { known: { "": ["a"], vps: ["v"] }, fresh: null });
  assert.deepEqual(newSpace({ "": [], vps: ["v"] }, [ready(null), { name: "vps", layout: "unavailable" }], []),
    { known: { "": [], vps: ["v"] }, fresh: null });
});

test("a copy's part is its props' button or panel, and whole otherwise", () => {
  assert.equal(part({ part: "button" }), "button");
  assert.equal(part({ part: "panel", bare: true }), "panel");
  assert.equal(part({ bare: true }), "whole");
  assert.equal(part(undefined), "whole");
});

test("a press settles once a fetch of its card's machine after its refresh request is published", () => {
  const marks = new Map([
    ["waiting", { settling: 3 }],
    ["settled", { settling: 2 }],
    ["gone", { settling: 3 }],
    ["running", { pressing: true }],
    ["vps/waiting", { settling: 2 }],
    ["mac/waiting", { settling: 2 }],
  ]);
  pruneMarks(marks, new Set(["waiting", "settled", "vps/waiting", "mac/waiting"]), { "": 2, vps: 1 });
  assert.deepEqual(Object.fromEntries(marks), {
    waiting: { settling: 3 },
    "vps/waiting": { settling: 2 },
    "mac/waiting": { settling: 2 },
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

test("Merge is the primary button and comes first, the rest in the core's order", () => {
  for (const id of ["merge", "merge-3f1c2a9"]) assert.equal(actionWeight({ id }), "primary");
  assert.equal(actionWeight({ id: "option-1-x" }), "plain");
  assert.deepEqual(orderActions([{ id: "b" }, { id: "a" }, { id: "merge" }]).map((a) => a.id), ["merge", "b", "a"]);
  assert.deepEqual(orderActions([{ id: "open" }, { id: "merge-3f1c2a9" }]).map((a) => a.id), ["merge-3f1c2a9", "open"]);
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
  assert.equal(whereLine("dnbg-plugins / 1", "crook"), "dnbg-plugins / 1");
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
const LIST = (view) => ({ viewport: view.height, edge: 0 });
const movedIn = (before, after, view) => movedBlocks({ ...before, ...LIST(view) }, { ...after, ...LIST(view) }, view.offset);

test("a list change moves the cards and headers beneath it, and none above", () => {
  const before = list(A, C1, C2, C3);
  assert.deepEqual(movedIn(before, list(A, C1, C2, C3), top), []);
  assert.deepEqual(movedIn(before, list(A, C2, C3), top), ["c2", "c3"]);
  assert.deepEqual(movedIn(before, list(A, C1, ["c2", 8, 95], C3), top), ["c2", "c3"]);
  assert.deepEqual(movedIn(before, list(A, C1, ["new", 8, 50], C2, C3), top), ["new", "c2", "c3"]);
  assert.deepEqual(movedIn(before, list(["failure-mac", 20, 15], A, C1, C2, C3), top), ["failure-mac", "agent", "c1", "c2", "c3"]);
  assert.deepEqual(movedIn(list(["failure-mac", 20, 15], A, C1), list(A, C1), top), ["agent", "c1"]);
});

test("a card that takes another's place counts as moved, with what its height moves", () => {
  assert.deepEqual(movedIn(list(A, C1, C2), list(A, ["new", 8, 100], C2), top), ["new"]);
  assert.deepEqual(movedIn(list(A, C1, C2), list(A, ["new", 8, 60], C2), top), ["new", "c2"]);
});

test("a card whose buttons change or shift while it stays put has moved buttons", () => {
  const before = list(A, C1, C2);
  assert.deepEqual(movedIn(before, list(A, ["c1", 8, 100, 60, [REPLY, MERGE]], C2), top), ["c1"]);
  assert.deepEqual(movedIn(before, list(A, ["c1", 8, 100, 50], C2), top), ["c1"]);
  // A row opened beneath its buttons makes a card taller, and moves the next.
  assert.deepEqual(movedIn(before, list(A, ["c1", 8, 130, 60], C2), top), ["c2"]);
});

test("a block is in view while its top is", () => {
  const places = list(A, C1, C2), topOf = (key) => places.places.get(key).top;
  assert.equal(inView(places, "agent", { offset: topOf("agent"), height: 10 }), true);
  assert.equal(inView(places, "agent", { offset: topOf("agent") + 1, height: 10 }), false);
  assert.equal(inView(places, "c2", { offset: 0, height: topOf("c2") }), false);
  assert.equal(inView(places, "c2", { offset: 0, height: topOf("c2") + 1 }), true);
  assert.equal(inView(places, "gone", top), false);
  assert.equal(inView(null, "agent", top), false);
});

test("a list has no places until every height is known", () => {
  const block = buttonBlock("a", 8, [REPLY]);
  assert.equal(listPlaces([block], new Map()), null);
  assert.equal(listPlaces([block], new Map([["a", 100]])), null);
  assert.notEqual(listPlaces([block], new Map([["a", 100], [aboveKey("a"), 60]])), null);
  assert.notEqual(listPlaces([{ key: "failure-mac", gap: 20 }], new Map([["failure-mac", 15]])), null);
});

test("a block's place a rounding away has not moved", () => {
  assert.deepEqual(movedIn(list(A, ["c1", 8, 100.1 + 0.2], C2), list(A, ["c1", 8, 100.3], C2), top), []);
});

test("an empty slot takes its card's place without moving the next, first in the list or not", () => {
  // A card's header gap holds the 22 of its box, which an empty slot's height holds instead.
  const next = { key: "b", gap: CARD_GAP + 22, least: 0 }, sizes = new Map([["line", 15], ["a", 78], ["gone", 100], ["b", 50]]);
  for (const above of [[], [{ key: "line", gap: CARD_GAP }]]) {
    const card = listPlaces([...above, { key: "a", gap: CARD_GAP + 22, least: 0 }, next], sizes);
    const empty = listPlaces([...above, { key: "gone", gap: CARD_GAP, least: 0 }, next], sizes);
    assert.equal(card.height, empty.height);
    for (const view of [top, { offset: card.height - 50, height: 50 }]) {
      assert.deepEqual(movedIn(card, empty, view), ["gone"]);
      assert.deepEqual(movedIn(empty, card, view), ["a"]);
    }
  }
});

test("a card in a slot taller than it leaves the next where the slot ends", () => {
  const at = (height, least) => listPlaces(
    [{ key: "a", gap: 34, least }, { key: "b", gap: 34, least: 0 }],
    new Map([["a", height], ["b", 50]]),
  );
  const next = (places) => places.places.get("b").top - places.places.get("a").top;
  assert.equal(next(at(60, 100)), 134);
  assert.equal(next(at(120, 100)), 154);
  assert.equal(listPlaces([{ key: "a", gap: CARD_GAP, least: 100 }], new Map([["a", 60]])).height, 100);
});

test("a list that gets shorter at its end is pulled down with every block", () => {
  const before = list(A, C1, C2, C3), after = list(A, C1, C2);
  assert.deepEqual(movedIn(before, after, { offset: before.height - 150, height: 150 }), ["agent", "c1", "c2"]);
  assert.deepEqual(movedIn(before, after, { offset: 10, height: 150 }), []);
});

// A scroll area whose kit handle answers with `at`, holding blocks of the
// given heights, by key, each drawn with no gap but the list's own.
const areaOf = (at, box, sizes, pad = { above: 0, beneath: 0 }) => {
  const area = new ScrollArea({ offset: () => ({ y: at.offset }), viewport_size: () => ({ height: at.height }) }, pad, box);
  const draw = (...keys) => {
    const moved = area.draw(keys.map((key) => ({ key, gap: CARD_GAP })));
    return [...new Set([...moved, ...keys.flatMap((key) => area.keepHeight(key, sizes[key]))])];
  };
  return { area, draw };
};
const NOTES = { n: 40, a: 40, b: 40, c: 40 };
// The strip's box in a pane 500 high.
const stripOf = (cap, at = { offset: 0, height: cap }) => areaOf(at, (height) => ({ viewport: Math.min(height, cap), edge: 500 - Math.min(height, cap) }), NOTES);

test("a new notice on top of a strip below its cap moves no other", () => {
  const { draw } = stripOf(200);
  draw("a", "b");
  assert.deepEqual(draw("n", "a", "b"), ["n"]);
});

test("a notice that closes in a strip below its cap moves those above it, and not those beneath", () => {
  const { draw } = stripOf(200);
  draw("a", "b", "c");
  assert.deepEqual(draw("a", "c"), ["a"]);
});

test("in a strip that stays at its cap, a change moves the notices beneath it", () => {
  const { draw } = stripOf(80);
  draw("a", "b", "c");
  assert.deepEqual(draw("n", "a", "b", "c"), ["n", "a", "b", "c"]);
  assert.deepEqual(draw("n", "b", "c"), ["b", "c"]);
});

test("a list whose area grows is pulled down at its end, and elsewhere only uncovers what was cut off", () => {
  for (const [offset, moved] of [[348, ["x", "y", "z"]], [10, ["y"]]]) {
    const box = { viewport: 276, edge: 0 }, at = { offset, height: 276 };
    const { area, draw } = areaOf(at, () => box, { x: 200, y: 200, z: 200 });
    draw("x", "y", "z");
    // What the kit answers once the taller area is laid out.
    Object.assign(at, { offset: Math.min(offset, 248), height: 376 });
    box.viewport = 376;
    assert.deepEqual(area.place(), moved);
  }
});

test("a card that gets shorter at the end pulls the list down, though the handle already answers so", () => {
  const at = { offset: 324, height: 300 };
  const { area, draw } = areaOf(at, () => ({ viewport: 300, edge: 0 }), { x: 200, y: 200, z: 200 });
  draw("x", "y", "z");
  at.offset = 224;
  assert.deepEqual(area.keepHeight("z", 100), ["x", "y", "z"]);
});

test("a pull is seen though the list was scrolled since it was drawn", () => {
  const at = { offset: 0, height: 276 }, box = { viewport: 276, edge: 0 };
  const { area, draw } = areaOf(at, () => box, { x: 200, y: 200, z: 200 });
  draw("x", "y", "z");
  // Scrolled to its end, 348, and pulled to 248 by the taller area.
  at.offset = 248;
  box.viewport = 376;
  assert.deepEqual(area.place(), ["x", "y", "z"]);
});

test("a block shows once its top, beneath the area's padding, is in view", () => {
  const at = { offset: 8, height: 60 };
  const { area, draw } = areaOf(at, () => ({ viewport: 60, edge: 0 }), { x: 40, y: 40 }, { above: 8, beneath: 8 });
  draw("x", "y");
  assert.deepEqual([area.shows("x"), area.shows("y")], [true, true]);
  at.offset = 9;
  assert.equal(area.shows("x"), false);
  Object.assign(at, { offset: 0, height: 60 });
  assert.equal(area.shows("y"), false);
});

test("scrolling moves no block", () => {
  const at = { offset: 0, height: 300 };
  const { draw } = areaOf(at, () => ({ viewport: 300, edge: 0 }), { x: 200, y: 200, z: 200 });
  draw("x", "y", "z");
  at.offset = 150;
  assert.deepEqual(draw("x", "y", "z"), []);
});

const outcomeOf = (file) => actOutcome({ code: 0, stdout: read(file), stderr: "" });
const pickerCard = () => card("item-list.picker.json");
const typeOwn = (c) => {
  const ask = c.item.asks[0];
  return { ask: ask.key, action: ask.actions.find((a) => a.input === "text"), text: "Pears, if there are any" };
};

test("a press that did nothing says why: the core's message, or what kind of nothing it was", () => {
  assert.equal(undoneReason({ result: "ok", message: "merged" }), null);
  assert.equal(undoneReason(outcomeOf("act-result.stale.json")), "the card, the ask or the button no longer exists");
  assert.equal(undoneReason({ result: "stale", message: null }), "nothing was done, because the card had changed");
  assert.equal(undoneReason({ result: "error", message: null }), "the press failed");
});

test("a failed press of a button that takes text keeps the text on its card for the next attempt", () => {
  const c = pickerCard(), press = typeOwn(c);
  const unsent = pressEnded(pressStarted([], c, press), c, press, outcomeOf("act-result.error.json"), [c]);
  const [kept] = unsentOn(unsent, c, press.ask);
  assert.equal(kept.text, "Pears, if there are any");
  assert.equal(kept.reason, "Reply needs an answer");
  assert.equal(kept.on, c.key);
  assert.deepEqual(leftUnsent(unsent), []);
  assert.deepEqual(unsentOn(unsent, c, undefined), []);
});

test("a press that goes through leaves nothing unsent, and takes what an earlier one left on its card", () => {
  const c = pickerCard(), press = typeOwn(c);
  const failed = pressEnded([], c, press, outcomeOf("act-result.stale.json"), [c]);
  const again = pressStarted(failed, c, press);
  assert.deepEqual(again, []);
  assert.deepEqual(pressEnded(again, c, press, outcomeOf("act-result.json"), [c]), []);
  const dismissed = pressStarted(pressEnded([], c, { action: { id: "dismiss", label: "Dismiss" } }, { result: "error", message: "no" }, [c]), c, press);
  assert.deepEqual(dismissed, []);
});

test("a second failure on the same button replaces the first", () => {
  const c = pickerCard(), press = typeOwn(c);
  const once = pressEnded([], c, press, { result: "error", message: "first" }, [c]);
  const twice = pressEnded(pressStarted(once, c, press), c, { ...press, text: "Plums" }, { result: "error", message: "second" }, [c]);
  assert.deepEqual(twice.map((e) => [e.number, e.text, e.reason]), [[1, "Plums", "second"]]);
});

test("a card that leaves with typed text yields a line carrying that text, until it is dismissed", () => {
  const c = toCards([{ machine: "vps", items: parseItemList(read("item-list.json")).items }]).find((c) => c.agentKey === "vps/48810-1766246000000000");
  const reply = sendOf(c);
  const drafts = [{ card: c, press: { action: reply, answers: [{ ask: "old-flag", text: "Drop it" }] } }];
  assert.deepEqual(cardsLeft([], [c], drafts), []);
  const left = cardsLeft([], [], drafts);
  assert.equal(left.length, 1);
  assert.deepEqual(leftUnsent(left), left);
  assert.equal(left[0].reason, null);
  assert.equal(left[0].machine, "vps");
  assert.deepEqual(left[0].answers, [{ ask: "old-flag", text: "Drop it", question: c.item.asks[1].text }]);
  assert.equal(unsentHeadline(left[0]), `${reply.label}: not sent before the card left the list`);
  assert.deepEqual(dismissUnsent(left, left[0].number), []);
});

test("a card that leaves after a stale or failed press keeps the press's reason in its line", () => {
  const c = pickerCard(), press = typeOwn(c);
  const failed = pressEnded([], c, press, outcomeOf("act-result.stale.json"), [c]);
  const sameDraft = cardsLeft(failed, [], [{ card: c, press }]);
  assert.deepEqual(sameDraft, [{ ...failed[0], on: null }]);
  assert.equal(unsentHeadline(sameDraft[0]), "Type something else: the card, the ask or the button no longer exists");
  const edited = cardsLeft(failed, [], [{ card: c, press: { ...press, text: "Plums" } }]);
  assert.deepEqual(edited.map((e) => [e.text, e.reason, e.on]), [["Plums", null, null]]);
  const bare = pressEnded([], c, { action: { id: "dismiss", label: "Dismiss" } }, { result: "error", message: "no" }, [c]);
  assert.deepEqual(cardsLeft(bare, [], []).map((e) => [e.text, e.answers, e.reason, e.on]), [[null, [], "no", null]]);
});

test("a press that ends after its card left is a line at once", () => {
  const c = pickerCard(), press = typeOwn(c);
  assert.equal(pressEnded([], c, press, { result: "error", message: "gone" }, [])[0].on, null);
});

test("a state not yet read, or one listing the card under its machine's failed ls, leaves the card's entries on it", () => {
  const c = pickerCard(), press = typeOwn(c);
  const failed = pressEnded([], c, press, { result: "error", message: "no" }, [c]);
  const drafts = [{ card: c, press }];
  assert.deepEqual(cardsLeft(failed, null, drafts), failed);
  const kept = toCards([{ machine: "vps", items: parseItemList(read("item-list.picker.json")).items, error: "ssh: timed out" }]);
  assert.deepEqual(cardsLeft(failed, kept, drafts), failed);
});

test("a line shows what was typed as a code block, fenced past any backticks in it", () => {
  assert.equal(textMarkdown("  indented\n*b*"), "```\n  indented\n*b*\n```");
  assert.equal(textMarkdown("a ```` b"), "`````\na ```` b\n`````");
});

test("what an agent put in backticks copies, and web links open, and the text stays as it was", () => {
  for (const { text, presses } of JSON.parse(readFileSync(layouts + "text-spans.json", "utf8"))) {
    const pieces = textPieces(text);
    assert.equal(pieces.map((p) => p.text).join(""), text);
    assert.deepEqual(pieces.filter((p) => p.press !== null).map((p) => [p.press, p.text]), presses);
  }
});

// A block's pieces as context-blocks.json writes them: a piece that is more than
// text is in braces, its marks first.
const written = (pieces) => pieces.map((p) => {
  const marks = [p.bold && "bold", p.press].filter(Boolean).join(" ");
  return marks === "" ? p.text : `{${marks}:${p.text}${p.press === "open" ? `>${p.url}` : ""}}`;
}).join("");

test("what an agent wrote in Markdown shows as blocks, with its code to copy and its links to open", () => {
  for (const { text, blocks } of JSON.parse(readFileSync(layouts + "context-blocks.json", "utf8"))) {
    assert.deepEqual(contextBlocks(text).map((b) => [
      b.kind === "item" ? `item ${b.depth} ${b.marker}` : b.kind,
      ["code", "table"].includes(b.kind) ? b.text : written(contextPieces(b.text)),
    ]), blocks);
  }
});

test("a text view shows an ask's text as typed, its code with the copy sign after it and its links by their place", () => {
  const shown = (text, copied) => plainMarkdown(text, askPieces(text), copied);
  assert.equal(shown("**1.** a_b <i>\n\n  - x"), "\\*\\*1\\.\\*\\* a\\_b \\<i\\>\\\n\\\n\u00a0\u00a0\\- x");
  assert.equal(shown("Run `gh a` on x"), "Run `gh a`[⧉](crook:1) on x");
  assert.equal(shown("Run `gh a` on x", 1), "Run `gh a`[✓](crook:1) on x");
  assert.equal(shown("``a `b` ``"), "``a `b` ``[⧉](crook:0)".replace(":0", ":1"));
  assert.equal(shown("See https://x.dev/a_b.\n"), "See [https\\:\\/\\/x\\.dev\\/a\\_b](crook:1)\\.");
  assert.deepEqual(["crook:12", "crook:", "https://crook:1", "crook:1x"].map(linkedPiece), [12, NaN, NaN, NaN]);
});

test("a text view shows an agent's Markdown, with the copy sign after its code, its lines ended and no image", () => {
  const shown = (text, copied) => contextMarkdown(viewPieces(text), copied);
  assert.equal(shown("**a** `b`\n- c\n\n``d``"), "**a** `b`[⧉](crook:1)  \n- c\n\n``d``[⧉](crook:3)");
  assert.equal(shown("`b`", 1), "`b`[✓](crook:1)");
  assert.equal(shown("a\n\n    run `b`\n\tand `c`\n`d`"), "a\n\n    run `b`  \n\tand `c`  \n`d`[⧉](crook:5)");
  assert.deepEqual(viewPieces("`a\\|b`\n| `a\\|b` |").filter((p) => p.press === "copy").map((p) => p.copies ?? p.text), ["a\\|b", "a|b"]);
  assert.equal(shown("[`a` or `b`](https://x.dev) [`c`](d.ts)"), "[`a` or `b`](https://x.dev) [`c`[⧉](crook:7)](d.ts)");
  assert.equal(shown("[see `b` now](https://x.dev) ![i](https://y.dev)"), "[see `b` now](https://x.dev) !\\[i](https://y.dev)");
});

test("two cards that left keep a line each, also for the same button", () => {
  const items = parseItemList(read("item-list.json")).items;
  const reply = items.find((i) => i.actions.some((a) => a.input === "answers"));
  const [a, b] = toCards([{ machine: "vps", items: [reply, { ...reply, id: "t9:1:w1:turn" }] }]);
  const failed = { result: "error", message: "no" };
  const press = (c) => ({ action: sendOf(c), answers: [{ ask: c.item.asks[0].key, text: `for ${c.key}` }] });
  const one = pressEnded([], a, press(a), failed, []);
  const both = pressEnded(one, b, press(b), failed, []);
  assert.deepEqual(both.map((e) => e.answers[0].text), [`for ${a.key}`, `for ${b.key}`]);
});

test("what was filled in for an ask that left its listed card is a line; the rest stays", () => {
  const items = parseItemList(read("item-list.json")).items;
  const c = toCards([{ machine: "vps", items }]).find((c) => c.agentKey === "vps/48810-1766246000000000");
  const [first, second] = c.item.asks;
  const without = toCards([{ machine: "vps", items: items.map((i) => (i === c.item ? { ...i, asks: [first] } : i)) }]);
  const answers = [{ ask: first.key, text: "Yes" }, { ask: second.key, text: "Drop it" }];
  const left = cardsLeft([], without, [{ card: c, press: { action: sendOf(c), answers } }]);
  assert.deepEqual(left.map((e) => [e.on, e.answers.map((a) => a.text)]), [[null, ["Drop it"]]]);
  const typed = { ask: second.key, action: { id: "say", label: "Say", input: "text" }, text: "Later" };
  assert.deepEqual(cardsLeft([], without, [{ card: c, press: typed }]).map((e) => [e.on, e.text]), [[null, "Later"]]);
  const failed = pressEnded([], c, typed, { result: "error", message: "no" }, [c]);
  assert.deepEqual(cardsLeft(failed, without, [{ card: c, press: typed }]), [{ ...failed[0], on: null }]);
  const edited = cardsLeft(failed, without, [{ card: c, press: { ...typed, text: "Later, maybe" } }]);
  assert.deepEqual(edited.map((e) => [e.number, e.text, e.reason, e.on]), [[1, "Later, maybe", null, null]]);
});

test("the mod reminds to run crook setup while it and crook here differ, either way round", () => {
  assert.equal(versionReminder("1.2.0\n", "1.3.0\n"), "This mod is from crook 1.2.0, but crook here is 1.3.0: run crook setup.");
  assert.equal(versionReminder("1.3.0", "1.2.0"), "This mod is from crook 1.3.0, but crook here is 1.2.0: run crook setup.");
  assert.equal(versionReminder("1.2.0", "dev"), "This mod is from crook 1.2.0, but crook here is dev: run crook setup.");
});

test("the mod says nothing when unstamped, when the versions match, or when crook gave none", () => {
  assert.equal(versionReminder(null, "1.3.0"), null);
  assert.equal(versionReminder("1.3.0\n", "1.3.0"), null);
  assert.equal(versionReminder("1.3.0", null), null);
});

test("the mod prints its stamped version, or dev when it has none", () => {
  assert.equal(modVersion("2.0.1\n"), "2.0.1");
  assert.equal(modVersion(" 1.2.3 "), "1.2.3");
  assert.equal(modVersion(null), "dev");
  assert.equal(modVersion("  "), "dev");
});

test("the empty inbox says how many machines did not answer, as the Android app does", () => {
  assert.equal(unavailableText(0, 0), null);
  assert.equal(unavailableText(0, 3), null);
  assert.equal(unavailableText(1, 2), "(1 of 2 machines unavailable)");
  assert.equal(unavailableText(2, 2), "(2 of 2 machines unavailable)");
});

test("a list names the crook that sent it", () => {
  assert.equal(parseItemList(read("item-list.json")).crookVersion, "3.0.0");
  assert.equal(parseItemList(JSON.stringify({ protocolVersion: 7, items: [] })).crookVersion, null);
});

test("a card's info reads when the agent reported, the crook that listed it, its pid and turn, and shows the report laid out and the card without the report", () => {
  const report = { version: 8, writer: "crook", time: Date.UTC(2026, 11, 20, 12), turn: 9, ended: true, asks: [] };
  const agent = { address: "t1", status: "idle", pid: 7, turn: 12 };
  const item = { id: "t1:7:w9:turn", agent, asks: [], report: { raw: JSON.stringify(report), state: "ended" } };
  const info = debugInfo(item, { fetched: report.time + 30000, crookVersion: "3.0.0" }, report.time + 5 * 60000);
  assert.match(info.lines[0], /^Agent reported \d{4}-\d\d-\d\d \d\d:\d\d:\d\d, 5m ago$/);
  assert.match(info.lines[1], /^Cards fetched .*, 4m ago$/);
  assert.deepEqual(info.lines.slice(2), ["crook 3.0.0", "Terminal pid 7, Herdr turn 12, idle"]);
  assert.equal(info.report, JSON.stringify(report, null, 2));
  assert.deepEqual(JSON.parse(info.card), { id: "t1:7:w9:turn", agent, asks: [] });
});

test("a card's info says when the report is refused or missing, and is null from a crook that sends none", () => {
  const item = (report, agent) => ({ id: "7-1:3:stopped-1", agent: { address: "t1", status: "done", pid: 7, turn: 3, ...agent }, asks: [], report });
  const refused = debugInfo(item({ raw: "not json", error: "invalid character", state: "refused" }, { message: "Stopped" }), {}, 0);
  assert.deepEqual(refused.lines, ["Terminal pid 7, Herdr turn 3, done", "Herdr says: Stopped", "Report refused: invalid character"]);
  assert.equal(refused.report, "not json");
  const none = debugInfo(item({ state: "none" }), {}, 0);
  assert.deepEqual(none.lines, ["Terminal pid 7, Herdr turn 3, done", "The agent has reported nothing"]);
  assert.equal(none.report, null);
  assert.equal(debugInfo(item(undefined), {}, 0), null);
});

test("a card's info names no Herdr where Herdr says nothing of the agent", () => {
  const item = { id: "7-1:3:stopped-1", agent: { status: "error", pid: 7, turn: 3, message: "Overloaded" }, asks: [], report: { state: "none" } };
  assert.deepEqual(debugInfo(item, {}, 0).lines, ["Process 7, turn 3, error", "Its status says: Overloaded", "The agent has reported nothing"]);
});

test("an agent is called by its title, or else its place, its folder or its name", () => {
  const agent = { title: "api", address: "t1", folder: "/src/acme-api/", name: "7-1" };
  const names = ["title", "address", "folder"].map((gone) => { delete agent[gone]; return agentTitle(agent); });
  assert.deepEqual(names, ["t1", "acme-api", "7-1"]);
});

test("a list whose core could not read Herdr says so beside its cards", () => {
  const { items, unread } = parseItemList(read("item-list.upgraded.json"));
  assert.equal(items.length, 1);
  assert.equal(unread, "could not read Herdr: hc ls --json: exit status 1: no Herdr is running");
  assert.equal(parseItemList(read("item-list.json")).unread, null);
});

// A machine whose core can't read Herdr leaves out the cards that Herdr makes.
test("a card missing from a list that is not whole keeps its banner, and gets no second one", () => {
  const away = plan(["a"], ["a"], [], false, [], { answered: [] });
  assert.deepEqual([away.remove, [...away.seen]], [[], ["a"]]);
  assert.deepEqual(plan(["a"], [...away.seen], ["a"], false).post, []);
  assert.deepEqual(plan(["a"], [...away.seen], [], false).remove, [bannerGroup("a")]);
});

// What crook 6 left: the card of t12's repeat in turn 6 of its request of turn
// 5, on this computer and on another.
for (const machine of [null, "vps"]) {
  const at = (id) => (machine === null ? id : `${machine}/${id}`);
  const [card] = toCards([{ machine, items: parseItemList(read("item-list.upgraded.json")).items }]);
  const agent = at("48810-1766246000000000");
  const snooze = { key: at("t12:48810:w5:turn"), agentKey: at("t12"), request: at("t12:48810:w5"), blocked: false, until: 100 };

  test(`what crook 6 left of an agent moves to its name, ${machine ?? "here"}`, () => {
    const other = { ...snooze, key: at("t9:7:w1:turn"), agentKey: at("t9"), request: at("t9:7:w1") };
    const { snoozes, aware } = moveFormer([card], [snooze, other], { [at("t12")]: at("t12:48810:w5"), [at("t9")]: at("t9:7:w1") });
    assert.deepEqual(snoozes, [{ ...snooze, key: `${agent}:w5:turn`, agentKey: agent, request: `${agent}:w5` }, other]);
    assert.deepEqual(aware, { [agent]: `${agent}:w5`, [at("t9")]: at("t9:7:w1") });
    assert.deepEqual(awake([card], liveSnoozes(snoozes, [card], 50)), []);
    assert.deepEqual(awake([card], liveSnoozes(snoozes, [card], 100)), [card]);
    assert.deepEqual(moveFormer([card], snoozes, aware), { snoozes, aware });
  });

  test(`a snooze of another process that was in the terminal ends as before, ${machine ?? "here"}`, () => {
    const { snoozes } = moveFormer([card], [{ ...snooze, key: at("t12:7:w5:turn"), request: at("t12:7:w5") }], {});
    assert.deepEqual(liveSnoozes(snoozes, [card], 50), []);
  });

  test(`a refused label's card keeps its snooze and its banner, whatever crook 6 said of it, ${machine ?? "here"}`, () => {
    const [refused] = toCards([{ machine, items: [{ ...card.item, id: "48810-1766246000000000:9:stopped-ee7d93c7", request: undefined, former: { id: "t12:48810:9:stopped-", agent: "t12" } }] }]);
    const { snoozes } = moveFormer([refused], [{ ...snooze, key: at("t12:48810:9:stopped-0123abcd"), request: null }], {});
    assert.deepEqual(awake([refused], liveSnoozes(snoozes, [refused], 50)), []);
    const group = bannerGroup(at("t12:48810:9:stopped-0123abcd"));
    const upgraded = { ...quiet, delivered: new Set([group]), answered: new Set([machine]), known: [machine] };
    const first = bannerPlan({ ...upgraded, cards: [refused], seed: new Set([refused.key]) });
    assert.deepEqual([first.post, first.remove], [[], []]);
    const earlier = moveFormer([refused], [{ ...snooze, key: at("t12:48810:8:stopped-0123abcd"), request: null }], {});
    assert.deepEqual(liveSnoozes(earlier.snoozes, [refused], 50), []);
  });

  test(`the banner crook 6 posted for a card stays the card's, and goes with it, ${machine ?? "here"}`, () => {
    const group = bannerGroup(at("t12:48810:w6:turn"));
    const upgraded = { ...quiet, delivered: new Set([group]), answered: new Set([machine]), known: [machine] };
    const first = bannerPlan({ ...upgraded, cards: [card], seed: new Set([card.key]) });
    assert.deepEqual([first.post, first.remove], [[], []]);
    assert.deepEqual(bannerPlan({ ...upgraded, cards: [card], seen: first.seen, aware: first.aware }).post, []);
    assert.deepEqual(bannerPlan({ ...upgraded, cards: [], seen: first.seen, aware: first.aware }).remove, [group]);
  });
}

// A fetch's plan for the cards shown, after one that left `before`: its
// `seen` and `aware`, which the mod keeps between fetches.
const next = (before, cards, more = {}) => bannerPlan({ ...quiet, seen: before.seen, aware: before.aware, cards, ...more });
const start = { seen: new Set(), aware: {} };

test("a repeat of a request already alerted for gets no banner, whatever came between", () => {
  const first = next(start, [cardOf("w1:turn", { request: "w1" })]);
  assert.deepEqual(first.post, ["t1:7:w1:turn"]);
  // Its own turn runs: no card.
  const working = next(first, []);
  assert.deepEqual(next(working, [cardOf("w2:turn", { request: "w1" })]).post, []);
  // A card of the request the mod never saw, and a prompt between.
  const prompt = next(first, [cardOf("w2:blocked-a", { blocked: true })]);
  assert.deepEqual(prompt.post, ["t1:7:w2:blocked-a"]);
  assert.deepEqual(next(prompt, [cardOf("w4:turn", { request: "w1" })]).post, []);
});

test("a request never alerted for alerts, also when its first card was missed", () => {
  const first = next(start, [cardOf("w1:turn", { request: "w1" })]);
  assert.deepEqual(next(first, [cardOf("w3:turn", { request: "w3" })]).post, ["t1:7:w3:turn"]);
  assert.deepEqual(next(start, [cardOf("w4:turn", { request: "w3" })]).post, ["t1:7:w4:turn"]);
});

test("a request the operator acted on alerts when it is back", () => {
  const card = cardOf("w1:turn", { request: "w1" });
  const alerted = next(start, [card]);
  // A press that was stale, failed or got no answer, with the card still there.
  const pressed = { ...alerted, aware: unaware(alerted.aware, card) };
  assert.deepEqual(next(pressed, [card], { pressing: new Set([card.request]) }).post, []);
  assert.deepEqual(next(pressed, [card]).post, [card.key]);
  // Or a repeat of it, after the press.
  assert.deepEqual(next(pressed, [cardOf("w2:turn", { request: "w1" })]).post, ["t1:7:w2:turn"]);
  // A dismissed card back in other words is a new request.
  assert.deepEqual(next(pressed, [cardOf("w2:turn", { request: "w2" })]).post, ["t1:7:w2:turn"]);
});

test("no banner while a press of the request runs, also for a repeat that arrives then", () => {
  const card = cardOf("w1:turn", { request: "w1" });
  const pressed = { ...next(start, [card]), aware: {} };
  const during = next(pressed, [cardOf("w2:turn", { request: "w1" })], { pressing: new Set([card.request]) });
  assert.deepEqual(during.post, []);
  assert.deepEqual(next(during, [cardOf("w2:turn", { request: "w1" })]).post, ["t1:7:w2:turn"]);
});

test("a press, and a snooze, take the agent out of what the operator knows", () => {
  const card = cardOf("w1:turn", { request: "w1" }), other = cardOf("w1:turn", { agent: "t2", request: "w1" });
  const known = next(start, [card, other]).aware;
  assert.deepEqual(unaware(known, card), { [other.agentKey]: other.request });
});

test("a request the operator sees arrive, or that was there before the mod could see it, counts as known", () => {
  const card = cardOf("w1:turn", { request: "w1" });
  const looking = next(start, [card], { active: true });
  assert.deepEqual(looking.post, []);
  assert.deepEqual(next(looking, [cardOf("w2:turn", { request: "w1" })]).post, []);
  const seeded = next(start, [card], { seed: new Set([card.key]) });
  assert.deepEqual(seeded.post, []);
  assert.deepEqual(next(seeded, [cardOf("w2:turn", { request: "w1" })]).post, []);
});

test("a snooze of a request holds over its repeats, until its time is up or another request", () => {
  const card = cardOf("w1:turn", { request: "w1" }), s = [snoozeFor(card, SNOOZE_LENGTHS["1h"])];
  const repeat = cardOf("w2:turn", { request: "w1" });
  assert.deepEqual(awake([repeat], s), []);
  assert.deepEqual(liveSnoozes(s, [repeat], 1), s);
  assert.equal(liveSnoozes(s, [repeat], 1)[0].until, SNOOZE_LENGTHS["1h"]);
  // No card, or a status card, ends none, and the status card shows.
  const prompt = cardOf("w2:blocked-a", { blocked: true });
  assert.deepEqual(liveSnoozes(s, [], 1), s);
  assert.deepEqual(liveSnoozes(s, [prompt], 1), s);
  assert.deepEqual(keys(awake([prompt], s)), [prompt.key]);
  // A card of another request ends it.
  assert.deepEqual(liveSnoozes(s, [cardOf("w3:turn", { request: "w3" })], 1), []);
  assert.deepEqual(liveSnoozes(s, [repeat], SNOOZE_LENGTHS["1h"]), []);
});

test("a snoozed request alerts when its snooze ends, with its card there or at its next card", () => {
  const card = cardOf("w1:turn", { request: "w1" });
  const alerted = next(start, [card]);
  const snoozed = { ...next(alerted, []), aware: unaware(alerted.aware, card) };
  assert.deepEqual(next(snoozed, [card]).post, [card.key]);
  assert.deepEqual(next(snoozed, [cardOf("w2:turn", { request: "w1" })]).post, ["t1:7:w2:turn"]);
});

test("a card snoozed over a restart alerts when its snooze ends", () => {
  const card = cardOf("w1:turn", { request: "w1" });
  // At the restart's first answer, the snoozed card is not shown, so not seeded.
  const restarted = next({ seen: new Set(), aware: {} }, [], { seed: new Set() });
  assert.deepEqual(next(restarted, [card]).post, [card.key]);
});

test("a status card leaves what the operator knows as it is", () => {
  const first = next(start, [cardOf("w1:turn", { request: "w1" })]);
  const error = next(first, [cardOf("3:error-a")]);
  assert.deepEqual(error.post, ["t1:7:3:error-a"]);
  assert.deepEqual(error.aware, first.aware);
});

test("a card's request is qualified by its machine, as its key is", () => {
  const [c] = toCards([{ machine: "vps", items: [{ id: "t1:7:w2:turn", agent: { name: "t1", address: "t1" }, asks: [], actions: [], request: "t1:7:w1" }] }]);
  assert.equal(c.request, "vps/t1:7:w1");
  assert.equal(cardOf("3:error-a").request, null);
});

test("reactions are set beside each other on an agent's last card reacted to, and taken back", () => {
  const card = { key: "a1:3:turn", agentKey: "a1", request: "a1:w3" }, other = { key: "b1:1:turn", agentKey: "b1", request: null };
  const both = setReaction(setReaction({}, card, "context", true), card, "format", true);
  assert.deepEqual(reactionsTo(both, card), ["context", "format"]);
  assert.deepEqual(reactionsTo(setReaction(both, other, "context", true), card), ["context", "format"]);
  assert.deepEqual(setReaction(setReaction(both, card, "context", false), card, "format", false), {});
  const next = { ...card, key: "a1:4:turn", request: "a1:w4" };
  assert.deepEqual(reactionsTo(both, next), []);
  assert.equal(setReaction(both, next, "context", false), both);
  assert.deepEqual(reactionsTo(setReaction(both, next, "unneeded", true), card), []);
});

test("a card whose asks return, or whose screen could not be read for once, has its reactions still", () => {
  const card = { key: "a1:3:turn", agentKey: "a1", request: "a1:w3" };
  const set = setReaction({}, card, "context", true);
  assert.deepEqual(reactionsTo(set, { ...card, key: "a1:5:turn" }), ["context"]);
  const prompt = { key: "a1:3:blocked-ab", agentKey: "a1", request: null };
  const kept = setReaction({}, prompt, "context", true);
  assert.deepEqual(reactionsTo(kept, { ...prompt, key: "a1:3:unread" }), []);
  assert.deepEqual(reactionsTo(kept, prompt), ["context"]);
});

test("a reaction says what its card was, under the id its own core gave it", () => {
  const card = toCards([{ machine: "vps", items: parseItemList(read("item-list.json")).items }]).find((c) => c.item.request && c.item.asks.some((a) => a.options));
  const [command, json] = reactArgs(card, "context", true);
  const sent = JSON.parse(json);
  assert.equal(command, "react");
  assert.deepEqual([sent.item, sent.request, sent.reaction, sent.on], [card.item.id, card.item.request, "context", true]);
  assert.deepEqual(sent.card.asks.map((a) => a.key), card.item.asks.map((a) => a.key));
  assert.ok(sent.card.asks.some((a) => a.options?.every((o) => typeof o === "string")));
});

test("Context says what the agent said, and tells nothing more from what crook can't tell", () => {
  assert.equal(contextText({ context: "Red is louder.", contextRead: true }), "Red is louder.");
  assert.match(contextText({ contextRead: true }), /nothing more/);
  assert.match(contextText({}), /can't tell/);
});
