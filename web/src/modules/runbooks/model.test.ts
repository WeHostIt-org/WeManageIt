import { assert, test } from "../observe/lib/testing";
import {
  compare,
  currentStep,
  inputsBefore,
  move,
  newStep,
  newStepId,
  routeFromLocation,
  summary,
  type Run,
  type Step,
} from "./model";

const steps: Step[] = [
  { id: "instruction-1", kind: "instruction", title: "Look" },
  {
    id: "ask",
    kind: "input",
    title: "Ticket",
    fields: [{ name: "ticket", label: "Ticket", type: "text" }],
  },
  { id: "fix", kind: "action", title: "Restart", item: "a1" },
];

test("newStepId skips IDs in use", () => {
  assert.equal(newStepId(steps, "check"), "check-4");
  assert.equal(
    newStepId([{ id: "check-2", kind: "check", title: "" }], "check"),
    "check-3",
  );
  assert.equal(
    newStepId([{ id: "check-1", kind: "check", title: "" }], "check"),
    "check-2",
  );
  const c = newStep(steps, "check");
  assert.equal(c.answers?.length, 2);
  assert.ok(c.answers?.some((a) => a.pass));
});

test("move keeps the list at its ends", () => {
  assert.deepEqual(move([1, 2, 3], 0, 1), [2, 1, 3]);
  assert.deepEqual(move([1, 2, 3], 2, -1), [1, 3, 2]);
  assert.deepEqual(move([1, 2, 3], 0, -1), [1, 2, 3]);
  assert.deepEqual(move([1, 2, 3], 2, 1), [1, 2, 3]);
});

test("inputsBefore names only earlier fields", () => {
  assert.deepEqual(inputsBefore(steps, 1), []);
  assert.deepEqual(inputsBefore(steps, 2), ["ticket"]);
});

test("compare finds added, changed and removed steps", () => {
  const after: Step[] = [
    { ...steps[0], title: "Look closely" },
    steps[2],
    { id: "new", kind: "instruction", title: "Tell them" },
  ];
  const got = Object.fromEntries(
    compare({ steps }, { steps: after }).map((c) => [c.id, c.change]),
  );
  assert.deepEqual(got, {
    "instruction-1": "changed",
    fix: "same",
    new: "added",
    ask: "removed",
  });
  assert.ok(compare(undefined, { steps }).every((c) => c.change === "added"));
});

const run = {
  id: "r",
  number: 7,
  runbookId: "b",
  runbookName: "Web Down",
  version: 2,
  current: 2,
  test: false,
  workspaceId: "",
  title: "Web Down on web-1",
  state: "running",
  inputs: {},
  startedBy: "kyle",
  startedAt: "2026-11-02T10:00:00Z",
  finishedAt: null,
  rev: 3,
  definition: { steps },
  steps: [
    {
      stepId: "instruction-1",
      position: 0,
      state: "done",
      actor: "kyle",
      attempt: 0,
      startedAt: null,
      finishedAt: null,
    },
    {
      stepId: "ask",
      position: 1,
      state: "skipped",
      note: "No ticket",
      attempt: 0,
      startedAt: null,
      finishedAt: null,
    },
    {
      stepId: "fix",
      position: 2,
      state: "failed",
      message: "Exit code 1",
      attempt: 1,
      startedAt: null,
      finishedAt: null,
    },
  ],
  progress: { done: 2, total: 3 },
  can: [],
} as Run;

test("currentStep is the first step not done or skipped", () => {
  assert.equal(currentStep(run)?.stepId, "fix");
});

test("summary lists every step with its outcome", () => {
  const s = summary(run);
  assert.match(s, /^# Web Down on web-1/);
  assert.match(s, /RUN-7 · Web Down version 2 · In progress/);
  assert.match(s, /- \[x\] Look \(Done, kyle\)/);
  assert.match(s, /- \[-\] Ticket \(Skipped\) — No ticket/);
  assert.match(s, /- \[ \] Restart \(Failed\) — Exit code 1/);
});

test("routeFromLocation reads Runbook and run links", () => {
  assert.deepEqual(routeFromLocation("#runbook/abc"), {
    kind: "runbook",
    id: "abc",
    tab: "steps",
  });
  assert.deepEqual(routeFromLocation("#runbook/abc/versions"), {
    kind: "runbook",
    id: "abc",
    tab: "versions",
  });
  assert.deepEqual(routeFromLocation("#runbook-run/12"), {
    kind: "run",
    number: "12",
  });
  assert.deepEqual(routeFromLocation("#Runbooks?tab=runs"), {
    kind: "list",
    tab: "runs",
  });
  assert.deepEqual(routeFromLocation("#Runbooks"), {
    kind: "list",
    tab: "runbooks",
  });
});
