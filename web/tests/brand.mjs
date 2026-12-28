// The product's official logo in the built app, with Core's API mocked: the
// header shows it 32 px high in the theme's colours and the icon alone where
// it is narrow, the classic sidebar and the sign-in story keep the logo for
// dark backgrounds in every theme, sign-in and the loading page show it 64 px
// high, as do maintenance and upgrades, a standalone app has its own, a tenant's logo keeps its place, it is
// read once, it takes its room before it loads, and nothing scrolls sideways.
//
//   node tests/brand.mjs [dist]
//
// WMI_TEST_SHOTS, when set, is a folder for screenshots, light and dark.
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};
const editions = {
  status: ["WeMonitorIt", ["status", "notify", "agents"]],
  observe: ["WeObserveIt", ["observe", "dashboards", "agents"]],
  vulnerabilities: ["WeSecureIt", ["vulnerabilities", "approvals", "agents"]],
  backup: ["WeRecoverIt", ["backups", "recovery", "agents"]],
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const errors = [];
async function open({
  at = "",
  width = 1440,
  scheme = "light",
  signedIn = true,
  switcher = "new",
  collapsed = false,
  edition,
  holdLogos = false,
  holdStatus = false,
  maintenance = false,
  forcedColors = "none",
  answers: more = {},
} = {}) {
  const context = await browser.newContext({
    viewport: { width, height: 900 },
    reducedMotion: "reduce",
    colorScheme: scheme,
    forcedColors,
  });
  const [product, modules] = editions[edition] ?? ["WeManageIt"];
  const answers = {
    ...(signedIn
      ? { "/me": { id: "u-1", username: "ada", role: "admin" } }
      : {}),
    "/auth/status": {
      setupRequired: false,
      providers: [],
      ...(edition ? { edition, product, family: "WeManageIt", modules } : {}),
    },
    "/settings": { instanceName: "Example", refreshSeconds: 600 },
    "/environments": [],
    "/me/sections": {
      hidden: [],
      sidebarCollapsed: collapsed,
      locks: {},
      switcher,
    },
    ...more,
  };
  await context.route("http://wmi.test/**", async (route) => {
    const url = new URL(route.request().url());
    if (!url.pathname.startsWith("/api/")) {
      let file = path.join(
        dist,
        /\.\w+$/.test(url.pathname) ? url.pathname : "index.html",
      );
      // As Core does (internal/server/icons.go): an edition's own files under
      // the same addresses, and its name in the page's head.
      if (url.pathname.startsWith("/icons/")) {
        if (holdLogos && url.pathname.includes("logo-")) return;
        if (edition)
          file = path.join(dist, "icons", edition, url.pathname.slice(7));
      }
      if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
      const html = path.extname(file) === ".html";
      return route.fulfill({
        body: html
          ? fs
              .readFileSync(file, "utf8")
              .replace(
                '-app-title" content="WeManageIt"',
                `-app-title" content="${product}"`,
              )
          : fs.readFileSync(file),
        contentType: types[path.extname(file)] || "application/octet-stream",
      });
    }
    const p = url.pathname.slice(4);
    if (p === "/events") return route.abort();
    if (p === "/auth/status" && holdStatus) return;
    if (p === "/auth/status" && maintenance)
      return route.fulfill({
        status: 503,
        headers: { "X-WMI-Maintenance": "1" },
        json: { error: "Updating" },
      });
    if (p === "/tenant/branding/logo")
      return route.fulfill({
        contentType: "image/svg+xml",
        body: '<svg xmlns="http://www.w3.org/2000/svg" width="120" height="30"><rect width="120" height="30" fill="#7a4"/></svg>',
      });
    if (p in answers) return route.fulfill({ json: answers[p] });
    return route.fulfill({
      status: p === "/me" ? 401 : 404,
      json: { error: "Not found" },
    });
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(`${at}: ${e.message}`));
  await page.goto("http://wmi.test/" + at);
  return page;
}
const shoot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(400);
  await page.screenshot({ path: path.join(shots, name + ".png") });
};
/** What the logo of a place shows: its visible pictures and their sizes. */
async function shown(page, place) {
  await page.locator(`${place} .brand`).first().waitFor({ state: "attached" });
  await page.waitForFunction(
    (p) =>
      [...document.querySelectorAll(p + " .brand img")].some(
        (i) => i.getClientRects().length,
      ),
    place,
  );
  return page.evaluate((p) => {
    const brand = document.querySelector(p + " .brand");
    return [...brand.querySelectorAll("img")]
      .filter((i) => i.getClientRects().length)
      .map((i) => {
        const r = i.getBoundingClientRect();
        return {
          file: new URL(i.src).pathname.split("/").pop(),
          width: Math.round(r.width),
          height: Math.round(r.height),
          inside: r.left >= 0 && r.right <= innerWidth,
          alt: i.alt,
          name: brand.getAttribute("aria-label"),
        };
      });
  }, place);
}
const one = async (page, place, want) => {
  const all = await shown(page, place);
  assert.equal(all.length, 1, `${place}: ${JSON.stringify(all)}`);
  for (const [k, v] of Object.entries({ inside: true, ...want }))
    assert.equal(all[0][k], v, `${place} ${k}: ${JSON.stringify(all[0])}`);
  return all[0];
};
const sideways = async (page) =>
  assert.ok(
    (await page.evaluate(
      () => document.documentElement.scrollWidth - innerWidth,
    )) <= 0,
    "scrolls sideways",
  );
async function check(name, run) {
  await run();
  console.log("ok  " + name);
}

try {
  for (const scheme of ["light", "dark"]) {
    await check(`the header shows the logo at 32 px (${scheme})`, async () => {
      const page = await open({ scheme });
      await one(page, ".head-brand", {
        file: `logo-${scheme}.svg`,
        width: 156,
        height: 32,
        alt: "",
        name: "WeManageIt home",
      });
      // One link, read once.
      assert.equal(
        await page.getByRole("link", { name: "WeManageIt home" }).count(),
        1,
      );
      assert.equal(
        await page.getByRole("img", { name: "WeManageIt" }).count(),
        0,
      );
      await sideways(page);
      await shoot(page, "header-" + scheme);
      for (const width of [1200, 390, 320]) {
        await page.setViewportSize({ width, height: 900 });
        await one(page, ".head-brand", {
          file: "icon.svg",
          width: 32,
          height: 32,
        });
        const box = await page.locator(".head-brand .brand").boundingBox();
        // The smallest phones give the room beside the mark to the search.
        assert.ok(
          box.width >= (width > 320 ? 44 : 32) && box.height >= 44,
          JSON.stringify(box),
        );
        await sideways(page);
        await shoot(page, `header-${width}-${scheme}`);
      }
      await page.context().close();
    });

    await check(
      `the classic sidebar follows the theme (${scheme})`,
      async () => {
        const page = await open({ scheme, switcher: "classic" });
        const logo = await one(page, ".sidebar", {
          file: `logo-${scheme}.svg`,
        });
        assert.ok(logo.height >= 42 && logo.height <= 43, JSON.stringify(logo));
        await shoot(page, "sidebar-" + scheme);
        await page.context().close();
        const small = await open({
          scheme,
          switcher: "classic",
          collapsed: true,
        });
        await one(small, ".sidebar", {
          file: "icon.svg",
          width: 32,
          height: 32,
          name: "WeManageIt home",
        });
        await shoot(small, "sidebar-collapsed-" + scheme);
        // The phone's drawer: the close button stays clear of the logo.
        await small.setViewportSize({ width: 390, height: 900 });
        await small
          .getByRole("button", { name: "Open navigation" })
          .first()
          .click();
        await small.waitForTimeout(300);
        await one(small, ".sidebar", { file: `logo-${scheme}.svg` });
        const [logoBox, close] = [
          await small.locator(".sidebar .brand-logo:visible").boundingBox(),
          await small.locator(".sidebar .mobile-close").boundingBox(),
        ];
        assert.ok(
          logoBox.x + logoBox.width <= close.x ||
            logoBox.y >= close.y + close.height,
          JSON.stringify([logoBox, close]),
        );
        await shoot(small, "drawer-390-" + scheme);
        await small.context().close();
      },
    );

    await check(`sign-in shows it at 64 px (${scheme})`, async () => {
      const page = await open({ scheme, signedIn: false });
      await one(page, ".auth-story", {
        file: "logo-dark.svg",
        width: 312,
        height: 64,
        alt: "WeManageIt",
      });
      await sideways(page);
      await shoot(page, "sign-in-" + scheme);
      await page.setViewportSize({ width: 390, height: 900 });
      await one(page, ".auth-mobile-brand", {
        file: `logo-${scheme}.svg`,
        width: 312,
        height: 64,
      });
      await sideways(page);
      await shoot(page, "sign-in-390-" + scheme);
      await page.setViewportSize({ width: 320, height: 900 });
      const logo = await one(page, ".auth-mobile-brand", {});
      assert.ok(Math.abs(logo.width / logo.height - 312 / 64) < 0.1);
      await sideways(page);
      await page.context().close();
    });

    await check(`the loading page shows it at 64 px (${scheme})`, async () => {
      const page = await open({ scheme, holdStatus: true, holdLogos: true });
      // Its room is kept before the file arrives.
      await one(page, ".boot", {
        file: `logo-${scheme}.svg`,
        width: 312,
        height: 64,
      });
      await page.context().close();
      const shot = await open({ scheme, holdStatus: true });
      await one(shot, ".boot", { height: 64 });
      await shoot(shot, "loading-" + scheme);
      await shot.context().close();
    });
  }

  for (const [edition, [product]] of Object.entries(editions))
    await check(`${product} has its own logo`, async () => {
      const width = product.length > 10 ? 336 : 312;
      const page = await open({ edition, signedIn: false });
      await one(page, ".auth-story", { width, height: 64, alt: product });
      assert.equal(
        await page
          .locator(".auth-story .brand-logo")
          .evaluate((i) => i.naturalWidth),
        width,
      );
      await page.locator(".auth-story .brand-family").waitFor();
      await shoot(page, "edition-" + edition + "-sign-in");
      await page.context().close();
      const shell = await open({ edition, scheme: "dark" });
      await one(shell, ".head-brand", {
        file: "logo-dark.svg",
        width: width / 2,
        height: 32,
        name: product + " home",
      });
      // The family line does not make the header taller.
      const row = await shell.locator(".head-row").boundingBox();
      assert.ok(row.height <= 61, JSON.stringify(row));
      await sideways(shell);
      await shoot(shell, "edition-" + edition + "-header");
      await shell.context().close();
    });

  await check("a page opened by its link names the app", async () => {
    const page = await open({
      at: "approve/a1?token=t",
      edition: "vulnerabilities",
    });
    await one(page, ".approval-page", {
      file: "logo-light.svg",
      width: 156,
      height: 32,
      alt: "WeSecureIt",
    });
    await page.setViewportSize({ width: 390, height: 900 });
    await one(page, ".approval-page", { width: 156 });
    await sideways(page);
    await shoot(page, "approval-390");
    await page.context().close();
  });

  for (const scheme of ["light", "dark"])
    await check(
      `maintenance and upgrade pages at 64 px (${scheme})`,
      async () => {
        for (const [name, options] of [
          [
            "maintenance",
            {
              maintenance: true,
              answers: {
                "/maintenance": { active: true, outcome: "running", steps: [] },
              },
            },
          ],
          ["upgrade", { at: "#/upgrade/00000000-0000-4000-8000-000000000001" }],
        ]) {
          const page = await open({ scheme, ...options });
          await one(page, ".upgrade-card", {
            file: `logo-${scheme}.svg`,
            width: 312,
            height: 64,
            alt: "WeManageIt",
          });
          await shoot(page, name + "-" + scheme);
          await page.setViewportSize({ width: 390, height: 900 });
          const small = await one(page, ".upgrade-card", {});
          assert.ok(Math.abs(small.width / small.height - 312 / 64) < 0.1);
          await sideways(page);
          await page.context().close();
        }
      },
    );

  await check("a tenant's logo keeps its place", async () => {
    const tenant = {
      id: 2,
      slug: "north",
      name: "North",
      status: "active",
      role: "viewer",
    };
    for (const logo of [true, false]) {
      const page = await open({
        answers: {
          "/tenancy/me": {
            current: tenant,
            choosing: false,
            staff: false,
            tenants: [tenant],
            enabled: true,
          },
          "/tenant": {
            tenant,
            members: 1,
            statusReason: "",
            policy: {},
            sections: ["tenant/overview"],
            brand: {
              accentLight: "",
              accentDark: "",
              signInText: "",
              logo,
              icon: false,
              version: 1,
            },
          },
        },
      });
      const own = page.getByRole("img", { name: "North logo" });
      if (logo) await own.waitFor();
      await one(page, ".tenancy-marks", { width: 156, height: 32 });
      await shoot(page, logo ? "tenant-logo" : "tenant-no-logo");
      await page.setViewportSize({ width: 390, height: 900 });
      if (logo) {
        // On a phone the tenant's own logo is the one that stays.
        await own.waitFor();
        assert.ok(!(await page.locator(".tenancy-marks .brand").isVisible()));
      } else await one(page, ".tenancy-marks", { file: "icon.svg", width: 32 });
      await sideways(page);
      await page.context().close();
    }
  });

  await check("the system's own colours keep it readable", async () => {
    for (const [scheme, background] of [
      ["light", "rgb(255, 255, 255)"],
      ["dark", "rgb(21, 25, 29)"],
    ]) {
      const page = await open({
        scheme,
        signedIn: false,
        forcedColors: "active",
      });
      const behind = (place) =>
        page
          .locator(place + " .brand-logo:visible")
          .evaluate((i) => getComputedStyle(i).backgroundColor);
      await one(page, ".auth-story", { file: "logo-dark.svg" });
      assert.equal(await behind(".auth-story"), "rgb(21, 25, 29)");
      await shoot(page, "forced-colors-" + scheme);
      await page.setViewportSize({ width: 390, height: 900 });
      await one(page, ".auth-mobile-brand", { file: `logo-${scheme}.svg` });
      assert.equal(await behind(".auth-mobile-brand"), background);
      await page.context().close();
    }
  });

  assert.deepEqual(errors, []);
  console.log("The logo works everywhere it stands.");
} finally {
  await browser.close();
}
