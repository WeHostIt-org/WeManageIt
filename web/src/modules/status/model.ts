// Types and helpers of the Status workspace: uptime monitors, their state
// and history, tags, proxies, maintenance windows and settings.
import type { Tone } from "../../components/workspace";
import { currentEdition } from "../../lib/edition";
import { firstHost, type Journey } from "./journey";

export type MonitorStatus =
  "up" | "down" | "pending" | "maintenance" | "paused" | "unknown";

export type Beat = {
  at: string;
  // 0 down, 1 up, 2 pending, 3 maintenance (Uptime Kuma's numbering).
  status: number;
  latencyMs: number | null;
  message: string;
  vantage: string;
  important: boolean;
};

export type Cert = {
  subject: string;
  issuer: string;
  names: string[] | null;
  notBefore: string;
  notAfter: string;
  chainNotAfter: string;
  valid: boolean;
  error?: string;
};

export type Resource = {
  kind: string;
  environmentId?: string;
  // A Docker socket host (Status → Docker sockets) instead of a server.
  dockerHostId?: string;
  id?: string;
  name?: string;
  label?: string;
};

export type Tagged = {
  id: string;
  name?: string;
  color?: string;
  value: string;
};

export type Monitor = {
  id: string;
  name: string;
  type: string;
  parentId: string | null;
  description: string;
  spec: Record<string, unknown>;
  secrets: string[];
  intervalSeconds: number;
  retryIntervalSeconds: number;
  maxRetries: number;
  resendEvery: number;
  active: boolean;
  weight: number;
  resource: Resource | null;
  proxyId: string | null;
  tags: Tagged[];
  alerters: string[];
  certExpiry: boolean;
  domainExpiry: boolean;
  vantage: Vantage;
  version: number;
  createdAt: string;
  updatedAt: string;
  pushToken?: string;
  state: {
    status: MonitorStatus;
    lastCheck: string | null;
    lastChange: string | null;
    latencyMs: number | null;
    message: string;
    cert: Cert | null;
    uptime24h: number | null;
    uptime30d: number | null;
    uptime1y: number | null;
    avgLatency24h: number | null;
    recent?: Beat[];
  };
};

export type Tag = { id: string; name: string; color: string; monitors: number };

export type Proxy = {
  id: string;
  name: string;
  protocol: string;
  host: string;
  port: number;
  username: string;
  password?: string;
  hasPassword: boolean;
  default: boolean;
  applyToAll?: boolean;
  monitors: number;
  version: number;
};

export type Window = {
  id: string;
  title: string;
  description: string;
  strategy: string;
  active: boolean;
  timezone: string;
  starts: string | null;
  ends: string | null;
  startTime: string;
  endTime: string;
  weekdays: number[];
  daysOfMonth: number[];
  intervalDays: number;
  cron: string;
  durationMinutes: number;
  monitorIds: string[];
  version: number;
  updatedAt: string;
  on?: boolean;
  from?: string | null;
  to?: string | null;
};

export type Overview = {
  counts: Record<string, number>;
  attention: {
    monitorId: string;
    name: string;
    status: string;
    message: string;
    since: string | null;
    kind: "status" | "certificate";
  }[];
  uptime24h: number | null;
  checks: number;
  overran: number;
  scheduler: boolean;
  maintenance: Window[];
};

export type History = {
  range: string;
  bucketSeconds: number;
  uptime: number | null;
  avgLatency: number | null;
  buckets: {
    at: string;
    up: number;
    down: number;
    maintenance: number;
    avgLatency: number | null;
    minLatency: number | null;
    maxLatency: number | null;
  }[];
};

export type Settings = {
  retentionDays: number;
  certDays: number[];
  concurrency: number;
  chromium: string;
  deadmanUrl?: string;
  hasDeadman: boolean;
  clearDeadman?: boolean;
  deadmanSeconds: number;
  deadmanAt: string | null;
  deadmanError: string;
  // Custom domains: every published page is also <slug>.<baseDomain>.
  baseDomain: string;
  baseTls: DomainTls;
  // Where status domains should point: addresses or one host; empty uses
  // WeManageIt's public address.
  domainTargets: string[];
  // What Core checks to tell its own network trouble from services'.
  canaries: string[];
  // How old the last check may be, in minutes, before a status page says
  // its results may be out of date.
  staleMinutes: number;
  // How long the steps of journeys' runs are kept, in days.
  journeyPassedDays: number;
  journeyFailedDays: number;
  version: number;
  updatedAt: string;
};

// Vantage points: where a monitor is checked from. Empty where is the
// default (core+agents once an uptime agent exists, core before).
export type Where = "" | "core" | "agents" | "core+agents";
export type Quorum = "" | "all" | "majority" | "any";
export type Vantage = {
  where: Where;
  agents: string[];
  any: number;
  tag: string;
  quorum: Quorum;
  // secrets sends the monitor's credentials to every agent that checks it;
  // otherwise only trusted agents check a monitor that has any.
  secrets: boolean;
};

