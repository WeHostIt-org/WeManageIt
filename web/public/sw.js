// WeManageIt's service worker makes the web app installable and keeps its
// shell (the page, scripts, styles and fonts) available offline. It never
// caches or answers API, agent, webhook, sign-in or app requests: what a
// signed-in person sees always comes from Core, and nothing of theirs is
// stored by the worker.
const CACHE = "wmi-shell-v2";
const SHELL = "/";

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches
      .open(CACHE)
      .then((cache) => cache.add(new Request(SHELL, { cache: "reload" })))
      .then(() => self.skipWaiting()),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) =>
        Promise.all(
          keys.filter((k) => k !== CACHE).map((k) => caches.delete(k)),
        ),
      )
      .then(() => self.clients.claim()),
  );
});

// Paths the worker leaves alone: they carry data or sessions.
const passThrough = [
  "/api/",
  "/agent/",
  "/hooks/",
  "/auth/",
  "/apps/",
  "/approve/",
  "/livez",
  "/readyz",
  "/healthz",
];

// Push notifications (docs/NOTIFICATIONS.md). A message says only what
// Core chose for this device, and its addresses are paths of this app:
// anything else is dropped, so a message never leads elsewhere.
const ownPath = (value) =>
  typeof value === "string" && /^\/(?![/\\])/.test(value) ? value : "";

self.addEventListener("push", (event) => {
  let message = {};
  try {
    message = event.data.json();
  } catch {
    // A message that cannot be read still says that something waits.
  }
  const ack = ownPath(message.ack);
  const receipt = ownPath(message.receipt);
  const shown = self.registration
    .showNotification(message.title || "New Notification", {
      body: message.body || "Open to read it.",
      tag: message.tag || undefined,
      renotify: !!message.tag,
      icon: "/icons/icon-192.png",
      requireInteraction: message.kind === "page",
      data: { url: ownPath(message.url) || "/", ack },
      actions: ack ? [{ action: "acknowledge", title: "Acknowledge" }] : [],
    })
    // Only a page that was really shown counts as delivered.
    .then(() => receipt && fetch(receipt, { method: "POST" }))
    .catch(() => {});
  event.waitUntil(shown);
});

const openApp = async (url) => {
  const open = await self.clients.matchAll({
    type: "window",
    includeUncontrolled: true,
  });
  for (const client of open) {
    try {
      await client.focus();
      await client.navigate(url);
      return;
    } catch {
      // A window that cannot be steered: try the next, then a new one.
    }
  }
  await self.clients.openWindow(url);
};

self.addEventListener("notificationclick", (event) => {
  const { url = "/", ack = "" } = event.notification.data || {};
  event.notification.close();
  if (event.action !== "acknowledge" || !ack) {
    event.waitUntil(openApp(url));
    return;
  }
  event.waitUntil(
    fetch(ack, { method: "POST", headers: { "X-WMI-Ack": "1" } })
      .then((response) => {
        if (!response.ok) return openApp(url);
        return self.registration.showNotification("Acknowledged", {
          body: "The page is yours. Open to see the incident.",
          tag: event.notification.tag || undefined,
          icon: "/icons/icon-192.png",
          data: { url, ack: "" },
        });
      })
      .catch(() => openApp(url)),
  );
});

self.addEventListener("fetch", (event) => {
  const request = event.request;
  if (request.method !== "GET") return;
  const url = new URL(request.url);
  if (
    url.origin !== self.location.origin ||
    passThrough.some((p) => url.pathname.startsWith(p))
  )
    return;
  if (request.mode === "navigate") {
    // Pages come from the network; offline, the cached shell starts and
    // says Core cannot be reached.
    event.respondWith(
      fetch(request)
        .then((response) => {
          if (response.ok && url.pathname === SHELL) {
            const copy = response.clone();
            caches.open(CACHE).then((cache) => cache.put(SHELL, copy));
          }
          return response;
        })
        .catch(() => caches.match(SHELL)),
    );
    return;
  }
  if (url.pathname.startsWith("/icons/")) {
    // Icons keep their names when they change (a new release, another
    // edition), so Core is asked first; offline, the kept one shows.
    event.respondWith(
      fetch(request)
        .then((response) => {
          if (response.ok) {
            const copy = response.clone();
            caches.open(CACHE).then((cache) => cache.put(request, copy));
          }
          return response;
        })
        .catch(() =>
          caches.match(request).then((kept) => kept || Response.error()),
        ),
    );
    return;
  }
  if (
    url.pathname.startsWith("/assets/") ||
    url.pathname.startsWith("/fonts/")
  ) {
    // Built assets have content hashes in their names: cache first.
    event.respondWith(
      caches.match(request).then(
        (cached) =>
          cached ||
          fetch(request).then((response) => {
            if (response.ok) {
              const copy = response.clone();
              caches.open(CACHE).then((cache) => cache.put(request, copy));
            }
            return response;
          }),
      ),
    );
  }
});
