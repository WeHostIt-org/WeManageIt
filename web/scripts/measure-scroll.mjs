// Measures horizontal scrolling on every page against a running Core: each
// element that scrolls sideways (scrollWidth past clientWidth in a box that
// scrolls) and whether the page itself scrolls, at several widths. Pages
// with tabs are measured on each tab too.
//
//   WMI_BASE_URL=http://127.0.0.1:8080 WMI_SETUP_TOKEN=… \
//     node scripts/measure-scroll.mjs report.json
//
// With a setup token it creates the first administrator; with
// WMI_USERNAME/WMI_PASSWORD it signs in instead. WMI_SEED=1 with
// WMI_FIXTURE_CERT and WMI_FIXTURE_KEY (a certificate for 127.0.0.1) also
// serves a fake Docker engine with long names and many rows, and seeds a
// Server, Compose stacks, users, groups and Inventory assets through the
// API, so the tables have something wide to show. Nothing leaves the
// machine. WMI_WIDTHS (default 1280,1440,1920,390) and WMI_PAGES narrow
// the run; WMI_BROWSER_EXECUTABLE picks an installed browser. WMI_HOLD=1
// seeds and serves the engine without measuring, for screenshots.
import { chromium } from "@playwright/test";
import { readFileSync, writeFileSync } from "node:fs";
import https from "node:https";

const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL to a running Core.");
const out = process.argv[2] ?? "scroll-report.json";
const username = process.env.WMI_USERNAME ?? "scroll-admin";
const password = process.env.WMI_PASSWORD ?? "scroll-measure-password-2026";
const widths = (process.env.WMI_WIDTHS ?? "1280,1440,1920,390")
  .split(",")
  .map(Number);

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
    ].filter((p) => p !== "Plugin" && p !== "Search");

