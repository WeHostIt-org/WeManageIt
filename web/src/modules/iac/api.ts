import { api } from "../../lib/api";

/** Infrastructure as code (internal/modules/iac, docs/IAC.md). */
export type Summary = {
  add: number;
  change: number;
  destroy: number;
  import: number;
  /** deferred counts changes with values decided only at apply. */
  deferred?: number;
};

export type RunState =
  | "queued"
  | "running"
  | "planned"
  | "no_changes"
  | "failed"
  | "cancelled"
  | "waiting"
  | "rejected"
  | "applied"
  | "outcome_unknown";

export type Run = {
  id: string;
  /** A plan, or an apply of planRunId. */
  kind: "plan" | "apply";
  planRunId?: string;
  projectId: string;
  project: string;
  environmentId: string;
  environment: string;
  jobId: string;
  trigger:
    | "manual"
    | "push"
    | "merge_request"
    | "merge"
    | "schedule"
    | "flow"
    | "autoscale";
  /** Terraform variables set for this run only, such as a Cloud pool's
   * server count. */
  overrides?: Record<string, string>;
  /** Set when an autoscale plan's changes do not go the way its pool asked. */
  autoscaleWarning?: string;
  commit: string;
  mergeRequest: string;
  untrusted: boolean;
  credentialsGiven: boolean;
  state: RunState;
  summary: Summary;
  error: string;
  startedBy: string;
  /** Who approved the merge request's commit, and the untrusted run
   * they reviewed. */
  approvedBy?: string;
  approvedFrom?: string;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  planFile: boolean;
  planExpires?: string;
  /** The built-in state serial a plan was made from (-1: kept elsewhere). */
  stateSerial: number;
  approvalsNeeded?: number;
  approvers?: string[] | null;
  approvalId?: string;
  /** The runner image's tool: tofu, terraform or ansible. */
  tool: string;
  /** An Ansible run's host limit and tags, comma-separated. */
  limit?: string;
  tags?: string;
  /** How an Ansible check reached its hosts: none (syntax and inventory
   * only), check_login or login (an approved Check On Hosts). */
  hostAccess?: "" | "none" | "check_login" | "login";
  /** The plan's estimated monthly cost, when its environment asks for one. */
  cost?: CostEstimate;
};

/** An Infracost-compatible estimate: decimal amounts as strings. */
export type CostEstimate = {
  currency: string;
  monthly: string;
  past: string;
  diff: string;
  resources: { name: string; monthly: string }[];
  unsupported: number;
};

/** An administrator's Rego policy (package wmi, deny and warn rules). */
export type Policy = {
  id: string;
  name: string;
  description: string;
  rego: string;
  /** deny blocks an apply when it fails; warn only reports. */
  enforcement: "deny" | "warn";
  /** IDs of the environments it applies to; empty: every environment. */
  environments: string[];
  /** project · environment names of the ones you may see. */
  environmentNames: string[];
  enabled: boolean;
  updatedBy: string;
  updatedAt: string;
  version: number;
};
export type PolicyInput = Pick<
  Policy,
  "name" | "description" | "rego" | "enforcement" | "environments" | "enabled"
> & { version?: number };

/** One policy's verdict on a plan. Repository policies come from the
 * project's policy folder and are never waived. */
export type PolicyResult = {
  policyId?: string;
  name: string;
  source: "admin" | "repository" | "scanner";
  outcome: "pass" | "fail" | "warn" | "error" | "waived";
  enforced: boolean;
  messages: string[];
  waiverId?: string;
  waivedUntil?: string;
};

export type Waiver = {
  id: string;
  policyId: string;
  policy: string;
  environmentId: string;
  environment: string;
  project: string;
  reason: string;
  expiresAt: string;
  createdBy: string;
  createdAt: string;
  revokedAt?: string;
};

/** What a scheduled plan found to differ from the configuration. */
export type DriftReport = {
  id: string;
  projectId: string;
  project: string;
  environmentId: string;
  environment: string;
  runId: string;
  state: "open" | "accepted" | "resolved";
  changes: number;
  resources: string[];
  note: string;
  acceptedBy: string;
  acceptedUntil?: string;
  reconcileRunId?: string;
  createdAt: string;
  updatedAt: string;
  resolvedAt?: string;
};

