// Types of the inventory API (/api/inventory, internal/modules/inventory).

export type Ref = { id: string; name: string };
export type HealthState =
  "down" | "degraded" | "maintenance" | "ok" | "unknown";

export type AssetSummary = {
  id: string;
  key: string;
  kind: string;
  name: string;
  source: string;
  state: "present" | "missing" | "removed";
  health: HealthState;
  atRisk: boolean;
  location: string;
  owner: Ref | null;
  project: Ref | null;
  criticality: number;
  effectiveCriticality: number;
  stage: string;
  tags: string[];
  facets: number;
};

export type Attention = {
  noOwner: number;
  unprotected: number;
  unwatched: number;
  warrantyEnding: number;
  suggestedEdges: number;
  matches: number;
  conflicts: number;
  staleEdges: number;
};

export type GroupCount = {
  key: string;
  label: string;
  count: number;
  health: Record<string, number>;
};

export type InventoryPage = {
  items: AssetSummary[];
  total: number;
  offset: number;
  limit: number;
  kinds: Record<string, number>;
  groups: GroupCount[];
  attention: Attention;
};

export type Identifier = {
  scheme: string;
  value: string;
  strength: number;
  trusted: boolean;
};

export type HealthReason = { signal: string; level: string; text: string };
export type Health = {
  id: string;
  state: HealthState;
  reasons: HealthReason[];
  atRisk: boolean;
  unprotected: boolean;
  unwatched: boolean;
};

export type Link = { title: string; url: string };

export type Attributes = {
  ownerGroup: string;
  ownerUser: string;
  projectId: string;
  criticality: number;
  stage: string;
  lifecycle: string;
  manufacturer: string;
  model: string;
  serial: string;
  assetTag: string;
  supplier: string;
  orderRef: string;
  costCentre: string;
  purchaseDate: string;
  cost: number | null;
  currency: string;
  warrantyEnd: string;
  supportEnd: string;
  endOfLife: string;
  site: string;
  location: string;
  rack: string;
  rackUnit: number;
  notes: string;
  overrides: string[];
  discovered: Record<string, string>;
  version: number;
  tags: string[];
  description: string;
  links: Link[];
  updatedBy: string;
  updatedAt: string | null;
};

export type Facet = {
  id: string;
  key: string;
  kind: string;
  name: string;
  source: string;
  facts: Record<string, unknown>;
};

export type IncidentRef = {
  id: string;
  number: string;
  title: string;
  severity: string;
};
export type FindingCounts = {
  critical: number;
  high: number;
  medium: number;
  low: number;
};

export type AssetDetail = AssetSummary & {
  facts: Record<string, unknown>;
  facets: Facet[];
  identifiers: Identifier[];
  attributes: Attributes;
  description: string;
  links: Link[];
  healthDetail: Health;
  criticalityFrom: Ref | null;
  workspace: Ref | null;
  firstSeen: string;
  lastSeen: string;
  canEdit: boolean;
  findings: FindingCounts | null;
  incidents: IncidentRef[];
};

export type Edge = {
  id: string;
  from: string;
  to: string;
  type: string;
  via: string;
  label: string;
  origin: string;
  source: string;
  state: "active" | "suggested" | "rejected" | "stale";
  evidence: Record<string, unknown>;
  confidence: number;
  reason: string;
  createdBy: string;
  firstSeen: string;
  lastSeen: string;
};

export type GraphNode = {
  id: string;
  key: string;
  kind: string;
  name: string;
  health: HealthState;
  atRisk: boolean;
  unprotected: boolean;
  unwatched: boolean;
  criticality: number;
  effectiveCriticality: number;
  owner: Ref | null;
  project: Ref | null;
  stage: string;
  location: string;
  group: string;
  facets: number;
  incidents: number;
  findings: number;
  changed: string | null;
  // When its source last read it, with an asset's relationships only: its
  // health is as of then.
  lastSeen?: string;
};

export type GraphGroup = {
  id: string;
  label: string;
  count: number;
  health: Record<string, number>;
  expanded: boolean;
};

