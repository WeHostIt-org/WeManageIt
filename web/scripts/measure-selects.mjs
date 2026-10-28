// Measures every visible native <select> on every page against a running
// Core: how far its text and chevron sit from the box's centre line, the
// chevron's right padding, and whether it matches the controls beside it.
//
//   WMI_BASE_URL=http://127.0.0.1:8080 WMI_SETUP_TOKEN=… \
//     node scripts/measure-selects.mjs out.json
//
// With a setup token it creates the first administrator; with
// WMI_USERNAME/WMI_PASSWORD it signs in instead. Text is measured with a
// temporary "HHHH" option so the ink spans cap height to baseline and its
// middle is the optical centre, whatever the real option says.
import { chromium } from "@playwright/test";
import { readFileSync, writeFileSync } from "node:fs";

const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL to a running Core.");
const out = process.argv[2] ?? "selects.json";
const username = process.env.WMI_USERNAME ?? "select-admin";
const password = process.env.WMI_PASSWORD ?? "select-measure-password-2026";
const themes = (process.env.WMI_THEMES ?? "dark,light").split(",");
const width = Number(process.env.WMI_WIDTH ?? 1440);

const source = readFileSync(
  new URL("../src/lib/workspaces.ts", import.meta.url),
  "utf8",
);
const start = source.indexOf("export const pageAreas");
const block = source.slice(start, source.indexOf("\n}", start));
const pages = process.env.WMI_PAGES
  ? process.env.WMI_PAGES.split(",")
  : [
      ...[...block.matchAll(/^\s+(?:"([^"]+)"|([A-Za-z]+)):/gm)].map(
        (m) => m[1] ?? m[2],
      ),
      "Settings",
    ];

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width, height: 1000 },
  deviceScaleFactor: 2,
});
const page = await context.newPage();
await page.goto(base);
const api = (method, path, body) =>
  page.evaluate(
    async ([method, path, body]) => {
      const r = await fetch(path, {
        method,
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: body ? JSON.stringify(body) : undefined,
      });
      return { status: r.status, text: await r.text() };
    },
    [method, path, body],
  );
if (process.env.WMI_SETUP_TOKEN) {
  const r = await api("POST", "/api/auth/setup", {
    setupToken: process.env.WMI_SETUP_TOKEN,
    username,
    password,
  });
  if (r.status !== 200 && r.status !== 409) throw new Error(r.text);
}
{
  const r = await api("POST", "/api/auth/login", { username, password });
  if (r.status !== 200) throw new Error("Sign-in failed: " + r.text);
  // Later page links only change the hash; boot the app signed in first.
  await page.reload();
  await page.waitForSelector("main h1", { timeout: 20000 });
}

// Ink analysis runs in the page: a PNG of one select goes through a canvas.
async function inkOf(handle, box) {
  const png = await handle.screenshot({ animations: "disabled" });
  return page.evaluate(
    async ([b64, box]) => {
      const img = new Image();
      img.src = "data:image/png;base64," + b64;
      await img.decode();
      const c = document.createElement("canvas");
      c.width = img.width;
      c.height = img.height;
      const g = c.getContext("2d");
      g.drawImage(img, 0, 0);
      const s = img.width / box.width;
      // Inside the border, and clear of its rounded corners, so neither the
      // border nor a focus ring counts as ink.
      const x0 = Math.ceil((box.bl + 1) * s),
        x1 = Math.floor(img.width - (box.br + 1) * s),
        y0 = Math.ceil((box.bt + box.radius + 1) * s),
        y1 = Math.floor(img.height - (box.bb + box.radius + 1) * s);
      const d = g.getImageData(0, 0, img.width, img.height).data;
      const at = (x, y) => {
        const i = (y * img.width + x) * 4;
        return [d[i], d[i + 1], d[i + 2]];
      };
      const bg = at(x0 + 1, y0 + 1);
      const ink = (x, y) => {
        const p = at(x, y);
        return (
          Math.abs(p[0] - bg[0]) +
            Math.abs(p[1] - bg[1]) +
            Math.abs(p[2] - bg[2]) >
          90
        );
      };
      const cols = [];
      for (let x = x0; x < x1; x++) {
        let any = false;
        for (let y = y0; y < y1 && !any; y++) any = ink(x, y);
        cols.push(any);
      }
      // Runs of inked columns; a gap of 4 CSS px separates text and chevron.
      const runs = [];
      let gap = 0;
      cols.forEach((on, i) => {
        if (on) {
          gap = 0;
          if (runs.length && runs.at(-1).open) runs.at(-1).end = i;
          else runs.push({ start: i, end: i, open: true });
        } else if (runs.length && runs.at(-1).open && ++gap >= 4 * s)
          runs.at(-1).open = false;
      });
      const rows = (r) => {
        let top = Infinity,
          bottom = -1;
        for (let x = x0 + r.start; x <= x0 + r.end; x++)
          for (let y = y0; y < y1; y++)
            if (ink(x, y)) {
              top = Math.min(top, y);
              bottom = Math.max(bottom, y);
            }
        return { top: top / s, bottom: (bottom + 1) / s };
      };
      if (runs.length === 0) return null;
      const chev = runs.length > 1 ? runs.at(-1) : null;
      const text = runs.length > 1 ? runs.slice(0, -1) : runs;
      const t = rows({ start: text[0].start, end: text.at(-1).end });
      const ch = chev && rows(chev);
      return {
        text: t,
        textLeft: (x0 + text[0].start) / s,
        chevron: ch && {
          ...ch,
          left: (x0 + chev.start) / s,
          right: (x0 + chev.end + 1) / s,
        },
      };
    },
    [png.toString("base64"), box],
  );
}