export const quorumLabel: Record<Exclude<Quorum, "">, string> = {
  majority: "Majority: down when more than half fail",
  all: "All: down only when every vantage point fails",
  any: "Any: down when one fails",
};

// Types agents cannot run: Core's own resources, push, groups, containers
// through Core's environments, real browsers and GameDig.
export const coreOnlyTypes = [
  "push",
  "group",
  "manual",
  "stack",
  "server",
  "kubernetes",
  "swarm",
  "docker",
  "real-browser",
  "gamedig",
];
// Types only agents can run.
export const agentOnlyTypes = ["system-service", "pm2", "tailscale-ping"];

export type Canary = {
  target: string;
  up: boolean;
  skipped: boolean;
  message: string;
  latencyMs: number;
  at: string;
};

export type VantageAgent = {
  id: string;
  name: string;
  tags: string[];
  state: "fresh" | "stale" | "offline" | "revoked";
  online: boolean;
  mode: string;
  lastSeen: string;
  lastResults: string | null;
  plan: number;
  runningPlan: number;
  planSentAt: string | null;
  planError: string;
  results: number;
  late: number;
  coreAddress: string;
  monitors: number;
  names: string[];
  watcher: number;
  enabled: boolean;
  trusted: boolean;
  enabledAt: string | null;
  enabledBy: string;
};

export type Watcher = {
  agentId: string;
  name?: string;
  priority: number;
  alerters: string[];
};

export type VantagePoints = {
  core: {
    degraded: boolean;
    since: string | null;
    cleanSince: string | null;
    canaries: Canary[];
    checks: number;
    failing: number;
    canariesOnly: boolean;
    holdUntil: string | null;
    capped: boolean;
  };
  scheduler: boolean;
  agents: VantageAgent[];
  watchers: Watcher[];
  defaults: { any: number; quorum: Exclude<Quorum, "">; tag: string };
  requests: VantageRequest[];
};

// A server whose agent posted uptime results without being approved.
export type VantageRequest = {
  id: string;
  name: string;
  tags: string[];
  firstAt: string;
  lastAt: string;
  posts: number;
};

export type VerifiedPoint = {
  id: string;
  name: string;
  up: boolean;
  message: string;
  at: string;
};

export type MonitorVantage = {
  vantage: Vantage;
  where: Exclude<Where, "">;
  quorum: Exclude<Quorum, "">;
  points: {
    id: string;
    name: string;
    assigned: boolean;
    online: boolean;
    fresh: boolean;
    at: string | null;
    status: number | null;
    latencyMs: number | null;
    message: string;
    late: boolean;
  }[];
  decision: {
    quorum: string;
    result: string;
    degraded?: boolean;
    core?: VerifiedPoint;
    agents: VerifiedPoint[];
    note: string;
  } | null;
  decisionAt: string | null;
  degraded: boolean;
};

// Labels that name Core say the app's own name (lib/edition), read when
// shown.
export const whereLabel: Record<Exclude<Where, "">, string> = {
  get core() {
    return currentEdition().product + " only";
  },
  agents: "Agents only",
  get "core+agents"() {
    return currentEdition().product + " and agents";
  },
};

export const statusTone: Record<MonitorStatus, Tone> = {
  up: "good",
  down: "bad",
  pending: "warn",
  maintenance: "neutral",
  paused: "neutral",
  unknown: "unknown",
};

export const statusWord: Record<MonitorStatus, string> = {
  up: "Up",
  down: "Down",
  pending: "Pending",
  maintenance: "Maintenance",
  paused: "Paused",
  unknown: "Not checked yet",
};

export const beatStatus = (n: number): MonitorStatus =>
  (["down", "up", "pending", "maintenance"] as const)[n] ?? "unknown";

// percent writes an uptime share; unknown stays "Unknown", never 0 %.
export function percent(v: number | null | undefined, digits = 2) {
  if (v === null || v === undefined) return "Unknown";
  if (v >= 1) return "100%";
  return (
    (Math.floor(v * 10 ** (digits + 2)) / 10 ** digits).toFixed(digits) + "%"
  );
}

export function ms(v: number | null | undefined) {
  if (v === null || v === undefined) return "Unknown";
  return v >= 10000 ? (v / 1000).toFixed(1) + " s" : Math.round(v) + " ms";
}

export function every(seconds: number) {
  if (seconds % 86400 === 0) return seconds / 86400 + " d";
  if (seconds % 3600 === 0) return seconds / 3600 + " h";
  if (seconds % 60 === 0) return seconds / 60 + " min";
  return seconds + " s";
}

