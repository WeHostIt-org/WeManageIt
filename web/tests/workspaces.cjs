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
      if (p === "/backups")
        return route.fulfill({
          json: {
            settings: { retention: 14, version: 1 },
            directory: "/backups",
            snapshots: [],
            schedules: [],
          },
        });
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
    const switcher = page.getByRole("button", { name: /Workspace area:/ });
    const choose = async (name) => {
      await switcher.click();
      await page
        .getByRole("navigation", { name: "Workspace areas" })
        .getByRole("button", { name: new RegExp("^" + name) })
        .click();
    };
    await switcher.click();
    await expect(
      page
        .getByRole("navigation", { name: "Workspace areas" })
        .getByRole("button"),
    ).toHaveCount(7);
    await page.screenshot({ path: ".cache/workspaces-desktop.png" });
    await page.keyboard.press("Escape");
    await expect(switcher).toBeFocused();
    await choose("Infrastructure");
    await expect(
      page
        .getByRole("navigation", { name: "Main navigation" })
        .getByRole("button", { name: "Containers", exact: true }),
    ).toBeVisible();
    await page
      .getByRole("navigation", { name: "Main navigation" })
      .getByRole("button", { name: "Volumes", exact: true })
      .click();
    await choose("Automation");
    await expect(
      page
        .getByRole("navigation", { name: "Main navigation" })
        .getByRole("button", { name: "Schedules", exact: true }),
    ).toBeVisible();
    await choose("Infrastructure");
    await expect(page).toHaveURL(/#Volumes$/);
    await choose("Backup & recovery");
    await expect(
      page.getByRole("heading", { name: "Backup operations", exact: true }),
    ).toBeVisible();
    await choose("Security & access");
    await expect(switcher).toHaveAttribute(
      "aria-label",
      "Workspace area: Security & access",
    );
    await choose("Integrations");
    await expect(
      page
        .getByRole("navigation", { name: "Main navigation" })
        .getByRole("button", { name: "Registries", exact: true }),
    ).toBeVisible();
    await page.goto("http://127.0.0.1:4193/#Volumes");
    await expect(switcher).toHaveAttribute(
      "aria-label",
      "Workspace area: Infrastructure",
    );
    await choose("Overview");
    await page.goBack();
    await expect(switcher).toHaveAttribute(
      "aria-label",
      "Workspace area: Infrastructure",
    );
    await page.reload();
    await expect(switcher).toHaveAttribute(
      "aria-label",
      "Workspace area: Infrastructure",
    );
    // The header box opens the command palette.
    await page
      .getByRole("banner")
      .getByRole("button", { name: /^Search( Or Jump To|…)/ })
      .click();
    await page
      .getByRole("combobox", { name: "Search the workspace" })
      .fill("Backups");
    await page.getByRole("option", { name: "Backups", exact: true }).click();
    await expect(switcher).toHaveAttribute(
      "aria-label",
      "Workspace area: Backup & recovery",
    );
    await choose("Infrastructure");
    await page.setViewportSize({ width: 390, height: 844 });
    await switcher.click();
    await page.screenshot({
      path: ".cache/workspaces-mobile.png",
      fullPage: true,
    });
    if (
      await page.evaluate(
        () => document.documentElement.scrollWidth > innerWidth,
      )
    )
      throw Error("Mobile overflow");
    await page.keyboard.press("Escape");
    await page
      .getByRole("button", { name: "Open navigation", exact: true })
      .click();
    await expect(
      page.getByRole("navigation", { name: "Main navigation" }),
    ).toBeVisible();
    await page
      .getByRole("button", { name: "Close navigation", exact: true })
      .click();
    await page.route("**/api/me", (r) =>
      r.fulfill({ json: { id: "2", username: "viewer", role: "viewer" } }),
    );
    await page.goto("http://127.0.0.1:4193/#Backups");
    await page.reload();
    await expect(switcher).toHaveAttribute(
      "aria-label",
      "Workspace area: Overview",
    );
    await switcher.click();
    await expect(
      page
        .getByRole("navigation", { name: "Workspace areas" })
        .getByRole("button", { name: /^Automation/ }),
    ).toBeDisabled();
    await expect(
      page
        .getByRole("navigation", { name: "Workspace areas" })
        .getByRole("button", { name: /^Backup/ }),
    ).toBeDisabled();
    if (errors.length) throw Error(errors.join("\n"));
    console.log(
      "PASS seven areas, contextual navigation, remembered pages, deep links, back/reload, keyboard dismissal, mobile drawer, viewer restrictions",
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
