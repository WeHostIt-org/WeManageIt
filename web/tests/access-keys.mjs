import { chromium, expect } from "@playwright/test";
import { spawnSync } from "node:child_process";
import assert from "node:assert/strict";
import { createWorkspace, fieldLabel } from "./support.mjs";

// Keys that manage groups and roles (docs/PERMISSIONS.md): the switch on a
// service account's form, off by default, and what its key then reaches.
// WMI_TEST_TERRAFORM=1 also runs the Terraform provider's access resources
// against the same Core, and WMI_TEST_ANSIBLE names an ansible-playbook to
// run the modules with. WMI_SCREENSHOTS saves screenshots there.
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN of a disposable Core");
const shots = process.env.WMI_SCREENSHOTS;
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1280, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));

// session calls the API as the signed-in administrator.
const session = (method, path, body) =>
  page.evaluate(
    async ([method, path, body]) => {
      const r = await fetch("/api" + path, {
        method,
        headers: { "X-WMI-Request": "1", "Content-Type": "application/json" },
        body: body ? JSON.stringify(body) : undefined,
      });
      const answer = await r.json();
      if (!r.ok)
        throw new Error(`${method} ${path}: ${JSON.stringify(answer)}`);
      return answer;
    },
    [method, path, body],
  );

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("access-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-access-keys-2026");
  await createWorkspace(page);
  await page.goto(`${base}/#Identity%20%26%20access?tab=services`);
  await page.getByRole("button", { name: "New Service Account" }).click();
  const form = page.getByRole("dialog");
  await form.getByRole("textbox", { name: "Name" }).fill("terraform");
  await form.getByRole("textbox", { name: "Purpose" }).fill("Access as code");
  const allow = form.getByRole("checkbox", {
    name: /Its keys may manage groups and roles/,
  });
  await expect(allow).not.toBeChecked();
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toHaveCount(0);
  const marker = page.getByText("Its keys manage groups and roles");
  await expect(marker).toHaveCount(0);

  const [account] = await session("GET", "/iam/service-accounts");
  const { key } = await session(
    "POST",
    `/iam/service-accounts/${account.id}/keys`,
    { name: "code", days: 1 },
  );
  const status = async (path) =>
    (
      await fetch(base + "/api" + path, {
        headers: { Authorization: `Bearer ${key}` },
      })
    ).status;
  assert.equal(await status("/iam/groups"), 403, "the switch is off");

  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await allow.check();
  if (shots) await page.screenshot({ path: `${shots}/access-keys-form.png` });
  await form.getByRole("button", { name: "Save" }).click();
  await expect(marker).toBeVisible();
  if (shots) await page.screenshot({ path: `${shots}/access-keys-list.png` });
  assert.equal(await status("/iam/groups"), 200, "the switch is on");
  assert.equal(await status("/iam/service-accounts"), 403);
  console.log(
    "ok  the switch opens groups and roles to the account's key, and nothing else",
  );

  // Someone to give things to, and something the account may give.
  const person = await session("POST", "/users", {
    username: "olive",
    password: "correct-horse-battery-staple",
    role: "viewer",
  });
  const olive =
    person.id ??
    (
      await session(
        "GET",
        "/iam/groups/00000000-0000-4000-8000-0000000000e0/members",
      )
    ).find((m) => m.username === "olive").userId;
  await session("POST", "/iam/permissions", {
    principal: `user:${account.id}`,
    kind: "server",
    target: "*",
    level: "read",
  });
  const env = { ...process.env, WMI_URL: base, WMI_API_KEY: key };
  const run = (name, command, args, options) => {
    const r = spawnSync(command, args, { encoding: "utf8", ...options });
    assert.equal(r.status, 0, `${name}: ${r.stdout}\n${r.stderr}`);
    assert.ok(!/SKIP|no tests to run/.test(r.stdout), `${name}: skipped`);
    console.log(`ok  ${name}`);
  };
  if (process.env.WMI_TEST_TERRAFORM)
    run(
      "the Terraform resources",
      "go",
      [
        "test",
        "-count=1",
        "-v",
        "./internal/provider",
        "-run",
        "TestCore/(links|wemanageit_(group|role_template|permission))$",
      ],
      {
        cwd: "../integrations/terraform",
        env: { ...env, WMI_ACC: "1", WMI_TEST_ACCESS: olive },
      },
    );
  if (process.env.WMI_TEST_ANSIBLE)
    run(
      "the Ansible modules",
      process.env.WMI_TEST_ANSIBLE,
      [
        "-e",
        "account=olive",
        "ansible_collections/wemanageit/wemanageit/tests/integration/access.yml",
      ],
      {
        cwd: "../integrations/ansible",
        env: { ...env, ANSIBLE_COLLECTIONS_PATH: "." },
      },
    );
  assert.deepEqual(errors, []);
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
} finally {
  await browser.close();
}