/** One host's task counts in an Ansible run. */
export type HostResult = {
  host: string;
  ok: number;
  changed: number;
  failed: number;
  skipped: number;
  unreachable: number;
  ignored: number;
};

/** One task's result with one status and message, across hosts. */
export type TaskGroup = {
  task: string;
  status: "failed" | "unreachable" | "changed";
  message: string;
  hosts: string[];
  more: number;
};

export type ResourceChange = {
  address: string;
  module?: string;
  type: string;
  name: string;
  provider: string;
  actions: string[];
  action: string;
  importing?: boolean;
  reason?: string;
  operations?: string[];
  options?: string[];
  unknown?: boolean;
  before: unknown;
  after: unknown;
};

export type OutputChange = {
  name: string;
  action: string;
  sensitive: boolean;
  after: unknown;
};

export type RunDetail = Run & {
  output: string;
  changes: ResourceChange[] | null;
  outputs: OutputChange[] | null;
  truncated: boolean;
  applies: Run[] | null;
  hosts?: HostResult[] | null;
  tasks?: TaskGroup[] | null;
};

export type Environment = {
  id: string;
  projectId: string;
  name: string;
  runnerKind: "server" | "builder";
  runnerId: string;
  runnerName: string;
  network: string;
  proxyUrl: string;
  cpus: number;
  memoryMb: number;
  diskMb: number;
  pids: number;
  timeoutMinutes: number;
  diskQuota: boolean;
  backend: "repository" | "builtin" | "none";
  workspaceName: string;
  credentialId: string;
  /** How many people approve an apply; safe lets the asker approve alone
   * (one approval only); applyOnMerge asks for an apply after a branch plan. */
  approvals: number;
  approverGroups: string[] | null;
  safe: boolean;
  applyOnMerge: boolean;
  /** Ansible: Servers by tag and by ID, and the login SSH certificates
   * are made for. */
  serverTags: string[] | null;
  servers: string[] | null;
  sshLogin: string;
  /** Ansible: the login checks connect as (meant to be unprivileged; empty:
   * checks connect to no host), whether webhooks, schedules and Flows may
   * check on the hosts as it (an administrator's choice), and whether runs
   * show diffs, which can print file contents into the output. */
  checkLogin: string;
  autoHostChecks: boolean;
  showDiff: boolean;
  /** Runs an Infracost-compatible cost estimate after each plan. */
  costEstimate: boolean;
  /** Scan images (tflint, Checkov, Trivy) each plan runs, one per scanner. */
  scanImages: string[];
  /** The lowest severity whose findings fail a plan, or empty to warn only. */
  scanFailAt: "" | "low" | "medium" | "high" | "critical";
  /** Plans or checks every so many hours (0: off), as scheduleOwner. */
  scheduleHours: number;
  scheduleOwner?: string;
  scheduleNext?: string;
  scheduleNote?: string;
  version: number;
};
export type EnvironmentInput = Omit<
  Environment,
  | "id"
  | "projectId"
  | "runnerName"
  | "scheduleOwner"
  | "scheduleNext"
  | "scheduleNote"
>;

export type Variable = {
  id: string;
  projectId: string;
  environmentId: string;
  name: string;
  kind: "terraform" | "env" | "ansible" | "vault";
  source: "value" | "reference";
  sensitive: boolean;
  value: string;
  hasValue: boolean;
  reference: string;
};
export type VariableInput = Omit<Variable, "id" | "projectId" | "hasValue">;

export type Project = {
  id: string;
  name: string;
  description: string;
  repositoryId: string;
  repository: string;
  branch: string;
  path: string;
  imageId: string;
  image: string;
  tool: string;
  /** An Ansible project's playbook, in its folder. */
  playbook: string;
  workspaceId: string;
  access: string[] | null;
  webhook: boolean;
  webhookOwner?: string;
  pushPlans: boolean;
  mergeRequestPlans: boolean;
  forkPlans: boolean;
  requestComments: boolean;
  version: number;
  createdAt: string;
  updatedAt: string;
  environments: Environment[] | null;
  variables: Variable[] | null;
  lastRun?: Run;
};
export type ProjectInput = {
  name: string;
  description: string;
  repositoryId: string;
  branch: string;
  path: string;
  playbook: string;
  imageId: string;
  workspaceId: string;
  access: string[];
  pushPlans: boolean;
  mergeRequestPlans: boolean;
  forkPlans: boolean;
  requestComments: boolean;
  version: number;
};

