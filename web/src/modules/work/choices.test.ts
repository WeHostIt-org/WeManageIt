import { assert, test } from "../observe/lib/testing";
import {
  applyChoices,
  offered,
  priorities,
  priorityLabels,
  resolutionLabels,
  resolutions,
  usualPriority,
} from "./choices";

const c = (id: string, name: string, archived = false) => ({
  id,
  name,
  archived,
  builtIn: false,
});

test("choices take the place of the built-in ones", () => {
  assert.equal(usualPriority(), "medium");
  applyChoices({
    priorities: [
      c("urgent", "Urgent"),
      c("high", "Important"),
      c("low", "Low"),
      c("medium", "Medium", true),
    ],
    resolutions: [c("done", "Finished"), c("duplicate", "Duplicate", true)],
    version: 2,
  });
  assert.deepEqual(priorities, ["urgent", "high", "low"]);
  assert.equal(priorityLabels.high, "Important");
  // An archived one keeps its name where it is used.
  assert.equal(priorityLabels.medium, "Medium");
  assert.equal(usualPriority(), "high");
  assert.deepEqual(resolutions, ["done"]);
  assert.equal(resolutionLabels.duplicate, "Duplicate");
});

test("a menu keeps the archived choice that is set", () => {
  assert.deepEqual(offered(["a", "b"], "old"), ["old", "a", "b"]);
  assert.deepEqual(offered(["a", "b"], "a"), ["a", "b"]);
  assert.deepEqual(offered(["a", "b"]), ["a", "b"]);
});
