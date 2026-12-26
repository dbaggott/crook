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
// anything. Only what they can read whole is answerable: a permission lists no
// more than parts of a command, or the path of an edit, so it needs the input of
// its tool call or the patch. Of the forms, those are the agent's own questions:
// an MCP server's can have fields of any type.
export function promptsOf(id, family, { permissions, forms, messages }) {
  return [...new Set([id, ...family])].flatMap((of) => {
    const subagent = of === id ? {} : { subagent: of }
    return [
      ...(permissions(of) ?? []).map((p) => {
        const shown = { patch: patchOf(p), input: inputOf(p, messages(of)) }
        return { id: p.id, session: of, ...subagent, action: p.action, resources: [...p.resources], ...shown, answerable: Boolean(shown.patch || shown.input) }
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

// patchOf is all that permission p would change in files, or undefined when it
// does not say.
function patchOf(p) {
  const files = p.metadata?.files
  return Array.isArray(files) && files.length && files.every((f) => f.patch) ? files.map((f) => f.patch).join("\n") : undefined
}

// inputOf is the input of the tool call that asks for permission p, or undefined
// when messages do not have it.
function inputOf(p, messages) {
  const message = messages?.find((m) => m.id === p.source?.messageID)
  const input = message?.content?.find((part) => part.type === "tool" && part.id === p.source.id)?.state?.input
  return input && typeof input === "object" ? input : undefined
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
