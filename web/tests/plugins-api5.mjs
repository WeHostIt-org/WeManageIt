import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Plugin API 5 against the real server with Deno (set DENO_BIN for the
// server), using the example plugin in tests/fixtures/plugin-api5, which
// keeps its data in its own storage: a table paged and searched by its
// source, a row action whose multi-select and conditional fields start at
// the row's values, a detail form read from a handler, a deep link into a
// row's detail, a list of rules, a code field refreshing its tab, a typed
// New flow, a secret shown once, text and block results, a file field, a
// danger form and tabs that depend on the connected edition.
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

// pack writes a .wmip bundle: a gzipped ustar archive.
function pack(dir) {
  const files = [];
  const walk = (d, prefix) => {
    for (const e of fs.readdirSync(d, { withFileTypes: true })) {
      if (e.isDirectory()) walk(path.join(d, e.name), prefix + e.name + "/");
      else files.push([prefix + e.name, fs.readFileSync(path.join(d, e.name))]);
    }
  };
  walk(dir, "");
  files.sort(([a], [b]) => (a < b ? -1 : 1));
  const blocks = [];
  for (const [name, body] of files) {
    const h = Buffer.alloc(512);
    h.write(name, 0, 100);
    h.write("0000644\0", 100);
    h.write("0000000\0", 108);
    h.write("0000000\0", 116);
    h.write(body.length.toString(8).padStart(11, "0") + "\0", 124);
    h.write("00000000000\0", 136);
    h.fill(" ", 148, 156);
    h.write("0", 156);
    h.write("ustar\0", 257);
    h.write("00", 263);
    let sum = 0;
    for (const b of h) sum += b;
    h.write(sum.toString(8).padStart(6, "0") + "\0 ", 148);
    blocks.push(h, body, Buffer.alloc((512 - (body.length % 512)) % 512));
  }
  blocks.push(Buffer.alloc(1024));
  return zlib.gzipSync(Buffer.concat(blocks));
}
const fixture = path.join(
  path.dirname(
    new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1"),
  ),
  "fixtures",
  "plugin-api5",
);
const plugin = "dev.wemanageit.fixture-mesh";
const password = "browser-api5-password-2026";

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({
  viewport: { width: 1440, height: 1000 },
  acceptDownloads: true,
});
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/plugins-api5-${name}.png`,
      fullPage: true,
    });
}
async function call(urlPath, data, method = "POST") {
  const res = await page.request.fetch(base + urlPath, {
    method,
    headers,
    data,
  });
  assert.ok(res.ok(), urlPath + ": " + (await res.text()));
  return res.json();
}
async function connect(edition) {
  const p = await call(`/api/plugins/${plugin}`, undefined, "GET");
  await call(
    `/api/plugins/${plugin}/connection`,
    { values: { instance: "mesh", edition }, revision: p.revision },
    "PUT",
  );
  await call(`/api/plugins/${plugin}/connection/test`);
}
const tab = (name) => page.getByRole("tab", { name, exact: true }).click();
const dialog = (title) =>
  page.getByRole("dialog").filter({ hasText: title }).last();
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("mesh-admin");
  await page.getByLabel(fieldLabel("Password")).fill(password);
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();

  // Install the example from an uploaded bundle, connected self-hosted.
  const up = await page.request.fetch(base + "/api/plugins/uploads", {
    method: "POST",
    headers,
    data: pack(fixture),
  });
  assert.ok(up.ok(), await up.text());
  const upload = await up.json();
  const job = await call("/api/plugins/install", {
    source: upload.source,
    id: upload.manifest.id,
    version: upload.manifest.version,
    digest: upload.digest,
  });
  for (let i = 0; ; i++) {
    const j = await call("/api/jobs/" + job.id, undefined, "GET");
    if (j.state === "succeeded") break;
    assert.ok(i < 60 && j.state !== "failed", "install: " + j.state);
    await page.waitForTimeout(500);
  }
  await connect("selfhosted");
  await page.goto(`${base}/#plugin/${plugin}/peers`);
  await page.getByRole("button", { name: "Load demo data" }).click();
  await expect(page.getByText("Loaded demo data for mesh")).toBeVisible();

  // Capabilities: self-hosted has no Traffic tab.
  await expect(page.getByRole("tab", { name: "Settings" })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Traffic" })).toHaveCount(0);

  // Paging by the source: total pages, Next and Previous.
  await expect(page.getByText("Page 1 of 3")).toBeVisible();
  await expect(page.getByText("25 items")).toBeVisible();
  await page.getByRole("button", { name: "Next", exact: true }).click();
  await expect(page.getByText("Page 2 of 3")).toBeVisible();
  await expect(page.getByRole("button", { name: "Open web-11" })).toBeVisible();
  await page.getByRole("button", { name: "Next", exact: true }).click();
  await expect(page.getByText("Page 3 of 3")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Next", exact: true }),
  ).toBeDisabled();
  // A link column opens the service in a new tab.
  const link = page.getByRole("link", { name: /mesh\.example\/peers\/p21/ });
  await expect(link).toHaveAttribute("href", "https://mesh.example/peers/p21");
  await expect(link).toHaveAttribute("rel", "noopener noreferrer");

  // Search on the server starts again at page 1.
  await page.getByRole("searchbox", { name: "Search Peers" }).fill("web-2");
  await expect(page.getByText("6 items")).toBeVisible();
  await expect(page.getByRole("button", { name: "Open web-25" })).toBeVisible();
  await expect(page.getByText(/^Page /)).toHaveCount(0);
  await page.getByRole("searchbox", { name: "Search Peers" }).fill("");
  await expect(page.getByText("Page 1 of 3")).toBeVisible();
  await shot("peers");

  // A row action starts at the row's values: groups as a multi-select
  // searched by its handler, and SSH users only while SSH is on.
  await page.getByRole("button", { name: "Actions for p2" }).click();
  await page
    .getByRole("listitem")
    .getByRole("button", { name: "Change", exact: true })
    .click();
  const change = dialog("Change: p2");
  await expect(change.getByLabel("Name")).toHaveValue("web-02");
  const groups = change.getByRole("group", { name: /^Groups/ });
  await expect(groups.getByRole("checkbox", { name: "staff" })).toBeChecked();
  await expect(groups.getByRole("checkbox", { name: "all" })).toBeChecked();
  await expect(groups.getByText("2 chosen")).toBeVisible();
  await expect(change.getByLabel("SSH users")).toHaveCount(0);
  await groups.getByRole("searchbox", { name: "Search Groups" }).fill("team-0");
  await groups.getByRole("checkbox", { name: "team-03" }).check();
  // Chosen values stay listed while the search shows others.
  await expect(groups.getByRole("checkbox", { name: "staff" })).toBeChecked();
  await change.getByLabel("Mesh SSH").check();
  await expect(change.getByLabel("SSH users")).toBeVisible();
  await shot("change");
  await change.getByLabel("Mesh SSH").uncheck();
  await expect(change.getByLabel("SSH users")).toHaveCount(0);
  await change.getByRole("button", { name: "Change", exact: true }).click();
  await expect(
    page.getByText("Changed web-02: all, staff, team-03"),
  ).toBeVisible();

  // A detail's form starts at what its values handler reads.
  await page.getByRole("button", { name: "Open web-03" }).click();
  const detail = dialog("Peer: web-03");
  await expect(detail.getByLabel("Login expires")).toHaveValue("7d");
  await expect(detail.getByLabel("Approved")).not.toBeChecked();
  await detail.getByLabel("Login expires").selectOption("24h");
  await detail.getByLabel("Approved").check();
  await detail.getByRole("button", { name: "Save login settings" }).click();
  await expect(detail.getByText("Saved web-03: expires 24h")).toBeVisible();
  await expect(detail.getByLabel("Login expires")).toHaveValue("24h");
  await expect(detail.getByLabel("Approved")).toBeChecked();
  await detail.getByRole("button", { name: "Close dialog" }).click();

  // A deep link opens a row's detail, here one on the last page.
  await page.goto(`${base}/#plugin/${plugin}/peers?detail=p25`);
  const linked = dialog("Peer: p25");
  await expect(linked.getByText("web-25").first()).toBeVisible({
    timeout: 20000,
  });
  assert.equal(new URL(page.url()).hash, `#plugin/${plugin}/peers`);
  await linked.getByRole("button", { name: "Close dialog" }).click();

  // A list of rules, each with multi-selects and a field for TCP and
  // UDP only.
  await tab("Policies");
  await page.getByRole("button", { name: "New policy" }).first().click();
  const policy = dialog("New policy");
  await policy.getByLabel("Name").fill("Web");
  const rule = (n) => policy.locator(".plugin-list-items > li").nth(n);
  await expect(policy.locator(".plugin-list-items > li")).toHaveCount(1);
  await expect(
    rule(0).getByRole("button", { name: "Remove Rules 1" }),
  ).toBeDisabled();
  await rule(0)
    .getByRole("group", { name: /^Sources/ })
    .getByRole("checkbox", { name: "staff" })
    .check();
  await rule(0)
    .getByRole("group", { name: /^Destinations/ })
    .getByRole("checkbox", { name: "servers" })
    .check();
  await expect(rule(0).getByLabel("Ports")).toHaveCount(0);
  await rule(0).getByLabel("Protocol").selectOption("tcp");
  await rule(0).getByLabel("Ports").fill("443");
  await policy.getByRole("button", { name: "Add to Rules" }).first().click();
  await rule(1)
    .getByRole("group", { name: /^Sources/ })
    .getByRole("checkbox", { name: "ops" })
    .check();
  await rule(1)
    .getByRole("group", { name: /^Destinations/ })
    .getByRole("checkbox", { name: "all" })
    .check();
  await rule(1).getByLabel("Protocol").selectOption("icmp");
  await shot("policy");
  await policy.getByRole("button", { name: "New policy" }).first().click();
  await expect(page.getByText("Created Web with 2 rules")).toBeVisible();
  await expect(page.getByText("staff → servers tcp 443")).toBeVisible();

  // A code field; importing refreshes the tab's table.
  const code = page.getByLabel(/^Policy/);
  await code.fill("name: Ops\nrules:\n  - ops all icmp");
  // The sidebar has an Import page too.
  await page
    .getByRole("region", { name: "Import a policy" })
    .getByRole("button", { name: "Import", exact: true })
    .click();
  await expect(page.getByText("Imported Ops")).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "ops → all icmp" }),
  ).toBeVisible();

  // A typed New flow: pick the kind, then fill in that kind's form.
  await tab("Resources");
  await page.getByRole("button", { name: "New resource" }).first().click();
  const kind = dialog("New resource");
  await kind.getByLabel("Kind").selectOption("subnet");
  await kind.getByRole("button", { name: "New resource" }).first().click();
  const subnet = dialog("New subnet resource");
  await subnet.getByLabel("Name").fill("LAN");
  await subnet.getByLabel("Subnet").fill("10.0.0.0/24");
  await subnet.getByRole("button", { name: "Create resource" }).first().click();
  await expect(subnet).toHaveCount(0);
  await expect(page.getByRole("cell", { name: "10.0.0.0/24" })).toBeVisible();

  // A secret shown once, then blocks and text from actions.
  await tab("Setup keys");
  await page.getByRole("button", { name: "Create key" }).first().click();
  const create = dialog("Create key");
  await create.getByLabel("Name").fill("Servers");
  await expect(
    create
      .getByRole("group", { name: /^Auto groups/ })
      .getByRole("checkbox", { name: "servers" }),
  ).toBeChecked();
  await create.getByRole("button", { name: "Create key" }).first().click();
  const secret = dialog("Setup key for Servers");
  await expect(secret.getByText("it is shown only once")).toBeVisible();
  assert.match(await secret.locator("code").textContent(), /^[0-9A-F]{32}$/);
  await shot("secret");
  await secret.getByRole("button", { name: "Done" }).click();
  await expect(page.getByRole("cell", { name: "servers" })).toBeVisible();
  await page.getByRole("button", { name: /^Actions for/ }).click();
  await page
    .getByRole("listitem")
    .getByRole("button", { name: "Usage", exact: true })
    .click();
  const usage = dialog("Usage: Servers");
  await expect(
    usage.getByText("Peers that join with Servers are added to servers."),
  ).toBeVisible();
  await usage.getByRole("button", { name: "Close dialog" }).click();
  await page.getByRole("button", { name: "Export" }).click();
  const exported = dialog("Export");
  await expect(exported.locator("pre")).toHaveText(
    "name,groups,uses\nServers,servers,0",
  );
  await expect(exported.getByRole("button", { name: "Copy" })).toBeVisible();
  await exported.getByRole("button", { name: "Close dialog" }).click();

  // A file field and a danger form that asks first.
  await tab("Settings");
  await page.getByLabel("Name").fill("Corp");
  const metadata = '<EntityDescriptor entityID="https://idp.example"/>';
  await page.getByLabel(/^SAML metadata/).setInputFiles({
    name: "idp.xml",
    mimeType: "text/xml",
    buffer: Buffer.from(metadata),
  });
  await expect(page.getByText("idp.xml")).toBeVisible();
  await page.getByRole("button", { name: "Import metadata" }).first().click();
  await expect(
    page.getByText(`Imported Corp from idp.xml (${metadata.length} bytes)`),
  ).toBeVisible();
  const remove = page.getByRole("button", { name: "Delete the account" });
  await expect(remove).toHaveClass(/danger/);
  await page.getByLabel("Type the account's domain").fill("mesh.example");
  await remove.click();
  const sure = dialog("Every peer, policy and key is deleted");
  await expect(sure).toBeVisible();
  await shot("danger");
  await sure.getByRole("button", { name: "Cancel" }).click();

  // On Cloud, the Traffic tab shows and identity providers do not.
  await connect("cloud");
  await page.goto(`${base}/#plugin/${plugin}/settings`);
  // The connection changed behind the page's back: read it again.
  await page.reload();
  await expect(page.getByRole("tab", { name: "Traffic" })).toBeVisible();
  await expect(page.getByText("SAML metadata")).toHaveCount(0);
  await tab("Traffic");
  await expect(page.getByText("10 loaded", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Load more" }).click();
  await expect(page.getByText("20 loaded", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Load more" }).click();
  await expect(page.getByText("All 23 loaded")).toBeVisible();
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
  await shot("traffic");

  // The review names where alert levels come from.
  await page.goto(`${base}/#Marketplace`);
  await page
    .getByRole("navigation", { name: "Marketplace sections" })
    .getByRole("button", { name: /^Installed/ })
    .click();
  await page
    .locator("main article", { hasText: "Fixture Mesh" })
    .getByRole("button")
    .first()
    .click();
  await tab("Permissions");
  await expect(
    page.getByText(/Notification \(level from severity\)/),
  ).toBeVisible();

  assert.deepEqual(errors, []);
  console.log("plugin API 5 browser checks passed");
} finally {
  await browser.close();
  server?.kill();
}
