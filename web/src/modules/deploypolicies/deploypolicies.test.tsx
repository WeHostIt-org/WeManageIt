import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { PolicyNotes } from "../gitops/ResourceSyncs";
import { CheckResultView, CheckView } from "./CheckPolicy";
import {
  DecisionTable,
  ExceptionTable,
  PolicyTable,
  ViolationTable,
} from "./DeployPolicies";
import { RuleEditor, ScopeEditor } from "./PolicyDialog";
import {
  blankPolicy,
  canOverride,
  checkInput,
  counted,
  fixHref,
  isDeployPolicies,
  listOf,
  modeName,
  policyInput,
  scopeWords,
  subjectOf,
  viewFrom,
  viewHref,
  withRule,
  type Decision,
  type Exception,
  type Policy,
  type RuleInfo,
  type Violation,
} from "./model";

const html = renderToStaticMarkup;
const infos: RuleInfo[] = [
  {
    id: "privileged",
    name: "No Privileged Containers",
    description: "Full access to the host.",
    fix: "Remove it",
    severity: "critical",
    running: true,
  },
  {
    id: "image-tag",
    name: "Pinned Image Tags",
    description: "A moving tag changes under you.",
    fix: "Name a version",
    severity: "medium",
    values: "Tags that count as moving",
    defaults: ["latest"],
    required: true,
    running: true,
  },
  {
    id: "published-ports",
    name: "Published Ports",
    description: "Few ports.",
    fix: "Publish fewer",
    severity: "medium",
    max: "Most ports per service",
    defaultMax: 5,
    running: false,
  },
];
const policy: Policy = {
  ...blankPolicy(),
  id: "p1",
  name: "Baseline",
  rules: [
    { rule: "privileged", mode: "block" },
    { rule: "image-tag", mode: "warn", values: ["latest"] },
  ],
  scope: { environments: ["e1"], labels: ["stage=production"] },
  version: 3,
  openViolations: 2,
};
const violation: Violation = {
  id: "v1",
  policyId: "p1",
  policy: "Baseline",
  rule: "privileged",
  ruleName: "No Privileged Containers",
  mode: "block",
  severity: "critical",
  message: "runs privileged",
  fix: "Remove it",
  state: "open",
  kind: "container",
  container: "shop-web-1",
  environmentId: "e1",
  environmentName: "web-01",
  stack: "shop",
  stackId: "s1",
  firstSeen: "2026-12-20T10:00:00Z",
  lastSeen: "2026-12-21T10:00:00Z",
};
const decision: Decision = {
  id: "d1",
  at: "2026-12-20T10:00:00Z",
  environmentId: "e1",
  subject: "stack shop",
  actor: "ada",
  outcome: "blocked",
  breaches: [
    {
      policyId: "deploy:p1",
      name: "Baseline",
      mode: "enforce",
      severity: "critical",
      message: "web: runs privileged",
      fix: "Remove it",
    },
  ],
};
const nameOf = (id: string) => (id === "e1" ? "web-01" : "");

test("the address names the view", () => {
  assert.ok(isDeployPolicies("#deploy-policies/violations"));
  assert.ok(!isDeployPolicies("#deploy-policies-old"));
  assert.equal(viewFrom("#deploy-policies"), "policies");
  assert.equal(viewFrom("#deploy-policies/check"), "check");
  assert.equal(viewFrom("#deploy-policies/nope"), "policies");
  assert.equal(viewFrom(viewHref("decisions")), "decisions");
});

test("rules start with their usual values and go when off", () => {
  let rules = withRule([], infos[1], "warn");
  assert.deepEqual(rules, [
    { rule: "image-tag", mode: "warn", values: ["latest"] },
  ]);
  rules = withRule(rules, infos[2], "block");
  assert.equal(rules[1].max, 5);
  // A stricter mode keeps the values.
  rules = withRule(
    [{ rule: "image-tag", mode: "warn", values: ["edge"] }],
    infos[1],
    "block",
  );
  assert.deepEqual(rules, [
    { rule: "image-tag", mode: "block", values: ["edge"] },
  ]);
  assert.deepEqual(withRule(rules, infos[1], "off"), []);
  assert.equal(counted(policy.rules), "1 Block, 1 Warn");
  assert.equal(counted([]), "No rules on");
  assert.deepEqual(listOf(" a, b\n\nc "), ["a", "b", "c"]);
  assert.equal(policyInput({ ...policy, name: " Baseline " }).name, "Baseline");
  assert.equal(policyInput(policy).version, 3);
});

test("a scope reads as words", () => {
  assert.equal(scopeWords({}), "Every server");
  assert.equal(
    scopeWords(policy.scope, nameOf),
    "web-01; label stage=production",
  );
  assert.equal(
    scopeWords({ tenants: "chosen", tenantIds: [7] }),
    "Every server; 1 tenant",
  );
  assert.equal(modeName("enforce"), "Block");
});

test("only what was held today can be overridden", () => {
  const now = Date.parse("2026-12-20T20:00:00Z");
  assert.ok(canOverride(decision, now));
  assert.ok(!canOverride(decision, now + 24 * 3600_000));
  assert.ok(!canOverride({ ...decision, outcome: "warned" }, now));
  const recent = { ...decision, at: new Date().toISOString() };
  const page = html(
    <DecisionTable
      decisions={[recent]}
      nameOf={nameOf}
      onOverride={() => {}}
    />,
  );
  assert.match(page, /aria-label="Override stack shop"/);
  assert.match(page, /web: runs privileged/);
  assert.match(page, /web-01, by ada/);
  assert.ok(
    !html(<DecisionTable decisions={[recent]} nameOf={nameOf} />).includes(
      "Override",
    ),
  );
});

