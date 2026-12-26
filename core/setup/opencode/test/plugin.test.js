import assert from "node:assert/strict"
import { EventEmitter } from "node:events"
import { mkdirSync, mkdtempSync, readdirSync, writeFileSync } from "node:fs"
import { connect } from "node:net"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { test } from "node:test"
import { answerer, listen } from "../answer.js"
import { leftWaiting, loading, promptsOf, readBack, reporter, stateOf, withSession } from "../follow.js"
import { hookRunner } from "../hook.js"
import { instruct } from "../server.js"

let ids = 0
const user = () => ({ id: `u${++ids}`, type: "user" })
const said = (...text) => ({
  id: `a${++ids}`,
  type: "assistant",
  content: [{ type: "tool", id: "t" }, ...text.map((t) => ({ type: "text", text: t }))],
})
const idle = (outcome = "succeeded", error) => ({ id: `i${++ids}`, type: "idle", outcome, error })
const settled = () => new Promise((resolve) => setTimeout(resolve, 5))

const started = { moment: "turn-start" }
const fresh = { moment: "session-start" }
const ended = (message) => ({ moment: "turn-end", message })

const compaction = () => ({ id: `c${++ids}`, type: "compaction" })
const inputOf = (messages, undone) => stateOf("s1", messages, { undone, whole: true })?.input

test("a session's state is its last turn's", () => {
  const first = [user(), said("One."), idle()]
  for (const [name, messages, want] of [
    ["no turn yet", [], fresh],
    ["a transcript that could not be loaded", undefined, started],
    ["running", [user()], started],
    ["running again", [...first, user()], started],
    ["ended", first, ended("One.")],
    ["ended on the last message's text, each part on its own line", [user(), said("Working."), said("Two.", "**Done:** all."), idle()], ended("Two.\n**Done:** all.")],
    ["ended with no text", [user(), said(), idle()], ended("")],
    ["a later turn said nothing: not the earlier turn's message", [...first, user(), idle()], ended("")],
    ["failed", [user(), said("Half"), idle("failed", { message: "No route." })], { moment: "turn-failed", message: "No route." }],
    ["interrupted", [user(), said("Half"), idle("interrupted")], ended("")],
    ["shut down in its turn: no idle message", [...first, user(), said("Half")], started],
    ["compacting", [...first, compaction()], ended("One.")],
    ["compacted", [...first, compaction(), idle()], ended("One.")],
    ["compacted in a turn", [...first, user(), compaction()], started],
    ["compacted before any turn", [compaction(), idle()], fresh],
  ]) {
    assert.deepEqual(inputOf(messages), want, name)
  }
})

test("a state has the turn's prompt, and its session", () => {
  const asked = { ...user(), text: "Fix it.\nSoon." }
  assert.deepEqual(inputOf([asked]), { ...started, prompt: asked.text })
  const state = stateOf("s1", [asked, said("Done."), idle()])
  assert.deepEqual(state.input, { ...ended("Done."), prompt: asked.text })
  const info = { title: "Fixing it", location: { directory: "/repo" } }
  assert.deepEqual(withSession(state, info).input, { ...state.input, session: { id: "s1", folder: "/repo", title: "Fixing it" } })
  for (const title of [undefined, "New session", "New session - 2026-12-23T07:42:04.128Z"]) {
    assert.equal(withSession(state, { title }).input.session.title, "", title)
  }
  assert.deepEqual(withSession(state).input.session, { id: "s1", folder: "", title: "" })
  const home = stateOf(null, [], { whole: true })
  assert.equal(withSession(home), home)
})

test("what the operator undid is not in the state", () => {
  const second = user()
  const messages = [user(), said("One."), idle(), second, said("Two."), idle()]
  assert.deepEqual(inputOf(messages, second.id), ended("One."))
  assert.deepEqual(inputOf(messages, messages[0].id), fresh)
})

// OpenCode's page of the newest 20, of a transcript that the state needs more of.
test("a state that the loaded messages do not hold is not told from them", () => {
  const asked = [user(), said("**Your move:** which?"), idle()]
  const undone = user()
  const long = [...asked, undone, ...Array.from({ length: 24 }, () => said("Step.")), said("**Your move:** undone?"), idle()]
  const shells = [...asked, ...Array.from({ length: 20 }, () => ({ id: `s${++ids}`, type: "shell" }))]
  for (const [name, messages, options] of [
    ["an undone turn longer than the page", long, { undone: undone.id }],
    ["a page with no turn in it", shells, {}],
    ["an undo at the page's start", [...asked, undone, ...long.slice(-19)], { undone: undone.id }],
  ]) {
    assert.equal(stateOf("s1", messages.slice(-20), options), undefined, name)
    assert.deepEqual(stateOf("s1", messages, options).input, ended("**Your move:** which?"), name)
  }
})

