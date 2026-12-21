// crook's plugin for OpenCode's server, which tells each session's agent how
// to end a turn. The server cannot tell which terminal shows a session, so
// what the session needs from the operator is reported by its window (tui.js).
import { spawn } from "node:child_process"
import { hookRunner } from "./hook.js"

// instruct adds the text that instruction resolves to, unless it is empty, to
// each request of a root session's agent. A child session is a subagent's,
// whose final message goes to its parent.
export function instruct(context, instruction) {
  return context.session.hook("context", async (event) => {
    try {
      const text = await instruction
      if (!text) return
      const { parentID } = await context.session.get({ sessionID: event.sessionID })
      if (!parentID) event.system.push({ type: "text", text })
    } catch {
      // The request goes out without it.
    }
  })
}

export default {
  id: "crook",
  async setup(context) {
    await instruct(context, hookRunner(spawn, process.pid)({ instruct: true }))
  },
}
