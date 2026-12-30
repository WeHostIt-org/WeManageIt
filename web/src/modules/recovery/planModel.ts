// Recovery plans (docs/RECOVERY.md#recovery-plans): the API's shapes and
// the pure helpers the plan builder uses. Every move a drag makes is also a
// function here, so the buttons and the keyboard do the same.
import type { Tone } from "../../components/workspace";

export type StepType =
  | "manual"
  | "action"
  | "procedure"
  | "flow"
  | "runbook"
  | "restore"
  | "check"
  | "wait"
  | "approval"
  | "notify"
  | "cutover"
  | "maintenance"
  | "verify";

// Probe is what a verify step verifies (docs/RECOVERY.md#verify-steps): a
// Proxmox guest backup, or a database in a restore test.
export type Probe =
  | "proxmox-backup"
  | "sqlite"
  | "postgres-dump"
  | "mysql-dump"
  | "postgres-data";

export const probeLabels: Record<Probe, string> = {
  "proxmox-backup": "Proxmox Backup Restore",
  sqlite: "SQLite Database",
  "postgres-dump": "PostgreSQL Dump",
  "mysql-dump": "MySQL or MariaDB Dump",
  "postgres-data": "PostgreSQL Data Directory",
};

// probeHelp says what each probe checks, for the step form.
export const probeHelp: Record<Probe, string> = {
  "proxmox-backup":
    "Restores the guest's newest backup to a temporary guest in the cluster's drill storage, checks its configuration and disks, and removes it. The guest is never started.",
  sqlite:
    "Restores the file in a restore test and checks its header and size; with sqlite3 on the Server, every page too.",
  "postgres-dump":
    "Restores the dump in a restore test and checks it is complete; with pg_restore on the Server, its table of contents too.",
  "mysql-dump":
    "Restores the dump (plain or gzip) in a restore test and checks it ends with its completion line.",
  "postgres-data":
    "Restores the data directory in a restore test and checks its version and control file; with pg_controldata on the Server, the cluster state too.",
};

// RecordChange is one DNS record or route a cutover or maintenance step
// names (docs/RECOVERY.md#cutover).
export type RecordChange = {
  zone: string;
  zoneName?: string;
  id: string;
  type: string;
  name: string;
  to?: string;
  ttl?: number;
};

export type Step = {
  id: string;
  type: StepType;
  title: string;
  service?: string;
  target?: string;
  item?: string;
  backup?: string;
  credential?: string;
  arguments?: Record<string, string>;
  instructions?: string;
  minutes?: number;
  timeoutMinutes?: number;
  dependsOn?: string[];
  optional?: boolean;
  owner?: string;
  retries?: number;
  when?: string;
  restoreMode?: "" | "alongside" | "replace";
  destructive?: boolean;
  replaces?: string;
  provider?: string;
  records?: RecordChange[];
  maintenance?: "" | "on" | "off";
  probe?: Probe | "";
  path?: string;
  cluster?: string;
  // The uptime monitor a check step runs once.
  monitor?: string;
  vmid?: number;
};

export type Stage = {
  id: string;
  name: string;
  steps: Step[];
  owner?: string;
  rollback?: boolean;
};
export type Variable = { name: string; value: string; description?: string };
export type Environment = { name: string; values: Record<string, string> };
export type Definition = {
  variables: Variable[];
  environments: Environment[];
  stages: Stage[];
  parallelRuns?: boolean;
  // docs are the plan's documentation: Docs pages (#docs/space/page) or
  // https pages.
  docs?: DocLink[];
};
export type DocLink = { title: string; link: string };

// docLinkValid says a documentation link is a Docs page or an https page.
export function docLinkValid(link: string) {
  return /^(#docs\/[A-Za-z0-9._~-]{1,100}\/[^\s<>]{1,400}|https:\/\/[^\s<>]{1,490})$/.test(
    link.trim(),
  );
}

export type RefView = { name: string; missing?: boolean; usable: boolean };

