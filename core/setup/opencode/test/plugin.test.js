import assert from "node:assert/strict"
import { EventEmitter } from "node:events"
import { test } from "node:test"
import { follow, reportOf } from "../follow.js"
import { hookRunner } from "../hook.js"
import { instruct } from "../server.js"

let ids = 0
const user = () => ({ id: `u${++ids}`, type: "user" })
const said = (...text) => ({
  id: `a${++ids}`,
  type: "assistant",
  content: [{ type: "tool", id: "t" }, ...text.map((t) => ({ type: "text", text: t }))],
})
const idle = (outcome = "succeeded") => ({ id: `i${++ids}`, type: "idle", outcome })
const settled = () => new Promise((resolve) => setTimeout(resolve, 5))

const started = { moment: "turn-start" }
const fresh = { moment: "session-start" }
const ended = (message) => ({ moment: "turn-end", message })

// A window over sessions the test changes. Every hook run is recorded, and
// waits for release when held.
function makeWindow({ held = false } = {}) {
  const w = {
    sessions: {}, at: undefined, sent: [], loads: [], running: 0, most: 0, waiting: [],
    load: async () => {},
  }
  const session = (id) => w.sessions[id] ?? { status: "idle", messages: [] }
  w.follower = follow(
    {
      async hook(input) {
        w.sent.push(input)
        w.most = Math.max(w.most, ++w.running)
        if (held) await new Promise((resolve) => w.waiting.push(resolve))
        w.running--
      },
      shown: () => w.at,
      status: (id) => session(id).status,
      messages: (id) => session(id).messages,
      load: (id) => (w.loads.push(id), w.load(id)),
    },
    20,
  )
  w.look = async () => (w.follower.look(), await settled())
  w.show = async (id) => ((w.at = id), await w.look())
  w.start = async (id) => {
    const s = (w.sessions[id] ??= { status: "idle", messages: [] })
    s.status = "running"
    s.messages = [...s.messages, user()]
    await w.look()
  }
  w.end = async (id, message, outcome) => {
    const s = w.sessions[id]
    s.status = "idle"
    s.messages = [...s.messages, said(message), idle(outcome)]
    await w.look()
  }
  return w
}

test("a session's state is what is reported", () => {
  const first = [user(), said("One."), idle()]
  for (const [name, status, messages, want] of [
    ["no turn yet", "idle", [], fresh],
    ["running", "running", [user()], started],
    ["running again", "running", [...first, user()], started],
    ["ended", "idle", first, ended("One.")],
    ["ended on the last message's text, in all its parts", "idle", [user(), said("Working."), said("Two", " parts.")].concat(idle()), ended("Two parts.")],
    ["ended with no text", "idle", [user(), said(), idle()], started],
    ["a later turn said nothing: not the earlier turn's message", "idle", [...first, user(), idle()], started],
    ["failed", "idle", [user(), said("Half"), idle("failed")], started],
    ["interrupted", "idle", [user(), said("Half"), idle("interrupted")], started],
    ["shut down in its turn: no idle message", "idle", [...first, user(), said("Half")], started],
  ]) {
    assert.deepEqual(reportOf(status, messages).input, want, name)
  }
})

test("a new session's turns, each reported once", async () => {
  const w = makeWindow()
  await w.show(undefined)
  w.at = "s1"
  await w.start("s1")
  await w.look()
  await w.end("s1", "Done.")
  await w.look()
  await w.start("s1")
  await w.end("s1", "Done.")
  assert.deepEqual(w.sent, [fresh, started, ended("Done."), started, ended("Done.")])
})

test("a turn that fails or is interrupted leaves its label started", async () => {
  for (const outcome of ["failed", "interrupted"]) {
    const w = makeWindow()
    w.at = "s1"
    await w.start("s1")
    await w.end("s1", "Half", outcome)
    assert.deepEqual(w.sent, [started], outcome)
    await w.start("s1")
    assert.deepEqual(w.sent, [started, started], outcome)
  }
})

