import { assert, test } from "../modules/observe/lib/testing";

declare const require: (id: string) => any;
const { existsSync, readFileSync } = require("node:fs");

const read = (file: string): string => readFileSync(file, "utf8");

test("every page and the manifest name icons that exist", () => {
  const manifest = JSON.parse(read("public/manifest.webmanifest"));
  const named: string[] = manifest.icons.map((i: { src: string }) => i.src);
  for (const page of ["index", "files", "support", "public-dashboard"]) {
    const links = [
      ...read(`${page}.html`).matchAll(
        /<link rel="(?:icon|apple-touch-icon)" href="([^"]+)"/g,
      ),
    ].map((m) => m[1]);
    assert.ok(links.includes("/icons/favicon.svg"), page);
    named.push(...links);
  }
  for (const icon of named) assert.ok(existsSync(`public${icon}`), icon);
});

test("every edition has its logo for light and dark backgrounds", () => {
  for (const dir of ["", "status/", "observe/", "vulnerabilities/", "backup/"])
    for (const theme of ["light", "dark"]) {
      const svg = read(`public/icons/${dir}logo-${theme}.svg`);
      // The official files: 64 units high, sharp pixels, outlined letters.
      assert.match(svg, /viewBox="0 0 (312|336) 64"/);
      assert.match(svg, /shape-rendering="crispEdges"/);
      assert.ok(!/<text|font-family|<script|href=/.test(svg));
    }
});

// The service worker, run with a stand-in for the browser.
function worker(online: { current: boolean }) {
  const on: Record<string, (e: unknown) => void> = {};
  const kept = new Map<string, string>();
  const cache = {
    put: async (r: { url: string }, body: string) => void kept.set(r.url, body),
  };
  const caches = {
    open: async () => cache,
    match: async (r: { url: string }) => kept.get(r.url),
  };
  const release = { current: "old" };
  const fetch = async () => {
    if (!online.current) throw new TypeError("offline");
    const body = release.current;
    return Object.assign(new String(body), { ok: true, clone: () => body });
  };
  const self = {
    addEventListener: (type: string, fn: (e: unknown) => void) =>
      (on[type] = fn),
    location: { origin: "https://manage.example.com" },
  };
  new Function("self", "caches", "fetch", read("public/sw.js"))(
    self,
    caches,
    fetch,
  );
  const get = async (path: string) => {
    let answer: Promise<unknown> | undefined;
    on.fetch({
      request: {
        method: "GET",
        mode: "no-cors",
        url: "https://manage.example.com" + path,
      },
      respondWith: (p: Promise<unknown>) => (answer = p),
    });
    const body = String(await answer);
    await new Promise((r) => setTimeout(r));
    return body;
  };
  return { get, release };
}

test("the service worker asks Core for an icon first and keeps it for offline", async () => {
  const online = { current: true };
  const w = worker(online);
  assert.equal(await w.get("/icons/icon-192.png"), "old");
  assert.equal(await w.get("/assets/app-12345678.js"), "old");
  // A new release, or another edition: the icon changes under its name.
  w.release.current = "new";
  assert.equal(await w.get("/icons/icon-192.png"), "new");
  assert.equal(await w.get("/assets/app-12345678.js"), "old");
  online.current = false;
  assert.equal(await w.get("/icons/icon-192.png"), "new");
});
