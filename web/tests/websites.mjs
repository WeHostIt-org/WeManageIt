import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { createWorkspace, fieldLabel } from "./support.mjs";

// The Websites workspace in a browser, against the real server: connecting
// a site through its form (with the server's own validation), preview and
// connection settings, adding a member, editing content in forms with
// autosave, reviewing and publishing on Changes, deploying a release again,
// what an editor may see and do, and the phone layout. Accounts, sites,
// members and settings are real; the endpoints that read the site's Git
// repository (content, draft, review, publish, releases) are stateful
// fixtures, because TestWebsites covers them against a real repository.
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
const errors = [];
const admin = await browser.newPage({
  viewport: { width: 1440, height: 1000 },
});
admin.on("pageerror", (e) => errors.push(e.message));
async function shot(page, name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/websites-${name}.png`,
      fullPage: true,
    });
}
const call = async (page, method, path, data) => {
  const res = await page.request.fetch(base + path, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(res.ok(), `${method} ${path}: ${res.status()} ${await res.text()}`);
  return res.json();
};

// The repository's content and the site's shared draft, kept here.
const commit = "9a8b7c6d5e4f" + "0".repeat(28);
const about = { title: "About Example Shop", story: "" };
const aboutSchema = {
  key: "",
  label: "About",
  type: "object",
  fields: [
    { key: "title", label: "Title", type: "text" },
    { key: "story", label: "Story", type: "longtext" },
  ],
};
const state = {
  version: 0,
  operations: [],
  reviewState: "editing",
  requestedBy: "",
  approvedBy: "",
  reviewNote: "",
  updatedBy: "",
  puts: [],
  releases: [
    {
      id: "r0",
      state: "failed",
      commit: "1122334455667788990011223344556677889900",
      message: "Update FAQ",
      author: "site-admin",
      approvedBy: "site-admin",
      changes: [],
      error:
        "The new version failed its checks (https://example.com/ answered 503); sha256:prev runs again.",
      log: "Checking https://example.com/.\n",
      image: "registry.example.com/acme/public_website:11223344",
      digest: "sha256:" + "ab".repeat(32),
      deployedAt: null,
      createdAt: new Date(Date.now() - 86400000).toISOString(),
      updatedAt: new Date(Date.now() - 86400000).toISOString(),
    },
  ],
  deployed: [],
};
const draftJSON = () => {
  const value = structuredClone(about);
  for (const op of state.operations)
    value[op.pointer.slice(1)] = op.op === "remove" ? undefined : op.value;
  return {
    baseCommit: commit,
    headCommit: commit,
    version: state.version,
    operations: state.operations,
    updatedBy: state.updatedBy,
    updatedAt: state.version ? new Date().toISOString() : null,
    reviewState: state.reviewState,
    requestedBy: state.requestedBy,
    approvedBy: state.approvedBy,
    reviewNote: state.reviewNote,
    files: state.operations.length
      ? [{ path: "pages/about.json", source: JSON.stringify(value), value }]
      : [],
    changes: state.operations.map((op) => ({
      path: op.path,
      pointer: op.pointer,
      op: op.op,
      before: about[op.pointer.slice(1)],
      after: op.value,
      changed: true,
    })),
    assets: [],
    code: [],
  };
};
// fixtures answers the repository-backed endpoints of a site for a page,
// as the user signed in to it.
async function fixtures(page, siteId, who) {
  const site = `**/api/websites/sites/${siteId}`;
  await page.route(`${site}/content`, (route) =>
    route.fulfill({
      json: {
        commit,
        branch: "main",
        schema: false,
        files: [
          {
            path: "pages/about.json",
            label: "About",
            schema: aboutSchema,
            value: about,
            source: JSON.stringify(about, null, 2),
          },
        ],
      },
    }),
  );
  await page.route(`${site}/assets`, (route) =>
    route.fulfill({ json: { commit, images: [] } }),
  );
  await page.route(`${site}/draft`, async (route) => {
    const req = route.request();
    if (req.method() === "PUT") {
      const body = req.postDataJSON();
      if (body.version !== state.version)
        return route.fulfill({
          status: 409,
          json: { error: "Someone else changed the draft" },
        });
      state.puts.push(body);
      state.operations = body.operations;
      state.version++;
      state.updatedBy = who;
      state.reviewState = "editing";
    } else if (req.method() === "DELETE") {
      Object.assign(state, {
        version: 0,
        operations: [],
        reviewState: "editing",
      });
    }
    return route.fulfill({ json: draftJSON() });
  });
  await page.route(`${site}/draft/review`, (route) => {
    const { action, version, note } = route.request().postDataJSON();
    assert.equal(version, state.version);
    if (action === "request")
      Object.assign(state, {
        reviewState: "review",
        requestedBy: who,
        reviewNote: note,
      });
    if (action === "approve")
      Object.assign(state, {
        reviewState: "approved",
        approvedBy: who,
        reviewNote: note,
      });
    return route.fulfill({ json: draftJSON() });
  });
  await page.route(`${site}/publish`, (route) => {
    const { message, version } = route.request().postDataJSON();
    assert.equal(version, state.version);
    const now = new Date().toISOString();
    state.releases.unshift({
      id: "r1",
      state: "live",
      commit: "4f1c9e2a7b3d" + "0".repeat(28),
      message,
      author: who,
      approvedBy: state.approvedBy || who,
      changes: draftJSON().changes,
      error: "",
      log: "Committed 4f1c9e2a7b3d to main.\npublic_website runs registry.example.com/acme/public_website:4f1c9e2a.\n",
      image: "registry.example.com/acme/public_website:4f1c9e2a",
      digest: "sha256:" + "cd".repeat(32),
      deployedAt: now,
      createdAt: now,
      updatedAt: now,
    });
    Object.assign(state, {
      version: 0,
      operations: [],
      reviewState: "editing",
    });
    return route.fulfill({ status: 202, json: { release: "r1" } });
  });
  await page.route(`${site}/releases`, (route) =>
    route.fulfill({ json: state.releases }),
  );
  await page.route(`${site}/releases/*/deploy`, (route) => {
    state.deployed.push(route.request().url().split("/").at(-2));
    return route.fulfill({ status: 202, json: { release: "r0" } });
  });
  await page.route(`${site}/previews`, (route) => route.fulfill({ json: [] }));
}

try {
  await admin.goto(base);
  await admin.getByLabel("Setup token").fill(token);
  await admin.getByLabel(fieldLabel("Username")).fill("site-admin");
  await admin
    .getByLabel(fieldLabel("Password"))
    .fill("browser-sites-password-2026");
  await createWorkspace(admin);
  const account = await call(admin, "POST", "/api/git/accounts", {
    name: "gitlab",
    address: "https://git.example.com",
    username: "bot",
    token: "token",
  });
  await call(admin, "POST", "/api/git/repositories", {
    name: "public-website",
    url: "https://git.example.com/acme/public_website.git",
    provider: "generic",
    accountId: account.id,
    branch: "main",
  });
  await call(admin, "POST", "/api/environments", {
    name: "web-01",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  await call(admin, "POST", "/api/users", {
    username: "site-editor",
    password: "browser-editor-password-2026",
    role: "viewer",
  });

  // Connecting a site: the server's validation shows in the form.
  await admin.goto(base + "/#Sites");
  await admin.reload();
  await admin
    .getByRole("button", { name: "Connect a website" })
    .first()
    .click();
  const form = admin.getByRole("dialog");
  await form.getByLabel(fieldLabel("Name")).fill("Example Shop");
  await form
    .getByLabel(fieldLabel("Domains"))
    .fill("example.com\nwww.example.com");
  await form.getByLabel(fieldLabel("Server")).selectOption({ label: "web-01" });
  await form
    .getByLabel(fieldLabel("Container or Compose service"))
    .fill("public_website");
  await form
    .getByLabel(fieldLabel("Image repository"))
    .fill("registry.example.com/acme/public_website:latest");
  await form
    .getByLabel(fieldLabel("Check address"))
    .fill("https://example.com/health");
  await form.getByLabel(fieldLabel("Dockerfile")).fill("docker/Dockerfile");
  await form.getByLabel(fieldLabel("Port")).fill("8080");
  await form.getByRole("button", { name: "Connect website" }).first().click();
  await expect(
    form.getByText("Use the image repository without a tag"),
  ).toBeVisible();
  await form
    .getByLabel(fieldLabel("Image repository"))
    .fill("registry.example.com/acme/public_website");
  await form.getByRole("button", { name: "Connect website" }).first().click();
  await expect(form).toBeHidden();
  const connection = admin.locator(".site-connection");
  await expect(
    connection.getByText("https://example.com/health"),
  ).toBeVisible();
  await expect(
    connection.getByText("public_website", { exact: true }),
  ).toBeVisible();
  const [site] = await call(admin, "GET", "/api/websites/sites");
  assert.equal(site.previewDockerfile, "docker/Dockerfile");
  assert.equal(site.previewPort, 8080);
  assert.deepEqual(site.domains, ["example.com", "www.example.com"]);

  // Preview settings refuse WeManageIt's own address.
  const previews = admin.locator("section", {
    has: admin.getByRole("heading", { name: "Previews" }),
  });
  await previews
    .getByLabel(fieldLabel("Preview domain"))
    .fill(new URL(base).hostname);
  await previews.getByRole("button", { name: "Save" }).click();
  await expect(
    // A test Core on "localhost" is refused earlier: not a domain name.
    previews.getByText(
      /Use a domain apart from WeManageIt's own address|is not a domain name/,
    ),
  ).toBeVisible();
  await previews
    .getByLabel(fieldLabel("Preview domain"))
    .fill("preview.example.test");
  await previews.getByRole("button", { name: "Save" }).click();
  await expect(previews.getByText("Saved")).toBeVisible();

  // Adding an editor.
  const people = admin.locator("section", {
    has: admin.getByRole("heading", { name: "People" }),
  });
  await people
    .getByLabel(fieldLabel("Add a person"))
    .selectOption({ label: "site-editor" });
  await people.getByLabel(fieldLabel("Role")).selectOption("editor");
  await people.getByRole("button", { name: "Add" }).click();
  await expect(
    people.getByRole("cell", { name: "site-editor", exact: true }).first(),
  ).toBeVisible();
  await shot(admin, "sites");

  // An editor changes content in forms; the draft saves itself.
  const editorContext = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const editor = await editorContext.newPage();
  editor.on("pageerror", (e) => errors.push(e.message));
  await fixtures(editor, site.id, "site-editor");
  await editor.goto(base);
  await editor.getByLabel(fieldLabel("Username")).fill("site-editor");
  await editor
    .getByLabel(fieldLabel("Password"))
    .fill("browser-editor-password-2026");
  await editor.getByRole("button", { name: "Sign In", exact: true }).click();
  await editor.waitForResponse(
    (r) => r.url().includes("/api/websites/sites") && r.ok(),
  );
  await editor.goto(base + "/#Content");
  const nav = editor.getByRole("navigation", { name: "Main navigation" });
  await expect(nav.getByRole("button", { name: "Content" })).toBeVisible();
  // Code is for administrators.
  await expect(nav.getByRole("button", { name: "Code" })).toHaveCount(0);
  await expect(editor.getByRole("heading", { name: "Content" })).toBeVisible();
  await editor
    .getByLabel(fieldLabel("Story"))
    .fill("Started by gamers who wanted lag-free servers.");
  await expect(editor.getByText("Saved", { exact: true })).toBeVisible();
  assert.deepEqual(
    state.puts.at(-1).operations.map((o) => [o.op, o.path, o.pointer, o.value]),
    [
      [
        "set",
        "pages/about.json",
        "/story",
        "Started by gamers who wanted lag-free servers.",
      ],
    ],
  );
  await expect(editor.getByText("Live:")).toBeVisible();
  await shot(editor, "content");

  // The editor asks for review; they cannot publish.
  await editor.goto(base + "/#Changes");
  const panel = editor.locator(".publish-panel");
  await expect(editor.getByRole("heading", { name: "1 change" })).toBeVisible();
  await expect(
    editor.getByText("Started by gamers who wanted lag-free servers."),
  ).toBeVisible();
  await expect(panel.getByRole("button", { name: "Publish" })).toHaveCount(0);
  await panel
    .getByLabel(fieldLabel("Note for the reviewer"))
    .fill("Story for the About page");
  await panel.getByRole("button", { name: "Request review" }).click();
  await expect(panel.getByText("Waiting for review")).toBeVisible();
  await expect(panel.getByText("Requested by site-editor")).toBeVisible();
  // Editors do not see connection settings.
  await editor.goto(base + "/#Sites");
  await expect(
    editor.getByRole("button", { name: "Connect a website" }),
  ).toHaveCount(0);
  await expect(editor.getByRole("heading", { name: "Previews" })).toHaveCount(
    0,
  );

  // The administrator approves and publishes, then follows the release.
  await fixtures(admin, site.id, "site-admin");
  await admin.goto(base + "/#Changes");
  const adminPanel = admin.locator(".publish-panel");
  await expect(adminPanel.getByText("Requested by site-editor")).toBeVisible();
  await expect(admin.getByText("Story for the About page")).toBeVisible();
  await adminPanel.getByRole("button", { name: "Approve" }).click();
  await expect(adminPanel.getByText("Approved by site-admin")).toBeVisible();
  await adminPanel
    .getByLabel(fieldLabel("Commit message"))
    .fill("Write the About story");
  await shot(admin, "changes");
  await adminPanel.getByRole("button", { name: "Publish" }).click();
  await expect(
    admin.getByRole("heading", { name: /^Live: 4f1c9e2 runs on the site/ }),
  ).toBeVisible();
  await admin.getByRole("button", { name: "See releases" }).click();
  await expect(admin.getByRole("heading", { name: "Releases" })).toBeVisible();
  const rows = admin.locator(".releases-table tbody tr");
  await expect(rows.first()).toContainText("Write the About story");
  await expect(rows.first()).toContainText("Live");
  await expect(rows.nth(1)).toContainText("Failed");

  // A failed release says why and can be deployed again after confirming.
  await admin.getByRole("button", { name: /Update FAQ/ }).click();
  await expect(admin.getByText("answered 503")).toBeVisible();
  await admin.getByRole("button", { name: "Deploy again" }).click();
  const confirm = admin.getByRole("dialog");
  await expect(
    confirm.getByText("If the new container does not run"),
  ).toBeVisible();
  await confirm.getByRole("button", { name: "Deploy" }).click();
  await expect(confirm).toBeHidden();
  assert.deepEqual(state.deployed, ["r0"]);
  await shot(admin, "releases");

  // Phones: the workspace pages fit without sideways scrolling.
  await editor.setViewportSize({ width: 375, height: 812 });
  for (const page of ["Content", "Changes", "Releases", "Preview", "Sites"]) {
    await editor.goto(base + "/#" + page);
    await expect(
      // The "?" beside a title is part of the heading's name.
      editor
        .getByRole("heading", { name: new RegExp("^" + page + "\\b") })
        .first(),
    ).toBeVisible();
    const overflow = await editor.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    assert.equal(overflow, 0, `${page} scrolls sideways on a phone`);
  }
  await shot(editor, "phone-content");

  assert.deepEqual(errors, []);
  console.log("websites browser test passed");
} catch (e) {
  await shot(admin, "failure");
  throw e;
} finally {
  await browser.close();
  server?.kill();
}
