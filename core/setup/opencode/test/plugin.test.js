import assert from "node:assert/strict"
import { EventEmitter } from "node:events"
import { test } from "node:test"
import { loading, reporter, stateOf } from "../follow.js"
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

const compaction = () => ({ id: `c${++ids}`, type: "compaction" })
const inputOf = (messages, undone) => stateOf("s1", messages, undone).input

test("a session's state is its last turn's", () => {
  const first = [user(), said("One."), idle()]
  for (const [name, messages, want] of [
    ["no turn yet", [], fresh],
    ["a transcript that could not be loaded", undefined, started],
    ["running", [user()], started],
    ["running again", [...first, user()], started],
    ["ended", first, ended("One.")],
    ["ended on the last message's text, each part on its own line", [user(), said("Working."), said("Two.", "**Done:** all."), idle()], ended("Two.\n**Done:** all.")],
    ["ended with no text", [user(), said(), idle()], started],
    ["a later turn said nothing: not the earlier turn's message", [...first, user(), idle()], started],
    ["failed", [user(), said("Half"), idle("failed")], started],
    ["interrupted", [user(), said("Half"), idle("interrupted")], started],
    ["shut down in its turn: no idle message", [...first, user(), said("Half")], started],
    ["compacting", [...first, compaction()], ended("One.")],
    ["compacted", [...first, compaction(), idle()], ended("One.")],
    ["compacted in a turn", [...first, user(), compaction()], started],
    ["compacted before any turn", [compaction(), idle()], fresh],
  ]) {
    assert.deepEqual(inputOf(messages), want, name)
  }
})

test("what the operator undid is not in the state", () => {
  const second = user()
  const messages = [user(), said("One."), idle(), second, said("Two."), idle()]
  assert.deepEqual(inputOf(messages, second.id), ended("One."))
  assert.deepEqual(inputOf(messages, messages[0].id), fresh)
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
    stateOf(null, []),
    ...[one.slice(0, 1), one.slice(0, 2), one, one, two.slice(0, 4), two, two].map((m) => stateOf("s1", m)),
  )
  assert.deepEqual(sent, [fresh, started, ended("Done."), started, ended("Done.")])
})

test("a turn that declares nothing leaves its label started, and the next one starts", async () => {
  for (const outcome of ["failed", "interrupted"]) {
    const turn = [user(), said("Half"), idle(outcome)]
    const sent = await sentFor(...[turn.slice(0, 2), turn, turn, [...turn, user()]].map((m) => stateOf("s1", m)))
    assert.deepEqual(sent, [started, started], outcome)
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
  const sent = await sentFor(asked, stateOf(null, []), asked, stateOf("s2", [user()]), stateOf("s3", [user()]))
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
  reports.report(stateOf(null, []))
  await settled()
  assert.deepEqual(sent, [])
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