export type RunnerImage = {
  id: string;
  name: string;
  tool:
    | "tofu"
    | "terraform"
    | "ansible"
    | "pulumi"
    | "tflint"
    | "checkov"
    | "trivy";
  version: string;
  image: string;
  licence: string;
  projects: number;
  /** Approved at its current digest for runs with Credentials or secrets. */
  approved: boolean;
  approvedBy?: string;
  updatedAt: string;
};
export type RunnerImageInput = Pick<
  RunnerImage,
  "name" | "tool" | "version" | "image"
>;

export type Settings = {
  planFileHours: number;
  maxSourceMb: number;
  maxFileMb: number;
  maxFiles: number;
  fetchMinutes: number;
};

export type ChangedFile = { path: string; status: string; shown: boolean };

/** What a merge request plan's commit changes against the branch. */
export type Review = {
  runId: string;
  mergeRequest: string;
  branch: string;
  base: string;
  commit: string;
  files: ChangedFile[] | null;
  diff: string;
  truncated: boolean;
  approvable: boolean;
  reason?: string;
};

export type Network = {
  id: string;
  environmentId: string;
  server: string;
  name: string;
  untrusted: boolean;
  createdBy: string;
  createdAt: string;
};

export type StateVersion = {
  id: string;
  serial: number;
  lineage: string;
  bytes: number;
  source: "apply" | "upload" | "client" | "rollback" | "interrupted";
  runId?: string;
  createdBy: string;
  createdAt: string;
};

export type StateToken = {
  id: string;
  name: string;
  createdBy: string;
  createdAt: string;
  lastUsed?: string;
  /** When it stops working unless renewed. */
  expiresAt: string;
};

/** An environment's built-in state: versions (newest first), lock, tokens. */
export type StateOverview = {
  backend: string;
  versions: StateVersion[] | null;
  lock?: { holder: string; info?: string; createdAt: string };
  tokens: StateToken[] | null;
  path: string;
};

export type Outputs = {
  runId?: string;
  appliedAt?: string;
  values: { name: string; sensitive: boolean; value?: unknown }[] | null;
};

export type Overview = {
  projects: number;
  environments: number;
  running: number;
  failed24h: number;
  changes: number;
  images: number;
  recent: Run[] | null;
};

const id = encodeURIComponent;

/** A resource an environment's newest built-in state manages. Only its
 * address, type, provider, the provider's ID and addresses are read. */
export type Resource = {
  id: number;
  projectId: string;
  project: string;
  environmentId: string;
  environment: string;
  address: string;
  type: string;
  provider: string;
  externalId: string;
  /** The Cloud provider (hetzner, digitalocean) when it is a cloud server. */
  cloud?: string;
  addresses: string[];
  updatedAt: string;
};

/** A project's README, as the newest trusted plan read it. */
export type Readme = {
  projectId: string;
  project: string;
  text: string;
  commit: string;
  cut: boolean;
  readAt: string | null;
};
export const loadReadme = (project: string) =>
  api<Readme>("/iac/projects/" + id(project) + "/readme");

export const loadOverview = () => api<Overview>("/iac/overview");
export const loadResources = (environment = "", project = "") => {
  const q = new URLSearchParams();
  if (environment) q.set("environment", environment);
  if (project) q.set("project", project);
  const s = q.toString();
  return api<Resource[]>("/iac/resources" + (s ? "?" + s : ""));
};

/** Resources whose address, type, provider ID or address has all the
 * words of q. */
export function filterResources(list: Resource[], q: string): Resource[] {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return list;
  return list.filter((r) => {
    const text = [r.address, r.type, r.provider, r.externalId, ...r.addresses]
      .join(" ")
      .toLowerCase();
    return words.every((w) => text.includes(w));
  });
}

/** A run's overrides as name = value, for the run page. */
export const overridesText = (r: Pick<Run, "overrides">) =>
  Object.entries(r.overrides ?? {})
    .map(([k, v]) => k + " = " + v)
    .join(", ");
export const loadProjects = () => api<Project[]>("/iac/projects");
export const loadProject = (project: string) =>
  api<Project>("/iac/projects/" + id(project));
export const createProject = (input: ProjectInput) =>
  api<Project>("/iac/projects", "POST", input);
export const updateProject = (project: string, input: ProjectInput) =>
  api<Project>("/iac/projects/" + id(project), "PUT", input);