// A fake Docker engine with long names and enough rows to fill a table.
let engine;
const long = (s) => `${s}-production-eu-central-1-blue-green`;
function startEngine() {
  const certificate = readFileSync(process.env.WMI_FIXTURE_CERT, "utf8");
  const key = readFileSync(process.env.WMI_FIXTURE_KEY, "utf8");
  const projects = ["billing-api", "customer-portal", "analytics-pipeline"];
  const containers = [];
  for (let i = 0; i < 18; i++) {
    const project = projects[i % 3];
    const service = [
      "web",
      "worker",
      "scheduler",
      "postgres-database",
      "cache",
    ][i % 5];
    containers.push({
      Id: String(i).padStart(2, "0").repeat(32),
      Names: [`/${long(project)}-${service}-${i}`],
      Image: `registry.example.internal:5000/platform-team/${project}/${service}:2026.12.08-build.${1000 + i}`,
      ImageID: "sha256:" + String(i % 6).repeat(64),
      State: i % 7 === 3 ? "exited" : "running",
      Status: i % 7 === 3 ? "Exited (137) 3 hours ago" : "Up 6 days (healthy)",
      Created: 1765000000 - i * 3600,
      Ports: [
        {
          IP: "0.0.0.0",
          PrivatePort: 8080,
          PublicPort: 18080 + i,
          Type: "tcp",
        },
        { IP: "::", PrivatePort: 8443, PublicPort: 18443 + i, Type: "tcp" },
      ],
      Labels: {
        "com.docker.compose.project": long(project),
        "com.docker.compose.service": service,
        "org.opencontainers.image.source": `https://git.example.internal/platform-team/${project}`,
      },
      Mounts: [
        {
          Type: "volume",
          Name: `${long(project)}_data`,
          Destination: "/var/lib/application/data",
          RW: true,
        },
      ],
      NetworkSettings: {
        Networks: {
          [`${long(project)}_default`]: { IPAddress: `172.20.0.${i + 2}` },
        },
      },
    });
  }
  const images = Array.from({ length: 12 }, (_, i) => ({
    Id: "sha256:" + String(i % 10).repeat(64),
    RepoTags: [
      `registry.example.internal:5000/platform-team/${projects[i % 3]}/service-${i}:2026.12.08-build.${1000 + i}`,
    ],
    RepoDigests: [
      `registry.example.internal:5000/platform-team/${projects[i % 3]}/service-${i}@sha256:${"f".repeat(64)}`,
    ],
    Created: 1765000000 - i * 86400,
    Size: 52428800 * (i + 1),
    Containers: i % 3,
  }));
  const networks = projects.map((p, i) => ({
    Id: String(i + 3).repeat(64),
    Name: `${long(p)}_default`,
    Driver: "bridge",
    Scope: "local",
    Created: "2026-12-01T10:00:00Z",
    IPAM: {
      Config: [{ Subnet: `172.2${i}.0.0/16`, Gateway: `172.2${i}.0.1` }],
    },
    Labels: { "com.docker.compose.project": long(p) },
  }));
  const volumes = projects.flatMap((p) => [
    {
      Name: `${long(p)}_data`,
      Driver: "local",
      Scope: "local",
      Mountpoint: `/var/lib/docker/volumes/${long(p)}_data/_data`,
      Labels: { "com.docker.compose.project": long(p) },
      Options: {},
    },
    {
      Name: "e".repeat(64).slice(0, 60) + p.length,
      Driver: "local",
      Scope: "local",
      Mountpoint: `/var/lib/docker/volumes/${"e".repeat(60)}/_data`,
      Labels: { "com.docker.volume.anonymous": "" },
      Options: {},
    },
  ]);
  engine = https.createServer({ key, cert: certificate }, (req, res) => {
    res.setHeader("Content-Type", "application/json");
    const route = new URL(req.url, "https://e").pathname.replace(
      /^\/v1\.\d+/,
      "",
    );
    const send = (status, value) => {
      res.writeHead(status);
      res.end(JSON.stringify(value));
    };
    if (req.method !== "GET" && req.method !== "HEAD") return send(405, {});
    if (route === "/_ping") return send(200, "OK");
    if (route === "/version")
      return send(200, { ApiVersion: "1.47", Version: "27.1.1" });
    if (route === "/info")
      return send(200, {
        Name: "docker-host-production-eu-central-1",
        ServerVersion: "27.1.1",
        OperatingSystem: "Ubuntu 24.04.1 LTS",
        NCPU: 16,
        MemTotal: 68719476736,
        Containers: containers.length,
        ContainersRunning: containers.filter((c) => c.State === "running")
          .length,
        Images: images.length,
      });
    if (route === "/containers/json") return send(200, containers);
    if (route === "/images/json") return send(200, images);
    if (route === "/networks") return send(200, networks);
    if (route === "/volumes") return send(200, { Volumes: volumes });
    if (route === "/system/df")
      return send(200, {
        Volumes: volumes.map((v, i) => ({
          Name: v.Name,
          UsageData: { Size: 1073741824 * (i + 1), RefCount: i % 2 },
        })),
        Images: images,
        Containers: containers,
      });
    return send(404, { message: "not found" });
  });
  return new Promise((resolve) =>
    engine.listen(0, "127.0.0.1", () => resolve({ certificate, key })),
  );
}

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: widths[0], height: 900 },
});
const page = await context.newPage();
await page.goto(base);
const api = (method, path, body) =>
  page.evaluate(
    async ([method, path, body]) => {
      const r = await fetch("/api" + path, {
        method,
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: body ? JSON.stringify(body) : undefined,
      });
      return { status: r.status, text: await r.text() };
    },
    [method, path, body],
  );
if (process.env.WMI_SETUP_TOKEN) {
  const r = await api("POST", "/auth/setup", {
    setupToken: process.env.WMI_SETUP_TOKEN,
    username,
    password,
  });
  if (r.status !== 200 && r.status !== 409) throw new Error(r.text);
}
{
  const r = await api("POST", "/auth/login", { username, password });
  if (r.status !== 200) throw new Error("Sign-in failed: " + r.status);
  // Later page links only change the hash; boot the app signed in first.
  await page.reload();
}

