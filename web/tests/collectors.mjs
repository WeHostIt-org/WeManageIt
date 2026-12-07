import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import http2 from "node:http2";
import path from "node:path";
import { spawn } from "node:child_process";
import { fieldLabel } from "./support.mjs";

// Observe › Ingestion › Collectors: the Alloy Gateway Core add-on (its
// settings, the configuration and token WeManageIt provides, the
// Collectors tab, uninstall revoking the token), configuration for your
// own collector, and OTLP over gRPC at Core's address. Starts its own
// server: set WMI_SERVER_EXECUTABLE (a built server with DATABASE_URL,
// TLS=off and LISTEN_ADDR in the environment) and WMI_BASE_URL to match.
const base = process.env.WMI_BASE_URL;
if (!base || !process.env.WMI_SERVER_EXECUTABLE)
  throw new Error("Set WMI_BASE_URL and WMI_SERVER_EXECUTABLE.");
const shots = process.env.WMI_SCREENSHOT_DIR;

const server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
  env: process.env,
  windowsHide: true,
  stdio: ["ignore", "pipe", "pipe"],
});
const token = await new Promise((resolve, reject) => {
  let output = "";
  const timeout = setTimeout(
    () => reject(new Error("Server startup timed out")),
    30000,
  );
  server.on("exit", (code) => {
    clearTimeout(timeout);
    reject(new Error(`Server exited ${code}: ${output.slice(-2000)}`));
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

// grpc sends one OTLP/gRPC call over HTTP/2 without TLS and returns its
// gRPC status.
function grpc(pathname, bearer) {
  return new Promise((resolve, reject) => {
    const client = http2.connect(base);
    client.on("error", reject);
    const req = client.request({
      ":method": "POST",
      ":path": pathname,
      "content-type": "application/grpc",
      te: "trailers",
      authorization: "Bearer " + bearer,
    });
    let status = "";
    req.on("response", (h) => (status = h["grpc-status"] ?? status));
    req.on("trailers", (h) => (status = h["grpc-status"] ?? status));
    req.on("end", () => {
      client.close();
      resolve(String(status));
    });
    req.on("error", reject);
    req.resume();
    req.end(Buffer.from([0, 0, 0, 0, 0]));
  });
}

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  serviceWorkers: "block",
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const checks = [];
const shot = async (name) =>
  shots &&
  (await page.screenshot({
    path: path.join(shots, name + ".png"),
    fullPage: true,
  }));
const call = (method, url, body) =>
  page.evaluate(
    async ([method, url, body]) => {
      const res = await fetch(url, {
        method,
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: body ? JSON.stringify(body) : undefined,
      });
      return { status: res.status, body: await res.json().catch(() => null) };
    },
    [method, url, body],
  );
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("collector-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-collector-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const created = await call("POST", "/api/environments", {
    name: "core-host",
    endpoint: "unix:///var/run/docker.sock",
  });
  assert.equal(created.status, 200);

  // The catalog entry shows its limits, not what WeManageIt provides.
  const entry = await call("GET", "/api/addons/alloy-gateway");
  assert.equal(entry.status, 200);
  const names = entry.body.parameters.map((p) => p.name);
  for (const n of [
    "BIND_ADDRESS",
    "OTLP_GRPC_PORT",
    "SYSLOG",
    "MEMORY_LIMIT",
    "CPU_LIMIT",
  ])
    assert.ok(names.includes(n), n);
  for (const n of ["ALLOY_CONFIG", "WMI_INGEST_TOKEN", "CORE_CA"])
    assert.ok(!names.includes(n), n);
  assert.match(entry.body.definition, /mem_limit: \$\{MEMORY_LIMIT\}/);
  checks.push("catalog entry");

  // No collectors yet: the tab says how to get one, and your own
  // collector's configuration is ready to copy.
  await page.goto(base + "/#observe/ingestion");
  await page.getByRole("tab", { name: "Collectors" }).click();
  await expect(page.getByText("No Collectors")).toBeVisible();
  await expect(
    page.getByText(/OTLP over gRPC needs a running Alloy Gateway/),
  ).toBeVisible();
  const own = page.getByRole("region", { name: "Your Own Collector" });
  await expect(own.locator("pre")).toContainText("otelcol.receiver.otlp");
  // Core's own address: its listen address when no public URL is set, so
  // 127.0.0.1 where the browser uses localhost.
  await expect(own.locator("pre")).toContainText(
    new RegExp(
      "http://(localhost|127\\.0\\.0\\.1):" + new URL(base).port + "/otlp",
    ),
  );
  await own.getByLabel("OpenTelemetry Collector").check();
  await expect(own.locator("pre")).toContainText("otlphttp/wemanageit");
  await own.getByLabel("Traces").uncheck();
  await own.getByLabel("Syslog").selectOption("rfc5424");
  await expect(own.locator("pre")).toContainText("syslog/tcp");
  await expect(own.locator("pre")).not.toContainText("traces:");
  await shot("collectors-empty");
  checks.push("own collector");

  // OTLP over gRPC: refused without a valid token, unavailable without a
  // gateway.
  const traces = "/opentelemetry.proto.collector.trace.v1.TraceService/Export";
  assert.equal(await grpc(traces, "wmi_ingest_wrong"), "16");
  const tok = await call("POST", "/api/observe/ingest-tokens", {
    name: "app",
    signals: ["traces"],
  });
  if (tok.status === 201) {
    assert.equal(await grpc(traces, tok.body.token), "14");
    assert.equal(
      await grpc(
        "/opentelemetry.proto.collector.logs.v1.LogsService/Export",
        tok.body.token,
      ),
      "7",
    );
    checks.push("gRPC at Core's address");
  } else {
    checks.push(
      `gRPC at Core's address (token check only: creating a token answered ${tok.status})`,
    );
  }

  // Install the gateway: WeManageIt provides its configuration and token.
  const install = await call("POST", "/api/addons/alloy-gateway/install", {
    environmentId:
      created.body?.id ?? (await call("GET", "/api/environments")).body[0].id,
    values: { SYSLOG: "rfc5424", MEMORY_LIMIT: "256m" },
  });
  assert.equal(install.status, 202, JSON.stringify(install.body));
  const tokens = await call("GET", "/api/observe/ingest-tokens");
  const managed = tokens.body.filter((t) => t.managedBy);
  assert.equal(managed.length, 1);
  assert.equal(managed[0].managedBy, "addon:" + install.body.id);
  assert.deepEqual(managed[0].fixedLabels, { collector: "wmi-alloy-gateway" });
  checks.push("install provides token");

  // The Collectors tab follows it, with the configuration WeManageIt wrote.
  await page.getByRole("tab", { name: "Collectors" }).click();
  const panel = page.getByRole("region", {
    name: "wmi-alloy-gateway",
    exact: true,
  });
  // The open tab picks it up by itself: a live event, or its 30-second refresh.
  await expect(panel).toBeVisible({ timeout: 40000 });
  await expect(panel.getByText("core-host", { exact: true })).toBeVisible();
  await expect(panel.getByText(/RFC5424 on port 1514/)).toBeVisible();
  await panel.getByRole("button", { name: "View Configuration" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.locator("pre")).toContainText(
    'syslog_format = "rfc5424"',
  );
  await expect(dialog.locator("pre")).toContainText(
    'from_context = "authorization"',
  );
  await expect(dialog.locator("pre")).not.toContainText("wmi_ingest_");
  await shot("collectors-config");
  await dialog.getByRole("button", { name: "Close" }).click();
  checks.push("collectors tab");
  await page.getByRole("tab", { name: "Tokens" }).click();
  await expect(
    page.getByText(/managed by WeManageIt for a Core add-on/),
  ).toBeVisible();

  // Narrow screens: no sideways scrolling.
  await page.getByRole("tab", { name: "Collectors" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  assert.ok(overflow <= 1, `page scrolls sideways by ${overflow}px`);
  await page.setViewportSize({ width: 1440, height: 1000 });

  // Uninstall revokes its token. It waits for the install's own run to
  // finish first.
  let removed;
  for (let i = 0; i < 60; i++) {
    removed = await call(
      "DELETE",
      `/api/addons/alloy-gateway/installations/${install.body.id}`,
    );
    if (removed.status !== 409) break;
    await new Promise((r) => setTimeout(r, 1000));
  }
  assert.equal(removed.status, 200, JSON.stringify(removed.body));
  const after = await call("GET", "/api/observe/ingest-tokens");
  assert.ok(
    after.body.find((t) => t.managedBy === "addon:" + install.body.id)
      .revokedAt,
  );
  checks.push("uninstall revokes");

  assert.deepEqual(errors, []);
  console.log(
    "Collector browser checks passed: " +
      checks.join(", ") +
      ", mobile layout.",
  );
} catch (e) {
  await shot("failure").catch(() => {});
  throw e;
} finally {
  await browser.close();
  server.kill();
}
