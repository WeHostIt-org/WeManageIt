// Shared looks that broke before. The foot of dialogs in a real browser, no Core needed: in every way a
// dialog holds its buttons, the row runs from edge to edge in the dialog's
// own colour, with even padding and nothing under it, and stays in view
// while what is above it scrolls. Pull Images is shown as the example.
// And names drawn as links: no box behind them under the pointer.
//
//   node tests/dialog-foot.mjs [part of a check's name]
//
// WMI_TEST_OUT chooses where the bundle goes; WMI_TEST_SHOTS, when set, is a
// folder for screenshots.
import { chromium } from "@playwright/test";
import { build } from "esbuild";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dir = path.join(
  process.env.WMI_TEST_OUT || os.tmpdir(),
  "wmi-dialog-foot",
);
fs.mkdirSync(dir, { recursive: true });
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const entry = path.join(dir, "page.tsx");
const src = (p) => JSON.stringify(path.join(web, "src", p).replace(/\\/g, "/"));
fs.writeFileSync(
  entry,
  `
import { useState } from "react";
import { createRoot } from "react-dom/client";
import { Modal } from ${src("components/ui")};
import { Choice } from ${src("components/Combobox")};
import { announce } from ${src("lib/announcer")};
import PullImages from ${src("modules/stacks/PullImages")};
const no = () => {};
window.announce = announce;
const q = new URLSearchParams(location.search);
const lines = Array.from({ length: q.get("long") ? 60 : 2 }, (_, i) => <p key={i}>Line {i + 1}</p>);
if (q.get("pick")) lines.push(<Choice key="pick" aria-label="Owner" value="a" onChange={no} options={[{ value: "a", label: "Ada" }, { value: "b", label: "Ben" }]} />);
const foot = (extra = "") => <div className={"form-actions" + extra}><button type="button">Cancel</button><button className="primary">Save</button></div>;
function Closing(props) {
  const [open, setOpen] = useState(true);
  return open ? <Modal title="Edit Thing" onClose={() => setOpen(false)} {...props}><input type="search" aria-label="Find" /><input aria-label="Name" defaultValue="shop" /><button type="button" role="switch" aria-checked="false">Track</button>{foot()}</Modal> : <div className="panel">Closed</div>;
}
const kinds = {
  closing: <Closing />,
  once: <Closing closeOnBackdrop={false} />,
  question: <Closing role="alertdialog" />,
  direct: <Modal title="Direct" onClose={no}>{lines}{foot()}</Modal>,
  form: <Modal title="Form" onClose={no}><form>{lines}{foot()}</form></Modal>,
  "wide sticky": <Modal title="Sticky" onClose={no} wide><form>{lines}{foot(" sticky-actions")}</form></Modal>,
  "medium direct": <Modal title="Medium" onClose={no} medium>{lines}{foot()}</Modal>,
  "medium form": <Modal title="Medium Form" onClose={no} medium><form>{lines}{foot()}</form></Modal>,
  "medium review": <Modal title="Review" onClose={no} medium><section className="review-step">{lines}{foot()}</section><form hidden>{lines}{foot()}</form></Modal>,
  "medium scroll": <Modal title="Scroll" onClose={no} medium><div className="modal-scroll"><div>{lines}{foot()}</div></div></Modal>,
  "medium options": <Modal title="Options" onClose={no} medium><div className="agent-options-dialog">{lines}{foot()}</div></Modal>,
  "medium list": <Modal title="List" onClose={no} medium><ul className="pick-list">{lines.map((l, i) => <li key={i}><div>{l}</div></li>)}</ul>{foot()}</Modal>,
  links: <div className="panel"><button>plain button</button><div className="table-scroll"><table><tbody>
    {["link-button", "row-link", "link-button row-link", "text-button"].map((c) => <tr key={c}><td><button className={c}>{c} name</button></td><td>Up</td></tr>)}
    </tbody></table></div><ul>{["link-button", "text-button"].map((c) => <li key={c}><button className={c}>{c} item</button></li>)}</ul>
    <div className="action-menu-list"><button className="text-button">menu entry</button></div></div>,
  pull: <PullImages stack="k1" name="shop" server="edge" version={1} services={["db", "web"]} initial={[]} onClose={no} onQueued={no} />,
};
createRoot(document.getElementById("root")).render(kinds[q.get("kind")]);
`,
);
await build({
  entryPoints: [entry],
  bundle: true,
  outfile: path.join(dir, "page.js"),
  jsx: "automatic",
  nodePaths: [path.join(web, "node_modules")],
  define: { "process.env.NODE_ENV": '"production"' },
  loader: {
    ".css": "css",
    ".woff2": "empty",
    ".woff": "empty",
    ".ttf": "empty",
  },
  plugins: [
    {
      name: "virtual-wiki-docs",
      setup(b) {
        b.onResolve({ filter: /^virtual:wiki-docs$/ }, () => ({
          path: "wiki-docs",
          namespace: "virtual",
        }));
        b.onLoad({ filter: /.*/, namespace: "virtual" }, () => ({
          contents: "export default {};",
          loader: "js",
        }));
      },
    },
  ],
  logLevel: "error",
});
// The app's stylesheets in main.tsx's order, then the page's own.
const css = [
  ...[
    ...fs
      .readFileSync(path.join(web, "src", "main.tsx"), "utf8")
      .matchAll(/import "\.\/([^"]+\.css)"/g),
  ].map((m) => fs.readFileSync(path.join(web, "src", m[1]), "utf8")),
  fs.existsSync(path.join(dir, "page.css"))
    ? fs.readFileSync(path.join(dir, "page.css"), "utf8")
    : "",
].join("\n");
const thing = (id, name) => ({
  id,
  key: id,
  kind: "container",
  name,
  criticality: 0,
  why: "part of shop",
});
const none = {
  down: [],
  reduced: [],
  atRisk: [],
  unprotected: [],
  willAlert: [],
  provisionedBy: [],
  targets: [],
  owners: [],
  onCall: [],
  incidents: [],
  maintenance: [],
  recentChanges: [],
  hidden: 0,
  incomplete: false,
  highestCriticality: 0,
  policy: {},
};
const impact = {
  ...none,
  operation: "upgrade",
  interrupted: [thing("a", "shop-db-1"), thing("b", "shop-web-1")],
};
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
async function open(
  query,
  { width = 1280, height = 800, theme = "dark" } = {},
) {
  const page = await browser.newPage({ viewport: { width, height } });
  page.setDefaultTimeout(20000);
  await page.route("http://wmi.test/**", (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/")
      return route.fulfill({
        contentType: "text/html",
        body: `<!doctype html><html lang="en" data-theme="${theme}"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Dialogs</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`,
      });
    if (url.pathname === "/page.css")
      return route.fulfill({ contentType: "text/css", body: css });
    if (url.pathname === "/page.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: fs.readFileSync(path.join(dir, "page.js"), "utf8"),
      });
    if (url.pathname === "/api/inventory/impact")
      return route.fulfill({ json: impact });
    return route.fulfill({ status: 404, json: { error: "Not found" } });
  });
  await page.goto("http://wmi.test/?" + query);
  await page
    .locator("dialog[open] .form-actions:visible, .panel")
    .first()
    .waitFor();
  return page;
}
// What is wrong with the dialog's foot, in words.
const problems = (page) =>
  page.evaluate(async () => {
    const found = [];
    const d = document.querySelector("dialog");
    const foot = [...d.querySelectorAll(".form-actions")].find((e) =>
      e.checkVisibility(),
    );
    const near = (a, b, what) => {
      if (Math.abs(a - b) > 1.5) found.push(`${what}: ${a} and ${b}`);
    };
    const look = (when) => {
      const o = d.getBoundingClientRect(),
        f = foot.getBoundingClientRect(),
        b = parseFloat(getComputedStyle(d).borderBottomWidth);
      // A classic scrollbar takes its room at the right.
      const bar = Math.max(
        ...[d, ...d.querySelectorAll("*")]
          .filter((e) => e.contains(foot) && e !== foot)
          .map((e) =>
            getComputedStyle(e).overflowY === "auto"
              ? e.offsetWidth - e.clientWidth
              : 0,
          ),
        0,
      );
      near(f.left, o.left + b, when + " left");
      near(f.right + Math.max(0, bar - 2 * b), o.right - b, when + " right");
      near(f.bottom, o.bottom - b, when + " bottom");
      const kids = [...foot.children].map((c) => c.getBoundingClientRect());
      near(
        Math.min(...kids.map((k) => k.top)) - f.top - 1,
        f.bottom - Math.max(...kids.map((k) => k.bottom)),
        when + " padding above and below",
      );
    };
    look("At the top");
    for (const e of [d, ...d.querySelectorAll("*")]) {
      if (
        e.scrollWidth > e.clientWidth + 1 &&
        getComputedStyle(e).overflowX === "auto"
      )
        found.push("scrolls sideways: " + e.className);
      e.scrollTop = 1e6;
    }
    look("At the end");
    const last = [...d.querySelectorAll("p")]
      .filter((e) => e.checkVisibility())
      .at(-1);
    if (
      last &&
      last.getBoundingClientRect().bottom > foot.getBoundingClientRect().top + 1
    )
      found.push("the foot covers the last line");
    if (
      getComputedStyle(d).backgroundColor !==
      getComputedStyle(foot).backgroundColor
    )
      found.push("the foot has another colour");
    return found;
  });