if (process.env.WMI_SEED) {
  const tls = await startEngine();
  const report = (what, r) =>
    r.status >= 300 &&
    console.log(`seed ${what}: ${r.status} ${r.text.slice(0, 160)}`);
  const envs = JSON.parse((await api("GET", "/environments")).text || "[]");
  let envId = envs[0]?.id;
  if (!envId) {
    const r = await api("POST", "/environments", {
      name: "Docker Host Production EU Central 1 (Blue Green)",
      endpoint: `https://127.0.0.1:${engine.address().port}`,
      tags: ["production", "eu-central-1", "customer-facing"],
      tls: { ca: tls.certificate, certificate: tls.certificate, key: tls.key },
    });
    report("server", r);
    envId = JSON.parse(r.text || "{}").id;
  } else {
    // A later run serves the engine on a new port.
    const r = await api("PUT", `/environments/${envId}`, {
      name: envs[0].name,
      tags: envs[0].tags,
      endpoint: `https://127.0.0.1:${engine.address().port}`,
      tls: { ca: tls.certificate, certificate: tls.certificate, key: tls.key },
    });
    report("server endpoint", r);
  }
  if (!envs.length) {
    for (let i = 0; i < 6; i++)
      report(
        "stack defined",
        await api("POST", "/stacks", {
          environmentId: envId,
          name: `internal-tooling-service-${i}-with-a-long-descriptive-name`,
          definition: `services:\n  app:\n    image: registry.example.internal:5000/platform-team/internal-tooling/app-${i}:2026.12.08\n`,
        }),
      );
    for (let i = 0; i < 6; i++)
      report(
        "user",
        await api("POST", "/users", {
          username: `alexandra.konstantinopoulou.${i}@operations.example.com`,
          password: `long-measure-password-${i}-2026`,
          role: ["viewer", "operator", "admin"][i % 3],
        }),
      );
    for (let i = 0; i < 4; i++)
      report(
        "group",
        await api("POST", "/iam/groups", {
          name: `Platform Reliability Engineering Team ${i} (EMEA)`,
          description:
            "Owns the production Compose stacks and on-call rotation for the customer-facing services.",
        }),
      );
    for (let i = 0; i < 12; i++)
      report(
        "asset",
        await api("POST", "/inventory/assets", {
          kind: ["service", "hardware", "external"][i % 3],
          name: `customer-facing-payment-gateway-service-${i}-eu-central`,
        }),
      );
    for (let i = 0; i < 5; i++)
      report(
        "incident",
        await api("POST", "/incidents", {
          title: `Elevated error rate on the customer portal checkout flow in EU Central ${i}`,
          severity: (i % 4) + 1,
        }),
      );
    for (let i = 0; i < 5; i++)
      report(
        "monitor",
        await api("POST", "/uptime/monitors", {
          name: `Customer Portal Checkout HTTPS Endpoint ${i} (EU Central)`,
          type: "http",
          spec: { url: `https://127.0.0.1:${engine.address().port}/_ping` },
          intervalSeconds: 3600,
        }),
      );
    for (let i = 0; i < 4; i++)
      report(
        "runbook",
        await api("POST", "/runbooks", {
          name: `Rotate the database credentials for the billing service ${i}`,
          description:
            "Steps to rotate and verify the PostgreSQL credentials used by the billing API in every region.",
        }),
      );
  }
}

// WMI_HOLD=1 only seeds and keeps the fake engine answering (for
// screenshots) until the process is stopped.
if (process.env.WMI_HOLD) {
  await browser.close();
  console.log("Seeded; the fake engine answers until this is stopped.");
  await new Promise(() => {});
}

