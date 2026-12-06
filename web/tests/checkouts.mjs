import { chromium, expect } from "@playwright/test";
import { spawn, spawnSync } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import https from "node:https";
import os from "node:os";
import path from "node:path";
import { fieldLabel, openPage } from "./support.mjs";

// Use a fresh dedicated database/workspace. Needs git and sh on PATH,
// WMI_AGENT_EXECUTABLE (cmd/agent) and WMI_FIXTURE_CERT/KEY (127.0.0.1).
// A TLS proxy fronts Core so the real agent can enroll; a private repository
// is served over HTTPS by git http-backend.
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
const work = fs.mkdtempSync(path.join(os.tmpdir(), "wmi-checkouts-"));

// A private repository with a build script.
const source = path.join(work, "source"),
  bare = path.join(work, "tools.git");
fs.mkdirSync(path.join(source, "scripts"), { recursive: true });
const gitEnv = {
  ...process.env,
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_CONFIG_GLOBAL: path.join(work, "empty"),
};
const git = (...args) => {
  const r = spawnSync("git", args, { cwd: source, env: gitEnv });
  if (r.status !== 0) throw new Error(`git ${args}: ${r.stderr}`);
  return String(r.stdout).trim();
};
git("init", "-b", "main");
git("config", "user.name", "Test");
git("config", "user.email", "test@example.invalid");
fs.writeFileSync(
  path.join(source, "scripts", "build.sh"),
  'echo "building $1 for $TARGET"\nmkdir -p out && echo ok > out/app\n',
);
fs.writeFileSync(path.join(source, "README.md"), "tools\n");
git("add", ".");
git("commit", "-m", "initial");
git("clone", "--bare", source, bare);
const first = git("rev-parse", "HEAD");

// git http-backend as CGI, behind Basic authentication.
const gitServer = https.createServer({ key, cert: certificate }, (req, res) => {
  const auth = Buffer.from(
    (req.headers.authorization || "").replace(/^Basic /, ""),
    "base64",
  ).toString();
  if (auth !== "reader:private-token") {
    res.writeHead(401, { "WWW-Authenticate": 'Basic realm="git"' });
    return res.end();
  }
  const url = new URL(req.url, "https://git");
  const cgi = spawn("git", ["http-backend"], {
    env: {
      ...gitEnv,
      GIT_PROJECT_ROOT: work,
      GIT_HTTP_EXPORT_ALL: "1",
      REQUEST_METHOD: req.method,
      PATH_INFO: decodeURIComponent(url.pathname),
      QUERY_STRING: url.search.slice(1),
      CONTENT_TYPE: req.headers["content-type"] || "",
      CONTENT_LENGTH: req.headers["content-length"] || "",
      HTTP_CONTENT_ENCODING: req.headers["content-encoding"] || "",
      GIT_PROTOCOL: req.headers["git-protocol"] || "",
      REMOTE_USER: "reader",
      REMOTE_ADDR: "127.0.0.1",
    },
  });
  req.pipe(cgi.stdin);
  let head = Buffer.alloc(0),
    started = false;
  cgi.stdout.on("data", (chunk) => {
    if (started) return res.write(chunk);
    head = Buffer.concat([head, chunk]);
    const end = head.indexOf("\r\n\r\n");
    if (end < 0) return;
    started = true;
    let status = 200;
    const headers = {};
    for (const line of head.slice(0, end).toString().split("\r\n")) {
      const [name, ...rest] = line.split(":");
      const value = rest.join(":").trim();
      if (name.toLowerCase() === "status") status = parseInt(value, 10);
      else headers[name] = value;
    }
    res.writeHead(status, headers);
    res.write(head.slice(end + 4));
  });
  cgi.stdout.on("end", () => res.end());
});
await new Promise((resolve) => gitServer.listen(0, "127.0.0.1", resolve));
const gitURL = `https://127.0.0.1:${gitServer.address().port}`;