// Monitor types by group, with the words the picker shows.
export type TypeInfo = { type: string; label: string; hint: string };
export const typeGroups: { group: string; types: TypeInfo[] }[] = [
  {
    group: "In WeManageIt",
    types: [
      {
        type: "docker",
        label: "Container",
        hint: "Running and healthy, on a Server you manage or a Docker socket host",
      },
      { type: "stack", label: "Compose Stack", hint: "Every service running" },
      {
        type: "server",
        label: "Server",
        hint: "Agent connected or engine answering",
      },
      {
        type: "kubernetes",
        label: "Kubernetes workload",
        hint: "Ready replicas match the desired count",
      },
      {
        type: "swarm",
        label: "Swarm service",
        hint: "Running tasks match the desired count",
      },
    ],
  },
  {
    group: "Web",
    types: [
      { type: "http", label: "HTTP(s)", hint: "Status code of a request" },
      {
        type: "keyword",
        label: "HTTP(s) keyword",
        hint: "A word in the response",
      },
      {
        type: "json-query",
        label: "HTTP(s) JSON query",
        hint: "A JSONata expression's result",
      },
      {
        type: "real-browser",
        label: "Real browser",
        hint: "Loads the page in Chromium",
      },
      {
        type: "journey",
        label: "Journey",
        hint: "Requests in order, such as signing in and placing an order",
      },
      {
        type: "browser-journey",
        label: "Browser Journey",
        hint: "Clicks and fills in pages in Chromium",
      },
      {
        type: "websocket-upgrade",
        label: "WebSocket upgrade",
        hint: "The handshake succeeds",
      },
    ],
  },
  {
    group: "Network",
    types: [
      { type: "port", label: "TCP port", hint: "A connection opens" },
      { type: "ping", label: "Ping", hint: "ICMP echo replies" },
      { type: "dns", label: "DNS", hint: "A record resolves" },
      { type: "smtp", label: "SMTP", hint: "The mail server greets" },
      {
        type: "sip-options",
        label: "SIP OPTIONS",
        hint: "A VoIP server answers 2xx",
      },
      { type: "snmp", label: "SNMP", hint: "An OID's value" },
      {
        type: "radius",
        label: "RADIUS",
        hint: "An Access-Request is accepted",
      },
      { type: "ntp", label: "NTP", hint: "Time is synchronised" },
      { type: "sftp", label: "SFTP", hint: "A path exists over SSH" },
      {
        type: "globalping",
        label: "Globalping",
        hint: "Probes around the world",
      },
    ],
  },
  {
    group: "Databases and messaging",
    types: [
      { type: "postgres", label: "PostgreSQL", hint: "Connect and query" },
      { type: "mysql", label: "MySQL / MariaDB", hint: "Connect and query" },
      { type: "sqlserver", label: "SQL Server", hint: "Connect and query" },
      { type: "oracledb", label: "Oracle", hint: "Connect and query" },
      { type: "mongodb", label: "MongoDB", hint: "A command succeeds" },
      { type: "redis", label: "Redis", hint: "PING answers PONG" },
      {
        type: "kafka-producer",
        label: "Kafka producer",
        hint: "A message is acknowledged",
      },
      {
        type: "mqtt",
        label: "MQTT",
        hint: "A topic carries the expected message",
      },
      { type: "rabbitmq", label: "RabbitMQ", hint: "A node reports no alarms" },
      {
        type: "grpc-keyword",
        label: "gRPC",
        hint: "Health check or a call's reply",
      },
    ],
  },
  {
    group: "Games",
    types: [
      {
        type: "gamedig",
        label: "Game server (GameDig)",
        hint: "Hundreds of games",
      },
      { type: "steam", label: "Steam game server", hint: "A2S query" },
    ],
  },
  {
    group: "On an agent",
    types: [
      {
        type: "system-service",
        label: "System service",
        hint: "systemd or Windows service",
      },
      { type: "pm2", label: "PM2 process", hint: "Online in PM2" },
      {
        type: "tailscale-ping",
        label: "Tailscale ping",
        hint: "A tailnet peer answers",
      },
    ],
  },
  {
    group: "Other",
    types: [
      { type: "push", label: "Push", hint: "The service reports in" },
      { type: "group", label: "Group", hint: "Down when a member is down" },
      { type: "manual", label: "Manual", hint: "Set by hand" },
    ],
  },
];

export const typeLabel = (t: string) =>
  typeGroups.flatMap((g) => g.types).find((x) => x.type === t)?.label ?? t;

// target says what a monitor checks, in one line.
export function target(m: Monitor) {
  const s = m.spec as Record<string, any>;
  if (m.resource) return m.resource.label || m.resource.name || m.resource.kind;
  if (s.journey) return firstHost(s.journey as Journey);
  if (s.url) return String(s.url);
  if (s.hostname)
    return s.port ? `${s.hostname}:${s.port}` : String(s.hostname);
  if (s.grpc?.url) return String(s.grpc.url);
  if (s.kafka?.brokers) return (s.kafka.brokers as string[]).join(", ");
  if (s.rabbitmq?.nodes) return (s.rabbitmq.nodes as string[]).join(", ");
  if (s.serviceName) return String(s.serviceName);
  if (s.tailscaleHost) return String(s.tailscaleHost);
  if (m.secrets.includes("databaseConnectionString"))
    return "Connection string stored";
  return "";
}