test("older messages are read a page at a time, only as far back as needed", async () => {
  const all = [1, 2, 3, 4, 5]
  const cursors = []
  const page = async (cursor) => {
    cursors.push(cursor)
    const end = cursor ?? all.length
    return { data: all.slice(Math.max(0, end - 2), end).reverse(), cursor: { next: end > 2 ? end - 2 : null } }
  }
  assert.deepEqual(await readBack(page, (m) => m.includes(3)), { messages: [2, 3, 4, 5], whole: false })
  assert.deepEqual(cursors.splice(0), [undefined, 3])
  assert.deepEqual(await readBack(page, () => false), { messages: all, whole: true })
})

// The inputs that a reporter sends for states, each reported before the next.
async function sentFor(...states) {
  const sent = []
  const reports = reporter(async (input) => void sent.push(input))
  for (const state of states) {
    reports.report(state)
    await settled()
  }
  return sent
}

test("each turn is reported once at its start and once at its end", async () => {
  const one = [user(), said("Done."), idle()]
  const two = [...one, user(), said("Done."), idle()]
  const sent = await sentFor(
    stateOf(null, [], { whole: true }),
    ...[one.slice(0, 1), one.slice(0, 2), one, one, two.slice(0, 4), two, two].map((m) => stateOf("s1", m)),
  )
  assert.deepEqual(sent, [fresh, started, ended("Done."), started, ended("Done.")])
})

test("a turn that declares nothing is told to have ended, once, and the next one starts", async () => {
  for (const [outcome, want] of [["failed", { moment: "turn-failed", message: "" }], ["interrupted", ended("")]]) {
    const turn = [user(), said("Half"), idle(outcome)]
    const sent = await sentFor(...[turn.slice(0, 2), turn, turn, [...turn, user()]].map((m) => stateOf("s1", m)))
    assert.deepEqual(sent, [started, want, started], outcome)
  }
})

test("loading a session's older messages, or compacting it, reports nothing", async () => {
  const older = [user(), said("One."), idle()]
  const last = [user(), said("Two."), idle()]
  const sent = await sentFor(
    ...[last, [...older, ...last], [...older, ...last, compaction()], [...older, ...last, compaction(), idle()]].map((m) => stateOf("s1", m)),
  )
  assert.deepEqual(sent, [ended("Two.")])
})

test("another session, or none, is reported, and so is going back", async () => {
  const asked = stateOf("s1", [user(), said("**Your move:** which?"), idle()])
  const sent = await sentFor(asked, stateOf(null, [], { whole: true }), asked, stateOf("s2", [user()]), stateOf("s3", [user()]))
  assert.deepEqual(sent, [asked.input, fresh, asked.input, started, started])
})

test("reports never overlap, and what changes meanwhile is the state at the end", async () => {
  const sent = []
  let release
  const reports = reporter((input) => (sent.push(input), new Promise((resolve) => (release = resolve))))
  const messages = [user(), said("One."), idle(), user(), said("Two."), idle()]
  for (const n of [1, 3, 4, 6]) reports.report(stateOf("s1", messages.slice(0, n)))
  await settled()
  assert.deepEqual(sent, [started])
  release()
  await settled()
  assert.deepEqual(sent, [started, ended("Two.")])
})

test("a stopped reporter reports nothing more", async () => {
  const sent = []
  const reports = reporter(async (input) => void sent.push(input))
  reports.stop()
  reports.report(stateOf(null, [], { whole: true }))
  await settled()
  assert.deepEqual(sent, [])
})

test("the prompts are those of the session and its subagents", () => {
  const lists = {
    s1: {
      permissions: [],
      forms: [
        { id: "f1", title: "Questions", metadata: { kind: "question" }, fields: [{ key: "q0", type: "multiselect", title: "Pick", description: "Which?", options: [{ label: "A", description: "First" }] }] },
        { id: "f2", title: "Sign in", fields: [{ key: "name", type: "string", title: "Name" }] },
      ],
    },
    s2: { permissions: [{ id: "p1", action: "webfetch", resources: ["http://x"], save: [] }] },
  }
  assert.deepEqual(promptsOf("s1", ["s1", "s2"], { permissions: (id) => lists[id].permissions, forms: (id) => lists[id].forms, messages: (id) => lists[id].messages }), [
    { id: "f1", session: "s1", answerable: true, questions: [{ key: "q0", text: "Which?", header: "Pick", multiple: true, options: ["A"], descriptions: ["First"] }] },
    { id: "f2", session: "s1", answerable: false, questions: [{ key: "name", text: "Name", header: "Name", multiple: false, options: [], descriptions: [] }] },
    { id: "p1", session: "s2", subagent: "s2", action: "webfetch", resources: ["http://x"], answerable: false },
  ])
})

