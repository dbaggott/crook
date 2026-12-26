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

// promptsOf are the prompts that session id and its subagents' sessions, family,
// show the operator: what permissions, forms and messages list of each, if
// anything. A permission is answerable when the operator can read all that it is
// for (wholeOf), and a form when it is the agent's own questions: an MCP
// server's can have fields of any type.
export function promptsOf(id, family, { permissions, forms, messages }) {
  return [...new Set([id, ...family])].flatMap((of) => {
    const subagent = of === id ? {} : { subagent: of }
    return [
      ...(permissions(of) ?? []).map((p) => {
        const whole = wholeOf(p, messages(of))
        return { id: p.id, session: of, ...subagent, action: p.action, resources: [...p.resources], ...whole, answerable: Boolean(whole) }
      }),
      ...(forms(of) ?? []).map((f) => ({
        id: f.id,
        session: of,
        ...subagent,
        answerable: f.metadata?.kind === "question",
        questions: f.fields.map((q) => ({
          key: q.key,
          text: q.description || q.title || f.title || "",
          header: q.title ?? "",
          multiple: q.type === "multiselect",
          options: (q.options ?? []).map((o) => o.label),
          descriptions: (q.options ?? []).map((o) => o.description ?? ""),
        })),
      })),
    ]
  })
}

// readWhole are the tools whose input says all that a call of theirs does.
const readWhole = ["shell", "read"]

// wholeOf is all that permission p is for, or undefined where that is not known
// to be all: only the shapes here are. A tool call made by a script has the
// script as its source, and a shell command's resources are only parts of it.
function wholeOf(p, messages) {
  if (p.action === "edit") {
    const files = p.metadata?.files ?? []
    if (!files.length || !files.every((f) => f.patch)) return undefined
    return { patch: files.map((f) => `${f.status} ${f.file}\n${f.patch}`).join("\n") }
  }
  const message = messages?.find((m) => m.id === p.source?.messageID)
  const call = message?.content?.find((part) => part.type === "tool" && part.id === p.source.id)
  const input = call?.state?.input
  if (!readWhole.includes(call?.name) || ![call.name, "external_directory"].includes(p.action) || !input || typeof input !== "object") return undefined
  if (p.action !== "shell") return { input }
  // A plugin can have changed the command since.
  return p.resources.every((r) => input.command?.includes(r)) ? { resources: [], input } : undefined
}

// promptPatience is how many milliseconds a prompt may take to be answered
// before it is reported.
const promptPatience = 6_000

// leftWaiting calls told with the prompts shown that were left waiting for
// patience, whenever those are others. show gives it all that are shown.
export function leftWaiting(told, patience = promptPatience) {
  const since = new Map()
  let shown = []
  let waiting = ""
  let timer

  function look() {
    clearTimeout(timer)
    const now = Date.now()
    const due = shown.filter((p) => now - since.get(p.id) >= patience)
    const ids = JSON.stringify(due.map((p) => p.id))
    if (ids !== waiting && (waiting || due.length)) told(due)
    waiting = ids
    const rest = shown.filter((p) => !due.includes(p)).map((p) => since.get(p.id) + patience - now)
    if (rest.length) timer = setTimeout(look, Math.min(...rest))
  }

  return {
    show(prompts) {
      shown = prompts
      const ids = new Set(prompts.map((p) => p.id))
      for (const id of since.keys()) if (!ids.has(id)) since.delete(id)
      for (const id of ids) if (!since.has(id)) since.set(id, Date.now())
      look()
    },
    stop: () => clearTimeout(timer),
  }
}

// reporter reports each new state it is given through hook, which resolves
// once its run is done, and then the prompts left waiting. One report runs at a
// time, as the contract asks of a writer. Of the states given meanwhile, the last
// is reported, and of the prompts too.
export function reporter(hook) {
  let next
  let last
  let waiting = []
  let told = true
  let running = false
  let stopped = false

  async function run() {
    running = true
    while ((next || !told) && !stopped) {
      if (!next) {
        told = true
        await hook({ moment: "prompts", prompts: waiting })
        continue
      }
      const state = next
      next = undefined
      const reported = isReported(last, state)
      last = state
      if (reported) continue
      await hook(state.input)
      // A turn or a session that starts takes the prompts there were with it.
      if (waiting.length) told = false
    }
    running = false
  }

  return {
    report(state) {
      next = state
      if (!running) void run()
    },
    prompts(left) {
      waiting = left
      told = false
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
