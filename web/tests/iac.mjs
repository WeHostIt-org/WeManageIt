// Infrastructure as code in a real browser against the built app (npm run
// build), with Core's API mocked: the area's pages in the sidebar, a
// project with its environments and variables, starting a plan, a run's
// masked output and resource changes, runner images and limits, the
// webhook secret shown once, an Ansible project with its hosts, schedule,
// check dialog and host results, and 390px and 320px screens. Screenshots at
// 1440px and 390px go to WMI_SHOTS (or none).
//
//   node tests/iac.mjs [dist]
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const shots = process.env.WMI_SHOTS || "";
if (shots) fs.mkdirSync(shots, { recursive: true });
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};

const digest = "@sha256:" + "4f".repeat(32);
const image = {
  id: "img1",
  name: "OpenTofu 1.9",
  tool: "tofu",
  version: "1.9.0",
  image: "ghcr.io/opentofu/opentofu:1.9.0" + digest,
  licence: "MPL-2.0",
  projects: 1,
  approved: true,
  approvedBy: "pat",
  updatedAt: "2026-12-01T09:00:00Z",
};
const environment = {
  id: "env1",
  projectId: "p1",
  name: "staging",
  runnerKind: "server",
  runnerId: "e1",
  runnerName: "runner-01",
  network: "iac-egress",
  proxyUrl: "",
  cpus: 1,
  memoryMb: 2048,
  diskMb: 4096,
  pids: 512,
  timeoutMinutes: 30,
  diskQuota: false,
  backend: "builtin",
  workspaceName: "",
  credentialId: "cred1",
  approvals: 2,
  approverGroups: ["Platform leads"],
  safe: false,
  applyOnMerge: false,
  version: 1,
};
const run = (id, state, extra = {}) => ({
  id,
  kind: "plan",
  stateSerial: 3,
  projectId: "p1",
  project: "network",
  environmentId: "env1",
  environment: "staging",
  jobId: "j" + id,
  trigger: "manual",
  commit: "9b2c4e1f0a7d3c5b8e6f1a2b3c4d5e6f7a8b9c0d",
  mergeRequest: "",
  untrusted: false,
  credentialsGiven: true,
  state,
  summary: { add: 1, change: 0, destroy: 1, import: 0 },
  error: "",
  startedBy: "pat",
  createdAt: "2026-12-01T10:00:00Z",
  startedAt: "2026-12-01T10:00:05Z",
  finishedAt: "2026-12-01T10:01:00Z",
  planFile: state === "planned",
  planExpires: "2026-12-02T10:01:00Z",
  ...extra,
});
const applyRun = run("run5", "waiting", {
  kind: "apply",
  planRunId: "run1",
  planFile: false,
  approvalsNeeded: 2,
  approvers: [],
  approvalId: "ap1",
});
const mrRun = run("run3", "planned", {
  trigger: "merge_request",
  mergeRequest: "!7",
  untrusted: true,
  credentialsGiven: false,
  commit: "7c1d2e3f4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d",
  planFile: false,
});
const project = {
  id: "p1",
  name: "network",
  description: "",
  repositoryId: "r1",
  repository: "infra",
  branch: "main",
  path: "network",
  imageId: "img1",
  image: image.image,
  tool: "tofu",
  workspaceId: "w1",
  access: [],
  webhook: false,
  pushPlans: true,
  mergeRequestPlans: true,
  forkPlans: false,
  requestComments: true,
  version: 1,
  createdAt: "2026-12-01T09:00:00Z",
  updatedAt: "2026-12-01T09:00:00Z",
  environments: [environment],
  variables: [
    {
      id: "v1",
      projectId: "p1",
      environmentId: "",
      name: "region",
      kind: "terraform",
      source: "value",
      sensitive: false,
      value: "eu-west-1",
      hasValue: true,
      reference: "",
    },
    {
      id: "v2",
      projectId: "p1",
      environmentId: "env1",
      name: "db_password",
      kind: "terraform",
      source: "value",
      sensitive: true,
      value: "",
      hasValue: true,
      reference: "",
    },
  ],
  lastRun: run("run1", "planned"),
};
const detail = {
  ...run("run1", "planned"),
  output:
    "WMI_STEP init\nInitializing provider fake/cloud from the lock file.\nprovider debug: TF_VAR_db_password=***\nPlan: 1 to add, 0 to change, 1 to destroy.\n",
  changes: [
    {
      address: "fake_database.main",
      type: "fake_database",
      name: "main",
      provider: "registry.opentofu.org/fake/cloud",
      actions: ["create"],
      action: "create",
      before: null,
      after: {
        name: "main",
        password: "(sensitive value)",
        region: "eu-west-1",
      },
    },
    {
      address: "fake_network.edge",
      type: "fake_network",
      name: "edge",
      provider: "registry.opentofu.org/fake/cloud",
      actions: ["delete", "create"],
      action: "replace",
      before: { cidr: "10.0.0.0/24" },
      after: { cidr: "10.1.0.0/24" },
    },
  ],
  outputs: [
    { name: "db_password", action: "create", sensitive: true, after: null },
  ],
  truncated: false,
};

