import { chromium } from "@playwright/test";
import { execFile, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import {
  curve,
  dashboard,
  datasource,
  diffCurves,
  diffSeries,
  figures,
  livePanel,
  panels,
  report,
  seriesOf,
} from "../scripts/grafana-compare.mjs";

// Compares WeManageIt with Grafana over the same data and dashboard
// (docs/GRAFANA-COMPARISON.md, which --report writes): query results,
// panels' data, drawn lines, printed values and a 5 second refresh.
//
//   WMI_BASE_URL, WMI_SETUP_TOKEN    a fresh, disposable Core
//   GRAFANA_URL                      Grafana with anonymous administrators
//                                    (GF_AUTH_ANONYMOUS_ENABLED=true,
//                                    GF_AUTH_ANONYMOUS_ORG_ROLE=Admin)
//   PROMETHEUS_URL                   Prometheus with
//                                    --web.enable-remote-write-receiver
//   PROMETHEUS_URL_FOR_GRAFANA       the same as Grafana reaches it
//   WMI_PARITY                       the built cmd/parity
//   WMI_TEST_OUT                     where results and screenshots go
//   LIVE_SECONDS                     how long the refresh is watched (60)
//
//   node tests/grafana-comparison.mjs [--report ../docs/GRAFANA-COMPARISON.md]
const env = (name, fallback) => {
  const v = process.env[name] || fallback;
  if (!v) throw new Error(`Set ${name}`);
  return v.replace(/\/$/, "");
};
const base = env("WMI_BASE_URL");
const grafana = env("GRAFANA_URL");
const prometheus = env("PROMETHEUS_URL");
const parity = env("WMI_PARITY");
const out = env("WMI_TEST_OUT", path.join(os.tmpdir(), "grafana-comparison"));
const seconds = Number(process.env.LIVE_SECONDS || 60);
const page_ = process.argv.indexOf("--report");
const reportFile = page_ > 0 ? process.argv[page_ + 1] : "";
fs.mkdirSync(out, { recursive: true });
const secrets = fs.mkdtempSync(path.join(os.tmpdir(), "parity-"));

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1000, height: 640 },
  deviceScaleFactor: 2,
  timezoneId: "UTC",
  locale: "en-US",
});
const call = async (method, url, data) => {
  const r = await context.request.fetch(url, {
    method,
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    data,
  });
  if (!r.ok())
    throw new Error(`${method} ${url}: ${r.status()} ${await r.text()}`);
  return r.json();
};
const core = (method, p, data) => call(method, `${base}/api${p}`, data);
const graf = (method, p, data) => call(method, `${grafana}/api${p}`, data);

const waitFor = async (what, url) => {
  for (let i = 0; ; i++) {
    const ok = await fetch(url)
      .then((r) => r.ok)
      .catch(() => false);
    if (ok) return;
    if (i > 120) throw new Error(`${what} did not start`);
    await new Promise((r) => setTimeout(r, 1000));
  }
};

