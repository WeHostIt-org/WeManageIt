import { assert, test } from "../observe/lib/testing";
import { stateText, type Knowledge } from "./knowledge";

const k: Knowledge = {
  on: true,
  state: "done",
  error: "",
  stored: { docs: 1 },
  skipped: 0,
  limit: 5000,
};

test("the store says how much it holds and what did not fit", () => {
  assert.equal(stateText(k), "1 passage");
  assert.equal(
    stateText({ ...k, stored: { docs: 2, incident: 3 } }),
    "5 passages",
  );
  assert.ok(stateText({ ...k, skipped: 1 }).includes("1 item was left out"));
  assert.ok(stateText({ ...k, state: "running" }).startsWith("Reading"));
  assert.equal(
    stateText({ ...k, state: "failed", error: "no room" }),
    "Indexing failed: no room",
  );
});