// Field describes one setting of a monitor type, at a path in the spec.
export type FieldDef = {
  path: string;
  label: string;
  kind?:
    | "text"
    | "number"
    | "bool"
    | "select"
    | "textarea"
    | "list"
    | "secret"
    | "headers"
    | "code";
  options?: [string, string][];
  hint?: string;
  placeholder?: string;
  required?: boolean;
};

const url = (placeholder = "https://example.org/health"): FieldDef => ({
  path: "url",
  label: "URL",
  placeholder,
  required: true,
});
const host = (port?: string): FieldDef[] => [
  {
    path: "hostname",
    label: "Host name or address",
    required: true,
    placeholder: "db.example.org",
  },
  { path: "port", label: "Port", kind: "number", placeholder: port },
];
const conn = (placeholder: string): FieldDef => ({
  path: "databaseConnectionString",
  label: "Connection string",
  kind: "secret",
  placeholder,
  required: true,
  hint: "Stored encrypted and never shown again.",
});
const query: FieldDef = {
  path: "databaseQuery",
  label: "Query",
  kind: "code",
  hint: "Optional. Runs after connecting; the check fails when it fails.",
};
const keyword: FieldDef[] = [
  {
    path: "keyword",
    label: "Keyword",
    required: true,
    hint: "Case-sensitive.",
  },
  {
    path: "invertKeyword",
    label: "Up when the keyword is missing",
    kind: "bool",
  },
];
const jsonQuery: FieldDef[] = [
  {
    path: "jsonQuery",
    label: "JSONata expression",
    kind: "code",
    required: true,
    placeholder: "$count(items[status='up'])",
  },
  {
    path: "jsonOperator",
    label: "Compare with",
    kind: "select",
    options: [
      ["==", "equals"],
      ["!=", "differs from"],
      ["<", "less than"],
      ["<=", "at most"],
      [">", "more than"],
      [">=", "at least"],
      ["contains", "contains"],
      ["not_contains", "does not contain"],
      ["starts_with", "starts with"],
      ["ends_with", "ends with"],
    ],
  },
  { path: "expectedValue", label: "Expected value", required: true },
];
const httpCommon: FieldDef[] = [
  {
    path: "method",
    label: "Method",
    kind: "select",
    options: ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"].map(
      (m) => [m, m],
    ),
  },
  {
    path: "headers",
    label: "Headers",
    kind: "headers",
    hint: "Stored encrypted.",
  },
  {
    path: "bodyEncoding",
    label: "Body encoding",
    kind: "select",
    options: [
      ["json", "JSON"],
      ["form", "Form"],
      ["xml", "XML"],
      ["raw", "Raw"],
    ],
  },
  { path: "body", label: "Body", kind: "secret", hint: "Stored encrypted." },
];

