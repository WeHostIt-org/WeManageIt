import { chromium, expect } from "@playwright/test";
import { generateKeyPairSync, sign, createHmac } from "node:crypto";
import assert from "node:assert/strict";
import path from "node:path";
import {
  fieldLabel,
  openArea,
  signOut,
  createWorkspace,
  skipWelcome,
} from "./support.mjs";

// Run only against a fresh, dedicated test workspace. This creates test accounts.
// Core takes no IP address as its public origin, so the workspace is opened,
// and saved in the sign-in settings, as localhost.
const base = process.env.WMI_BASE_URL?.replace("//127.0.0.1", "//localhost");
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a fresh test workspace.",
  );
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
// The service worker fetches the app's scripts itself, out of reach of
// page.route, so the stale-bundle check below could not fail a chunk.
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  serviceWorkers: "block",
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const password = "browser-test-password-2026";
// Pages live in workspace areas: open the page's area when its
// navigation is not showing.
const areaOf = {
  Overview: "Overview",
  Activity: "Overview",
  Environments: "Infrastructure",
  Servers: "Infrastructure",
  Containers: "Infrastructure",
  "Compose Stacks": "Infrastructure",
  Executions: "Automation",
  Security: "Security & Access",
  "Identity & Access": "Security & Access",
  "Git Repositories": "Integrations",
};
async function go(p, name) {
  const button = p
    .getByRole("navigation", { name: "Main navigation", exact: true })
    // Some entries carry a count badge, e.g. "Environments 1".
    .getByRole("button", {
      name: new RegExp(
        "^" + name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "( \\d+)?$",
      ),
    });
  if (!(await button.isVisible())) {
    await openArea(p, areaOf[name]);
  }
  await button.click();
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("browser-admin");
  await page.getByLabel(fieldLabel("Password")).fill(password);
  await createWorkspace(page);
  await page.getByText("Every Fleet Starts with One").waitFor();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "overview.png"),
      fullPage: true,
    });
  // Authentication: exercise the actual browser WebAuthn implementation.
  const security = async () => {
    await page.goto(base + "/#settings/account?card=sign-in");
    await page.getByRole("heading", { name: "Sign-In and Security" }).waitFor();
  };
  // Sign-in settings and providers live in Identity & access.
  const providersTab = async () => {
    await go(page, "Identity & Access");
    await page.getByRole("tab", { name: "Providers" }).click();
  };
  await providersTab();
  await page.getByLabel(fieldLabel("Public workspace URL")).fill(base);
  // "Both": the direct sign-up form and providers that allow self-signup.
  await page.getByRole("radio", { name: /^Both\b/ }).check();
  await page
    .getByRole("button", { name: "Save Sign-In Settings", exact: true })
    .click();
  await page.getByText("Sign-in settings saved.", { exact: true }).waitFor();
  await security();
  await page
    .getByRole("button", { name: "Set Up Authenticator", exact: true })
    .click();
  const totpSecret = await page
    .getByLabel(fieldLabel("Authenticator setup key"))
    .inputValue();
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const letter of totpSecret)
    bits += alphabet.indexOf(letter).toString(2).padStart(5, "0");
  const keyBytes = Buffer.from(
    (bits.match(/.{8}/g) || []).map((b) => parseInt(b, 2)),
  );
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const digest = createHmac("sha1", keyBytes).update(counter).digest();
  const offset = digest[19] & 15;
  const code = String(
    (digest.readUInt32BE(offset) & 0x7fffffff) % 1000000,
  ).padStart(6, "0");
  await page.getByLabel(fieldLabel("Authenticator code")).fill(code);
  await page
    .getByRole("button", { name: "Enable Authenticator", exact: true })
    .click();
  await page.getByLabel(fieldLabel("Recovery codes")).waitFor();
  await page
    .getByRole("button", { name: "I Saved My Recovery Codes", exact: true })
    .click();
  const cdp = await context.newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  const virtual = await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2",
      transport: "internal",
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });
  await page
    .getByLabel(fieldLabel("Passkey name"))
    .fill("Browser authenticator");
  await page
    .getByRole("button", { name: "Add Passkey", exact: true })
    .first()
    .click();
  await page.getByLabel(fieldLabel("Recovery codes")).waitFor();
  const recovery = (
    await page.getByLabel(fieldLabel("Recovery codes")).inputValue()
  ).split("\n");
  assert.equal(recovery.length, 8);
  await page
    .getByRole("button", { name: "I Saved My Recovery Codes", exact: true })
    .click();
  await page
    .getByLabel(fieldLabel("API key name"))
    .fill("Read-only browser key");
  await page
    .getByRole("button", { name: "Create API Key", exact: true })
    .first()
    .click();
  const apiKey = await page.getByLabel(fieldLabel("New API key")).inputValue();
  assert.equal(
    (
      await context.request.get(base + "/api/environments", {
        headers: { Authorization: "Bearer " + apiKey },
      })
    ).status(),
    200,
  );
  assert.equal(
    (
      await context.request.get(base + "/api/me/security", {
        headers: { Authorization: "Bearer " + apiKey },
      })
    ).status(),
    403,
  );
  await page
    .getByRole("button", { name: "I Saved My API Key", exact: true })
    .click();
  await page.getByRole("button", { name: "Revoke Key", exact: true }).click();
  await page
    .getByRole("button", { name: "Confirm Removal", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  assert.equal(
    (
      await context.request.get(base + "/api/environments", {
        headers: { Authorization: "Bearer " + apiKey },
      })
    ).status(),
    401,
  );
  await providersTab();
  await page
    .getByRole("button", { name: "Add Identity Provider", exact: true })
    .first()
    .click();
  await page
    .getByRole("radiogroup", { name: "Provider template" })
    .getByText("Google", { exact: true })
    .click();
  await page.getByLabel(fieldLabel("OAuth client ID")).fill("browser-client");
  await page
    .getByLabel(fieldLabel("OAuth client secret"))
    .fill("browser-client-secret");
  await page
    .getByRole("button", { name: "Save Identity Provider", exact: true })
    .click();
  await page.getByRole("heading", { name: "Google", exact: true }).waitFor();
  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("button", { name: "Identity & access" })
    .click();
  await security();
  const registrationContext = await browser.newContext();
  const signup = await registrationContext.newPage();
  await signup.goto(base);
  await signup
    .getByRole("button", { name: "Create an Account", exact: true })
    .first()
    .click();
  await signup.getByLabel(fieldLabel("Username")).fill("pending-member");
  await signup.getByLabel(fieldLabel("Password")).fill(password);
  await signup
    .getByRole("button", { name: "Create Account", exact: true })
    .first()
    .click();
  await signup
    .getByText(
      "Account created. An administrator must approve it before you sign in.",
      { exact: true },
    )
    .waitFor();
  await page.reload();
  await go(page, "Identity & Access");
  await page
    .getByRole("region", { name: "Waiting for approval" })
    .getByRole("button", { name: "Approve pending-member" })
    .click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Approve" })
    .click();
  // Approving the last pending account removes the whole region.
  await page
    .getByRole("region", { name: "Waiting for approval" })
    .waitFor({ state: "detached" });
  await security();
  await signup.getByLabel(fieldLabel("Username")).fill("pending-member");
  await signup.getByLabel(fieldLabel("Password")).fill(password);
  await signup.getByRole("button", { name: "Sign In", exact: true }).click();
  await skipWelcome(signup);

  // Your own sessions, and why someone has access.
  await expect(
    page
      .getByRole("region", { name: "Signed-in sessions" })
      .getByText("This browser"),
  ).toBeVisible();
  await go(page, "Identity & Access");
  await page
    .getByRole("table", { name: "Accounts" })
    .getByRole("button", { name: "pending-member", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "pending-member" }),
  ).toBeVisible();
  await expect(
    page.getByText("default for new accounts").first(),
  ).toBeVisible();
  await expect(page.getByText("1 signed in")).toBeVisible();
  await page.getByLabel(fieldLabel("Role")).selectOption("operator");
  await page.getByRole("button", { name: "Change role" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Change role" })
    .click();
  await expect(
    page.getByText("pending-member is now an operator."),
  ).toBeVisible();
  await expect(page.getByText("set by an administrator").first()).toBeVisible();
  await page.getByRole("button", { name: "Sign out everywhere" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Sign out everywhere" })
    .click();
  await expect(page.getByText("Signed out 1 session.")).toBeVisible();
  await signup.reload();
  await signup.getByRole("button", { name: "Sign In", exact: true }).waitFor();
  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("button", { name: "Identity & access" })
    .click();
  await page.getByRole("tab", { name: "Role mappings" }).click();
  await expect(page.getByText("does not report groups yet")).toBeVisible();
  await page.getByRole("tab", { name: "Users" }).click();
  await page
    .getByRole("table", { name: "Accounts" })
    .getByRole("button", { name: "pending-member", exact: true })
    .click();
  await page
    .getByRole("region", { name: "Account" })
    .getByRole("button", { name: "Disable", exact: true })
    .click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Disable" })
    .click();
  await page.getByText("pending-member is disabled.").waitFor();
  await signup.reload();
  await signup.getByRole("button", { name: "Sign In", exact: true }).waitFor();
  await registrationContext.close();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "authentication.png"),
      fullPage: true,
    });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 0,
  );
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
    "Authentication mobile overflow",
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(
        process.env.WMI_SCREENSHOT_DIR,
        "authentication-mobile.png",
      ),
      fullPage: true,
    });
  await page.setViewportSize({ width: 1440, height: 1000 });
  await signOut(page);
  await page.getByLabel(fieldLabel("Username")).fill("browser-admin");
  await page.getByLabel(fieldLabel("Password")).fill(password);
  await page.getByRole("button", { name: "Sign In", exact: true }).click();
  await page
    .getByRole("heading", { name: "Verify Your Sign-In", exact: true })
    .waitFor();
  await page.getByRole("button", { name: "Use Passkey", exact: true }).click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  await signOut(page);
  await page.getByLabel(fieldLabel("Username")).fill("browser-admin");
  await page.getByLabel(fieldLabel("Password")).fill(password);
  await page.getByRole("button", { name: "Sign In", exact: true }).click();
  await page
    .getByLabel(fieldLabel("Authenticator or recovery code"))
    .fill(recovery[0]);
  await page.getByRole("button", { name: "Verify Code", exact: true }).click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  await security();
  await page
    .getByRole("button", { name: "Remove Authenticator", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Confirm Removal", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await page
    .getByRole("button", { name: "Remove Passkey", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Confirm Removal", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await cdp.send("WebAuthn.removeVirtualAuthenticator", {
    authenticatorId: virtual.authenticatorId,
  });
  await cdp.detach();
  await go(page, "Environments");
  await page
    .getByRole("button", { name: "Connect Environment", exact: true })
    .first()
    .click();
  await page.getByRole("radio", { name: /^Docker Engine/ }).check();
  await page.getByRole("button", { name: "Next", exact: true }).click();
  await page.getByLabel("Environment name").fill("Browser test engine");
  await page.getByLabel("Tags").fill("test, local");
  await page.getByRole("button", { name: "Review Connection" }).click();
  await page.getByRole("heading", { name: "Review", exact: true }).waitFor();
  // Back keeps what was typed.
  await page.getByRole("button", { name: "Back", exact: true }).click();
  assert.equal(
    await page.getByLabel("Environment name").inputValue(),
    "Browser test engine",
  );
  await page.getByRole("button", { name: "Review Connection" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Connect Environment", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await go(page, "Environments");
  await page.getByRole("heading", { name: "Browser test engine" }).waitFor();
  await page.getByRole("button", { name: "Edit Browser test engine" }).click();
  await page.getByLabel("Environment name").fill("Renamed engine");
  await page.getByRole("button", { name: "Save environment" }).click();
  await page.getByRole("heading", { name: "Renamed engine" }).waitFor();
  await go(page, "Servers");
  await page
    .getByRole("button", { name: "Create Onboarding Key", exact: true })
    .first()
    .click();
  await page.getByLabel(fieldLabel("Key name")).fill("Fleet onboarding");
  await page.getByLabel("Default tags").fill("production, toronto");
  await page.getByLabel("Maximum enrolments").fill("2");
  await page
    .getByRole("button", { name: "Create Key", exact: true })
    .first()
    .click();
  const enrollmentKey = await page
    .getByLabel(fieldLabel("Onboarding key"))
    .inputValue();
  assert.equal(enrollmentKey.length, 43);
  await page.getByRole("button", { name: "I saved the key" }).click();
  // Generate an Ed25519 PKCS#10 CSR, without persisting a private test key.
  const der = (tag, b) =>
    Buffer.concat([
      Buffer.from(b.length < 128 ? [tag, b.length] : [tag, 0x81, b.length]),
      b,
    ]);
  const csr = () => {
    const { publicKey, privateKey } = generateKeyPairSync("ed25519");
    const info = der(
      0x30,
      Buffer.concat([
        Buffer.from("0201003000", "hex"),
        publicKey.export({ format: "der", type: "spki" }),
        Buffer.from("a000", "hex"),
      ]),
    );
    return der(
      0x30,
      Buffer.concat([
        info,
        Buffer.from("300506032b6570", "hex"),
        der(3, Buffer.concat([Buffer.from([0]), sign(null, info, privateKey)])),
      ]),
    ).toString("base64");
  };
  for (const name of ["Toronto host", "London host"]) {
    const response = await context.request.post(base + "/agent/v1/enroll", {
      data: { Key: enrollmentKey, Name: name, CSR: csr() },
    });
    assert.equal(response.status(), 201, await response.text());
  }
  await page
    .getByRole("button", { name: "Refresh Servers", exact: true })
    .click();
  await page
    .getByRole("heading", { name: "Toronto host", exact: true })
    .waitFor();
  await page.getByRole("button", { name: "Edit server Toronto host" }).click();
  await page.getByLabel(fieldLabel("Server name")).fill("Toronto production");
  await page.getByLabel(fieldLabel("Tags")).fill("production, canada");
  await page.getByRole("button", { name: "Save Server", exact: true }).click();
  await page
    .getByRole("heading", { name: "Toronto production", exact: true })
    .waitFor();
  await page.getByLabel("Find a Server").fill("canada");
  assert.equal(
    await page
      .getByRole("heading", { name: "London host", exact: true })
      .count(),
    0,
  );
  await page.getByLabel("Find a Server").fill("");
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "servers.png"),
      fullPage: true,
    });
  await page.getByRole("button", { name: "Revoke Key", exact: true }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Revoke Key", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  const hostCard = page.locator("article").filter({
    has: page.getByRole("heading", { name: "London host", exact: true }),
  });
  await hostCard.getByRole("button", { name: "Revoke", exact: true }).click();
  await page
    .getByRole("button", { name: "Revoke Server", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await hostCard.getByText("Revoked", { exact: true }).waitFor();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 0,
  );
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
    "Server mobile layout overflow",
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "servers-mobile.png"),
      fullPage: true,
    });
  await page.setViewportSize({ width: 1440, height: 1000 });
  const enrolled = await (
    await context.request.get(base + "/api/agents")
  ).json();
  for (const host of enrolled) {
    const removed = await context.request.delete(
      base + "/api/environments/" + host.id,
      { headers: { "X-WMI-Request": "1" } },
    );
    assert.equal(removed.status(), 200);
  }
  // A reload keeps the current page.
  await page.reload();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .waitFor();

  await go(page, "Executions");
  await page.getByRole("button", { name: "Pause Queue", exact: true }).click();
  await page
    .getByText(
      "Queue paused. Running work finishes; nothing new starts until you resume it.",
    )
    .waitFor();
  await go(page, "Git Repositories");
  await page.getByRole("button", { name: /^Accounts/ }).click();
  for (const [name, address] of [
    ["Work account", "https://git.example.org"],
    ["Other account", "https://other.example.org"],
  ]) {
    await page
      .getByRole("button", { name: "Add Account", exact: true })
      .first()
      .click();
    await page.getByLabel(fieldLabel("Account name")).fill(name);
    await page.getByLabel(fieldLabel("Account address")).fill(address);
    await page.getByLabel(fieldLabel("Git username")).fill("reader");
    await page
      .getByLabel(fieldLabel("Access token"))
      .fill("browser-test-token");
    await page
      .getByRole("button", { name: "Save Account", exact: true })
      .click();
    await page.getByRole("dialog").waitFor({ state: "hidden" });
  }
  await page.getByRole("button", { name: /^Repositories/ }).click();
  for (const [name, address, account] of [
    ["Work repository", "https://git.example.org/team/app.git", "Work account"],
    [
      "Other repository",
      "https://other.example.org/team/app.git",
      "Other account",
    ],
  ]) {
    await page
      .getByRole("button", { name: "Add Repository", exact: true })
      .first()
      .click();
    await page.getByLabel(fieldLabel("Repository name")).fill(name);
    await page.getByLabel(fieldLabel("Repository URL")).fill(address);
    await page
      .getByLabel(fieldLabel("Git account"))
      .selectOption({ label: account + " \u00b7 " + new URL(address).origin });
    await page.getByLabel(fieldLabel("Compose file path")).fill("compose.yaml");
    if (name === "Work repository")
      await page.getByLabel(fieldLabel("Enable push webhooks")).check();
    else
      await page.getByLabel(fieldLabel("Pinned commit")).fill("a".repeat(40));
    await page
      .getByRole("button", { name: "Save Repository", exact: true })
      .click();
    await page.getByRole("dialog").waitFor({ state: "hidden" });
  }
  const workRepo = page.locator(".git-card").filter({
    has: page.getByRole("heading", { name: "Work repository", exact: true }),
  });
  await workRepo
    .getByRole("button", { name: "Sync Work repository", exact: true })
    .click();
  await page
    .getByRole("dialog")
    .getByText("pending", { exact: true })
    .waitFor();
  await page
    .getByRole("button", { name: "Cancel Execution", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Confirm Cancellation", exact: true })
    .click();
  await page
    .getByRole("dialog")
    .getByText("cancelled", { exact: true })
    .waitFor();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  const more = (name) =>
    page.getByRole("button", { name: "More actions for " + name, exact: true });
  const choose = (name) =>
    page.getByRole("menuitem", { name, exact: true }).click();
  await more("Work repository").click();
  await choose("Edit");
  await page.getByLabel(fieldLabel("Branch")).fill("release/stable");
  await page
    .getByRole("button", { name: "Save Repository", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await more("Work repository").click();
  await choose("New Webhook Secret");
  await page
    .getByRole("button", { name: "Generate New Secret", exact: true })
    .click();
  await page
    .getByRole("heading", {
      name: "Webhook Setup \u2014 Copy the Secret Now",
      exact: true,
    })
    .waitFor();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "git-repositories.png"),
      fullPage: true,
    });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 0,
  );
  assert.equal(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
    true,
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(
        process.env.WMI_SCREENSHOT_DIR,
        "git-repositories-mobile.png",
      ),
      fullPage: true,
    });
  await page.setViewportSize({ width: 1440, height: 1000 });
  for (const name of ["Work repository", "Other repository"]) {
    await more(name).click();
    await choose("Delete");
    // Delete turns on once the dialog has checked that nothing uses it.
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Delete Repository", exact: true })
      .click();
    await page.getByRole("dialog").waitFor({ state: "hidden" });
  }
  await page.getByRole("button", { name: /^Accounts/ }).click();
  await page
    .locator(".git-card")
    .filter({
      has: page.getByRole("heading", { name: "Work account", exact: true }),
    })
    .getByRole("button", { name: "Edit Account Work account", exact: true })
    .click();
  assert.equal(
    await page.getByLabel(fieldLabel("Access token")).inputValue(),
    "",
  );
  await page.getByRole("button", { name: "Save Account", exact: true }).click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  for (const name of ["Work account", "Other account"]) {
    await more(name).click();
    await choose("Remove Account");
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Remove Account", exact: true })
      .click();
    await page.getByRole("dialog").waitFor({ state: "hidden" });
  }
  // The review asks the engine, which this workspace may not reach; what
  // Core answers is covered by Go tests.
  await page.route("**/api/environments/*/containers/review", (route) =>
    route.fulfill({
      json: {
        action: "Create Container",
        target: [{ label: "Server", value: "Renamed engine" }],
        changes: [
          { name: "browser-container", kind: "Container", effect: "add" },
        ],
        total: 1,
        hidden: 0,
        prerequisites: [],
        access: [],
        notifies: [],
        effects: [],
        runs: "",
        blocked: false,
      },
    }),
  );
  await go(page, "Containers");
  // Notices of failed executions stay until closed, over the page's button.
  const notices = page
    .getByRole("list", { name: "Finished Executions" })
    .getByRole("button", { name: /^Dismiss: / });
  while (await notices.count()) await notices.first().click();
  await page
    .getByRole("button", { name: "Create Container", exact: true })
    .first()
    .click();
  await page.getByLabel(fieldLabel("Name")).fill("browser-container");
  await page.getByLabel(fieldLabel("Image")).fill("nginx:alpine");
  await page.getByLabel(fieldLabel("Network")).fill("bridge");
  await page
    .getByRole("button", { name: "Add Port", exact: true })
    .first()
    .click();
  await page.getByLabel(fieldLabel("Protocol 1")).selectOption("udp");
  await page
    .getByRole("button", { name: "Add Mount", exact: true })
    .first()
    .click();
  await page.getByLabel(fieldLabel("Mount type 1")).selectOption("bind");
  await page.getByLabel(fieldLabel("Source 1")).fill("/srv/data");
  await page.getByLabel(fieldLabel("Container path 1")).fill("/data");
  await page.getByLabel(fieldLabel("Read only")).check();
  await page
    .getByLabel(fieldLabel("Environment variables"))
    .fill("TEST=browser");
  await page.getByLabel(fieldLabel("Command arguments")).fill("sleep\n60");
  await page.getByLabel(fieldLabel("Labels")).fill("team=test");
  await page.getByRole("dialog").evaluate((el) => (el.scrollTop = 0));
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "container-editor.png"),
      fullPage: true,
    });
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Review Container", exact: true })
    .click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Create Container", exact: true })
    .click();
  await page
    .getByRole("dialog")
    .getByText("pending", { exact: true })
    .waitFor();
  await page
    .getByRole("button", { name: "Cancel Execution", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Confirm Cancellation", exact: true })
    .click();
  await page
    .getByRole("dialog")
    .getByText("cancelled", { exact: true })
    .waitFor();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  // UI-only Docker fixtures: exercise edit prefill, confirmation and conflict feedback.
  // Real API authorization, revision checks and queueing are covered by Go integration tests.
  const editId = "a".repeat(64);
  await page.route("**/api/environments/*/containers/page?*", (route) =>
    route.fulfill({
      json: {
        items: [
          {
            Id: editId,
            Names: ["/fixture"],
            Image: "nginx:alpine",
            State: "running",
            Status: "Up",
            Ports: [],
          },
        ],
        total: 1,
        offset: 0,
        limit: 50,
        states: { running: 1 },
      },
    }),
  );
  await page.route("**/containers/" + editId + "/definition", (route) =>
    route.fulfill({
      json: {
        revision: "reviewed",
        input: {
          name: "fixture",
          image: "nginx:alpine",
          restart: "always",
          network: "bridge",
          env: ["EXISTING=kept"],
          command: ["sleep", "60"],
          labels: { team: "ops" },
          ports: [],
          mounts: [],
          start: true,
          pull: false,
        },
      },
    }),
  );
  let replacementPayload;
  await page.route("**/containers/" + editId + "/replace/review", (route) =>
    route.fulfill({
      json: {
        action: "Queue Replacement",
        target: [{ label: "Server", value: "Renamed engine" }],
        changes: [
          {
            name: "fixture",
            kind: "Container",
            effect: "replace",
            detail: "The current container is kept, stopped, as a backup",
            where: "Renamed engine",
          },
        ],
        total: 1,
        hidden: 0,
        prerequisites: [],
        access: [],
        notifies: [],
        effects: [],
        runs: "",
        blocked: false,
      },
    }),
  );
  await page.route("**/containers/" + editId + "/replace", (route) => {
    replacementPayload = route.request().postDataJSON();
    return route.fulfill({
      status: 409,
      json: {
        error: "Container changed. Reopen the editor and review it again",
      },
    });
  });
  await page
    .getByRole("button", { name: "Refresh containers", exact: true })
    .click();
  await page
    .getByRole("button", { name: /^More actions for / })
    .first()
    .click();
  await page
    .getByRole("menuitem", { name: "Edit / Redeploy", exact: true })
    .click();
  assert.equal(
    await page.getByLabel(fieldLabel("Environment variables")).inputValue(),
    "EXISTING=kept",
  );
  assert.equal(
    await page.getByLabel(fieldLabel("Name")).getAttribute("readonly"),
    "",
  );
  await page.getByLabel(fieldLabel("Image")).fill("nginx:new");
  await page
    .getByRole("button", { name: "Review Replacement", exact: true })
    .click();
  assert.equal(
    await page
      .getByRole("button", { name: "Queue Replacement", exact: true })
      .isDisabled(),
    true,
  );
  await page.getByLabel("I understand this replaces", { exact: false }).check();
  await page
    .getByRole("button", { name: "Queue Replacement", exact: true })
    .click();
  await page
    .getByText("Container changed. Reopen the editor and review it again", {
      exact: true,
    })
    .waitFor();
  assert.equal(replacementPayload.revision, "reviewed");
  assert.equal(replacementPayload.confirm, true);
  assert.equal(replacementPayload.image, "nginx:new");
  assert.deepEqual(replacementPayload.command, ["sleep", "60"]);
  await page.setViewportSize({ width: 390, height: 844 });
  assert.equal(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
    true,
  );
  await page.getByRole("dialog").evaluate((el) => (el.scrollTop = 0));
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(
        process.env.WMI_SCREENSHOT_DIR,
        "container-editor-mobile.png",
      ),
      fullPage: true,
    });
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.unroute("**/api/environments/*/containers/page?*");
  await page.unroute("**/containers/" + editId + "/definition");
  await page.unroute("**/containers/" + editId + "/replace");
  // A Stack's actions need its Server to answer; there may be no engine here.
  await page.route("**/api/environments/*/health?*", (route) =>
    route.fulfill({
      json: {
        state: "connected",
        name: "engine",
        version: "27.1",
        os: "Linux",
        cpus: 4,
        memory: 8589934592,
        containers: 0,
        running: 0,
      },
    }),
  );
  await page.reload();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Compose stacks" })
    .click();
  await page
    .getByRole("button", { name: "New Compose Stack", exact: true })
    .click();
  await page.getByLabel("Project name").fill("browser-stack");
  await page.getByRole("button", { name: "Save definition" }).click();
  await page
    .getByText("Definition saved. Validate it before deploying.")
    .waitFor();
  await page.getByRole("button", { name: "Validate", exact: true }).click();
  await page
    .getByRole("dialog")
    .getByText("pending", { exact: true })
    .waitFor();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  // Leaving/reloading the page must not cancel accepted work.
  await page.reload();
  await go(page, "Executions");
  // The paused queue is the reason the run waits.
  await page.getByText("Executions are paused.").first().waitFor();
  await page.locator("tbody .row-link").first().click();
  const run = page.locator('[aria-label="Run"]');
  await run.getByText("Waiting", { exact: true }).waitFor();
  await run
    .getByRole("button", { name: "Cancel Execution", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Confirm Cancellation", exact: true })
    .click();
  await run.getByText("Cancelled", { exact: true }).waitFor();
  await run.getByRole("button", { name: "Close run", exact: true }).click();
  await page.getByRole("button", { name: "Resume Queue", exact: true }).click();
  await page
    .getByText("Queue resumed. Waiting work starts as slots free up.")
    .waitFor();
  await page
    .getByRole("cell", { name: "Cancelled", exact: true })
    .first()
    .waitFor();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "executions.png"),
      fullPage: true,
    });
  await go(page, "Compose Stacks");
  // By its name on its server: the execution notice names the Stack too.
  await page.getByRole("button", { name: /^browser-stack/ }).click();
  await page.getByRole("button", { name: "Forget Stack" }).click();
  await page.getByRole("button", { name: "Confirm forget" }).click();
  await page
    .getByRole("button", { name: "Confirm forget" })
    .waitFor({ state: "hidden" });
  await page
    .getByRole("navigation", { name: "Administration", exact: true })
    .getByRole("button", { name: "Settings" })
    .click();
  await page.getByLabel("Workspace name").fill("Browser Test Workspace");
  await page.getByRole("button", { name: "Save settings" }).click();
  await page.getByText("Saved.", { exact: true }).waitFor();
  // Accounts are under People & Access.
  await page
    .getByRole("tablist", { name: "Settings categories" })
    .getByRole("tab", { name: /^People & Access/ })
    .click();
  await page.getByLabel("New Username").fill("browser-viewer");
  await page.getByLabel("Initial Password").fill(password);
  await page.getByRole("button", { name: "Add user" }).first().click();
  await page.getByText("User created.").waitFor();
  await go(page, "Activity");
  // The cell also shows the event's category and time.
  await page.getByRole("cell", { name: /^user\.create\b/ }).waitFor();
  await go(page, "Environments");
  await page.getByRole("button", { name: "Forget Renamed engine" }).click();
  await page
    .getByRole("button", { name: "Forget Environment", exact: true })
    .click();
  await page
    .getByRole("heading", { name: "Your first connection starts here" })
    .waitFor();
  // Overview is only in the Overview area's navigation.
  await go(page, "Overview");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Open navigation" }).click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Overview" })
    .click();
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 0,
  );
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
    "Mobile page overflows",
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "mobile.png"),
      fullPage: true,
    });
  await signOut(page);
  await page.getByLabel(fieldLabel("Username")).fill("browser-viewer");
  await page.getByLabel(fieldLabel("Password")).fill(password);
  await page.getByRole("button", { name: "Sign In", exact: true }).click();
  await skipWelcome(page);
  await page.setViewportSize({ width: 1440, height: 1000 });
  assert.equal(
    await page
      .getByRole("button", { name: /^(Add|Connect) Environment$/ })
      .count(),
    0,
  );
  assert.equal(
    await page
      .getByRole("navigation", { name: "Main navigation", exact: true })
      .getByRole("button", { name: "Compose stacks" })
      .count(),
    0,
  );
  const denied = await page.evaluate(async () => {
    const r = await fetch("/api/settings", {
      method: "PUT",
      headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
      body: JSON.stringify({
        instanceName: "forbidden",
        refreshSeconds: 10,
        allowContainerRemoval: true,
      }),
    });
    return r.status;
  });
  assert.equal(denied, 403);
  const deniedJobs = await page.evaluate(
    async () => (await fetch("/api/jobs")).status,
  );
  assert.equal(deniedJobs, 403);
  assert.equal(
    await page.evaluate(async () => (await fetch("/api/git/accounts")).status),
    403,
  );
  assert.equal(
    await page
      .getByRole("navigation", { name: "Main navigation", exact: true })
      .getByRole("button", { name: "Git Repositories", exact: true })
      .count(),
    0,
  );
  // A stale bundle after a deploy: the page's chunk is gone. The page
  // boundary offers a reload, the navigation keeps working, and going
  // elsewhere recovers.
  await page.route(/\/assets\/MetricsBrowser-[^/]*\.js$/, (route) =>
    route.abort(),
  );
  await page.evaluate(() => (location.hash = "#observe/metrics"));
  await page.getByRole("heading", { name: "New Version Available" }).waitFor();
  await expect(
    page.getByRole("button", { name: "Reload Page", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Copy Details", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("navigation", { name: "Main navigation", exact: true }),
  ).toBeVisible();
  await page.unroute(/\/assets\/MetricsBrowser-[^/]*\.js$/);
  await page.goBack();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  assert.equal(
    await page.getByRole("heading", { name: "New Version Available" }).count(),
    0,
  );
  assert.deepEqual(errors, []);
  console.log(
    "Browser smoke passed: registration/approval/disable, TOTP and recovery, WebAuthn ceremonies, API keys and SSO settings; server enrollment/key/tag/revocation workflows and mobile layout, setup, environment CRUD, Compose save/forget, Git accounts/repositories/webhook setup and queued sync, container create/cancel and editor replacement/conflict checks, persistent executions after reload, queue pause/resume, cancellation, settings, users, audit, mobile layout, sign-out, viewer authorization.",
  );
} catch (error) {
  console.error(
    "Browser alerts:",
    // A failure mid-navigation must not hide the original error.
    await page
      .getByRole("alert")
      .allTextContents()
      .catch(() => []),
  );
  throw error;
} finally {
  await browser.close();
}
