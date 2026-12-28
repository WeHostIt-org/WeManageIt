import { assert, test } from "../observe/lib/testing";
import {
  listedSteps,
  needsYouLine,
  noChangeReasons,
  noFixGroup,
  noFixUnder,
  runLabels,
  stepCounts,
  stepLabels,
  summaryOf,
  verifiedLine,
  waitingCounts,
  type RunSummary,
  type SummaryStep,
} from "./runSummary";

const step = (
  action: string,
  status: string,
  findings: string[],
  resolved: string[] = [],
  remaining: string[] = [],
): SummaryStep => ({
  action,
  status,
  findings: findings.map((id) => ({ id })),
  resolved,
  remaining,
});

test("the headline counts verified of targeted findings, zeros included", () => {
  const s = summaryOf({
    steps: [
      step("update-image", "succeeded", ["a", "b"], ["a", "b"]),
      step("upgrade-packages", "manual", ["c"]),
      step("no-fix", "skipped", ["d"]),
    ],
  });
  assert.equal(verifiedLine(s), "2 of 3 Findings Verified");
  assert.equal(
    verifiedLine(summaryOf({ steps: [step("no-fix", "skipped", ["d"])] })),
    "0 of 0 Findings Verified",
  );
});

test("a run that changed nothing says why", () => {
  const steps = [
    step("update-image", "manual", ["a"]),
    step("rebuild-image", "manual", ["b"]),
    step("update-image", "manual", ["c"]),
    step("update-image", "unchanged", ["d"]),
    step("use-fixed-image", "unchanged", ["e"]),
  ];
  assert.equal(
    noChangeReasons("no-change", steps),
    "Nothing changed: 3 steps were left to you, 2 images were already up to date.",
  );
  assert.equal(
    noChangeReasons("no-change", [
      step("update-image", "proposed", ["a"]),
      step("upgrade-packages", "unchanged", ["b"]),
      step("update-image", "excluded", ["c"]),
    ]),
    "Nothing changed: 1 merge request is waiting to be merged, 1 Server already had the newest packages, 1 step was excluded from the plan.",
  );
  assert.equal(noChangeReasons("succeeded", steps), "");
  assert.equal(noChangeReasons("no-change", []), "Nothing changed.");
});

test("steps left to a person and merge requests need you", () => {
  const s = summaryOf({
    steps: [
      step("update-image", "manual", ["a"]),
      step("update-image", "proposed", ["b"]),
      step("update-image", "proposed", ["c"]),
    ],
  });
  assert.equal(s.needsYou, 3);
  assert.equal(
    needsYouLine(s),
    "1 step to do by hand, 2 merge requests to merge",
  );
  assert.equal(needsYouLine(summaryOf({ steps: [] })), "");
});

test("Core's summary wins over the one worked out here", () => {
  const summary = {
    targeted: 4,
    verified: 1,
    outcomes: {},
    failed: 0,
    manual: 0,
    proposed: 0,
    needsYou: 0,
  };
  assert.equal(summaryOf({ summary, steps: [] }), summary);
});

test("each step shows verified and still reported, including zeros", () => {
  assert.deepEqual(
    stepCounts(step("update-image", "succeeded", ["a", "b"], ["a", "b"])),
    { verified: 2, still: 0 },
  );
  assert.deepEqual(
    stepCounts(step("update-image", "failed", ["a", "b"], ["a"], ["b"])),
    { verified: 1, still: 1 },
  );
  // Never verified: every finding is still reported.
  assert.deepEqual(stepCounts(step("update-image", "manual", ["a", "b"])), {
    verified: 0,
    still: 2,
  });
});

test("every run and step status has a label in Title Case", () => {
  const title = /^[A-Z][a-z]*( ([A-Z][a-z]*|on|of))*$/;
  for (const s of [
    "succeeded",
    "partial",
    "no-change",
    "needs-you",
    "waiting-upstream",
    "no-fix",
    "failed",
  ])
    assert.ok(title.test(runLabels[s]), s);
  for (const s of [
    "pending",
    "interrupted",
    "unverified",
    "restart-needed",
    "waiting-upstream",
    "no-fix",
  ])
    assert.ok(title.test(stepLabels[s]), s);
  assert.equal(runLabels.succeeded, "Done");
  assert.equal(runLabels["needs-you"], "Needs You");
});

const core = (extra: Partial<RunSummary>): RunSummary => ({
  targeted: 5,
  verified: 1,
  outcomes: {},
  failed: 0,
  manual: 0,
  proposed: 0,
  needsYou: 0,
  ...extra,
});

test("the header separates restart, upstream and no fix", () => {
  assert.deepEqual(
    waitingCounts(core({ waitingRestart: 3, waitingUpstream: 2, noFix: 7 })),
    [
      { label: "Waiting for Restart", count: 3 },
      { label: "Waiting on Upstream", count: 2 },
      { label: "No Fix Available", count: 7 },
    ],
  );
  // Older Cores send none: nothing to show.
  assert.deepEqual(waitingCounts(core({})), []);
});

test("restarts, interrupted and unverified steps need you", () => {
  assert.equal(
    needsYouLine(core({ restart: 1, interrupted: 2, unverified: 1 })),
    "1 step waits for a Server restart, 2 steps to check (stopped before they finished), 1 step whose findings could not be verified",
  );
});

test("no-fix steps are grouped, each target once", () => {
  const steps = [
    { ...step("kernel-upgrade", "restart-needed", ["a"]), index: 0 },
    { ...step("no-fix", "no-fix", ["b"]), index: 1 },
    { ...step("no-fix", "no-fix", ["c"]), index: 2 },
  ];
  assert.deepEqual(
    listedSteps(steps).map((s) => s.index),
    [0],
  );
  const s = core({
    noFixTargets: [
      {
        target: "web-01",
        environment: "web-01",
        findings: 3,
        step: 0,
        steps: [1],
      },
      {
        target: "busybox:1",
        environment: "web-01, web-02",
        findings: 1,
        step: -1,
        steps: [2],
      },
    ],
  });
  assert.equal(noFixUnder(s, 0)?.findings, 3);
  assert.equal(noFixUnder(s, 1), undefined);
  assert.deepEqual(
    noFixGroup(s).map((t) => t.target),
    ["busybox:1"],
  );
  assert.deepEqual(noFixGroup(core({})), []);
});
