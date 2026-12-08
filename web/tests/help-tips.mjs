// Help texts and their "?" in a real browser, no Core needed: bundles a
// small page from the app's own HelpTip, Field, SectionTitle and Help
// button, and checks placement, opening, keyboard, one pop-up at a time,
// the guide link, both Help modes and a 320px screen.
//
//   node tests/help-tips.mjs
import { chromium } from "@playwright/test";
import { build } from "esbuild";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
// WMI_TEST_OUT chooses where the bundle goes (default: the temp directory).
const dir = path.join(process.env.WMI_TEST_OUT || os.tmpdir(), "wmi-help-tips");
fs.mkdirSync(dir, { recursive: true });
const entry = path.join(dir, "page.tsx");
const src = (p) => JSON.stringify(path.join(web, "src", p).replace(/\\/g, "/"));
fs.writeFileSync(
  entry,
  `
import { createRoot } from "react-dom/client";
import { useState } from "react";
import { HelpTip } from ${src("components/HelpTip")};
import { Field, SectionTitle } from ${src("components/ui")};
import { HelpButton } from ${src("components/AccessibilityPanel")};
import { applyAppearance } from ${src("lib/theme")};
applyAppearance();
function App() {
  const [clicks, setClicks] = useState(0);
  const [name, setName] = useState("");
  return (
    <main>
      <HelpButton />
      <SectionTitle eyebrow="" title="Backups" description="Snapshots of your Servers, kept by policy." helpDoc="backups" />
      <section aria-labelledby="fwd">
        <h3 id="fwd">Forwarding</h3>
        <HelpTip id="fwd-help" doc="settings.audit" section="Forwarding to Syslog and SIEM">New entries go to each destination within seconds.</HelpTip>
        <p>Destinations: 2. <HelpTip as="span">Each is tried in order.</HelpTip></p>
      </section>
      <form>
        <Field label="Repository Name" hint="The name people see in lists, reports and every notification.">
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <button type="button" id="card" onClick={() => setClicks(clicks + 1)}>
          <strong>Alongside</strong>
          <HelpTip as="small">A new container with new volumes.</HelpTip>
        </button>
        <p id="clicks">{clicks}</p>
        <HelpTip keep>Not help this time.</HelpTip>
      </form>
      <button id="after">After</button>
    </main>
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
  loader: { ".css": "empty", ".json": "json" },
  logLevel: "error",
});
const css = [
  "theme.css",
  "styles.css",
  "graphite.css",
  "reading.css",
  "accessibility.css",
  "evolution.css",
]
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
const errors = [];
async function open(width = 1280) {
  const page = await browser.newPage({ viewport: { width, height: 800 } });
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
  await page.route("http://wmi.test/**", async (route) => {
    const p = new URL(route.request().url()).pathname;
    if (p === "/")
      return route.fulfill({ contentType: "text/html", body: html });
    if (p === "/page.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: fs.readFileSync(path.join(dir, "page.js")),
      });
    return route.fulfill({ json: {} });
  });
  await page.goto("http://wmi.test/");
  await page.waitForSelector(".help-tip-button");
  return page;
}
async function check(name, fn) {
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.log("FAIL", name, "\n    ", e.message);
  }
}
const helpMode = (page) =>
  page.evaluate(() => document.documentElement.dataset.help);
const tip = (page, name) =>
  name === "Forwarding"
    ? page.locator("#fwd .help-tip-button")
    : page.getByRole("button", { name: "Help: " + name }).first();

let page = await open();
await check(
  "Help is off by default: texts hidden, a ? beside each item",
  async () => {
    assert.equal(await helpMode(page), "off");
    assert.equal(await page.locator("#fwd-help").isVisible(), false);
    // In the heading it explains, named after it.
    assert.equal(
      await page.locator("#fwd .help-tip-button").getAttribute("aria-label"),
      "Help: Forwarding",
    );
    // Beside the page title, the field label, inside a sentence, and after
    // (not inside) a button.
    for (const n of ["Backups", "Repository Name", "Forwarding"])
      assert.equal((await tip(page, n).count()) >= 1, true, n);
    assert.equal(await page.locator("#card .help-tip-button").count(), 0);
    assert.equal(
      await page.locator("#card + .help-tip .help-tip-button").count(),
      1,
    );
    // keep: no ? and the text shows.
    assert.equal(await page.getByText("Not help this time.").isVisible(), true);
    assert.equal(await page.locator(".help-tip-button").count(), 5);
  },
);
await check("the ? is a real button with a 24px hit area", async () => {
  const b = tip(page, "Forwarding");
  assert.equal(await b.evaluate((e) => e.tagName), "BUTTON");
  const area = await b.evaluate((e) => {
    const after = getComputedStyle(e, "::after");
    const r = e.getBoundingClientRect();
    const inset = parseFloat(after.top);
    return { w: r.width - 2 * inset, h: r.height - 2 * inset };
  });
  assert.ok(area.w >= 24 && area.h >= 24, JSON.stringify(area));
});
await check("a field keeps its description link and its own name", async () => {
  const input = page.getByRole("textbox", { name: "Repository Name" });
  assert.equal(await input.count(), 1);
  const hint = await input.getAttribute("aria-describedby");
  assert.ok(hint);
  assert.equal(
    await page.evaluate((id) => document.getElementById(id)?.textContent, hint),
    "The name people see in lists, reports and every notification.",
  );
});
await check(
  "activating opens the pop-up with the text and the guide link",
  async () => {
    const b = tip(page, "Forwarding");
    await b.click();
    const dialog = page.getByRole("dialog", { name: "Forwarding" });
    await dialog.waitFor();
    assert.equal(await b.getAttribute("aria-expanded"), "true");
    assert.match(
      await dialog.innerText(),
      /New entries go to each destination/,
    );
    const link = dialog.getByRole("link", { name: "Open The Guide" });
    assert.equal(
      await link.getAttribute("href"),
      "#wiki/audit/forwarding-to-syslog-and-siem",
    );
    // Focus moves into the pop-up, so it is read out.
    assert.equal(
      await page.evaluate(() => document.activeElement?.getAttribute("role")),
      "dialog",
    );
    // The pop-up does not cover the heading's ?.
    const bb = await b.boundingBox(),
      db = await dialog.boundingBox();
    assert.ok(
      db.x >= bb.x + bb.width ||
        db.y + db.height <= bb.y ||
        db.y >= bb.y + bb.height,
    );
  },
);
await check("Escape closes and focus returns to the ?", async () => {
  await page.keyboard.press("Escape");
  assert.equal(await page.getByRole("dialog").count(), 0);
  assert.equal(
    await page.evaluate(() =>
      document.activeElement?.getAttribute("aria-label"),
    ),
    "Help: Forwarding",
  );
  assert.equal(
    await tip(page, "Forwarding").getAttribute("aria-expanded"),
    "false",
  );
});
await check(
  "keyboard: Enter opens, Tab reaches the link, Tab again moves on",
  async () => {
    await page.keyboard.press("Enter");
    await page.getByRole("dialog").waitFor();
    await page.keyboard.press("Tab");
    assert.equal(
      await page.evaluate(() => document.activeElement?.textContent),
      "Open The Guide",
    );
    await page.keyboard.press("Tab");
    assert.equal(await page.getByRole("dialog").count(), 0);
    // On to what follows the ? in the page, not the end of the document.
    assert.equal(
      await page.evaluate(
        () => document.activeElement?.closest("section") !== null,
      ),
      true,
    );
  },
);
await check("one pop-up at a time", async () => {
  await tip(page, "Backups").click();
  await tip(page, "Repository Name").click();
  assert.equal(await page.getByRole("dialog").count(), 1);
  assert.equal(
    await page.getByRole("dialog", { name: "Repository Name" }).count(),
    1,
  );
});
await check("a click outside closes it", async () => {
  await page.mouse.click(5, 790);
  assert.equal(await page.getByRole("dialog").count(), 0);
});
await check("the ? after a button does not press the button", async () => {
  await page.locator("#card + .help-tip .help-tip-button").click();
  assert.equal(await page.locator("#clicks").innerText(), "0");
  assert.equal(
    await page.getByRole("dialog", { name: "Alongside" }).count(),
    1,
  );
  await page.keyboard.press("Escape");
});
await check("Help on: every text shows in place and the ? go", async () => {
  await tip(page, "Backups").click();
  await page.getByRole("button", { name: "Help", exact: true }).click();
  assert.equal(await helpMode(page), "on");
  assert.equal(await page.locator("#fwd-help").isVisible(), true);
  assert.equal(
    await page.getByText("Each is tried in order.").isVisible(),
    true,
  );
  assert.equal(await page.locator(".help-tip-button:visible").count(), 0);
  assert.equal(await page.getByRole("dialog").count(), 0);
  // And off again.
  await page.getByRole("button", { name: "Help", exact: true }).click();
  assert.equal(await helpMode(page), "off");
  assert.equal(await page.locator("#fwd-help").isVisible(), false);
  assert.equal(await page.locator(".help-tip-button:visible").count(), 5);
});
await page.close();

page = await open(320);
await check("at 320px the pop-up stays inside the screen", async () => {
  for (const n of ["Backups", "Repository Name", "Forwarding"]) {
    await tip(page, n).click();
    const box = await page.getByRole("dialog").boundingBox();
    assert.ok(
      box.x >= 0 && box.x + box.width <= 320,
      n + " " + JSON.stringify(box),
    );
    await page.keyboard.press("Escape");
  }
});
await page.close();

await check("no errors in the page", async () => {
  assert.deepEqual(errors, []);
});
await browser.close();
console.log(failed ? `\n${failed} check(s) failed.` : "\nAll checks passed.");
process.exit(failed ? 1 : 0);
