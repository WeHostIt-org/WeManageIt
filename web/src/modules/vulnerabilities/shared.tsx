import { Badge } from "../../components/ui";
import { formatDate, formatDateTime } from "../../lib/datetime";
import type { RunSummary } from "./runSummary";

export type DB = {
  version: string;
  updatedAt: string | null;
  nextUpdate: string | null;
  downloadedAt: string | null;
  source: string;
};
export type Resource = {
  environmentId: string;
  environment: string;
  kind: "container" | "image" | "host";
  name: string;
  reference: string;
};
export type Scan = {
  id: string;
  jobId: string;
  scannerVersion: string;
  db: DB | null;
  status: string;
  error: string;
  findings: number;
  new: number;
  resolved: number;
  at: string;
};
export type Artifact = {
  id: string;
  kind: "image" | "host" | "sbom";
  identity: string;
  platform: string;
  name: string;
  digests: string[];
  format: string;
  generator: string;
  components: number;
  os: string;
  coverage: string;
  notes: string[];
  ecosystems: string[];
  lastScan: Scan | null;
  open: Record<string, number>;
  resources: Resource[];
};
export type Settings = {
  autoScan: boolean;
  scope: "containers" | "images";
  maxAgeHours: number;
  autoRefresh: boolean;
  dbRepository: string;
  // The scheduled full scan; older Cores send none.
  fullScan?: "off" | "daily" | "weekly";
  fullScanTime?: string;
  fullScanDay?: number;
  // Keeps programs on Windows computers from being looked up at NVD.
  skipPrograms?: boolean;
  version: number;
};
export type Overview = {
  settings: Settings;
  fullScan?: { last: string | null; next: string | null; timeZone: string };
  database: {
    scanner: string;
    adapter: string;
    installed: boolean;
    version: string;
    error?: string;
    db: DB | null;
    stale: boolean;
    origin: string;
    refreshedAt: string | null;
    refreshError?: string;
  };
  policy: Policy;
  intel: Intel;
  open: Record<string, number>;
  buckets: Record<string, number>;
  uncertain: number;
  disputed: number;
  exploited: number;
  overdue: number;
  accepted: number;
  suppressed: number;
  mitigated: number;
  pendingExceptions: number;
  coverage: Coverage[];
  people: Person[];
  artifacts: Artifact[];
};
export type Finding = {
  id: string;
  advisory: string;
  aliases: string[];
  package: string;
  ecosystem: string;
  purl: string;
  installed: string;
  fixed: string;
  status: string;
  severity: string;
  score: number;
  title: string;
  url: string;
  source: string;
  sourceUrl: string;
  scanners: string[];
  uncertain: string;
  disputed: boolean;
  disputeNote: string;
  firstSeen: string;
  lastSeen: string;
  resolvedAt: string | null;
  artifact: {
    id: string;
    kind: string;
    name: string;
    platform: string;
    os: string;
  };
  resources: Resource[];
  priority: number;
  bucket: string;
  rationale: Factor[];
  kev: boolean;
  epss: number | null;
  workflow: string;
  workflowNote: string;
  owner: { id: string; username: string };
  dueAt: string | null;
  overdue: boolean;
  ingress: "" | "unauthenticated" | "authenticated" | "private";
  fixState?: string;
  recheckAt?: string | null;
  exception: {
    id: string;
    kind: "accept" | "suppress" | "mitigate";
    expiresAt: string;
    justification: string;
    approvedBy: string;
  } | null;
};
export type FindingDetail = Finding & {
  evidence: Record<
    string,
    {
      version: string;
      adapter: string;
      db: DB | null;
      status: string;
      fixed: string;
      severity: string;
      source: string;
      seenAt: string;
    }
  >;
  events: { at: string; kind: string; detail: string; actor: string }[];
};

export const severities = ["CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"];
export const severityTone: Record<string, string> = {
  CRITICAL: "bad",
  HIGH: "bad",
  MEDIUM: "warn",
  LOW: "neutral",
  UNKNOWN: "neutral",
};
export const coverage: Record<string, [string, string]> = {
  supported: ["Checked", "good"],
  eosl: ["End of support", "warn"],
  unsupported: ["Not checked", "warn"],
  pending: ["Not scanned yet", "neutral"],
};
export const scanStatus: Record<string, [string, string]> = {
  supported: ["Scanned", "good"],
  eosl: ["Scanned · end of support", "warn"],
  unsupported: ["Unsupported", "warn"],
  stale: ["Stale advisory data", "warn"],
  error: ["Error", "bad"],
};
export const kinds = { image: "Image", host: "Server", sbom: "Imported" };
export const date = (s: string | null | undefined) =>
  s ? formatDateTime(s) : "—";
export const short = (id: string) => id.replace(/^sha256:/, "").slice(0, 12);