export const removeProject = (project: string) =>
  api("/iac/projects/" + id(project), "DELETE");
export const setWebhook = (project: string, off = false) =>
  api<{ secret: string; path: string }>(
    "/iac/projects/" + id(project) + "/webhook",
    "POST",
    { off },
  );

export const createEnvironment = (project: string, input: EnvironmentInput) =>
  api<Environment>(
    "/iac/projects/" + id(project) + "/environments",
    "POST",
    input,
  );
export const updateEnvironment = (env: string, input: EnvironmentInput) =>
  api<Environment>("/iac/environments/" + id(env), "PUT", input);
export const removeEnvironment = (env: string) =>
  api("/iac/environments/" + id(env), "DELETE");

export const createVariable = (project: string, input: VariableInput) =>
  api<{ id: string }>(
    "/iac/projects/" + id(project) + "/variables",
    "POST",
    input,
  );
export const updateVariable = (variable: string, input: VariableInput) =>
  api("/iac/variables/" + id(variable), "PUT", input);
export const removeVariable = (variable: string) =>
  api("/iac/variables/" + id(variable), "DELETE");

/** Starts a plan, or for Ansible a check, optionally on some hosts and
 * tags only. */
export const startPlan = (env: string, commit = "", limit = "", tags = "") =>
  api<Run>("/iac/environments/" + id(env) + "/plan", "POST", {
    commit,
    limit,
    tags,
  });
/** Asks for a Check On Hosts: an Ansible check with the environment's
 * login, which waits for Approvals as a playbook run does. */
export const startCheckOnHosts = (env: string, limit = "", tags = "") =>
  api<Run>("/iac/environments/" + id(env) + "/check-on-hosts", "POST", {
    limit,
    tags,
  });
export const loadRuns = (project = "", limit = 50) =>
  api<Run[]>(
    "/iac/runs?limit=" + limit + (project ? "&projectId=" + id(project) : ""),
  );
export const loadRun = (run: string) => api<RunDetail>("/iac/runs/" + id(run));
export const cancelRun = (run: string) =>
  api("/iac/runs/" + id(run) + "/cancel", "POST");
export const reviewRun = (run: string) =>
  api<Review>("/iac/runs/" + id(run) + "/review");
/** Approving needs a recent sign-in: the client asks for one. */
export const approveRun = (run: string, commit: string) =>
  api<Run>("/iac/runs/" + id(run) + "/approve", "POST", { commit });
export const confirmWebhook = (project: string) =>
  api("/iac/projects/" + id(project) + "/webhook/confirm", "POST");
/** Asking for an apply needs a recent sign-in; a plan that destroys needs
 * the environment's name as confirm. */
export const requestApply = (run: string, confirm = "") =>
  api<Run>("/iac/runs/" + id(run) + "/apply", "POST", { confirm });
export const loadState = (env: string) =>
  api<StateOverview>("/iac/environments/" + id(env) + "/state");
export const uploadState = (env: string, state: unknown, replace = false) =>
  api<{ serial: number }>("/iac/environments/" + id(env) + "/state", "POST", {
    state,
    replace,
  });
export const rollbackState = (env: string, version: string) =>
  api<{ serial: number }>(
    "/iac/environments/" +
      id(env) +
      "/state/versions/" +
      id(version) +
      "/rollback",
    "POST",
  );
export const unlockState = (env: string) =>
  api("/iac/environments/" + id(env) + "/state/unlock", "POST");
export const createStateToken = (env: string, name: string, days: number) =>
  api<{ id: string; token: string; path: string; expiresAt: string }>(
    "/iac/environments/" + id(env) + "/state-tokens",
    "POST",
    { name, days },
  );
/** Renews a state token for days from now. */
export const renewStateToken = (token: string, days: number) =>
  api<{ ok: boolean; expiresAt: string }>(
    "/iac/state-tokens/" + id(token) + "/renew",
    "POST",
    { days },
  );
export const removeStateToken = (token: string) =>
  api("/iac/state-tokens/" + id(token), "DELETE");
export const loadOutputs = (env: string) =>
  api<Outputs>("/iac/environments/" + id(env) + "/outputs");
/** A state version's download link (an attachment; audited). */
export const stateUrl = (env: string, version = "") =>
  "/api/iac/environments/" +
  id(env) +
  "/state/download" +
  (version ? "?version=" + id(version) : "");
