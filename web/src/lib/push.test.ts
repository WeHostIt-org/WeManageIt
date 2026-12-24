import { assert, test } from "../modules/observe/lib/testing";
import {
  deviceName,
  fingerprint,
  keyBytes,
  pushSupport,
  refreshPlan,
  same,
} from "./push";

declare const require: (id: string) => any;

const iphone =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";

test("support names what stands in the way", () => {
  const nav = { userAgent: "x", serviceWorker: {} };
  const full = {
    isSecureContext: true,
    navigator: nav,
    PushManager: {},
    Notification: { permission: "default" },
  };
  assert.equal(pushSupport(full, false), "ready");
  assert.equal(pushSupport(full, true), "desktop");
  assert.equal(
    pushSupport({ ...full, isSecureContext: false }, false),
    "insecure",
  );
  assert.equal(
    pushSupport({ ...full, Notification: { permission: "denied" } }, false),
    "blocked",
  );
  const bare = { isSecureContext: true, navigator: { userAgent: "x" } };
  assert.equal(pushSupport(bare, false), "none");
  assert.equal(
    pushSupport({ ...bare, navigator: { userAgent: iphone } }, false),
    "install",
  );
});

test("a device is named after its browser and system", () => {
  assert.equal(deviceName(iphone), "Safari on iPhone");
  assert.equal(
    deviceName(
      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36 Edg/140.0",
    ),
    "Edge on Windows",
  );
  assert.equal(deviceName(""), "Browser");
});

test("keys and fingerprints match Core's", async () => {
  assert.deepEqual([...keyBytes("AQ-_")], [1, 15, 191]);
  assert.ok(!same(keyBytes("AQ"), keyBytes("Ag")));
  assert.equal(
    await fingerprint("abc"),
    "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
  );
});

test("a browser refreshes only a device that is already the person's", () => {
  const d = { id: "1", name: "Phone", detail: true, fingerprint: "old" };
  assert.deepEqual(refreshPlan([d], "", "old"), { register: false });
  assert.deepEqual(refreshPlan([d], "old", ""), { register: true });
  // Someone else signed in here before: nothing is added for them.
  assert.deepEqual(refreshPlan([d], "new", "other"), { register: false });
  // The browser renewed its subscription.
  assert.deepEqual(refreshPlan([d], "new", "old"), {
    register: true,
    remove: "1",
    name: "Phone",
    detail: true,
  });
});

// The service worker, run with a stand-in for the browser.
function worker(replies: Record<string, boolean> = {}) {
  const source: string = require("node:fs").readFileSync(
    "public/sw.js",
    "utf8",
  );
  const on: Record<string, (e: any) => void> = {};
  const shown: any[] = [];
  const posted: string[] = [];
  const opened: string[] = [];
  const self = {
    addEventListener: (type: string, fn: (e: any) => void) => (on[type] = fn),
    location: { origin: "https://manage.example.com" },
    registration: {
      showNotification: async (title: string, options: any) =>
        void shown.push({ title, ...options }),
    },
    clients: {
      matchAll: async () => [],
      openWindow: async (url: string) => void opened.push(url),
    },
  };
  const fetch = async (url: string) => {
    posted.push(url);
    return { ok: replies[url] ?? true };
  };
  new Function("self", "caches", "fetch", source)(self, {}, fetch);
  const fire = async (type: string, event: object) => {
    const waits: Promise<unknown>[] = [];
    on[type]({ waitUntil: (p: Promise<unknown>) => waits.push(p), ...event });
    await Promise.all(waits);
  };
  return { fire, shown, posted, opened };
}

const page = {
  title: "On-Call Page",
  body: "INC-7. Open to read it.",
  url: "/#incident/7",
  tag: "incident:INC-7",
  kind: "page",
  ack: "/hooks/incidents/ack/abc",
  receipt: "/hooks/incidents/received/def",
};

test("a page is shown, confirmed and acknowledged from the notification", async () => {
  const w = worker();
  await w.fire("push", { data: { json: () => page } });
  assert.equal(w.shown[0].title, "On-Call Page");
  assert.equal(w.shown[0].requireInteraction, true);
  assert.deepEqual(w.shown[0].actions, [
    { action: "acknowledge", title: "Acknowledge" },
  ]);
  assert.deepEqual(w.posted, [page.receipt]);
  const notification = {
    close: () => {},
    data: w.shown[0].data,
    tag: page.tag,
  };
  await w.fire("notificationclick", { action: "acknowledge", notification });
  assert.deepEqual(w.posted, [page.receipt, page.ack]);
  assert.equal(w.shown[1].title, "Acknowledged");
  await w.fire("notificationclick", { action: "", notification });
  assert.deepEqual(w.opened, [page.url]);
});

test("a refused acknowledgement opens the incident", async () => {
  const w = worker({ [page.ack]: false });
  await w.fire("notificationclick", {
    action: "acknowledge",
    notification: { close: () => {}, data: { url: page.url, ack: page.ack } },
  });
  assert.deepEqual(w.opened, [page.url]);
});

test("a message never leads away from the app", async () => {
  const w = worker();
  const away = {
    ...page,
    url: "https://evil.example.net/",
    ack: "//evil.example.net/a",
    receipt: "https://evil.example.net/r",
  };
  await w.fire("push", { data: { json: () => away } });
  assert.equal(w.shown[0].data.url, "/");
  assert.equal(w.shown[0].data.ack, "");
  assert.deepEqual(w.posted, []);
});
