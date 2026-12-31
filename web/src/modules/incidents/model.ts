// Types and words for the Incidents area (docs/design/incidents-oncall.md).
import type { Tone } from "../../components/workspace";

export type IncidentState =
  "triggered" | "acknowledged" | "investigating" | "mitigated" | "resolved";

export const states: IncidentState[] = [
  "triggered",
  "acknowledged",
  "investigating",
  "mitigated",
  "resolved",
];

export const stateWord: Record<IncidentState, string> = {
  triggered: "Triggered",
  acknowledged: "Acknowledged",
  investigating: "Investigating",
  mitigated: "Mitigated",
  resolved: "Resolved",
};

export const stateTone: Record<IncidentState, Tone> = {
  triggered: "bad",
  acknowledged: "warn",
  investigating: "warn",
  mitigated: "neutral",
  resolved: "good",
};

export const severityWord: Record<number, string> = {
  1: "SEV1 · critical",
  2: "SEV2 · major",
  3: "SEV3 · minor",
  4: "SEV4 · low",
};

export type Resource = {
  kind: string;
  id: string;
  name: string;
  environmentId?: string;
  assetId?: string;
};

export type Responder = {
  userId: string;
  username: string;
  role: "commander" | "responder" | "paged" | "subscriber";
  addedBy: string;
  addedAt: string;
  acknowledgedAt: string | null;
};

export type Runbook = {
  id?: string;
  assetId?: string;
  title: string;
  kind: "url" | "wiki" | "action" | "flow" | "procedure" | "runbook";
  url: string;
  refId: string;
  alertTypes: string[];
};

export type Incident = {
  id: string;
  /** notify is the Notifications route that opened it and the events that
   * opened or joined it (an Escalate step). */
  notify?: {
    route: string;
    events: {
      eventId: number;
      title: string;
      how: string;
      at: string;
      resolvedAt: string | null;
    }[];
  };
  number: number;
  title: string;
  summary: string;
  severity: number;
  urgency: "high" | "low";
  state: IncidentState;
  source: string;
  dedupKey: string;
  escalationPolicyId?: string;
  escalationPolicy?: string;
  escalationStep: number;
  nextEscalationAt: string | null;
  suppressed: "" | "maintenance" | "rule";
  workspaceId?: string;
  signalCount: number;
  /** The ids of the workspaces it belongs to, in lists. */
  workspaces?: string[];
  triggeredAt: string;
  acknowledgedAt: string | null;
  mitigatedAt: string | null;
  resolvedAt: string | null;
  acknowledgedBy?: string;
  resolvedBy?: string;
  resolveReason: string;
  mergedInto?: string;
  createdBy?: string;
  version: number;
  resources: Resource[];
  responders: Responder[];
  can?: string[];
  runbooks?: Runbook[];
  pages?: {
    sent: number;
    pending: number;
    failed: number;
    delivered: number;
    acknowledged: number;
  };
  commander?: string;
};

export type IncidentPage = { items: Incident[]; next: number };

export type IncidentEvent = {
  id: number;
  at: string;
  kind: string;
  actorKind: string;
  actorName: string;
  body: string;
  data: Record<string, unknown>;
  pinned: boolean;
  editedAt?: string;
  deleted?: boolean;
};

export type TimelineItem = {
  at: string;
  source: string;
  kind: string;
  title: string;
  actor?: string;
  outcome?: string;
  link?: string;
  event?: IncidentEvent;
};

export type Person = {
  id: string;
  name: string;
  schedule?: string;
  until?: string;
};

export type Shift = {
  layer: string;
  userId: string;
  name: string;
  starts: string;
  ends: string;
};

export type Restriction = { days: number[]; from: string; to: string };

export type Layer = {
  id?: string;
  name: string;
  rotation: "daily" | "weekly" | "custom";
  shiftMinutes: number;
  handoff: string;
  participants: string[];
  restrictions: Restriction[];
  starts?: string | null;
  ends?: string | null;
};

export type Override = {
  id: string;
  userId: string;
  username: string;
  starts: string;
  ends: string;
  replaces?: string;
  reason: string;
  createdBy: string;
};

export type Schedule = {
  id: string;
  name: string;
  description: string;
  timezone: string;
  teamId?: string;
  team?: string;
  layers: Layer[];
  ics: boolean;
  version: number;
  onCall?: Person;
  next?: Shift;
  warnings?: string[];
  overrides?: Override[];
  unavailable?: Unavailable[];
};

/** A span someone cannot be on call; only they see the reason. */
export type Unavailable = {
  id: string;
  userId: string;
  username: string;
  starts: string;
  ends: string;
  reason?: string;
};

