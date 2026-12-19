import { assert, test } from "../observe/lib/testing";
import { callerEmailHandlers, grants } from "./grants";
import parity from "./grants.parity.json";
import type { Manifest } from "./types";

// Core's pluginkit TestGrantsParity reads the same file: both must list
// exactly these grants, so the consent installing sends matches Core's.
test("grants match Core's for the parity manifest", () => {
  const got = grants(parity.manifest as unknown as Manifest);
  assert(
    JSON.stringify(got) === JSON.stringify(parity.grants),
    `web ${JSON.stringify(got)} vs Core ${JSON.stringify(parity.grants)}`,
  );
});

test("callerEmail asks for consent from API 15 only", () => {
  const m = parity.manifest as unknown as Manifest;
  assert(callerEmailHandlers(m).join() === "power", "power gets the email");
  const old = { ...m, api: 14 } as Manifest;
  assert(callerEmailHandlers(old).length === 0, "not before API 15");
  assert(!grants(old).some((g) => g.startsWith("caller-email:")), "no grant");
});