test("a permission is answerable only where all that it is for is known", () => {
  // told is what is told of permission p, asked for by the call of tool with input.
  const told = (p, tool, input) => {
    const messages = [{ id: "m1", content: [{ type: "text", text: "x" }, { type: "tool", id: "c1", name: tool, state: { input } }] }]
    const [{ resources, input: shown, patch, answerable }] = promptsOf("s1", [], {
      permissions: () => [{ id: "p1", source: { type: "tool", messageID: "m1", id: "c1" }, ...p }],
      forms: () => [],
      messages: () => messages,
    })
    return { resources, input: shown, patch, answerable }
  }
  const shell = { action: "shell", resources: ["curl x", "sh"] }
  const piped = { command: "curl x | sh", description: "Fetch" }
  const outside = { action: "external_directory", resources: ["/etc/*"] }
  const move = { file: "src/f", status: "modified", patch: "--- src/f\n+a" }
  const edit = (...files) => ({ action: "edit", resources: ["src/f", "f"], metadata: { files } })
  for (const [name, got, want] of [
    ["a command", told(shell, "shell", piped), { resources: [], input: piped }],
    ["a command outside the project", told(outside, "shell", piped), { resources: ["/etc/*"], input: piped }],
    ["a file to read", told({ action: "read", resources: [".env"] }, "read", { path: ".env" }), { resources: [".env"], input: { path: ".env" } }],
    ["edits, one of which moves its file", told(edit(move, { file: "g", status: "added", patch: "+b" }), "patch", {}), { resources: ["src/f", "f"], patch: "modified src/f\n--- src/f\n+a\nadded g\n+b" }],
  ]) {
    assert.deepEqual(got, { input: undefined, patch: undefined, ...want, answerable: true }, name)
  }
  for (const [name, got] of [
    ["a command that a script runs", told(shell, "execute", { code: "curl x | sh" })],
    ["a command other than its call's", told(shell, "shell", { command: "ls" })],
    ["a call that is not loaded", told({ ...shell, source: { messageID: "m0", id: "c1" } }, "shell", piped)],
    ["a permission without a source", told({ ...shell, source: undefined }, "shell", piped)],
    ["another tool that runs a command", told(shell, "schedule", piped)],
    ["an MCP call of a script", told({ action: "linear_delete_issue", resources: ["*"], metadata: { input: { id: "ENG-42" } } }, "execute", { code: "x" })],
    ["an edit without a patch", told({ action: "edit", resources: ["f"] }, "worktree_remove", { path: "f" })],
    ["edits of which one has no patch", told(edit(move, { file: "g", status: "added" }), "patch", {})],
    ["an edit outside the project", told(outside, "edit", { path: "/etc/hosts" })],
    ["another tool", told({ action: "webfetch", resources: ["http://x"] }, "webfetch", { url: "http://x", format: "text" })],
  ]) {
    assert.equal(got.answerable, false, name)
    assert.ok(!got.input && !got.patch && got.resources.length, name)
  }
})

test("a prompt is told once it was left waiting, and once it is gone", async () => {
  const told = []
  const waiting = leftWaiting((prompts) => told.push(prompts.map((p) => p.id)), 30)
  const after = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
  waiting.show([{ id: "quick" }])
  await after(5)
  waiting.show([])
  await after(50)
  assert.deepEqual(told, [])
  waiting.show([{ id: "a" }])
  waiting.show([{ id: "a" }])
  await after(60)
  waiting.show([{ id: "a" }, { id: "b" }])
  assert.deepEqual(told, [["a"]])
  await after(60)
  waiting.show([])
  assert.deepEqual(told, [["a"], ["a", "b"], []])
  waiting.show([{ id: "c" }])
  waiting.stop()
  await after(50)
  assert.equal(told.length, 3)
})

