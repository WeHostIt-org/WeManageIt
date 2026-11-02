import { assert, test } from "../observe/lib/testing";
import { removePath, settingsLink } from "./removal";

test("removal keeps volumes and refuses running containers by default", () => {
  assert.equal(
    removePath("/environments/e/containers/c", false, false),
    "/environments/e/containers/c/remove",
  );
});

test("stop and remove sends force, and volumes when asked", () => {
  assert.equal(removePath("/c", true, false), "/c/remove?force=true");
  assert.equal(removePath("/c", false, true), "/c/remove?volumes=true");
  assert.equal(
    removePath("/c", true, true),
    "/c/remove?force=true&volumes=true",
  );
});

test("the Settings link opens Settings at the switch", () => {
  assert.ok(settingsLink.startsWith("#Settings?"));
});