// typeFields are the settings each type shows, after its target.
export const typeFields: Record<string, FieldDef[]> = {
  http: [url(), ...httpCommon],
  keyword: [url(), ...keyword, ...httpCommon],
  "json-query": [
    url("https://example.org/api/status"),
    ...jsonQuery,
    ...httpCommon,
  ],
  "real-browser": [
    url(),
    {
      path: "keyword",
      label: "Keyword",
      hint: "Optional; searched in the rendered page.",
    },
    {
      path: "invertKeyword",
      label: "Up when the keyword is missing",
      kind: "bool",
    },
    { path: "screenshot", label: "Keep a screenshot", kind: "bool" },
    {
      path: "remoteBrowser",
      label: "Remote browser",
      kind: "secret",
      placeholder: "wss://chrome.browserless.io?token=…",
      hint: "Optional; otherwise Core's Chromium (Status settings).",
    },
  ],
  "browser-journey": [
    {
      path: "remoteBrowser",
      label: "Remote Browser",
      kind: "secret",
      placeholder: "ws://browser:9222",
      hint: "Optional; otherwise the Chromium in Status Settings. Agents need one.",
    },
  ],
  "websocket-upgrade": [
    url("wss://example.org/socket"),
    { path: "wsSubprotocol", label: "Subprotocol" },
    {
      path: "wsIgnoreSecWebsocketAcceptHeader",
      label: "Ignore a wrong Sec-WebSocket-Accept header",
      kind: "bool",
    },
  ],
  port: [
    ...host(),
    { path: "tls", label: "Complete a TLS handshake", kind: "bool" },
  ],
  ping: [
    { path: "hostname", label: "Host name or address", required: true },
    { path: "pingCount", label: "Echoes", kind: "number", placeholder: "1" },
    {
      path: "packetSize",
      label: "Packet size (bytes)",
      kind: "number",
      placeholder: "56",
    },
    {
      path: "pingPerRequestTimeoutMs",
      label: "Wait per echo (ms)",
      kind: "number",
      placeholder: "2000",
    },
  ],
  dns: [
    {
      path: "hostname",
      label: "Name to resolve",
      required: true,
      placeholder: "example.org",
    },
    {
      path: "dnsResolveType",
      label: "Record type",
      kind: "select",
      options: [
        "A",
        "AAAA",
        "CAA",
        "CNAME",
        "MX",
        "NS",
        "PTR",
        "SOA",
        "SRV",
        "TXT",
      ].map((t) => [t, t]),
    },
    {
      path: "dnsResolveServer",
      label: "Resolver",
      placeholder: "1.1.1.1",
      hint: "Empty uses the server's own resolver.",
    },
    { path: "port", label: "Resolver port", kind: "number", placeholder: "53" },
  ],
  smtp: [
    ...host("25"),
    {
      path: "smtpSecurity",
      label: "Security",
      kind: "select",
      options: [
        ["none", "None"],
        ["starttls", "STARTTLS"],
        ["tls", "TLS"],
      ],
    },
  ],
  "sip-options": [
    ...host("5060"),
    {
      path: "sipTransport",
      label: "Transport",
      kind: "select",
      options: [
        ["udp", "UDP"],
        ["tcp", "TCP"],
        ["tls", "TLS"],
      ],
    },
  ],
  snmp: [
    ...host("161"),
    {
      path: "snmp.version",
      label: "Version",
      kind: "select",
      options: [
        ["2c", "v2c"],
        ["1", "v1"],
        ["3", "v3"],
      ],
    },
    {
      path: "snmp.oid",
      label: "OID",
      required: true,
      placeholder: "1.3.6.1.2.1.1.3.0",
    },
    {
      path: "snmp.community",
      label: "Community",
      kind: "secret",
      placeholder: "public",
    },
    { path: "snmp.username", label: "v3 user" },
    {
      path: "snmp.authProtocol",
      label: "v3 authentication",
      kind: "select",
      options: [
        ["", "None"],
        ["md5", "MD5"],
        ["sha", "SHA"],
        ["sha256", "SHA-256"],
      ],
    },
    { path: "snmp.authKey", label: "v3 authentication key", kind: "secret" },
    {
      path: "snmp.privProtocol",
      label: "v3 privacy",
      kind: "select",
      options: [
        ["", "None"],
        ["des", "DES"],
        ["aes", "AES"],
      ],
    },
    { path: "snmp.privKey", label: "v3 privacy key", kind: "secret" },
    {
      path: "jsonOperator",
      label: "Compare with",
      kind: "select",
      options: [
        ["==", "equals"],
        ["!=", "differs from"],
        ["<", "less than"],
        [">", "more than"],
        ["contains", "contains"],
      ],
    },
    { path: "expectedValue", label: "Expected value", hint: "Optional." },
  ],
  radius: [
    ...host("1812"),
    { path: "radius.username", label: "User name", required: true },
    { path: "radius.password", label: "Password", kind: "secret" },
    { path: "radius.secret", label: "Shared secret", kind: "secret" },
    { path: "radius.calledStationId", label: "Called-Station-Id" },
    { path: "radius.callingStationId", label: "Calling-Station-Id" },
  ],
  ntp: [
    ...host("123"),
    {
      path: "ntpStratumThreshold",
      label: "Highest stratum",
      kind: "number",
      hint: "0 does not check.",
    },
    {
      path: "ntpTimeOffsetThresholdMs",
      label: "Largest offset (ms)",
      kind: "number",
    },
  ],
  sftp: [
    ...host("22"),
    { path: "sftpPath", label: "Path", placeholder: "/srv/data" },
    { path: "ssh.username", label: "User name", required: true },
    {
      path: "ssh.authMethod",
      label: "Sign in with",
      kind: "select",
      options: [
        ["password", "Password"],
        ["key", "Private key"],
      ],
    },
    { path: "ssh.password", label: "Password", kind: "secret" },
    { path: "ssh.privateKey", label: "Private key", kind: "secret" },
    { path: "ssh.passphrase", label: "Key passphrase", kind: "secret" },
    {
      path: "ssh.hostKey",
      label: "Host key",
      hint: "Optional, authorized_keys format; without it any key is accepted and its fingerprint shown.",
    },
  ],
  globalping: [
    {
      path: "globalping.measurement",
      label: "Measurement",
      kind: "select",
      options: [
        ["ping", "Ping"],
        ["http", "HTTP"],
        ["dns", "DNS"],
      ],
    },
    { path: "url", label: "URL (HTTP)" },
    { path: "hostname", label: "Host (ping, DNS)" },
    {
      path: "globalping.locations",
      label: "Locations",
      kind: "list",
      placeholder: "Europe, US, AS13335",
    },
    {
      path: "globalping.limit",
      label: "Probes",
      kind: "number",
      placeholder: "3",
    },
    {
      path: "globalping.token",
      label: "API token",
      kind: "secret",
      hint: "Optional; raises Globalping's limits.",
    },
  ],
  postgres: [conn("postgres://user:password@db:5432/app"), query],
  mysql: [conn("mysql://user:password@db:3306/app"), query],
  sqlserver: [
    conn("Server=db;Database=app;User Id=sa;Password=…;Encrypt=true"),
    query,
  ],
  oracledb: [conn("oracle://user:password@db:1521/service"), query],
  mongodb: [
    conn("mongodb://user:password@db:27017/admin"),
    {
      path: "databaseQuery",
      label: "Command",
      kind: "code",
      placeholder: '{"ping": 1}',
    },
    { path: "jsonQuery", label: "JSONata on the result", kind: "code" },
    { path: "expectedValue", label: "Expected value" },
  ],
  redis: [conn("redis://:password@cache:6379/0")],
  "kafka-producer": [
    {
      path: "kafka.brokers",
      label: "Brokers",
      kind: "list",
      required: true,
      placeholder: "kafka-1:9092, kafka-2:9092",
    },
    { path: "kafka.topic", label: "Topic", required: true },
    {
      path: "kafka.message",
      label: "Message",
      hint: "Default: a small JSON heartbeat.",
    },
    { path: "kafka.ssl", label: "TLS", kind: "bool" },
    {
      path: "kafka.allowAutoTopicCreation",
      label: "Create the topic if missing",
      kind: "bool",
    },
    {
      path: "kafka.saslMechanism",
      label: "SASL",
      kind: "select",
      options: [
        ["", "None"],
        ["plain", "PLAIN"],
        ["scram-sha-256", "SCRAM-SHA-256"],
        ["scram-sha-512", "SCRAM-SHA-512"],
      ],
    },
    { path: "kafka.saslUsername", label: "SASL user" },
    { path: "kafka.saslPassword", label: "SASL password", kind: "secret" },
  ],
  mqtt: [
    {
      path: "url",
      label: "Broker",
      placeholder: "mqtts://broker.example.org:8883",
      required: true,
    },
    { path: "mqtt.topic", label: "Topic", required: true },
    {
      path: "mqtt.checkType",
      label: "Check",
      kind: "select",
      options: [
        ["keyword", "Message contains"],
        ["json-query", "JSONata query"],
      ],
    },
    { path: "mqtt.successMessage", label: "Expected text" },
    { path: "jsonQuery", label: "JSONata expression", kind: "code" },
    { path: "expectedValue", label: "Expected value" },
    { path: "mqtt.username", label: "User name" },
    { path: "mqtt.password", label: "Password", kind: "secret" },
    { path: "mqtt.websocketPath", label: "WebSocket path" },
  ],
  rabbitmq: [
    {
      path: "rabbitmq.nodes",
      label: "Management URLs",
      kind: "list",
      required: true,
      placeholder: "https://rabbit-1:15672",
    },
    { path: "rabbitmq.username", label: "User name", required: true },
    { path: "rabbitmq.password", label: "Password", kind: "secret" },
  ],
  "grpc-keyword": [
    {
      path: "grpc.url",
      label: "Address",
      required: true,
      placeholder: "api.example.org:443",
    },
    { path: "grpc.tls", label: "TLS", kind: "bool" },
    {
      path: "grpc.serviceName",
      label: "Service",
      placeholder: "Empty checks the whole server's health",
    },
    {
      path: "grpc.method",
      label: "Method",
      hint: "Empty uses the standard health check.",
    },
    {
      path: "grpc.body",
      label: "Request",
      kind: "secret",
      hint: "Protobuf JSON (needs server reflection) or base64:<bytes>.",
    },
    { path: "keyword", label: "Keyword in the reply" },
    {
      path: "invertKeyword",
      label: "Up when the keyword is missing",
      kind: "bool",
    },
  ],
  gamedig: [
    {
      path: "game",
      label: "Game ID",
      required: true,
      placeholder: "minecraft",
      hint: "GameDig's ID, such as minecraft, csgo, valheim or rust.",
    },
    ...host(),
    {
      path: "gamedigGivenPortOnly",
      label: "Query the given port only",
      kind: "bool",
    },
  ],
  steam: [
    ...host("27015"),
    {
      path: "steamApiKey",
      label: "Steam Web API key",
      kind: "secret",
      hint: "Optional; queries Steam's server list instead of the server.",
    },
  ],
  "system-service": [
    {
      path: "serviceName",
      label: "Service",
      required: true,
      placeholder: "nginx",
    },
  ],
  pm2: [{ path: "serviceName", label: "Process name", required: true }],
  "tailscale-ping": [
    { path: "tailscaleHost", label: "Tailscale peer", required: true },
  ],
  push: [],
  group: [],
  manual: [],
};