test("prompts are reported after the state, and again after another state", async () => {
  const sent = []
  const reports = reporter(async (input) => void sent.push(input))
  const [a, b] = [stateOf("s1", [user()]), stateOf("s2", [user()])]
  const prompts = { moment: "prompts", prompts: [{ id: "p" }] }
  reports.report(a)
  reports.prompts(prompts.prompts)
  await settled()
  assert.deepEqual(sent.splice(0), [started, prompts])
  reports.report(a)
  await settled()
  assert.deepEqual(sent.splice(0), [])
  reports.report(b)
  await settled()
  assert.deepEqual(sent.splice(0), [started, prompts])
  reports.prompts([])
  await settled()
  assert.deepEqual(sent, [{ moment: "prompts", prompts: [] }])
})

test("a transcript that fails or is late is told as not loaded, and as loaded once it is", async () => {
  const told = []
  const tell = (loaded) => told.push(loaded)
  loading(Promise.resolve(), tell, 20)
  await settled()
  assert.deepEqual(told.splice(0), [true])
  loading(Promise.reject(new Error("gone")), tell, 20)
  await settled()
  assert.deepEqual(told.splice(0), [false])
  loading(new Promise((resolve) => setTimeout(resolve, 60)), tell, 10)
  await new Promise((resolve) => setTimeout(resolve, 100))
  assert.deepEqual(told, [false, true])
})

// The system text of a request of each session in ids, with crook's hook.
async function systemOf(hook, ...ids) {
  let request
  await instruct({
    session: {
      async get({ sessionID }) {
        if (sessionID === "gone") throw new Error("gone")
        return sessionID === "child" ? { parentID: "root" } : {}
      },
      hook: async (name, f) => (assert.equal(name, "context"), (request = f)),
    },
  }, hook)
  const texts = []
  for (const sessionID of ids) {
    const event = { sessionID, system: [] }
    await request(event)
    texts.push(event.system.map((part) => part.text).join())
  }
  return texts
}

test("a root session's agent is told at every request, and a subagent is not", async () => {
  const asked = []
  const hook = async (input) => (asked.push(input), "End on a line.")
  assert.deepEqual(await systemOf(hook, "root", "child", "root", "gone"), ["End on a line.", "", "End on a line.", ""])
  assert.deepEqual(asked, [{ instruct: true }])
})

test("crook is asked again after a run that failed, and not after one that gave no instruction", async () => {
  for (const [answers, want] of [
    [[undefined, undefined, "End on a line."], ["", "End on a line."]],
    [["", "End on a line."], ["", ""]],
  ]) {
    assert.deepEqual(await systemOf(async () => answers.shift(), "root", "root"), want)
  }
})

// A child process of the test's making.
function makeSpawn(act) {
  const calls = []
  const spawn = (command, args) => {
    const child = Object.assign(new EventEmitter(), { stdin: new EventEmitter(), stdout: new EventEmitter(), killed: false })
    child.stdout.setEncoding = () => {}
    child.stdin.end = (text) => calls.push([command, args, JSON.parse(text)])
    child.kill = () => (child.killed = true)
    calls.child = child
    setImmediate(() => act?.(child))
    return child
  }
  return { spawn, calls }
}

test("the hook is crook's, for the window's process, with the report as its input", async () => {
  const { spawn, calls } = makeSpawn((child) => (child.stdout.emit("data", "End on"), child.stdout.emit("data", " a line."), child.emit("close", 0)))
  assert.equal(await hookRunner(spawn, 42)({ instruct: true }), "End on a line.")
  assert.deepEqual([...calls], [["crook", ["hook", "opencode", "42"], { instruct: true }]])
})

test("a crook that is missing, fails or hangs raises nothing", async () => {
  const missing = makeSpawn((child) => (child.stdin.emit("error", new Error("EPIPE")), child.emit("error", new Error("ENOENT"))))
  assert.equal(await hookRunner(missing.spawn, 42)(started), undefined)
  const older = makeSpawn((child) => (child.stdout.emit("data", "usage"), child.emit("close", 2)))
  assert.equal(await hookRunner(older.spawn, 42)(started), undefined)
  const hung = makeSpawn()
  assert.equal(await hookRunner(hung.spawn, 42, 10)(started), undefined)
  assert.ok(hung.calls.child.killed)
  assert.equal(await hookRunner(() => { throw new Error("no") }, 42)(started), undefined)
})

// answering is an answerer of a window that shows turn and waiting, over a client
// that keeps what it is called with, or fails with failure.
function answering({ turn, waiting = [], failure } = {}) {
  const calls = []
  const call = (name) => async (input) => {
    calls.push([name, input])
    if (failure) throw failure
  }
  const client = { session: { prompt: call("prompt"), form: { reply: call("form") } }, permission: { reply: call("permission") } }
  const window = { turn, waiting }
  return { calls, window, ...answerer(client, () => window.turn, () => window.waiting) }
}
const sent = { refused: "" }
const movedOn = { refused: "the agent no longer waits for it" }
const verdict = (key, v) => ({ key, answer: JSON.stringify(v) })