/** The plan file's download link (an attachment; audited). */
export const planFileUrl = (run: string) =>
  "/api/iac/runs/" + id(run) + "/plan-file";

export const loadImages = () => api<RunnerImage[]>("/iac/runner-images");
export const createImage = (input: RunnerImageInput) =>
  api<{ id: string }>("/iac/runner-images", "POST", input);
export const updateImage = (image: string, input: RunnerImageInput) =>
  api("/iac/runner-images/" + id(image), "PUT", input);
export const removeImage = (image: string) =>
  api("/iac/runner-images/" + id(image), "DELETE");
export const approveImage = (image: string) =>
  api("/iac/runner-images/" + id(image) + "/approve", "POST");
export const loadNetworks = () => api<Network[]>("/iac/networks");
export const allowNetwork = (
  environmentId: string,
  name: string,
  untrusted: boolean,
) =>
  api<{ id: string }>("/iac/networks", "POST", {
    environmentId,
    name,
    untrusted,
  });
export const removeNetwork = (network: string) =>
  api("/iac/networks/" + id(network), "DELETE");
export const lookUpDigest = (image: string, environmentId: string) =>
  api<{ image: string; digest: string }>("/iac/runner-images/digest", "POST", {
    image,
    environmentId,
  });

export const loadSettings = () => api<Settings>("/iac/settings");
export const saveSettings = (s: Settings) =>
  api<Settings>("/iac/settings", "PUT", s);

export const loadPolicies = () => api<Policy[]>("/iac/policies");
export const savePolicy = (input: PolicyInput, policy = "") =>
  policy
    ? api<Policy>("/iac/policies/" + id(policy), "PUT", input)
    : api<Policy>("/iac/policies", "POST", input);
export const removePolicy = (policy: string) =>
  api<{ ok: boolean }>("/iac/policies/" + id(policy), "DELETE");
export const testPolicy = (rego: string, runId: string) =>
  api<{ deny: string[]; warn: string[] }>("/iac/policies/test", "POST", {
    rego,
    runId,
  });
export const loadRunPolicies = (run: string) =>
  api<PolicyResult[]>("/iac/runs/" + id(run) + "/policies");
export const loadWaivers = () => api<Waiver[]>("/iac/waivers");
export const createWaiver = (input: {
  policyId: string;
  environmentId: string;
  reason: string;
  expiresAt: string;
}) => api<{ id: string }>("/iac/waivers", "POST", input);
export const revokeWaiver = (waiver: string) =>
  api<{ ok: boolean }>("/iac/waivers/" + id(waiver) + "/revoke", "POST");
export const loadDrift = (state = "current") =>
  api<DriftReport[]>("/iac/drift?state=" + encodeURIComponent(state));
export const acceptDrift = (
  drift: string,
  note: string,
  days: number,
  updatedAt?: string,
) =>
  api<DriftReport>("/iac/drift/" + id(drift) + "/accept", "POST", {
    note,
    days,
    updatedAt,
  });
export const reconcileDrift = (drift: string) =>
  api<Run>("/iac/drift/" + id(drift) + "/reconcile", "POST");

/** The words a policy verdict is shown with, and its badge tone. */
export function policyLabel(r: PolicyResult): [string, string] {
  switch (r.outcome) {
    case "pass":
      return ["Passed", "good"];
    case "warn":
      return ["Warning", "warn"];
    case "waived":
      return ["Waived", "neutral"];
    case "error":
      return ["Could Not Run", "bad"];
    default:
      return [r.enforced ? "Failed" : "Failed (Advisory)", "bad"];
  }
}

/** Whether a plan's policies block its apply now. */
export const policiesBlock = (list: PolicyResult[]) =>
  list.some(
    (r) => r.enforced && (r.outcome === "fail" || r.outcome === "error"),
  );

/** A cost change with its sign, such as +42.50 USD. */
export function costChange(c: CostEstimate): string {
  const n = Number(c.diff);
  return (n > 0 ? "+" : "") + c.diff + " " + c.currency;
}

/** The words a run's state is shown with, and its badge tone. An Ansible
 * check expects changes; it plans none. */