// Types that read certificates and can follow redirects.
export const webTypes = ["http", "keyword", "json-query"];

export function getPath(o: Record<string, any>, path: string): any {
  return path
    .split(".")
    .reduce<any>((v, k) => (v == null ? undefined : v[k]), o);
}

export function setPath(o: Record<string, any>, path: string, value: unknown) {
  const keys = path.split(".");
  const out = { ...o };
  let cur: Record<string, any> = out;
  keys.slice(0, -1).forEach((k) => {
    cur[k] = { ...(cur[k] ?? {}) };
    cur = cur[k];
  });
  const last = keys[keys.length - 1];
  if (value === "" || value === undefined || value === false) delete cur[last];
  else cur[last] = value;
  return out;
}

// Monitor pages are #monitor/<id>/<tab>; a new one is #monitor/new.
export function monitorFromLocation(): { id: string; tab: string } | null {
  if (!location.hash.startsWith("#monitor/")) return null;
  const [, id, tab] = location.hash.slice(1).split("/").map(decodeURIComponent);
  return id ? { id, tab: tab || "overview" } : null;
}

export const monitorHash = (id: string, tab = "overview") =>
  "#monitor/" + encodeURIComponent(id) + (tab === "overview" ? "" : "/" + tab);

// Status pages: what visitors see at /status/<slug>.
// integrity is the script's SRI hash, required for a self-hosted server.
export type Analytics = {
  provider: string;
  id: string;
  url: string;
  integrity?: string;
};

