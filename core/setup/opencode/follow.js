// Reads the state of the session an OpenCode window shows from its transcript,
// and reports it to `crook hook`, whose input is core/writer/harness.go's
// openCodeInput.

// loadTimeout is how many milliseconds a transcript may take to load before
// its session's state is reported as not known.
const loadTimeout = 10_000

const spoken = (m) => m.type === "user" || m.type === "assistant"

// stateOf is the state of session id, null for a new one, whose transcript ends
// on messages, or is not known when they are undefined. whole is whether they
// are all of it, and the operator has undone those from the one with the id
// undone. It is undefined when messages do not go back far enough to tell.
//
// It is the last turn's: input is what to tell `crook hook`, and end the id of
// the idle message that OpenCode ends a turn with, absent while the turn goes
// on. What runs without a user's or an agent's message, such as a compaction,
// is no turn.
export function stateOf(id, messages, { undone, whole = false } = {}) {
  if (!messages) return { id, input: { moment: "turn-start" } }
  const cut = undone === undefined ? -1 : messages.findIndex((m) => m.id === undone)
  if (undone !== undefined && cut < 0 && !whole) return undefined
  const seen = cut < 0 ? messages : messages.slice(0, cut)
  const last = seen.findLastIndex(spoken)
  if (last < 0) return whole ? { id, input: { moment: "session-start" } } : undefined
  const prompt = seen.findLast((m) => m.type === "user")?.text
  const asked = prompt ? { prompt } : {}
  const idle = seen.slice(last).find((m) => m.type === "idle")
  if (!idle) return { id, input: { moment: "turn-start", ...asked } }

  const turn = seen.slice(seen.findLastIndex((m, i) => i < last && m.type === "idle") + 1, last + 1)
  const message = turn
    .findLast((m) => m.type === "assistant")
    ?.content.filter((part) => part.type === "text")
    .map((part) => part.text)
    .join("\n")
  const end = { id, end: idle.id }
  if (idle.outcome === "failed") return { ...end, input: { moment: "turn-failed", message: idle.error?.message ?? "", ...asked } }
  // A turn that ended any other way declared nothing.
  return { ...end, input: { moment: "turn-end", message: (idle.outcome === "succeeded" && message) || "", ...asked } }
}

// isReported is whether next is the state last, which was reported.
function isReported(last, next) {
  return last?.id === next.id && last.input.moment === next.input.moment && last.end === next.end
}

// withSession is state with what to tell `crook hook` of its session, info being
// what OpenCode says of that, if anything. The home screen has none, and a
// title that OpenCode made only of the time is none.
export function withSession(state, info) {
  if (state.id === null) return state
  const title = info?.title ?? ""
  const session = { id: state.id, folder: info?.location?.directory ?? "", title: /^New session( - \d|$)/.test(title) ? "" : title }
  return { ...state, input: { ...state.input, session } }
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

// readBack reads a transcript from its end, a page at a time, until enough
// says that the messages read are. page resolves to the page at a cursor,
// newest message first, and the first page has none. whole is whether it read
// the transcript to its start.
export async function readBack(page, enough) {
  let messages = []
  let cursor
  do {
    const { data, cursor: at } = await page(cursor)
    messages = [...data.toReversed(), ...messages]
    cursor = at.next ?? undefined
  } while (cursor && !enough(messages))
  return { messages, whole: !cursor }
}