// An Ansible project: Servers by tag, a login, a schedule, and a check
// with host results and changes grouped by task.
const ansibleImage = {
  ...image,
  id: "img2",
  name: "Ansible 2.17",
  tool: "ansible",
  version: "2.17",
  image: "registry.example.com/ansible:2.17" + digest,
  licence: "GPL-3.0",
};
const production = {
  ...environment,
  id: "env2",
  projectId: "p2",
  name: "production",
  backend: "none",
  credentialId: "",
  approvals: 1,
  approverGroups: [],
  serverTags: ["web"],
  servers: ["e3"],
  sshLogin: "deploy",
  checkLogin: "",
  autoHostChecks: false,
  showDiff: false,
  scheduleHours: 6,
  scheduleOwner: "pat",
  scheduleNext: "2026-12-01T16:00:00Z",
  scheduleNote: "",
};
const opsProject = {
  ...project,
  id: "p2",
  name: "ops",
  repository: "ops",
  path: "ansible",
  playbook: "site.yml",
  imageId: "img2",
  image: ansibleImage.image,
  tool: "ansible",
  environments: [production],
  variables: [
    {
      id: "v3",
      projectId: "p2",
      environmentId: "",
      name: "nginx_port",
      kind: "ansible",
      source: "value",
      sensitive: false,
      value: "8080",
      hasValue: true,
      reference: "",
    },
    {
      id: "v4",
      projectId: "p2",
      environmentId: "",
      name: "default",
      kind: "vault",
      source: "reference",
      sensitive: true,
      value: "",
      hasValue: true,
      reference: "bao://kv/ops/vault",
    },
  ],
  lastRun: undefined,
};
const check = run("run6", "planned", {
  projectId: "p2",
  project: "ops",
  environmentId: "env2",
  environment: "production",
  tool: "ansible",
  limit: "tag_web,db-1",
  tags: "nginx",
  stateSerial: -1,
  hostAccess: "login",
  summary: { add: 0, change: 3, destroy: 0, import: 0 },
});
const checkDetail = {
  ...check,
  output:
    "WMI_STEP check\nLeft out: web-3: SSH certificates are not set up on it\nPLAY RECAP\n",
  changes: [],
  outputs: [],
  truncated: false,
  applies: [],
  hosts: [
    {
      host: "db-1",
      ok: 4,
      changed: 1,
      failed: 0,
      skipped: 1,
      unreachable: 0,
      ignored: 0,
    },
    {
      host: "web-1",
      ok: 3,
      changed: 1,
      failed: 0,
      skipped: 0,
      unreachable: 0,
      ignored: 0,
    },
    {
      host: "web_2",
      ok: 3,
      changed: 1,
      failed: 0,
      skipped: 0,
      unreachable: 0,
      ignored: 0,
    },
  ],
  tasks: [
    {
      task: "Install nginx",
      status: "changed",
      message: "",
      hosts: ["db-1", "web-1", "web_2"],
      more: 0,
    },
  ],
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE || process.env.WMI_BROWSER
    ? {
        executablePath:
          process.env.WMI_BROWSER_EXECUTABLE || process.env.WMI_BROWSER,
      }
    : { channel: "msedge" }),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  // Screenshots never catch the sidebar part-way through its slide.
  reducedMotion: "reduce",
});
const calls = [];
await context.route("http://wmi.test/**", async (route) => {
  const req = route.request();
  const url = new URL(req.url());
  if (!url.pathname.startsWith("/api/")) {
    const file = path.join(
      dist,
      url.pathname === "/" ? "index.html" : url.pathname,
    );
    if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
    return route.fulfill({
      body: fs.readFileSync(file),
      contentType: types[path.extname(file)] || "application/octet-stream",
    });
  }
  const p = url.pathname.slice(4);
  calls.push({ method: req.method(), path: p, body: req.postData() });
  const cloudConn = {
    id: "c1",
    name: "Hetzner",
    provider: "hetzner",
    currency: "EUR",
    sync: true,
    actions: true,
    destroy: true,
    maxServers: 10,
    maxVcpus: 40,
    maxMemoryGb: 80,
    maxMonthly: "100.00",
    state: "ok",
    message: "",
    checkedAt: null,
    okAt: null,
    servers: 2,
    created: 0,
    createdMonthly: "0.00",
    revision: 1,
    createdBy: "pat",
  };
  const cloudServer = (name, externalId, managedBy) => ({
    id: "cs-" + externalId,
    providerId: "c1",
    provider: "hetzner",
    connection: "Hetzner",
    externalId,
    name,
    origin: "found",
    kind: managedBy ? "agent" : "unmanaged",
    ownership: "account",
    state: "seen",
    status: "running",
    type: "cx22",
    location: "fsn1",
    image: "debian-12",
    vcpus: 2,
    memoryMb: 4096,
    diskGb: 40,
    monthly: "4.50",
    currency: "EUR",
    ipv4: "192.0.2.10",
    ipv6: "",
    tags: {},
    providerProtected: false,
    protected: false,
    volumes: 0,
    environmentId: "",
    environmentName: "",
    poolId: "",
    poolName: "",
    bound: "",
    drainAt: null,
    providerCreated: null,
    seenAt: null,
    goneAt: null,
    createdBy: "",
    createdAt: "2026-12-01T09:00:00Z",
    version: 1,
    ...(managedBy ? { managedBy } : {}),
  });
  const cloudPool = {
    id: "pool1",
    name: "web",
    providerId: "c1",
    connection: "Hetzner",
    currency: "EUR",
    type: "cx22",
    location: "fsn1",
    image: "debian-12",
    minSize: 1,
    maxSize: 4,
    mode: "propose",
    metric: "cpu",
    outAbove: 75,
    inBelow: 25,
    sustainMinutes: 10,
    cooldownOutMinutes: 15,
    cooldownInMinutes: 60,
    maxStep: 1,
    scaleIn: false,
    drainMinutes: 15,
    state: "ok",
    stopReason: "",
    stoppedAt: null,
    errors: 0,
    backoffUntil: null,
    lastOutAt: null,
    lastInAt: null,
    evaluatedAt: null,
    decision:
      "Waiting for the autoscale plan to be reviewed and applied in IaC",
    signal: "",
    target: 2,
    size: 1,
    enrolled: 1,
    pending: 0,
    draining: 0,
    unitMonthly: "4.50",
    atMax: "18.00",
    monthly: "4.50",
    version: 1,
    createdBy: "pat",
    updatedBy: "pat",
    updatedAt: null,
    backend: "cloud",
    iacEnvironmentId: "",
    iacVariable: "",
    iacTarget: "",
    iacPending: false,
  };
  const json = (body, status = 200) =>
    route.fulfill({
      status,
      contentType: "application/json",
      body: JSON.stringify(body),
    });
  if (p === "/me")
    return json({
      id: "u1",
      username: "pat",
      role: "admin",
      displayName: "Pat",
    });
  if (p === "/events") return route.abort();
  if (p === "/tenancy/me") return route.fulfill({ status: 404 });
  if (p === "/auth/status") return json({ setupRequired: false });
  if (p === "/settings")
    return json({ instanceName: "WeManageIt", refreshSeconds: 60 });
  if (p === "/environments")
    return json([
      {
        id: "e1",
        name: "runner-01",
        kind: "docker",
        endpoint: "agent://e1",
        tags: [],
        status: "online",
      },
      {
        id: "e3",
        name: "web-1",
        kind: "docker",
        endpoint: "agent://e3",
        tags: ["web"],
        status: "online",
      },
      {
        id: "e4",
        name: "db-1",
        kind: "docker",
        endpoint: "agent://e4",
        tags: ["db"],
        status: "online",
      },
    ]);
  if (p === "/iac/overview")
    return json({
      projects: 1,
      environments: 1,
      running: 0,
      failed24h: 0,
      changes: 1,
      images: 1,
      recent: [run("run1", "planned")],
    });
  if (p === "/iac/projects") return json([project, opsProject]);
  if (p === "/iac/projects/p1/readme")
    return json({
      projectId: "p1",
      project: "network",
      text: "# Network\n\nThe shared network for example.com.",
      commit: "0123456789abcdef0123",
      cut: false,
      readAt: "2026-12-01T09:00:00Z",
    });
  if (p === "/iac/projects/p1") return json(project);
  if (p === "/iac/projects/p2") return json(opsProject);
  if (p === "/iac/environments/env2/plan" && req.method() === "POST")
    return json({ ...check, id: "run7", state: "queued" }, 202);
  if (p === "/iac/runs/run6") return json(checkDetail);
  if (p === "/iac/runs/run7")
    return json({
      ...checkDetail,
      id: "run7",
      state: "running",
      hosts: [],
      tasks: [],
    });
  if (p === "/iac/runs")
    return json([
      run("run1", "planned"),
      run("run0", "failed", {
        error: "The lock file is missing",
        planFile: false,
      }),
    ]);
  if (p === "/iac/runs/run9")
    return json({
      ...detail,
      id: "run9",
      trigger: "autoscale",
      startedBy: "pat",
      summary: { add: 2, change: 0, destroy: 0, import: 0 },
      overrides: { server_count: "3" },
      autoscaleWarning:
        "This autoscale plan was asked to change 1 servers, but it changes 2 resources",
    });
  if (p === "/iac/runs/run1")
    return json({
      ...detail,
      cost: {
        currency: "USD",
        monthly: "142.50",
        past: "100.00",
        diff: "42.50",
        resources: [
          { name: "fake_database.main", monthly: "120.25" },
          { name: "fake_network.edge", monthly: "22.25" },
        ],
        unsupported: 1,
      },
    });
  if (p === "/iac/runs/run1/policies")
    return json([
      {
        policyId: "pol1",
        name: "No destroys in production",
        source: "admin",
        outcome: "waived",
        enforced: true,
        messages: ["fake_network.edge is replaced"],
        waiverId: "w1",
        waivedUntil: "2027-01-10T00:00:00Z",
      },
      {
        name: "tags.rego",
        source: "repository",
        outcome: "fail",
        enforced: true,
        messages: ["fake_database.main has no owner tag"],
      },
      {
        policyId: "pol2",
        name: "Cost note",
        source: "admin",
        outcome: "warn",
        enforced: false,
        messages: ["The plan adds more than 10 a month"],
      },
    ]);
  if (p === "/iac/policies" && req.method() === "GET")
    return json([
      {
        id: "pol1",
        name: "No destroys in production",
        description: "Resources are never destroyed in production.",
        rego: "package wmi\n",
        enforcement: "deny",
        environments: ["env2"],
        environmentNames: ["ops / production"],
        enabled: true,
        updatedBy: "pat",
        updatedAt: "2026-12-01T09:00:00Z",
        version: 1,
      },
      {
        id: "pol2",
        name: "Cost note",
        description: "",
        rego: "package wmi\n",
        enforcement: "warn",
        environments: [],
        environmentNames: [],
        enabled: true,
        updatedBy: "pat",
        updatedAt: "2026-12-01T09:00:00Z",
        version: 1,
      },
    ]);
  if (p === "/iac/policies" && req.method() === "POST")
    return json({ id: "pol3" }, 201);
  if (p === "/iac/policies/test")
    return json({
      deny: ["fake_network.edge is destroyed in production"],
      warn: [],
    });
  if (p === "/iac/waivers" && req.method() === "GET")
    return json([
      {
        id: "w1",
        policyId: "pol1",
        policy: "No destroys in production",
        environmentId: "env1",
        environment: "staging",
        project: "network",
        reason: "Planned edge move",
        expiresAt: "2099-01-10T00:00:00Z",
        createdBy: "pat",
        createdAt: "2026-12-01T09:00:00Z",
      },
    ]);
  if (p === "/iac/waivers" && req.method() === "POST")
    return json({ id: "w2" }, 201);
  // Cloud, for its IaC parts: the Managed by IaC badge and filter, and a
  // pool that scales through an IaC environment.
  if (p === "/cloud")
    return json({
      settings: {
        paused: false,
        pausedBy: "",
        pausedAt: null,
        pauseReason: "",
        approveCreate: true,
        approveDestroy: true,
        approveChange: true,
        selfApproval: false,
        approvalGroups: [],
        enrolMinutes: 20,
        version: 1,
      },
      connections: [cloudConn],
      kinds: { managed: 0, agent: 1, unmanaged: 1, unknown: 0 },
      monthly: { EUR: "9.00" },
      createdMonthly: {},
      failing: 0,
      restricted: false,
      generatedAt: "2026-12-01T09:00:00Z",
    });
  if (p === "/cloud/servers")
    return json({
      servers: [
        cloudServer("web-1", "4711", {
          projectId: "p1",
          project: "network",
          environmentId: "env1",
          environment: "staging",
          address: "module.web.hcloud_server.web[0]",
        }),
        cloudServer("old-db", "99"),
      ],
      restricted: false,
    });
  if (p === "/cloud/provider-kinds")
    return json([
      {
        id: "hetzner",
        label: "Hetzner Cloud",
        currency: "EUR",
        endpoint: "",
        scope: "",
        protection: true,
      },
    ]);
  if (p === "/cloud/operations" || p === "/cloud/findings") return json([]);
  if (p === "/cloud/pools" && req.method() === "GET")
    return json([
      {
        ...cloudPool,
        backend: "iac",
        iacEnvironmentId: "env1",
        iacVariable: "server_count",
        iacTarget: "network / staging",
        iacPending: true,
      },
    ]);
  if (p === "/cloud/pools/estimate")
    return json({
      currency: "EUR",
      unitMonthly: "4.50",
      atMax: "18.00",
      othersServers: 0,
      othersMonthly: "0.00",
      maxServers: 10,
      maxMonthly: "100.00",
      problem: "",
    });
  if (p === "/cloud/pools" && req.method() === "POST")
    return json(cloudPool, 201);
  if (p === "/cloud/providers/c1/catalog")
    return json({
      types: [
        {
          id: "cx22",
          name: "cx22",
          vcpus: 2,
          memoryMb: 4096,
          diskGb: 40,
          monthly: "4.50",
          hourly: "0.01",
          prices: {},
          deprecated: false,
          allowed: true,
        },
      ],
      locations: [{ id: "fsn1", name: "Falkenstein" }],
      images: [{ id: "debian-12", name: "Debian 12" }],
      fetchedAt: "2026-12-01T09:00:00Z",
    });
  if (p === "/iac/resources")
    return json(
      [
        {
          id: 1,
          projectId: "p1",
          project: "network",
          environmentId: "env1",
          environment: "staging",
          address: "module.web.hcloud_server.web[0]",
          type: "hcloud_server",
          provider: "hetznercloud/hcloud",
          externalId: "4711",
          cloud: "hetzner",
          addresses: ["192.0.2.10"],
          updatedAt: "2026-12-01T09:00:00Z",
        },
        {
          id: 2,
          projectId: "p1",
          project: "network",
          environmentId: "env3",
          environment: "qa",
          address: "fake_database.main",
          type: "fake_database",
          provider: "example/fake",
          externalId: "db-1",
          addresses: [],
          updatedAt: "2026-12-01T09:00:00Z",
        },
      ].filter(
        (r) =>
          !req.url().includes("environment=") ||
          req.url().includes("environment=" + r.environmentId),
      ),
    );
  if (p === "/iac/drift")
    return json([
      {
        id: "d1",
        projectId: "p1",
        project: "network",
        environmentId: "env1",
        environment: "staging",
        runId: "run1",
        state: "open",
        changes: 2,
        resources: ["create fake_database.main", "replace fake_network.edge"],
        note: "",
        acceptedBy: "",
        createdAt: "2026-12-01T06:00:00Z",
        updatedAt: "2026-12-01T06:00:00Z",
      },
      {
        id: "d2",
        projectId: "p2",
        project: "web servers",
        environmentId: "env2",
        environment: "production",
        runId: "run6",
        state: "accepted",
        changes: 1,
        resources: ["change Install nginx on web-1"],
        note: "Hotfix kept until the next release",
        acceptedBy: "pat",
        acceptedUntil: "2099-01-10T00:00:00Z",
        createdAt: "2026-12-01T06:00:00Z",
        updatedAt: "2026-12-01T07:00:00Z",
      },
    ]);
  if (p === "/iac/drift/d1/accept" && req.method() === "POST") return json({});
  if (p === "/iac/drift/d1/reconcile" && req.method() === "POST")
    return json(run("run2", "queued"), 202);
  if (p === "/iac/runs/run3")
    return json({ ...detail, ...mrRun, output: "Plan: 1 to add\n" });
  if (p === "/iac/runs/run3/review")
    return json({
      runId: "run3",
      mergeRequest: "!7",
      branch: "main",
      base: "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b",
      commit: mrRun.commit,
      files: [
        { path: "network/extra.tf", status: "A", shown: true },
        { path: "README.md", status: "M", shown: false },
      ],
      diff: '--- /dev/null\n+++ b/network/extra.tf\n+resource "fake_database" "extra" {}\n',
      truncated: false,
      approvable: true,
    });
  if (p === "/iac/runs/run3/approve" && req.method() === "POST")
    return json(run("run2", "queued", { approvedBy: "pat" }), 202);
  if (p === "/iac/runs/run1/apply" && req.method() === "POST")
    return json(applyRun, 202);
  if (p === "/iac/runs/run5")
    return json({
      ...detail,
      ...applyRun,
      output: "",
      applies: [],
    });
  if (p === "/iac/environments/env1/state")
    return json({
      backend: "builtin",
      path: "/hooks/iac-state/env1",
      versions: [
        {
          id: "sv2",
          serial: 4,
          lineage: "lin-1",
          bytes: 2048,
          source: "apply",
          runId: "run4",
          createdBy: "pat",
          createdAt: "2026-12-01T11:00:00Z",
        },
        {
          id: "sv1",
          serial: 3,
          lineage: "lin-1",
          bytes: 1900,
          source: "upload",
          createdBy: "pat",
          createdAt: "2026-12-01T09:30:00Z",
        },
      ],
      tokens: [
        {
          id: "t1",
          name: "ci-pipeline",
          createdBy: "pat",
          createdAt: "2026-12-01T09:40:00Z",
        },
      ],
    });
  if (p === "/iac/environments/env1/outputs")
    return json({
      runId: "run4",
      appliedAt: "2026-12-01T11:00:00Z",
      values: [
        { name: "endpoint", sensitive: false, value: "db.example.com" },
        { name: "db_password", sensitive: true },
      ],
    });
  if (p === "/iac/environments/env1/state-tokens" && req.method() === "POST")
    return json(
      {
        id: "t2",
        token: "wmis_example0123456789",
        path: "/hooks/iac-state/env1",
      },
      201,
    );
  if (p === "/iac/networks")
    return json([
      {
        id: "n1",
        environmentId: "e1",
        server: "runner-01",
        name: "iac-egress",
        untrusted: false,
        createdBy: "pat",
        createdAt: "2026-12-01T09:00:00Z",
      },
    ]);
  if (p === "/iac/environments/env1/plan" && req.method() === "POST")
    return json(run("run2", "queued"), 202);
  if (p === "/iac/runs/run2")
    return json({
      ...detail,
      ...run("run2", "running"),
      output: "WMI_STEP init\n",
      changes: [],
      outputs: [],
    });
  if (p === "/iac/projects/p1/webhook")
    return json({ secret: "whsec-example-0123456789", path: "/hooks/iac/p1" });
  if (p === "/iac/runner-images") return json([image, ansibleImage]);
  if (p === "/iac/settings")
    return json({
      planFileHours: 24,
      maxSourceMb: 64,
      maxFileMb: 16,
      maxFiles: 20000,
      fetchMinutes: 5,
    });
  if (p === "/git/repositories") return json([{ id: "r1", name: "infra" }]);
  if (p === "/workspaces") return json([{ id: "w1", name: "Platform" }]);
  if (p === "/builders") return json([]);
  if (p.startsWith("/connection-resources"))
    return json([{ id: "cred1", name: "Cloud keys", type: "iac_env" }]);
  if (process.env.WMI_DEBUG) console.log("unmocked", req.method(), p);
  return route.fulfill({ status: 404, body: "{}" });
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));

