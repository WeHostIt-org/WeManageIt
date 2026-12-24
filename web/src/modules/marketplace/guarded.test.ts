import { assert, test } from "../observe/lib/testing";
import { changedGuarded, heldMessage } from "./guarded";
import type { Field } from "./types";

const fields: Field[] = [
  { id: "url", label: "Address", type: "url" },
  {
    id: "mapping",
    label: "Field Mapping",
    type: "textarea",
    guards: ["terminate"],
  },
];

test("only a changed guarded field asks for the name", () => {
  assert.deepEqual(
    changedGuarded(
      fields,
      { url: "b", mapping: "{}" },
      { url: "a", mapping: " {} " },
    ),
    [],
  );
  assert.deepEqual(
    changedGuarded(fields, { mapping: "{x}" }, { mapping: "{}" }),
    ["Field Mapping"],
  );
  assert.deepEqual(changedGuarded(fields, { mapping: "{x}" }, undefined), [
    "Field Mapping",
  ]);
});

test("a new connection may keep a guarded default from API 20", () => {
  const withDefault = [{ ...fields[1], default: "{}" }];
  const changed = (value: string, before?: Record<string, string>, api = 20) =>
    changedGuarded(withDefault, { mapping: value }, before, api).length;
  assert.equal(changed("{}"), 0);
  assert.equal(changed("{x}"), 1);
  assert.equal(changed("{}", { mapping: "{x}" }), 1);
  assert.equal(changed("{}", undefined, 17), 1);
});

test("a held change says it waits", () => {
  assert.equal(heldMessage({ id: "c1", revision: 2 }), null);
  assert.equal(
    heldMessage({
      approval: { id: "a1" },
      result: { message: "Waiting for another administrator's approval" },
    }),
    "Waiting for another administrator's approval",
  );
});
