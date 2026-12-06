import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// HTTP routes against the real server with Deno (set DENO_BIN for the
// server): a route with a path parameter behind a webhook token, a token
// scoped to it created in the page and used to call it, a streaming route,
// a static route with uploaded files served in a sandbox, a signed route's
// secret, and the phone layout.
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
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/http-routes-${name}.png`,
      fullPage: true,
    });
}
async function post(path, data) {
  const res = await page.request.fetch(base + path, {
    method: "POST",
    headers,
    data,
  });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const editor = () =>
  page.locator("dialog", { hasText: /New route|Edit route/i });
const card = (name) => page.locator(".route-card", { hasText: name });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("route-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-routes-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await post("/api/actions", {
    name: "greet",
    script:
      'export function main(id: string, name: string = "you") {\n  return { greeting: `Hello ${name}`, id };\n}\n',
  });
  await post("/api/actions", {
    name: "talk",
    script:
      'export function main() {\n  console.log(\'WMI_EVENT {"type":"token","text":"Hi"}\');\n  return "done";\n}\n',
  });

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "HTTP Routes", exact: true })
    .click();
  await expect(page.getByText("No routes yet")).toBeVisible();

  // A route with a path parameter, behind a webhook token.
  await page.getByRole("button", { name: "New route" }).first().click();
  await editor().getByLabel("Route name").fill("greeting");
  await editor().getByLabel("Path").fill("/greet/:id");
  await editor().getByLabel("Runs").selectOption({ label: "greet" });
  await editor().getByRole("button", { name: "Save route" }).click();
  await expect(card("greeting")).toContainText("POST /r/greet/:id");
  await expect(card("greeting")).toContainText("Webhook token");
  await expect(card("greeting").locator("code").last()).toContainText(
    "Authorization: Bearer <webhook token>",
  );
  let res = await page.request.post(base + "/r/greet/7", {
    data: { name: "Ada" },
  });
  assert.equal(res.status(), 401);

  // A token scoped to the route, shown once.
  const tokens = page.getByRole("region", { name: "Webhook tokens" });
  await tokens.getByRole("button", { name: "New token" }).first().click();
  const tokenDialog = page.locator("dialog", { hasText: "New webhook token" });
  await tokenDialog.getByLabel("Token name").fill("partner");
  await tokenDialog.getByLabel("Route POST /greet/:id").check();
  await tokenDialog
    .getByRole("button", { name: "Create token" })
    .first()
    .click();
  const shown = tokens.getByRole("status");
  await expect(shown).toContainText("shown once");
  const value = (await shown.locator("code").textContent()).trim();
  assert.match(value, /^wmh_/);
  res = await page.request.post(base + "/r/greet/7", {
    data: { name: "Ada" },
    headers: { Authorization: "Bearer " + value },
  });
  assert.equal(res.status(), 200, await res.text());
  assert.deepEqual(await res.json(), { greeting: "Hello Ada", id: "7" });
  await page.reload();
  await expect(
    page.getByRole("region", { name: "Webhook tokens" }).locator(".token-list"),
  ).toContainText(/last used/);

  // A streaming route answers with server-sent events.
  await page.getByRole("button", { name: "New route" }).first().click();
  await editor().getByLabel("Route name").fill("talk");
  await editor().getByLabel("Method").selectOption("GET");
  await editor().getByLabel("Path").fill("/talk");
  await editor().getByLabel("Runs").selectOption({ label: "talk" });
  await editor().getByLabel(fieldLabel("Response")).selectOption("stream");
  await editor().getByLabel("Authentication").selectOption("none");
  await editor().getByRole("button", { name: "Save route" }).click();
  await expect(card("talk")).toContainText("curl -N -X GET");
  res = await page.request.get(base + "/r/talk");
  const stream = await res.text();
  assert.equal(res.headers()["content-type"], "text/event-stream");
  assert.ok(
    stream.includes('"text":"Hi"') && stream.includes("event: result"),
    stream,
  );

  // Static files, sandboxed.
  await page.getByRole("button", { name: "New route" }).first().click();
  await editor().getByLabel("Route name").fill("docs site");
  await editor().getByRole("button", { name: "Serves static files" }).click();
  await editor().getByLabel("Path").fill("/docs");
  await editor().getByLabel("Authentication").selectOption("none");
  await editor().getByRole("button", { name: "Save route" }).click();
  await card("docs site").getByRole("button", { name: "Files" }).click();
  const filesDialog = page.locator("dialog", { hasText: "docs site · Files" });
  await filesDialog.getByLabel("Upload files").setInputFiles([
    {
      name: "index.html",
      mimeType: "text/html",
      buffer: Buffer.from("<h1>Docs</h1>"),
    },
    {
      name: "style.css",
      mimeType: "text/css",
      buffer: Buffer.from("h1{color:red}"),
    },
  ]);
  await expect(
    filesDialog.getByRole("link", { name: "index.html" }),
  ).toBeVisible();
  await expect(filesDialog).toContainText("style.css");
  await filesDialog.getByRole("button", { name: "Close dialog" }).click();
  await expect(card("docs site")).toContainText("2 files");
  res = await page.request.get(base + "/r/docs/");
  assert.equal(await res.text(), "<h1>Docs</h1>");
  assert.ok(res.headers()["content-security-policy"].startsWith("sandbox"));

  // A signed route's secret is shown once.
  await page.getByRole("button", { name: "New route" }).first().click();
  await editor().getByLabel("Route name").fill("signed hook");
  await editor().getByLabel("Path").fill("/signed");
  await editor().getByLabel("Runs").selectOption({ label: "greet" });
  await editor().getByLabel(fieldLabel("Response")).selectOption("async");
  await editor().getByLabel("Authentication").selectOption("signature");
  await editor().getByRole("button", { name: "Save route" }).click();
  await expect(card("signed hook")).toContainText("no secret yet");
  await card("signed hook")
    .getByRole("button", { name: "Create secret" })
    .first()
    .click();
  const secret = page.locator("dialog", { hasText: "Signing secret" });
  await expect(secret.locator("code")).toContainText("whsec_");
  await shot("secret");
  await secret.getByRole("button", { name: "Close dialog" }).click();
  await expect(card("signed hook")).not.toContainText("no secret yet");
  await shot("list");

  // Phone layout.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(card("greeting")).toBeVisible();
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Routes overflow on mobile: " +
      (await page.evaluate(() =>
        [...document.querySelectorAll("main *")]
          .filter(
            (e) => e.getBoundingClientRect().right > window.innerWidth + 1,
          )
          .slice(0, 6)
          .map(
            (e) =>
              `${e.tagName}.${e.className} ${Math.round(e.getBoundingClientRect().right)}`,
          )
          .join(", "),
      )),
  );
  assert.deepEqual(errors, []);
  console.log(
    "HTTP route browser checks passed: a token-protected route with a path parameter, a scoped token created and used, a streaming route, a static route with uploaded files in a sandbox, a signing secret, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