export type Swap = {
  id: string;
  scheduleId: string;
  schedule: string;
  fromUserId: string;
  from: string;
  toUserId: string;
  to: string;
  starts: string;
  ends: string;
  returnStarts: string | null;
  returnEnds: string | null;
  note: string;
  state: "requested" | "accepted" | "declined" | "cancelled";
  createdAt: string;
};

export type HandoffNote = {
  id: string;
  body: string;
  by: string;
  createdAt: string;
};

export type Target = {
  kind: "user" | "schedule" | "next" | "group" | "managers";
  id: string;
};

export type StepMethod = "push" | "sms" | "email" | "chat";

export type Step = {
  position?: number;
  delayMinutes: number;
  targets: Target[];
  /** How the step pages; empty follows each person's own rules. */
  methods: StepMethod[];
  alerterIds: string[];
};

/** A page's stage (Delivery in the API). */
export type Delivery =
  | "queued"
  | "held"
  | "retrying"
  | "sent"
  | "delivered"
  | "acknowledged"
  | "failed"
  | "cancelled";

export const deliveryWord: Record<Delivery, string> = {
  queued: "Queued",
  held: "Held for Quiet Hours",
  retrying: "Retrying",
  sent: "Sent",
  delivered: "Delivered",
  acknowledged: "Acknowledged",
  failed: "Failed",
  cancelled: "Cancelled",
};

export const deliveryTone: Record<Delivery, Tone> = {
  queued: "neutral",
  held: "neutral",
  retrying: "warn",
  sent: "neutral",
  delivered: "good",
  acknowledged: "good",
  failed: "bad",
  cancelled: "neutral",
};

/** kindWord names a contact method's kind where it is not a word. */
export const kindWord = (kind: string) => (kind === "webpush" ? "Push" : kind);

export type OnCallStep = {
  position: number;
  delayMinutes: number;
  people: Person[];
  problems: string[];
  /** How many Alerters the step posts to. */
  alerters: number;
};

export type Policy = {
  id: string;
  name: string;
  description: string;
  teamId?: string;
  team?: string;
  repeats: number;
  ackTimeoutMinutes: number;
  alerterIds: string[];
  fallback: "admins" | "none";
  steps: Step[];
  version: number;
  now?: OnCallStep[];
  warnings?: string[];
};

/** How a test page of one policy step went. */
export type PolicyTest = {
  step: number;
  results: {
    username?: string;
    alerter?: string;
    kind: string;
    ok: boolean;
    message: string;
  }[];
  problems: string[];
};

export type ContactMethod = {
  id: string;
  kind: string;
  label: string;
  hint: string;
  verified: boolean;
  lastResult: string;
  version: number;
};

export type Rule = {
  id: string;
  name: string;
  position: number;
  enabled: boolean;
  source: string;
  conditions: Record<string, unknown>;
  action: "incident" | "suppress" | "ignore";
  severity?: number;
  escalationPolicyId?: string;
  groupKey: string;
  title: string;
  autoResolve: boolean;
  stop: boolean;
  builtin?: string;
  version: number;
};

export type ReportGroup = {
  key: string;
  count: number;
  mtta: number;
  medianTta: number;
  p90Tta: number;
  mttr: number;
  medianTtr: number;
  p90Ttr: number;
  mttm: number;
  ackWithin5Minutes: number;
  /** How many incidents the times come from. */
  acknowledged: number;
  resolved: number;
};

export type Report = {
  from: string;
  to: string;
  total: ReportGroup;
  groups: ReportGroup[];
  people: PersonLoad[];
  /** What counted as office hours, in words. */
  officeHours: string;
};

export type PersonLoad = {
  username: string;
  pages: number;
  incidents: number;
  offHours: number;
  offHoursIncidents: number;
  acknowledged: number;
  medianTta: number;
  failed: number;
};

/** metric is a time worked out from n incidents: with none there is no
 * data, which is not the same as no time at all. */
export const metric = (seconds: number, n: number) =>
  n === 0 ? "No Data" : seconds < 1 ? "Under 1 s" : duration(seconds);

// duration describes seconds in the largest sensible unit.
export function duration(seconds: number): string {
  if (!seconds) return "—";
  if (seconds < 90) return `${Math.round(seconds)} s`;
  if (seconds < 5400) return `${Math.round(seconds / 60)} min`;
  if (seconds < 172800) return `${(seconds / 3600).toFixed(1)} h`;
  return `${(seconds / 86400).toFixed(1)} days`;
}

export const incidentHash = (n: number, tab = "") =>
  "#incident/" + n + (tab ? "/" + tab : "");

export function incidentFromLocation(): { number: string; tab: string } | null {
  if (!location.hash.startsWith("#incident/")) return null;
  const [, number, tab] = location.hash.slice(1).split("/");
  return number ? { number, tab: tab || "overview" } : null;
}
