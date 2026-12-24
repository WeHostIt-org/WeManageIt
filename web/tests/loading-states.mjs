// Loading states in a real browser, no Core needed: bundles a small page
// from the app's own api(), loading signals, Button and TopProgress, mocks
// the API, and checks which button shows busy and when the top bar shows.
//
//   node tests/loading-states.mjs
import { chromium } from "@playwright/test";
import { build } from "esbuild";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
// WMI_TEST_OUT chooses where the bundle goes (default: the temp directory).
const dir = path.join(
  process.env.WMI_TEST_OUT || os.tmpdir(),
  "wmi-loading-states",
);
fs.mkdirSync(dir, { recursive: true });
const entry = path.join(dir, "page.tsx");
const src = (p) => JSON.stringify(path.join(web, "src", p).replace(/\\/g, "/"));
fs.writeFileSync(
  entry,
  `
import { createRoot } from "react-dom/client";
import { useEffect, useState } from "react";
import { api } from ${src("lib/api")};
import { installLoadingSignals, setMaxHoldForTests } from ${src("lib/loading")};
import { Button } from ${src("components/Button")};
import { TopProgress } from ${src("components/TopProgress")};
import { useLive } from ${src("lib/live")};
installLoadingSignals();
(window as any).setMaxHold = setMaxHoldForTests;
(window as any).api = api;
function Dialog({ onClose }: { onClose: () => void }) {
  const [text, setText] = useState("loading");
  useEffect(() => {
    void api("/slow").then(() => setText("loaded"));
  }, []);
  return (
    <dialog ref={(d) => d && !d.open && d.showModal()}>
      <p id="dialog-text">{text}</p>
      <button id="dialog-save" onClick={() => void api("/slow", "POST")}>Save</button>
      <button id="dialog-close" onClick={onClose}>Close</button>
    </dialog>
  );
}
function App() {
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState("a");
  const [busy, setBusy] = useState(false);
  useLive(["api:/live"], () => api("/live"), { poll: 700 });
  return (
    <>
      <header className="topbar">Header</header>
      <TopProgress />
      <button id="chain" onClick={async () => { await api("/slow"); await api("/slow"); await api("/slow"); }}>Run Steps</button>
      <button id="one" onClick={() => void api("/slow")}>First</button>
      <button id="two" onClick={() => void api("/slow")}>Second</button>
      <button id="fail" onClick={() => void api("/fail").catch(() => {})}>Fails</button>
      <button id="hang" onClick={() => void api("/hang").catch(() => {})}>Hangs</button>
      <button id="icon" aria-label="Refresh" onClick={() => void api("/slow")}><svg width="16" height="16" /></button>
      <div role="tablist">
        <button role="tab" id="tab-b" aria-selected={tab === "b"} onClick={() => { setTab("b"); void api("/slow"); }}>Tab B</button>
      </div>
      <button id="toggle" aria-pressed="false" onClick={() => void api("/slow")}>Toggle</button>
      <button id="opener" onClick={() => setOpen(true)}>Open Dialog</button>
      <button id="self-disable" disabled={busy} onClick={async () => { setBusy(true); try { await api("/slow"); } finally { setBusy(false); } }}>Disables Itself</button>
      <Button id="shared" busyLabel="Saving…" disabled={busy} onClick={async () => { setBusy(true); try { await api("/slow"); } finally { setBusy(false); } }}>Save</Button>
      <form onSubmit={(e) => { e.preventDefault(); void api("/slow", "POST"); }}>
        <input id="field" />
        <button id="submit">Add</button>
      </form>
      <p id="tab">{tab}</p>
      {open && <Dialog onClose={() => setOpen(false)} />}
    </>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
`,
);
await build({
  entryPoints: [entry],
  bundle: true,
  outfile: path.join(dir, "page.js"),
  jsx: "automatic",
  nodePaths: [path.join(web, "node_modules")],
  define: { "process.env.NODE_ENV": '"production"' },
  loader: { ".css": "empty" },
  logLevel: "error",
});
const css = ["theme.css", "styles.css", "graphite.css", "loading.css"]
  .map((f) => fs.readFileSync(path.join(web, "src", f), "utf8"))
  .join("\n");