test("a reply goes to the turn it answers, once", async () => {
  const a = answering({ turn: { id: "s1", end: "i1" } })
  const reply = { key: "i1", answer: "Blue." }
  assert.deepEqual(await Promise.all([a.give(reply), a.give(reply)]), [sent, movedOn])
  assert.deepEqual(a.calls, [["prompt", { sessionID: "s1", text: "Blue." }]])
  // The operator undid the reply, so the turn waits for one again.
  a.moved({ id: "s1" })
  a.moved({ id: "s1", end: "i1" })
  assert.deepEqual(await a.give(reply), sent)
  for (const turn of [undefined, { id: "s1" }, { id: "s1", end: "i2" }]) {
    a.window.turn = turn
    assert.deepEqual(await a.give(reply), movedOn)
  }
  assert.equal(a.calls.length, 2)
})

test("a permission is allowed once, or refused with the reason, also a subagent's", async () => {
  const a = answering({ waiting: [{ id: "p1", session: "s2", action: "shell" }] })
  assert.deepEqual(await a.give(verdict("p1", { allow: true })), sent)
  assert.deepEqual(await a.give(verdict("p1", { allow: false, why: "Too broad." })), sent)
  assert.deepEqual(await a.give(verdict("p1", { allow: false })), sent)
  assert.deepEqual(await a.give(verdict("p2", { allow: true })), movedOn)
  const to = { sessionID: "s2", requestID: "p1" }
  const denied = "The operator denied this through crook."
  assert.deepEqual(a.calls.map(([, input]) => input), [
    { ...to, decision: "once" },
    { ...to, decision: "reject", message: `${denied} Too broad.` },
    { ...to, decision: "reject", message: denied },
  ])
})

test("each question gets its own answer, a list where it takes several", async () => {
  const a = answering({ waiting: [{ id: "f1", session: "s1", questions: [{ key: "q0", multiple: false }, { key: "q1", multiple: true }] }] })
  assert.deepEqual(await a.give(verdict("f1", { allow: true, chosen: [["Red"], ["S", "My own, long"]] })), sent)
  assert.deepEqual(a.calls, [["form", { sessionID: "s1", formID: "f1", answer: { q0: "Red", q1: ["S", "My own, long"] } }]])
})

test("what OpenCode refuses is told, and a reply it refused can be sent again", async () => {
  const waiting = [{ id: "p1", session: "s1", action: "shell" }]
  const allow = verdict("p1", { allow: true })
  const refusal = { _tag: "ServiceUnavailableError", message: "no route" }
  // OpenCode may have it, as when the connection is lost.
  assert.deepEqual(await answering({ waiting, failure: new Error("Transport") }).give(allow), { unsure: true })
  assert.deepEqual(await answering({ waiting, failure: { _tag: "PermissionNotFoundError", message: "x" } }).give(allow), movedOn)
  assert.deepEqual(await answering({ waiting, failure: refusal }).give(allow), { refused: "OpenCode refused it: no route" })
  const a = answering({ turn: { id: "s1", end: "i1" }, failure: refusal })
  for (let i = 0; i < 2; i++) assert.deepEqual(await a.give({ key: "i1", answer: "Blue." }), { refused: "OpenCode refused it: no route" })
})

test("a window answers on a socket that goes with it", async () => {
  const dir = join(mkdtempSync(join(tmpdir(), "w")), "windows")
  mkdirSync(dir)
  // A window that was killed left one, as does one that runs, here this process's parent.
  for (const pid of [99999999, process.ppid]) writeFileSync(join(dir, String(pid)), "")
  const window = listen(async ({ key }) => ({ refused: key === "é" ? "" : "no" }), dir)
  const at = await window.at
  assert.deepEqual(readdirSync(dir).sort(), [String(process.pid), String(process.ppid)].sort())
  const ask = (line) =>
    new Promise((resolve, reject) => {
      let read = ""
      const c = connect(at, () => c.write(line))
      c.setEncoding("utf8").on("data", (text) => (read += text)).on("end", () => resolve(JSON.parse(read))).on("error", reject)
    })
  assert.deepEqual(await ask('{"key":"é"}\n'), { refused: "" })
  assert.deepEqual(await ask('{"key":"b"}\n'), { refused: "no" })
  assert.match((await ask("x\n")).refused, /could not read/)
  window.stop()
  assert.deepEqual(readdirSync(dir), [String(process.ppid)])
})
