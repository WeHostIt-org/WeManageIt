import { assert, test } from "../modules/observe/lib/testing";
import {
  adminHidden,
  copySection,
  isOptional,
  tabIn,
  withSection,
  lockReason,
  pageSection,
  pageSlug,
  sectionCatalogue,
  visible,
  type SectionView,
} from "./sections";
import { pageAreas, type Page } from "./workspaces";

test("every page has its own section name", () => {
  const seen = new Set<string>();
  for (const p of Object.keys(pageAreas) as Page[]) {
    const key = pageSection(p);
    assert.match(key, /^[a-z0-9-]{1,60}\/[a-z0-9-]{1,60}$/, p);
    assert.ok(!seen.has(key), key + " is used twice");
    seen.add(key);
  }
  assert.equal(pageSection("Settings"), "");
  assert.equal(pageSlug("Identity & access"), "identity-access");
  assert.equal(pageSection("Alert rules"), "observe/alert-rules");
});

// Core maps its event types to these sections (internal/sections
// eventSections); each must still name a page or workspace here.
test("the sections Core maps notifications to exist", () => {
  const known = new Set(
    sectionCatalogue().flatMap((e) => [e.key, ...e.pages.map((p) => p.key)]),
  );
  for (const s of [
    "infrastructure/monitoring",
    "infrastructure/environments",
    "infrastructure/containers",
    "infrastructure/compose-stacks",
    "infrastructure/image-updates",
    "infrastructure/update-proposals",
    "security-access/supply-chain",
    "infrastructure/network-inventory",
    "infrastructure/devices",
    "infrastructure/docker-swarm",
    "infrastructure/proxmox",
    "security-access/vulnerabilities",
    "security-access/compliance",
    "security-access/fail2ban",
    "security-access/tenants",
    "security-access/crowdsec",
    "security-access/intrusion-protection",
    "backup-recovery/backups",
    "status/monitors",
    "incidents/incidents",
    "observe/alert-rules",
    "observe/data-sources",
    "observe/snapshots",
    "observe/query-library",
    "automation",
    "automation/change-calendar",
    "automation/recent-changes",
    "ai/ai-usage",
    "automation/executions",
    "automation/procedures",
    "automation/runbooks",
    "automation/approvals",
    "automation/flows",
    "overview/cost",
    "notifications/sources",
    "integrations",
  ])
    assert.ok(known.has(s), s);
});

test("locks beat the person's choice; a page hides with its workspace", () => {
  const view: SectionView = {
    hidden: ["websites", "observe/traces", "status"],
    sidebarCollapsed: false,
    locks: {
      status: { mode: "shown", source: "instance" },
      "backup-recovery": { mode: "hidden", source: "group", name: "Finance" },
    },
  };
  assert.equal(visible(view, "websites/sites"), false);
  assert.equal(visible(view, "observe/traces"), false);
  assert.equal(visible(view, "observe/explore"), true);
  assert.equal(visible(view, "status"), true);
  assert.equal(visible(view, "backup-recovery/backups"), false);
  assert.equal(adminHidden(view, "backup-recovery/backups"), true);
  assert.equal(adminHidden(view, "websites/sites"), false);
  assert.equal(visible(view, ""), true);
  assert.equal(
    lockReason({
      mode: "shown",
      source: "group",
      name: "A, B",
      conflict: true,
    }),
    "Always shown for your groups A, B (your groups disagree; shown wins)",
  );
});

test("Databases is a page of its own that hides like any other", () => {
  assert.equal(pageSection("Databases"), "infrastructure/databases");
  const pages = sectionCatalogue().flatMap((e) => e.pages.map((p) => p.key));
  assert.ok(pages.includes("infrastructure/databases"));
  const base = { sidebarCollapsed: false, locks: {} };
  assert.equal(
    visible({ ...base, hidden: [] }, "infrastructure/databases"),
    true,
  );
  assert.equal(
    visible(
      { ...base, hidden: ["infrastructure/databases"] },
      "infrastructure/databases",
    ),
    false,
  );
  const locked: SectionView = {
    ...base,
    hidden: [],
    locks: {
      "infrastructure/databases": { mode: "hidden", source: "instance" },
    },
  };
  assert.equal(visible(locked, "infrastructure/databases"), false);
  assert.equal(adminHidden(locked, "infrastructure/databases"), true);
});