const html = `<!doctype html><meta charset="utf-8"><style>${css}</style><div id="root"></div><script src="/page.js"></script>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
let failed = 0;
const page = await browser.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
let liveCalls = 0;
await page.route("http://wmi.test/**", async (route) => {
  const p = new URL(route.request().url()).pathname;
  if (p === "/") return route.fulfill({ contentType: "text/html", body: html });
  if (p === "/page.js")
    return route.fulfill({
      contentType: "text/javascript",
      body: fs.readFileSync(path.join(dir, "page.js")),
    });
  if (p === "/api/events") return route.abort();
  if (p === "/api/live") liveCalls++;
  if (p === "/api/hang") return; // never answers
  await new Promise((r) => setTimeout(r, p === "/api/live" ? 50 : 400));
  if (p === "/api/fail")
    return route.fulfill({ status: 500, json: { error: "Mock failure" } });
  return route.fulfill({ json: {} });
});
await page.goto("http://wmi.test/");
await page.waitForTimeout(1200);

const busy = (id) =>
  page.evaluate(
    (id) => document.getElementById(id)?.getAttribute("aria-busy"),
    id,
  );
const bar = () =>
  page.evaluate(() => !!document.querySelector('[role="progressbar"]'));
async function check(name, fn) {
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.error("FAIL", name, "\n    ", e.message);
  }
  await page.waitForTimeout(700);
}

await check("a handler's requests in a row keep its button busy", async () => {
  await page.click("#chain");
  for (const at of [200, 600, 1000]) {
    await page.waitForTimeout(at === 200 ? 200 : 400);
    assert.equal(await busy("chain"), "true", `busy at ${at} ms`);
  }
  await page.waitForTimeout(500);
  assert.equal(await busy("chain"), null, "clears after the last");
});

await check("a second button's click does not mark the first", async () => {
  await page.click("#one");
  await page.waitForTimeout(100);
  await page.click("#two");
  await page.waitForTimeout(150);
  assert.equal(await busy("one"), "true");
  assert.equal(await busy("two"), "true");
  await page.waitForTimeout(400);
  assert.equal(await busy("one"), null);
  assert.equal(await busy("two"), null);
});

await check("a busy button ignores further clicks", async () => {
  let posts = 0;
  const count = (r) => r.url().endsWith("/api/slow") && posts++;
  page.on("request", count);
  await page.click("#one");
  await page.waitForTimeout(100);
  await page.click("#one", { force: true });
  await page.waitForTimeout(600);
  page.off("request", count);
  assert.equal(posts, 1);
});

await check("Enter in a form marks its submit button", async () => {
  await page.fill("#field", "x");
  await page.press("#field", "Enter");
  await page.waitForTimeout(100);
  assert.equal(await busy("submit"), "true");
  await page.waitForTimeout(500);
  assert.equal(await busy("submit"), null);
});

await check(
  "tabs, toggles and icon-only buttons are never marked",
  async () => {
    for (const id of ["tab-b", "toggle", "icon"]) {
      await page.click("#" + id);
      await page.waitForTimeout(100);
      assert.equal(await busy(id), null, id);
    }
    assert.equal(await page.textContent("#tab"), "b", "the tab switched");
    await page.waitForTimeout(500);
  },
);

await check(
  "a button that opens a dialog which loads is not marked",
  async () => {
    await page.click("#opener");
    await page.waitForTimeout(100);
    assert.equal(await busy("opener"), null);
    await page.waitForTimeout(500);
    assert.equal(await page.textContent("#dialog-text"), "loaded");
    await page.click("#dialog-save");
    await page.waitForTimeout(100);
    assert.equal(
      await busy("dialog-save"),
      "true",
      "a button in the dialog is",
    );
    assert.equal(await busy("opener"), null);
    await page.waitForTimeout(500);
    await page.click("#dialog-close");
  },
);

await check("a failed request clears the button and the bar", async () => {
  await page.click("#fail");
  await page.waitForTimeout(100);
  assert.equal(await busy("fail"), "true");
  // The bar shows once the request has taken SHOW_DELAY (TopProgress), and
  // then stays for MIN_VISIBLE.
  await page.waitForSelector('[role="progressbar"]', { timeout: 5000 });
  await page.waitForSelector('[role="progressbar"]', {
    state: "detached",
    timeout: 5000,
  });
  assert.equal(await busy("fail"), null);
});

await check("a request that never answers lets go after the cap", async () => {
  await page.evaluate(() => window.setMaxHold(800));
  await page.click("#hang");
  await page.waitForTimeout(300);
  assert.equal(await busy("hang"), "true");
  await page.waitForTimeout(1200);
  assert.equal(await busy("hang"), null);
  assert.ok(!(await bar()), "bar gone");
  await page.evaluate(() => window.setMaxHold(30_000));
});

await check(
  "the shared Button keeps focus and says what it is doing",
  async () => {
    const before = await page.locator("#shared").boundingBox();
    await page.focus("#shared");
    await page.keyboard.press("Enter");
    await page.waitForTimeout(100);
    assert.equal(await busy("shared"), "true");
    const during = await page.locator("#shared").boundingBox();
    assert.ok(during.width >= Math.round(before.width) - 0.5, "never narrower");
    assert.equal((await page.textContent("#shared")).trim(), "Saving…");
    assert.ok(await page.isVisible("#shared .spinner"), "spinner shown");
    assert.ok(
      await page.evaluate(() => document.activeElement?.id === "shared"),
      "focus kept",
    );
    await page.waitForTimeout(500);
    assert.equal(await busy("shared"), null);
  },
);

await check(
  "a plain button that disables itself still shows busy",
  async () => {
    await page.click("#self-disable");
    await page.waitForTimeout(100);
    assert.equal(await busy("self-disable"), "true");
    const look = await page.evaluate(() => {
      const b = document.getElementById("self-disable");
      const s = getComputedStyle(b);
      return {
        fill: s.webkitTextFillColor,
        color: s.color,
        before: getComputedStyle(b, "::before").width,
        min: b.style.minWidth,
      };
    });
    assert.equal(look.fill, look.color, "label stays visible");
    assert.equal(look.before, "14px", "spinner before the label");
    assert.ok(look.min.endsWith("px"), "never narrower than at rest");
    const opacity = await page.evaluate(
      () => getComputedStyle(document.getElementById("self-disable")).opacity,
    );
    assert.equal(opacity, "1");
    await page.waitForTimeout(500);
  },
);

await check("live-update polling never shows the bar", async () => {
  // The stream is down, so the view polls /api/live every 700 ms (after the 300 ms debounce).
  await page.waitForTimeout(1500);
  const seen = await page.evaluate(async () => {
    let shown = 0;
    const end = Date.now() + 4000;
    while (Date.now() < end) {
      if (document.querySelector('[role="progressbar"]')) shown++;
      await new Promise((r) => setTimeout(r, 50));
    }
    return shown;
  });
  const fetched = await page.evaluate(() =>
    performance
      .getEntriesByType("resource")
      .map((e) => e.name)
      .filter((n) => n.includes("/api/"))
      .slice(-5),
  );
  assert.ok(liveCalls >= 4, `polled ${liveCalls} times; ${fetched}`);
  assert.equal(seen, 0);
});

assert.deepEqual(errors, []);
await browser.close();
if (failed) {
  console.error(`\n${failed} check(s) failed.`);
  process.exit(1);
}
console.log("\nAll loading-state checks passed.");
