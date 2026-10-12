import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import path from "node:path";

// Use a fresh dedicated database/workspace. WMI_FIXTURE_CERT/KEY serve a fake
// Kubernetes API over HTTPS. Optional executable mode starts the server.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: process.env,
    windowsHide: true,
    stdio: ["ignore", "pipe", "pipe"],
  });
  token = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(
      () => reject(new Error("Server startup timed out")),
      30000,
    );
    server.on("exit", (code) => {
      clearTimeout(timeout);
      reject(new Error(`Server exited ${code}`));
    });
    server.stderr.on("data", (data) => {
      output += data;
      const match = output.match(
        /setup token \(required only once\): ([a-f0-9]+)/,
      );
      if (match && output.includes("listening")) {
        clearTimeout(timeout);
        resolve(match[1]);
      }
    });
  });
}
if (!token) throw new Error("Set WMI_SETUP_TOKEN or WMI_SERVER_EXECUTABLE");
const certificate = fs.readFileSync(process.env.WMI_FIXTURE_CERT, "utf8"),
  key = fs.readFileSync(process.env.WMI_FIXTURE_KEY, "utf8");

const cluster = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  if (req.headers.authorization !== "Bearer cluster-token") {
    res.writeHead(401);
    res.end('{"message":"Unauthorized"}');
    return;
  }
  const route = req.url.split("?")[0];
  const body = {
    "/version": { gitVersion: "v1.31.1", platform: "linux/amd64" },
    "/api/v1/nodes": {
      items: [
        {
          metadata: {
            name: "cp-1",
            labels: { "node-role.kubernetes.io/control-plane": "" },
          },
          status: {
            capacity: { cpu: "4", memory: "8Gi" },
            conditions: [{ type: "Ready", status: "True" }],
            nodeInfo: {
              kubeletVersion: "v1.31.1",
              osImage: "Ubuntu 24.04",
              architecture: "amd64",
              containerRuntimeVersion: "containerd://1.7.20",
            },
          },
        },
        {
          metadata: { name: "worker-1", labels: {} },
          status: {
            capacity: { cpu: "8", memory: "16Gi" },
            conditions: [{ type: "Ready", status: "False" }],
            nodeInfo: { kubeletVersion: "v1.31.1" },
          },
        },
      ],
    },
    "/api/v1/namespaces": {
      items: ["default", "kube-system", "shop"].map((name) => ({
        metadata: { name },
      })),
    },
    "/api/v1/pods": {
      metadata: {},
      items: [
        { status: { phase: "Running" } },
        { status: { phase: "Running" } },
        { status: { phase: "Pending" } },
      ],
    },
  }[route];
  res.writeHead(body ? 200 : 404);
  res.end(JSON.stringify(body ?? {}));
});
await new Promise((resolve) => cluster.listen(0, "127.0.0.1", resolve));
const apiURL = `https://127.0.0.1:${cluster.address().port}`;
const caData = Buffer.from(certificate).toString("base64");
const kubeconfig = `apiVersion: v1
kind: Config
current-context: shop
clusters:
- name: c
  cluster:
    server: ${apiURL}
    certificate-authority-data: ${caData}
users:
- name: reader
  user:
    token: cluster-token
- name: eks
  user:
    exec:
      command: aws
contexts:
- name: shop
  context: {cluster: c, user: reader}
- name: eks-prod
  context: {cluster: c, user: eks}
`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function request(route, method = "GET", data, ctx = context) {
  const r = await ctx.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), text: await r.text() };
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel("Username", { exact: true }).fill("connections-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-connections-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  for (const body of [
    {
      name: "local",
      endpoint: "unix:///var/run/docker.sock",
      tags: [],
    },
  ])
    assert.equal((await request("/environments", "POST", body)).status, 200);
  assert.equal(
    (
      await request("/users", "POST", {
        username: "connections-viewer",
        password: "browser-connections-viewer-2026",
        role: "viewer",
      })
    ).status,
    201,
  );
  await page.reload();
  await expect(
    navigation().getByRole("button", { name: "Kubernetes", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page.getByRole("button", { name: /^Infrastructure/ }).click();
  await navigation()
    .getByRole("button", { name: /^Environments/ })
    .click();

  // Connect a cluster with its API address, CA and a token.
  await page
    .getByRole("button", { name: "Connect environment" })
    .first()
    .click();
  const form = page.locator("dialog", { hasText: "Connect an environment" });
  await form.getByLabel("Kubernetes API").check();
  await form.getByLabel("Environment name").fill("staging");
  await form.getByLabel("Kubernetes API server").fill(apiURL);
  await form.getByLabel("Cluster CA certificate (PEM)").fill(certificate);
  await form
    .getByRole("textbox", { name: "Bearer token" })
    .fill("cluster-token");
  await form.getByRole("button", { name: "Save environment" }).click();
  await expect(form).toHaveCount(0);
  const staging = page.locator("article", { hasText: "staging" });
  await expect(staging).toContainText("Kubernetes cluster");
  await expect(staging).toContainText("2 pods running", { timeout: 20000 });
  await expect(staging).toContainText("12 CPUs");

  // Import a kubeconfig: plugin contexts are explained and cannot be chosen.
  await page
    .getByRole("button", { name: "Connect environment" })
    .first()
    .click();
  await form.getByLabel("Import kubeconfig").check();
  await form.getByLabel("Kubeconfig", { exact: true }).fill(kubeconfig);
  await form.getByRole("button", { name: "Read contexts" }).click();
  await expect(form.getByLabel(/eks-prod/)).toBeDisabled();
  await expect(form).toContainText("exec or auth-provider plugin");
  await expect(form.getByLabel(/^shop/)).toBeChecked();
  await form.getByLabel("Environment name").fill("shop-prod");
  await form.getByRole("button", { name: "Import cluster" }).click();
  await expect(form).toHaveCount(0);
  await expect(page.locator("article", { hasText: "shop-prod" })).toContainText(
    "Kubernetes cluster",
  );
  const listed = await request("/environments");
  assert.ok(!listed.text.includes("cluster-token"));

  // The cluster overview.
  await page
    .locator("article", { hasText: "shop-prod" })
    .getByRole("button", { name: "View cluster" })
    .click();
  await expect(
    page.getByRole("heading", { name: "shop-prod", exact: true }),
  ).toBeVisible();
  const summary = page.getByLabel("Cluster summary");
  await expect(summary).toContainText("v1.31.1");
  await expect(summary).toContainText("1 / 2");
  await expect(summary).toContainText("2 running · 1 pending");
  const nodes = page.getByRole("table", { name: "Nodes" });
  await expect(nodes).toContainText("cp-1");
  await expect(nodes).toContainText("control-plane");
  await expect(nodes).toContainText("Not ready");
  await expect(nodes).toContainText("4 CPU · 8.0 GiB");
  await expect(page.getByLabel("Namespaces")).toContainText("kube-system");
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "kubernetes.png"),
      fullPage: true,
    });

  // Docker pages only offer Docker environments.
  await navigation()
    .getByRole("button", { name: "Containers", exact: true })
    .click();
  const options = await page
    .getByLabel("Environment", { exact: true })
    .locator("option")
    .allTextContents();
  assert.deepEqual(options, ["local"]);

  // Viewers see clusters but cannot connect them.
  const viewerContext = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer
    .getByLabel("Username", { exact: true })
    .fill("connections-viewer");
  await viewer
    .getByLabel("Password", { exact: true })
    .fill("browser-connections-viewer-2026");
  await viewer.getByRole("button", { name: "Sign in", exact: true }).click();
  await viewer.getByRole("button", { name: /Workspace area:/ }).click();
  await viewer.getByRole("button", { name: /^Infrastructure/ }).click();
  await navigation(viewer)
    .getByRole("button", { name: "Kubernetes", exact: true })
    .click();
  await expect(viewer.getByLabel("Cluster summary")).toContainText("v1.31.1");
  assert.equal(
    (
      await request(
        "/kubeconfig/contexts",
        "POST",
        { kubeconfig },
        viewerContext,
      )
    ).status,
    403,
  );
  await viewerContext.close();

  await navigation()
    .getByRole("button", { name: "Kubernetes", exact: true })
    .click();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 1,
  );
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "kubernetes-mobile.png"),
      fullPage: true,
    });
  assert.deepEqual(errors, []);
  console.log(
    "Connection browser checks passed: Kubernetes token connection, kubeconfig import with unusable contexts explained, credentials never listed, cluster overview, Docker pages excluding clusters, viewer access and mobile layout.",
  );
} finally {
  await browser.close();
  cluster.close();
  server?.kill();
}