export type Plan = {
  id: string;
  name: string;
  description: string;
  draft: Definition;
  publishedVersion: number;
  pending: {
    definition: Definition;
    note: string;
    by: string;
    approvalId: string;
  } | null;
  archived: boolean;
  archivedAt: string | null;
  archivedBy: string;
  version: number;
  createdBy: string;
  createdAt: string;
  updatedBy: string;
  updatedAt: string;
  refs: Record<string, RefView>;
  changed: boolean;
  canEdit: boolean;
  canManage: boolean;
  canApprove?: boolean;
};

export type PlanSummary = {
  id: string;
  name: string;
  description: string;
  publishedVersion: number;
  pending: boolean;
  changed: boolean;
  archived: boolean;
  stages: number;
  steps: number;
  version: number;
  updatedBy: string;
  updatedAt: string;
};

export type CatalogEntry = { id: string; name: string; kind?: string };
export type Catalog = {
  services: CatalogEntry[];
  servers: CatalogEntry[];
  policies: CatalogEntry[];
  actions: CatalogEntry[];
  procedures: CatalogEntry[];
  flows: CatalogEntry[];
  runbooks: CatalogEntry[];
  credentials: CatalogEntry[];
  proxmoxClusters?: CatalogEntry[];
  monitors?: CatalogEntry[];
  probes?: Probe[];
  stepTypes: StepType[];
};

export type Issue = {
  level: "error" | "warning";
  stage?: string;
  step?: string;
  message: string;
};
export type Validation = {
  environment: string;
  issues: Issue[];
  errors: number;
  warnings: number;
  steps: number;
};
export type Suggestion = { step: string; after: string; reason: string };
export type Change = {
  kind: "added" | "removed" | "changed" | "moved";
  of: "stage" | "step" | "variable" | "environment";
  id: string;
  name: string;
  fields?: string[];
  values?: { field: string; before: string; after: string }[];
};
export type VersionInfo = {
  version: number;
  changeNote: string;
  publishedBy: string;
  approvedBy: string;
  publishedAt: string;
};

export const stepTypeLabels: Record<StepType, string> = {
  manual: "Manual",
  action: "Action",
  procedure: "Procedure",
  flow: "Flow",
  runbook: "Runbook",
  restore: "Restore",
  check: "Check",
  wait: "Wait",
  approval: "Approval",
  notify: "Notify",
  cutover: "Cutover",
  maintenance: "Maintenance",
  verify: "Verify",
};

// stepFields says which fields each step type takes (the server refuses
// the others).
export const stepFields: Record<StepType, string[]> = {
  manual: ["service", "target", "instructions"],
  action: ["service", "target", "item", "credential", "arguments"],
  procedure: ["service", "target", "item", "credential", "arguments"],
  flow: ["service", "target", "item", "credential", "arguments"],
  runbook: ["service", "target", "item"],
  restore: ["service", "target", "backup", "credential"],
  check: ["service", "target", "monitor"],
  wait: ["minutes"],
  approval: ["service", "target", "instructions"],
  notify: ["service", "target", "instructions"],
  cutover: ["service", "provider", "records"],
  maintenance: ["service", "provider", "records"],
  verify: ["service", "target", "backup", "probe", "path", "cluster", "vmid"],
};

// verifyRestores says a verify step restores a backup (a database probe,
// in a restore test), so it needs a backup policy, a Server and a path.
export function verifyRestores(s: Step) {
  return s.type === "verify" && !!s.probe && s.probe !== "proxmox-backup";
}

// switchesTraffic says a step changes DNS records or routes.
export function switchesTraffic(type: StepType) {
  return type === "cutover" || type === "maintenance";
}

// retryable step types take retries: their failure is known.
export const retryable: StepType[] = [
  "action",
  "procedure",
  "flow",
  "restore",
  "check",
  "notify",
  "verify",
];

// mayBeDestructive step types may be marked destructive; a restore is when
// it replaces the original.
export const mayBeDestructive: StepType[] = [
  "action",
  "procedure",
  "flow",
  "runbook",
  "manual",
];

