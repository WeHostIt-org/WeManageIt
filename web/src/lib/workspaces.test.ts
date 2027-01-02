import { assert, test } from "../modules/observe/lib/testing";
import {
  areaById,
  areaCopies,
  areaIds,
  ownArea,
  areaOfHash,
  copyHash,
  withWorkspace,
  homeOf,
  livesIn,
  pageAreas,
  pluginArea,
  workspaceAreas,
  type WorkspaceArea,
} from "./workspaces";

declare const require: (id: string) => any;

// Core validates a plugin's area against pluginkit.Areas, which the API
// contract carries as the enum of PluginAreaInput.area.
test("area ids are the ones Core accepts", () => {
  const fs = require("node:fs"),
    path = require("node:path"),
    cwd: string = require("node:process").cwd();
  const file = [
    path.join(cwd, "..", "docs", "openapi.json"),
    path.join(cwd, "docs", "openapi.json"),
  ].find((f: string) => fs.existsSync(f));
  assert.ok(file, "docs/openapi.json");
  const spec = JSON.parse(fs.readFileSync(file, "utf8"));
  const core: string[] =
    spec.components.schemas.PluginAreaInput.properties.area.enum;
  assert.deepEqual(
    [...core].sort(),
    [...workspaceAreas.map((a) => areaIds[a]), ownArea].sort(),
  );
  assert.equal(new Set(Object.values(areaIds)).size, workspaceAreas.length);
});

test("an unknown area id is Integrations", () => {
  assert.equal(areaById("observe"), "Observe");
  assert.equal(areaById("backup-recovery"), "Backup & recovery");
  assert.equal(areaById("retired"), "Integrations");
  assert.equal(areaById(undefined), "Integrations");
});

const all: WorkspaceArea[] = [...workspaceAreas],
  noWebsites = all.filter((a) => a !== "Websites");

test("a plugin is placed in its area when the person can open it", () => {
  assert.equal(pluginArea({ area: "infrastructure" }, all), "Infrastructure");
  assert.equal(pluginArea({}, all), "Integrations");
  assert.equal(pluginArea({ area: "integrations" }, all), "Integrations");
  // An area the person cannot open leaves the plugin under Integrations.
  assert.equal(pluginArea({ area: "websites" }, noWebsites), "Integrations");
});

test("an address is narrowed to a workspace and widened again", () => {
  const one = withWorkspace("#Executions?q=state%3Afailed&run=a", "status");
  assert.equal(one, "#Executions?workspace=status&q=state%3Afailed&run=a");
  assert.equal(areaOfHash(one), "Status");
  assert.equal(withWorkspace(one), "#Executions?q=state%3Afailed&run=a");
  assert.equal(
    withWorkspace("#Incidents", "status"),
    "#Incidents?workspace=status",
  );
  assert.equal(withWorkspace("#Incidents?workspace=status"), "#Incidents");
});

test("a copied tab belongs to its workspace, by its address", () => {
  // Every copy is of a page that lives elsewhere.
  for (const a of workspaceAreas)
    for (const p of areaCopies[a] ?? []) {
      assert.notEqual(pageAreas[p], a);
      assert.equal(homeOf(p, copyHash(a, p)), a);
      assert.ok(livesIn(p, a) && livesIn(p, pageAreas[p]));
    }
  assert.equal(
    copyHash("Backup & recovery", "Recent changes"),
    "#Recent%20changes?workspace=backup-recovery",
  );
  assert.equal(homeOf("Alerts", "#Alerts?level=critical"), "Overview");
  // An address may name a workspace without a tab of the page, or none.
  assert.equal(homeOf("Alerts", "#Alerts?workspace=work"), "Overview");
  assert.equal(areaOfHash("#Alerts?workspace=nowhere"), undefined);
  assert.ok(!livesIn("Alerts", "Work") && !livesIn("Settings", "Overview"));
});