test("Recovery pages hide like any other", () => {
  assert.equal(pageSection("Recovery"), "backup-recovery/recovery");
  assert.equal(
    pageSection("Recovery objectives"),
    "backup-recovery/recovery-objectives",
  );
  const pages = sectionCatalogue().flatMap((e) => e.pages.map((p) => p.key));
  assert.ok(pages.includes("backup-recovery/recovery"));
  assert.ok(pages.includes("backup-recovery/recovery-objectives"));
  assert.equal(pageSection("Recovery plans"), "backup-recovery/recovery-plans");
  assert.ok(pages.includes("backup-recovery/recovery-plans"));
  assert.equal(pageSection("Recovery runs"), "backup-recovery/recovery-runs");
  assert.ok(pages.includes("backup-recovery/recovery-runs"));
  assert.equal(
    pageSection("Recovery drills"),
    "backup-recovery/recovery-drills",
  );
  assert.ok(pages.includes("backup-recovery/recovery-drills"));
  const base = { sidebarCollapsed: false, locks: {} };
  assert.equal(
    visible(
      { ...base, hidden: ["backup-recovery/recovery-objectives"] },
      "backup-recovery/recovery-objectives",
    ),
    false,
  );
});

test("a tab of issues, docs and the like shows once it is turned on", () => {
  const key = copySection("Infrastructure", "Issues"),
    view: SectionView = { hidden: [], sidebarCollapsed: false, locks: {} };
  assert.ok(isOptional(key) && !isOptional("infrastructure/alerts"));
  assert.ok(!visible(view, key) && !tabIn(view, "Infrastructure", "Issues"));
  assert.ok(tabIn(view, "Infrastructure", "Alerts"));
  // Turning it on names it, and off leaves nothing behind.
  const on = { ...view, ...withSection(view, key, true) };
  assert.deepEqual([on.hidden, on.added], [[], [key]]);
  assert.ok(visible(on, key) && tabIn(on, "Infrastructure", "Issues"));
  assert.ok(!visible(on, copySection("Observe", "Issues")));
  assert.deepEqual(withSection(on, key, false), { hidden: [], added: [] });
  assert.deepEqual(withSection(on, "infrastructure/alerts", false), {
    hidden: ["infrastructure/alerts"],
    added: [key],
  });
  // An administrator turns it on for people, or takes it away.
  const lock = (mode: "shown" | "hidden", of = key): SectionView => ({
    ...on,
    added: mode === "shown" ? [] : [key],
    locks: { [of]: { mode, source: "instance" } },
  });
  assert.ok(visible(lock("shown"), key));
  assert.ok(!visible(lock("hidden"), key));
  assert.ok(!visible(lock("hidden", "work/issues"), key));
});

test("a workspace's own tab of a page hides on its own, and with an administrator's lock", () => {
  const key = copySection("Infrastructure", "Alerts"),
    view = { hidden: [] as string[], sidebarCollapsed: false, locks: {} };
  assert.equal(key, "infrastructure/alerts");
  assert.ok(
    sectionCatalogue().some((e) =>
      e.pages.some((p) => p.key === key && p.copy && p.page === "Alerts"),
    ),
  );
  assert.ok(visible(view, key));
  // Hiding the page keeps the tab, and hiding the tab keeps the page.
  assert.ok(visible({ ...view, hidden: ["overview/alerts", "overview"] }, key));
  const without = { ...view, hidden: [key] };
  assert.ok(!visible(without, key) && visible(without, "overview/alerts"));
  assert.ok(visible(without, copySection("Status", "Alerts")));
  assert.ok(!visible({ ...view, hidden: ["infrastructure"] }, key));
  // An administrator who hid the page, or its workspace, hid it everywhere,
  // even where they always show the tab.
  for (const lock of ["overview/alerts", "overview"]) {
    const locked: SectionView = {
      ...view,
      locks: {
        [lock]: { mode: "hidden", source: "instance" },
        [key]: { mode: "shown", source: "instance" },
      },
    };
    assert.ok(!visible(locked, key) && adminHidden(locked, key), lock);
  }
  assert.ok(
    adminHidden(
      { ...view, locks: { [key]: { mode: "hidden", source: "instance" } } },
      key,
    ),
  );
});