test("a violation links to where it is fixed", () => {
  const page = html(<ViolationTable violations={[violation]} />);
  assert.match(page, /href="#stack\/s1\/configuration">shop</);
  assert.match(page, /Remove it/);
  assert.ok(!page.includes("Actions"));
  const alone = html(
    <ViolationTable
      violations={[{ ...violation, stack: "", stackId: "", container: "lab" }]}
    />,
  );
  assert.match(alone, /href="#container\/e1\/lab\/overview">lab</);
});

test("what runs on a Swarm or a cluster links to its page", () => {
  const service: Violation = {
    ...violation,
    kind: "swarm-service",
    container: "shop_web",
    stackId: "",
    swarmId: "w1",
  };
  assert.equal(fixHref(service), "#Docker%20Swarm");
  assert.equal(subjectOf(service), "swarm-stack shop");
  assert.equal(subjectOf({ ...service, stack: "" }), "swarm-service shop_web");
  const workload: Violation = {
    ...violation,
    kind: "workload",
    workloadKind: "Deployment",
    container: "shop/web",
    stack: "",
    stackId: "",
  };
  assert.equal(subjectOf(workload), "workload shop/web");
  assert.equal(fixHref(workload), "#workload/e1/shop/Deployment/web/overview");
  assert.equal(
    fixHref({ ...workload, workloadKind: "Pod" }),
    "#pod/e1/shop/web/overview",
  );
  assert.equal(
    fixHref({ ...workload, workloadKind: "Service" }),
    "#Kubernetes",
  );
  const page = html(<ViolationTable violations={[service, workload]} />);
  assert.match(page, />shop_web<\/a>/);
  assert.match(page, /Swarm service, web-01/);
  assert.match(page, />shop\/web<\/a>/);
  assert.match(page, /Deployment, web-01/);
});

test("Check Policy sends only what the type reads", () => {
  const input = {
    file: "x",
    name: " shop ",
    namespace: " lab ",
    envFile: "A=1",
    environmentId: "",
    policyId: "",
  };
  const stack = checkInput({ type: "swarm", ...input });
  assert.equal(stack.name, "shop");
  assert.equal(stack.namespace, "");
  assert.equal(stack.envFile, "A=1");
  const manifest = checkInput({ type: "kubernetes", ...input });
  assert.equal(manifest.name, "");
  assert.equal(manifest.namespace, "lab");
  assert.equal(manifest.envFile, "");
  const form = html(<CheckView environments={[]} policies={[]} />);
  assert.match(form, /Swarm Stack File/);
  assert.match(form, /Kubernetes Manifest/);
});

test("policies and exceptions say what they cover", () => {
  const page = html(<PolicyTable policies={[policy]} nameOf={nameOf} />);
  assert.match(page, /1 Block, 1 Warn/);
  assert.match(page, /aria-label="2 open violations of Baseline"/);
  const x: Exception = {
    id: "x1",
    policyId: "p1",
    policy: "Baseline",
    environmentIds: ["e1", "gone"],
    subjects: ["stack shop"],
    reason: "Needs the driver",
    ownerId: "u1",
    ownerName: "ada",
    expiresAt: "2027-01-20T10:00:00Z",
    status: "active",
    createdBy: "ada",
    createdAt: "2026-12-20T10:00:00Z",
  };
  const table = html(
    <ExceptionTable exceptions={[x]} nameOf={nameOf} onEnd={() => {}} />,
  );
  assert.match(table, /web-01, A server/);
  assert.match(table, /Every rule/);
  assert.match(table, /aria-label="End exception for stack shop"/);
  assert.ok(
    !html(
      <ExceptionTable
        exceptions={[{ ...x, status: "expired" }]}
        nameOf={nameOf}
        onEnd={() => {}}
      />,
    ).includes("<button"),
  );
});

test("Check Policy shows the result, the fix and what was not checked", () => {
  const page = html(
    <CheckResultView
      result={{
        outcome: "block",
        policies: ["Baseline"],
        violations: decision.breaches,
        notChecked: ["web: NAME has no value"],
      }}
    />,
  );
  assert.match(page, /Blocked/);
  assert.match(page, /Baseline\. Remove it/);
  assert.match(page, /NAME has no value/);
  assert.match(
    html(
      <CheckResultView
        result={{
          outcome: "pass",
          policies: [],
          violations: [],
          notChecked: [],
        }}
      />,
    ),
    /No deploy policy covers this/,
  );
});

test("the form labels every rule and shows what it takes", () => {
  const form = html(
    <RuleEditor rules={policy.rules} infos={infos} onChange={() => {}} />,
  );
  assert.match(form, /aria-label="Mode of No Privileged Containers"/);
  assert.match(form, /Tags that count as moving/);
  // A rule that is off asks for nothing.
  assert.ok(!form.includes("Most ports per service"));
  assert.match(form, /Only checked before a deployment/);
  const scope = html(
    <ScopeEditor
      scope={{ tenants: "chosen", tenantIds: [7] }}
      environments={[]}
      admin={false}
      onChange={() => {}}
    />,
  );
  assert.match(scope, /Tenant 7/);
  assert.match(scope, /only adds to them/);
});

test("a GitOps plan shows what the policies say", () => {
  assert.equal(html(<PolicyNotes notes={[]} />), "");
  assert.match(
    html(
      <PolicyNotes
        notes={[{ mode: "block", message: "Baseline: web: runs privileged" }]}
      />,
    ),
    /Block.*runs privileged/,
  );
});