// Every element that scrolls sideways, and the page itself.
function scan() {
  const describe = (el) => {
    const table = el.matches("table") ? el : el.querySelector("table");
    const heading = (() => {
      for (let e = el; e && e !== document.body; e = e.parentElement)
        for (
          let s = e.previousElementSibling;
          s;
          s = s.previousElementSibling
        ) {
          const h = s.matches("h1,h2,h3,h4")
            ? s
            : [...s.querySelectorAll("h1,h2,h3,h4")].pop();
          if (h?.textContent?.trim()) return h.textContent.trim();
        }
      return "";
    })();
    const kind = el.closest("[data-grid]")
      ? "grid"
      : el.matches(
            "pre, code, .xterm, .xterm-viewport, .monaco-editor *, .cm-editor *, .react-flow *",
          )
        ? "code"
        : el.closest("[role=tablist]") || el.matches("[role=tablist]")
          ? "tabs"
          : table
            ? "table"
            : "other";
    return {
      kind,
      tag: el.tagName.toLowerCase(),
      className: String(el.className).slice(0, 80),
      label: (
        el.getAttribute("aria-label") ||
        table?.getAttribute("aria-label") ||
        heading
      ).slice(0, 80),
      columns: table?.tHead?.rows[0]?.cells.length ?? null,
      headers: table
        ? [...(table.tHead?.rows[0]?.cells ?? [])]
            .map((c) => c.textContent.trim().replace(/\s+/g, " "))
            .join(" | ")
            .slice(0, 200)
        : null,
      clientWidth: el.clientWidth,
      scrollWidth: el.scrollWidth,
      overflow: el.scrollWidth - el.clientWidth,
    };
  };
  const found = [];
  for (const el of document.querySelectorAll("body *")) {
    if (el.scrollWidth <= el.clientWidth + 1 || !el.clientWidth) continue;
    const ox = getComputedStyle(el).overflowX;
    if (ox !== "auto" && ox !== "scroll") continue;
    const r = el.getBoundingClientRect();
    if (!r.width || !r.height) continue;
    found.push(describe(el));
  }
  const doc = document.scrollingElement;
  return {
    bodyScrolls: doc.scrollWidth > doc.clientWidth + 1,
    bodyOverflow: doc.scrollWidth - doc.clientWidth,
    found,
  };
}

const results = [];
const pageHash = (p) => "#" + encodeURIComponent(p);
for (const width of widths) {
  await page.setViewportSize({ width, height: 900 });
  for (const p of pages) {
    await page.goto(base + "/" + pageHash(p));
    await page.waitForSelector("main h1", { timeout: 10000 }).catch(() => {});
    await page.waitForTimeout(900);
    const h1 = await page
      .locator("main h1")
      .first()
      .textContent({ timeout: 1000 })
      .catch(() => "");
    results.push({
      width,
      page: p,
      tab: "",
      h1,
      ...(await page.evaluate(scan)),
    });
    // Each tab of the page's first tab strip.
    const tabs = page.locator("main [role=tablist] [role=tab]");
    const n = Math.min(await tabs.count(), 10);
    const names = [];
    for (let i = 0; i < n; i++)
      names.push(((await tabs.nth(i).textContent()) ?? "").trim());
    for (let i = 1; i < n; i++) {
      const tab = page.locator("main [role=tablist] [role=tab]").nth(i);
      if (!(await tab.isVisible().catch(() => false))) continue;
      await tab.click({ timeout: 2000 }).catch(() => {});
      await page.waitForTimeout(700);
      results.push({
        width,
        page: p,
        tab: names[i],
        h1,
        ...(await page.evaluate(scan)),
      });
    }
    writeFileSync(out, JSON.stringify(results, null, 2));
  }
  console.log(
    `${width}px: ${results.filter((r) => r.width === width).length} views`,
  );
}
await browser.close();
engine?.close();
writeFileSync(out, JSON.stringify(results, null, 2));

// The summary: views where the page scrolls, and scrolling tables.
const summary = {};
for (const w of widths) {
  const rows = results.filter((r) => r.width === w);
  summary[w] = {
    views: rows.length,
    bodyScrolls: rows.filter((r) => r.bodyScrolls).length,
    scrollingTables: rows
      .flatMap((r) => r.found)
      .filter((f) => f.kind === "table").length,
    scrollingOther: rows
      .flatMap((r) => r.found)
      .filter((f) => f.kind === "other").length,
    allowed: rows
      .flatMap((r) => r.found)
      .filter((f) => ["grid", "code", "tabs"].includes(f.kind)).length,
  };
}
console.log(JSON.stringify(summary, null, 2));
