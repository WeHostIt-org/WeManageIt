// Network Inventory in a real browser against the built app (npm run build),
// with Core's API mocked: the prefix tree and a reservation that keeps its
// key, adding an object from its kind's fields, deleting with the list of
// what depends on it, a rack from both sides, the map with its table,
// findings, a DNS change, a previewed import, a viewer who only reads, and
// no sideways scroll at 320 px.
//
//   node tests/network-inventory.mjs [dist]
//
// WMI_TEST_SHOTS, when set, is a folder for screenshots.
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};
const ago = (hours) => new Date(Date.now() - hours * 3_600_000).toISOString();

const f = (key, label, type, over = {}) => ({ key, label, type, ...over });
const name = f("name", "Name", "text", { required: true });
const kinds = [
  ["sites", "Sites", "Site", [name, f("location", "Location", "text")]],
  [
    "racks",
    "Racks",
    "Rack",
    [
      name,
      f("site", "Site", "ref", { ref: "sites", required: true }),
      f("units", "Height (units)", "number", {
        min: 1,
        max: 60,
        default: "42",
      }),
    ],
  ],
  ["vlan-groups", "VLAN Groups", "VLAN Group", [name]],
  [
    "vlans",
    "VLANs",
    "VLAN",
    [
      f("vid", "Number", "number", { min: 1, max: 4094, required: true }),
      name,
      f("group", "Group", "ref", { ref: "vlan-groups" }),
      f("status", "Status", "choice", {
        options: ["active", "reserved"],
        default: "active",
      }),
    ],
  ],
  ["routing-domains", "Routing Domains", "Routing Domain", [name]],
  [
    "devices",
    "Devices",
    "Device",
    [
      name,
      f("role", "Role", "choice", {
        options: ["server", "switch", "router"],
        default: "server",
      }),
      f("status", "Status", "choice", {
        options: ["active", "planned"],
        default: "active",
      }),
      f("site", "Site", "ref", { ref: "sites" }),
      f("rack", "Rack", "ref", { ref: "racks" }),
      f("unit", "Lowest unit", "number", { min: 1, max: 60 }),
    ],
  ],
  [
    "interfaces",
    "Interfaces",
    "Interface",
    [
      name,
      f("device", "Device", "ref", { ref: "devices", required: true }),
      f("mac", "MAC address", "mac"),
    ],
  ],
  [
    "cables",
    "Cables",
    "Cable",
    [
      f("name", "Label", "text"),
      f("a", "From", "ref", { ref: "interfaces", required: true }),
      f("b", "To", "ref", { ref: "interfaces", required: true }),
    ],
  ],
  [
    "power-feeds",
    "Power Feeds",
    "Power Feed",
    [name, f("rack", "Rack", "ref", { ref: "racks", required: true })],
  ],
  [
    "prefixes",
    "Prefixes",
    "Prefix",
    [
      f("prefix", "Prefix", "cidr", {
        required: true,
        help: "A network, such as 192.0.2.0/24.",
      }),
      f("routingDomain", "Routing domain", "ref", { ref: "routing-domains" }),
      f("status", "Status", "choice", {
        options: ["active", "container"],
        default: "active",
      }),
      f("role", "Role", "text"),
      f("site", "Site", "ref", { ref: "sites" }),
      f("vlan", "VLAN", "ref", { ref: "vlans" }),
      f("pool", "Hand out every address", "bool"),
    ],
  ],
  [
    "ranges",
    "Ranges",
    "Range",
    [
      f("start", "First address", "ip", { required: true }),
      f("end", "Last address", "ip", { required: true }),
    ],
  ],
  [
    "addresses",
    "Addresses",
    "Address",
    [
      f("address", "Address", "ip", { required: true }),
      f("routingDomain", "Routing domain", "ref", { ref: "routing-domains" }),
      f("status", "Status", "choice", {
        options: ["assigned", "reserved", "dhcp"],
        default: "assigned",
      }),
      f("interface", "Interface", "ref", { ref: "interfaces" }),
      f("dnsName", "DNS name", "dns"),
      f("mac", "MAC address", "mac"),
    ],
  ],
].map(([key, label, singular, fields]) => ({ key, label, singular, fields }));

