// Takes the operator's answers for the session an OpenCode window shows, from
// `crook act` or `crook serve` (core/inbox/window.go), on a socket of its own.
import { mkdirSync, readdirSync, rmSync } from "node:fs"
import { createServer } from "node:net"
import { homedir } from "node:os"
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
// It resolves to what crook is told (windowResult in core/inbox/window.go).
export function answerer(client, ended, waiting) {
  // The end that got a reply, until another state follows it.
  let replied

  // It resolves to why the agent did not get the answer, or to "".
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
    async give(request) {
      try {
        return { refused: await give(request) }
      } catch (error) {
        if (gone.includes(error?._tag)) return { refused: movedOn }
        // OpenCode's own errors have a tag. After any other, such as a lost
        // connection, it may have the answer.
        return error?._tag ? { refused: `OpenCode refused it: ${error.message || error._tag}` } : { unsure: true }
      }
    },
  }
}

// listen takes a request of one line on each connection, and answers with what
// give resolves to. at resolves to the path of the socket, which is in dir and
// named by the process pid, or to "" when there can be none.
export function listen(give, dir = windows(), pid = process.pid) {
  const path = join(dir, String(pid))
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
      let request
      try {
        request = JSON.parse(read.slice(0, end))
      } catch (error) {
        return connection.end(JSON.stringify({ refused: `the window could not read it: ${error.message}` }) + "\n")
      }
      connection.end(JSON.stringify(await give(request)) + "\n")
    })
  })
  const stop = () => {
    server.close()
    rmSync(path, { force: true })
  }
  const at = new Promise((resolve) => {
    try {
      // Only this user can open it.
      mkdirSync(dir, { recursive: true, mode: 0o700 })
      // What windows that were killed left, also one that had this pid.
      for (const name of readdirSync(dir)) if (name === String(pid) || !runs(Number(name))) rmSync(join(dir, name), { force: true })
      server.on("error", () => resolve(""))
      server.listen(path, () => resolve(path))
      server.unref()
    } catch {
      resolve("")
    }
  })
  return { at, stop }
}

// windows is the folder of every window's socket, beside the agents' records
// (AgentsPath in core/config/config.go).
const windows = () => join(process.env.XDG_STATE_HOME || join(homedir(), ".local", "state"), "crook", "windows")

function runs(pid) {
  try {
    return process.kill(pid, 0)
  } catch (error) {
    return error.code === "EPERM"
  }
}
