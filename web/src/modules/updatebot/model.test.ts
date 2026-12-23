import { assert, test } from "../observe/lib/testing";
import {
  canApply,
  canGoBack,
  defaultPolicy,
  duration,
  findings,
  findingTone,
  policyText,
  splitRef,
  versionOf,
  windowText,
  type Proposal,
  type Source,
} from "./model";

const proposal = (over: Partial<Proposal> = {}): Proposal => ({
  id: "p1",
  sourceId: "s1",
  source: "Infra",
  kind: "repository",
  title: "Update web to 1.4.0",
  state: "open",
  change: "minor",
  updates: [],
  evidence: {
    findings: [],
    affected: [],
    monitors: [],
    downtimeSeconds: 0,
    rollback: "",
  },
  revert: false,
  branch: "wmi/updates/web",
  commit: "abc",
  number: 4,
  url: "https://git.example.com/4",
  checks: "passed",
  edited: false,
  tampered: "",
  conflict: false,
  message: "",
  jobId: "",
  actor: "",
  automatic: false,
  since: null,
  createdAt: "2026-12-01T09:00:00Z",
  updatedAt: "2026-12-01T09:00:00Z",
  appliedAt: null,
  ...over,
});

test("references split at the tag, not at a registry's port", () => {
  assert.deepEqual(splitRef("registry.example.com:5000/team/web"), {
    name: "registry.example.com:5000/team/web",
    tag: "",
    digest: "",
  });
  assert.equal(
    versionOf("registry.example.com:5000/web:1.4.0@sha256:" + "a".repeat(64)),
    "1.4.0 @aaaaaaaaaaaa",
  );
  assert.equal(versionOf("web"), "latest");
});

test("an image nobody scanned is never called clean", () => {
  assert.equal(findings(null), "Not scanned");
  assert.equal(findingTone(null), "neutral");
  const none = { critical: 0, high: 0, medium: 0, low: 0 };
  assert.equal(findings(none), "None known");
  assert.equal(findings({ ...none, critical: 1, low: 3 }), "1 critical, 3 low");
});

test("windows and policies read as sentences", () => {
  const p = defaultPolicy();
  assert.equal(p.auto, false);
  assert.equal(windowText(p.applyWindow), "Any time");
  const w = { days: [0, 6], start: "02:00", end: "04:00", timezone: "UTC" };
  assert.equal(windowText(w), "Sat, Sun 02:00 to 04:00 (UTC)");
  assert.equal(
    windowText({ ...w, days: [] }),
    "Every day 02:00 to 04:00 (UTC)",
  );
  assert.equal(windowText({ ...w, end: "02:00" }), "Sat, Sun (UTC)");
  const s = { policy: p } as Source;
  assert.equal(
    policyText(s),
    "Proposes up to minor updates. A person applies them",
  );
  assert.equal(
    policyText({ ...s, policy: { ...p, auto: true, applyWindow: w } }),
    "Proposes up to minor updates. Applies up to patch by itself: Sat, Sun 02:00 to 04:00 (UTC)",
  );
  assert.equal(duration(0.2), "Under 1 hour");
  assert.equal(duration(1), "1 hour");
  assert.equal(duration(72), "3 days");
});

test("applying says why it cannot", () => {
  assert.deepEqual(canApply(proposal()), { ok: true });
  assert.equal(canApply(proposal({ checks: "failed" })).ok, false);
  assert.equal(canApply(proposal({ edited: true })).ok, false);
  assert.equal(canApply(proposal({ tampered: "it goes to x" })).ok, false);
  assert.equal(canApply(proposal({ number: 0 })).ok, false);
  assert.equal(canApply(proposal({ state: "applied" })).ok, false);
  assert.equal(
    canApply(proposal({ kind: "stack", number: 0, checks: "" })).ok,
    true,
  );
  const refused = proposal();
  refused.evidence.findings = [
    { from: "", to: "", before: null, after: null, source: "", policy: "No" },
  ];
  assert.equal(canApply(refused).ok, false);
});

test("only what was applied can go back", () => {
  assert.equal(canGoBack(proposal()), false);
  const at = "2026-12-02T09:00:00Z";
  assert.equal(canGoBack(proposal({ state: "failed", appliedAt: at })), true);
  assert.equal(
    canGoBack(proposal({ state: "applied", appliedAt: at, revert: true })),
    false,
  );
  assert.equal(canGoBack(proposal({ kind: "stack", state: "failed" })), false);
  assert.equal(canGoBack(proposal({ kind: "stack", state: "applied" })), true);
});