let count = 0;
const object = (kind, title, values = {}, refs = {}, over = {}) => ({
  id: `00000000-0000-4000-8000-${String(++count).padStart(12, "0")}`,
  kind,
  name: title,
  values: {
    ...values,
    ...Object.fromEntries(Object.entries(refs).map(([k, r]) => [k, r.id])),
  },
  refs: Object.fromEntries(
    Object.entries(refs).map(([k, r]) => [k, { id: r.id, name: r.name }]),
  ),
  description: "",
  tags: [],
  fields: {},
  source: "manual",
  lastSeen: null,
  version: 1,
  updatedAt: ago(20),
  updatedBy: "ada",
  canWrite: true,
  ...over,
});
const site = object("sites", "Main Building", { location: "Example Street 1" });
const rack = object("racks", "A1", { units: 12 }, { site });
const group = object("vlan-groups", "Main Building");
const vlan = object(
  "vlans",
  "Servers",
  { vid: 20, status: "active" },
  { group },
);
const office = object(
  "vlans",
  "Office",
  { vid: 30, status: "active" },
  { group },
);
const device = (title, role, unit, height, face) => ({
  ...object("devices", title, { role, status: "active", unit }, { site, rack }),
  unit,
  height,
  face,
});
const router = device("core-router", "router", 12, 1, "both");
const sw = device("access-switch-1", "switch", 11, 1, "front");
const server = device("edge-1", "server", 5, 2, "front");
const eth0 = object(
  "interfaces",
  "eth0",
  { mac: "00:00:5e:00:53:01" },
  { device: server },
  { source: "agent", lastSeen: ago(0.2) },
);
const port = object("interfaces", "port 4", {}, { device: sw });
const cable = object("cables", "C-104", {}, { a: eth0, b: port });
const branch = (prefix, depth, used, over = {}, refs = {}) => ({
  ...object(
    "prefixes",
    prefix,
    { prefix, status: "active", role: "", ...over.values },
    refs,
  ),
  depth,
  used,
  size: "254",
  free: "120",
  addresses: 40,
  next: "192.0.2.12",
  canReserve: true,
  ...over,
  ...(over.values
    ? {
        values: {
          prefix,
          role: "",
          status: "active",
          ...over.values,
          ...Object.fromEntries(
            Object.entries(refs).map(([k, r]) => [k, r.id]),
          ),
        },
      }
    : {}),
});
const tree = [
  branch("192.0.0.0/16", 0, 41, {
    values: { status: "container", role: "Everything" },
    next: "",
  }),
  branch(
    "192.0.2.0/24",
    1,
    78,
    { values: { role: "Production" }, description: "Web and databases" },
    { site, vlan },
  ),
  branch("192.0.3.0/24", 1, 96, {}, { vlan: office }),
  branch("2001:db8::/64", 0, 0.001, {
    size: "18446744073709551615",
    free: "18446744073709551600",
    next: "2001:db8::1",
  }),
];
const addresses = [
  object(
    "addresses",
    "192.0.2.10",
    {
      address: "192.0.2.10",
      status: "assigned",
      dnsName: "web.example.com",
      mac: "00:00:5e:00:53:01",
    },
    { interface: eth0 },
    { source: "agent", lastSeen: ago(0.2) },
  ),
  object(
    "addresses",
    "192.0.2.11",
    { address: "192.0.2.11", status: "reserved" },
    {},
    { reservedUntil: ago(-20), description: "Deploy of web" },
  ),
];
const lists = {
  sites: [site],
  racks: [rack],
  "vlan-groups": [group],
  vlans: [vlan, office],
  "routing-domains": [object("routing-domains", "Lab")],
  devices: [router, sw, server],
  interfaces: [eth0, port],
  cables: [cable],
  "power-feeds": [object("power-feeds", "Feed A", {}, { rack })],
  prefixes: tree,
  ranges: [
    object("ranges", "192.0.2.100 - 192.0.2.150", {
      start: "192.0.2.100",
      end: "192.0.2.150",
    }),
  ],
  addresses,
};
const settings = {
  discovery: true,
  cloud: false,
  minutes: 15,
  staleDays: 30,
  approveDns: true,
  approvalGroups: [],
  version: 2,
};
const finding = (id, kind, subject, detail, over = {}) => ({
  id,
  kind,
  subject,
  detail,
  routingDomainId: "",
  addressId: "",
  mac: "",
  firstSeen: ago(30),
  lastSeen: ago(1),
  ignored: false,
  reason: "",
  decidedBy: "",
  ...over,
});
const source = (kind, ref, title, over = {}) => ({
  kind,
  ref,
  name: title,
  enabled: true,
  routingDomainId: "",
  state: "ok",
  message: "",
  checkedAt: ago(0.2),
  interfaces: 3,
  neighbours: 12,
  routes: [],
  ...over,
});
const answers = {
  "/ipam/kinds": kinds,
  "/ipam/tree": tree,
  "/ipam/search": [{ ...addresses[0], where: "edge-1 eth0, 192.0.2.0/24" }],
  [`/ipam/racks/${rack.id}/elevation`]: {
    rack,
    units: 12,
    slots: [router, sw, server],
    loose: [object("devices", "Power Strip", { role: "power" })],
    power: lists["power-feeds"],
    used: 4,
  },
  "/ipam/topology": {
    nodes: [router, sw, server].map((d) => ({
      id: d.id,
      name: d.name,
      role: d.values.role,
      site: "Main Building",
      status: "active",
    })),
    links: [
      {
        a: server.id,
        b: sw.id,
        aInterface: "eth0",
        bInterface: "port 4",
        kind: "cable",
        label: "C-104",
      },
      {
        a: server.id,
        b: router.id,
        aInterface: "eth0",
        bInterface: "lan",
        kind: "seen",
        label: "",
      },
    ],
    truncated: false,
  },
  "/ipam/discovery": {
    settings,
    ranAt: ago(0.2),
    sources: [
      source("agent", "e1", "edge-1", {
        routes: [
          {
            destination: "default",
            gateway: "192.0.2.1",
            interface: "eth0",
            metric: 100,
          },
        ],
      }),
      source("agent", "e2", "edge-2", {
        state: "failed",
        message: "The agent needs an update to report its network",
      }),
      source("dhcp", "p1", "Example DHCP", { enabled: false }),
    ],
    findings: [
      finding(
        "f1",
        "duplicate",
        "192.0.2.10",
        "Several devices answer for it: edge-1, 00:00:5e:00:53:99",
      ),
      finding(
        "f2",
        "unknown",
        "192.0.2.77",
        "edge-1 sees it on eth0 as 00:00:5e:00:53:77",
        { mac: "00:00:5e:00:53:77" },
      ),
      finding("f3", "unseen", "192.0.2.200", "No Server has ever seen it", {
        ignored: true,
        reason: "A printer",
        decidedBy: "ada",
      }),
    ],
  },
  "/ipam/dns": {
    approve: true,
    zones: [
      {
        id: "z1",
        name: "example.com",
        provider: "p1",
        zone: "1",
        routingDomainId: "",
        ttl: 3600,
      },
    ],
    changes: [
      {
        id: "c1",
        at: ago(26),
        requestedBy: "ada",
        state: "applied",
        message: "",
        decidedBy: "grace",
        finishedAt: ago(25),
        rows: [
          {
            key: "k0",
            zone: "example.com",
            type: "A",
            name: "db.example.com",
            from: "",
            to: "192.0.2.20",
            result: "Done",
          },
        ],
      },
    ],
  },
  "/ipam/dns/drift": {
    matches: 14,
    errors: [],
    rows: [
      {
        key: "k1",
        zone: "example.com",
        type: "A",
        name: "web.example.com",
        state: "different",
        have: "192.0.2.9",
        want: "192.0.2.10",
      },
      {
        key: "k2",
        zone: "example.com",
        type: "A",
        name: "old.example.com",
        state: "extra",
        have: "192.0.2.3",
        want: "",
      },
    ],
  },
  "/iam/groups": [],
  "/environments": [],
  "/stacks": [],
  "/auth/status": { setupRequired: false },
  "/settings": { instanceName: "Example", refreshSeconds: 600 },
  "/me/sections": { hidden: [], sidebarCollapsed: false, locks: {} },
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const errors = [];
async function start(width, height, role = "admin", colorScheme = "dark") {
  const context = await browser.newContext({
    viewport: { width, height },
    reducedMotion: "reduce",
    colorScheme,
  });
  const sent = [];
  let refuse = 0;
  await context.route("http://wmi.test/**", async (route) => {
    const request = route.request(),
      url = new URL(request.url());
    if (!url.pathname.startsWith("/api/")) {
      const file = path.join(
        dist,
        url.pathname === "/" ? "index.html" : url.pathname,
      );
      if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
      return route.fulfill({
        body: fs.readFileSync(file),
        contentType: types[path.extname(file)] || "application/octet-stream",
      });
    }
    const p = url.pathname.slice(4);
    if (p === "/me")
      return route.fulfill({
        json: { id: "u1", username: "ada", role, displayName: "Ada" },
      });
    if (p.startsWith("/ipam") && request.method() !== "GET") {
      sent.push([request.method(), p + url.search, request.postDataJSON()]);
      if (refuse-- > 0)
        return route.fulfill({ status: 503, json: { error: "Try again" } });
      if (p === "/ipam/reservations")
        return route.fulfill({
          json: {
            key: "k",
            prefix: { id: tree[1].id, name: tree[1].name },
            created: true,
            addresses: [object("addresses", "192.0.2.12")],
            prefixes: [],
          },
        });
      if (p === "/ipam/import")
        return route.fulfill({
          json: {
            created: 2,
            updated: 1,
            unchanged: 4,
            skipped: ["Line 9: tenants are not kept"],
            preview: request.postDataJSON().preview,
            byKind: {},
          },
        });
      return route.fulfill({ json: {} });
    }
    // Discovery and DNS answer only those who manage the inventory.
    if (role === "viewer" && /^\/ipam\/(discovery|dns)/.test(p))
      return route.fulfill({
        status: 403,
        json: { error: "This needs the Inventory management right" },
      });
    const reads = (o) =>
      role === "viewer" ? { ...o, canWrite: false, canReserve: false } : o;
    const uses = p.match(/^\/ipam\/objects\/([a-z-]+)\/[^/]+\/dependants$/);
    if (uses)
      return route.fulfill({
        json:
          uses[1] === "devices"
            ? [
                {
                  kind: "interfaces",
                  id: port.id,
                  name: "access-switch-1 port 4",
                  effect: "removed",
                },
                {
                  kind: "cables",
                  id: cable.id,
                  name: "C-104",
                  effect: "removed",
                },
              ]
            : [],
      });
    const list = p.match(/^\/ipam\/objects\/([a-z-]+)$/);
    if (list)
      return route.fulfill({
        json: {
          items: lists[list[1]].map(reads),
          total: lists[list[1]].length,
        },
      });
    if (p === "/ipam/tree") return route.fulfill({ json: tree.map(reads) });
    if (p === "/events") return route.abort();
    if (p in answers) return route.fulfill({ json: answers[p] });
    return route.fulfill({ status: 404, json: { error: "Not found" } });
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("http://wmi.test/#Network%20inventory");
  await page
    .locator("h1:visible", { hasText: "Network Inventory" })
    .first()
    .waitFor();
  await page
    .getByRole("table", { name: "Prefixes" })
    .getByText("2001:db8::/64")
    .waitFor();
  return { page, sent, context, fail: (n) => (refuse = n) };
}
const shoot = async (page, title) => {
  if (!shots) return;
  await page.waitForTimeout(300);
  await page.screenshot({
    path: path.join(shots, "network-" + title + ".png"),
    fullPage: true,
  });
};
// A field's hint is a button that carries its label too.
const field = (scope, label) =>
  scope.locator("input, select, textarea").and(
    scope.getByLabel(
      // A required field's label ends in a mark.
      new RegExp(
        "^" + label.replace(/[()]/g, "\\$&") + "\\W*(required\\W*)?$",
        "i",
      ),
    ),
  );
const over = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
const tab = async (page, title) => {
  await page.getByRole("tab", { name: title }).click();
  await page.getByRole("tabpanel").waitFor();
};
const menu = async (page, row, item) => {
  await row.getByRole("button", { name: /^More/ }).click();
  await page.getByRole("menuitem", { name: item }).click();
};

try {
  const { page, sent, context, fail } = await start(1440, 1000);
  await shoot(page, "prefixes");
  const row = (table, text) =>
    page
      .getByRole("table", { name: table })
      .getByRole("row")
      .filter({ hasText: text });
  await row("Prefixes", "192.0.3.0/24").getByText("96%").waitFor();
  await row("Prefixes", "2001:db8").getByText("about 10^19").first().waitFor();

  // A reservation that is sent again keeps its key.
  await menu(page, row("Prefixes", "192.0.2.0/24"), "Reserve");
  let form = page.getByRole("dialog", { name: "Reserve in 192.0.2.0/24" });
  await field(form, "DNS Name").fill("web2.example.com");
  await shoot(page, "reserve");
  fail(1);
  await form.getByRole("button", { name: "Reserve", exact: true }).click();
  await form.getByText("Try again").waitFor();
  await form.getByRole("button", { name: "Reserve", exact: true }).click();
  await page.getByRole("dialog").getByText("192.0.2.12").waitFor();
  const [first, second] = sent.splice(0);
  assert.equal(first[1], "/ipam/reservations");
  assert.deepEqual(first, second);
  assert.equal(first[2].dnsName, "web2.example.com");
  await page.getByRole("button", { name: "Done" }).click();

  await row("Prefixes", "192.0.2.0/24")
    .getByRole("button", { name: /^Addresses/ })
    .click();
  await row("Addresses in 192.0.2.0/24", "web.example.com").waitFor();
  await page.getByRole("button", { name: "Add Address" }).click();
  form = page.getByRole("dialog", { name: "Add Address" });
  assert.equal(await field(form, "Address").inputValue(), "192.0.2.12");
  await field(form, "Interface").selectOption({ label: "edge-1 / eth0" });
  await field(form, "Tags").fill("web, blue");
  await field(form, "Custom Fields").fill("no colon");
  await form.getByRole("button", { name: "Save Address" }).click();
  await form.getByText("as a name, a colon and a value").waitFor();
  await field(form, "Custom Fields").fill("Owner: Team A");
  await shoot(page, "add-address");
  await form.getByRole("button", { name: "Save Address" }).click();
  await form.waitFor({ state: "hidden" });
  const added = sent.pop();
  assert.deepEqual(added.slice(0, 2), ["POST", "/ipam/objects/addresses"]);
  assert.equal(added[2].values.interface, eth0.id);
  assert.deepEqual(added[2].tags, ["web", "blue"]);
  assert.deepEqual(added[2].fields, { Owner: "Team A" });

  // Deleting lists what goes too, and asks for the name.
  await tab(page, "Devices");
  await shoot(page, "devices");
  await menu(page, row("Devices", "access-switch-1"), "Delete Device");
  form = page.getByRole("dialog", { name: "Delete Device access-switch-1" });
  await form.getByText("C-104").waitFor();
  const gone = form.getByRole("button", { name: "Delete Device" });
  assert.ok(await gone.isDisabled());
  await field(form, "Type access-switch-1 to Confirm").fill("access-switch-1");
  await shoot(page, "delete");
  await gone.click();
  await form.waitFor({ state: "hidden" });
  assert.deepEqual(sent.pop().slice(0, 2), [
    "DELETE",
    `/ipam/objects/devices/${sw.id}?confirm=access-switch-1`,
  ]);

  await tab(page, "VLANs");
  await page
    .getByRole("table", { name: "Main Building" })
    .getByText("21-29")
    .waitFor();
  await shoot(page, "vlans");

  await tab(page, "Sites and Racks");
  await row("Racks", "A1")
    .getByRole("button", { name: /^Elevation/ })
    .click();
  await page.getByText("4 of 12 units used, fed by Feed A.").waitFor();
  await page
    .getByRole("table", { name: "Front of the rack" })
    .getByRole("row", { name: /5-6 edge-1/ })
    .waitFor();
  assert.equal(
    await page
      .getByRole("table", { name: "Rear of the rack" })
      .getByText("edge-1")
      .count(),
    0,
  );
  await shoot(page, "elevation");

  await tab(page, "Map");
  await row("Links", "core-router").getByText("Seen by an Agent").waitFor();
  await shoot(page, "map");

  await tab(page, "Discovery");
  await row("Findings", "192.0.2.10").getByText("Used Twice").waitFor();
  assert.equal(await row("Findings", "192.0.2.200").count(), 0);
  await shoot(page, "discovery");
  await row("Findings", "192.0.2.77")
    .getByRole("button", { name: /^Write Down/ })
    .click();
  await page.waitForTimeout(300);
  assert.deepEqual(
    sent.splice(0).map((s) => s[1]),
    ["/ipam/objects/addresses", "/ipam/discovery/run"],
  );
  await row("Findings", "192.0.2.10")
    .getByRole("button", { name: /^Ignore/ })
    .click();
  form = page.getByRole("dialog", { name: "Ignore 192.0.2.10" });
  await field(form, "Reason").fill("A failover pair");
  await form.getByRole("button", { name: "Ignore Finding" }).click();
  await form.waitFor({ state: "hidden" });
  assert.deepEqual(sent.pop()[2], { ignored: true, reason: "A failover pair" });

  // A record that is not in the plan cannot be chosen.
  await tab(page, "DNS");
  await row("Records that differ", "old.example.com").waitFor();
  assert.equal(
    await row("Records that differ", "old.example.com")
      .getByRole("checkbox")
      .count(),
    0,
  );
  await page.getByLabel("Choose A web.example.com").check();
  await shoot(page, "dns");
  await page.getByRole("button", { name: "Change 1 Record" }).click();
  await page.getByRole("button", { name: "Ask for Approval" }).click();
  await page.waitForTimeout(300);
  assert.deepEqual(sent.pop(), [
    "POST",
    "/ipam/dns/changes",
    { records: ["k1"] },
  ]);

  // An import is previewed first.
  await tab(page, "Import and Export");
  await field(page, "Made By").selectOption("csv");
  await field(page, "The File Lists").selectOption("sites");
  await field(page, "File").setInputFiles({
    name: "sites.csv",
    mimeType: "text/csv",
    buffer: Buffer.from("name\nLab\n"),
  });
  await page.getByRole("button", { name: "Preview Import" }).click();
  await page.getByText("It would add 2 and change 1.").waitFor();
  await shoot(page, "import");
  await page.getByRole("button", { name: "Import 3 Objects" }).click();
  await page.getByText("Added 2 and changed 1.").waitFor();
  assert.deepEqual(
    sent.splice(0).map((s) => s[2].preview),
    [true, false],
  );

  await tab(page, "Settings");
  await field(page, "Look Every (Minutes)").fill("30");
  await page.getByRole("button", { name: "Save Settings" }).click();
  await page.getByText("Settings saved.").waitFor();
  assert.equal(sent.pop()[2].minutes, 30);
  await shoot(page, "settings");

  await page
    .getByRole("searchbox", { name: "Search the network inventory" })
    .fill("192.0.2.10");
  await row("Search results", "edge-1 eth0, 192.0.2.0/24").waitFor();
  await shoot(page, "search");
  assert.ok((await over(page)) <= 0);
  await context.close();

  // A viewer reads, and is offered nothing that changes anything.
  const viewer = await start(1440, 900, "viewer", "light");
  await shoot(viewer.page, "viewer-light");
  for (const title of ["Discovery", "DNS", "Settings"])
    assert.equal(
      await viewer.page.getByRole("tab", { name: title }).count(),
      0,
      title,
    );
  for (const title of ["Prefixes", "Devices", "Sites and Racks", "VLANs"]) {
    await tab(viewer.page, title);
    const panel = viewer.page.getByRole("tabpanel");
    await panel.getByRole("table").first().waitFor();
    for (const button of [/^Add /, /^Edit/, /^More/, /^Reserve/])
      assert.equal(
        await panel.getByRole("button", { name: button }).count(),
        0,
        `${title} offers ${button}`,
      );
  }
  await viewer.context.close();

  const phone = await start(320, 700);
  await shoot(phone.page, "phone");
  for (const title of [
    "Prefixes",
    "Addresses",
    "VLANs",
    "Sites and Racks",
    "Devices",
    "Cables",
    "Map",
    "Discovery",
    "DNS",
    "Import and Export",
    "Settings",
  ]) {
    await tab(phone.page, title);
    await phone.page.waitForTimeout(300);
    assert.ok(
      (await over(phone.page)) <= 0,
      title + " scrolls sideways at 320 px",
    );
  }
  await phone.context.close();
  assert.deepEqual(errors, []);
  console.log("ok  network inventory");
} finally {
  await browser.close();
}
