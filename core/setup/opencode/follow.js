// Follows the root session an OpenCode window shows, and reports its state to
// `crook hook`, whose input is core/writer/harness.go's openCodeInput.

// loadTimeout is how many milliseconds a session's transcript may take to
// load before the session is reported as it is known.
const loadTimeout = 10_000

// reportOf is what to tell `crook hook` of a session, and the turn it is
// about, named by the idle message before it. OpenCode ends each turn with an
// idle message, but one that a shutdown cut off, which goes on later.
export function reportOf(status, messages) {
  const ends = messages.flatMap((m, i) => (m.type === "idle" ? [i] : []))
  const last = ends.at(-1) ?? -1
  const unfinished = messages.slice(last + 1).some((m) => m.type === "user" || m.type === "assistant")
  if (status === "running" || unfinished) return { input: { moment: "turn-start" }, turn: messages[last]?.id }
  if (last < 0) return { input: { moment: "session-start" } }

  const before = ends.at(-2) ?? -1
  const turn = messages[before]?.id
  const message = messages
    .slice(before + 1, last)
    .findLast((m) => m.type === "assistant")
    ?.content.filter((part) => part.type === "text")
    .map((part) => part.text)
    .join("")
  // A turn that ended any other way declared nothing, which does not say that
  // nothing is owed: its label stays that of a started turn.
  if (messages[last].outcome !== "succeeded" || !message) return { input: { moment: "turn-start" }, turn }
  return { input: { moment: "turn-end", message }, turn }
}

// follow reports the session that shown names, or that the window shows none,
// each time look is called and it has changed. It takes:
//   hook(input)      runs `crook hook`, and resolves to what it printed
//   shown()          the id of the root session shown, or undefined
//   status(id)       "running" or "idle"
//   messages(id)     the session's transcript, as far as it is loaded
//   load(id)         loads the transcript
//   tell(id, text)   gives the session's agent an instruction
export function follow({ hook, shown, status, messages, load, tell }, timeout = loadTimeout) {
  let stopped = false
  let looking = false
  let again = false
  let loaded
  let reported
  const told = new Set()
  const instruction = hook({ instruct: true })

  // Not in the order of the reports: a new session's first request leaves
  // within milliseconds.
  async function instruct() {
    const id = shown()
    if (id === undefined || told.has(id)) return
    told.add(id)
    try {
      const text = await instruction
      if (text && !stopped) await tell(id, text)
    } catch {
      // The session may not be created yet; its creation calls look again.
      told.delete(id)
    }
  }

  async function report() {
    const id = shown()
    if (id !== undefined && id !== loaded) {
      await within(timeout, load(id))
      if (shown() !== id) {
        again = true
        return
      }
    }
    loaded = id
    const { input, turn } = id === undefined ? { input: { moment: "session-start" } } : reportOf(status(id), messages(id))
    const key = JSON.stringify([id, input.moment, turn])
    if (key === reported) return
    reported = key
    await hook(input)
  }

  // One report runs at a time, as the contract asks of a writer. What changes
  // meanwhile is one more look at the end.
  async function look() {
    if (stopped) return
    void instruct()
    again = true
    if (looking) return
    looking = true
    try {
      while (again && !stopped) {
        again = false
        await report()
      }
    } catch {
      // A state that cannot be read is not reported; the next look tries again.
    } finally {
      looking = false
    }
  }

  return { look: () => void look(), stop: () => void (stopped = true) }
}

// within waits for promise, however it ends, for at most ms.
function within(ms, promise) {
  let timer
  const late = new Promise((resolve) => (timer = setTimeout(resolve, ms)))
  return Promise.race([Promise.resolve(promise).catch(() => {}), late]).finally(() => clearTimeout(timer))
}
