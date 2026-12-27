// What the web app makes of the servers' answers, kept free of the DOM so that
// `node --test` can load it. What it shares with the Herdr mod is in inbox.js.

import { KIND_CATEGORY, PROTOCOL_VERSION, actOutcome, parseItemList } from "./inbox.js";

// How long the page waits between its reads of a machine, while it is in view
// and while it is not.
export const READ_MS = 3000;
export const HIDDEN_READ_MS = 20000;
// How often it asks which machines there are.
export const MACHINES_READ_MS = 30000;

// How long after it opens the page shows the saved cards of a machine that has
// not answered. One that is awake answers sooner, so its old cards never show.
export const SAVED_CARDS_MS = 3000;
// How old the time saved with a list may get while its cards stay the same.
const SAVED_TIME_MS = 60000;

// A machine's list as the page saves it for its next visit, from the read that
// began at `at`; or `was`, the one saved last, while that still says as much.
export function listToSave(was, { items, reactions, crookVersion }, at) {
  const shown = (list) => JSON.stringify([list?.items, list?.reactions, list?.crookVersion]);
  if (was && at - was.at < SAVED_TIME_MS && shown(was) === shown({ items, reactions, crookVersion })) return was;
  return { protocolVersion: PROTOCOL_VERSION, at, items, reactions, crookVersion };
}

// A saved list, or null for none that this page can read.
export const savedList = (saved) => (saved?.protocolVersion === PROTOCOL_VERSION && Array.isArray(saved.items) ? saved : null);

// The hour of the day a snooze until the morning ends.
const MORNING = 9;

// When the clock here next shows the morning's hour, today or else tomorrow.
export function nextMorning(now) {
  const at = new Date(now);
  at.setHours(MORNING, 0, 0, 0);
  if (at.getTime() <= now) at.setDate(at.getDate() + 1);
  return at.getTime();
}

// A machine as the page names it: the first part of its tailnet name.
export const machineLabel = (name) => name.split(".")[0];

// A server's answer to a request for its cards. An answer of another protocol
// version, and a refusal, is an error that says so.
export function readList(status, text) {
  let body;
  try {
    body = JSON.parse(text);
  } catch {
    throw new Error(status === 502 ? "crook serve is not running there; run crook setup --phone on it" : `it answered HTTP ${status}`);
  }
  if (status !== 200) throw new Error(body?.message ?? `it answered HTTP ${status}`);
  if (Number.isInteger(body?.protocolVersion) && body.protocolVersion !== PROTOCOL_VERSION) {
    throw new Error(`its crook is ${body.protocolVersion < PROTOCOL_VERSION ? "older" : "newer"} than this page's; run crook self-upgrade on ${body.protocolVersion < PROTOCOL_VERSION ? "it" : "the machine this page is from"}`);
  }
  return { ...parseItemList(text), pressed: body.pressed ?? [] };
}

// The body of POST /v3/act for a press as inbox.js has them.
export function actBody(itemId, { ask, action, text, answers }) {
  return {
    item: itemId, action: action.id,
    ...(ask !== undefined && { ask }),
    ...(text !== undefined && { text }),
    ...(answers && { answers: answers.map(({ ask: key, text: answer, options, tick }) => ({
      ask: key, ...(answer !== undefined && { text: answer }), ...(options && { options }), ...(tick !== undefined && { action: tick }),
    })) }),
  };
}

// What came of a press the server answered.
export const pressOutcome = (status, text) => actOutcome({ code: status, stdout: text, stderr: `the machine answered HTTP ${status}` });

// A press without an answer: it may have gone through.
export const NO_ANSWER = { result: "error", refetch: true, message: "no answer came, so this may or may not have gone through; look at the agent before you send it again" };

// How a machine is doing: { mark, state }, `read` being its last reads as
// { at, error, answers, failures, unread }. One failed read may only be a blip.
export function health(read) {
  if (read?.failures > 1) return read.answers ? { mark: "!", state: "up, but gives no cards" } : { mark: "○", state: "not reached" };
  if (!read?.at) return { mark: "…", state: "connecting" };
  return read.unread ? { mark: "!", state: "some cards may be missing" } : { mark: "✓", state: "answered" };
}