async function open(hash, heading) {
  await page.goto("http://wmi.test/" + hash);
  await page
    .getByRole("heading", { name: new RegExp("^" + heading) })
    .first()
    .waitFor({ timeout: 15000 })
    .catch(async (e) => {
      console.error(
        errors,
        (await page.locator("body").innerText()).slice(0, 800),
      );
      throw e;
    });
}
async function fits(width) {
  await page.setViewportSize({ width, height: 844 });
  await page.waitForTimeout(150);
  const wide = await page.evaluate(
    () => document.documentElement.scrollWidth > window.innerWidth + 1,
  );
  const culprits = wide
    ? await page.evaluate(() =>
        [...document.querySelectorAll("body *")]
          .filter(
            (e) => e.getBoundingClientRect().right > window.innerWidth + 1,
          )
          .slice(-5)
          .map((e) => e.tagName + "." + e.className),
      )
    : [];
  assert.equal(wide, false, `the page fits a ${width}px screen: ${culprits}`);
  await page.setViewportSize({ width: 1440, height: 1000 });
}
// closeDrawer closes the navigation drawer a narrow screen may leave open.
async function closeDrawer(dialog = false) {
  // A pointer left over the collapsed sidebar would open its flyout.
  await page.mouse.move(page.viewportSize().width - 4, 4);
  await page.waitForTimeout(150);
  // A dialog being shot stays open (the drawer is closed at 1440px).
  if (!dialog) await page.keyboard.press("Escape");
  // Let the layout finish its move between narrow and wide.
  await page.waitForTimeout(900);
}
async function shot(name, dialog = false) {
  if (!shots) return;
  await page.setViewportSize({ width: 1440, height: 1000 });
  await closeDrawer(dialog);
  await page.screenshot({
    path: path.join(shots, name + "-1440.png"),
    fullPage: true,
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await closeDrawer(dialog);
  await page.screenshot({
    path: path.join(shots, name + "-390.png"),
    fullPage: true,
  });
  await page.setViewportSize({ width: 1440, height: 1000 });
}

// Overview: counts and the newest run.
await open("#IaC%20overview", "IaC Overview");
await page.getByText("Changes Planned").first().waitFor();
await shot("iac-overview");

// Projects: the list, then a project with its environments and variables.
await open("#IaC%20projects", "IaC Projects");
await page.getByRole("button", { name: "network" }).click();
await page.getByRole("heading", { name: "Environments" }).waitFor();
assert.ok(await page.getByText("Sensitive, Saved").isVisible());
assert.equal(await page.getByText("eu-west-1").count(), 1);
await page.locator("summary", { hasText: "README" }).click();
assert.ok(
  await page.getByText(/The shared network for example.com/).isVisible(),
);
assert.ok(await page.getByText(/From commit 0123456789ab/).isVisible());
assert.ok(
  await page.getByRole("button", { name: "Copy Docs Live Block" }).isVisible(),
);
await fits(390);
await fits(320);
await shot("iac-project");

// The webhook secret is shown once, in a dialog.
await page.getByRole("button", { name: "Set Webhook" }).click();
const dialog = page.getByRole("dialog", { name: "Webhook Secret" });
await dialog.waitFor();
assert.ok(await dialog.getByText("whsec-example-0123456789").isVisible());
assert.ok(await dialog.getByText("/hooks/iac/p1").isVisible());
await dialog.getByRole("button", { name: "Done" }).click();

// Adding an environment offers the runner, network and limits.
await page.getByRole("button", { name: "Add Environment" }).click();
const envForm = page.getByRole("dialog", { name: "Add Environment" });
await envForm.waitFor();
for (const label of [
  "Runner",
  "Network",
  "Memory (MB)",
  "Time Limit (Minutes)",
  "Credential",
  "Approvals",
  "Approver Groups",
])
  assert.ok(await envForm.getByLabel(label).first().isVisible(), label);
assert.equal(
  await envForm.getByLabel("Approvals", { exact: true }).inputValue(),
  "1",
);
await fits(390);
await envForm.getByRole("button", { name: "Cancel" }).click();

// State: outputs without sensitive values, versions, lock and tokens.
await page
  .getByRole("button", { name: "State and Outputs of staging" })
  .click();
const stateDialog = page.getByRole("dialog", { name: "State of staging" });
await stateDialog.waitFor();
await stateDialog.getByText("db.example.com").waitFor();
assert.ok(await stateDialog.getByText("Sensitive, Not Shown").isVisible());
assert.ok(
  await stateDialog
    .getByRole("button", { name: "Roll back to serial 3" })
    .isVisible(),
);
assert.equal(
  await stateDialog
    .getByRole("button", { name: "Roll back to serial 4" })
    .count(),
  0,
);
await stateDialog.getByLabel("Token Name").fill("laptop");
await stateDialog.getByRole("button", { name: "Make Token" }).click();
await stateDialog.getByText("wmis_example0123456789").waitFor();
await fits(390);
await fits(320);
await shot("iac-state", true);
if (!(await stateDialog.isVisible()))
  await page
    .getByRole("button", { name: "State and Outputs of staging" })
    .click();
await stateDialog.getByRole("button", { name: "Close" }).last().click();

// Starting a plan opens its run.
await page.getByRole("button", { name: "Start Plan in staging" }).click();
await page.waitForURL(/run=run2/);
assert.ok(
  calls.some(
    (c) => c.method === "POST" && c.path === "/iac/environments/env1/plan",
  ),
);

// Runs: the list and a run with masked output and resource changes.
await open("#IaC%20runs", "IaC Runs");
assert.ok(await page.getByText("The lock file is missing").isVisible());
await page.getByRole("link", { name: "network · staging" }).first().click();
await page.getByRole("heading", { name: "Resource Changes" }).waitFor();
assert.ok(
  await page
    .getByRole("group")
    .getByText("fake_database.main", { exact: true })
    .isVisible(),
);
assert.ok(await page.getByText("Replace", { exact: true }).isVisible());
assert.ok(
  await page.getByRole("link", { name: /Download Plan File/ }).isVisible(),
);
await page
  .getByRole("group")
  .getByText("fake_database.main", { exact: true })
  .click();
assert.ok(await page.getByText("(sensitive value)").isVisible());
await fits(390);
await fits(320);
await shot("iac-run");

// Asking for an apply: a plan that destroys needs the environment's name.
await page.getByRole("button", { name: "Ask for Apply" }).click();
const applyDialog = page.getByRole("dialog", { name: "Ask for Apply" });
await applyDialog.waitFor();
const ask = applyDialog.getByRole("button", { name: "Ask for Apply" });
assert.equal(await ask.isDisabled(), true);
await applyDialog.getByLabel(/Type staging to confirm/).fill("staging");
assert.equal(await ask.isDisabled(), false);
await fits(390);
await fits(320);
await shot("iac-apply", true);
if (!(await applyDialog.isVisible())) {
  await page.getByRole("button", { name: "Ask for Apply" }).click();
  await applyDialog.getByLabel(/Type staging to confirm/).fill("staging");
}
await ask.click();
await page.waitForURL(/run=run5/);
assert.equal(
  JSON.parse(calls.find((c) => c.path === "/iac/runs/run1/apply").body).confirm,
  "staging",
);
await page.getByText("Waiting for Approval").first().waitFor();
assert.ok(await page.getByText("0 of 2 approvals").isVisible());
assert.equal(
  await page.getByRole("button", { name: "Ask for Apply" }).count(),
  0,
);
await fits(390);
await fits(320);
await shot("iac-apply-run");

// A merge request plan: review its commit and approve it, which plans
// that commit with Credentials and opens the new run.
await open("#IaC%20runs?run=run3", "network");
await page.getByText("Untrusted, No Credentials").waitFor();
await page.getByRole("button", { name: "Review Commit" }).click();
const review = page.getByRole("dialog", { name: "Review Commit" });
await review.waitFor();
await review.getByText("network/extra.tf", { exact: true }).waitFor();
assert.ok(await review.getByText("(not shown below)").isVisible());
await fits(390);
await fits(320);
await shot("iac-review", true);
// The screenshots close dialogs: open it again.
if (!(await review.isVisible()))
  await page.getByRole("button", { name: "Review Commit" }).click();
await review.getByRole("button", { name: "Approve and Plan" }).click();
await page.waitForURL(/run=run2/);
const approval = calls.find((c) => c.path === "/iac/runs/run3/approve");
assert.equal(JSON.parse(approval.body).commit, mrRun.commit);

// Ansible: a project with hosts by tag and a schedule, a check limited
// to hosts and tags, and a check's results per host and task.
await open("#IaC%20projects", "IaC Projects");
await page.getByRole("button", { name: "ops" }).click();
await page.getByRole("heading", { name: "Environments" }).waitFor();
assert.ok(await page.getByText("Every 6 h as pat").isVisible());
assert.ok(await page.getByText("Vault password").isVisible());
assert.equal(
  await page
    .getByRole("button", { name: "State and Outputs of production" })
    .count(),
  0,
);
await page.getByRole("button", { name: "Edit production" }).click();
const ansibleEnv = page.getByRole("dialog", { name: "Edit Environment" });
await ansibleEnv.waitFor();
for (const label of [
  "Server Tags",
  "SSH Login",
  "Check Login",
  "Check Every (Hours)",
])
  assert.ok(await ansibleEnv.getByLabel(label).first().isVisible(), label);
// Automatic checks need a Check Login; diffs warn what they print.
assert.ok(
  await ansibleEnv
    .getByRole("checkbox", {
      name: "Automatic Checks on Hosts (Administrators Only)",
    })
    .isDisabled(),
);
await ansibleEnv
  .getByRole("checkbox", { name: "Show Diffs in the Output" })
  .check();
assert.ok(
  await ansibleEnv
    .getByText("Diffs can print the contents of files")
    .isVisible(),
);
assert.equal(await ansibleEnv.getByLabel("State", { exact: true }).count(), 0);
assert.equal(
  await ansibleEnv.getByRole("checkbox", { name: "web-1" }).isChecked(),
  true,
);
assert.ok(await ansibleEnv.getByText("Runs as pat").isVisible());
await fits(390);
await fits(320);
await shot("iac-ansible-environment", true);
if (await ansibleEnv.isVisible())
  await ansibleEnv.getByRole("button", { name: "Cancel" }).click();
await page.getByRole("button", { name: "Add Variable" }).click();
const ansibleVar = page.getByRole("dialog", { name: "Add Variable" });
await ansibleVar.waitFor();
const kinds = await ansibleVar
  .getByLabel("Kind")
  .locator("option")
  .allTextContents();
assert.deepEqual(kinds, [
  "Ansible Variable",
  "Vault Password",
  "Environment Variable",
]);
await ansibleVar.getByRole("button", { name: "Cancel" }).click();
await page.getByRole("button", { name: "Start Check in production" }).click();
const checkDialog = page.getByRole("dialog", {
  name: "Start Check in production",
});
await checkDialog.waitFor();
// IC3 review: without a Check Login the check connects to no host; a
// Check On Hosts is asked for, through Approvals.
assert.ok(
  await checkDialog
    .getByText("Without a Check Login this check connects to no host")
    .isVisible(),
);
assert.ok(
  await checkDialog
    .getByRole("checkbox", { name: "Check on Hosts As deploy, After Approval" })
    .isVisible(),
);
await checkDialog.getByRole("textbox", { name: "Hosts" }).fill("tag_web, db-1");
await checkDialog.getByRole("textbox", { name: "Tags" }).fill("nginx");
await fits(390);
await fits(320);
await shot("iac-ansible-check", true);
if (!(await checkDialog.isVisible())) {
  await page.getByRole("button", { name: "Start Check in production" }).click();
  await checkDialog
    .getByRole("textbox", { name: "Hosts" })
    .fill("tag_web, db-1");
  await checkDialog.getByRole("textbox", { name: "Tags" }).fill("nginx");
}
await checkDialog.getByRole("button", { name: "Start Check" }).click();
await page.waitForURL(/run=run7/);
const started = JSON.parse(
  calls.find((c) => c.path === "/iac/environments/env2/plan").body,
);
assert.equal(started.limit, "tag_web, db-1");
assert.equal(started.tags, "nginx");
await open("#IaC%20runs?run=run6", "ops");
await page.getByRole("heading", { name: "Hosts", exact: true }).waitFor();
assert.ok(await page.getByText("tag_web,db-1").isVisible());
assert.ok(await page.getByText("3 changes expected").isVisible());
assert.ok(
  await page.getByText("Changes Expected", { exact: true }).isVisible(),
);
assert.ok(
  await page
    .getByText("Checked on Hosts, Approved", { exact: true })
    .isVisible(),
);
assert.ok(await page.getByRole("cell", { name: "web_2" }).isVisible());
assert.ok(
  await page
    .getByRole("heading", { name: "Failures and Changes by Task" })
    .isVisible(),
);
assert.ok(
  await page.getByRole("button", { name: "Ask to Run Playbook" }).isVisible(),
);
await fits(390);
await fits(320);
await shot("iac-ansible-run");

// A plan's cost estimate and policy results.
await open("#IaC%20runs?run=run1", "network");
await page.getByRole("heading", { name: "Policies" }).waitFor();
assert.ok(
  await page.getByRole("heading", { name: "Cost Estimate" }).isVisible(),
);
assert.ok(await page.getByText("+42.50 USD").isVisible());
assert.ok(await page.getByText("Waived", { exact: true }).isVisible());
assert.ok(
  await page.getByText("fake_database.main has no owner tag").isVisible(),
);
assert.ok(await page.getByText(/Failing policies block the apply/).isVisible());
await fits(390);
await fits(320);
await shot("iac-run-policies");

// Drift: reports to accept or reconcile.
await open("#IaC%20drift", "IaC Drift");
assert.ok(
  await page
    .getByRole("region", { name: "Drift reports" })
    .getByText("Drifted", { exact: true })
    .isVisible(),
);
assert.ok(
  await page.getByText(/Hotfix kept until the next release/).isVisible(),
);
await page.getByText("2 changes").click();
assert.ok(await page.getByText("replace fake_network.edge").isVisible());
await fits(390);
await fits(320);
await shot("iac-drift");

await page
  .getByRole("button", { name: "Accept the drift of network · staging" })
  .click();
const acceptForm = page.getByRole("dialog", { name: "Accept Drift" });
await acceptForm.waitFor();
await acceptForm.getByLabel(/Why It Is Accepted/).fill("Known change");
await fits(320);
await shot("iac-drift-accept", true);
if (!(await acceptForm.isVisible())) {
  await page
    .getByRole("button", { name: "Accept the drift of network · staging" })
    .click();
  await acceptForm.getByLabel(/Why It Is Accepted/).fill("Known change");
}
await acceptForm.getByRole("button", { name: "Accept Drift" }).click();
await acceptForm.waitFor({ state: "hidden" });
const accepted = JSON.parse(
  calls.find((c) => c.path === "/iac/drift/d1/accept").body,
);
assert.equal(accepted.note, "Known change");
assert.equal(accepted.days, 14);
assert.ok(accepted.updatedAt, "accept sends the report as read");
await page.getByRole("button", { name: "Reconcile network · staging" }).click();
await page.waitForURL(/run=run2/);

// An autoscale plan that does not go the way its pool asked is flagged
// and needs the environment, searchable, by environment.
await open("#IaC%20resources", "IaC Resources");
const resources = page.getByRole("region", { name: "IaC resources" });
assert.ok(
  await resources.getByText("module.web.hcloud_server.web[0]").isVisible(),
);
assert.ok(await resources.getByText("Hetzner Cloud Server").isVisible());
await page.getByRole("searchbox", { name: "Search" }).fill("db-1");
assert.equal(await resources.getByText("fake_database.main").count(), 1);
assert.equal(await resources.getByText("4711").count(), 0);
await page.getByRole("searchbox", { name: "Search" }).fill("");
await page.getByRole("combobox", { name: "Environment" }).selectOption("env1");
await resources.getByText("fake_database.main").waitFor({ state: "detached" });
assert.ok(await resources.getByText("4711").isVisible());
await fits(390);
await fits(320);
await shot("iac-resources");

// Cloud: servers an IaC environment manages, and a pool through IaC.
await open("#Cloud?tab=servers", "Cloud");
const cloudServers = page.getByRole("region", { name: "Cloud servers" });
await cloudServers.getByText("web-1").waitFor();
assert.ok(await cloudServers.getByText("Managed by IaC").isVisible());
assert.ok(await cloudServers.getByText("network / staging").isVisible());
await page.getByRole("button", { name: "Filters", exact: true }).click();
await page
  .getByRole("combobox", { name: "Infrastructure as Code" })
  .selectOption("unmanaged");
await cloudServers.getByText("old-db").waitFor();
assert.equal(await cloudServers.getByText("web-1").count(), 0);
await fits(390);
await fits(320);
await shot("cloud-iac-servers");
await page.getByRole("tab", { name: "Pools" }).click();
await page.getByText("Through IaC: network / staging (server_count)").waitFor();
assert.ok(await page.getByText(/Plan Waiting in IaC/).isVisible());
await page.getByRole("button", { name: "Add Pool" }).first().click();
const poolForm = page.getByRole("dialog", { name: "Add Pool" });
await poolForm.waitFor();
await poolForm.getByRole("textbox", { name: "Name" }).fill("web");
await poolForm
  .getByRole("combobox", { name: "Scales Through" })
  .selectOption("iac");
await poolForm
  .getByRole("combobox", { name: "IaC Environment" })
  .selectOption("env1");
await poolForm
  .getByRole("textbox", { name: "Count Variable" })
  .fill("server_count");
await fits(320);
await shot("cloud-iac-pool-form", true);
if (!(await poolForm.isVisible())) {
  await page.getByRole("button", { name: "Add Pool" }).first().click();
  await poolForm.getByRole("textbox", { name: "Name" }).fill("web");
  await poolForm
    .getByRole("combobox", { name: "Scales Through" })
    .selectOption("iac");
  await poolForm
    .getByRole("combobox", { name: "IaC Environment" })
    .selectOption("env1");
  await poolForm
    .getByRole("textbox", { name: "Count Variable" })
    .fill("server_count");
}
await poolForm
  .getByRole("button", { name: /Add Pool|Save/ })
  .last()
  .click();
await poolForm.waitFor({ state: "hidden" });
const savedPool = JSON.parse(
  calls.find((c) => c.method === "POST" && c.path === "/cloud/pools").body,
);
assert.equal(savedPool.backend, "iac");
assert.equal(savedPool.iacEnvironmentId, "env1");
assert.equal(savedPool.iacVariable, "server_count");

// Policies: the list, waivers, and a draft tried on a plan.
await open("#IaC%20policies", "IaC Policies");
assert.ok(await page.getByText("Blocks Applies").isVisible());
assert.ok(await page.getByText("Every Environment").isVisible());
assert.ok(
  await page
    .getByRole("cell", { name: "Planned edge move By pat" })
    .isVisible(),
);
await fits(390);
await fits(320);
await shot("iac-policies");
await page.getByRole("button", { name: "Add Policy" }).first().click();
const policyForm = page.getByRole("dialog", { name: "Add Policy" });
await policyForm.waitFor();
await policyForm.getByLabel("Name").fill("No destroys");
await policyForm.getByRole("button", { name: "Try Policy" }).click();
await policyForm
  .getByText("fake_network.edge is destroyed in production")
  .waitFor();
await fits(320);
await shot("iac-policy-form", true);
if (!(await policyForm.isVisible())) {
  await page.getByRole("button", { name: "Add Policy" }).first().click();
  await policyForm.getByLabel("Name").fill("No destroys");
}
await policyForm.getByRole("checkbox", { name: /staging/ }).check();
await policyForm.getByRole("checkbox", { name: /production/ }).check();
await policyForm.getByRole("button", { name: "Add Policy" }).click();
await policyForm.waitFor({ state: "hidden" });
const saved = JSON.parse(
  calls.find((c) => c.method === "POST" && c.path === "/iac/policies").body,
);
assert.deepEqual(saved.environments, ["env1", "env2"]);
assert.equal(saved.enforcement, "deny");
await page.getByRole("button", { name: "Add Waiver" }).click();
const waiverForm = page.getByRole("dialog", { name: "Add Waiver" });
await waiverForm.waitFor();
await waiverForm
  .getByRole("textbox", { name: "Reason" })
  .fill("Planned edge move");
await waiverForm.getByRole("button", { name: "Add Waiver" }).click();
await waiverForm.waitFor({ state: "hidden" });
const waived = JSON.parse(
  calls.find((c) => c.method === "POST" && c.path === "/iac/waivers").body,
);
assert.equal(waived.policyId, "pol1");
assert.equal(waived.environmentId, "env1");

// Runners: images with their licence, and the limits.
await open("#IaC%20runners", "IaC Runners");
assert.ok(await page.locator(".iac-table").getByText("MPL-2.0").isVisible());
assert.ok(await page.locator(".iac-table").getByText("GPL-3.0").isVisible());
assert.ok(await page.getByRole("button", { name: "Save Limits" }).isVisible());
assert.ok(
  await page
    .locator(".iac-table")
    .getByText("Approved", { exact: true })
    .first()
    .isVisible(),
);
assert.ok(await page.getByLabel("Git Fetch Time Limit (Minutes)").isVisible());
assert.ok(
  await page.getByRole("cell", { name: "iac-egress", exact: true }).isVisible(),
);
await page.getByRole("button", { name: "Allow Network" }).click();
const networkForm = page.getByRole("dialog", { name: "Allow Network" });
await networkForm.waitFor();
assert.ok(await networkForm.getByLabel("Also for Untrusted Plans").isVisible());
await networkForm.getByRole("button", { name: "Cancel" }).click();
await page.getByRole("button", { name: "Add Image" }).first().click();
const imageForm = page.getByRole("dialog", { name: "Add Runner Image" });
await imageForm.waitFor();
assert.ok(
  await imageForm.getByRole("button", { name: "Look Up Digest" }).isVisible(),
);
await imageForm.getByRole("combobox", { name: "Tool" }).selectOption("ansible");
assert.ok(await imageForm.getByText("ansible-playbook on its").isVisible());
await imageForm.getByRole("button", { name: "Cancel" }).click();
await fits(320);
await shot("iac-runners");

assert.deepEqual(errors, []);
await browser.close();
console.log("iac: ok");
