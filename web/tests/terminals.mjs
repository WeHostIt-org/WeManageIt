import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import path from "node:path";
import { fieldLabel, openPage } from "./support.mjs";

// Use a fresh dedicated database/workspace. The Docker fixture runs a local
// sh for exec sessions, so sh must be on PATH. Optional executable mode starts
// the server itself.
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

// Docker fixture: one running container and TTY exec sessions over the
// engine's upgrade handshake, backed by sh with a simulated terminal echo.
const execs = new Map();
let nextExec = 0;
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  const route = req.url.split("?")[0].replace(/^\/v1\.\d+/, "");
  let body = "";
  req.on("data", (chunk) => (body += chunk));
  req.on("end", () => {
    if (route === "/version") res.end(JSON.stringify({ ApiVersion: "1.47" }));
    else if (route === "/info")
      res.end(
        JSON.stringify({
          Name: "terminal-fixture",
          ServerVersion: "27.1",
          OperatingSystem: "Linux fixture",
          NCPU: 2,
          MemTotal: 4294967296,
          Containers: 1,
          ContainersRunning: 1,
        }),
      );
    else if (route === "/containers/json")
      res.end(
        JSON.stringify([
          {
            Id: "d".repeat(64),
            Names: ["/web-1"],
            Image: "nginx:alpine",
            State: "running",
            Status: "Up 5 minutes",
            Ports: [],
            Labels: {},
          },
        ]),
      );
    else if (/^\/containers\/[^/]+\/exec$/.test(route)) {
      const id = String(++nextExec);
      execs.set(id, { running: false, code: 0, command: JSON.parse(body).Cmd });
      res.writeHead(201);
      res.end(JSON.stringify({ Id: id }));
    } else if (/^\/exec\/[^/]+\/resize$/.test(route)) {
      res.end("{}");
    } else if (/^\/exec\/[^/]+\/json$/.test(route)) {
      const x = execs.get(route.split("/")[2]) || { running: false, code: -1 };
      res.end(JSON.stringify({ Running: x.running, ExitCode: x.code }));
    } else {
      res.writeHead(404);
      res.end('{"message":"not found"}');
    }
  });
});
engine.on("upgrade", (req, socket, head) => {
  const id = req.url.split("?")[0].split("/").at(-2);
  const x = execs.get(id);
  // The start options body precedes the raw stream.
  let skip = Number(req.headers["content-length"] || 0);
  socket.write(
    "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n",
  );
  const shell = spawn("sh", [], { stdio: ["pipe", "pipe", "pipe"] });
  x.running = true;
  const toTerminal = (data) =>
    socket.write(data.toString().replace(/\r?\n/g, "\r\n"));
  shell.stdout.on("data", toTerminal);
  shell.stderr.on("data", toTerminal);
  const input = (data) => {
    if (skip > 0) {
      const n = Math.min(skip, data.length);
      skip -= n;
      data = data.subarray(n);
    }
    if (!data.length) return;
    // Echo like a TTY and translate Enter (CR) for the pipe-backed shell.
    socket.write(data.toString().replace(/\r/g, "\r\n"));
    shell.stdin.write(data.toString().replace(/\r/g, "\n"));
  };
  if (head?.length) input(head);
  socket.on("data", input);
  socket.on("error", () => shell.kill());
  socket.on("close", () => shell.kill());
  shell.on("exit", (code) => {
    x.running = false;
    x.code = code ?? -1;
    socket.end();
  });
});
// Core keeps its terminal sessions attached, so closing the fixture
// engine ends its open connections too, or the test never exits.
const sockets = new Set();
engine.on("secureConnection", (socket) => {
  sockets.add(socket);
  socket.on("close", () => sockets.delete(socket));
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));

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
  return { status: r.status(), body: await r.json() };
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });
const screen = (p = page) => p.getByTestId("terminal").locator(".xterm-rows");
async function type(p, text) {
  await p.getByTestId("terminal").click();
  await p.keyboard.type(text);
  await p.keyboard.press("Enter");
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("terminals-browser-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-terminals-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  const env = await request("/environments", "POST", {
    name: "Terminal fixture",
    endpoint: `https://127.0.0.1:${engine.address().port}`,
    tags: [],
    tls: { ca: certificate, certificate, key },
  });
  assert.equal(env.status, 200, JSON.stringify(env.body));
  assert.equal(
    (
      await request("/users", "POST", {
        username: "terminals-browser-viewer",
        password: "browser-terminals-viewer-2026",
        role: "viewer",
      })
    ).status,
    201,
  );
  await page.reload();

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page.getByRole("button", { name: /^Infrastructure/ }).click();
  // Open a container terminal from the Containers page.
  await openPage(page, "Containers");
  await page
    .getByRole("button", { name: /^More actions for / })
    .first()
    .click();
  await page.getByRole("menuitem", { name: "Open terminal" }).click();
  await expect(page.getByRole("heading", { name: "Terminals" })).toBeVisible();
  await expect(page.getByRole("status")).toHaveText("Connected", {
    timeout: 20000,
  });
  const sessions = page.getByRole("complementary", {
    name: "Terminal sessions",
  });
  await expect(sessions).toContainText("web-1");
  await expect(sessions).toContainText("1 attached");
  await type(page, "echo browser-$((20+22))");
  await expect(screen()).toContainText("browser-42", { timeout: 15000 });
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "terminals.png"),
    });

  // Sessions survive reloads; the scrollback is replayed.
  await page.reload();
  await openPage(page, "Terminals");
  await expect(page.getByRole("status")).toHaveText("Connected", {
    timeout: 20000,
  });
  await expect(screen()).toContainText("browser-42");

  // A second administrator session shares the same terminal.
  const second = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const other = await second.newPage();
  other.on("pageerror", (e) => errors.push(e.message));
  await other.goto(base);
  await other
    .getByLabel(fieldLabel("Username"))
    .fill("terminals-browser-admin");
  await other
    .getByLabel(fieldLabel("Password"))
    .fill("browser-terminals-password-2026");
  await other.getByRole("button", { name: "Sign In", exact: true }).click();
  await openPage(other, "Terminals");
  await expect(other.getByRole("status")).toHaveText("Connected", {
    timeout: 20000,
  });
  await expect(screen(other)).toContainText("browser-42");
  await type(other, "echo from-second-viewer");
  await expect(screen()).toContainText("from-second-viewer", {
    timeout: 15000,
  });
  await expect(sessions).toContainText("2 attached", { timeout: 10000 });
  await second.close();

  // Programmatic execution in the same session.
  const list = await request("/terminals");
  const id = list.body[0].id;
  const executed = await request(`/terminals/${id}/execute`, "POST", {
    command: "echo api-$((1+1))",
  });
  assert.equal(executed.status, 200);
  assert.equal(executed.body.output, "api-2\n");
  assert.equal(executed.body.exitCode, 0);
  await expect(screen()).toContainText("api-2");

  // Ending the shell ends the session for everyone.
  await type(page, "exit 3");
  await expect(screen()).toContainText("Session ended with exit code 3", {
    timeout: 15000,
  });
  await expect(page.getByRole("status")).toHaveText("Session ended");
  await expect(sessions).toContainText("exited 3", { timeout: 10000 });
  await page.getByRole("button", { name: "Remove" }).click();
  await page.getByRole("button", { name: "Close terminal" }).last().click();
  await expect(sessions).toContainText("No open terminals.");

  // New terminal dialog: server shells need an agent.
  await page.getByRole("button", { name: "New terminal" }).first().click();
  const dialog = page.locator("dialog", { hasText: "New terminal" });
  await expect(
    dialog.getByRole("radio", { name: "On the Server", exact: true }),
  ).toBeDisabled();
  await expect(dialog).toContainText("Server shells need an agent-managed");
  await dialog.getByLabel(fieldLabel("Container")).selectOption("web-1");
  await dialog.getByLabel("Name").fill("maintenance");
  await dialog.getByLabel("Shell").fill("/bin/sh");
  await dialog.getByRole("menuitem", { name: "Open terminal" }).click();
  await expect(sessions).toContainText("maintenance");
  await expect(page.locator(".terminal-toolbar")).toContainText("/bin/sh");
  await expect(page.getByRole("status")).toHaveText("Connected", {
    timeout: 20000,
  });

  // Settings: disabling container terminals closes them and blocks new ones.
  await page.getByRole("button", { name: "Terminal settings" }).click();
  const settings = page.locator("dialog", { hasText: "Terminal settings" });
  await settings.getByLabel("Allow container terminals").uncheck();
  await settings.getByLabel("Idle timeout (minutes)").fill("120");
  await settings.getByRole("button", { name: "Save settings" }).click();
  await expect(sessions).toContainText("No open terminals.");
  await openPage(page, "Containers");
  await page
    .getByRole("button", { name: /^More actions for / })
    .first()
    .click();
  await page.getByRole("menuitem", { name: "Open terminal" }).click();
  await expect(page.getByRole("alert")).toContainText(
    "disabled container terminals",
  );
  assert.equal(
    (
      await request("/terminals/settings", "PUT", {
        serverEnabled: true,
        containerEnabled: true,
        defaultShell: "",
        idleMinutes: 120,
      })
    ).status,
    200,
  );

  // Viewers cannot see or use terminals.
  const viewerContext = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer
    .getByLabel(fieldLabel("Username"))
    .fill("terminals-browser-viewer");
  await viewer
    .getByLabel(fieldLabel("Password"))
    .fill("browser-terminals-viewer-2026");
  await viewer.getByRole("button", { name: "Sign In", exact: true }).click();
  await navigation(viewer).waitFor();
  await expect(
    navigation(viewer).getByRole("button", { name: "Terminals", exact: true }),
  ).toHaveCount(0);
  await openPage(viewer, "Containers");
  await expect(viewer.getByText("web-1")).toBeVisible();
  await expect(
    viewer.getByRole("menuitem", { name: "Open terminal" }),
  ).toHaveCount(0);
  assert.equal(
    (await request("/terminals", "GET", undefined, viewerContext)).status,
    403,
  );
  await viewerContext.close();

  // Mobile layout.
  await openPage(page, "Containers");
  await page
    .getByRole("button", { name: /^More actions for / })
    .first()
    .click();
  await page.getByRole("menuitem", { name: "Open terminal" }).click();
  await expect(page.getByRole("status")).toHaveText("Connected", {
    timeout: 20000,
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 1,
  );
  await type(page, "echo narrow-screen");
  await expect(screen()).toContainText("narrow-screen", { timeout: 15000 });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "terminals-mobile.png"),
      fullPage: true,
    });
  assert.deepEqual(errors, []);
  console.log(
    "Terminal browser checks passed: container terminal from Containers, typing and output in xterm.js, reconnect with scrollback after reload, shared session between two administrators, API command execution, exit status, new-terminal dialog, settings disabling container terminals, viewer restrictions and mobile layout.",
  );
} finally {
  await browser.close();
  engine.close();
  for (const socket of sockets) socket.destroy();
  server?.kill();
}
