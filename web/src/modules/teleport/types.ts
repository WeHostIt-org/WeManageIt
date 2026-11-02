// Types of the optional Teleport integration (internal/modules/teleport).

export type UseFor = "servers" | "terminals" | "requests" | "events";

export type TeleportConnection = {
  id: string;
  name: string;
  proxyAddress: string;
  identityMode: "tbot" | "file";
  identityPath: string;
  hasIdentity: boolean;
  approvalWorkspace: string;
  useServers: boolean;
  useTerminals: boolean;
  useRequests: boolean;
  useEvents: boolean;
  connectAs: "user" | "wemanageit" | "both";
  userMapping: "username" | "email";
  serviceLogins: string[];
  defaultApprovers: string[];
  auditLevel: "curated" | "all" | "none";
  cluster: string;
  version: string;
  identityUser: string;
  identityExpires?: string;
  // checks has one entry per Use For switch: "" when allowed, else why not.
  checks: Partial<Record<UseFor, string>>;
  checkedAt?: string;
  healthyAt?: string;
  lastError?: string;
  createdAt: string;
  updatedAt: string;
  disconnectedAt?: string;
  state:
    | "connected"
    | "unreachable"
    | "identity-expiring"
    | "checking"
    | "disconnected";
  nodes: number;
  mappedNodes: number;
  unmatched: number;
  pendingApply: number;
  lastEventAt?: string;
};

export type TeleportConnectionInput = Omit<
  TeleportConnection,
  | "id"
  | "hasIdentity"
  | "cluster"
  | "version"
  | "identityUser"
  | "identityExpires"
  | "checks"
  | "checkedAt"
  | "healthyAt"
  | "lastError"
  | "createdAt"
  | "updatedAt"
  | "disconnectedAt"
  | "state"
  | "nodes"
  | "mappedNodes"
  | "unmatched"
  | "pendingApply"
  | "lastEventAt"
> & { identity: string };

export type TeleportNode = {
  connection: string;
  id: string;
  hostname: string;
  addr: string;
  version: string;
  subKind?: string;
  labels: Record<string, string>;
  serverId: string;
  serverName?: string;
  match: "label" | "hostname" | "address" | "manual" | "ambiguous" | "none";
  manual: boolean;
  candidates: number;
  firstSeen: string;
  lastSeen: string;
  goneAt?: string;
};

export type TeleportRule = {
  match: string;
  groups: string[];
  suggestedOnly: boolean;
};

export type TeleportSetup = {
  role: string;
  botCommand: string;
  tbotConfig: string;
  compose: string;
  systemd: string;
  helm: string;
  identityPath: string;
};

export type TeleportServerAccess = {
  nodes: (TeleportNode & {
    connectionName: string;
    cluster: string;
    webUrl: string;
  })[];
  sessions: {
    connection: string;
    id: string;
    node: string;
    user: string;
    login: string;
    impersonator?: string;
    terminalId?: string;
    startedAt: string;
    endedAt?: string;
    recordingUrl: string;
  }[];
  terminals: TerminalOption[];
};

export type TerminalOption = {
  connection: string;
  name: string;
  node: string;
  connectAs: "user" | "wemanageit" | "both";
};

export type TeleportLogins = {
  connection: string;
  name: string;
  node: string;
  as: "user" | "wemanageit";
  user: string;
  logins: string[];
};

export type TeleportApprovalStatus = {
  connection: string;
  name: string;
  request: string;
  state: string;
  applyState: "" | "pending" | "applied" | "failed" | "conflict";
  error?: string;
  webUrl: string;
};

export const matchLabels: Record<TeleportNode["match"], string> = {
  label: "By label",
  hostname: "By host name",
  address: "By address",
  manual: "Mapped by hand",
  ambiguous: "Several Servers fit",
  none: "No Server",
};

export const useForLabels: [UseFor, string, string][] = [
  [
    "servers",
    "Servers",
    "Match Teleport nodes to Servers and show them on each Server.",
  ],
  ["terminals", "Terminals", "Open Server terminals through Teleport's proxy."],
  [
    "requests",
    "Access Requests",
    "Answer Teleport access requests in Approvals.",
  ],
  [
    "events",
    "Audit and Observe",
    "Read Teleport's audit log into Audit and Observe.",
  ],
];

// connectAsAllows reports whether a connection lets a terminal connect as.
export function connectAsAllows(
  connectAs: TerminalOption["connectAs"],
  as: "user" | "wemanageit",
) {
  return connectAs === "both" || connectAs === as;
}
