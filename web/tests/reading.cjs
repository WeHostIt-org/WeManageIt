const { chromium, expect } = require("../node_modules/@playwright/test");
const http = require("http"),
  fs = require("fs"),
  path = require("path");
// Run from the repository root after building web. APIs use illustrative fixtures.
fs.mkdirSync(".cache", { recursive: true });
const root = path.resolve("web/dist");
const server = http.createServer((q, r) => {
  const file = path.join(
    root,
    q.url === "/" ? "index.html" : q.url.split("?")[0],
  );
  try {
    r.setHeader(
      "Content-Type",
      file.endsWith(".js")
        ? "text/javascript"
        : file.endsWith(".css")
          ? "text/css"
          : "text/html",
    );
    r.end(fs.readFileSync(file));
  } catch {
    r.statusCode = 404;
    r.end();
  }
});
(async () => {
  await new Promise((r) => server.listen(4193, "127.0.0.1", r));
  const browser = await chromium.launch({ headless: true, channel: "msedge" });
  try {
    const page = await browser.newPage({
      viewport: { width: 1600, height: 1050 },
      reducedMotion: "reduce",
    });
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    const env = [
      {
        id: "one",
        name: "Production",
        endpoint: "unix:///var/run/docker.sock",
        tags: ["production"],
        kind: "docker",
        hasTLS: false,
      },
    ];
    await page.route("**/api/**", (route) => {
      const p = new URL(route.request().url()).pathname.slice(4);
      if (
        ![
          "/auth/status",
          "/me",
          "/settings",
          "/environments",
          "/summary",
        ].includes(p) &&
        !p.endsWith("/health")
      )
        return route.fulfill({
          status: 503,
          json: { error: "Fixture unavailable" },
        });
      const data =
        p === "/auth/status"
          ? { setupRequired: false }
          : p === "/me"
            ? { id: "1", username: "admin", role: "admin" }
            : p === "/settings"
              ? {
                  instanceName: "WeManageIt",
                  refreshSeconds: 60,
                  allowContainerRemoval: false,
                }
              : p === "/environments"
                ? env
                : p.endsWith("/health")
                  ? {
                      name: "prod-01",
                      version: "27",
                      os: "Linux",
                      cpus: 8,
                      memory: 16000000000,
                      containers: 18,
                      running: 16,
                    }
                  : p === "/summary"
                    ? {
                        environments: { total: 1, docker: 1, kubernetes: 0 },
                        servers: {
                          total: 1,
                          online: 1,
                          offline: 0,
                          asleep: 0,
                          revoked: 0,
                        },
                        alerts: { open: 2, critical: 1 },
                        imageUpdates: { images: 0, containers: 0 },
                      }
                    : [];
      return route.fulfill({ json: data });
    });

    await page.goto("http://127.0.0.1:4193");
    const open = async () => {
      await page.getByLabel("Account: admin", { exact: true }).click();
      await page
        .getByRole("button", { name: "Accessibility", exact: true })
        .click();
    };
    await open();
    await expect(
      page.getByRole("heading", { name: "Appearance & reading" }),
    ).toBeVisible();
    await page.getByLabel("Larger", { exact: true }).check();
    await expect(page.locator("html")).toHaveCSS("font-size", "18px");
    await page.getByRole("slider").focus();
    await page.keyboard.press("End");
    await expect(page.locator("html")).toHaveCSS("font-size", "28px");
    await page.getByLabel("Extra reading space", { exact: true }).check();
    await page.getByLabel("High", { exact: true }).check();
    await page.screenshot({
      path: ".cache/reading-large-desktop.png",
      fullPage: true,
    });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.screenshot({
      path: ".cache/reading-large-mobile.png",
      fullPage: true,
    });
    if (
      await page.evaluate(
        () => document.documentElement.scrollWidth > innerWidth,
      )
    )
      throw Error("Large mobile overflow");
    await page.reload();
    await expect(page.locator("html")).toHaveCSS("font-size", "28px");
    await expect(page.locator("html")).toHaveAttribute("data-contrast", "more");
    await page.setViewportSize({ width: 1600, height: 1050 });
    await open();
    await page
      .getByRole("button", { name: "Reset Appearance & Reading" })
      .click();
    await expect(page.locator("html")).toHaveCSS("font-size", "16px");
    await page.screenshot({
      path: ".cache/reading-desktop.png",
      fullPage: true,
    });
    await page
      .getByRole("group", { name: /^Motion/ })
      .getByLabel("Minimal", { exact: true })
      .check();
    await expect(page.locator("html")).toHaveAttribute(
      "data-reduce-motion",
      "true",
    );
    await page.getByLabel("Underline text links", { exact: true }).uncheck();
    await expect(page.locator("html")).toHaveAttribute(
      "data-underline-links",
      "false",
    );
    await page.getByLabel("Light", { exact: true }).check();
    await page.screenshot({ path: ".cache/reading-light.png", fullPage: true });
    await page.setViewportSize({ width: 800, height: 525 });
    if (
      await page.evaluate(
        () => document.documentElement.scrollWidth > innerWidth,
      )
    )
      throw Error("Zoom reflow overflow");
    if (errors.length) throw Error(errors.join("\n"));
    console.log(
      "PASS presets, keyboard slider, persistence, contrast, reset, max-size mobile, zoom reflow",
    );
  } finally {
    await browser.close();
    server.close();
  }
})().catch((e) => {
  console.error(e);
  server.close();
  process.exitCode = 1;
});
