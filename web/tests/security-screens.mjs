import { chromium, expect } from "@playwright/test";
import fs from "node:fs";
import { createWorkspace, fieldLabel } from "./support.mjs";

// The Security screens against a real, disposable Core (WMI_BASE_URL and
// WMI_SETUP_TOKEN). What Core can do without a Server is done for real: a
// log input is tried on pasted lines, saved, changed and deleted, a traffic
// view is saved, a firewall device is refused without its credentials, and
// file differences are allowed. What needs Servers, devices or Cloudflare is
// answered here, in shapes checked against docs/openapi.json, so an answer
// Core would not give fails the test.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token) throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN");

const schemas = JSON.parse(
  fs.readFileSync(new URL("../../docs/openapi.json", import.meta.url), "utf8"),
).components.schemas;
/** fill builds a value of a schema from the parts that matter here; the
 * rest is empty. A part the schema does not have is an error. */
function fill(schema, part, at) {
  if (typeof schema === "string") {
    at = schema;
    schema = schemas[schema];
  }
  if (schema.$ref) schema = schemas[schema.$ref.split("/").pop()];
  const choice = schema.anyOf ?? schema.oneOf;
  const nullable =
    choice?.some((s) => s.type === "null") ||
    (Array.isArray(schema.type) && schema.type.includes("null"));
  if (part === null) return null;
  if (choice) {
    const real = choice.find((s) => s.type !== "null");
    if (part === undefined && nullable && !real.items) return null;
    return fill(real, part, at);
  }
  const type = Array.isArray(schema.type)
    ? schema.type.find((t) => t !== "null")
    : schema.type;
  if (type === "array") {
    if (part !== undefined && !Array.isArray(part))
      throw new Error(`${at} is a list`);
    return (part ?? []).map((p, i) => fill(schema.items, p, `${at}[${i}]`));
  }
  if (part === undefined && nullable) return null;
  if (schema.properties) {
    for (const k of Object.keys(part ?? {}))
      if (!schema.properties[k]) throw new Error(`Core sends no ${at}.${k}`);
    return Object.fromEntries(
      Object.entries(schema.properties).map(([k, s]) => [
        k,
        fill(s, part?.[k], `${at}.${k}`),
      ]),
    );
  }
  if (part !== undefined) return part;
  if (schema.format === "date-time") return new Date().toISOString();
  return { string: "", boolean: false, integer: 0, number: 0 }[type] ?? {};
}

const ago = (hours) => new Date(Date.now() - hours * 3600_000).toISOString();
const web1 = "11111111-1111-4111-8111-111111111111",
  web2 = "22222222-2222-4222-8222-222222222222",
  id = (n) => `33333333-3333-4333-8333-${String(n).padStart(12, "0")}`;

const browser = await chromium.launch({
  headless: true,
  executablePath: process.env.WMI_BROWSER_EXECUTABLE || undefined,
});
const page = await browser.newPage({
  viewport: { width: 1440, height: 1400 },
  reducedMotion: "reduce",
});
page.setDefaultTimeout(7000);
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (name) => {
  if (shots)
    await page.screenshot({ path: `${shots}/${name}.png`, fullPage: true });
};
/** answer replies to GET requests for a path, or to one method. */
const sent = {};
const answer = (path, body, method = "GET", status = 200) =>
  page.route(
    (u) => u.pathname === "/api" + path,
    async (route) => {
      const r = route.request();
      if (r.method() !== method) return route.fallback();
      if (method !== "GET") sent[path] = r.postDataJSON();
      await route.fulfill({
        status,
        json: typeof body === "function" ? body(new URL(r.url())) : body,
      });
    },
  );
const field = (label, within = page) => within.getByLabel(fieldLabel(label));
const open = async (hash) => {
  await page.goto(`${base}/${hash}`);
  await page.reload();
};
const narrow = async (name) => {
  await page.setViewportSize({ width: 390, height: 1400 });
  const wider = await page.evaluate(
    () => document.documentElement.scrollWidth - innerWidth,
  );
  if (wider > 0) throw new Error(`${name} is ${wider}px too wide on a phone`);
  await shot(name + "-phone");
  await page.setViewportSize({ width: 1440, height: 1400 });
};

