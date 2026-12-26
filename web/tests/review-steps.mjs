// Review steps and long dialogs in a real browser, no Core needed: bundles
// the forms, mocks the API, and checks that a review comes before anything is
// applied, that it names the target and what happens, that Back keeps what
// was typed, that an unmet prerequisite or a refusal stops the action, and
// that a long dialog's title and buttons stay in view.
//
//   node tests/review-steps.mjs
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
  "wmi-review-steps",
);
fs.mkdirSync(dir, { recursive: true });
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const entry = path.join(dir, "page.tsx");
const src = (p) => JSON.stringify(path.join(web, "src", p).replace(/\\/g, "/"));
fs.writeFileSync(
  entry,
  `
import { createRoot } from "react-dom/client";
import { useState } from "react";
import { ConfirmHost } from ${src("components/ConfirmDialog")};
import { setCacheScope } from ${src("lib/pagecache")};
import ContainerEditor from ${src("modules/containers/ContainerEditor")};
import MonitorEditor from ${src("modules/status/MonitorEditor")};
import { EnvironmentForm } from ${src("modules/environments/Environments")};
import Compliance from ${src("modules/compliance/Compliance")};
import Policies from ${src("modules/backups/Policies")};
import RecoveryObjectives from ${src("modules/recovery/RecoveryObjectives")};
import StartRun from ${src("modules/recovery/StartRun")};
import StartDrill from ${src("modules/recovery/StartDrill")};
import { ImportsPanel } from ${src("modules/work/Imports")};
setCacheScope("u1:admin");
const no = () => {};
const server = { id: "s1", name: "edge", endpoint: "agent://s1", tags: [], kind: "docker" };
const done = (what) => { document.title = what; };
const pages = {
  container: () => <ContainerEditor environment="s1" onClose={() => done("closed")} onQueued={(id) => done("queued " + id)} />,
  replace: () => <ContainerEditor environment="s1" containerId="c1" definition={{ revision: "r1", input: { name: "web", image: "nginx:1", restart: "always", network: "", env: null, command: null, labels: null, ports: null, mounts: null, start: true, pull: false } }} onClose={no} onQueued={(id) => done("queued " + id)} />,
  monitor: () => <MonitorEditor monitor={null} role="admin" environments={[server]} monitors={[]} tags={[]} onCancel={no} onSaved={() => done("saved")} />,
  environment: () => <EnvironmentForm onClose={() => done("closed")} onSaved={no} />,
  compliance: () => <Compliance role="admin" userId="u1" />,
  policies: () => <Policies environments={[server]} onRepositories={no} />,
  run: () => <StartRun planID="p1" planName="Shop" onClose={no} />,
  drill: () => <StartDrill planID="p1" planName="Shop" onClose={no} />,
  imports: () => <ImportsPanel admin />,
  objectives: () => <RecoveryObjectives />,
};
const Page = pages[new URLSearchParams(location.search).get("page")];
createRoot(document.getElementById("root")).render(
  <div className="app-shell"><div className="main-shell" style={{ marginLeft: 0 }}>
    <main id="main-content"><Page /></main>
  </div><ConfirmHost /></div>
);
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
      name: "no-editor-workers",
      setup(b) {
        b.onLoad({ filter: /\.worker\.js$/ }, () => ({
          contents: "export default class {}",
        }));
      },
    },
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
// The app's stylesheets in main.tsx's order, then the pages' own.
const sheets = [
  ...fs
    .readFileSync(path.join(web, "src", "main.tsx"), "utf8")
    .matchAll(/import "\.\/([^"]+\.css)"/g),
].map((m) => m[1]);
const css = [
  ...sheets.map((f) => fs.readFileSync(path.join(web, "src", f), "utf8")),
  fs.existsSync(path.join(dir, "page.css"))
    ? fs.readFileSync(path.join(dir, "page.css"), "utf8")
    : "",
].join("\n");
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Review steps</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
let failed = 0;
const errors = [];

// open shows one page with its own answers by path (without /api); every
// change it sends is in page.sent.
async function open(name, answers, width = 1280) {
  const page = await browser.newPage({ viewport: { width, height: 800 } });
  page.setDefaultTimeout(8000);
  page.sent = [];
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  await page.route("http://wmi.test/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/")
      return route.fulfill({ contentType: "text/html", body: html });
    if (url.pathname === "/page.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: fs.readFileSync(path.join(dir, "page.js"), "utf8"),
      });
    if (url.pathname === "/page.css")
      return route.fulfill({ contentType: "text/css", body: css });
    const at = url.pathname.replace(/^\/api/, "");
    const body = route.request().postDataJSON?.() ?? null;
    // A review only reads: it is asked for with a POST.
    if (route.request().method() !== "GET" && !at.endsWith("/review"))
      page.sent.push({ to: `${route.request().method()} ${at}`, body });
    const a = await (typeof answers[at] === "function"
      ? answers[at](body)
      : answers[at]);
    if (a?.refuse)
      return route.fulfill({ status: 400, json: { error: a.refuse } });
    return a === undefined
      ? route.fulfill({ status: 404, json: { error: "Not found" } })
      : route.fulfill({ json: a });
  });
  await page.goto("http://wmi.test/?page=" + name);
  return page;
}
const shot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(250);
  await page.screenshot({ path: path.join(shots, name + ".png") });
};
async function check(name, fn) {
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.error("FAIL", name, "\n    ", e.message);
  }
}

const button = (scope, name) =>
  scope.getByRole("button", { name, exact: true });
const review = (o) => ({
  action: "",
  target: [],
  changes: [],
  total: o.changes?.length ?? 0,
  hidden: 0,
  prerequisites: [],
  access: [],
  notifies: [],
  effects: [],
  runs: "",
  blocked: false,
  ...o,
});
const change = (name, kind, effect, detail = "", where = "edge") => ({
  name,
  kind,
  effect,
  detail,
  where,
});
const step = (page, name = "Review") =>
  page.getByRole("region", { name, exact: true });
const focused = (page) =>
  page.evaluate(() => document.activeElement?.textContent?.trim());
const titled = (page, title) =>
  page.waitForFunction((t) => document.title === t, title);

// framed checks that a scrolled dialog still shows its title and buttons.
async function framed(page, first, last) {
  const dialog = page.getByRole("dialog");
  for (const at of ["top", "middle", "end"]) {
    const at_ = await dialog.evaluate(
      (d, [at, first, last]) => {
        const all = [d, ...d.querySelectorAll("*")].filter(
          (e) =>
            e.scrollHeight > e.clientHeight + 1 &&
            /auto|scroll/.test(getComputedStyle(e).overflowY) &&
            e.tagName !== "TEXTAREA",
        );
        for (const e of all)
          e.scrollTop =
            at === "top"
              ? 0
              : at === "middle"
                ? (e.scrollHeight - e.clientHeight) / 2
                : e.scrollHeight;
        const seen = (el) => {
          const r = el.getBoundingClientRect(),
            box = d.getBoundingClientRect();
          const top = document.elementFromPoint(
            r.left + r.width / 2,
            r.top + r.height / 2,
          );
          return (
            r.top >= box.top &&
            r.bottom <= box.bottom &&
            !!top &&
            (el.contains(top) || top.contains(el))
          );
        };
        const visible = (list, name) =>
          [...list].find(
            (b) => b.offsetParent && b.textContent.trim() === name,
          );
        // Nothing scrolls past above the title or below the buttons.
        const box = d.getBoundingClientRect();
        const edge = (y) =>
          document.elementFromPoint(box.left + box.width / 2, y);
        const above = edge(box.top + 5),
          below = edge(box.bottom - 5);
        const clean = (e) =>
          e === d || !!e?.closest(".modal-head, .form-actions");
        return {
          clean: clean(above) && clean(below),
          scrolls: all.length > 0,
          title: seen(d.querySelector(".modal-head h2")),
          close: seen(d.querySelector(".modal-head button")),
          first: seen(visible(d.querySelectorAll("button"), first)),
          last: seen(visible(d.querySelectorAll("button"), last)),
          wide:
            document.documentElement.scrollWidth - window.innerWidth > 0 ||
            d.scrollWidth - d.clientWidth > 0,
        };
      },
      [at, first, last],
    );
    assert.deepEqual(
      at_,
      {
        clean: true,
        scrolls: true,
        title: true,
        close: true,
        first: true,
        last: true,
        wide: false,
      },
      at,
    );
  }
}

const createReview = review({
  target: [
    { label: "Server", value: "edge" },
    { label: "Image", value: "nginx:1" },
  ],
  changes: [
    change("shop", "Container", "create", "nginx:1"),
    change("0.0.0.0:8080", "Port", "change", "Container port 80/tcp"),
  ],
  prerequisites: [
    { label: "Name is free", state: "met", detail: "" },
    { label: "Image available", state: "met", detail: "On the Server already" },
  ],
  access: [{ label: "Permission", value: "Administrator", scope: "edge" }],
  runs: "An execution is queued now and starts the container",
});

for (const width of [1280, 390])
  await check(
    `Create Container at ${width}px: review, Back, create`,
    async () => {
      let blocked = false,
        refuse = "";
      const p = await open(
        "container",
        {
          "/builds": [],
          "/environments/s1/containers/review": () =>
            refuse
              ? { refuse }
              : blocked
                ? {
                    ...createReview,
                    prerequisites: [
                      {
                        label: "Host ports are free",
                        state: "unmet",
                        detail: "Host port 8080/tcp is used by web",
                      },
                    ],
                    blocked: true,
                  }
                : createReview,
          "/environments/s1/containers": { id: "j1", state: "pending" },
        },
        width,
      );
      await framed(p, "Cancel", "Review Container");
      await shot(p, `container-form-${width}`);
      await p.getByLabel(/^Name/).fill("shop");
      await p
        .getByLabel(/^Image/)
        .first()
        .fill("nginx:1");
      await button(p, "Add Port").click();

      // A combination no engine runs is refused on the form.
      refuse =
        "A container on the none network cannot publish ports. Choose another network or remove the ports";
      await button(p, "Review Container").click();
      await p.getByText("cannot publish ports").waitFor();
      assert.equal(await step(p).count(), 0);
      refuse = "";

      // An unmet prerequisite stops it in the review.
      blocked = true;
      await button(p, "Review Container").click();
      await step(p).getByText("Host port 8080/tcp is used by web").waitFor();
      assert.ok(await button(p, "Create Container").isDisabled());
      await shot(p, `container-blocked-${width}`);
      await button(p, "Back").click();
      blocked = false;

      await button(p, "Review Container").click();
      await step(p).waitFor();
      assert.equal(await focused(p), "Review");
      // The heading is not under the title.
      assert.ok(
        await p.evaluate(
          () =>
            document.activeElement.getBoundingClientRect().top >=
            document.querySelector(".modal-head").getBoundingClientRect()
              .bottom,
        ),
      );
      const said = await step(p).textContent();
      for (const part of [
        "edge",
        "nginx:1",
        "0.0.0.0:8080",
        "starts the container",
      ])
        assert.ok(said.includes(part), part);
      await shot(p, `container-review-${width}`);
      assert.deepEqual(p.sent, []);

      // Back keeps every value and returns focus.
      await button(p, "Back").click();
      assert.equal(await p.getByLabel(/^Name/).inputValue(), "shop");
      assert.equal(await p.getByLabel(/^Host port 1/).inputValue(), "8080");
      assert.equal(await focused(p), "Review Container");
      await button(p, "Review Container").click();
      await button(p, "Create Container").click();
      await titled(p, "queued j1");
      assert.equal(p.sent.length, 1);
      assert.equal(p.sent[0].to, "POST /environments/s1/containers");
      assert.equal(p.sent[0].body.name, "shop");
      assert.equal(p.sent[0].body.ports[0].host, 8080);
      await p.close();
    },
  );

// errorInView waits until the focus is on an error that shows whole, not
// under the title of its dialog.
const errorInView = (page) =>
  page.waitForFunction(() => {
    const e = document.activeElement;
    if (e?.getAttribute("role") !== "alert") return false;
    const r = e.getBoundingClientRect(),
      at = (y) => e.contains(document.elementFromPoint(r.left + 20, y));
    return at(r.top + 2) && at(r.bottom - 2);
  });
const away = "Cannot connect to Docker: edge does not answer";

for (const width of [1280, 390])
  await check(
    `A failed review at ${width}px brings its error into view`,
    async () => {
      let answer = () => ({ refuse: away });
      const p = await open(
        "container",
        {
          "/builds": [],
          "/environments/s1/containers/review": () => answer(),
        },
        width,
      );
      await p.getByLabel(/^Name/).fill("shop");
      await p
        .getByLabel(/^Image/)
        .first()
        .fill("nginx:1");
      // Twice: the same error again is shown again.
      for (let i = 0; i < 2; i++) {
        await p.getByLabel("Labels", { exact: true }).focus();
        await button(p, "Review Container").click();
        await errorInView(p);
        assert.ok((await focused(p)).includes(away));
        await shot(p, `container-failed-${width}`);
      }

      // Someone typing again when it fails keeps their place.
      let release;
      answer = () => new Promise((r) => (release = () => r({ refuse: away })));
      await p.getByLabel("Labels", { exact: true }).focus();
      await button(p, "Review Container").click();
      while (!release) await p.waitForTimeout(20);
      await p.evaluate(() => document.dispatchEvent(new Event("input")));
      release();
      await p.getByText(away).waitFor({ state: "attached" });
      assert.notEqual(
        await p.evaluate(() => document.activeElement?.getAttribute("role")),
        "alert",
      );
      await p.close();
    },
  );

await check("Another long form brings its error into view too", async () => {
  const p = await open("policies", {
    "/backup-policies": [],
    "/backup-repositories": [
      { id: "r1", name: "Offsite", url: "s3:example", envKeys: [], version: 1 },
    ],
    "/backup-policies/review": { refuse: away },
  });
  await button(p, "New Policy").first().click();
  await p.getByLabel(/^Name/).first().fill("Nightly");
  await p
    .getByLabel(/^Paths/)
    .first()
    .fill("/srv");
  await button(p, "Review Policy").click();
  await errorInView(p);
  await p.close();
});

await check(
  "Replace a container: the review asks for understanding",
  async () => {
    const p = await open("replace", {
      "/builds": [],
      "/environments/s1/containers/c1/replace/review": review({
        changes: [
          change(
            "web",
            "Container",
            "replace",
            "The current container is kept, stopped, as a backup",
          ),
        ],
        effects: [
          "The container stops while it is replaced, then the new one starts",
        ],
      }),
      "/environments/s1/containers/c1/replace": { id: "j2", state: "pending" },
    });
    await button(p, "Review Replacement").click();
    await step(p).getByText("stops while it is replaced").waitFor();
    assert.ok(await button(p, "Queue Replacement").isDisabled());
    await p.getByLabel(/^I understand/).check();
    await shot(p, "container-replace");
    await button(p, "Queue Replacement").click();
    await titled(p, "queued j2");
    assert.equal(p.sent[0].body.confirm, true);
    assert.equal(p.sent[0].body.revision, "r1");
    await p.close();
  },
);

const alerter = (id, name, kind) => ({
  id,
  name,
  kind,
  enabled: true,
  uptimeDefault: true,
});
await check("New Monitor: the review names who hears about it", async () => {
  const p = await open("monitor", {
    "/alerters": [
      alerter("a1", "Ops mail", "email"),
      alerter("a2", "Topic", "ntfy"),
    ],
    "/uptime/vantage": { agents: [], points: [] },
    "/uptime/proxies": [],
    "/uptime/monitors/review": (b) =>
      review({
        target: [{ label: "Checks", value: b.spec.url }],
        changes: [change(b.name, "Monitor", "create", "", "")],
        prerequisites: [
          {
            label: "Notifications",
            state: "warning",
            detail: "Topic can be read by anyone with its address",
          },
        ],
        access: [{ label: "Credential", value: "None", scope: "" }],
        notifies: [
          { name: "Ops mail", kind: "Email", reach: "private", detail: "" },
          { name: "Topic", kind: "ntfy", reach: "public", detail: "" },
        ],
        runs: "The first check runs at once",
      }),
    "/uptime/monitors": { id: "m1" },
  });
  await p.getByLabel(/^Name/).fill("Shop");
  await p.getByLabel(/^URL/).first().fill("https://shop.example.org");
  await button(p, "Review Monitor").click();
  const s = step(p, "Review the Monitor");
  await s.getByText("https://shop.example.org").waitFor();
  assert.equal(await focused(p), "Review the Monitor");
  await s
    .getByRole("listitem")
    .filter({ hasText: "Topic ntfy" })
    .getByText("Public", { exact: true })
    .waitFor();
  await shot(p, "monitor-review");
  assert.deepEqual(p.sent, []);
  await button(p, "Back").click();
  assert.equal(await p.getByLabel(/^Name/).inputValue(), "Shop");
  await button(p, "Review Monitor").click();
  await button(p, "Create Monitor").click();
  await titled(p, "saved");
  assert.deepEqual(p.sent[0].body.alerters, ["a1", "a2"]);
  await p.close();
});

for (const width of [1280, 390])
  await check(
    `Connect an Environment at ${width}px: an agent, step by step`,
    async () => {
      const p = await open(
        "environment",
        {
          "/agents": [],
          "/agents/install/review": (b) =>
            review({
              target: [
                { label: "Server", value: b.name },
                { label: "Command works until", value: "2026-12-24 10:00 UTC" },
              ],
              changes: [
                change(b.name, "Server", "create"),
                change(
                  "Backups",
                  "Capability",
                  "change",
                  "Backs up folders and volumes",
                ),
              ],
              approval: {
                state: "required",
                detail: "An administrator approves the Server",
              },
            }),
          "/agents/install": {
            command: "curl test",
            expiresAt: "2026-12-24T10:00:00Z",
          },
        },
        width,
      );
      const current = () =>
        p.locator('.step-list [aria-current="step"]').textContent();
      assert.match(await current(), /What to Connect/);
      await shot(p, `connect-1-${width}`);
      await button(p, "Next").click();
      assert.match(await current(), /Connection/);
      assert.equal(await focused(p), "Connection");
      await p.getByLabel(/^Server name/).fill("web-1");
      await shot(p, `connect-2-${width}`);
      await button(p, "Next").click();
      assert.equal(await focused(p), "Capabilities");
      await p.getByRole("radio", { name: /^Containers and Backups/ }).check();
      await shot(p, `connect-3-${width}`);
      // Advanced shows each capability, and a change there is Custom.
      await p.getByText("Advanced: Choose Each Capability").click();
      await framed(p, "Cancel", "Review Connection");
      await p.getByRole("checkbox", { name: /^Host Terminal/ }).check();
      assert.ok(await p.getByRole("radio", { name: /^Custom/ }).isChecked());
      await p.getByRole("checkbox", { name: /^Host Terminal/ }).uncheck();
      await button(p, "Review Connection").click();
      await step(p).getByText("2026-12-24 10:00 UTC").waitFor();
      assert.match(await current(), /Review/);
      await shot(p, `connect-4-${width}`);
      await button(p, "Back").click();
      await button(p, "Back").click();
      assert.equal(await p.getByLabel(/^Server name/).inputValue(), "web-1");
      await button(p, "Next").click();
      assert.ok(
        await p
          .getByRole("radio", { name: /^Containers and Backups/ })
          .isChecked(),
      );
      await button(p, "Review Connection").click();
      assert.deepEqual(p.sent, []);
      await button(p, "Generate Install Command").click();
      await p.getByLabel(/^Install command/).waitFor();
      assert.equal(p.sent[0].body.name, "web-1");
      assert.equal(p.sent[0].body.backups, true);
      assert.equal(p.sent[0].body.dockerRestricted, true);
      assert.equal(p.sent[0].body.terminal, false);
      await p.close();
    },
  );

await check(
  "Connect an Environment: a refusal stays on its field",
  async () => {
    let refuse = "Bearer token was not accepted";
    const p = await open("environment", {
      "/environments/review": () =>
        refuse
          ? { refuse }
          : review({
              target: [
                { label: "Address", value: "https://k8s.example.org:6443" },
              ],
              access: [
                {
                  label: "Bearer token",
                  value: "Stored",
                  scope: "Sent only to k8s.example.org",
                },
              ],
            }),
      "/environments": { id: "e1" },
    });
    await p.getByRole("radio", { name: /^Kubernetes API/ }).check();
    await button(p, "Next").click();
    await p.getByLabel(/^Environment name/).fill("cluster");
    await p
      .getByLabel(/^Kubernetes API server/)
      .fill("https://k8s.example.org:6443");
    const token = p.locator('textarea[name="token"]');
    await token.fill("hunter2");
    await button(p, "Review Connection").click();
    await p.waitForFunction(
      () => document.activeElement?.getAttribute("aria-invalid") === "true",
    );
    refuse = "";
    await button(p, "Review Connection").click();
    await step(p).getByText("Sent only to k8s.example.org").waitFor();
    assert.ok(!(await step(p).textContent()).includes("hunter2"));
    await shot(p, "connect-kubernetes-review");
    await button(p, "Back").click();
    assert.equal(await token.inputValue(), "hunter2");
    await button(p, "Review Connection").click();
    await button(p, "Connect Environment").click();
    await titled(p, "closed");
    assert.equal(p.sent[0].body.kind, "kubernetes");
    await p.close();
  },
);

const finding = (id, title) => ({
  id,
  checkId: "c",
  asset: "server:s1",
  assetName: "edge",
  source: "builtin",
  severity: "high",
  state: "open",
  title,
  lastSeen: "2026-12-01T00:00:00Z",
});
await check("Compliance: bulk fixes and waivers are reviewed", async () => {
  const p = await open("compliance", {
    "/compliance/findings": {
      items: [finding("f1", "Root login"), finding("f2", "Old cipher")],
    },
    "/compliance/plans/review": review({
      changes: [change("edge", "Server", "change", "Turn off root login")],
      approval: {
        state: "required",
        detail: "Someone else approves it before it runs",
      },
    }),
    "/compliance/plans": { id: "p1" },
    "/compliance/waivers/review": (b) =>
      review({
        changes: b.findings.map((f) =>
          change(f, "Finding", "change", "Waived"),
        ),
        hidden: 1,
        approval: { state: "required", detail: "A high finding needs one" },
      }),
    "/compliance/waivers": { id: "w1" },
  });
  await p.getByRole("tab", { name: /^Findings/ }).click();
  await p.getByRole("checkbox", { name: "Select Root login" }).check();
  await p.getByRole("checkbox", { name: "Select Old cipher" }).check();
  await button(p, "Request Waiver").click();
  await p.getByRole("dialog", { name: "Waive 2 Findings" }).waitFor();
  await p.getByLabel(/^Reason/).fill("Old clients");
  await button(p, "Review Waiver").click();
  await step(p).getByText("1 more on resources you cannot see.").waitFor();
  await shot(p, "compliance-waiver");
  await button(p, "Back").click();
  assert.equal(await p.getByLabel(/^Reason/).inputValue(), "Old clients");
  assert.deepEqual(p.sent, []);
  await p.keyboard.press("Escape");
  await button(p, "Fix Selected (2)").click();
  await step(p).getByText("Turn off root login").waitFor();
  await shot(p, "compliance-plan");
  await button(p, "Create Plan").click();
  await p.getByText("Plan created: see Remediation.").waitFor();
  assert.deepEqual(p.sent, [
    { to: "POST /compliance/plans", body: { findings: ["f1", "f2"] } },
  ]);
  await p.close();
});

await check("Backup policy: the review comes before it is saved", async () => {
  let blocked = true;
  const p = await open("policies", {
    "/backup-policies": (b) => (b ? { id: "b1" } : []),
    "/backup-repositories": [
      { id: "r1", name: "Offsite", url: "s3:example", envKeys: [], version: 1 },
    ],
    "/backup-policies/review": (b) =>
      review({
        target: [{ label: "Server", value: "edge" }],
        changes: [change(b.name, "Backup Policy", "create")],
        prerequisites: [
          blocked
            ? {
                label: "Repository Offsite",
                state: "unmet",
                detail: "The password is wrong",
              }
            : { label: "Repository Offsite", state: "met", detail: "" },
        ],
        blocked,
      }),
  });
  await button(p, "New Policy").first().click();
  await p.getByLabel(/^Name/).first().fill("Nightly");
  await p
    .getByLabel(/^Paths/)
    .first()
    .fill("/srv");
  await button(p, "Review Policy").click();
  await step(p, "Review the Policy")
    .getByText("The password is wrong")
    .waitFor();
  assert.ok(await button(p, "Save Policy").isDisabled());
  await button(p, "Back").click();
  assert.equal(await p.getByLabel(/^Name/).first().inputValue(), "Nightly");
  blocked = false;
  await button(p, "Review Policy").click();
  await step(p, "Review the Policy").waitFor();
  await shot(p, "backup-policy-review");
  assert.deepEqual(p.sent, []);
  await button(p, "Save Policy").click();
  await button(p, "New Policy").first().waitFor();
  assert.equal(p.sent[0].to, "POST /backup-policies");
  assert.equal(p.sent[0].body.name, "Nightly");
  await p.close();
});

const service = (key, name) => ({
  key,
  kind: "stack",
  name,
  objective: null,
  protection: "protected",
  lastCopy: null,
  dataAgeMinutes: 90,
  rpoStatus: "not-set",
  rtoStatus: "not-set",
  lastTested: null,
  testStatus: "never",
  copies: 1,
  sites: [],
  siteStatus: "unknown",
  site: "",
  protectors: [],
  findings: [],
  score: 50,
});
await check(
  "Recovery objectives: a bulk change lists each service",
  async () => {
    const p = await open("objectives", {
      "/recovery/services": {
        services: [service("a", "Shop"), service("b", "Mail")],
        collectedAt: null,
        stale: false,
        canManage: true,
      },
      "/recovery/objectives/review": (b) =>
        review({
          changes: b.items.map((i) =>
            change(
              i.serviceKey === "a" ? "Shop" : "Mail",
              "Service",
              "change",
              "RPO not set, becomes 1 hour",
            ),
          ),
          effects: ["Mail misses this RPO at once"],
        }),
      "/recovery/objectives": {},
    });
    await p.getByLabel("Select Shop").check();
    await p.getByLabel("Select Mail").check();
    await p.getByRole("button", { name: /Set Objectives/ }).click();
    await p.getByLabel("RPO", { exact: true }).fill("1");
    await button(p, "Review Objectives").click();
    await step(p).getByText("Mail misses this RPO at once").waitFor();
    assert.equal(await step(p).getByText("becomes 1 hour").count(), 2);
    await shot(p, "objectives-review");
    assert.deepEqual(p.sent, []);
    await button(p, "Back").click();
    assert.equal(await p.getByLabel("RPO", { exact: true }).inputValue(), "1");
    await button(p, "Review Objectives").click();
    await button(p, "Save Objectives").click();
    await p.getByText("Objectives saved for 2 services.").waitFor();
    assert.equal(p.sent[0].body.items.length, 2);
    await p.close();
  },
);

await check("Start Run: what it replaces, then the plan's name", async () => {
  const p = await open("run", {
    "/recovery/plans/p1/run-preview": {
      version: 3,
      hash: "h",
      destructive: [
        {
          stepId: "db",
          title: "Restore Orders",
          replaces: "orders",
          rollback: false,
        },
      ],
      confirm: "Shop",
      needsApproval: true,
      canBreakGlass: false,
      frozen: false,
      frozenReason: "",
      problems: [],
      activeRun: "",
      environments: [],
      canRun: true,
      restores: [
        {
          stepId: "db",
          title: "Restore Orders",
          snapshot: "s",
          label: "Nightly, 02:00",
          problem: "",
        },
      ],
    },
    "/recovery/plans/p1/runs": { id: "run1" },
  });
  await p.getByLabel(/^Reason/).fill("Disk lost");
  await button(p, "Review Run").click();
  await step(p)
    .getByText(/Replaces orders with Nightly, 02:00/)
    .waitFor();
  assert.ok(await button(p, "Start Run").isDisabled());
  await shot(p, "run-review");
  await button(p, "Back").click();
  assert.equal(await p.getByLabel(/^Reason/).inputValue(), "Disk lost");
  await button(p, "Review Run").click();
  await p.getByLabel(/^Type Shop to Confirm/).fill("Shop");
  assert.deepEqual(p.sent, []);
  await button(p, "Start Run").click();
  await p.waitForFunction(() => location.hash.includes("run1"));
  assert.equal(p.sent[0].body.confirm, "Shop");
  assert.deepEqual(p.sent[0].body.snapshots, { db: "s" });
  await p.close();
});

await check("Start Drill: the target and its isolation", async () => {
  const p = await open("drill", {
    "/recovery/drill-targets": {
      targets: [
        {
          id: "t1",
          name: "Scratch",
          serverId: "s1",
          serverName: "edge",
          enabled: true,
          isolated: true,
          kind: "server",
        },
      ],
      drillTag: "drill",
      canManage: true,
      canDrill: true,
    },
    "/recovery/plans/p1/drill-preview": {
      version: 1,
      hash: "h",
      problems: [],
      isolation: ["No production tags"],
      restores: [],
      notSent: ["Mail the team"],
      environments: [],
      canDrill: true,
      activeDrill: "",
      notes: [],
      needsSignIn: false,
    },
    "/recovery/plans/p1/drills": { id: "run2" },
  });
  await p.getByLabel(/^Reason/).fill("Quarterly");
  await button(p, "Review Drill").click();
  await step(p).getByText("No production tags").waitFor();
  assert.ok((await step(p).textContent()).includes("Scratch"));
  await shot(p, "drill-review");
  assert.deepEqual(p.sent, []);
  await button(p, "Start Drill").click();
  await p.waitForFunction(() => location.hash.includes("run2"));
  assert.equal(p.sent[0].body.target, "t1");
  await p.close();
});

const mapping = {
  users: {},
  statuses: {},
  types: {},
  fields: {},
  milestones: "ignore",
  boardId: "",
  keepNumbers: false,
  attachments: false,
};
await check("Work import: the review shows the last check", async () => {
  const job = {
    id: "i1",
    projectKey: "OPS",
    source: "jira_csv",
    name: "Old tracker",
    state: "ready",
    message: "",
    mapping,
    checked: true,
    done: 0,
    total: 4,
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-01T00:00:00Z",
    report: {
      issues: 4,
      comments: 2,
      attachments: 0,
      links: 0,
      milestones: 0,
      users: null,
      statuses: null,
      types: null,
      fields: null,
      milestoneRefs: null,
      problems: null,
      sample: null,
      created: 0,
    },
  };
  const p = await open("imports", {
    "/work/imports": [job],
    "/work/imports/i1": job,
    "/work/principals": { people: [], groups: [] },
    "/work/statuses": [],
    "/work/issue-types": [],
    "/work/fields": [],
    "/work/projects/OPS/boards": [],
    "/work/imports/i1/run": { ...job, state: "done" },
  });
  await button(p, "Old tracker").click();
  await button(p, "Review Import").click();
  await step(p).getByText("4 Issues", { exact: true }).waitFor();
  await shot(p, "import-review");
  assert.deepEqual(p.sent, []);
  await button(p, "Run Import").click();
  await step(p).waitFor({ state: "detached" });
  assert.equal(p.sent[0].to, "POST /work/imports/i1/run");
  await p.close();
});

await browser.close();
if (errors.length) {
  failed++;
  console.error("Page errors:\n" + errors.join("\n"));
}
if (failed) process.exitCode = 1;
else console.log("All review step checks passed.");