test("/new clears the last session's asks, and going back restores them", async () => {
  const w = makeWindow()
  w.at = "s1"
  await w.start("s1")
  await w.end("s1", "**Your move:** which?")
  await w.show(undefined)
  await w.show("s1")
  assert.deepEqual(w.sent, [started, ended("**Your move:** which?"), fresh, ended("**Your move:** which?")])
})

test("a turn that ends out of sight is reported on return, and one still running as started", async () => {
  const w = makeWindow()
  w.at = "s1"
  await w.start("s1")
  await w.show("s2")
  await w.end("s1", "**Your move:** which?")
  assert.deepEqual(w.sent, [started, fresh])
  await w.show("s1")
  assert.deepEqual(w.sent.at(-1), ended("**Your move:** which?"))
  await w.start("s2")
  await w.show("s2")
  assert.deepEqual(w.sent.at(-1), started)
})

test("another window's session reports nothing", async () => {
  const w = makeWindow()
  await w.show("s1")
  await w.start("s2")
  await w.end("s2", "**Your move:** which?")
  assert.deepEqual(w.sent, [fresh])
})

test("reports never overlap, and what is missed meanwhile is the state at the end", async () => {
  const w = makeWindow({ held: true })
  w.at = "s1"
  await w.start("s1")
  await w.end("s1", "One.")
  await w.start("s1")
  await w.end("s1", "Two.")
  assert.deepEqual(w.sent, [started])
  w.waiting.shift()()
  await settled()
  assert.deepEqual(w.sent, [started, ended("Two.")])
  assert.equal(w.most, 1)
})

test("a session left while it loads is not reported", async () => {
  const w = makeWindow()
  w.sessions.s1 = { status: "idle", messages: [user(), said("**Your move:** old?"), idle()] }
  let finish
  w.load = (id) => (id === "s1" ? new Promise((resolve) => (finish = resolve)) : undefined)
  await w.show("s1")
  await w.show("s2")
  finish()
  await settled()
  assert.deepEqual(w.sent, [fresh])
  assert.deepEqual(w.loads, ["s1", "s2"])
})

test("a transcript that fails to load, or hangs, does not stop the reports", async () => {
  for (const load of [() => Promise.reject(new Error("gone")), () => new Promise(() => {})]) {
    const w = makeWindow()
    w.load = load
    w.sessions.s1 = { status: "idle", messages: [user(), said("Hi."), idle()] }
    await w.show("s1")
    await new Promise((resolve) => setTimeout(resolve, 40))
    assert.deepEqual(w.sent, [ended("Hi.")])
  }
})

// The system text of a request of session id, with instruction from crook.
async function systemOf(id, instruction, get = async ({ sessionID }) => (sessionID === "child" ? { parentID: "root" } : {})) {
  let hook
  await instruct({ session: { get, hook: async (name, f) => (assert.equal(name, "context"), (hook = f)) } }, instruction)
  const event = { sessionID: id, system: [] }
  await hook(event)
  return event.system
}

test("a root session's agent is told, and a subagent is not", async () => {
  assert.deepEqual(await systemOf("root", Promise.resolve("End on a line.")), [{ type: "text", text: "End on a line." }])
  assert.deepEqual(await systemOf("child", Promise.resolve("End on a line.")), [])
})

test("with no instruction, or a session that cannot be read, the request goes on", async () => {
  assert.deepEqual(await systemOf("root", Promise.resolve("")), [])
  assert.deepEqual(await systemOf("root", Promise.resolve("End on a line."), async () => { throw new Error("gone") }), [])
})

test("a stopped window reports nothing more", async () => {
  const w = makeWindow()
  w.follower.stop()
  await w.show("s1")
  assert.deepEqual(w.sent, [])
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
  assert.equal(await hookRunner(missing.spawn, 42)(started), "")
  const older = makeSpawn((child) => (child.stdout.emit("data", "usage"), child.emit("close", 2)))
  assert.equal(await hookRunner(older.spawn, 42)(started), "")
  const hung = makeSpawn()
  assert.equal(await hookRunner(hung.spawn, 42, 10)(started), "")
  assert.ok(hung.calls.child.killed)
  assert.equal(await hookRunner(() => { throw new Error("no") }, 42)(started), "")
})