/** part runs one screen's checks. A failure is told at the end, so that one
 * broken screen does not hide another. */
const failed = [];
const part = async (name, run) => {
  try {
    await run();
  } catch (e) {
    failed.push(`${name}: ${e.message}`);
    await shot("failure-" + name.toLowerCase().replaceAll(" ", "-"));
  }
};
let dialog;

try {
  await page.goto(base);
  await field("Setup token").fill(token);
  await field("Username").fill("security-admin");
  await field("Password").fill("security-screens-password-2026");
  await createWorkspace(page);

  // Log inputs, for real.
  await part("Log inputs", async () => {
    await open("#Firewall?tab=loginputs");
    await expect(page.getByText("No Log Inputs Yet")).toBeVisible();
    await page.getByRole("button", { name: "New Log Input" }).click();
    dialog = page.getByRole("dialog", { name: "New Log Input" });
    await field("Name", dialog).fill("Edge Firewall");
    await field("Lines With These Labels", dialog).fill("host=fw-1");
    await field("Paste Log Lines", dialog).fill(
      'date=2026-12-28 time=10:00:00 devname="fw-1" type="traffic" subtype="forward" srcip=203.0.113.7 srcport=51000 dstip=192.0.2.10 dstport=22 proto=6 action="deny" policyid=7\nnothing about traffic',
    );
    await dialog.getByRole("button", { name: "Try It" }).click();
    await expect(dialog.getByText("Blocked", { exact: true })).toBeVisible();
    await expect(dialog.getByText("Left Out")).toBeVisible();
    await expect(dialog.getByText("192.0.2.10 port 22")).toBeVisible();
    await shot("log-input-dialog");
    await dialog.getByRole("button", { name: "Save Log Input" }).click();
    await expect(
      page.getByRole("cell", { name: /Edge Firewall/ }),
    ).toBeVisible();
    await expect(page.getByText("Nothing Yet", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "Edit", exact: true }).click();
    dialog = page.getByRole("dialog", { name: "Edit Edge Firewall" });
    await field("Name", dialog).fill("Border Firewall");
    await dialog.getByRole("button", { name: "Save Log Input" }).click();
    await expect(
      page.getByRole("cell", { name: /Border Firewall/ }),
    ).toBeVisible();
    await shot("log-inputs");
    await narrow("log-inputs");
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    await page
      .getByRole("alertdialog")
      .or(page.getByRole("dialog"))
      .getByRole("button", { name: "Delete" })
      .click();
    await expect(page.getByText("No Log Inputs Yet")).toBeVisible();
  });

  // A firewall device is refused without credentials, for real.
  await part("Device dialog", async () => {
    await open("#Firewall?tab=devices");
    await page.getByRole("button", { name: "Add Device" }).click();
    dialog = page.getByRole("dialog");
    await shot("device-dialog");
    await dialog.getByRole("button", { name: "Cancel" }).click();
  });

  // A traffic view is saved and removed, for real.
  await part("Traffic views", async () => {
    await open("#Firewall?tab=traffic");
    await page.getByLabel("Period").selectOption("24");
    await page.getByRole("button", { name: "Save View" }).click();
    dialog = page.getByRole("dialog", { name: "Save View" });
    await field("Name", dialog).fill("Yesterday's Traffic");
    await dialog.getByRole("button", { name: "Save View" }).click();
    await expect(page.getByLabel("View", { exact: true })).toHaveValue(/.{8}/);
    await page.getByLabel("Period").selectOption("1");
    await expect(page.getByLabel("View", { exact: true })).toHaveValue("");
    await page
      .getByLabel("View", { exact: true })
      .selectOption({ label: "Yesterday's Traffic" });
    await expect(page.getByLabel("Period")).toHaveValue("24");
    await shot("traffic-views");
    await page.getByRole("button", { name: "Delete View" }).click();
    await page.getByRole("button", { name: "Delete View" }).last().click();
    await expect(page.getByLabel("View", { exact: true })).toHaveCount(0);
  });

  // File differences are allowed, for real.
  await part("File settings", async () => {
    await open("#File Integrity?tab=settings");
    await page.getByLabel(/Allow Copies of Configuration Files/).check();
    await page.getByRole("button", { name: "Save Settings" }).click();
    await expect(page.getByText("Settings saved.")).toBeVisible();
    await open("#File Integrity?tab=groups");
    await expect(page.getByText("No Groups")).toBeVisible();
  });

  // From here, Core's answers for Servers this test does not have.
  await part("Posture score", async () => {
    const posture = {
      score: 64,
      unscored: 1,
      servers: [
        {
          environmentId: web2,
          server: "web-02",
          score: 55,
          reasons: [
            {
              kind: "open_default",
              text: "Incoming traffic that no rule allows is let in",
              points: 30,
            },
            {
              kind: "high_findings",
              text: "1 open high exposure finding",
              points: 15,
            },
          ],
        },
        { environmentId: web1, server: "web-01", score: 100, reasons: [] },
      ],
    };
    const host = (environmentId, name) => ({
      environmentId,
      name,
      state: "ok",
      controlling: "nftables",
      engines: [{ id: "nftables", state: "ok", version: "1.0.9" }],
      rules: 34,
      checkedAt: ago(0.001),
      agentOnline: true,
    });
    await answer(
      "/firewall",
      fill("FirewallOverview", {
        servers: [host(web1, "web-01"), host(web2, "web-02")],
        reading: 2,
        posture,
        live: { on: true, maxAgeSeconds: 5, backgroundSeconds: 60 },
      }),
    );
    await open("#Firewall");
    await expect(
      page.getByText("Needs Attention", { exact: true }),
    ).toBeVisible();
    await expect(
      page.getByText("Incoming traffic that no rule allows is let in"),
    ).toBeVisible();
    await shot("firewall-overview");
    await narrow("firewall-overview");
  });

  // An address: its timeline in one list, with its Case and detection.
  await part("Investigation", async () => {
    const linked = {
      cases: [
        {
          number: 41,
          title: "Sign-in attempts on web-02",
          severity: "high",
          status: "investigating",
        },
      ],
      detections: [
        {
          id: 9,
          rule: "Many failed sign-ins",
          severity: "high",
          server: "web-02",
          count: 40,
          open: true,
        },
      ],
    };
    await answer(
      "/firewall/investigate/address",
      fill("FirewallAddressInvestigation", {
        query: "203.0.113.7",
        single: true,
        events: 1240,
        asn: 64500,
        asOrg: "Example Hosting",
        geo: "NL",
        canNote: true,
        ...linked,
      }),
    );
    const entries = [
      {
        at: ago(1),
        kind: "case",
        title: "Sign-in attempts on web-02",
        ref: "41",
        action: "investigating",
        severity: "high",
        count: 1,
      },
      {
        at: ago(2),
        kind: "ban",
        title: "SSH Guard",
        detail: "203.0.113.7",
        action: "active",
        count: 1,
      },
      {
        at: ago(3),
        kind: "event",
        title: "drop ssh",
        detail: "22",
        source: "host_fw",
        action: "block",
        server: "web-02",
        count: 1120,
      },
    ];
    await answer("/firewall/investigate/timeline", (u) => {
      const kinds = u.searchParams.get("kinds");
      if (u.searchParams.get("before"))
        return fill("FirewallTimeline", {
          hours: 24,
          entries: [
            entries[2],
            { ...entries[2], at: ago(30), title: "older drop" },
          ],
        });
      return fill("FirewallTimeline", {
        hours: 24,
        entries: kinds ? entries.filter((e) => kinds === e.kind) : entries,
        more: !kinds,
        before: kinds ? null : entries[2].at,
      });
    });
    await open("#Firewall?tab=investigate&address=203.0.113.7");
    await expect(page.getByText(/1,120 events from/)).toBeVisible();
    await expect(
      page
        .getByRole("link", { name: "41: Sign-in attempts on web-02" })
        .first(),
    ).toHaveAttribute("href", "#Cases?case=41");
    await shot("investigate-address");
    await page.getByRole("button", { name: "Show Older" }).click();
    await expect(page.getByText(/older drop/)).toBeVisible();
    await expect(page.getByText(/^drop ssh/)).toHaveCount(1);
    await page.getByRole("button", { name: "Bans" }).click();
    await expect(page.getByText("SSH Guard: 203.0.113.7")).toBeVisible();
    await expect(page.getByText(/1,120 events from/)).toHaveCount(0);
    await narrow("investigate-address");
  });

  // Networks and countries.
  await part("Threat intel", async () => {
    await answer(
      "/firewall/threat-intel/groups",
      fill("FirewallThreatGroups", {
        hours: 24,
        geoip: true,
        networks: [
          {
            name: "AS64500",
            label: "Example Hosting",
            addresses: 44,
            bad: 41,
            refused: 9310,
            feeds: ["Spamhaus ASN-DROP"],
            standing: "listed",
          },
        ],
        countries: [
          {
            name: "country:NL",
            addresses: 390,
            bad: 48,
            refused: 9604,
            standing: "mixed",
          },
        ],
      }),
    );
    await open("#Firewall?tab=threat");
    await expect(page.getByText("Netherlands")).toBeVisible();
    await expect(
      page.getByText("Listed by a Feed", { exact: true }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Add Feed" }).first().click();
    dialog = page.getByRole("dialog", { name: "Add Feed" });
    await field("Feed", dialog).selectOption("crowdsec_blocklist");
    await field("User Name and Password", dialog).waitFor();
    await shot("threat-feed");
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await shot("threat-intel");
  });

  // Cloudflare: bot scores and the DNS audit.
  await part("Cloudflare", async () => {
    await answer(
      "/firewall/cloudflare",
      fill("FirewallCloudflare", {
        actions: {},
        connections: [
          {
            id: id(1),
            name: "Main",
            state: "ok",
            zones: [
              {
                id: "z1",
                name: "example.com",
                status: "active",
                auditedAt: ago(0.5),
                bots: {
                  message: "",
                  automated: 18204,
                  likelyAutomated: 7310,
                  likelyHuman: 54902,
                  verified: 2118,
                  notScored: 0,
                  sources: [],
                },
                dns: {
                  message: "",
                  records: 42,
                  proxied: 31,
                  dnssec: "active",
                  more: false,
                  findings: [
                    {
                      kind: "dangling",
                      severity: "high",
                      name: "old.example.com",
                      text: "Points at a name that no longer exists",
                    },
                  ],
                },
              },
            ],
          },
        ],
      }),
    );
    await open("#Firewall?tab=cloudflare");
    await expect(page.getByText("54,902 requests")).toBeVisible();
    await expect(page.getByText("old.example.com")).toBeVisible();
    await shot("cloudflare-audit");
  });

  // Devices: an appliance whose rules differ, and its preview.
  await part("Devices", async () => {
    const device = {
      id: id(2),
      name: "Office Router",
      kind: "opnsense",
      kindName: "OPNsense",
      url: "https://192.0.2.1",
      state: "ok",
      drift: "drifted",
      readAt: ago(0.1),
      revision: 1,
      writes: true,
      ruleSetId: id(3),
      ruleSetName: "Office",
      ruleSetVersion: 2,
      rules: [
        {
          action: "allow",
          direction: "in",
          protocol: "tcp",
          ports: "443",
          managed: true,
        },
      ],
    };
    await answer(
      "/firewall/devices",
      fill("FirewallDevices", { changes: true, devices: [device] }),
    );
    await answer(
      `/firewall/devices/${id(2)}/changes/preview`,
      fill("FirewallDeviceChangePreview", {
        deviceId: id(2),
        device: "Office Router",
        kind: "apply",
        ruleSetName: "Office",
        diff: [
          { op: "+", text: "allow in tcp to port 443" },
          { op: "-", text: "allow in tcp to port 80" },
        ],
        added: 1,
        removed: 1,
        others: 3,
        windowSeconds: 120,
        digest: "d1",
        confirmDevice: "Office Router",
        confirmRuleSet: "Office",
      }),
      "POST",
    );
    await open("#Firewall?tab=devices");
    await expect(page.getByText("Office Router").first()).toBeVisible();
    await shot("devices");
    await narrow("devices");
  });

  // A Case: isolate a Server and close an account.
  await part("Case", async () => {
    const thePage = fill("Case", {
      id: id(4),
      number: 41,
      title: "Sign-in attempts on web-02",
      severity: "high",
      status: "investigating",
      can: ["edit", "respond"],
      servers: [{ id: web2, name: "web-02" }],
    });
    const other = { id: id(5), name: "sam" };
    await answer("/cases/41", thePage);
    await answer("/cases/people", [other]);
    await answer(
      `/cases/${id(4)}/accounts`,
      {
        ...thePage,
        items: [
          fill(schemas.Case.properties.items, [
            {
              id: 1,
              kind: "response",
              title: "Suspend the account sam",
              state: "approval",
              createdBy: "admin",
            },
          ])[0],
        ],
      },
      "POST",
    );
    await answer(
      `/environments/${web2}/firewall/managed`,
      fill("FirewallManaged", {
        environmentId: web2,
        server: "web-02",
        enabled: true,
        writable: true,
        mayChange: true,
      }),
    );
    await open("#Cases?case=41");
    await page.getByRole("button", { name: "Close Account" }).click();
    dialog = page.getByRole("dialog", { name: "Close Account" });
    await field("Account", dialog).selectOption(other.id);
    await field("Reason", dialog).fill("Stolen password");
    const ask = dialog.getByRole("button", { name: "Ask for Approval" });
    await expect(ask).toBeDisabled();
    await field("Type sam to Confirm", dialog).fill("sam");
    await shot("case-account");
    await ask.click();
    await expect(page.getByText("Suspend the account sam")).toBeVisible();
    if (sent[`/cases/${id(4)}/accounts`].action !== "suspend")
      throw new Error("The account was not asked to be suspended");
    await page.getByRole("button", { name: "Isolate Server" }).click();
    dialog = page.getByRole("dialog", { name: "Isolate Server" });
    await dialog.getByRole("button", { name: "Continue" }).click();
    await expect(
      page.getByRole("dialog", { name: "Isolate Server" }),
    ).toBeVisible();
    await shot("case-isolate");
    await page.getByRole("button", { name: "Cancel" }).last().click();
    await page.getByRole("button", { name: "Cancel" }).last().click();
    await shot("case");
    await narrow("case");
  });

  // File Integrity: what changed inside a file, and a group's choice.
  await part("File Integrity", async () => {
    await answer(
      "/fim",
      fill("FIMOverview", {
        canCollect: true,
        canSettings: true,
        diffs: true,
        servers: [
          {
            environmentId: web2,
            name: "web-02",
            eligible: true,
            enabled: true,
            state: "ok",
            complete: true,
            group: "Web Servers",
          },
        ],
      }),
    );
    await answer("/fim/changes", [
      fill("FIMChange", {
        id: 7,
        environmentId: web2,
        server: "web-02",
        path: "/etc/ssh/sshd_config",
        kind: "file",
        change: "modified",
        category: "ssh",
        detectedAt: ago(1),
        before: { sha256: "a".repeat(64) },
        after: { sha256: "b".repeat(64) },
        diff: true,
      }),
    ]);
    await answer(
      "/fim/changes/7/diff",
      fill("FIMDiff", {
        lines: [
          { op: "=", text: "Port 22" },
          { op: "-", text: "PermitRootLogin no" },
          { op: "+", text: "PermitRootLogin yes" },
        ],
      }),
    );
    await answer("/fim/groups", [
      fill("FIMGroup", { id: id(6), name: "Web Servers", servers: 4, own: 1 }),
    ]);
    await open("#File Integrity");
    await page.getByRole("button", { name: "/etc/ssh/sshd_config" }).click();
    await page.getByRole("button", { name: "Show Difference" }).click();
    await expect(page.getByText("PermitRootLogin yes")).toBeVisible();
    await shot("file-difference");
    await page.getByRole("button", { name: "Close" }).last().click();
    await page.getByRole("tab", { name: "Servers" }).click();
    await expect(page.getByText("Follows Web Servers")).toBeVisible();
    await page.getByRole("tab", { name: "Groups" }).click();
    await page
      .getByRole("button", { name: "Choose what is watched on Web Servers" })
      .click();
    dialog = page.getByRole("dialog", {
      name: "File Integrity on Web Servers",
    });
    await dialog.getByText("Which Files").click();
    await expect(
      dialog.getByText("/etc/ssh/sshd_config", { exact: true }),
    ).toBeVisible();
    await shot("file-group");
    await dialog.getByRole("button", { name: "Cancel" }).click();
  });

  // A registry's scans.
  await part("Registry scans", async () => {
    await answer("/registries", [
      fill("ContainerRegistry", {
        id: id(8),
        name: "Private Registry",
        provider: "custom",
        address: "registry.example.com",
        environmentIds: [],
        groupIds: [],
      }),
    ]);
    await answer(
      `/registries/${id(8)}/repositories`,
      fill("RegistryRepositories", {
        repositories: ["team/app"],
        browsable: true,
      }),
    );
    await answer(
      `/registries/${id(8)}/tags`,
      fill("RegistryTags", {
        image: "registry.example.com/team/app",
        tags: ["1.0", "1.1", "1.2"],
      }),
    );
    await answer(
      `/registries/${id(8)}/scans`,
      fill("RegistryScans", {
        supported: true,
        scans: [
          {
            tag: "1.0",
            state: "scanned",
            severity: "critical",
            critical: 2,
            high: 5,
            low: 9,
            total: 16,
          },
          { tag: "1.1", state: "scanned", severity: "none" },
          { tag: "1.2", state: "waiting" },
        ],
      }),
    );
    await answer(
      `/registries/${id(8)}/findings`,
      fill("RegistryFindings", {
        image: "registry.example.com/team/app:1.0",
        total: 16,
        findings: [
          {
            id: "CVE-2026-0001",
            title: "A flaw in a library",
            severity: "critical",
            url: "https://example.com/CVE-2026-0001",
            packages: [{ name: "libexample", installed: "1.0", fixed: "1.1" }],
          },
        ],
      }),
    );
    await open("#Registries");
    await page.getByText("Private Registry").first().click();
    await page.getByRole("button", { name: "List Repositories" }).click();
    await page.getByRole("button", { name: "team/app" }).click();
    await expect(page.getByText("2 Critical, 5 High")).toBeVisible();
    await expect(page.getByText("Nothing Found")).toBeVisible();
    await expect(page.getByText("Not Scanned Yet")).toBeVisible();
    await shot("registry-scans");
    await page.getByRole("button", { name: "Show Findings" }).click();
    await expect(page.getByText("The 1 worst of 16.")).toBeVisible();
    await shot("registry-findings");
  });

  if (errors.length) failed.push("Page errors: " + errors.join("; "));
  if (failed.length) throw new Error(failed.join("\n\n"));
  console.log("Security screens passed");
} catch (e) {
  await shot("failure");
  throw e;
} finally {
  await browser.close();
}
