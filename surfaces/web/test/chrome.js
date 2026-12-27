// A headless Chrome for the page's tests, driven over its debugging pipe, so
// that they need no dependency.

import { spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const PATHS = ["/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"];

// Where Chrome is, or undefined.
export const chromePath = () => process.env.CHROME ?? PATHS.find(existsSync);

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// Chrome keeps notifications itself rather than hand them to macOS, where they
// would show on the screen, and be lost to a page that lists them too soon.
const OWN_NOTIFICATIONS = "--disable-features=NativeNotifications";

export async function openChrome() {
  const dir = mkdtempSync(join(tmpdir(), "crook-web-"));
  const child = spawn(chromePath(), ["--headless=new", "--remote-debugging-pipe", `--user-data-dir=${dir}`, "--no-first-run", OWN_NOTIFICATIONS, ...(process.env.CI ? ["--no-sandbox"] : []), "about:blank"],
    { stdio: ["ignore", "ignore", "ignore", "pipe", "pipe"] });
  let last = 0, rest = "";
  const waiting = new Map(), thrown = [];
  child.stdio[4].setEncoding("utf8").on("data", (data) => {
    const messages = (rest + data).split("\0");
    rest = messages.pop();
    for (const m of messages.map((text) => JSON.parse(text))) {
      if (m.method === "Runtime.exceptionThrown") thrown.push(m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text);
      waiting.get(m.id)?.(m);
      waiting.delete(m.id);
    }
  });
  const send = async (method, params = {}, sessionId = undefined) => {
    const id = ++last;
    const answer = new Promise((r) => waiting.set(id, r));
    child.stdio[3].write(`${JSON.stringify({ id, method, params, sessionId })}\0`);
    const { error, result } = await answer;
    if (error) throw new Error(`${method}: ${error.message}`);
    return result;
  };

  // A page at `url` in a profile of its own, with nothing kept.
  async function open(url) {
    const { browserContextId } = await send("Target.createBrowserContext");
    const { targetId } = await send("Target.createTarget", { url: "about:blank", browserContextId });
    const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
    const on = (method, params) => send(method, params, sessionId);
    await on("Runtime.enable");
    await on("Page.enable");
    await on("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
    const js = async (code) => {
      const { result, exceptionDetails } = await on("Runtime.evaluate", { expression: code, awaitPromise: true, returnByValue: true, userGesture: true });
      if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
      return result.value;
    };
    // Waits until `code` is true on the page.
    const until = async (code) => {
      for (const end = Date.now() + 5000; ;) {
        if (await js(code).catch(() => false)) return;
        if (Date.now() > end) throw new Error(`never came true: ${code}\n${await js("document.body.innerText")}`);
        await sleep(25);
      }
    };
    const mouse = (type, x, y) => on("Input.dispatchMouseEvent", { type, x, y, button: "left", clickCount: 1 });
    await on("Page.navigate", { url });
    // Moves the mouse in the window that the page popped out.
    const mouseInPopOut = async (x, y) => {
      const { targetInfos } = await send("Target.getTargets");
      const { targetId: popOut } = targetInfos.find((t) => t.type === "page" && t.browserContextId === browserContextId && t.targetId !== targetId);
      const { sessionId: there } = await send("Target.attachToTarget", { targetId: popOut, flatten: true });
      await send("Input.dispatchMouseEvent", { type: "mouseMoved", x, y }, there);
    };
    const allow = (permission) => send("Browser.grantPermissions", { permissions: [permission], origin: new URL(url).origin, browserContextId });
    return { on, js, until, mouse, mouseInPopOut, allow, close: () => send("Target.disposeBrowserContext", { browserContextId }) };
  }

  const close = async () => {
    const ended = new Promise((r) => child.once("exit", r));
    child.kill();
    await ended;
    rmSync(dir, { recursive: true, force: true, maxRetries: 5 });
  };
  return { open, close, thrown };
}