export type PageOptions = {
  showTags: boolean;
  showPoweredBy: boolean;
  showCertExpiry: boolean;
  // 0 never reloads; otherwise 20 seconds to 24 hours.
  refreshSeconds: number;
  noindex: boolean;
  externalImages: boolean;
  incidentDays: number;
  embed: boolean;
  analytics: Analytics | null;
  // showDetails shows checks' own messages; off, failures read as generic
  // words such as "timed out".
  showDetails: boolean;
  // slos are the public SLOs the page shows, in order.
  slos?: string[];
};

export type PageMonitor = {
  monitorId: string;
  displayName: string;
  showUrl: boolean;
};

export type PageGroup = { id: string; name: string; monitors: PageMonitor[] };

export type Asset = {
  id: string;
  name: string;
  contentType: string;
  size: number;
};

export type StatusPage = {
  id: string;
  name: string;
  slug: string;
  title: string;
  description: string;
  footer: string;
  logo: string | null;
  theme: "auto" | "dark" | "light";
  published: boolean;
  options: PageOptions;
  css: string;
  groups: PageGroup[];
  monitorCount?: number;
  assets: Asset[];
  version: number;
  updatedAt: string;
};

export type PageInput = Omit<StatusPage, "id" | "assets" | "updatedAt">;

// Status pages are #page/<id>; a new one is #page/new. A page's design
// editor is #page/<id>/design.
export function pageRouteFromLocation(): string | null {
  if (!location.hash.startsWith("#page/")) return null;
  try {
    return decodeURIComponent(location.hash.slice(6).split("/")[0]) || null;
  } catch {
    return null;
  }
}

export type PageView = "edit" | "design";

export function pageViewFromLocation(): PageView {
  const id = pageRouteFromLocation();
  return id && id !== "new" && location.hash.slice(6).split("/")[1] === "design"
    ? "design"
    : "edit";
}

export const pageHash = (id: string, view: PageView = "edit") =>
  "#page/" + encodeURIComponent(id) + (view === "design" ? "/design" : "");

export const publicPath = (slug: string) => "/status/" + slug;

// Custom domains: names a status page answers on, besides /status/<slug>.
export type DomainTls = "acme" | "internal" | "proxy";

export const domainTlsLabel: Record<DomainTls, string> = {
  acme: "Automatic certificate (Let's Encrypt)",
  get internal() {
    return currentEdition().product + "'s own authority";
  },
  proxy: "My reverse proxy",
};

export type DomainState = "pending" | "verified" | "failed";

export type DnsAnswer = {
  a: string[];
  aaaa: string[];
  cname: string;
  error: string;
};

export type DomainCheck = {
  targets?: string[];
  dns: { system: DnsAnswer; cloudflare: DnsAnswer; google: DnsAnswer };
  pointsAtCore: boolean;
  proxied: "cloudflare" | "";
  routing: { ok: boolean; status: number; error: string; via: string };
  txt: { found: boolean; ok: boolean };
  advice: string[];
};

export type CertificateState =
  "waiting" | "valid" | "failed" | "proxy" | "internal" | "unavailable";

export type DomainCertificate = {
  mode: DomainTls;
  state: CertificateState;
  error: string;
  notAfter: string | null;
  issuer: string;
};

export type Domain = {
  id: string;
  hostname: string;
  // A <slug>.<base domain> name made for the page; not editable.
  auto: boolean;
  state: DomainState;
  tls: DomainTls;
  token: string;
  checkedAt: string | null;
  verifiedAt: string | null;
  check: DomainCheck | null;
  certificate: DomainCertificate | null;
};

export const txtRecordName = (hostname: string) =>
  "_wemanageit-status." + hostname;

// Incidents: told to a status page's visitors, with a timeline.
export type IncidentState =
  "investigating" | "identified" | "monitoring" | "resolved";

export type IncidentStyle =
  "info" | "warning" | "danger" | "primary" | "light" | "dark";

export type IncidentUpdate = {
  id: number;
  state: IncidentState;
  body: string;
  at: string;
  author: string;
};

export type Incident = {
  id: string;
  title: string;
  style: IncidentStyle;
  state: IncidentState;
  pinned: boolean;
  pageIds: string[];
  monitorIds: string[];
  startedAt: string;
  resolvedAt: string | null;
  updates: IncidentUpdate[];
  version: number;
  updatedAt: string;
};

