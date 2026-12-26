// crook's plugin for OpenCode's windows, loaded in each one's own process. It
// runs `crook hook` for the session the window shows, as other harnesses run
// it at their hooks, and takes the operator's answers for it.
import { spawn } from "node:child_process"
import { createEffect, createMemo, createRoot, createSignal, on, onCleanup } from "solid-js"
import { answerer, listen } from "./answer.js"
import { leftWaiting, loading, promptsOf, readBack, reporter, stateOf, withSession } from "./follow.js"
import { hookRunner } from "./hook.js"

// pageSize is how many messages a read of an older part of a transcript asks for.
const pageSize = 100

export default {
  id: "crook",
  setup(context) {
    const session = context.data.session
    return createRoot((dispose) => {
      const prompts = () => {
        const id = shown()
        const { permission, form, message } = session
        return id ? promptsOf(id, session.family(id), { permissions: permission.list, forms: form.list, messages: message.list }) : []
      }
      // The last state told, which can be of the session shown before.
      let state = {}
      const answers = answerer(context.client, () => (state.id === shown() ? state : undefined), prompts)
      const window = listen(answers.give)
      onCleanup(window.stop)

      const hook = hookRunner(spawn, process.pid)
      const reports = reporter(async (input) => hook({ ...input, window: await window.at }))
      onCleanup(reports.stop)
      const tell = (next) => {
        state = next
        answers.moved(next)
        reports.report({ ...next, input: { ...next.input, end: next.end } })
      }
      const waiting = leftWaiting(reports.prompts)
      onCleanup(waiting.stop)

      // The root session shown: null at the home screen, and still the last one
      // while a plugin's page covers it.
      const shown = createMemo((last) => {
        const route = context.ui.router.current()
        if (route.type === "session") return session.root(route.sessionID)
        return route.type === "home" ? null : last
      })

      // What became of loading a session's transcript, and that session.
      const [transcript, setTranscript] = createSignal({})
      const load = (id) =>
        loading(session.message.sync(id), (loaded) => {
          if (shown() === id) setTranscript({ id, loaded })
        })

      // OpenCode loads only a transcript's newest messages. This is what was
      // read of it when they were too few, while the undo it was read for
      // stands: known is the transcript it was read beside.
      const [older, setOlder] = createSignal({})
      const readOlder = async (known, undone) => {
        let read
        try {
          read = await readBack(
            (cursor) =>
              context.client.message.list({ sessionID: known.id, limit: pageSize, ...(cursor ? { cursor } : { order: "desc" }) }),
            (messages) => stateOf(known.id, messages, { undone }) !== undefined,
          )
        } catch {
          read = {}
        }
        if (transcript() === known) setOlder({ known, undone, ...read })
      }
      createEffect(on(shown, (id) => id && load(id)))
      onCleanup(
        context.data.on("server.connected", () => {
          if (shown()) load(shown())
        }),
      )

      // Runs again whenever anything it read has changed: OpenCode's session
      // data is reactive.
      createEffect(() => {
        const id = shown()
        if (id === undefined) return
        if (id === null) return tell(stateOf(null, [], { whole: true }))
        const known = transcript()
        if (known.id !== id) return
        const info = session.get(id)
        const report = (now) => tell(withSession(now, info))
        if (!known.loaded) return report(stateOf(id))
        const undone = info?.revert?.messageID
        const loaded = session.message.list(id)
        const now = stateOf(id, loaded, { undone })
        if (now) return report(now)
        const before = older()
        if (before.known !== known || before.undone !== undone) return void readOlder(known, undone)
        const ids = new Set(loaded.map((m) => m.id))
        const messages = before.messages && [...before.messages.filter((m) => !ids.has(m.id)), ...loaded]
        report(stateOf(id, messages, { undone, whole: before.whole }) ?? stateOf(id))
      })

      createEffect(() => waiting.show(prompts()))
      return dispose
    })
  },
}
