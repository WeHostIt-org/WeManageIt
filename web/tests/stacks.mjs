import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import fs from "node:fs";
import https from "node:https";
import { fieldLabel, openArea, createWorkspace } from "./support.mjs";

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
// go opens a page, switching to its workspace area when its navigation
// is not showing; entries may carry a count badge.
const areaOf = {
  "Shared Configuration": "Integrations",
  "Compose Stacks": "Infrastructure",
  Containers: "Infrastructure",
};
async function go(name) {
  const button = page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: new RegExp("^" + name + "( \\d+)?$") });
  if (!(await button.isVisible())) {
    await openArea(page, areaOf[name]);
  }
  await button.click();
}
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
    res.end(
      JSON.stringify(
        containers.map((container) => ({ ...container, Ports: [] })),
      ),
    );
  // The container review asks whether the image is already on the Server.
  else if (
    decodeURIComponent(route).replace(/^\/v1\.\d+/, "") ===
    "/images/nginx:alpine/json"
  )
    res.end(JSON.stringify({ Id: "sha256:" + "d".repeat(64) }));
  else {
    res.writeHead(404);
    res.end("{}");
  }
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("compose-browser-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-compose-password-2026");
  await createWorkspace(page);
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
  await go("Shared Configuration");
  await page
    .getByLabel(fieldLabel("Shared value name"))
    .fill("PRODUCTION_DB_PASSWORD");
  await page
    .getByLabel(fieldLabel("Shared value"))
    .fill("browser-shared-secret");
  await page
    .getByRole("button", { name: "Save Shared Value", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Edit PRODUCTION_DB_PASSWORD", exact: true })
    .click();
  await expect(page.getByLabel(fieldLabel("Shared value"))).toHaveValue("");
  assert.ok(
    !JSON.stringify(await api("/stack-values")).includes(
      "browser-shared-secret",
    ),
  );
  await page
    .getByRole("button", { name: "New Value", exact: true })
    .first()
    .click();
  await page.getByLabel(fieldLabel("Shared value name")).fill("APP_REGION");
  await page.getByLabel(fieldLabel("Value type")).selectOption("variable");
  await page.getByLabel(fieldLabel("Shared value")).fill("ca-central");
  await page
    .getByRole("button", { name: "Save Shared Value", exact: true })
    .click();
  await expect(page.getByText("ca-central", { exact: true })).toBeVisible();
  await go("Compose Stacks");
  await page
    .getByRole("button", { name: "Shared Values", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Edit APP_REGION", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  // The page opens on the list; New Compose Stack opens the editor.
  await expect(page.getByLabel(fieldLabel("Compose YAML"))).toHaveCount(0);
  await page
    .getByRole("button", { name: "New Compose Stack", exact: true })
    .click();
  await page.getByLabel(fieldLabel("Project name")).fill("app");
  await page.getByLabel(fieldLabel("Upload Compose files")).setInputFiles([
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
  await expect(page.getByLabel(fieldLabel("Override 1 filename"))).toHaveValue(
    "production.yaml",
  );
  // The script editor takes keys rather than a value.
  await page.getByRole("textbox", { name: "Stack .env contents" }).focus();
  await page.keyboard.press("Control+A");
  await page.keyboard.insertText("APP_TAG=alpine\nLOCAL=production");
  await page
    .getByLabel(fieldLabel("Shared value bindings"))
    .fill("PASSWORD=PRODUCTION_DB_PASSWORD");
  await page.getByLabel(fieldLabel("Deploy arguments")).fill("--pull=always");
  await page
    .getByLabel(fieldLabel("Ignore services in health"))
    .fill("migration");
  await page
    .getByRole("button", { name: "Save Definition", exact: true })
    .click();
  await expect(
    page.getByText("Definition saved. Validate it before deploying.", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(
    page.locator(".stack-services").getByText("Healthy", { exact: true }),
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
    .getByRole("button", { name: "Not Managed Yet", exact: true })
    .first()
    .click();
  await page
    .getByRole("button", {
      name: "Supply a definition for imported-app",
      exact: true,
    })
    .click();
  await page
    .getByLabel(fieldLabel("Compose YAML"))
    .fill("services:\n  worker:\n    image: alpine:latest\n");
  await page
    .getByRole("button", { name: "Import Stack", exact: true })
    .first()
    .click();
  await expect(
    page.getByRole("button", { name: "Deploy worker", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("button", { name: /^app Production fixture( |$)/ })
    .click();
  await page.getByLabel(fieldLabel("Compose source")).selectOption("host");
  await page
    .getByLabel(fieldLabel("Host Compose files"))
    .fill("/srv/app/compose.yaml");
  await page
    .getByRole("button", { name: "Save Definition", exact: true })
    .click();
  await expect(
    page.getByRole("alert").filter({
      hasText: "Host files require an agent or the local Docker socket",
    }),
  ).toBeVisible();
  // A Git Stack takes its files from a saved repository; this fixture's
  // engine is a remote Docker connection, which cannot hold its project
  // directory, so saving is refused there.
  await api("/git/repositories", "POST", {
    name: "blog",
    url: "https://git.example.org/team/blog.git",
    provider: "gitlab",
    branch: "main",
  });
  await page.reload();
  await go("Compose Stacks");
  await page
    .getByRole("button", { name: "New Compose Stack", exact: true })
    .first()
    .click();
  const index = page.getByRole("navigation", { name: "Stack settings" });
  for (const section of [
    "Source",
    "Compose Files",
    "Environment",
    "Links",
    "Webhooks",
    "Extra Args",
    "Deploy Steps",
  ])
    if (section !== "Webhooks")
      await expect(
        index.getByRole("button", { name: section, exact: true }),
      ).toBeVisible();
  await page.getByLabel(fieldLabel("Project name")).fill("blog");
  await page.getByLabel(fieldLabel("Compose source")).selectOption("git");
  await expect(
    index.getByRole("button", { name: "Webhooks", exact: true }),
  ).toBeVisible();
  await page
    .getByLabel(fieldLabel("Repository"))
    .selectOption({ label: "blog" });
  await page.getByLabel(fieldLabel("Run directory")).fill("deploy");
  await page
    .getByLabel(fieldLabel("File paths"))
    .fill("compose.yaml\ncompose.prod.yaml");
  await page
    .getByRole("button", { name: "Add Env File", exact: true })
    .first()
    .click();
  await page.getByLabel(fieldLabel("Env file 1")).fill("common.env");
  await page.getByText("Webhook enabled", { exact: true }).click();
  await page
    .getByRole("button", { name: "Save Definition", exact: true })
    .click();
  await expect(
    page.getByRole("alert").filter({
      hasText:
        "Git Stacks need a server running the agent, or Core's local engine socket",
    }),
  ).toBeVisible();
  assert.equal(
    (await api("/stacks")).filter((s) => s.name === "blog").length,
    0,
  );
  // A Git Stack on Core's local engine has an Info tab. Its repository
  // answers nothing here, so the fetch fails with Git's error, never with
  // credentials.
  const local = await api("/environments", "POST", {
    name: "Local engine",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  const unreachable = await api("/git/repositories", "POST", {
    name: "unreachable",
    url: "https://127.0.0.1:9/team/blog.git",
    provider: "gitlab",
    branch: "main",
  });
  const gitStack = await api("/stacks", "POST", {
    name: "blog-info",
    environmentId: local.id,
    definition: "",
    configuration: {
      source: "git",
      files: [],
      hostFiles: [],
      envFile: "",
      bindings: {},
      arguments: {},
      ignoredServices: [],
      git: {
        repositoryId: unreachable.id,
        branch: "",
        commit: "",
        runDirectory: "",
        filePaths: ["compose.yaml"],
        reclone: false,
      },
    },
  });
  await page.goto(`${base}/#stack/${gitStack.id}/info`);
  // The rejected edit above is still open: leaving it asks first.
  await page.getByRole("button", { name: "Discard Changes" }).click();
  await expect(
    page.getByRole("tab", { name: "Info", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  for (const panel of ["Deployed", "Latest", "Compose Files", "Services"])
    await expect(
      page.getByRole("heading", { name: panel, exact: true }),
    ).toBeVisible();
  await expect(
    page.getByRole("alert").filter({ hasText: "Git operation failed" }).first(),
  ).toBeVisible({ timeout: 90000 });
  // Reload abandons the deliberately rejected host edit; the saved editor bundle persists.
  await page.reload();
  await go("Compose Stacks");
  await page
    .getByRole("button", { name: /^app Production fixture( |$)/ })
    .click();
  await expect(page.getByLabel(fieldLabel("Override 1 filename"))).toHaveValue(
    "production.yaml",
  );
  await expect(
    page.getByRole("button", { name: "Deploy web", exact: true }),
  ).toBeVisible();
  if (process.env.WMI_SCREENSHOT_DIR) {
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "compose-stacks.png"),
      fullPage: true,
    });
    await page.locator(".stack-services").screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "compose-services.png"),
    });
  }

  await go("Containers");
  // The local engine added above would lead to the machine's own Docker.
  await page
    .getByLabel("Environment", { exact: true })
    .selectOption({ label: "Production fixture" });
  await page
    .getByRole("button", { name: "Create Container", exact: true })
    .first()
    .click();
  const editor = page.getByRole("dialog");
  await editor.getByLabel(fieldLabel("Name")).fill("shared-app");
  await editor.getByLabel(fieldLabel("Image")).fill("nginx:alpine");
  await editor
    .getByLabel(fieldLabel("Shared Values"))
    .fill("PASSWORD=PRODUCTION_DB_PASSWORD\nREGION=APP_REGION");
  await editor
    .getByRole("button", { name: "Review Container", exact: true })
    .click();
  const create = editor.getByRole("button", {
    name: "Create Container",
    exact: true,
  });
  // Off while the review says something is missing, such as the image.
  await expect(create).toBeEnabled();
  const created = page.waitForResponse(
    (r) =>
      r.request().method() === "POST" &&
      /\/containers$/.test(new URL(r.url()).pathname),
  );
  await create.click();
  const response = await created;
  assert.equal(response.status(), 202);
  assert.deepEqual(response.request().postDataJSON().bindings, {
    PASSWORD: "PRODUCTION_DB_PASSWORD",
    REGION: "APP_REGION",
  });
  const containerJob = await response.json();
  await page.getByRole("dialog").waitFor();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await api(`/jobs/${containerJob.id}/cancel`, "POST");
  await go("Shared Configuration");
  await expect(
    page.getByRole("button", {
      name: "Edit PRODUCTION_DB_PASSWORD",
      exact: true,
    }),
  ).toBeVisible();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(
        process.env.WMI_SCREENSHOT_DIR,
        "shared-configuration.png",
      ),
      fullPage: true,
    });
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
        "shared-configuration-mobile.png",
      ),
      fullPage: true,
    });
  assert.deepEqual(errors, []);
  console.log(
    "Compose browser checks passed: central shared configuration, hidden secrets, container bindings, upload, overrides, env/bindings, service health, service deployment, import, host restrictions, reload and mobile.",
  );
} catch (error) {
  console.error("Browser page errors:", errors);
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "stacks-failure.png"),
      fullPage: true,
    });
  throw error;
} finally {
  await browser.close();
  server?.kill();
  await new Promise((resolve) => engine.close(resolve));
}
