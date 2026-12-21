// crook's plugin for OpenCode's server, which tells each session's agent how
// to end a turn. The server cannot tell which terminal shows a session, so
// what the session needs from the operator is reported by its window (tui.js).
import { spawn } from "node:child_process"
import { hookRunner } from "./hook.js"

// instructTimeout is how many milliseconds a request may wait for crook.
const instructTimeout = 2_000

// instruct adds the instruction that hook gives, unless it is empty, to each
// request of a root session's agent. A child session is a subagent's, whose
// final message goes to its parent. A run of hook that did not succeed is made
// again at a later request.
export function instruct(context, hook) {
  let instruction
  const ask = () =>
    (instruction ??= hook({ instruct: true }).then((text) => {
      if (text === undefined) instruction = undefined
      return text
    }))
  void ask()
  return context.session.hook("context", async (event) => {
    try {
      const { parentID } = await context.session.get({ sessionID: event.sessionID })
      const text = !parentID && (await ask())
      if (text) event.system.push({ type: "text", text })
    } catch {
      // The request goes out without it.
    }
  })
}

export default {
  id: "crook",
  async setup(context) {
    await instruct(context, hookRunner(spawn, process.pid, instructTimeout))
  },
}
