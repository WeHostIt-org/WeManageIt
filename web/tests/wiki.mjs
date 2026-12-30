// The Wiki in a real browser, with the repository's own documents and no
// Core: the home, a section and an article, search, the keyboard, the
// contents drawer, and every page at 320px without sideways scrolling or
// HTML tags showing as text.
//
//   node tests/wiki.mjs
//
// WMI_BROWSER_EXECUTABLE picks the browser (default: Edge); WMI_WIKI_SHOTS
// is a folder to write screenshots to.
import { chromium } from "@playwright/test";
import { build } from "esbuild";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { build as catalog, sources } from "../scripts/docs-bundle.mjs";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dir = path.join(process.env.WMI_TEST_OUT || os.tmpdir(), "wmi-wiki");
fs.mkdirSync(dir, { recursive: true });
const files = sources();
const sections = catalog(files);
const docs = sections.flatMap((s) => s.docs);

await build({
  stdin: {
    contents: `
import { createRoot } from "react-dom/client";
import { useEffect, useState } from "react";
import Wiki from "./src/modules/wiki/Wiki";
import { wikiFromLocation } from "./src/lib/wiki";
import { applyAppearance } from "./src/lib/theme";
applyAppearance();
function App() {
  const [route, setRoute] = useState(wikiFromLocation());
  useEffect(() => {
    const read = () => setRoute(wikiFromLocation());
    addEventListener("hashchange", read);
    return () => removeEventListener("hashchange", read);
  }, []);
  return (
    <div className="app-shell">
      <aside className="sidebar" />
      <div className="main-shell" data-width="bounded">
        <header className="topbar" />
        <main id="main-content" tabIndex={-1}>
          {route ? (
            <Wiki route={route} context="Compose stacks" onClose={() => { location.hash = "#stacks"; }} />
          ) : (
            <h1>Compose Stacks</h1>
          )}
        </main>
      </div>
    </div>
  );
}
createRoot(document.getElementById("root")).render(<App />);
`,
    resolveDir: web,
    loader: "tsx",
  },
  bundle: true,
  format: "iife",
  platform: "browser",
  outfile: path.join(dir, "page.js"),
  jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"' },
  loader: { ".css": "empty" },
  logLevel: "error",
  plugins: [
    {
      name: "virtual-wiki-docs",
      setup(b) {
        b.onResolve({ filter: /^virtual:wiki-docs$/ }, () => ({
          path: "wiki-docs",
          namespace: "virtual",
        }));
        b.onLoad({ filter: /.*/, namespace: "virtual" }, () => ({
          contents: JSON.stringify(Object.fromEntries(files)),
          loader: "json",
        }));
      },
    },
  ],
});
// The app's own style sheets in main.tsx's order, then the Wiki's.
const css = [
  ...fs
    .readFileSync(path.join(web, "src", "main.tsx"), "utf8")
    .matchAll(/^import "\.\/(.+\.css)";/gm),
]
  .map((m) => m[1])
  .concat("modules/wiki/wiki.css", "components/diagram-viewer.css")
  .map((f) => fs.readFileSync(path.join(web, "src", f), "utf8"))
  .join("\n")
  .replace(/^@import .*$/gm, "");
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>WeManageIt</title><style>${css}</style><div id="root"></div><script src="/page.js"></script>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
let failed = 0;
const errors = [];
const origin = "http://localhost:4999";
async function open(
  hash,
  { width = 1440, height = 900, last, ...options } = {},
) {
  const context = await browser.newContext({
    viewport: { width, height },
    permissions: ["clipboard-read", "clipboard-write"],
    ...options,
  });
  const page = await context.newPage();
  if (last)
    await page.addInitScript(
      (slug) => localStorage.setItem("wmi.wiki.last", slug),
      last,
    );
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route(origin + "/**", (route) => {
    const p = new URL(route.request().url()).pathname;
    if (p === "/page.js")
      return route.fulfill({ path: path.join(dir, "page.js") });
    if (p === "/")
      return route.fulfill({ contentType: "text/html", body: html });
    // The app's fonts, whose widths decide what fits.
    const file = path.join(web, "public", p);
    if (fs.existsSync(file)) return route.fulfill({ path: file });
    return route.fulfill({ status: 404, body: "" });
  });
  await page.goto(origin + "/" + hash);
  await page.locator(".wiki h1").first().waitFor();
  return page;
}
const go = async (page, hash) => {
  await page.evaluate((h) => (location.hash = h), hash);
  await page.waitForFunction(
    () =>
      !!document.querySelector(".wiki h1") ||
      !location.hash.startsWith("#wiki"),
  );
};
async function check(name, fn) {
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.log("FAIL", name, "\n    ", e.message);
  }
}
const decoration = (l) =>
  l.evaluate((e) => getComputedStyle(e).textDecorationLine);
