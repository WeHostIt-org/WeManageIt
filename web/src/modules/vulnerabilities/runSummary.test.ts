import { assert, test } from "../observe/lib/testing";
import {
  needsYouLine,
  noChangeReasons,
  runLabels,
  stepCounts,
  summaryOf,
  verifiedLine,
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
  assert.equal(verifiedLine(s), "2 Of 3 Findings Verified");
  assert.equal(
    verifiedLine(summaryOf({ steps: [step("no-fix", "skipped", ["d"])] })),
    "0 Of 0 Findings Verified",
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

test("every run status has a label in Title Case", () => {
  for (const s of ["succeeded", "partial", "no-change", "failed"])
    assert.ok(/^[A-Z][a-z]*( [A-Z][a-z]*)*$/.test(runLabels[s]), s);
});
