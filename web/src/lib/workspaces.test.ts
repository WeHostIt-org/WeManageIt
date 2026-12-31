import { assert, test } from "../modules/observe/lib/testing";
import {
  areaById,
  areaIds,
  ownArea,
  pluginArea,
  pluginOpensIn,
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

test("a plugin's page opens in the area that lists it", () => {
  const placed = { area: "status" };
  // From Integrations, which lists every plugin, it stays there.
  assert.equal(pluginOpensIn(placed, "Integrations", all), "Integrations");
  // From its own area's Plugins group, it stays there.
  assert.equal(pluginOpensIn(placed, "Status", all), "Status");
  // From anywhere else, it opens in its own area.
  assert.equal(pluginOpensIn(placed, "Backup & recovery", all), "Status");
  assert.equal(pluginOpensIn({}, "Backup & recovery", all), "Integrations");
  assert.equal(pluginOpensIn(undefined, "Status", all), "Integrations");
});
