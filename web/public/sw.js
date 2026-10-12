// WeManageIt's service worker makes the web app installable and keeps its
// shell (the page, scripts, styles and fonts) available offline. It never
// caches or answers API, agent, webhook, sign-in or app requests: what a
// signed-in person sees always comes from Core, and nothing of theirs is
// stored by the worker.
const CACHE = "wmi-shell-v1";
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
  if (
    url.pathname.startsWith("/assets/") ||
    url.pathname.startsWith("/fonts/") ||
    url.pathname.startsWith("/icons/")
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
