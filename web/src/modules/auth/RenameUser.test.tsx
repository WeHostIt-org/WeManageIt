import { assert, test } from "../observe/lib/testing";
import { withoutSuffix } from "./RenameUser";

test("the number added to a taken username is left out", () => {
  assert(withoutSuffix("corayzy-2") === "corayzy");
  assert(withoutSuffix("corayzy-13") === "corayzy");
  assert(withoutSuffix("mary-ann") === "mary-ann");
  assert(withoutSuffix("ab-2") === "ab-2");
});
