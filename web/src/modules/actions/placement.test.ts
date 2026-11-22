import { assert, test } from "../observe/lib/testing";
import {
  placementCards,
  placementOf,
  placementSummary,
  withPlacement,
} from "./placement";

test("settings saved before placements keep their behaviour", () => {
  assert.equal(placementOf("container", { environmentId: "e1" }), "container");
  assert.equal(placementOf("container", { tag: "gpu" }), "core");
  assert.equal(placementOf("container", {}), "core");
  assert.equal(
    placementOf("container", { placement: "core", environmentId: "e1" }),
    "core",
  );
  assert.equal(placementOf("deno", { placement: "container" }), "core");
  assert.equal(placementOf("sql", {}), "core");
  assert.equal(placementOf(undefined, {}), "core");
});

test("choosing WeManageIt forgets the Server; a container keeps it", () => {
  const s = { environmentId: "e1", image: "x" };
  const core = withPlacement(s, "core");
  assert.equal(core.placement, "core");
  assert.equal(core.environmentId, undefined);
  assert.equal(core.image, "x");
  assert.equal(withPlacement(s, "container").environmentId, "e1");
  assert.equal(s.environmentId, "e1", "the original is unchanged");
});

test("three cards in Title Case; Server Hosts is not selectable yet", () => {
  const cards = placementCards("container");
  assert.deepEqual(
    cards.map((c) => c.name),
    ["WeManageIt", "Container on a Server", "Server Hosts"],
  );
  assert.deepEqual(
    cards.map((c) => c.disabled),
    [false, false, true],
  );
  assert.equal(cards[0].description, "No Server needed. Reaches APIs by URL.");
  // Deno, SQL and SSH run from WeManageIt only.
  assert.deepEqual(
    placementCards("sql").map((c) => c.disabled),
    [false, true, true],
  );
});

test("the summary says where it runs", () => {
  const name = (id: string) => (id === "e1" ? "web1" : undefined);
  assert.equal(
    placementSummary("container", "python", { environmentId: "e1" }, name),
    "A container on web1",
  );
  assert.equal(
    placementSummary("container", "python", { placement: "container" }, name),
    "No Server chosen",
  );
  assert.match(
    placementSummary("container", "python", { placement: "core" }, name),
    /runner/,
  );
  assert.match(
    placementSummary("container", "browser", {}, name),
    /Default Docker Server/,
  );
  assert.equal(
    placementSummary("container", "python", { tag: "gpu" }, name),
    "Workers tagged gpu",
  );
});
