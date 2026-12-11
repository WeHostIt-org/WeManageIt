// The pages a standalone app keeps leave out what belongs to modules it
// does not serve (docs/EDITIONS.md), and name the app.
import { assert, test } from "../modules/observe/lib/testing";
import {
  editionFromStatus,
  fullEdition,
  serverTabServed,
  setEdition,
} from "./edition";
import { contributions } from "../modules/marketplace/Contributions";
import { domainTlsLabel, whereLabel } from "../modules/status/model";

const monitorIt = editionFromStatus({
  edition: "status",
  product: "WeMonitorIt",
  family: "WeManageIt",
  modules: [
    "agents",
    "alerts",
    "auth",
    "environments",
    "jobs",
    "notify",
    "uptime",
  ],
});

test("labels that name Core say the app's name", () => {
  setEdition(monitorIt);
  try {
    assert.equal(whereLabel.core, "WeMonitorIt only");
    assert.equal(whereLabel["core+agents"], "WeMonitorIt and agents");
    assert.equal(whereLabel.agents, "Agents only");
    assert.equal(domainTlsLabel.internal, "WeMonitorIt's own authority");
  } finally {
    setEdition(fullEdition);
  }
  assert.equal(whereLabel.core, "WeManageIt only");
});

test("an app without plugins asks Core for no plugin contributions", async () => {
  setEdition(monitorIt);
  try {
    // Without the plugins module this must not call the API (there is no
    // fetch here, so a call would reject).
    assert.deepEqual(await contributions(), []);
  } finally {
    setEdition(fullEdition);
  }
});

test("a Server's page in WeMonitorIt keeps only the overview", () => {
  const tabs = [
    "overview",
    "containers",
    "statistics",
    "networks",
    "volumes",
    "images",
    "software",
    "host",
    "observe",
    "fail2ban",
    "crowdsec",
    "cost",
  ];
  assert.deepEqual(
    tabs.filter((t) => serverTabServed(monitorIt, t)),
    ["overview"],
  );
  assert.deepEqual(
    tabs.filter((t) => serverTabServed(fullEdition, t)),
    tabs,
  );
});
