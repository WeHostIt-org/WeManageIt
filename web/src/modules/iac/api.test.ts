import { assert, test } from "../observe/lib/testing";
import {
  applicable,
  approvalText,
  finished,
  linkedRun,
  playbook,
  refusedNames,
  runSummary,
  showValue,
  splitList,
  stateLabel,
  summaryText,
  triggerLabel,
  filterResources,
  overridesText,
  type Resource,
  hostAccessLabel,
  costChange,
  policiesBlock,
  policyLabel,
  type PolicyResult,
  type Run,
} from "./api";

const run = (patch: Partial<Run>): Run => ({
  id: "r1",
  kind: "plan",
  projectId: "p1",
  project: "network",
  environmentId: "e1",
  environment: "staging",
  jobId: "j1",
  trigger: "manual",
  commit: "",
  mergeRequest: "",
  untrusted: false,
  credentialsGiven: false,
  state: "queued",
  summary: { add: 0, change: 0, destroy: 0, import: 0 },
  error: "",
  startedBy: "alex",
  createdAt: "2026-12-01T10:00:00Z",
  startedAt: null,
  finishedAt: null,
  planFile: false,
  stateSerial: -1,
  tool: "tofu",
  ...patch,
});

test("summaryText counts changes and adds imports only when there are some", () => {
  assert.equal(
    summaryText({ add: 2, change: 1, destroy: 0, import: 0 }),
    "2 to add, 1 to change, 0 to destroy",
  );
  assert.equal(
    summaryText({ add: 0, change: 0, destroy: 0, import: 3 }),
    "0 to add, 0 to change, 0 to destroy, 3 to import",
  );
});

test("stateLabel and finished agree on every state", () => {
  assert.deepEqual(stateLabel("planned"), ["Changes Planned", "warn"]);
  assert.deepEqual(stateLabel("planned", "ansible"), [
    "Changes Expected",
    "warn",
  ]);
  assert.deepEqual(stateLabel("failed"), ["Failed", "bad"]);
  assert.equal(finished(run({ state: "running" })), false);
  assert.equal(finished(run({ state: "no_changes" })), true);
});

test("triggerLabel names what started a run", () => {
  assert.equal(triggerLabel(run({})), "Started by alex");
  assert.equal(triggerLabel(run({ trigger: "push" })), "Push");
  assert.equal(
    triggerLabel(run({ trigger: "merge_request", mergeRequest: "!12" })),
    "Merge Request !12",
  );
});

test("refusedNames flags names Core refuses for Credential variables", () => {
  assert.deepEqual(
    refusedNames(
      "# keys\nAWS_ACCESS_KEY_ID=x\nTF_CLI_ARGS=-target=a\nld_preload=/x\nPATH=/tmp\n1BAD=x\nARM_CLIENT_ID=y",
    ),
    ["TF_CLI_ARGS", "ld_preload", "PATH", "1BAD"],
  );
});

test("linkedRun reads the run a link names", () => {
  assert.equal(linkedRun("#IaC%20runs?run=abc"), "abc");
  assert.equal(linkedRun("#IaC%20runs"), "");
});

test("showValue shows text as it is and other values as JSON", () => {
  assert.equal(showValue(null), "");
  assert.equal(showValue("(sensitive value)"), "(sensitive value)");
  assert.equal(showValue({ a: 1 }), '{\n  "a": 1\n}');
});

test("applies: only trusted plans with changes and a kept plan file", () => {
  assert.equal(applicable(run({ state: "planned", planFile: true })), true);
  assert.equal(
    applicable(run({ state: "planned", planFile: true, untrusted: true })),
    false,
  );
  assert.equal(applicable(run({ state: "planned" })), false);
  assert.equal(
    applicable(run({ kind: "apply", state: "planned", planFile: true })),
    false,
  );
  assert.equal(finished(run({ state: "waiting" })), false);
  assert.deepEqual(stateLabel("outcome_unknown"), ["Outcome Unknown", "bad"]);
  assert.equal(
    approvalText(run({ approvalsNeeded: 2, approvers: ["alex"] })),
    "1 of 2 approvals",
  );
  assert.equal(triggerLabel(run({ trigger: "merge" })), "Apply on Merge");
});