async function measure(where, onlyNew = false) {
  const handles = await page.$$("select");
  const rows = [];
  for (const h of handles) {
    const info = await h.evaluate((el, onlyNew) => {
      if (onlyNew && el.dataset.measureSeen) return null;
      el.dataset.measureSeen = "1";
      const r = el.getBoundingClientRect();
      if (!r.width || !r.height || getComputedStyle(el).visibility === "hidden")
        return null;
      if (el.multiple || el.size > 1) return null;
      const cs = getComputedStyle(el);
      const px = (v) => parseFloat(v) || 0;
      const label =
        el.getAttribute("aria-label") ||
        el.labels?.[0]?.textContent?.trim() ||
        el.name ||
        el.id ||
        "";
      // Buttons and inputs sharing the select's row.
      const row = el.closest("label")?.parentElement ?? el.parentElement;
      const peers = [
        ...row.querySelectorAll(
          ":scope > button, :scope > input:not([type=checkbox]):not([type=radio]), :scope > * > button, :scope > * > input:not([type=checkbox]):not([type=radio])",
        ),
      ]
        .filter((p) => p !== el && p.getBoundingClientRect().height > 0)
        .filter(
          (p) => Math.abs(p.getBoundingClientRect().top - r.top) < r.height,
        )
        .map((p) => Math.round(p.getBoundingClientRect().height * 10) / 10);
      // The inline label's text, when the select sits in a label row.
      let labelMid = null;
      const lab = el.closest("label");
      if (lab) {
        const t = [...lab.childNodes].find(
          (n) => n.nodeType === 3 && n.textContent.trim(),
        );
        const span = t ? null : lab.querySelector(":scope > span");
        const range = document.createRange();
        if (t) range.selectNodeContents(t);
        else if (span) range.selectNodeContents(span);
        const lr = t || span ? range.getBoundingClientRect() : null;
        if (lr && lr.height && Math.abs(lr.top - r.top) < r.height)
          labelMid = lr.top + lr.height / 2 - (r.top + r.height / 2);
      }
      el.dataset.measureWas = el.value;
      const o = document.createElement("option");
      o.textContent = "HHHH";
      o.value = "__measure__";
      o.dataset.measure = "1";
      el.prepend(o);
      el.value = "__measure__";
      return {
        label: label.replace(/\s+/g, " ").slice(0, 40),
        className: el.className,
        parent: el.parentElement.className,
        width: r.width,
        height: r.height,
        fontSize: px(cs.fontSize),
        lineHeight: cs.lineHeight,
        padding: `${cs.paddingTop} ${cs.paddingRight} ${cs.paddingBottom} ${cs.paddingLeft}`,
        appearance: cs.appearance,
        disabled: el.disabled,
        box: {
          width: r.width,
          bl: px(cs.borderLeftWidth),
          br: px(cs.borderRightWidth),
          bt: px(cs.borderTopWidth),
          bb: px(cs.borderBottomWidth),
          radius: Math.min(px(cs.borderTopRightRadius), r.height / 2 - 9),
        },
        peers,
        labelMid,
      };
    }, onlyNew);
    if (!info) continue;
    await h.evaluate((el) => el.blur());
    const ink = await inkOf(h, info.box).catch(() => null);
    await h.evaluate((el) => {
      el.querySelector("option[data-measure]")?.remove();
      el.value = el.dataset.measureWas;
      delete el.dataset.measureWas;
    });
    const mid = info.height / 2;
    const r1 = (v) => (v == null ? null : Math.round(v * 10) / 10);
    rows.push({
      where,
      label: info.label,
      className: info.className,
      parent: info.parent,
      height: r1(info.height),
      fontSize: info.fontSize,
      lineHeight: info.lineHeight,
      padding: info.padding,
      appearance: info.appearance,
      disabled: info.disabled,
      peers: info.peers,
      // Positive: below the centre line.
      textOffset: ink ? r1((ink.text.top + ink.text.bottom) / 2 - mid) : null,
      chevronOffset: ink?.chevron
        ? r1((ink.chevron.top + ink.chevron.bottom) / 2 - mid)
        : null,
      chevronRight: ink?.chevron ? r1(info.width - ink.chevron.right) : null,
      textLeft: ink ? r1(ink.textLeft) : null,
      labelOffset: r1(info.labelMid),
    });
  }
  // Button dropdowns (workspace switcher, dashboard pickers): the trailing
  // chevron icon against the button's box.
  const triggers = await page.$$eval(
    "button:has(> svg.lucide-chevron-down:last-child)",
    (els) =>
      els
        .map((el) => {
          const r = el.getBoundingClientRect();
          if (!r.width || !r.height) return null;
          const svg = el.querySelector(":scope > svg:last-child");
          const s = svg.getBoundingClientRect();
          const text = el.querySelector(":scope > span");
          const t = text?.getBoundingClientRect();
          const mid = r.top + r.height / 2;
          const r1 = (v) => Math.round(v * 10) / 10;
          return {
            label: (el.getAttribute("aria-label") || el.textContent.trim())
              .replace(/\s+/g, " ")
              .slice(0, 40),
            className: el.className,
            parent: el.parentElement.className,
            height: r1(r.height),
            chevronOffset: r1(s.top + s.height / 2 - mid),
            chevronRight: r1(r.right - s.right),
            textOffset: t ? r1(t.top + t.height / 2 - mid) : null,
          };
        })
        .filter(Boolean),
  );
  for (const t of onlyNew ? [] : triggers)
    rows.push({ where, kind: "button", ...t, textLeft: null });
  return rows;
}

