const { chromium, expect } = require("../node_modules/@playwright/test");
const http = require("http"),
  fs = require("fs"),
  path = require("path");
// Environments page layout: stacked blocks (environment cards, the empty
// state and the Sidero Omni panel) keep the page gap (--gap) between them at
// desktop and mobile widths, in both themes, with and without Omni clusters.
// Run from the repository root after building web. APIs use illustrative
// fixtures. WMI_DIST serves another build; ENVIRONMENTS_OUT keeps screenshots.
const root = path.resolve(process.env.WMI_DIST || "web/dist");
const out = path.resolve(process.env.ENVIRONMENTS_OUT || ".cache");
fs.mkdirSync(out, { recursive: true });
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
const environments = [
  {
    id: "one",
    name: "Production",
    endpoint: "unix:///var/run/docker.sock",
    tags: ["production"],
    kind: "docker",
    hasTLS: false,
  },
  {
    id: "two",
    name: "Staging",
    endpoint: "tcp://10.0.4.12:2376",
    tags: ["staging"],
    kind: "docker",
    hasTLS: true,
  },
];
const omni = (clusters) => ({
  connected: clusters !== null,
  endpoint: clusters === null ? "" : "https://acme.omni.siderolabs.io",
  machineClasses: ["workers"],
  clusters: clusters || [],
});
const cluster = (id, name, state) => ({
  id,
  name,
  state,
  message: state === "provisioning" ? "Waiting for 2 machines" : "",
  environmentId: null,
  createdAt: "2026-10-01T09:00:00Z",
  checkedAt: null,
});
const fixtures = [
  {
    name: "omni-clusters",
    environments,
    omni: omni([
      cluster("c1", "edge-talos", "ready"),
      cluster("c2", "lab-talos", "provisioning"),
    ]),
  },
  { name: "omni-empty", environments, omni: omni([]) },
  { name: "first-run", environments: [], omni: omni(null) },
  { name: "viewer", environments, omni: omni([]), role: "viewer" },
];
const viewports = [
  { name: "desktop", width: 1440, height: 1000 },
  { name: "mobile", width: 390, height: 844 },
];
(async () => {
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  const base = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({ headless: true, channel: "msedge" });
  const failures = [];
  try {
    for (const f of fixtures)
      for (const v of viewports)
        for (const theme of ["light", "dark"]) {
          const label = `${f.name}-${v.name}-${theme}`;
          const page = await browser.newPage({
            viewport: { width: v.width, height: v.height },
            reducedMotion: "reduce",
          });
          const errors = [];
          page.on("pageerror", (e) => errors.push(e.message));
          await page.addInitScript((t) => {
            localStorage.setItem(
              "wmi.appearance",
              JSON.stringify({ theme: t, reduceMotion: true }),
            );
          }, theme);
          await page.route("**/api/**", (route) => {
            const p = new URL(route.request().url()).pathname.slice(4);
            const data =
              p === "/auth/status"
                ? { setupRequired: false }
                : p === "/me"
                  ? { id: "1", username: "admin", role: f.role || "admin" }
                  : p === "/settings"
                    ? {
                        instanceName: "WeManageIt",
                        refreshSeconds: 60,
                        allowContainerRemoval: false,
                      }
                    : p === "/environments"
                      ? f.environments
                      : p === "/kubernetes/omni"
                        ? f.omni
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
                          : undefined;
            return data === undefined
              ? route.fulfill({
                  status: 503,
                  json: { error: "Fixture unavailable" },
                })
              : route.fulfill({ json: data });
          });
          await page.goto(base + "/#Environments");
          const layer = page.locator(".page-layer:not([hidden])");
          await expect(
            layer.getByRole("heading", { name: "Environments", level: 1 }),
          ).toBeVisible();
          if (f.environments.length)
            await expect(layer.locator(".environment-card")).toHaveCount(
              f.environments.length,
            );
          if (f.role !== "viewer")
            await expect(
              layer.getByRole("heading", {
                name: "Talos clusters from Sidero Omni",
              }),
            ).toBeVisible();
          if (f.omni.clusters.length)
            await expect(
              layer.getByRole("row", { name: /edge-talos/ }),
            ).toBeVisible();
          // Every block after the page title keeps exactly the page gap.
          const layout = await layer.evaluate((el) => {
            const gap = parseFloat(
              getComputedStyle(document.documentElement).getPropertyValue(
                "--gap",
              ),
            );
            const px =
              gap *
              parseFloat(getComputedStyle(document.documentElement).fontSize);
            const blocks = [...el.children].filter(
              (c) =>
                !c.matches(".section-title, dialog, .modal-backdrop") &&
                c.getBoundingClientRect().height > 0,
            );
            const pairs = [];
            for (let i = 1; i < blocks.length; i++)
              pairs.push({
                between: `${blocks[i - 1].className} → ${blocks[i].className}`,
                space:
                  blocks[i].getBoundingClientRect().top -
                  blocks[i - 1].getBoundingClientRect().bottom,
              });
            return {
              gap: px,
              pairs,
              empty: [...el.children].filter(
                (c) =>
                  // An empty status line takes no gap: it waits to announce.
                  !c.matches("dialog, [role=status]") &&
                  c.getBoundingClientRect().height === 0 &&
                  getComputedStyle(c).display !== "none",
              ).length,
              overflow:
                document.documentElement.scrollWidth >
                document.documentElement.clientWidth,
            };
          });
          for (const p of layout.pairs)
            if (Math.abs(p.space - layout.gap) > 1)
              failures.push(
                `${label}: ${p.between} is ${p.space}px apart, expected ${layout.gap}px`,
              );
          if (layout.empty)
            failures.push(
              `${label}: ${layout.empty} empty block(s) in the page`,
            );
          if (layout.overflow) failures.push(`${label}: horizontal overflow`);
          if (errors.length) failures.push(`${label}: ${errors.join("; ")}`);
          await page.screenshot({
            path: path.join(out, `environments-${label}.png`),
            fullPage: true,
          });
          await page.close();
        }
    if (failures.length) throw Error(failures.join("\n"));
    console.log(
      "PASS environments page gap between cards, empty state and Omni panel; desktop and mobile, light and dark, with and without Omni clusters, viewer",
    );
  } finally {
    await browser.close();
    server.close();
  }
})().catch((e) => {
  console.error(e.message || e);
  process.exit(1);
});