export function isDestructive(s: Step) {
  if (switchesTraffic(s.type)) return true;
  return s.type === "restore"
    ? s.restoreMode === "replace"
    : !!s.destructive && mayBeDestructive.includes(s.type);
}

// itemKind is the reference kind of a step's item.
export function itemKind(type: StepType) {
  return type === "runbook" ? "runbook" : type;
}

// cleanStep drops the fields a step's type does not take.
export function cleanStep(s: Step): Step {
  const f = stepFields[s.type];
  const out: Step = { id: s.id, type: s.type, title: s.title.trim() };
  if (f.includes("service") && s.service) out.service = s.service;
  if (f.includes("target") && s.target) out.target = s.target;
  if (f.includes("item") && s.item) out.item = s.item;
  if (f.includes("backup") && s.backup) out.backup = s.backup;
  if (f.includes("credential") && s.credential) out.credential = s.credential;
  if (f.includes("monitor") && s.monitor) out.monitor = s.monitor;
  if (f.includes("arguments") && s.arguments) {
    const args = Object.fromEntries(
      Object.entries(s.arguments).filter(([k]) => k.trim() !== ""),
    );
    if (Object.keys(args).length) out.arguments = args;
  }
  if (f.includes("provider") && s.provider) out.provider = s.provider;
  if (s.type === "verify") {
    if (s.probe) out.probe = s.probe;
    if (s.probe === "proxmox-backup") {
      delete out.target;
      delete out.backup;
      if (s.cluster) out.cluster = s.cluster;
      if (s.vmid) out.vmid = s.vmid;
    } else {
      delete out.cluster;
      if (s.path?.trim()) out.path = s.path.trim();
    }
  }
  if (f.includes("records") && s.records?.length)
    out.records = s.records.map((r) => {
      const x: RecordChange = {
        zone: r.zone,
        id: r.id,
        type: r.type,
        name: r.name,
      };
      if (r.zoneName) x.zoneName = r.zoneName;
      if (s.type === "cutover") {
        x.to = (r.to ?? "").trim();
        if (r.ttl) x.ttl = r.ttl;
      }
      return x;
    });
  if (s.type === "maintenance") out.maintenance = s.maintenance || "on";
  if (s.instructions?.trim() && !switchesTraffic(s.type))
    out.instructions = s.instructions;
  if (s.type === "wait") out.minutes = s.minutes ?? 5;
  if (s.timeoutMinutes) out.timeoutMinutes = s.timeoutMinutes;
  if (s.dependsOn?.length) out.dependsOn = [...s.dependsOn];
  if (s.optional) out.optional = true;
  if (s.owner?.trim()) out.owner = s.owner.trim();
  if (s.retries && retryable.includes(s.type)) out.retries = s.retries;
  if (s.when?.trim()) out.when = s.when.trim();
  if (s.type === "restore" && s.restoreMode === "replace")
    out.restoreMode = "replace";
  if (s.destructive && mayBeDestructive.includes(s.type))
    out.destructive = true;
  if (isDestructive(out) && s.replaces?.trim())
    out.replaces = s.replaces.trim();
  return out;
}

// newID is the next free ID with a prefix.
export function newID(d: Definition, prefix: "stage" | "step") {
  const used = new Set<string>();
  for (const st of d.stages) {
    used.add(st.id);
    for (const s of st.steps) used.add(s.id);
  }
  for (let n = 1; ; n++) {
    const id = `${prefix}-${n}`;
    if (!used.has(id)) return id;
  }
}

function clone(d: Definition): Definition {
  return JSON.parse(JSON.stringify(d)) as Definition;
}

// moveStage moves a stage up (-1) or down (+1).
export function moveStage(d: Definition, index: number, by: -1 | 1) {
  const to = index + by;
  if (to < 0 || to >= d.stages.length) return d;
  const out = clone(d);
  const [st] = out.stages.splice(index, 1);
  out.stages.splice(to, 0, st);
  return dropBadWaits(out);
}

