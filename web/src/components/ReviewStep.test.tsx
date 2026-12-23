import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../modules/observe/lib/testing";
import { emptyReview, type Review } from "../lib/review";
import { presetOf, presets } from "../modules/agents/agentOptions";
import { drillReview, runReview } from "../modules/recovery/startReview";
import type { RunPreview } from "../modules/recovery/runModel";
import type { DrillPreview } from "../modules/recovery/drillModel";
import { importReview } from "../modules/work/importReview";
import type { ImportJob } from "../modules/work/model";
import { ReviewStep, StepList } from "./ReviewStep";

const html = (review: Review) =>
  renderToStaticMarkup(
    <ReviewStep review={review} onBack={() => {}} onConfirm={() => {}} />,
  );
const text = (markup: string) =>
  markup
    .replace(/<[^>]+>/g, " ")
    .replace(/\s+/g, " ")
    .trim();

const full: Review = {
  ...emptyReview("Create Monitor"),
  target: [{ label: "Checks", value: "shop.example.org" }],
  changes: Array.from({ length: 10 }, (_, i) => ({
    name: "thing-" + i,
    kind: "Monitor",
    effect: "create",
    detail: "",
    where: "edge",
  })),
  total: 12,
  hidden: 3,
  prerequisites: [
    { label: "Name is free", state: "met", detail: "" },
    { label: "Address allowed", state: "warning", detail: "It is private" },
  ],
  access: [{ label: "Credential", value: "Token", scope: "Sent to the shop" }],
  notifies: [
    { name: "Team", kind: "Email", reach: "private", detail: "" },
    { name: "Feed", kind: "Topic", reach: "public", detail: "" },
  ],
  effects: ["Alerts start"],
  runs: "It checks at once",
};

test("a review shows every part in words", () => {
  const out = text(html(full));
  for (const part of [
    "Checks shop.example.org",
    "12 Changes",
    "thing-0 Monitor on edge",
    "Show All 10",
    "And 2 more, not listed here.",
    "3 more on resources you cannot see.",
    "Met Name is free",
    "Check This Address allowed It is private",
    "Credential Token Sent to the shop",
    "Private Team Email",
    "Public Feed Topic",
    "It checks at once",
    "Alerts start",
    "Back Create Monitor",
  ])
    assert.ok(out.includes(part), `${part} in ${out}`);
  assert.ok(!out.includes("thing-9"), "long lists start short");
});

test("the step is named by a heading that takes focus", () => {
  const out = html(full);
  const id = /<section class="review-step" aria-labelledby="([^"]+)"/.exec(
    out,
  )?.[1];
  assert.ok(id && out.includes(`<h3 id="${id}" tabindex="-1">Review</h3>`));
});

test("an unmet prerequisite stops the action and says why", () => {
  const out = html({
    ...full,
    prerequisites: [{ label: "Name is free", state: "unmet", detail: "" }],
    blocked: true,
  });
  assert.match(
    out,
    /class="primary" disabled="" aria-describedby="[^"]+">Create Monitor/,
  );
  assert.match(text(out), /Not Met Name is free/);
  assert.match(text(out), /Fix what is not met first\./);
});

test("nothing running right away is said", () => {
  assert.match(text(html(emptyReview("Save"))), /Nothing runs right away/);
});

test("the wizard's steps mark the current and the finished", () => {
  const out = renderToStaticMarkup(
    <StepList steps={["One", "Two", "Three"]} current={1} />,
  );
  assert.match(text(out), /One \(done\) 2 Two 3 Three/);
  assert.equal(out.split('aria-current="step"').length, 2);
});

test("presets keep Docker restricted and anything else is Custom", () => {
  for (const p of presets) {
    assert.ok(p.options.includes("docker-restricted"));
    assert.equal(presetOf(new Set(p.options))?.id, p.id);
  }
  assert.equal(presetOf(new Set(["docker-restricted", "terminal"])), undefined);
  assert.equal(presetOf(new Set()), undefined);
});

const run: RunPreview = {
  version: 3,
  hash: "h",
  destructive: [
    {
      stepId: "db",
      title: "Restore Orders",
      replaces: "orders",
      rollback: false,
    },
  ],
  confirm: "Shop",
  needsApproval: true,
  canBreakGlass: true,
  frozen: true,
  frozenReason: "Holidays",
  problems: [],
  activeRun: "",
  environments: [],
  canRun: true,
  restores: [
    {
      stepId: "db",
      title: "Restore Orders",
      snapshot: "s",
      label: "Nightly, 02:00",
      problem: "",
    },
  ],
};

test("a recovery run says what it replaces and what holds it", () => {
  const held = runReview(run, {
    plan: "Shop",
    environment: "",
    breakGlass: false,
  });
  assert.equal(held.total, 1);
  assert.match(held.changes[0].detail, /Replaces orders with Nightly, 02:00/);
  assert.equal(held.blocked, true);
  assert.equal(held.approval?.state, "required");
  const forced = runReview(run, {
    plan: "Shop",
    environment: "",
    breakGlass: true,
  });
  assert.equal(forced.blocked, false);
  assert.equal(forced.approval?.state, "none");
  assert.match(forced.approval?.detail ?? "", /audited/);
});

test("a drill's problem stops it", () => {
  const preview: DrillPreview = {
    version: 1,
    hash: "h",
    problems: ["The target is not set apart"],
    isolation: ["No production tags"],
    restores: [],
    notSent: [],
    environments: [],
    canDrill: true,
    activeDrill: "",
    notes: [],
    needsSignIn: false,
  };
  const o = { plan: "Shop", target: "Scratch", server: "s", environment: "" };
  assert.equal(drillReview(preview, o).blocked, true);
  assert.equal(drillReview({ ...preview, problems: [] }, o).blocked, false);
});

test("an import needs a check with the choices shown", () => {
  const mapping = {
    users: null,
    statuses: null,
    types: null,
    fields: null,
    milestones: "ignore" as const,
    boardId: "",
    keepNumbers: false,
    attachments: false,
  };
  const count = { ref: "a", name: "A", count: 2, mappedTo: "" };
  const job = {
    projectKey: "OPS",
    source: "jira_csv",
    name: "",
    mapping,
    checked: true,
    updatedAt: "2026-01-01T00:00:00Z",
    report: {
      issues: 4,
      comments: 0,
      attachments: 7,
      links: 0,
      milestones: 2,
      users: [count],
      problems: null,
      sample: null,
    },
  } as unknown as ImportJob;
  const ready = importReview(job, mapping);
  assert.deepEqual(
    ready.changes.map((c) => c.name),
    ["4 Issues"],
  );
  assert.equal(ready.blocked, false);
  assert.match(ready.prerequisites[1].detail, /1 of the source's people/);
  assert.equal(
    importReview(job, { ...mapping, keepNumbers: true }).blocked,
    true,
  );
});
