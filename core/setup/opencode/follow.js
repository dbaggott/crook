// Reads the state of the session an OpenCode window shows from its transcript,
// and reports it to `crook hook`, whose input is core/writer/harness.go's
// openCodeInput.

// loadTimeout is how many milliseconds a transcript may take to load before
// its session's state is reported as not known.
const loadTimeout = 10_000

const spoken = (m) => m.type === "user" || m.type === "assistant"

// stateOf is the state of session id, null for a new one, whose transcript is
// messages, or undefined when that could not be loaded. The operator has undone
// the messages from the one with the id undone.
//
// It is the last turn's: input is what to tell `crook hook`, and end the id of
// the idle message that OpenCode ends a turn with, absent while the turn goes
// on. What runs without a user's or an agent's message, such as a compaction,
// is no turn.
export function stateOf(id, messages, undone) {
  if (!messages) return { id, input: { moment: "turn-start" } }
  const cut = messages.findIndex((m) => m.id === undone)
  const seen = cut < 0 ? messages : messages.slice(0, cut)
  const last = seen.findLastIndex(spoken)
  if (last < 0) return { id, input: { moment: "session-start" } }
  const idle = seen.slice(last).find((m) => m.type === "idle")
  if (!idle) return { id, input: { moment: "turn-start" } }

  const turn = seen.slice(seen.findLastIndex((m, i) => i < last && m.type === "idle") + 1, last + 1)
  const message = turn
    .findLast((m) => m.type === "assistant")
    ?.content.filter((part) => part.type === "text")
    .map((part) => part.text)
    .join("\n")
  // A turn that ended any other way declared nothing, which does not say that
  // nothing is owed: its label stays that of a started turn.
  if (idle.outcome !== "succeeded" || !message) return { id, end: idle.id, input: { moment: "turn-start" } }
  return { id, end: idle.id, input: { moment: "turn-end", message } }
}

// isReported is whether the label that state last left says next already: the
// same state, or the end of its turn when that declared nothing.
function isReported(last, next) {
  return (
    last?.id === next.id && last.input.moment === next.input.moment && (last.end === next.end || last.end === undefined)
  )
}

// reporter reports each new state it is given through hook, which resolves
// once its run is done. One report runs at a time, as the contract asks of a
// writer. Of the states given meanwhile, the last is reported.
export function reporter(hook) {
  let next
  let last
  let running = false
  let stopped = false

  async function run() {
    running = true
    while (next && !stopped) {
      const state = next
      next = undefined
      const reported = isReported(last, state)
      last = state
      if (!reported) await hook(state.input)
    }
    running = false
  }

  return {
    report(state) {
      next = state
      if (!running) void run()
    },
    stop: () => void (stopped = true),
  }
}

// loading calls told with whether transcript, a promise, has loaded: with false
// when it fails or takes longer than timeout, and with true once it has.
export function loading(transcript, told, timeout = loadTimeout) {
  const timer = setTimeout(() => told(false), timeout)
  const done = (loaded) => {
    clearTimeout(timer)
    told(loaded)
  }
  transcript.then(
    () => done(true),
    () => done(false),
  )
}