// What is wrong with the machine called `name`, or null: { text, steps }, each
// step { text, command }. `machines` starts with the one the page is from. A
// read's `error` is null when the browser hid it, and its `answers` says whether
// anything answered at the machine's address.
export function diagnose(name, machines, reads) {
  const read = reads.get(name);
  if (!(read?.failures > 1)) return read?.unread ? { text: read.unread, steps: [] } : null;
  if (read.error) return { text: read.error, steps: [] };
  const setup = { text: "If it is awake and connected, set up its server again. On it, run:", command: "crook setup --phone" };
  if (read.answers) {
    const text = "it is up, but its crook does not answer this page", restart = { text: "Its server may have stopped or be stuck. On it, run:", command: "crook setup --phone" };
    if (name === machines[0].name) return { text, steps: [restart] };
    return { text, steps: [
      { text: "Its crook may be older than the web app. On it, run:", command: "crook self-upgrade" },
      restart,
      { text: `It and ${machineLabel(machines[0].name)} may not be paired. Each must list the other; on both, run:`, command: "crook peer ls" },
    ] };
  }
  const silent = (m) => reads.get(m.name)?.failures > 1 && !reads.get(m.name).answers;
  if (!machines.every(silent)) {
    return { text: "nothing answers there", steps: [{ text: "Check that it is awake and connected to Tailscale." }, setup] };
  }
  const here = { text: "Check that Tailscale is connected on this device." };
  return machines.length > 1
    ? { text: "no machine answers, so the trouble is likely on this device", steps: [here] }
    : { text: "nothing answers there, or this device is offline", steps: [here, { text: "Check that the machine is awake and connected to Tailscale." }, setup] };
}

// Whether every machine has answered with all it has, so that no card means
// that none waits.
export const allAnswered = (machines, reads) => machines.every((m) => health(reads.get(m.name)).state === "answered");

// Whether the card of a notification, by its data, has left: a read of its
// machine that began after it was shown does not have it.
export const settledSince = (data, reads, cards) => reads.get(data?.machine)?.at > data?.at && !cards.some((c) => c.key === data.card);

// Whether whoever looks at the page has seen what a notification, by its data,
// says: its machine was read since it was shown, or is none of the page's.
export const seenSince = (data, machines, reads) => !machines.some((m) => m.name === data?.machine) || reads.get(data.machine)?.at > data.at;

// The bytes of a base64url text.
export const fromBase64url = (text) => Uint8Array.from(atob(text.replaceAll("-", "+").replaceAll("_", "/")), (c) => c.charCodeAt(0));

export const toBase64 = (bytes) => btoa(String.fromCharCode(...new Uint8Array(bytes)));

// The body of POST /v3/web/register, for a push subscription's JSON and the
// JWK it was made for, and the kinds of ask to send no notification of.
export function registration(browser, subscription, jwk, quiet, skipKinds) {
  const bytes = (text) => toBase64(fromBase64url(text));
  return {
    browser, endpoint: subscription.endpoint, publicKey: bytes(subscription.keys.p256dh), auth: bytes(subscription.keys.auth),
    signingKey: bytes(jwk.d), quiet, ...(skipKinds.length > 0 && { skipKinds }),
  };
}

// The kinds of ask that can wait: the agent is finished, or at a limit that
// ends by itself.
export const CAN_WAIT = Object.keys(KIND_CATEGORY).filter((kind) => ["limited", "done"].includes(KIND_CATEGORY[kind]));

// How a machine's assistant is doing, in words. `newest` is the setting that
// the page shows, the last one made on any machine.
export function assistantLine({ state, error }, newest) {
  if (error) return error;
  if (!state) return "asking it";
  const { setting, problem } = state;
  const is = setting.on ? "on" : "off";
  if (problem) return `${is}, and it can't work: ${problem}`;
  if (!sameWords(setting, newest)) return `${is}, with other instructions or repos; press Save to give it these`;
  return sameWait(setting, newest) ? is : `${is}, with another wait; press Save to give it this one`;
}

export const sameWords = (a, b) => a.instructions === b.instructions && String(a.mergeRepos) === String(b.mergeRepos);

// Whether two settings have a card wait as long. One of a crook that has no such
// wait, or a field left empty, differs from none.
export const sameWait = (a, b) => a.waitSeconds === undefined || b.waitSeconds === undefined || a.waitSeconds === b.waitSeconds;

// The last setting made on any of the machines' assistants, its wait being the
// last one set on any, or null when none has answered.
export function newestSetting(assistants) {
  const settings = assistants.filter((a) => a.state).map((a) => a.state.setting);
  const last = (all, at) => all.reduce((newest, s) => (!newest || at(s) > at(newest) ? s : newest), null);
  const newest = last(settings, (s) => s.changedAtMs);
  const wait = last(settings.filter((s) => s.waitSeconds !== undefined), (s) => s.waitChangedAtMs ?? 0);
  return newest && { ...newest, waitSeconds: wait?.waitSeconds };
}

// Whether the switch for all the assistants shows on: one that is on is enough to
// need turning off. One that did not answer last can't be, so it counts only when
// none did, and never keeps the others from being turned on.
export function anyOn(assistants) {
  const known = assistants.filter((a) => a.state), answered = known.filter((a) => !a.error);
  return (answered.length ? answered : known).some((a) => a.state.setting.on);
}

// What the assistants did on all machines, by name, the latest first.
export const allActs = (byMachine) => [...byMachine].flatMap(([machine, a]) => (a.state?.acts ?? []).map((act) => ({ machine, ...act }))).sort((a, b) => b.atMs - a.atMs);

export const reposIn = (text) => text.split(/[\s,]+/).filter(Boolean);