// moveStep moves a step to a stage and position; a wait that would point at
// a later stage is dropped, since stages run in order.
export function moveStep(
  d: Definition,
  from: { stage: number; index: number },
  to: { stage: number; index: number },
) {
  const out = clone(d);
  const src = out.stages[from.stage];
  const dst = out.stages[to.stage];
  if (!src || !dst || !src.steps[from.index]) return d;
  const [s] = src.steps.splice(from.index, 1);
  const at = Math.max(0, Math.min(to.index, dst.steps.length));
  dst.steps.splice(at, 0, s);
  return dropBadWaits(out);
}

// dropBadWaits removes waits for steps in a later stage or gone.
export function dropBadWaits(d: Definition) {
  const stageOf = new Map<string, number>();
  d.stages.forEach((st, i) => st.steps.forEach((s) => stageOf.set(s.id, i)));
  d.stages.forEach((st, i) =>
    st.steps.forEach((s) => {
      if (!s.dependsOn) return;
      s.dependsOn = s.dependsOn.filter((id) => {
        const at = stageOf.get(id);
        return at !== undefined && at <= i && id !== s.id;
      });
      if (s.dependsOn.length === 0) delete s.dependsOn;
    }),
  );
  return d;
}

// removeStep takes a step out of the draft and out of every wait.
export function removeStep(d: Definition, id: string) {
  const out = clone(d);
  for (const st of out.stages) st.steps = st.steps.filter((s) => s.id !== id);
  return dropBadWaits(out);
}

// waitCandidates are the steps a step may wait for: in its stage or an
// earlier one, not itself.
export function waitCandidates(d: Definition, id: string) {
  const out: Step[] = [];
  for (const st of d.stages) {
    const here = st.steps.some((s) => s.id === id);
    for (const s of st.steps) if (s.id !== id) out.push(s);
    if (here) break;
  }
  return out;
}

// applySuggestion makes a step wait for another, where the order allows.
export function applySuggestion(d: Definition, sg: Suggestion) {
  if (!waitCandidates(d, sg.step).some((s) => s.id === sg.after)) return d;
  const out = clone(d);
  for (const st of out.stages)
    for (const s of st.steps)
      if (s.id === sg.step) {
        const deps = new Set(s.dependsOn ?? []);
        deps.add(sg.after);
        s.dependsOn = [...deps].sort();
      }
  return out;
}

// stepTitle finds a step's title by ID.
export function stepTitle(d: Definition, id: string) {
  for (const st of d.stages)
    for (const s of st.steps) if (s.id === id) return s.title;
  return id;
}

export function stepCount(d: Definition) {
  return d.stages.reduce((n, st) => n + st.steps.length, 0);
}

// planStatus is a plan's state in words and tone.
export function planStatus(p: {
  archived: boolean;
  pending: unknown;
  publishedVersion: number;
  changed: boolean;
}): [string, Tone] {
  if (p.archived) return ["Archived", "neutral"];
  if (p.pending) return ["Waiting for Approval", "warn"];
  if (p.publishedVersion === 0) return ["Draft", "neutral"];
  if (p.changed)
    return [`Version ${p.publishedVersion}, Changes Not Published`, "warn"];
  return [`Version ${p.publishedVersion}`, "good"];
}

export function changeText(c: Change) {
  const what = {
    stage: "Stage",
    step: "Step",
    variable: "Variable",
    environment: "Environment",
  }[c.of];
  const fields = c.fields?.length ? `: ${c.fields.join(", ")}` : "";
  return `${what} ${c.name} ${c.kind}${fields}`;
}

export function issueTone(i: Issue): Tone {
  return i.level === "error" ? "bad" : "warn";
}

// refName is what to show for a reference: its name from the plan or the
// catalog, or that it is missing.
export function refName(
  refs: Record<string, RefView>,
  catalog: CatalogEntry[] | undefined,
  kind: string,
  id: string | undefined,
) {
  if (!id) return "";
  const r = refs[`${kind}:${id}`];
  if (r?.missing) return "Missing";
  if (r?.name) return r.name;
  return catalog?.find((e) => e.id === id)?.name ?? "Unknown";
}

