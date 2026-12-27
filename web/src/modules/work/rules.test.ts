import { assert, test } from "../observe/lib/testing";
import {
  emptyRule,
  eventLabel,
  fromGraph,
  readyRules,
  ruleProblem,
  startFrom,
  toGraph,
  triggers,
  type Rule,
} from "./rules";

// As the server answers it: through JSON.
const again = (r: Rule) =>
  fromGraph(r.name, r.description, JSON.parse(JSON.stringify(toGraph(r))));

test("every ready-made rule reads back from its Flow", () => {
  for (const x of readyRules)
    for (const project of ["", "OPS"]) {
      const r = startFrom(x, project, "UTC");
      // A person is chosen before it is saved.
      for (const a of r.then) if (a.do === "assign") a.to ||= "u1";
      assert.deepEqual(again(r), r);
    }
});

test("every trigger reads back, turned off too", () => {
  for (const t of triggers) {
    const r: Rule = {
      ...emptyRule("OPS"),
      name: t.label,
      when: t.id,
      zone: t.id === "schedule" ? "America/Toronto" : "UTC",
      wql: t.issue ? 'text ~ "a (b)"' : "",
      then: [{ do: "alert", level: "info", title: "x", message: "" }],
      on: false,
    };
    assert.deepEqual(again(r), r);
  }
});

test("conditions keep quotes and words that look like code", () => {
  const r: Rule = {
    ...emptyRule(),
    name: "Odd",
    when: "field_changed",
    changed: "labels",
    ifs: [
      { field: "labels", not: true, value: 'a" && b' },
      { field: "assignee", not: false, value: "" },
      { field: "reporter", not: true, value: "u1" },
      { field: "status", not: false, value: "In Progress" },
    ],
    then: [{ do: "comment", text: "{key} costs {5}" }],
  };
  assert.deepEqual(again(r), r);
  const [when, then] = toGraph(r).nodes;
  assert.equal(
    when.parameters?.condition,
    '{{ $json.changed.includes("labels") && !$json.labels.includes("a\\" && b") && $json.assigneeId === "" && $json.reporterId !== "u1" && $json.status === "In Progress" }}',
  );
  assert.equal(
    then.parameters?.comment,
    "{{ $('When').item.json.key }} costs {5}",
  );
});

test("a Flow changed beyond the builder is left to Flows", () => {
  const g = toGraph(startFrom(readyRules[0], "OPS", "UTC"));
  const changed = (f: (x: typeof g) => void) => {
    const c = structuredClone(g);
    f(c);
    return fromGraph("n", "", c);
  };
  assert.ok(changed(() => {}));
  assert.equal(
    changed((c) => c.edges.pop()),
    null,
  );
  assert.equal(
    changed((c) => (c.nodes[1].type = "core.set")),
    null,
  );
  assert.equal(
    changed((c) => (c.nodes[0].parameters!.condition = "{{ 1 > 0 }}")),
    null,
  );
  assert.equal(
    changed((c) => (c.nodes[1].parameters!.labels = ["x"])),
    null,
  );
});

test("a rule says what it still needs", () => {
  const r: Rule = { ...emptyRule("OPS"), name: "R" };
  assert.equal(ruleProblem({ ...r, name: " " }), "Name the rule.");
  assert.equal(ruleProblem(r), "Add what the rule does.");
  const move: Rule["then"] = [{ do: "transition", to: "Done", comment: "" }];
  assert.equal(ruleProblem({ ...r, then: move }), "");
  assert.ok(ruleProblem({ ...r, when: "sprint_ended", then: move }));
  assert.ok(ruleProblem({ ...r, when: "schedule", then: move }));
  assert.ok(
    ruleProblem({
      ...r,
      then: move,
      ifs: [{ field: "type", not: false, value: "" }],
    }),
  );
});

test("events have names", () => {
  assert.equal(eventLabel("work.issue.updated"), "Issue Updated");
  assert.equal(eventLabel("work.issue.resolved"), "Issue Resolved");
  assert.equal(eventLabel("work.code.build_failed"), "Build Failed");
  assert.equal(eventLabel("else"), "else");
});
