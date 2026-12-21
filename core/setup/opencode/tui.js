// crook's plugin for OpenCode's windows, loaded in each one's own process. It runs `crook hook` for the session the window
// shows, as other harnesses run it at their hooks.
import { spawn } from "node:child_process"
import { createEffect, createRoot, untrack } from "solid-js"
import { follow } from "./follow.js"
import { hookRunner } from "./hook.js"

const events = [
  "session.created",
  "session.execution.started",
  "session.execution.succeeded",
  "session.execution.failed",
  "session.execution.interrupted",
]

export default {
  id: "crook",
  setup(context) {
    const session = context.data.session
    const shown = () => {
      const route = context.ui.router.current()
      return route.type === "session" ? session.root(route.sessionID) : undefined
    }
    const window = follow({
      hook: hookRunner(spawn, process.pid),
      shown,
      status: (id) => session.status(id),
      messages: (id) => session.message.list(id) ?? [],
      load: (id) => session.message.sync(id),
    })
    const stops = events.map((type) => context.data.on(type, window.look))
    stops.push(
      createRoot((dispose) => {
        createEffect(() => {
          // An effect runs again for what it read: the route's fields.
          shown()
          untrack(window.look)
        })
        return dispose
      }),
      window.stop,
    )
    return () => stops.forEach((stop) => stop())
  },
}