const wide = (page) =>
  page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );

let page = await open("#wiki");
await check(
  "the home is a search, shortcuts and a card per section",
  async () => {
    assert.equal(
      await page.getByRole("heading", { level: 1 }).innerText(),
      "How Can We Help?",
    );
    assert.equal(await page.getByRole("search").count(), 1);
    assert.equal(await page.locator(".wiki-tree").count(), 0);
    const cards = page.locator(".wiki-cards > li");
    assert.equal(await cards.count(), sections.length);
    assert.deepEqual(
      await cards.locator("strong").allInnerTexts(),
      sections.map((s) => s.title),
    );
    // Every section's line shows whole.
    const lines = cards.locator("p");
    assert.equal(await lines.count(), sections.length);
    assert.ok(
      await lines.evaluateAll((ps) =>
        ps.every((p) => p.scrollHeight <= p.clientHeight),
      ),
    );
    const help = page.getByRole("link", {
      name: /Help for the page you came from/,
    });
    assert.match(await help.innerText(), /Compose Stacks/);
    assert.equal(await page.getByText("Pick up where you left off").count(), 0);
  },
);
await check("navigation is underlined on hover, not at rest", async () => {
  await page.evaluate(
    () => (document.documentElement.dataset.underlineLinks = "true"),
  );
  const card = page.locator(".wiki-cards a").nth(1);
  assert.equal(await decoration(card), "none");
  await card.hover();
  assert.equal(await decoration(card.locator("strong")), "underline");
  assert.equal(await decoration(card), "none");
});
await check(
  "a card opens its section beside the tree, one section open",
  async () => {
    await page.getByRole("link", { name: /^Infrastructure \d/ }).click();
    await page
      .getByRole("heading", { level: 1, name: "Infrastructure" })
      .waitFor();
    assert.equal(new URL(page.url()).hash, "#wiki/section/infrastructure");
    const open = page.locator('.wiki-tree [aria-expanded="true"]');
    assert.equal(await open.count(), 1);
    assert.equal(await open.getAttribute("aria-current"), "page");
    const infra = sections.find((s) => s.title === "Infrastructure");
    assert.equal(
      await page.locator(".wiki-section li").count(),
      infra.docs.length,
    );
    await page.locator(".wiki-section li a").first().click();
    await page
      .getByRole("heading", { level: 1, name: infra.docs[0].label })
      .waitFor();
  },
);
await check("an article has a breadcrumb whose links work", async () => {
  await go(page, "#wiki/agent-setup");
  const crumbs = page.getByRole("navigation", { name: "Breadcrumb" });
  assert.deepEqual(
    (await crumbs.locator("li").allInnerTexts()).map((t) =>
      t.replace(/^\/\s*/, "").trim(),
    ),
    ["Wiki", "Getting Started", "Agent Setup"],
  );
  assert.equal(
    await page.locator('.wiki-tree a[aria-current="page"]').innerText(),
    "Agent Setup",
  );
  assert.equal(
    await decoration(page.locator(".wiki-prose p a").first()),
    "underline",
  );
  assert.equal(
    await decoration(crumbs.getByRole("link", { name: "Wiki" })),
    "none",
  );
  await crumbs.getByRole("link", { name: "Getting Started" }).click();
  await page
    .getByRole("heading", { level: 1, name: "Getting Started" })
    .waitFor();
  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("link", { name: "Wiki" })
    .click();
  await page
    .getByRole("heading", { level: 1, name: "How Can We Help?" })
    .waitFor();
  assert.match(
    await page
      .getByRole("link", { name: /Pick up where you left off/ })
      .innerText(),
    /Agent Setup/,
  );
});
await check("previous and next follow the Wiki's order", async () => {
  await go(page, "#wiki/" + docs[1].slug);
  const steps = page.getByRole("navigation", {
    name: "Previous and next pages",
  });
  assert.deepEqual(await steps.locator("strong").allInnerTexts(), [
    docs[0].label,
    docs[2].label,
  ]);
  await steps.getByRole("link", { name: /^Next/ }).click();
  await page.getByRole("heading", { level: 1, name: docs[2].label }).waitFor();
  await page.waitForFunction(() => scrollY === 0);
});
await check(
  '"/" focuses search; Enter opens the best match, marked',
  async () => {
    // The app's own search leaves "/" alone when a page has taken it.
    await page.evaluate(() =>
      addEventListener("keydown", (e) => (window.taken = e.defaultPrevented), {
        once: true,
      }),
    );
    await page.keyboard.press("/");
    assert.equal(await page.evaluate(() => window.taken), true);
    const box = page.getByRole("searchbox", { name: "Search the Wiki" });
    assert.ok(await box.evaluate((e) => e === document.activeElement));
    assert.equal(await box.inputValue(), "");
    await page.keyboard.type("restic repository");
    await page
      .getByRole("heading", { level: 1, name: /Results for/ })
      .waitFor();
    assert.ok(
      await box.evaluate((e) => e === document.activeElement),
      "typing keeps focus",
    );
    await page.keyboard.press("Enter");
    await page.locator(".wiki-article mark").first().waitFor();
    assert.ok(
      !(await box.evaluate((e) => e === document.activeElement)),
      "focus moves to the page",
    );
    await box.fill("zzqqxx");
    await page.getByText("No page mentions every word you typed.").waitFor();
    await box.press("Escape");
    await page.locator(".wiki-article").waitFor();
    assert.ok(await box.evaluate((e) => e === document.activeElement));
  },
);
await check(
  "the home's results replace the cards and keep the box",
  async () => {
    await go(page, "#wiki");
    const box = page.getByRole("searchbox");
    await box.fill("fail2ban");
    await page
      .getByRole("heading", { level: 2, name: /Results for/ })
      .waitFor();
    assert.equal(await page.locator(".wiki-cards").count(), 0);
    await page.locator(".wiki-results li a").first().click();
    await page.locator(".wiki-article").waitFor();
  },
);
await check(
  "a deep link opens at its heading, and focus is there",
  async () => {
    await go(page, "#wiki/accessibility/keyboard-touch-and-screen-readers");
    await page.waitForFunction(() => {
      const h = document.getElementById(
        "wiki-keyboard-touch-and-screen-readers",
      );
      return (
        h &&
        Math.abs(h.getBoundingClientRect().top) < 60 &&
        document.activeElement === h
      );
    });
    assert.equal(
      await page.locator('.wiki-toc [aria-current="location"]').innerText(),
      "Keyboard, touch and screen readers",
    );
  },
);
await check(
  "code copies, an unknown page says so, and the Wiki closes",
  async () => {
    const withCode = docs.find(
      (d) =>
        /^```(sh|bash)/m.test(d.markdown) && !d.markdown.includes("mermaid"),
    );
    await go(page, "#wiki/" + withCode.slug);
    const block = page.locator(".wiki-code").first();
    await block.getByRole("button", { name: "Copy" }).click();
    await block.getByText("Copied").waitFor();
    assert.equal(
      (await page.evaluate(() => navigator.clipboard.readText())).replace(
        /\r\n/g,
        "\n",
      ),
      await block.locator("pre").evaluate((e) => e.textContent),
    );
    await go(page, "#wiki/no-such-page");
    await page.getByRole("alert").filter({ hasText: "no-such-page" }).waitFor();
    await page.getByRole("button", { name: "Close Wiki" }).click();
    await page.getByRole("heading", { name: "Compose Stacks" }).waitFor();
  },
);
await page.context().close();

page = await open("#wiki/agent-setup", {
  width: 375,
  height: 812,
  reducedMotion: "reduce",
});
await check(
  "on a phone the tree is a drawer that gives focus back",
  async () => {
    assert.equal(
      await page.locator(".wiki-side > .wiki-tree").isVisible(),
      false,
    );
    const button = page.getByRole("button", { name: "Contents", exact: true });
    await button.click();
    const drawer = page.getByRole("dialog", { name: "Wiki contents" });
    await drawer.waitFor();
    assert.equal(
      await drawer.evaluate((e) => getComputedStyle(e).animationName),
      "none",
    );
    await page.keyboard.press("Escape");
    await drawer.waitFor({ state: "detached" });
    assert.ok(await button.evaluate((e) => e === document.activeElement));
    await button.click();
    await drawer.getByRole("link", { name: "Architecture" }).click();
    await page
      .getByRole("heading", { level: 1, name: "Architecture" })
      .waitFor();
    assert.equal(await drawer.count(), 0);
    assert.ok(await page.locator(".wiki-toc-inline").isVisible());
  },
);
await page.context().close();

page = await open("#wiki", { width: 320, height: 700 });
await check("every page fits 320px and shows no HTML tags", async () => {
  const bad = [];
  if ((await wide(page)) > 0) bad.push("home scrolls sideways");
  const routes = [
    ...sections.map((s) => [
      "#wiki/section/" + s.title.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, "-"),
      s.title,
    ]),
    ...docs.map((d) => ["#wiki/" + d.slug, d.label]),
  ];
  for (const [hash, title] of routes) {
    await page.evaluate((h) => (location.hash = h), hash);
    await page.waitForFunction(
      (t) => document.querySelector(".wiki-main h1")?.textContent === t,
      title,
    );
    const over = await wide(page);
    if (over > 0) {
      const what = await page.evaluate(() =>
        [...document.querySelectorAll(".wiki *")]
          .filter((e) => e.getBoundingClientRect().right > innerWidth)
          .filter((e) => !e.closest("pre, .wiki-table"))
          .map(
            (e) =>
              e.tagName + "." + e.className + " " + e.textContent.slice(0, 60),
          )
          .slice(0, 3),
      );
      bad.push(`${hash} is ${over}px too wide: ${what.join("; ")}`);
    }
    const tag = await page.evaluate(() => {
      const prose = document.querySelector(".wiki-prose")?.cloneNode(true);
      prose?.querySelectorAll("code, pre").forEach((e) => e.remove());
      return prose?.textContent.match(
        /<!--|<\/?(div|details|summary|br|img|a|b|p)\b/,
      )?.[0];
    });
    if (tag) bad.push(`${hash} shows ${tag}`);
  }
  assert.deepEqual(bad, []);
});
await page.context().close();

const shots = process.env.WMI_WIKI_SHOTS;
if (shots) {
  fs.mkdirSync(shots, { recursive: true });
  for (const theme of ["dark", "light"])
    for (const [size, view] of [
      ["desktop", { width: 1440, height: 900 }],
      ["phone", { width: 375, height: 812 }],
    ])
      for (const [name, hash] of [
        ["home", "#wiki"],
        ["section", "#wiki/section/infrastructure"],
        ["article", "#wiki/agent-setup"],
        ["introduction", "#wiki/introduction"],
      ]) {
        const p = await open(hash, { ...view, last: "agent-setup" });
        await p.evaluate((t) => {
          document.documentElement.dataset.theme = t;
          document.documentElement.style.colorScheme = t;
        }, theme);
        await p.waitForTimeout(name === "introduction" ? 2500 : 200);
        await p.screenshot({
          path: path.join(shots, `${name}-${theme}-${size}.png`),
        });
        await p.context().close();
      }
}

await browser.close();
if (errors.length) {
  failed++;
  console.log("FAIL page errors\n    ", [...new Set(errors)].join("\n     "));
}
console.log(failed ? `\n${failed} failed.` : "\nAll Wiki checks passed.");
process.exit(failed ? 1 : 0);