export type IncidentInput = {
  title: string;
  style: IncidentStyle;
  state: IncidentState;
  pinned: boolean;
  pageIds: string[];
  monitorIds: string[];
  body: string;
  version: number;
};

export const incidentStates: IncidentState[] = [
  "investigating",
  "identified",
  "monitoring",
  "resolved",
];

export const incidentStateWord: Record<IncidentState, string> = {
  investigating: "Investigating",
  identified: "Identified",
  monitoring: "Monitoring",
  resolved: "Resolved",
};

export const incidentStateTone: Record<IncidentState, Tone> = {
  investigating: "warn",
  identified: "warn",
  monitoring: "warn",
  resolved: "good",
};

// Uptime Kuma's styles, in words, with the status tone the admin shows
// them in. The words always carry the meaning.
export const incidentStyles: {
  style: IncidentStyle;
  label: string;
  tone: Tone;
}[] = [
  { style: "warning", label: "Warning", tone: "warn" },
  { style: "danger", label: "Danger", tone: "bad" },
  { style: "info", label: "Information", tone: "neutral" },
  { style: "primary", label: "Primary", tone: "neutral" },
  { style: "light", label: "Light", tone: "neutral" },
  { style: "dark", label: "Dark", tone: "neutral" },
];

export const styleInfo = (s: string) =>
  incidentStyles.find((x) => x.style === s) ?? incidentStyles[0];

// pagesShowing lists the pages that show a monitor.
export const pagesShowing = (pages: StatusPage[], monitorId: string) =>
  pages
    .filter((p) =>
      p.groups.some((g) => g.monitors.some((m) => m.monitorId === monitorId)),
    )
    .map((p) => p.id);

// newId makes a group ID the server accepts.
export function newId(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto)
    return crypto.randomUUID();
  const h = Array.from({ length: 32 }, () =>
    Math.floor(Math.random() * 16).toString(16),
  ).join("");
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-4${h.slice(13, 16)}-a${h.slice(17, 20)}-${h.slice(20)}`;
}

// Docker socket hosts: Docker engines outside WeManageIt, read through a
// read-only socket proxy.
export type DockerStepState = "good" | "warning" | "bad" | "skipped";
export type DockerStep = {
  id: string;
  name: string;
  state: DockerStepState;
  message: string;
};
export type DockerCheck = {
  ok: boolean;
  steps: DockerStep[];
  version?: string;
  apiVersion?: string;
  containers: number;
  public: boolean;
};
export type DockerHost = {
  id: string;
  name: string;
  url: string;
  hasCertificate: boolean;
  hasKey: boolean;
  hasCa: boolean;
  public: boolean;
  plain: boolean;
  checkedAt: string | null;
  check: DockerCheck | null;
  monitors: number;
  version: number;
};
export type DockerHostInput = {
  name: string;
  url: string;
  certificate: string;
  key: string;
  ca: string;
  clear: ("certificate" | "key" | "ca")[];
  version: number;
};

export const stepTone: Record<DockerStepState, Tone> = {
  good: "good",
  warning: "warn",
  bad: "bad",
  skipped: "neutral",
};

// checkSummary is a test result in a few words.
export function checkSummary(c: DockerCheck): { tone: Tone; text: string } {
  const bad = c.steps.filter((s) => s.state === "bad").length;
  const warn = c.steps.filter((s) => s.state === "warning").length;
  if (bad > 0)
    return {
      tone: "bad",
      text: bad === 1 ? "1 problem" : `${bad} problems`,
    };
  if (warn > 0)
    return {
      tone: "warn",
      text:
        warn === 1 ? "Passed with 1 warning" : `Passed with ${warn} warnings`,
    };
  return { tone: "good", text: "Read-only, all checks passed" };
}
// Uptime Kuma import (GET /api/uptime/imports/{id}).
export type ImportAction = "create" | "update" | "skip";
export type ImportItem = {
  key: string;
  kind:
    | "tag"
    | "proxy"
    | "notification"
    | "monitor"
    | "maintenance"
    | "page"
    | "incident"
    | "domain";
  name: string;
  detail: string;
  status: "new" | "exists" | "attention";
  action: ImportAction;
  actions: ImportAction[];
  reasons: string[];
  notes: string[];
  existingId?: string;
  result?: {
    status: "created" | "updated" | "skipped" | "attention" | "failed";
    message: string;
    id?: string;
  };
};
export type UptimeImport = {
  id: string;
  source: "backup" | "live" | "mariadb";
  address: string;
  kumaVersion: string;
  createdAt: string;
  createdBy: string;
  version: number;
  jobId: string;
  appliedAt: string | null;
  items: ImportItem[];
  dockerHosts: {
    id: string;
    name: string;
    daemon: string;
    environmentId: string;
    monitors: number;
  }[];
  targets: { id: string; name: string; kind: string }[];
  appriseUrl: string;
  historyDays: number;
  historyBeats: number;
  notes: string[];
};
export type UptimeImportSummary = {
  id: string;
  source: UptimeImport["source"];
  address: string;
  createdAt: string;
  createdBy: string;
  appliedAt: string | null;
  applied: number;
};