const only = process.argv[2] ?? "";
let failed = 0;
async function check(name, fn) {
  if (!name.includes(only)) return;
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.error("FAIL", name, "\n    ", e.stack);
  } finally {
    for (const c of browser.contexts()) await c.close();
  }
}
for (const kind of [
  "direct",
  "form",
  "wide sticky",
  "medium direct",
  "medium form",
  "medium review",
  "medium scroll",
  "medium options",
  "medium list",
])
  await check(`The foot of a ${kind} dialog`, async () => {
    const found = {};
    for (const long of ["", "1"])
      for (const width of [1280, 320]) {
        const p = await open(`kind=${kind}&long=${long}`, { width });
        const wrong = await problems(p);
        if (wrong.length) found[`${width}${long && " long"}`] = wrong;
        await p.close();
      }
    assert.deepEqual(found, {});
  });
// A dropdown's list and the announcer's words are put inside the dialog,
// after its form: they must not count as something that follows the foot.
await check(
  "A dropdown or an announcement leaves its dialog as it was",
  async () => {
    const found = {};
    for (const kind of [
      "direct",
      "form",
      "wide sticky",
      "medium direct",
      "medium form",
      "medium review",
      "medium scroll",
      "medium options",
    ])
      for (const long of ["", "1"]) {
        const p = await open(`kind=${kind}&pick=1&long=${long}`);
        const sizes = () =>
          p.evaluate(() =>
            ["dialog", "dialog .form-actions", "[role=combobox]"].map((s) => {
              const { x, y, width, height } = document
                .querySelector(s)
                .getBoundingClientRect();
              return [x, y, width, height].map(Math.round).join(" ");
            }),
          );
        const box = p.getByRole("combobox", { name: "Owner" });
        await box.scrollIntoViewIfNeeded();
        const before = await sizes();
        await box.click();
        await p.getByRole("listbox", { name: "Suggestions" }).waitFor();
        const after = await sizes();
        if (after.join() !== before.join())
          found[kind + (long && " long")] = { before, after };
        await p.keyboard.press("Escape");
        await p.evaluate(() => window.announce("Saved"));
        await p.locator("dialog > [data-announcer]").waitFor({
          state: "attached",
        });
        const told = await sizes();
        if (told.join() !== before.join())
          found[kind + (long && " long") + " told"] = { before, told };
        await p.close();
      }
    assert.deepEqual(found, {});
  },
);
for (const theme of ["dark", "light"])
  for (const [width, height] of [
    [1280, 800],
    [375, 700],
  ])
    await check(`Pull Images at ${width}px (${theme})`, async () => {
      const p = await open("kind=pull", { width, height, theme });
      const d = p.getByRole("dialog", { name: "Pull Images For shop" });
      await d.getByText("Interrupted (2)").waitFor();
      await d.getByRole("button", { name: "Pull and Redeploy" }).waitFor();
      if (shots)
        await p.screenshot({
          path: path.join(shots, `pull-images-${width}-${theme}.png`),
        });
      assert.deepEqual(await problems(p), []);
    });