const pageHash = (p) => "#" + encodeURIComponent(p);
const steps = {
  // The sort control shows in a category's list.
  Marketplace: async function category() {
    await page
      .locator("main")
      .getByText("Storage", { exact: true })
      .first()
      .click({ timeout: 3000 });
  },
};
const results = [];
for (const theme of themes) {
  await page.evaluate((theme) => {
    localStorage.setItem("wmi-measure-theme", theme);
  }, theme);
  for (const p of pages) {
    await page.goto(base + "/" + pageHash(p));
    await page.evaluate((theme) => {
      document.documentElement.dataset.theme = theme.replace("contrast-", "");
      document.documentElement.dataset.contrast = theme.startsWith("contrast")
        ? "more"
        : "standard";
    }, theme);
    // Not networkidle: pages that poll never go idle.
    await page.waitForSelector("main h1", { timeout: 10000 }).catch(() => {});
    await page.waitForTimeout(800);
    for (const r of await measure(p)) results.push({ theme, ...r });
    // Pages whose selects sit one step in.
    const step = steps[p];
    if (step) {
      await step().catch(() => {});
      await page.waitForTimeout(600);
      for (const r of await measure(`${p} › ${step.name}`, true))
        results.push({ theme, ...r });
    }
    // One dialog per page: the first New/Add/Create button, if any.
    const opener = page
      .locator("main button:visible")
      .filter({ hasText: /^(New|Add|Create|Connect|Import)\b/ })
      .first();
    if (await opener.count()) {
      const label = (await opener.textContent()).trim();
      await opener.click({ timeout: 3000 }).catch(() => {});
      await page.waitForTimeout(500);
      for (const r of await measure(`${p} › ${label}`, true))
        results.push({ theme, ...r });
      await page.keyboard.press("Escape");
    }
    console.log(`${theme} ${p}: ${results.length} so far`);
    writeFileSync(out, JSON.stringify(results, null, 2));
  }
}
await browser.close();
writeFileSync(out, JSON.stringify(results, null, 2));
console.log(`${results.length} selects measured on ${pages.length} pages.`);
