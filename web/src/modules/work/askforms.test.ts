import { assert, test } from "../observe/lib/testing";
import { askable, asksOf, formProblem, moved, settled } from "./askforms";
import type { Field, RequestField } from "./model";

const field = (id: string, type: string, more: Partial<Field> = {}) =>
  ({ id, name: id.toUpperCase(), type, options: [], ...more }) as Field;
const asked = (
  fieldId: string,
  more: Partial<RequestField> = {},
): RequestField => ({
  fieldId,
  label: "",
  help: "",
  required: false,
  hidden: false,
  ...more,
});
const can = askable(
  "p1",
  "t1",
  [
    field("a", "select", {
      options: [
        { id: "1", value: "One" },
        { id: "2", value: "Two", disabled: true },
      ],
    }),
    field("b", "text", { projectIds: ["p2"] }),
    field("c", "text", { typeIds: ["t2"] }),
    field("d", "asset"),
    field("e", "text", { archived: true }),
  ],
  [{ id: "high", value: "High" }],
  [],
);

test("a form asks the issue's own fields and the project's fields", () => {
  assert.deepEqual(
    can.map((c) => c.id),
    ["description", "priority", "dueDate", "components", "a"],
  );
  const asks = asksOf(
    [
      asked("priority", { hidden: true, default: "high" }),
      asked("a", { label: "Which one?" }),
      asked("gone"),
    ],
    can,
  );
  assert.equal(asks.length, 1);
  assert.equal(asks[0].label, "Which one?");
  assert.deepEqual(
    asks[0].options.map((o) => o.id),
    ["1"],
  );
});

test("a condition goes when its question is no longer above", () => {
  const list = [
    asked("a"),
    asked("description", { showWhen: { fieldId: "a", equals: "1" } }),
  ];
  assert.deepEqual(settled(list), list);
  const next = moved(list, 0, 1);
  assert.equal(next[0].fieldId, "description");
  assert.equal(next[0].showWhen, null);
});

test("a form says what is missing before it is saved", () => {
  const form = { name: "Report", typeId: "t1", fields: [asked("a")] };
  assert.equal(formProblem(form, can), "");
  assert.match(formProblem({ ...form, name: " " }, can), /Name the form/);
  assert.match(
    formProblem({ ...form, fields: [asked("a", { hidden: true })] }, can),
    /Give “A” a value/,
  );
  assert.match(
    formProblem({ ...form, fields: [asked("c")] }, can),
    /Remove the question/,
  );
  assert.match(
    formProblem(
      {
        ...form,
        fields: [
          asked("a"),
          asked("description", { showWhen: { fieldId: "a", equals: "" } }),
        ],
      },
      can,
    ),
    /which answer shows “Description”/,
  );
});
