// The web app's service worker: shows what `crook serve` pushes, and keeps the
// page's own files, so that the page opens, with the other machines' cards,
// while the machine it came from is asleep.

const FILES = "crook";
const PAGE = ["/", "/style.css", "/app.js", "/page.js", "/icons.js", "/inbox.js", "/crook.webmanifest", "/icon-192.png"];
// How long a file may take before the kept one is used.
const FILE_MS = 2500;
// Until when the kept files are used at once, since the machine just failed to
// answer: a page is loaded in several steps, and would wait at each.
const ASLEEP_MS = 15000;
let asleepUntil = 0;

self.addEventListener("install", (e) => {
  self.skipWaiting();
  e.waitUntil(caches.open(FILES).then((c) => c.addAll(PAGE)));
});

self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));

self.addEventListener("fetch", (e) => {
  const url = new URL(e.request.url);
  if (url.origin !== location.origin || !PAGE.includes(url.pathname)) return;
  e.respondWith(file(e.request, url.pathname));
});

async function file(request, path) {
  const kept = await caches.open(FILES);
  if (Date.now() < asleepUntil) {
    const was = await kept.match(path);
    if (was) return was;
  }
  try {
    const got = await fetch(request, { signal: AbortSignal.timeout(FILE_MS) });
    if (got.ok) {
      await kept.put(path, got.clone());
      return got;
    }
    // Tailscale answers so when crook serve is not running.
    return (await kept.match(path)) ?? got;
  } catch (error) {
    asleepUntil = Date.now() + ASLEEP_MS;
    const was = await kept.match(path);
    if (was) return was;
    throw error;
  }
}

// The agents of pushes that overlap, whose notifications may be missing from the
// lists that the others read.
const showing = new Set();
let pushes = 0;

self.addEventListener("push", (e) => e.waitUntil(show(e.data)));

// A push that shows nothing can cost the page its permission, so one that can't
// be read shows too.
async function show(data) {
  let notice;
  try {
    notice = data.json();
  } catch {
    notice = { title: "Crook", body: "An agent needs you.", machine: "", agent: "" };
  }
  const agent = `${notice.machine}/${notice.agent}`;
  pushes++;
  showing.add(agent);
  try {
    const listed = await self.registration.getNotifications();
    // Safari does not replace a notification by its tag.
    for (const n of listed) if (n.data?.agent === agent) n.close();
    const machine = notice.machine.split(".")[0];
    await self.registration.showNotification(notice.title, {
      body: machine ? `${notice.body}\n${machine}` : notice.body, tag: agent, icon: "/icon-192.png", data: { agent, machine: notice.machine, card: `${notice.machine}/${notice.card}`, at: Date.now() },
    });
    // Not from a list read now: on a Mac, Chrome never again lists a
    // notification that it is asked for before macOS has stored it.
    const waiting = new Set([...listed.map((n) => n.data?.agent), ...showing]);
    await self.navigator.setAppBadge?.(waiting.size).catch(() => {});
  } finally {
    if (--pushes === 0) showing.clear();
  }
}

self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const agent = e.notification.data?.agent ?? "";
  e.waitUntil((async () => {
    const [page] = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    if (!page) return self.clients.openWindow(`/#${encodeURIComponent(agent)}`);
    page.postMessage({ agent });
    return page.focus();
  })());
});