let feed;
try {
  await waitFor("Prometheus", `${prometheus}/-/ready`);
  await waitFor("Grafana", `${grafana}/api/health`);
  await waitFor("Core", `${base}/healthz`);

  // The same samples into both, and the queries over them.
  await core("POST", "/auth/setup", {
    username: "comparison",
    password: "grafana-comparison-2026",
    setupToken: env("WMI_SETUP_TOKEN"),
  });
  const secret = (name, value) => {
    const file = path.join(secrets, name);
    fs.writeFileSync(file, value, { mode: 0o600 });
    return file;
  };
  const ingest = secret(
    "ingest",
    (
      await core("POST", "/observe/ingest-tokens", {
        name: "Grafana comparison",
        signals: ["metrics"],
      })
    ).token,
  );
  const key = secret(
    "api",
    (
      await core("POST", "/me/api-keys", {
        name: "Grafana comparison",
        role: "admin",
        days: 1,
      })
    ).key,
  );
  fs.rmSync(path.join(out, "results.json"), { force: true });
  const targets = ["-prometheus", prometheus, "-core", base];
  await promisify(execFile)(parity, [
    "compare",
    ...targets,
    "-api-token-file",
    key,
    "-ingest-token-file",
    ingest,
    "-out",
    out,
  ]).catch((e) => {
    // It also fails when a query differs, which the report shows.
    if (!fs.existsSync(path.join(out, "results.json"))) throw e;
  });
  const queries = JSON.parse(
    fs.readFileSync(path.join(out, "results.json"), "utf8"),
  );
  const newest = await call(
    "GET",
    `${prometheus}/api/v1/query?query=${encodeURIComponent("max(timestamp(parity_temperature))")}`,
  );
  const to = Number(newest.data.result[0].value[1]) * 1000;
  const from = to - 40 * 60_000;

  // The same dashboard: made in Grafana, exported, imported.
  await context.request.delete(
    `${grafana}/api/datasources/uid/${datasource.uid}`, // an earlier run's
  );
  await graf("POST", "/datasources", {
    ...datasource,
    name: "Comparison",
    access: "proxy",
    isDefault: true,
    url: env("PROMETHEUS_URL_FOR_GRAFANA", prometheus),
    jsonData: { timeInterval: "15s" },
  });
  const both = async (model) => {
    await graf("POST", "/dashboards/db", { dashboard: model, overwrite: true });
    const exported = (await graf("GET", `/dashboards/uid/${model.uid}`))
      .dashboard;
    return core("POST", "/dashboard-import/grafana", {
      dashboard: exported,
      inputs: { [datasource.uid]: "wmi-metrics" },
      keepColours: true,
    });
  };
  const range = {
    from: new Date(from).toISOString(),
    to: new Date(to).toISOString(),
  };
  const imported = await both(
    dashboard("comparison", "Comparison", panels, range),
  );
  fs.writeFileSync(
    path.join(out, "import.json"),
    JSON.stringify(imported, null, 1),
  );
  const slug = imported.dashboard.slug;
  const widgets = (await core("GET", `/dashboards/${slug}`)).widgets;
  const widgetOf = (title) => {
    const w = widgets.find((x) => (x.config?.title ?? x.title) === title);
    if (!w) throw new Error(`${title} was not imported`);
    return w;
  };

  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const reader = await context.newPage(); // decodes screenshots
  // The lines' heights in the plot, read back from a screenshot of it.
  const read = async (locator, colours) => {
    const box = await locator.boundingBox();
    const png = await locator.page().screenshot({ clip: box });
    return reader.evaluate(
      async ([url, source, list]) => {
        const image = new Image();
        image.src = url;
        await image.decode();
        const c = new OffscreenCanvas(image.width, image.height);
        const g = c.getContext("2d");
        g.drawImage(image, 0, 0);
        const d = g.getImageData(0, 0, c.width, c.height);
        const find = new Function(`return ${source}`)();
        return list.map((colour) => find(d, colour));
      },
      [
        `data:image/png;base64,${png.toString("base64")}`,
        curve.toString(),
        colours,
      ],
    );
  };
  const show = {
    grafana: (p) =>
      `${grafana}/d/comparison?kiosk&theme=dark&from=${from}&to=${to}&viewPanel=panel-${p.id}`,
    wemanageit: (p) =>
      `${base}/#dashboard/${slug}?kiosk=1&from=${from}&to=${to}&viewPanel=${encodeURIComponent(widgetOf(p.title).id)}`,
  };
  const section = {
    grafana: (pg, title) =>
      pg.locator(`[data-testid="data-testid Panel header ${title}"]`),
    wemanageit: (pg, title) =>
      pg.getByRole("region", { name: title, exact: true }),
  };
  const open = async (app, p) => {
    await page.goto("about:blank"); // a changed hash alone is no new page
    await page.goto(show[app](p));
    const area = section[app](page, p.title).first();
    await area.waitFor({ timeout: 30_000 });
    // What only WeManageIt writes: the ends of a gauge's scale, and the
    // panel in words for screen readers.
    await page.addStyleTag({
      content: ".obs-gauge-label, .sr-only { display: none }",
    });
    if (p.lines) await area.locator(".u-over").waitFor({ timeout: 30_000 });
    else await area.getByText(/\d/).first().waitFor({ timeout: 30_000 });
    // Drawn, and past any fade: two pictures in a row are the same.
    for (let last, i = 0; i < 20; i++) {
      await page.waitForTimeout(250);
      const now = (await page.screenshot()).toString("base64");
      if (now === last) break;
      last = now;
    }
    await page.screenshot({
      path: path.join(
        out,
        `${String(p.id).padStart(2, "0")}-${p.title.toLowerCase().replace(/[^a-z]+/g, "-")}-${app}.png`,
      ),
    });
    return area;
  };

  const results = [];
  for (const p of panels) {
    const r = { title: p.title, type: p.type };
    const ask = { intervalMs: 15_000, maxDataPoints: 1000 };
    const theirs = await graf("POST", "/ds/query", {
      from: String(from),
      to: String(to),
      queries: p.targets.map((t) => ({ ...t, ...ask })),
    });
    const w = widgetOf(p.title);
    const ours = await core("POST", "/observe/query", {
      from: String(from),
      to: String(to),
      panels: [{ id: "p", queries: w.config.targets, ...ask }],
    });
    fs.writeFileSync(
      path.join(out, `${String(p.id).padStart(2, "0")}-data.json`),
      JSON.stringify({ grafana: theirs, wemanageit: ours }),
    );
    r.data = diffSeries(
      seriesOf(theirs.results.A.frames),
      seriesOf(ours.panels.p.results.A.frames),
    );
    if (ours.panels.p.results.A.error)
      r.data.problems.push(ours.panels.p.results.A.error);

    const colours = p.fieldConfig.overrides.map(
      (o) => o.properties[0].value.fixedColor,
    );
    const seen = {};
    for (const app of ["grafana", "wemanageit"]) {
      const area = await open(app, p);
      seen[app] = p.lines
        ? await read(area.locator(".u-over"), colours)
        : figures((await area.innerText()).replace(p.title, ""));
    }
    if (p.lines) {
      r.lines = p.lines.map((name, i) => {
        const d = diffCurves(seen.grafana[i], seen.wemanageit[i]);
        const problems = [];
        if (d.both < 0.97) problems.push("not drawn in the same places");
        if (d.p95 > 0.01) problems.push("drawn at another height");
        return { name, ...d, problems };
      });
    } else {
      r.text = {
        ...seen,
        problems:
          seen.grafana.length && seen.grafana.join() === seen.wemanageit.join()
            ? []
            : ["other values"],
      };
    }
    results.push(r);
    console.log(p.title, JSON.stringify({ ...r, type: undefined }));
  }

  // Refreshing: one browser window for each, both watching the same value.
  const live = await both(
    dashboard(
      "comparison-live",
      "Comparison Live",
      [livePanel],
      { from: "now-5m", to: "now" },
      "5s",
    ),
  );
  feed = spawn(parity, ["feed", ...targets, "-ingest-token-file", ingest], {
    stdio: "inherit",
  });
  await page.close();
  await new Promise((r) => setTimeout(r, 6000));
  const watch = async (app, url) => {
    const pg = await context.newPage();
    pg.on("pageerror", (e) => errors.push(e.message));
    await pg.goto(url);
    const area = section[app](pg, livePanel.title).first();
    await area
      .getByText(/\d{13}/)
      .first()
      .waitFor({ timeout: 30_000 });
    await pg.waitForTimeout(6000); // past the page's own loading
    let requests = 0;
    let bytes = 0;
    const cdp = await context.newCDPSession(pg);
    await cdp.send("Network.enable");
    cdp.on("Network.requestWillBeSent", () => requests++);
    // Before compression; a stream counts as it arrives.
    cdp.on("Network.dataReceived", (e) => (bytes += e.dataLength));
    const seen = await area.evaluate(async (node, ms) => {
      const list = [];
      const end = Date.now() + ms;
      while (Date.now() < end) {
        const m = node.innerText.replace(/[\s,]/g, "").match(/\d{13}/);
        if (m) list.push([Date.now(), Number(m[0])]);
        await new Promise((r) => setTimeout(r, 100));
      }
      return list;
    }, seconds * 1000);
    await pg.screenshot({ path: path.join(out, `live-${app}.png`) });
    const middle = (l) => l.sort((a, b) => a - b)[Math.floor(l.length / 2)];
    const ages = seen.map(([now, sent]) => now - sent);
    const changes = seen
      .filter(([, v], i) => i && v !== seen[i - 1][1])
      .map(([now]) => now);
    return {
      updates: changes.length,
      every: middle(changes.slice(1).map((t, i) => t - changes[i])) ?? 0,
      age: { median: middle([...ages]) ?? 0, max: Math.max(...ages) },
      requests,
      bytes,
    };
  };
  const [g, w] = await Promise.all([
    watch(
      "grafana",
      `${grafana}/d/comparison-live?kiosk&theme=dark&refresh=5s&from=now-5m&to=now`,
    ),
    watch(
      "wemanageit",
      `${base}/#dashboard/${live.dashboard.slug}?kiosk=1&refresh=5s&from=now-5m&to=now`,
    ),
  ]);

  const info = await call("GET", `${prometheus}/api/v1/status/buildinfo`);
  const r = {
    date: new Date().toISOString().slice(0, 10),
    grafana: (await graf("GET", "/health")).version,
    prometheus: info.data.version,
    version: process.env.VERSION || "",
    queries,
    panels: results,
    live: { seconds, grafana: g, wemanageit: w },
  };
  fs.writeFileSync(path.join(out, "report.json"), JSON.stringify(r, null, 1));
  fs.writeFileSync(path.join(out, "GRAFANA-COMPARISON.md"), report(r));
  if (reportFile) fs.writeFileSync(reportFile, report(r));
  console.log(JSON.stringify(r.live, null, 1));

  const problems = [
    ...queries.filter((q) => !q.ok).map((q) => `${q.title}: ${q.detail}`),
    ...results.flatMap((p) =>
      [p.data, ...(p.lines ?? []), ...(p.text ? [p.text] : [])].flatMap((x) =>
        x.problems.map((m) => `${p.title}: ${m}`),
      ),
    ),
    ...errors.map((e) => `Page error: ${e}`),
  ];
  // A value is up to a second old when it is read, and stays for 5 s.
  if (w.every < 4000 || w.every > 6500)
    problems.push(`WeManageIt updated every ${w.every} ms, not every 5 s`);
  if (w.age.max > 9000)
    problems.push(`WeManageIt showed a value ${w.age.max} ms old`);
  if (problems.length) throw new Error(problems.join("\n"));
  console.log("grafana-comparison passed");
} finally {
  feed?.kill();
  fs.rmSync(secrets, { recursive: true, force: true });
  await browser.close();
}