test("Ansible runs: checks count changes, schedules are named", () => {
  const check = run({
    tool: "ansible",
    summary: { add: 0, change: 3, destroy: 0, import: 0 },
  });
  assert.equal(playbook(check), true);
  assert.equal(runSummary(check), "3 changes expected");
  assert.equal(
    runSummary({ ...check, summary: { ...check.summary, change: 1 } }),
    "1 change expected",
  );
  assert.equal(runSummary(run({})), "0 to add, 0 to change, 0 to destroy");
  assert.equal(triggerLabel(run({ trigger: "schedule" })), "Schedule");
  assert.equal(triggerLabel(run({ trigger: "flow" })), "Flow, as alex");
  assert.equal(
    hostAccessLabel(run({ hostAccess: "none" })),
    "Not Checked On Hosts",
  );
  assert.equal(
    hostAccessLabel(run({ hostAccess: "login" })),
    "Checked On Hosts, Approved",
  );
  assert.equal(hostAccessLabel(run({})), "");
  assert.deepEqual(splitList("web, db\n tag_x ,,"), ["web", "db", "tag_x"]);
});

test("iac policy results and cost changes", () => {
  const r = (patch: Partial<PolicyResult>): PolicyResult => ({
    name: "p",
    source: "admin",
    outcome: "pass",
    enforced: true,
    messages: [],
    ...patch,
  });
  assert.deepEqual(policyLabel(r({ outcome: "fail" })), ["Failed", "bad"]);
  assert.deepEqual(policyLabel(r({ outcome: "fail", enforced: false })), [
    "Failed (Advisory)",
    "bad",
  ]);
  assert.deepEqual(policyLabel(r({ outcome: "waived" })), [
    "Waived",
    "neutral",
  ]);
  assert.equal(policiesBlock([r({}), r({ outcome: "waived" })]), false);
  assert.equal(policiesBlock([r({ outcome: "error" })]), true);
  assert.equal(policiesBlock([r({ outcome: "fail", enforced: false })]), false);
  const cost = {
    currency: "USD",
    monthly: "1.00",
    past: "0.50",
    diff: "0.50",
    resources: [],
    unsupported: 0,
  };
  assert.equal(costChange(cost), "+0.50 USD");
  assert.equal(costChange({ ...cost, diff: "-2.00" }), "-2.00 USD");
});

test("autoscale runs name the Cloud pool and their overrides", () => {
  const r = run({
    trigger: "autoscale",
    startedBy: "pat",
    overrides: { server_count: "3" },
  });
  assert.equal(triggerLabel(r), "Cloud Pool, as pat");
  assert.equal(overridesText(r), "server_count = 3");
  assert.equal(overridesText(run({})), "");
});

test("filterResources matches address, type, ID and addresses", () => {
  const res = (over: Partial<Resource>): Resource => ({
    id: 1,
    projectId: "p1",
    project: "network",
    environmentId: "e1",
    environment: "staging",
    address: "hcloud_server.web",
    type: "hcloud_server",
    provider: "hetznercloud/hcloud",
    externalId: "4711",
    cloud: "hetzner",
    addresses: ["192.0.2.10"],
    updatedAt: "2026-12-01T09:00:00Z",
    ...over,
  });
  const list = [
    res({}),
    res({
      id: 2,
      address: "fake_db.main",
      type: "fake_db",
      externalId: "db-1",
      addresses: [],
    }),
  ];
  assert.equal(filterResources(list, "").length, 2);
  assert.equal(filterResources(list, "192.0.2").length, 1);
  assert.equal(filterResources(list, "DB-1").length, 1);
  assert.equal(filterResources(list, "hcloud 4711").length, 1);
  assert.equal(filterResources(list, "nothing").length, 0);
});
