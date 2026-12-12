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
    <>
    <header className="topbar" id="bar">Top bar</header>
    <main id="first">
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
    <Cases />
    </>
  );
}
// The placements fixed after the review of Settings > Appearance & Reading
// and the survey of every page (each "?" beside its item, never alone on a
// line, before a control or among buttons).
function Cases() {
  return (
    <div id="cases" style={{ maxWidth: 560 }}>
      <section className="panel" id="look">
        <h2 id="look-title">Appearance</h2>
        <HelpTip>Saved in this browser.</HelpTip>
        <fieldset className="segmented" id="spacing">
          <legend>Spacing</legend>
          <label><input type="radio" name="d" defaultChecked />Compact</label>
          <label><input type="radio" name="d" />Roomy</label>
        </fieldset>
        <HelpTip id="spacing-help">Compact fits more on screen.</HelpTip>
        <div className="reading-options">
          <label className="check" id="extra">
            <input type="checkbox" aria-describedby="extra-help" />
            Extra reading space
          </label>
          <HelpTip id="extra-help">More space between lines.</HelpTip>
          <label className="check" id="underline">
            <input type="checkbox" />
            Underline text links
          </label>
          <HelpTip>Recognize links without colour.</HelpTip>
        </div>
        <div className="text-size-label" id="size-row">
          <label htmlFor="size">Text size</label>
          <output>100%</output>
        </div>
        <input id="size" type="range" style={{ width: "100%" }} />
        <HelpTip>Eight steps.</HelpTip>
      </section>
      <section className="panel" id="sections">
        <h3 id="sections-title">Sections</h3>
        <HelpTip>Hidden pages leave the sidebar.</HelpTip>
        <div className="sections-list">
          <fieldset>
            <legend>
              <label><input type="checkbox" />Observe</label>
            </legend>
          </fieldset>
        </div>
        <HelpTip>The button at the top left collapses the sidebar.</HelpTip>
      </section>
      <section className="panel" id="plain">
        <h3 id="plain-title">Webhook Tokens</h3>
        <table><tbody><tr><td>token-1</td></tr></tbody></table>
        <HelpTip>Each token signs requests.</HelpTip>
      </section>
      <header className="resource-head" id="head">
        <div className="resource-identity">
          <div className="resource-title"><h1>Docker Sockets</h1></div>
          <p className="resource-meta"><HelpTip as="span">Sockets agents reach Docker through.</HelpTip></p>
        </div>
      </header>
      <h3 id="long">Workspaces Across the Instance</h3>
      <HelpTip>Applies to every workspace.</HelpTip>
      <section className="rpanel" id="rpanel">
        <header>
          <h2>Secret Backends</h2>
          <div className="rpanel-aside">
            <span className="rpanel-meta">
              <HelpTip as="span">Where secrets are kept.</HelpTip>
            </span>
            <button type="button">Add Backend</button>
          </div>
        </header>
        <div className="rpanel-body">
          <form>
            <label className="wv-check" id="held">
              <input type="checkbox" />
              <span>
                <strong>Let WeManageIt check pages</strong>
                <HelpTip as="small">Fetches each page for its title.</HelpTip>
              </span>
            </label>
            <HelpTip>Pages already on boards show as blocked.</HelpTip>
          </form>
        </div>
      </section>
      <section className="panel" id="pill-card">
        <div className="panel-heading">
          <h2 id="pill">
            <svg width="18" height="18" aria-hidden="true" /> Webhook Tokens
          </h2>
        </div>
        <HelpTip>Each token signs requests.</HelpTip>
      </section>
      <nav id="menu" aria-label="Areas" style={{ display: "flex", flexDirection: "column", width: 320, position: "relative" }}>
        {["Dashboard", "Backup & Recovery"].map((n) => (
          <button key={n} type="button" style={{ display: "flex", width: "100%", gap: 12, padding: 12 }}>
            <svg width="21" height="21" aria-hidden="true" />
            <span style={{ flex: 1 }}>
              <strong style={{ display: "block" }}>{n}</strong>
              <HelpTip as="small">What {n} holds.</HelpTip>
            </span>
          </button>
        ))}
      </nav>
      <div className="page-layer" id="no-heading">
        <div className="section-title">
          <div>
            <h1 id="deliveries">Deliveries</h1>
          </div>
        </div>
        <section className="panel">
          <h3>Other Card</h3>
        </section>
        <section aria-label="Deliveries">
          <div className="toolbar">
            <select aria-label="Show"><option>All</option></select>
          </div>
          <HelpTip>A failed delivery is retried.</HelpTip>
          <div className="empty"><h3>Nothing Here</h3></div>
        </section>
      </div>
    </div>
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
    assert.equal(await page.locator("#first .help-tip-button").count(), 5);
  },
);
await check("the ? is a real button with a 24px hit area", async () => {
  const b = tip(page, "Forwarding");
  assert.equal(await b.evaluate((e) => e.tagName), "BUTTON");
  const area = await b.evaluate((e) => {
    const after = getComputedStyle(e, "::after");
    const r = e.getBoundingClientRect();
    // The button is one line tall, so its insets differ across and down.
    const px = (v) => parseFloat(v);
    return {
      w: r.width - px(after.left) - px(after.right),
      h: r.height - px(after.top) - px(after.bottom),
    };
  });
  assert.ok(area.w >= 23.9 && area.h >= 23.9, JSON.stringify(area));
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
  assert.equal(
    await page.locator("#first .help-tip-button:visible").count(),
    5,
  );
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

// Where each "?" of the review cases stands: its box, the boxes of the
// item it explains, and what is on its line.
const box = (page, sel) =>
  page.locator(sel).evaluate((e) => {
    const r = e.getBoundingClientRect();
    return { l: r.left, r: r.right, t: r.top, b: r.bottom };
  });
const sameLine = (a, b) =>
  Math.abs((a.t + a.b) / 2 - (b.t + b.b) / 2) <= Math.max(a.b - a.t, 8) / 2;
// textEnd is where an element's own text ends (not its full width).
const textEnd = (page, sel) =>
  page.locator(sel).evaluate((e) => {
    const range = document.createRange();
    const texts = [...e.childNodes].filter(
      (n) => n.nodeType === 3 && n.textContent.trim(),
    );
    range.selectNodeContents(texts[texts.length - 1]);
    const rs = range.getClientRects();
    const r = rs[rs.length - 1];
    return { l: r.left, r: r.right, t: r.top, b: r.bottom };
  });
// align: how far a "?"'s icon is from the centre of the line of the words
// it belongs to (dy; their first line beside a label or a title), and its
// gap after them (dx).
const align = (page, name) =>
  page
    .getByRole("button", { name, exact: true })
    .first()
    .evaluate((btn) => {
      const rects = (root) => {
        const out = [];
        const w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
        for (let n; (n = w.nextNode());) {
          if (!n.textContent.trim()) continue;
          if (n.parentElement.closest(".help-tip, .help-text")) continue;
          const r = document.createRange();
          r.selectNodeContents(n);
          out.push(...[...r.getClientRects()].filter((x) => x.width > 0));
        }
        return out;
      };
      const span = btn.closest(".help-tip");
      const anchor = span.style.getPropertyValue("position-anchor");
      let line;
      if (anchor) {
        const t = [...document.querySelectorAll("[data-help-beside]")].find(
          (e) => e.style.getPropertyValue("anchor-name") === anchor,
        );
        const rs = rects(t);
        line = rs.reduce((a, r) => (r.top < a.top - 2 ? r : a), rs[0]);
      } else {
        const w = document.createTreeWalker(
          document.body,
          NodeFilter.SHOW_TEXT,
        );
        w.currentNode = span;
        for (let n; (n = w.previousNode());) {
          if (
            !n.textContent.trim() ||
            n.parentElement.closest(".help-tip, .help-text")
          )
            continue;
          const r = document.createRange();
          r.selectNodeContents(n);
          const rs = [...r.getClientRects()].filter((x) => x.width > 0);
          if (rs.length) {
            line = rs[rs.length - 1];
            break;
          }
        }
      }
      const icon = btn.querySelector("svg").getBoundingClientRect();
      return {
        dy:
          Math.round(
            ((icon.top + icon.bottom) / 2 - (line.top + line.bottom) / 2) * 10,
          ) / 10,
        dx: Math.round((icon.left - line.right) * 10) / 10,
      };
    });
for (const width of [1280, 390]) {
  page = await open(width);
  await check(
    `${width}px: a group of options has its "?" in its legend, not before its buttons`,
    async () => {
      assert.equal(
        await page.locator("#spacing > legend .help-tip-button").count(),
        1,
      );
      const q = await box(page, "#spacing > legend .help-tip-button");
      const first = await box(page, "#spacing > label:first-of-type");
      assert.ok(q.b <= first.t + 1, "above the buttons");
    },
  );
  await check(
    `${width}px: a checkbox's "?" sits right after its label, on its line`,
    async () => {
      for (const id of ["extra", "underline"]) {
        const q = await box(page, `#${id} + .help-tip .help-tip-button`);
        const end = await textEnd(page, `#${id}`);
        assert.ok(sameLine(q, end), id + " same line");
        assert.ok(q.l >= end.r && q.l - end.r <= 16, id + " just after");
      }
      // The checkbox keeps its own name.
      assert.equal(
        await page
          .getByRole("checkbox", { name: "Extra reading space", exact: true })
          .count(),
        1,
      );
    },
  );
  await check(
    `${width}px: a range's "?" goes beside its label, before the value`,
    async () => {
      const q = await box(page, "#size-row .help-tip-button");
      const end = await textEnd(page, "#size-row > label");
      const value = await box(page, "#size-row output");
      assert.ok(sameLine(q, end) && q.l >= end.r && q.r <= value.l);
    },
  );
  await check(
    `${width}px: no "?" alone on a line, and showing them moves nothing`,
    async () => {
      const moved = await page.evaluate(() => {
        const items = [
          ...document.querySelectorAll(
            "#cases :is(h1, h2, h3, legend, label, input, output, table, p:not(.help-text))",
          ),
        ];
        const at = () => items.map((e) => e.getBoundingClientRect().top);
        const shown = at();
        document
          .querySelectorAll("#cases .help-tip")
          .forEach((t) => (t.style.display = "none"));
        const hidden = at();
        document
          .querySelectorAll("#cases .help-tip")
          .forEach((t) => (t.style.display = ""));
        return items
          .filter((_, i) => Math.abs(shown[i] - hidden[i]) > 1)
          .map((e) => e.tagName + " " + e.textContent.slice(0, 20));
      });
      assert.deepEqual(moved, []);
      for (const b of await page.locator("#cases .help-tip-button").all()) {
        if (!(await b.isVisible())) continue;
        await b.scrollIntoViewIfNeeded();
        const ok = await b.evaluate((btn) => {
          const r = btn.getBoundingClientRect();
          // Some text of the page (not a "?") within 24px before it.
          for (let x = r.left - 24; x < r.left; x += 2) {
            const e = document.elementFromPoint(x, (r.top + r.bottom) / 2);
            if (
              e &&
              !e.closest(".help-tip") &&
              e.closest("#cases") &&
              e.textContent.trim()
            )
              return true;
          }
          return false;
        });
        assert.ok(
          ok,
          (await b.getAttribute("aria-label")) + " has nothing before it",
        );
      }
    },
  );
  await check(
    `${width}px: a long heading wraps with its last word, not the "?" alone`,
    async () => {
      // Just wide enough for the text: the "?" has to wrap.
      await page.locator("#long").evaluate((h) => {
        h.style.width = "max-content";
        const range = document.createRange();
        range.selectNodeContents(h.firstChild);
        h.style.width = range.getBoundingClientRect().width + 2 + "px";
      });
      const q = await box(page, "#long .help-tip-button");
      const end = await textEnd(page, "#long");
      assert.ok(sameLine(q, end) && q.l >= end.r);
    },
  );
  await check(
    `${width}px: a paragraph of its own takes the nearest heading of its card`,
    async () => {
      // A heading without a "?" gets one; the page header's description goes
      // to the page title.
      assert.equal(
        await page.locator("#plain-title .help-tip-button").count(),
        1,
      );
      assert.equal(await page.locator("#head h1 .help-tip-button").count(), 1);
      // A heading with one already shares it: one "?", both texts.
      const q = page.locator("#sections-title .help-tip-button:visible");
      assert.equal(await q.count(), 1);
      await q.click();
      const text = await page.getByRole("dialog").innerText();
      assert.match(text, /Hidden pages leave the sidebar/);
      assert.match(text, /collapses the sidebar/);
      await page.keyboard.press("Escape");
      // A heading-less card's note goes to the page title, not to the card
      // before it.
      assert.equal(
        await page.locator("#deliveries .help-tip-button").count(),
        1,
      );
    },
  );
  await check(
    `${width}px: a panel's note goes to its title, not beside its buttons`,
    async () => {
      assert.equal(
        await page.locator("#rpanel h2 .help-tip-button").count(),
        1,
      );
      assert.equal(
        await page.locator("#rpanel .rpanel-aside .help-tip-button").count(),
        0,
      );
    },
  );
  await check(
    `${width}px: a label's own help and the note after it share one "?" at its end`,
    async () => {
      const q = page.locator("#held ~ .help-tip .help-tip-button:visible");
      assert.equal(await q.count(), 1);
      const qb = await q.evaluate((e) => {
        const r = e.getBoundingClientRect();
        return { l: r.left, r: r.right, t: r.top, b: r.bottom };
      });
      const end = await textEnd(page, "#held strong");
      assert.ok(sameLine(qb, end) && qb.l >= end.r && qb.l - end.r <= 16);
      await q.click();
      const text = await page.getByRole("dialog").innerText();
      assert.match(text, /Fetches each page/);
      assert.match(text, /already on boards/);
      await page.keyboard.press("Escape");
    },
  );
  await check(
    `${width}px: a menu item's "?" stands beside its title, not under the item`,
    async () => {
      for (const n of ["Dashboard", "Backup & Recovery"]) {
        const a = await align(page, "Help: " + n);
        assert.ok(
          Math.abs(a.dy) <= 2.5 && a.dx >= 2 && a.dx <= 14,
          n + " " + JSON.stringify(a),
        );
      }
      // Arrow keys and Tab: the item, then its "?".
      const order = await page.evaluate(() =>
        [...document.querySelectorAll("#menu button")].map(
          (b) =>
            b.getAttribute("aria-label") ??
            b.querySelector("strong").textContent,
        ),
      );
      assert.deepEqual(order, [
        "Dashboard",
        "Help: Dashboard",
        "Backup & Recovery",
        "Help: Backup & Recovery",
      ]);
    },
  );
  await check(
    `${width}px: every "?" is centred on its words' line, the same gap after them`,
    async () => {
      for (const n of [
        "Forwarding",
        "Webhook Tokens",
        "Backups",
        "Repository Name",
        "Extra reading space",
        "Docker Sockets",
      ]) {
        const a = await align(page, "Help: " + n);
        assert.ok(Math.abs(a.dy) <= 2.5, n + " dy " + a.dy);
        assert.ok(a.dx >= 2 && a.dx <= 14, n + " dx " + a.dx);
      }
    },
  );
  await page.close();
}

page = await open(390);
await check(
  '390px: a pop-up opens below a "?" under the top bar, not over it',
  async () => {
    const b = page.locator("#first h1 .help-tip-button").first();
    await b.click();
    const pop = await page.getByRole("dialog").boundingBox();
    const bar = await box(page, "#bar");
    const q = await b.boundingBox();
    assert.ok(pop.y >= bar.b, JSON.stringify({ pop, bar }));
    assert.ok(pop.y >= q.y + q.height, "below the ?");
    assert.ok(
      pop.y + pop.height <= 800 && pop.x >= 0 && pop.x + pop.width <= 390,
    );
    await page.keyboard.press("Escape");
  },
);
await page.close();

await check("no errors in the page", async () => {
  assert.deepEqual(errors, []);
});
await browser.close();
console.log(failed ? `\n${failed} check(s) failed.` : "\nAll checks passed.");
process.exit(failed ? 1 : 0);