// TLS in front of Core for the agent, which only connects to HTTPS.
const core = new URL(base);
const proxy = https.createServer({ key, cert: certificate }, (req, res) => {
  const upstream = http.request(
    {
      host: core.hostname,
      port: core.port,
      method: req.method,
      path: req.url,
      headers: { ...req.headers, host: core.host },
    },
    (r) => {
      res.writeHead(r.statusCode, r.headers);
      r.pipe(res);
    },
  );
  upstream.on("error", () => res.destroy());
  req.pipe(upstream);
});
await new Promise((resolve) => proxy.listen(0, "127.0.0.1", resolve));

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
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), text: await r.text() };
}
const navigation = () =>
  page.getByRole("navigation", { name: "Main navigation", exact: true });
let agent;
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("checkout-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-checkouts-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();

  // Enroll a real agent with checkouts enabled.
  const enrollment = JSON.parse(
    (
      await request("/agent-keys", "POST", {
        name: "builders",
        days: 1,
        maxUses: 1,
        tags: ["build"],
        // Servers from other keys wait for an administrator's approval.
        autoApprove: true,
      })
    ).text,
  );
  fs.writeFileSync(path.join(work, "key"), enrollment.key);
  fs.writeFileSync(path.join(work, "ca.pem"), certificate);
  const checkouts = path.join(work, "checkouts");
  agent = spawn(
    process.env.WMI_AGENT_EXECUTABLE,
    [
      `-core=https://127.0.0.1:${proxy.address().port}`,
      `-ca=${path.join(work, "ca.pem")}`,
      `-key-file=${path.join(work, "key")}`,
      `-identity=${path.join(work, "identity.json")}`,
      `-socket=${path.join(work, "docker.sock")}`,
      `-checkouts=${checkouts}`,
      "-name=builder-01",
    ],
    { windowsHide: true, stdio: ["ignore", "ignore", "pipe"] },
  );
  let agentLog = "";
  agent.stderr.on("data", (d) => (agentLog += d));
  for (let i = 0; i < 100; i++) {
    const servers = JSON.parse((await request("/agents")).text);
    if (servers.some((s) => s.online)) break;
    if (i === 99) throw new Error("Agent did not enroll: " + agentLog);
    await new Promise((r) => setTimeout(r, 200));
  }
  const account = JSON.parse(
    (
      await request("/git/accounts", "POST", {
        name: "fixture",
        address: gitURL,
        username: "reader",
        token: "private-token",
        ca: certificate,
      })
    ).text,
  );
  assert.equal(
    (
      await request("/git/repositories", "POST", {
        name: "ops-tools",
        url: gitURL + "/tools.git",
        provider: "generic",
        accountId: account.id,
        branch: "main",
      })
    ).status,
    200,
  );
  await page.reload();

  // Create a checkout.
  await openPage(page, "Checkouts");
  await expect(page.getByText("Nothing checked out yet")).toBeVisible();
  await page.getByRole("button", { name: "New checkout" }).first().click();
  const form = page.locator("dialog", { hasText: "New checkout" });
  await form.getByLabel(fieldLabel("Name")).fill("tools");
  await expect(form.getByLabel("Git repository")).toContainText("ops-tools");
  await expect(form.getByLabel("Runs on")).toContainText("builder-01");
  await form
    .getByLabel("On-clone script")
    .fill('echo "cloned $WMI_REPOSITORY at $WMI_COMMIT"');
  await form.getByLabel("Saved command").fill("sh scripts/build.sh release");
  await form.getByLabel("Variables").fill("bad line");
  await form.getByRole("button", { name: "Save checkout" }).click();
  await expect(form).toContainText("Write variables as NAME=value");
  await form.getByLabel("Variables").fill("TARGET=linux");
  await form.getByRole("button", { name: "Save checkout" }).click();
  await expect(form).toHaveCount(0);
  const card = page.getByRole("article", { name: "tools" });
  await expect(card).toContainText("ops-tools → builder-01");
  await expect(card).toContainText("Not pulled");

  // Clone, then run the saved command.
  const output = page.getByLabel("Execution output");
  await card.getByRole("button", { name: "Clone" }).click();
  await expect(output).toContainText(`cloned ops-tools at ${first}`, {
    timeout: 30000,
  });
  await expect(output).toContainText(
    `Cloned ops-tools at ${first.slice(0, 12)}`,
  );
  await page.getByRole("button", { name: "Close dialog" }).click();
  await expect(card).toContainText("Checked out");
  await expect(card).toContainText(first.slice(0, 12));
  assert.ok(fs.existsSync(path.join(checkouts, "tools", "README.md")));

  await card.getByRole("button", { name: "Run…" }).click();
  const run = page.locator("dialog", { hasText: "Run in tools" });
  await expect(run.getByLabel("Command")).toHaveValue(
    "sh scripts/build.sh release",
  );
  await run.getByRole("button", { name: "Run command" }).click();
  await expect(output).toContainText("building release for linux", {
    timeout: 30000,
  });
  await page.getByRole("button", { name: "Close dialog" }).click();
  assert.equal(
    fs.readFileSync(path.join(checkouts, "tools", "out", "app"), "utf8"),
    "ok\n",
  );

  // Pull a new commit: the build output stays.
  fs.writeFileSync(path.join(source, "CHANGELOG.md"), "v2\n");
  git("add", ".");
  git("commit", "-m", "second");
  git("push", "--force", bare, "main");
  const second = git("rev-parse", "HEAD");
  await card.getByRole("button", { name: "Pull" }).click();
  await expect(output).toContainText(
    `from ${first.slice(0, 12)} to ${second.slice(0, 12)}`,
    { timeout: 30000 },
  );
  await page.getByRole("button", { name: "Close dialog" }).click();
  assert.ok(fs.existsSync(path.join(checkouts, "tools", "out", "app")));

  // Procedures can pull and run checkouts.
  await openPage(page, "Procedures");
  await page.getByRole("button", { name: "Create Procedure" }).first().click();
  const procedure = page.locator("dialog", { hasText: "Create Procedure" });
  await procedure
    .getByLabel(fieldLabel("Action 1.1"))
    .selectOption("checkout.pull");
  await expect(procedure).toContainText("tools · builder-01");
  await procedure.getByRole("button", { name: "Close dialog" }).click();

  // Remove from the server, then delete.
  await openPage(page, "Checkouts");
  await card.getByRole("button", { name: "Remove from Server" }).click();
  await page
    .locator("dialog", { hasText: "Remove tools from builder-01?" })
    .getByRole("button", { name: "Remove from Server" })
    .click();
  await expect(output).toContainText("Removed", { timeout: 30000 });
  await page.getByRole("button", { name: "Close dialog" }).click();
  assert.ok(!fs.existsSync(path.join(checkouts, "tools")));
  await expect(card).toContainText("Not pulled");
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "checkouts.png"),
      fullPage: true,
    });
  await page.setViewportSize({ width: 390, height: 844 });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "checkouts-mobile.png"),
      fullPage: true,
    });
  await page.setViewportSize({ width: 1440, height: 1000 });
  await card.getByRole("button", { name: "Delete" }).click();
  await page
    .locator("dialog", { hasText: "Delete tools?" })
    .getByRole("button", { name: "Delete" })
    .click();
  await expect(page.getByText("Nothing checked out yet")).toBeVisible();
  assert.deepEqual(errors, []);
  console.log(
    "Checkout browser checks passed: a real agent behind TLS, a private repository over HTTPS, create with variable validation, clone with the on-clone script, the saved command, pull keeping build output, Procedure actions, removal from the server, deletion and the mobile layout.",
  );
} finally {
  await browser.close();
  agent?.kill();
  gitServer.close();
  proxy.close();
  server?.kill();
}
