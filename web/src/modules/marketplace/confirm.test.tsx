import { assert, test } from "../observe/lib/testing";
import { confirmWanted } from "./parts";

// A danger action's confirmText (API 6) is filled from its input, as Core
// fills it to check what the person typed.
test("confirmWanted fills an action's confirmText from its input", () => {
  const action = { label: "Delete", handler: "destroy", confirmText: "{name}" };
  assert.equal(confirmWanted(action, { name: "Survival One" }), "Survival One");
  assert.equal(confirmWanted(action, {}), "");
  assert.equal(
    confirmWanted(
      { ...action, confirmText: "delete {server} now" },
      { server: "ab12cd34" },
    ),
    "delete ab12cd34 now",
  );
  assert.equal(
    confirmWanted({ label: "Run", handler: "run" }, { name: "x" }),
    "",
  );
});
