import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import {
  IncidentView,
  PlanView,
  PolicyFields,
  RunsTable,
  RunView,
} from "./Rotation";
import {
  active,
  decisions,
  emptyPolicy,
  newPolicy,
  policyProblems,
  policyText,
  withRotator,
  type Rotator,
  type Run,
} from "./rotationModel";

const nothing = () => {};
const generated: Rotator = {
  id: "generated",
  label: "Generated Value",
  description: "",
  overlap: false,
  supplied: false,
  sharedOnly: true,
  fields: [{ key: "length", label: "Length", hint: "", required: false }],
};
const database: Rotator = {
  ...generated,
  id: "postgresql",
  sharedOnly: false,
  label: "PostgreSQL Password",
  fields: [
    { key: "connection", label: "Admin Credential", hint: "", required: true },
    ...generated.fields,
  ],
};
const supplied: Rotator = {
  ...generated,
  id: "supplied",
  label: "Supplied Value",
  supplied: true,
  fields: [],
};
const run: Run = {
  id: "r1",
  secretId: "s1",
  secretName: "DB_PASSWORD",
  trigger: "manual",
  state: "stuck",
  reason: "Quarterly rotation",
  requestedBy: "ann",
  approver: "",
  jobId: "",
  rotator: "generated",
  source: "shared",
  field: "",
  message: "The old value could not be restored.",
  createdAt: "2026-01-01T00:00:00Z",
  startedAt: null,
  graceUntil: null,
  finishedAt: null,
  keepsValues: true,
  steps: [
    {
      name: "Deploy again",
      target: "shop on edge",
      state: "failed",
      message: "shop reports unhealthy",
      startedAt: "2026-01-01T00:00:00Z",
      finishedAt: null,
    },
  ],
};

test("a policy is checked against how it rotates", () => {
  assert.deepEqual(policyProblems(emptyPolicy, generated), []);
  assert.deepEqual(policyProblems(emptyPolicy, database), [
    "Admin Credential is required.",
  ]);
  assert.equal(
    policyProblems({ ...emptyPolicy, everyDays: 0, batch: 99 }, generated)
      .length,
    2,
  );
  assert.equal(policyProblems(emptyPolicy).length, 1);
  assert.equal(
    policyProblems({ ...emptyPolicy, enabled: true }, supplied).length,
    1,
  );
  // Changing the way drops settings and choices the new one cannot follow.
  const moved = withRotator(
    {
      ...emptyPolicy,
      enabled: true,
      config: { connection: "main", length: "40" },
    },
    generated,
  );
  assert.deepEqual(moved.config, { length: "40" });
  assert.equal(moved.enabled, true);
  assert.equal(withRotator(moved, supplied).enabled, false);
  assert.equal(policyText(emptyPolicy), "Only when someone starts it");
  assert.equal(
    policyText({ ...emptyPolicy, enabled: true }),
    "Every 90 days, after an approval",
  );
});

test("the policy form waits for approval by default and warns without overlap", () => {
  const draw = (policy = emptyPolicy) =>
    renderToStaticMarkup(
      <PolicyFields
        policy={policy}
        rotators={[generated, database, supplied]}
        onChange={nothing}
      />,
    );
  assert.ok(!draw().includes("Wait for Approval"));
  const on = draw({ ...emptyPolicy, enabled: true });
  assert.ok(
    /checked=""[^>]*\/><span class="secret-option">Wait for Approval/.test(on),
  );
  assert.ok(!on.includes("stops working as soon as"));
  assert.ok(
    draw({ ...emptyPolicy, rotator: "postgresql" }).includes(
      "stops working as soon as",
    ),
  );
  assert.ok(
    !draw({ ...emptyPolicy, rotator: "supplied" }).includes(
      "Rotate on a Schedule",
    ),
  );
});

test("a Credential's policy names one of its fields", () => {
  const fresh = newPolicy([database], ["password", "token"]);
  assert.equal(fresh.rotator, "postgresql");
  assert.equal(fresh.field, "password");
  assert.ok(
    policyProblems({ ...fresh, field: "" }, database, ["password"]).includes(
      "Choose which field is rotated.",
    ),
  );
  const draw = (fields?: string[]) =>
    renderToStaticMarkup(
      <PolicyFields
        policy={fresh}
        rotators={[database]}
        fields={fields}
        onChange={nothing}
      />,
    );
  assert.ok(draw(["password", "token"]).includes("<option>token</option>"));
  assert.ok(!draw().includes("The one field of the Credential"));
});

test("only a stuck run and one in its grace period can be decided", () => {
  assert.deepEqual(
    decisions({ state: "stuck", keepsValues: true }).map((d) => d.action),
    ["rollback", "revoke", "close"],
  );
  // Core destroyed the values after the limit: nothing is left to undo.
  assert.deepEqual(
    decisions({ state: "stuck", keepsValues: false }).map((d) => d.action),
    ["close"],
  );
  assert.deepEqual(
    decisions({ state: "grace", keepsValues: true }).map((d) => d.action),
    ["revoke", "rollback"],
  );
  for (const state of ["running", "succeeded", "rolled_back"] as const)
    assert.deepEqual(decisions({ state, keepsValues: false }), []);
  assert.ok(active({ state: "grace" }) && !active({ state: "failed" }));
});

test("a run shows its failed step and the ways out", () => {
  const html = renderToStaticMarkup(
    <RunView run={run} choice="" onChoice={nothing} />,
  );
  assert.ok(html.includes("shop reports unhealthy"));
  assert.ok(html.includes("Stuck, needs a decision"));
  assert.ok(html.includes("Close Without Changes"));
  const done = renderToStaticMarkup(
    <RunView
      run={{ ...run, state: "succeeded" }}
      choice=""
      onChoice={nothing}
    />,
  );
  assert.ok(!done.includes("What to Do"));
  const table = renderToStaticMarkup(
    <RunsTable named runs={[run]} onOpen={nothing} />,
  );
  assert.ok(table.includes("DB_PASSWORD") && table.includes("Decide"));
});

test("the plan and an incident say what happens and what is left", () => {
  const plan = renderToStaticMarkup(
    <PlanView
      rotation={{
        canRotate: true,
        fields: null,
        policy: { ...emptyPolicy, graceMinutes: 60 },
        plan: [{ name: "Deploy again", target: "shop on edge" }],
        overlap: true,
        runs: [],
      }}
    />,
  );
  assert.ok(plan.includes("shop on edge") && plan.includes("60 minutes"));
  const item = {
    secretId: "a",
    name: "DB_PASSWORD",
    source: "Shared Configuration",
    rotates: true,
    note: "",
    runId: "",
  };
  const html = renderToStaticMarkup(
    <IncidentView
      plan={{
        started: 0,
        items: [
          item,
          {
            ...item,
            secretId: "b",
            name: "deploy",
            rotates: false,
            note: "Change it where it is kept",
          },
        ],
      }}
    />,
  );
  assert.ok(html.includes("Will Be Rotated (1)"));
  assert.ok(html.includes("Left for You (1)"));
  assert.ok(html.includes("Change it where it is kept"));
});