export function stateLabel(state: RunState, tool = ""): [string, string] {
  switch (state) {
    case "queued":
      return ["Queued", "neutral"];
    case "running":
      return ["Running", "info"];
    case "planned":
      return [
        tool === "ansible" ? "Changes Expected" : "Changes Planned",
        "warn",
      ];
    case "no_changes":
      return ["No Changes", "good"];
    case "failed":
      return ["Failed", "bad"];
    case "cancelled":
      return ["Cancelled", "neutral"];
    case "waiting":
      return ["Waiting for Approval", "info"];
    case "rejected":
      return ["Rejected", "bad"];
    case "applied":
      return ["Applied", "good"];
    case "outcome_unknown":
      return ["Outcome Unknown", "bad"];
  }
}

/** Where an apply's Approvals stand: "1 of 2 approvals". */
export function approvalText(r: Run): string {
  const need = r.approvalsNeeded ?? 1;
  const have = r.approvers?.length ?? 0;
  return have + " of " + need + (need === 1 ? " approval" : " approvals");
}

/** Whether a plan can be asked to apply: trusted, with changes and a kept
 * plan file. */
export const applicable = (r: Run) =>
  r.kind !== "apply" && r.state === "planned" && !r.untrusted && r.planFile;

/** A plan's counts in words: "2 to add, 1 to change, 0 to destroy". */
export function summaryText(s: Summary): string {
  const parts = [
    s.add + " to add",
    s.change + " to change",
    s.destroy + " to destroy",
  ];
  if (s.import > 0) parts.push(s.import + " to import");
  return parts.join(", ");
}

/** Whether a run, project or image runs an Ansible playbook: its plans
 * are checks, and its applies run the playbook. */
export const playbook = (x: { tool: string }) => x.tool === "ansible";

/** A run's counts in words: a plan's resources, or a check's changes. */
export function runSummary(r: Pick<Run, "tool" | "summary">): string {
  if (!playbook(r)) return summaryText(r.summary);
  return r.summary.change === 1
    ? "1 change expected"
    : r.summary.change + " changes expected";
}

/** A list typed with commas or one per line. */
export const splitList = (s: string) =>
  s
    .split(/[\n,]/)
    .map((l) => l.trim())
    .filter(Boolean);

/** What started a run, in words. */
export function triggerLabel(r: Run): string {
  switch (r.trigger) {
    case "push":
      return "Push";
    case "merge_request":
      return "Merge Request " + r.mergeRequest;
    case "merge":
      return "Apply on Merge";
    case "schedule":
      return "Schedule";
    case "flow":
      return "Flow, as " + (r.startedBy || "someone");
    case "autoscale":
      return "Cloud Pool, as " + (r.startedBy || "someone");
    default:
      return "Started by " + (r.startedBy || "someone");
  }
}

/** How an Ansible check reached its hosts, in words. */
export function hostAccessLabel(r: Run): string {
  switch (r.hostAccess) {
    case "none":
      return "Not Checked on Hosts";
    case "check_login":
      return "Checked as the Check Login";
    case "login":
      return "Checked on Hosts, Approved";
    default:
      return "";
  }
}

export const finished = (r: Run) =>
  r.state !== "queued" && r.state !== "running" && r.state !== "waiting";

/** A value of a plan's change as text, for the diff view. */
export function showValue(v: unknown): string {
  if (v === null || v === undefined) return "";
  if (typeof v === "string") return v;
  return JSON.stringify(v, null, 2);
}

/** Lines of "NAME=value" pasted into a Credential: the names, checked as
 * Core checks them, so a form can say which are refused before saving. */
export function refusedNames(text: string): string[] {
  const reserved =
    /^(TF_|WMI_|LD_|DYLD_|GIT_|TOFU_|OPENTOFU_)|^(PATH|HOME|SHELL|ENV|BASH_ENV|IFS|PS4|CDPATH|HTTP_PROXY|HTTPS_PROXY|NO_PROXY|ALL_PROXY|SSL_CERT_FILE|SSL_CERT_DIR|CHECKPOINT_DISABLE|TMPDIR|USER|PWD|HOSTNAME)$/i;
  return text
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith("#"))
    .map((l) => l.split("=")[0])
    .filter((n) => reserved.test(n) || !/^[A-Za-z_][A-Za-z0-9_]*$/.test(n));
}

/** The run a link names: #IaC%20runs?run=<id>. */
export function linkedRun(hash: string): string {
  const q = hash.indexOf("?");
  return q < 0 ? "" : (new URLSearchParams(hash.slice(q + 1)).get("run") ?? "");
}