export type Graph = {
  nodes: GraphNode[];
  edges: Edge[];
  groups: GraphGroup[];
  groupEdges: { from: string; to: string; count: number }[];
  grouped: boolean;
  truncated: boolean;
  focus: string;
};

export type Relationships = {
  asset: string;
  nodes: GraphNode[];
  edges: Edge[];
  truncated: boolean;
};

export type Change = {
  id: number;
  assetId: string;
  assetName: string;
  at: string;
  actorKind: string;
  actor: string;
  change: string;
  diff: Record<string, unknown>;
};

export type TimelineEntry = {
  at: string;
  kind: "change" | "alert" | "incident";
  title: string;
  level: string;
  detail: Record<string, unknown>;
};

export type ImpactItem = {
  id: string;
  key: string;
  kind: string;
  name: string;
  criticality: number;
  why: string;
};

export type Impact = {
  operation: string;
  targets: ImpactItem[];
  down: ImpactItem[];
  interrupted: ImpactItem[];
  reduced: ImpactItem[];
  atRisk: ImpactItem[];
  unprotected: ImpactItem[];
  willAlert: ImpactItem[];
  provisionedBy: ImpactItem[];
  owners: Ref[];
  onCall: string[];
  incidents: IncidentRef[];
  maintenance: string[];
  recentChanges: Change[];
  hidden: number;
  incomplete: boolean;
  highestCriticality: number;
  policy: { typedConfirmation: boolean; requireReason: boolean };
};

export type KindInfo = {
  kind: string;
  label: string;
  category: string;
  icon: string;
  hidden: boolean;
  hardware: boolean;
  manual: boolean;
  plugin?: string;
  facts: { key: string; label: string; tracked: boolean }[];
};

export type Kinds = { kinds: KindInfo[]; edgeTypes: string[] };

export type Match = {
  id: string;
  a: Ref;
  b: Ref;
  aKind: string;
  bKind: string;
  identifiers: { scheme: string; value: string }[];
  conflict: boolean;
  state: string;
  decidedBy: string;
  createdAt: string;
};

export type Project = {
  id: string;
  name: string;
  description: string;
  ownerGroup: string;
  assets: number;
  createdBy: string;
  createdAt: string;
};

export type View = {
  id: string;
  ownerKind: "user" | "group" | "organization";
  ownerId: string;
  name: string;
  kind: "map" | "list";
  query: Record<string, unknown>;
  positions: Record<string, unknown>;
  version: number;
  createdBy: string;
  updatedAt: string;
  canEdit: boolean;
};

export type SourceStatus = {
  source: string;
  lastStarted: string | null;
  lastFinished: string | null;
  durationMs: number;
  assets: number;
  edges: number;
  error: string;
  unreachable: string[];
};

export type Settings = {
  collectSeconds: number;
  inference: boolean;
  networkInference: boolean;
  dnsEnrichment: boolean;
  warrantyAlertDays: number[];
  requireOwnerFor: number;
  impactPolicy: {
    typedConfirmation: number;
    blockUnattended: boolean;
    requireReason: boolean;
  };
};

export const edgeLabels: Record<string, string> = {
  "runs-on": "runs on",
  "part-of": "part of",
  "depends-on": "depends on",
  "routes-to": "routes to",
  "backed-up-by": "backed up by",
  "monitored-by": "monitored by",
  "stores-on": "stores on",
  provisions: "provisions",
};

export const criticalityLabels: Record<number, string> = {
  1: "Critical",
  2: "High",
  3: "Medium",
  4: "Low",
};

export const healthLabels: Record<HealthState, string> = {
  down: "Down",
  degraded: "Degraded",
  maintenance: "Maintenance",
  ok: "OK",
  unknown: "Unknown",
};

// Asset keys may contain "/", so they are escaped in paths.
export const assetPath = (idOrKey: string) =>
  "/inventory/assets/" + encodeURIComponent(idOrKey);

export const assetHash = (id: string) =>
  "#inventory/asset/" + encodeURIComponent(id);

export const mapHash = (focus?: string) =>
  "#inventory/map" + (focus ? "?focus=" + encodeURIComponent(focus) : "");