// variablesIn lists the {{vars.name}} a step uses.
export function variablesIn(s: Step) {
  const texts = [
    s.instructions ?? "",
    ...Object.values(s.arguments ?? {}),
    ...(s.records ?? []).map((r) => r.to ?? ""),
  ];
  const out = new Set<string>();
  for (const t of texts)
    for (const m of t.matchAll(/\{\{\s*vars\.([A-Za-z0-9_]+)\s*\}\}/g))
      out.add(m[1]);
  return [...out].sort();
}

// stepProblems are what stops a step from saving, checked before the server
// does.
export function stepProblems(s: Step) {
  const out: string[] = [];
  if (!s.title.trim()) out.push("Give the step a title.");
  if (s.type === "manual" && !s.instructions?.trim())
    out.push("A manual step needs instructions.");
  if (["action", "procedure", "flow", "runbook"].includes(s.type) && !s.item)
    out.push("Pick what the step runs.");
  if (s.type === "restore" && (!s.backup || !s.target))
    out.push("A restore step needs a backup policy and a target Server.");
  if (s.type === "check" && !s.service && !s.target && !s.monitor)
    out.push("A check step needs a service, a Server or an uptime monitor.");
  if (s.type === "wait" && !((s.minutes ?? 0) >= 1 && (s.minutes ?? 0) <= 1440))
    out.push("A wait step waits 1 to 1440 minutes.");
  if (s.type === "approval" && !s.instructions?.trim())
    out.push("Say what is approved in the instructions.");
  if (s.type === "notify" && !s.instructions?.trim())
    out.push("A notify step needs a message.");
  if ((s.instructions?.length ?? 0) > 2000 && s.type === "notify")
    out.push("A message is up to 2000 characters.");
  if (switchesTraffic(s.type)) {
    if (!s.provider) out.push("Choose the DNS or route provider.");
    if (!s.records?.length || s.records.length > 50)
      out.push("Choose 1 to 50 records.");
    for (const r of s.records ?? []) {
      if (s.type === "cutover" && !r.to?.trim())
        out.push(`Give ${r.name} its new value.`);
      if (r.ttl && (r.ttl < 30 || r.ttl > 86400))
        out.push(`The TTL of ${r.name} is 30 to 86400 seconds, or empty.`);
    }
  }
  if (s.type === "verify") {
    if (!s.probe) out.push("Choose what the step verifies.");
    else if (s.probe === "proxmox-backup") {
      if (!s.cluster) out.push("Choose the Proxmox cluster.");
      if (!s.vmid || s.vmid < 100 || s.vmid > 999999999)
        out.push("Give the guest's ID, 100 to 999999999.");
    } else {
      if (!s.backup || !s.target)
        out.push("A database probe needs a backup policy and a Server.");
      const p = s.path?.trim() ?? "";
      if (
        !p.startsWith("/") ||
        p === "/" ||
        p.split("/").some((part) => part === "." || part === "..") ||
        /\/\/|\/$/.test(p)
      )
        out.push(
          "Give the database's path in the backup as an absolute path, such as /srv/app/app.db.",
        );
    }
  }
  if (s.owner && !/^[A-Za-z0-9._@+-]{1,100}$/.test(s.owner.trim()))
    out.push("An owner is a user name.");
  if ((s.retries ?? 0) < 0 || (s.retries ?? 0) > 5)
    out.push("Retry 0 to 5 times.");
  if (
    s.when?.trim() &&
    !["always", "failed"].includes(s.when.trim()) &&
    !/^vars\.[A-Za-z_][A-Za-z0-9_]{0,39}\s*(==|!=)\s*.{0,200}$/.test(
      s.when.trim(),
    )
  )
    out.push("A condition is always, failed or a test such as vars.site == b.");
  return out;
}

export function emptyDefinition(): Definition {
  return {
    variables: [],
    environments: [],
    stages: [{ id: "stage-1", name: "Stage 1", steps: [] }],
  };
}

export function plansLink(plan = "") {
  return (
    "#Recovery%20plans" + (plan ? "?plan=" + encodeURIComponent(plan) : "")
  );
}
