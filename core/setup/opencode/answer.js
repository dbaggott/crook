// Takes the operator's answers for the session an OpenCode window shows, from
// `crook act` or `crook serve` (core/inbox/window.go), on a socket of its own.
import { mkdtempSync, rmSync } from "node:fs"
import { createServer } from "node:net"
import { tmpdir } from "node:os"
import { join } from "node:path"

const movedOn = "the agent no longer waits for it"

// gone are OpenCode's errors for a prompt that is not there to answer.
const gone = ["PermissionNotFoundError", "FormNotFoundError", "FormAlreadySettledError", "SessionNotFoundError"]

// denied precedes why the operator denied a permission. A refusal that says
// nothing would end the agent's turn.
const denied = "The operator denied this through crook."

// answerer gives answers to OpenCode through client. ended is the end of the turn
// that the session shown ended last, as { id, end }, or undefined while one
// runs, and waiting are the prompts that session shows, as promptsOf has them.
// It resolves to why the agent did not get the answer, or to "".
export function answerer(client, ended, waiting) {
  // The end that got a reply, until another state follows it.
  let replied

  async function give({ key, answer }) {
    const turn = ended()
    if (turn && turn.end === key) {
      if (replied === key) return movedOn
      replied = key
      try {
        await client.session.prompt({ sessionID: turn.id, text: answer })
      } catch (error) {
        replied = undefined
        throw error
      }
      return ""
    }
    const prompt = waiting().find((p) => p.id === key)
    if (!prompt) return movedOn
    const { allow, why, chosen } = JSON.parse(answer)
    const sessionID = prompt.session
    if (prompt.questions) {
      const values = prompt.questions.map((q, i) => [q.key, q.multiple ? chosen[i] : chosen[i][0]])
      await client.session.form.reply({ sessionID, formID: key, answer: Object.fromEntries(values) })
    } else {
      const refusal = { decision: "reject", message: why ? `${denied} ${why}` : denied }
      await client.permission.reply({ sessionID, requestID: key, ...(allow ? { decision: "once" } : refusal) })
    }
    return ""
  }

  return {
    // moved is told whenever the session shown has another state.
    moved(state) {
      if (state.end !== replied) replied = undefined
    },
    give: (request) => give(request).catch((error) => (gone.includes(error?._tag) ? movedOn : `OpenCode refused it: ${error?.message || error}`)),
  }
}

// listen takes a request of one line on each connection, and answers with what
// give resolves to. at resolves to the socket's path, or to "" when there can be
// none.
export function listen(give) {
  let dir
  const server = createServer((connection) => {
    let read = ""
    let taken = false
    connection.setEncoding("utf8")
    connection.on("error", () => {})
    connection.on("data", async (text) => {
      read += text
      const end = read.indexOf("\n")
      if (taken || end < 0) return
      taken = true
      let refused
      try {
        refused = await give(JSON.parse(read.slice(0, end)))
      } catch (error) {
        refused = `the window could not read it: ${error.message}`
      }
      connection.end(JSON.stringify({ refused }) + "\n")
    })
  })
  const stop = () => {
    server.close()
    if (dir) rmSync(dir, { recursive: true, force: true })
  }
  const at = new Promise((resolve) => {
    try {
      // A folder that only this user can open.
      dir = mkdtempSync(join(tmpdir(), "crook-"))
      const path = join(dir, "window")
      server.on("error", () => resolve(""))
      server.listen(path, () => resolve(path))
      server.unref()
    } catch {
      resolve("")
    }
  })
  return { at, stop }
}
