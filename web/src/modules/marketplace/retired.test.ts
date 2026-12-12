import { assert, test } from "../observe/lib/testing";
import { canInstall, retiredLabel } from "./types";

// A catalog can retire a plugin (such as CrowdSec, built into Core): the
// Marketplace marks it and offers no Install, but an installation can still
// be updated.
test("a retired plugin is marked and only an installation can update it", () => {
  const retired = { retired: "Built into Core" };
  assert.equal(retiredLabel(retired), "Retired: Built into Core");
  assert.equal(retiredLabel({}), "");
  assert.equal(retiredLabel(undefined), "");
  assert.equal(canInstall({}, false), true);
  assert.equal(canInstall(retired, false), false);
  assert.equal(canInstall(retired, true), true);
  assert.equal(canInstall(undefined, true), false);
});