for (const theme of ["dark", "light"])
  await check(`Names drawn as links under the pointer (${theme})`, async () => {
    const p = await open("kind=links", { theme });
    const look = async (b) => {
      await b.hover();
      await p.waitForTimeout(250);
      return b.evaluate((e) => {
        const s = getComputedStyle(e);
        return [s.backgroundColor, s.textDecorationLine];
      });
    };
    const names = p.getByRole("button", { name: /(name|item)$/ });
    assert.equal(await names.count(), 6);
    for (const b of await names.all())
      assert.deepEqual(
        await look(b),
        ["rgba(0, 0, 0, 0)", "underline"],
        await b.innerText(),
      );
    if (shots) {
      await names.first().hover();
      await p.screenshot({ path: path.join(shots, `link-hover-${theme}.png`) });
    }
    // Buttons and menu entries keep their fill.
    for (const name of ["menu entry", "plain button"])
      assert.notEqual(
        (await look(p.getByRole("button", { name })))[0],
        "rgba(0, 0, 0, 0)",
        name,
      );
  });
await check("A click outside a dialog", async () => {
  const outside = (p) => p.mouse.click(10, 10);
  const edit = (p) => p.getByRole("dialog", { name: "Edit Thing" });
  const ask = (p) => p.getByRole("alertdialog", { name: "Discard Changes?" });
  const closed = (p) => p.getByText("Closed", { exact: true }).waitFor();
  // Nothing changed, or only a search: it closes.
  let p = await open("kind=closing");
  await p.getByLabel("Find").fill("web");
  await outside(p);
  await closed(p);
  // Typed text and a switch are asked about; Keep Editing keeps the text.
  for (const change of [
    (q) => q.getByLabel("Name").fill("shop-2"),
    (q) => q.getByRole("switch").click(),
  ]) {
    p = await open("kind=closing");
    await change(p);
    await outside(p);
    await ask(p).waitFor();
    await outside(p);
    await ask(p).getByRole("button", { name: "Keep Editing" }).click();
    await ask(p).waitFor({ state: "detached" });
    assert.equal(await edit(p).count(), 1);
    await outside(p);
    await ask(p).getByRole("button", { name: "Discard Changes" }).click();
    await closed(p);
  }
  // Letting go outside after selecting text inside is not a click outside.
  p = await open("kind=closing");
  const box = await p.getByLabel("Name").boundingBox();
  await p.mouse.move(box.x + 20, box.y + 10);
  await p.mouse.down();
  await p.mouse.move(10, 10);
  await p.mouse.up();
  assert.equal(await edit(p).count(), 1);
  // Turned off, shown once, and a question: they stay open.
  await p.evaluate(() => {
    document.documentElement.dataset.clickOutside = "false";
  });
  await outside(p);
  assert.equal(await edit(p).count(), 1);
  for (const kind of ["once", "question"]) {
    p = await open("kind=" + kind);
    await outside(p);
    assert.equal(await p.getByText("Closed", { exact: true }).count(), 0, kind);
  }
});
await browser.close();
if (failed) {
  console.error(`${failed} check(s) failed.`);
  process.exit(1);
}
console.log("All dialog foot and link checks passed.");
