// WeRecoverIt (the backup edition, docs/WERECOVERIT.md) keeps backup
// policies, repositories, snapshots and restores with the Servers whose
// agents run them, and leaves out what only other parts of WeManageIt use.
import { assert, test } from "../modules/observe/lib/testing";
import {
  backupGateServed,
  editionFromStatus,
  editionHome,
  editionRuns,
  fullEdition,
  pageServed,
  procedureStepServed,
  serverTabServed,
} from "./edition";

// The modules Core's backup edition serves (internal/edition).
const recoverIt = editionFromStatus({
  edition: "backup",
  product: "WeRecoverIt",
  family: "WeManageIt",
  modules: [
    "agents",
    "alerts",
    "api",
    "audit",
    "auth",
    "backuppolicies",
    "backups",
    "certificates",
    "chatops",
    "clienterrors",
    "encryption",
    "environments",
    "health",
    "jobs",
    "live",
    "metrics",
    "notify",
    "opentelemetry",
    "procedures",
    "replicas",
    "resources",
    "schedules",
    "servicelogs",
    "settings",
    "versions",
  ],
});

test("WeRecoverIt opens on Backups and keeps the pages backups need", () => {
  assert.equal(editionHome(recoverIt, true), "Backups");
  for (const p of [
    "Backups",
    "Servers",
    "Environments",
    "Procedures",
    "Schedules",
    "Executions",
  ])
    assert.ok(pageServed(recoverIt, p), p);
  for (const p of [
    "Containers",
    "Shared configuration",
    "Image updates",
    "Update proposals",
    "Supply chain",
    "Network inventory",
    "Devices",
    "Vulnerabilities",
    "Compose stacks",
    "Marketplace",
  ])
    assert.ok(!pageServed(recoverIt, p), p);
  assert.ok(/backup policies/.test(editionRuns(recoverIt)));
});

test("a Server's page in WeRecoverIt keeps only its overview", () => {
  const tabs = ["overview", "containers", "software", "host", "observe"];
  assert.deepEqual(
    tabs.filter((t) => serverTabServed(recoverIt, t)),
    ["overview"],
  );
});

test("Procedures in WeRecoverIt offer only the backup steps", () => {
  const steps = [
    "git.sync",
    "compose.deploy",
    "image.pull",
    "image.updates",
    "vulnerability.scan",
    "checkout.run",
    "build.run",
    "action.run",
    "plugin:x:y",
    "database.backup",
    "backup.run",
    "backup.restoretest",
    "backup.verify",
    "backup.replicate",
  ];
  assert.deepEqual(
    steps.filter((s) => procedureStepServed(recoverIt, s)),
    [
      "database.backup",
      "backup.run",
      "backup.restoretest",
      "backup.verify",
      "backup.replicate",
    ],
  );
  assert.ok(steps.every((s) => procedureStepServed(fullEdition, s)));
  assert.ok(!procedureStepServed(recoverIt, "unknown.step"));
});

test("the backup gate shows only where updates consult it", () => {
  assert.ok(!backupGateServed(recoverIt));
  assert.ok(backupGateServed(fullEdition));
  assert.ok(
    backupGateServed(
      editionFromStatus({
        edition: "vulnerabilities",
        product: "WeSecureIt",
        family: "WeManageIt",
        modules: ["vulnerabilities", "backuppolicies"],
      }),
    ),
  );
});
