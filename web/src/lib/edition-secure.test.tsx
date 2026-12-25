// WeSecureIt (the vulnerabilities edition, docs/WESECUREIT.md) keeps scans,
// findings, the software inventory and fixes behind approvals, with the
// Containers and Images pages they act on, and leaves out what only other
// parts of WeManageIt use.
import { assert, test } from "../modules/observe/lib/testing";
import {
  editionFromStatus,
  editionHome,
  editionRuns,
  fullEdition,
  isStandalone,
  pageServed,
  procedureStepServed,
  serverTabServed,
  serves,
} from "./edition";

// The modules Core's vulnerabilities edition serves (internal/edition).
const secureIt = editionFromStatus({
  edition: "vulnerabilities",
  product: "WeSecureIt",
  family: "WeManageIt",
  modules: [
    "agents",
    "alerts",
    "api",
    "approvals",
    "audit",
    "auth",
    "backups",
    "certificates",
    "chatops",
    "clienterrors",
    "containers",
    "encryption",
    "environments",
    "firewall",
    "health",
    "jobs",
    "live",
    "metrics",
    "notify",
    "opentelemetry",
    "procedures",
    "registries",
    "replicas",
    "resources",
    "schedules",
    "secanalytics",
    "secrets",
    "servicelogs",
    "settings",
    "software",
    "supplychain",
    "updatebot",
    "versions",
    "vulnerabilities",
  ],
});

test("WeSecureIt opens on Vulnerabilities and keeps the pages fixes need", () => {
  assert.ok(isStandalone(secureIt));
  assert.equal(editionHome(secureIt, true), "Vulnerabilities");
  for (const p of [
    "Vulnerabilities",
    "Software",
    "Supply chain",
    "Containers",
    "Images",
    "Registries",
    "Update proposals",
    "Approvals",
    "Servers",
    "Environments",
    "Procedures",
    "Schedules",
    "Firewall",
    "Detections",
    "File Integrity",
    "Cases",
    "Assessments",
    "Hunt",
    "Secrets",
    "Secret Scanning",
    "Security Reports",
  ])
    assert.ok(pageServed(secureIt, p), p);
  for (const p of [
    "Compose stacks",
    "Image builds",
    "Image updates",
    "Git repositories",
    "Hosts",
    "Terminals",
    "Marketplace",
    "Fleets",
    "Network inventory",
    "Devices",
    "Monitors",
    "Fail2ban",
  ])
    assert.ok(!pageServed(secureIt, p), p);
  assert.ok(/vulnerability/.test(editionRuns(secureIt)));
});

test("a Server's page in WeSecureIt keeps containers, images and software", () => {
  const tabs = [
    "overview",
    "containers",
    "images",
    "software",
    "host",
    "observe",
    "cost",
  ];
  assert.deepEqual(
    tabs.filter((t) => serverTabServed(secureIt, t)),
    ["overview", "containers", "images", "software"],
  );
});

test("Procedures in WeSecureIt offer image pulls, scans and Core's backup", () => {
  const steps = [
    "git.sync",
    "compose.deploy",
    "image.pull",
    "image.updates",
    "vulnerability.scan",
    "build.run",
    "action.run",
    "plugin:x:y",
    "database.backup",
    "backup.run",
  ];
  assert.deepEqual(
    steps.filter((s) => procedureStepServed(secureIt, s)),
    ["image.pull", "vulnerability.scan", "database.backup"],
  );
});

// The pages WeSecureIt keeps check these before calling into other parts:
// fixes change no stacks, run no builds or plugin updates and take no
// backups; Containers offer no terminals or moves; Volumes browse no host
// files; Registries scope to no Fleets groups.
test("WeSecureIt leaves out the parts its pages would otherwise call", () => {
  for (const m of [
    "stacks",
    "builds",
    "git",
    "plugins",
    "backuppolicies",
    "terminals",
    "moves",
    "hosts",
    "fleets",
    "teleport",
  ]) {
    assert.ok(!serves(secureIt, m), m);
    assert.ok(serves(fullEdition, m), m);
  }
});