export function Resources({ items }: { items: Resource[] }) {
  if (!items.length) return <small className="muted">Not in use</small>;
  return (
    <>
      {items.slice(0, 3).map((r) => (
        <small key={r.environmentId + r.kind + r.name}>
          {r.environment} · {r.kind === "host" ? "server packages" : r.name}
        </small>
      ))}
      {items.length > 3 && (
        <small className="muted">and {items.length - 3} more</small>
      )}
    </>
  );
}

export function Counts({ open }: { open: Record<string, number> }) {
  const shown = severities.filter((s) => open[s]);
  if (!shown.length) return <Badge tone="good">None open</Badge>;
  return (
    <span className="severity-counts">
      {shown.map((s) => (
        <Badge key={s} tone={severityTone[s]}>
          {open[s]} {s.toLowerCase()}
        </Badge>
      ))}
    </span>
  );
}

export type Factor = {
  factor: string;
  detail: string;
  points: number;
  source: string;
  asOf: string | null;
};
export type Gate = {
  deployments: "off" | "warn" | "block";
  builds: "off" | "warn" | "block";
  priority: string;
  kev: boolean;
  stale: "allow" | "warn" | "block";
  unsupported: "allow" | "warn" | "block";
  failed: "allow" | "warn" | "block";
};
export type Policy = {
  criticality: Record<string, string>;
  sla: Record<string, number>;
  kevUrl: string;
  epssUrl: string;
  secondApprover: boolean;
  gate: Gate;
  windows: Window[];
  remediation: {
    backupMaxAgeHours: number;
    backupFirst: boolean;
    batchSize: number;
    failureLimit: number;
    healthSeconds: number;
    stepMinutes?: number;
    requireWindow: boolean;
  };
  reports: { weekly: boolean; day: number; hour: number; timezone: string };
  ai: {
    enabled: boolean;
    model: string;
    baseUrl: string;
    weekly: boolean;
    hasKey: boolean;
    apiKey?: string;
    clearKey?: boolean;
  };
  access: Record<string, string[]>;
  patching?: Patching;
  retention: {
    resolvedDays: number;
    scanDays: number;
    decisionDays: number;
    runDays: number;
    draftDays: number;
    backupRunDays: number;
    reportDays: number;
    // Plans with nothing happening are archived after planArchiveDays;
    // archived plans are deleted after planDeleteDays.
    planArchiveDays: number;
    planDeleteDays: number;
  };
  version: number;
};
export type Window = {
  name: string;
  days: number[];
  start: string;
  end: string;
  timezone: string;
};
export type Intel = {
  kevVersion: string;
  kevReleased: string | null;
  kevFetched: string | null;
  kevCount: number;
  epssModel: string;
  epssDate: string | null;
  epssFetched: string | null;
  epssCount: number;
  origin: string;
  error?: string;
};
export type Coverage = {
  environmentId: string;
  environment: string;
  agent: boolean;
  scannedAt: string | null;
  scope: string;
  images: number;
  sboms: number;
  failed: number;
  host: string;
  hostError: string;
  unsupported: number;
  stale: number;
};
export type Person = { id: string; username: string };
export type Exception = {
  id: string;
  kind: "accept" | "suppress" | "gate" | "mitigate";
  mitigation: string;
  residualRisk: string;
  // containment restricts access through a plugin while the mitigation
  // lasts: the plugin, its connection and the values it asked for.
  containment?: {
    plugin: string;
    connection: string;
    values: Record<string, unknown>;
  } | null;
  restoreWhen: string;
  advisory: string;
  package: string;
  scope: "all" | "environment" | "artifact";
  scopeId: string;
  scopeName: string;
  justification: string;
  requester: string;
  requestedAt: string;
  status: "pending" | "approved" | "rejected" | "revoked" | "expired";
  decidedBy: string;
  decidedAt: string | null;
  decisionNote: string;
  expiresAt: string;
  snapshot: {
    severity: string;
    kev: boolean;
    installed: string[];
    fixed: string[];
  };
  review: string;
  findings: number;
};
export type GateDecision = {
  id: string;
  at: string;
  kind: "build" | "deployment";
  environment: string;
  subject: string;
  jobId: string;
  outcome: "passed" | "warned" | "blocked";
  reasons: string[];
  exceptions: string[];
};
export type PlanItem = {
  action: string;
  artifactId: string;
  kind: string;
  target: string;
  detail: string;
  command?: string;
  buildId?: string;
  buildName?: string;
  fixedArtifactId?: string;
  fixedImage?: string;
  candidateId?: string;
  change?: string;
  risk?: string;
  changes?: {
    kind: string;
    environmentId: string;
    target: string;
    detail: string;
  }[];
  packages?: {
    name: string;
    from: string;
    to: string;
    repository?: string;
    security?: boolean;
  }[];
  // The servers and containers the step was planned and approved for; null
  // on plans made before they were recorded.
  places?: PlanPlace[] | null;
  findings: {
    id: string;
    advisory: string;
    package: string;
    installed: string;
    fixed: string;
    status: string;
    bucket: string;
    kev: boolean;
  }[];
};
export type PlanPlace = {
  environmentId: string;
  environment: string;
  containers: string[];
};
export type Plan = {
  id: string;
  name: string;
  status: "draft" | "pending" | "reviewed" | "rejected" | "stale";
  filter: {
    environment: string;
    artifact: string;
    priority: string[];
    severity: string[];
    findings?: string[];
  };
  items: PlanItem[];
  createdBy: string;
  createdAt: string;
  reviewedBy: string;
  reviewedAt: string | null;
  reviewNote: string;
  version: number;
  summary?: PlanSummaryData;
  dryRun?: DryRunData | null;
  approvalId?: string;
  auto?: string;
  // Approved with the plan: Procedures run instead of steps, and the reason
  // it may run outside the maintenance windows.
  procedures?: Record<string, string>;
  override?: string;
  amendedBy?: string;
  // Archived plans are listed apart and do not change or run until
  // restored; archivedBy is "system" when retention archived it.
  archivedAt?: string | null;
  archivedBy?: string;
  lastRun?: {
    status: string;
    createdAt: string;
    finishedAt: string | null;
  };
  // Steps, Servers or containers that never run: automatic ones are
  // Compose projects WeManageIt does not manage. includedBy undid one last.
  exclusions?: Exclusion[];
  includedBy?: string;
};
export type Exclusion = {
  step: number;
  environmentId?: string;
  environment?: string;
  containers?: string[];
  project?: string;
  reason: string;
  auto: boolean;
  by: string;
  at: string;
};
export type SummaryFinding = {
  id: string;
  advisory: string;
  package: string;
  target: string;
  bucket: string;
  kev: boolean;
  step: number;
  reason?: string;
};
export type PlanSummaryData = {
  clears: SummaryFinding[];
  likely: SummaryFinding[];
  remains: SummaryFinding[];
  risk: string;
  steps: number;
  downtime: { seconds: number; longest: number; basis: string };
};
export type DryRunData = {
  at: string;
  ok: boolean;
  steps: {
    index: number;
    action: string;
    target: string;
    environment: string;
    ok: boolean;
    checks: { name: string; ok: boolean; detail: string }[];
    changes: string[];
    simulation?: string;
    restarts: string[];
    reboot: boolean;
  }[];
};
export type AutoRule = {
  name: string;
  sources: string[];
  priorities: string[];
  maxRisk: string;
  reboot: boolean;
};
export type Patching = {
  autoCheck: boolean;
  tags: string;
  maxPerImage: number;
  keepPulled: boolean;
  recheckDays: number;
  refresh: boolean;
  reboot: string;
  osv: boolean;
  approval: {
    mode: string;
    workspace: string;
    groups: string[];
    noSelfApproval: boolean;
    expiresHours: number;
  };
  auto: AutoRule[];
};

