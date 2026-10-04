import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import fs from "node:fs";
import https from "node:https";

// Use a fresh dedicated database/workspace. Optional executable mode starts the server itself.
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
    server.on("error", (error) => {
      clearTimeout(timeout);
      reject(error);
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
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1100 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function api(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  return r.json();
}
const navigation = () =>
  page.getByRole("navigation", { name: "Main navigation", exact: true });
const certificate = fs.readFileSync(process.env.WMI_FIXTURE_CERT, "utf8"),
  key = fs.readFileSync(process.env.WMI_FIXTURE_KEY, "utf8");
const containers = [
  {
    Id: "a".repeat(64),
    Names: ["/app-web-1"],
    Image: "nginx:alpine",
    State: "running",
    Status: "Up 2 hours (healthy)",
    Labels: {
      "com.docker.compose.project": "app",
      "com.docker.compose.service": "web",
    },
  },
  {
    Id: "b".repeat(64),
    Names: ["/app-migrate-1"],
    Image: "alpine:latest",
    State: "exited",
    Status: "Exited (0)",
    Labels: {
      "com.docker.compose.project": "app",
      "com.docker.compose.service": "migration",
    },
  },
  {
    Id: "c".repeat(64),
    Names: ["/imported-app-worker-1"],
    Image: "alpine:latest",
    State: "running",
    Status: "Up 1 hour",
    Labels: {
      "com.docker.compose.project": "imported-app",
      "com.docker.compose.service": "worker",
    },
  },
];
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  if (req.method !== "GET") {
    res.writeHead(405);
    res.end("{}");
    return;
  }
  const route = req.url.split("?")[0];
  if (route === "/version") res.end(JSON.stringify({ ApiVersion: "1.47" }));
  else if (route.endsWith("/info"))
    res.end(
      JSON.stringify({
        Name: "Compose fixture",
        ServerVersion: "27.1",
        OperatingSystem: "Linux fixture",
        NCPU: 4,
        MemTotal: 8589934592,
        Containers: 3,
        ContainersRunning: 2,
      }),
    );
  else if (route.endsWith("/containers/json"))
    res.end(JSON.stringify(containers));
  else {
    res.writeHead(404);
    res.end("{}");
  }
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page
    .getByLabel("Username", { exact: true })
    .fill("compose-browser-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-compose-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "A little more in control." })
    .waitFor();
  await api("/jobs/settings", "PUT", {
    concurrency: 2,
    timeoutMinutes: 5,
    paused: true,
  });
  await api("/environments", "POST", {
    name: "Production fixture",
    endpoint: `https://127.0.0.1:${engine.address().port}`,
    tags: ["production"],
    tls: { ca: certificate, certificate, key },
  });
  await page.reload();
  await navigation()
    .getByRole("button", { name: "Compose stacks", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Shared values", exact: true })
    .click();
  await page
    .getByLabel("Shared value name", { exact: true })
    .fill("PRODUCTION_DB_PASSWORD");
  await page
    .getByLabel("Shared value", { exact: true })
    .fill("browser-shared-secret");
  await page
    .getByRole("button", { name: "Save shared value", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Edit PRODUCTION_DB_PASSWORD", exact: true })
    .click();
  await expect(page.getByLabel("Shared value", { exact: true })).toHaveValue(
    "",
  );
  assert.ok(
    !JSON.stringify(await api("/stack-values")).includes(
      "browser-shared-secret",
    ),
  );
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await page.getByLabel("Project name", { exact: true }).fill("app");
  await page.getByLabel("Upload Compose files", { exact: true }).setInputFiles([
    {
      name: "compose.yaml",
      mimeType: "application/yaml",
      buffer: Buffer.from(
        "services:\n  web:\n    image: nginx:${APP_TAG}\n    environment:\n      PASSWORD: ${PASSWORD}\n",
      ),
    },
    {
      name: "production.yaml",
      mimeType: "application/yaml",
      buffer: Buffer.from("services:\n  web:\n    restart: unless-stopped\n"),
    },
  ]);
  await expect(
    page.getByLabel("Override 1 filename", { exact: true }),
  ).toHaveValue("production.yaml");
  await page
    .getByText("Environment and shared values", { exact: true })
    .click();
  await page
    .getByLabel("Stack .env contents", { exact: true })
    .fill("APP_TAG=alpine\nLOCAL=production");
  await page
    .getByLabel("Shared value bindings", { exact: true })
    .fill("PASSWORD=PRODUCTION_DB_PASSWORD");
  await page.getByText("CLI options and health", { exact: true }).click();
  await page
    .getByLabel("Deploy arguments", { exact: true })
    .fill("--pull=always");
  await page
    .getByLabel("Ignore services in health", { exact: true })
    .fill("migration");
  await page
    .getByRole("button", { name: "Save definition", exact: true })
    .click();
  await expect(
    page.getByText("Definition saved. Validate it before deploying.", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(
    page.locator(".stack-services").getByText("healthy", { exact: true }),
  ).toHaveCount(2);
  let [stack] = await api("/stacks");
  assert.equal(stack.configuration.files[0].name, "production.yaml");
  assert.equal(stack.configuration.bindings.PASSWORD, "PRODUCTION_DB_PASSWORD");
  await page.getByRole("button", { name: "Deploy web", exact: true }).click();
  const submitted = page.waitForResponse(
    (r) =>
      r.url().endsWith(`/stacks/${stack.id}/deploy`) &&
      r.request().method() === "POST",
  );
  await page
    .getByRole("button", { name: "Confirm deploy", exact: true })
    .click();
  const job = await (await submitted).json();
  await page.getByRole("dialog").waitFor();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await api(`/jobs/${job.id}/cancel`, "POST");
  await page
    .getByRole("button", { name: "Import project", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Select imported-app", exact: true })
    .click();
  await page
    .getByLabel("Compose YAML", { exact: true })
    .fill("services:\n  worker:\n    image: alpine:latest\n");
  await page.getByRole("button", { name: "Import stack", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Deploy worker", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: /^app Production fixture$/ }).click();
  await page.getByLabel("Compose source", { exact: true }).selectOption("host");
  await page
    .getByLabel("Host Compose files", { exact: true })
    .fill("/srv/app/compose.yaml");
  await page
    .getByRole("button", { name: "Save definition", exact: true })
    .click();
  await expect(page.getByRole("alert")).toContainText(
    "Host files require an agent or the local Docker socket",
  );
  // Reload abandons the deliberately rejected host edit; the saved editor bundle persists.
  await page.reload();
  await navigation()
    .getByRole("button", { name: "Compose stacks", exact: true })
    .click();
  await page.getByRole("button", { name: /^app Production fixture$/ }).click();
  await expect(
    page.getByLabel("Override 1 filename", { exact: true }),
  ).toHaveValue("production.yaml");
  await expect(
    page.getByRole("button", { name: "Deploy web", exact: true }),
  ).toBeVisible();
  if (process.env.WMI_SCREENSHOT_DIR) {
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "compose-stacks.png"),
      fullPage: true,
    });
    await page
      .locator(".stack-services")
      .screenshot({
        path: path.join(process.env.WMI_SCREENSHOT_DIR, "compose-services.png"),
      });
  }
  await page.setViewportSize({ width: 390, height: 844 });
  await page
    .getByRole("button", { name: "Open navigation", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Close navigation", exact: true })
    .click();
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
      path: path.join(
        process.env.WMI_SCREENSHOT_DIR,
        "compose-stacks-mobile.png",
      ),
      fullPage: true,
    });
  assert.deepEqual(errors, []);
  console.log(
    "Compose browser checks passed: shared secrets, upload, overrides, env/bindings, service health, service deployment, import, host restrictions, reload and mobile.",
  );
} finally {
  await browser.close();
  server?.kill();
  await new Promise((resolve) => engine.close(resolve));
}
