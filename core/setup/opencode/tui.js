// crook's plugin for OpenCode's windows, loaded in each one's own process. It
// runs `crook hook` for the session the window shows, as other harnesses run
// it at their hooks.
import { spawn } from "node:child_process"
import { createEffect, createMemo, createRoot, createSignal, on, onCleanup } from "solid-js"
import { loading, reporter, stateOf } from "./follow.js"
import { hookRunner } from "./hook.js"

export default {
  id: "crook",
  setup(context) {
    const session = context.data.session
    return createRoot((dispose) => {
      const reports = reporter(hookRunner(spawn, process.pid))
      onCleanup(reports.stop)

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
      createEffect(on(shown, (id) => id && load(id)))
      onCleanup(
        context.data.on("server.connected", () => {
          if (shown() && !transcript().loaded) load(shown())
        }),
      )

      // Runs again whenever anything it read has changed: OpenCode's session
      // data is reactive.
      createEffect(() => {
        const id = shown()
        if (id === undefined) return
        if (id === null) return reports.report(stateOf(null, []))
        const { id: known, loaded } = transcript()
        if (known !== id) return
        reports.report(stateOf(id, loaded ? session.message.list(id) : undefined, session.get(id)?.revert?.messageID))
      })
      return dispose
    })
  },
}