export const buckets = ["P1", "P2", "P3", "P4"];
export const bucketTone: Record<string, string> = {
  P1: "bad",
  P2: "warn",
  P3: "neutral",
  P4: "neutral",
};
export const workflows: Record<string, string> = {
  new: "New",
  investigating: "Investigating",
  fix_pending: "Fix pending",
  mitigated: "Mitigated",
  accepted: "Risk accepted",
  verified: "Verified",
};
export const day = (s: string | null | undefined) => (s ? formatDate(s) : "—");

export function PriorityBadge({ f }: { f: Finding }) {
  return (
    <span className="severity-counts">
      <Badge tone={bucketTone[f.bucket]}>{f.bucket}</Badge>
      {f.kev && <Badge tone="bad">Exploited</Badge>}
    </span>
  );
}

export type RunStep = {
  index: number;
  action: string;
  target: string;
  environment: string;
  status: string;
  detail: string;
  backup?: { policy: string; runId: string; finishedAt: string; ran: boolean };
  before: { name: string; imageId: string; health: string; running: boolean }[];
  after: { name: string; imageId: string; health: string; running: boolean }[];
  findings: { id: string }[] | null;
  resolved: string[];
  remaining: string[];
  rollback: { condition: string; attempted: boolean; result: string };
  batch: number;
  // What was left to a person, or excluded.
  manual?: string[];
  // Findings that wait for the Server to restart into the fix.
  pending?: string[];
  // How the containers not listed in before/after fared, in one line.
  workloads?: string;
};
export type Run = {
  id: string;
  planId: string;
  plan: string;
  jobId: string;
  status: string;
  requestedBy: string;
  override: string;
  scheduledFor: string | null;
  startedAt: string | null;
  finishedAt: string | null;
  steps: RunStep[];
  createdAt: string;
  // Worked out by Core from the steps; older Cores send none.
  summary?: RunSummary;
};
export type Draft = {
  id: string;
  kind: string;
  subject: string;
  title: string;
  content: string;
  model: string;
  status: string;
  error: string;
  createdBy: string;
  createdAt: string;
  reviewedBy: string;
  reviewedAt: string | null;
  note: string;
};
export type ReportDelivery = {
  id: string;
  kind: string;
  channel: string;
  actor: string;
  at: string;
  summary: string;
};
