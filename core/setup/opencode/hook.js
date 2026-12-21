// Runs `crook hook`, so that whatever becomes of it the window goes on.

// hookTimeout is how many milliseconds one run may take.
const hookTimeout = 10_000

// hookRunner runs `crook hook opencode` for the window whose process is pid.
// Each run resolves to what the hook printed, or "" when it could not run.
export function hookRunner(spawn, pid, timeout = hookTimeout) {
  return (input) =>
    new Promise((resolve) => {
      let printed = ""
      let child
      const timer = setTimeout(() => {
        child?.kill("SIGKILL")
        resolve("")
      }, timeout)
      const finish = (text) => {
        clearTimeout(timer)
        resolve(text)
      }
      try {
        child = spawn("crook", ["hook", "opencode", String(pid)], { stdio: ["pipe", "pipe", "ignore"] })
        child.on("error", () => finish(""))
        child.on("close", (code) => finish(code === 0 ? printed : ""))
        child.stdout.setEncoding("utf8")
        child.stdout.on("data", (text) => (printed += text))
        // A crook that exits without reading its input closes the pipe.
        child.stdin.on("error", () => {})
        child.stdin.end(JSON.stringify(input))
      } catch {
        finish("")
      }
    })
}
