import { trackRequest } from "./loading";
import type { QuickAccessList } from "./quickaccess";
export type User = {
  id: string;
  username: string;
  role: "admin" | "operator" | "viewer";
  // The name to show; the username when empty.
  displayName?: string;
  // kind is person, service, guest or share; a Share User's home is the
  // File Share page (/files/).
  kind?: string;
  home?: string;
  // What the person sees: hidden sections, locks and the collapsed
  // sidebar (lib/sections.ts).
  sections?: {
    hidden: string[];
    sidebarCollapsed: boolean;
    grouped?: Record<string, boolean>;
    locks: Record<
      string,
      {
        mode: "shown" | "hidden";
        source: string;
        name?: string;
        conflict?: boolean;
      }
    >;
  };
  // Their Quick Access favourites (lib/quickaccess.ts).
  quickAccess?: QuickAccessList;
};
export type Environment = {
  id: string;
  name: string;
  endpoint: string;
  tags: string[];
  hasTLS: boolean;
  kind: "docker" | "kubernetes";
  security: Security;
  connection?: {
    mode: "standard" | "async";
    checkinSeconds: number;
    snapshotAt: string | null;
    lastSeen: string;
    asleep: boolean;
    /** The agent runs as a Windows service. */
    windows: boolean;
  };
};
// Security restricts what may run on a Docker environment.
export type Security = {
  denyBindMounts: boolean;
  denyPrivileged: boolean;
  denyHostNamespaces: boolean;
  denyDevices: boolean;
  denyCapabilities: boolean;
  denyTerminals: boolean;
  denyHostShells?: boolean;
  denyTeleport?: boolean;
};
export type Health = {
  name: string;
  version: string;
  // engine is Docker or Podman, with its Docker API version.
  engine?: string;
  apiVersion?: string;
  os: string;
  cpus: number;
  memory: number;
  containers: number;
  running: number;
};
export type HostDetails = {
  hostname: string;
  operatingSystem: string;
  osType: string;
  kernel: string;
  architecture: string;
  cpus: number;
  memory: number;
  engine: string;
  engineVersion: string;
  apiVersion: string;
  storageDriver: string;
  driverStatus: string[][];
  loggingDriver: string;
  cgroupDriver: string;
  cgroupVersion: string;
  rootDir: string;
  defaultRuntime: string;
  runtimes: string[];
  securityOptions: string[];
  containers: number;
  images: number;
  plugins: {
    volume: string[];
    network: string[];
    log: string[];
    authorization: string[];
    managed: { name: string; enabled: boolean; types: string[] }[];
  };
  management: { enabled: boolean; available: boolean; reason: string };
  // engineError says why the engine gave no details (no Docker, say).
  engineError?: string;
  // status is read from the host while host management is on.
  status: {
    uptimeSeconds: number;
    bootTime: string;
    runningKernel: string;
    rebootRequired: boolean;
    rebootReasons: string[];
    rebootPackages: string[];
  } | null;
};
export type Thresholds = {
  cpuWarning: number;
  cpuCritical: number;
  memoryWarning: number;
  memoryCritical: number;
  diskWarning: number;
  diskCritical: number;
};
export type MonitoringAlert = {
  id: number;
  environmentId: string;
  environment: string;
  resource: "cpu" | "memory" | "disk";
  level: "warning" | "critical";
  value: number;
  threshold: number;
  startedAt: string;
  resolvedAt: string | null;
};
export type MonitoredServer = {
  environmentId: string;
  name: string;
  tags: string[];
  supported: boolean;
  latest: {
    at: string;
    cpu: number;
    memoryUsed: number;
    memoryTotal: number;
    diskUsed: number;
    diskTotal: number;
    disks: {
      mount: string;
      device: string;
      fsType: string;
      total: number;
      used: number;
    }[];
  } | null;
  lastAttempt: string | null;
  lastError: string;
  thresholds: Thresholds;
  alerts: MonitoringAlert[];
};
export type MetricHistory = {
  range: string;
  bucketSeconds: number;
  series: {
    environmentId: string;
    points: { at: string; cpu: number; memory: number; disk: number | null }[];
  }[];
};
export type MonitoringSettings = {
  intervalSeconds: number;
  retentionDays: number;
};
export type PCIDevice = {
  address: string;
  class: string;
  className: string;
  vendorId: string;
  deviceId: string;
  vendorName: string;
  deviceName: string;
  driver: string;
};
export type Disk = {
  name: string;
  path: string;
  sizeBytes: number;
  model: string;
  vendor: string;
  serial: string;
  transport: string;
  rotational: boolean;
  removable: boolean;
  partitions: { name: string; sizeBytes: number }[];
};
export type HostEntry = {
  name: string;
  type: "directory" | "file" | "symlink" | "other";
  size: number;
  mode: string;
  modified: string;
  target?: string;
};
export type HostListing = {
  path: string;
  entries: HostEntry[];
  truncated: boolean;
};
export type HostFile = {
  path: string;
  name: string;
  size: number;
  modified: string;
  content: string;
};
export type Container = {
  Id: string;
  Names: string[];
  Image: string;
  State: string;
  Status: string;
  Ports: { PublicPort?: number; PrivatePort: number; Type: string }[];
  Labels: Record<string, string>;
  Created?: number;
  // ManagedBy is set when a Stack, an unmanaged Compose project, Swarm or
  // Kubernetes owns the container, so WeManageIt will not remove it alone.
  ManagedBy?: ContainerManager;
  // Origin is set when another tool's labels mark the container; it is
  // managed here, with a warning.
  Origin?: ContainerOrigin;
};
export type ContainerManager = {
  kind: "stack" | "compose" | "swarm" | "kubernetes";
  name?: string;
  reason: string;
};
// ContainerOrigin names another tool (Komodo, Portainer, Coolify) whose
// labels a container still carries.
export type ContainerOrigin = {
  tool: string;
  // project is its Compose project when that is not a Stack yet.
  project?: string;
  warning: string;
};
// TakeOverPlan is what taking over a running Compose project does.
export type TakeOverPlan = {
  project: string;
  tool?: string;
  stackId?: string;
  services: number;
  containers: number;
  hostFiles: string[];
  hostEnvFiles: string[];
  workingDirectory: string;
  ready: boolean;
  reason?: string;
  warning?: string;
};
// ContainerRemoval previews what removing a container does.
export type ContainerRemoval = {
  id: string;
  name: string;
  image: string;
  server: string;
  state: string;
  running: boolean;
  stopTimeout: number;
  allowed: boolean;
  managedBy?: ContainerManager;
  origin?: ContainerOrigin;
  volumes: { name: string; destination: string; anonymous: boolean }[];
};
export type TerminalRequest = {
  environmentId: string;
  target: "server" | "container";
  container?: string;
  name?: string;
  // via teleport opens a Server terminal through Teleport's proxy as login;
  // as is user (the signed-in person, the default) or wemanageit. Without
  // via, login opens an SSH Login as this Unix user (step-ca add-on).
  via?: "teleport";
  login?: string;
  as?: "user" | "wemanageit";
  // connectionId launches a Remote Access connection on its own server.
  connectionId?: string;
};
export type Role = "viewer" | "operator" | "admin";
export type Settings = {
  instanceName: string;
  refreshSeconds: number;
  allowContainerRemoval: boolean;
  logsRole?: Role;
  inspectRole?: Role;
  maskEnvironment?: boolean;
  // The most Quick Access entries one person may keep; 0 or absent is 100.
  quickAccessLimit?: number;
  // The workspace switcher of people who did not choose: new or classic.
  switcher?: string;
  // The background health check (lib/healthpoll.ts), in seconds: how long
  // one environment may take (0 or absent is 5), and the wait before an
  // unreachable one is tried again (30), doubling up to the longest (300).
  healthTimeoutSeconds?: number;
  healthRetrySeconds?: number;
  healthRetryMaxSeconds?: number;
};
const ranks: Record<Role, number> = { viewer: 1, operator: 2, admin: 3 };
// allows reports whether a role is at least the minimum.
export const allows = (role: Role, minimum: Role = "admin") =>
  ranks[role] >= ranks[minimum];
export type Stack = {
  id: string;
  environmentId: string;
  name: string;
  definition: string;
  updated: string;
  version: number;
  configuration: StackConfiguration;
  services?: { name: string; image: string; build?: boolean }[];
  gitCommit?: string;
  gitLatest?: string;
  webhookSecret?: boolean;
  // relocatable is set when the Stack runs outside its Server's projects
  // directory; keptDirectories are the ones it was moved out of.
  relocatable?: boolean;
  keptDirectories?: { path: string; movedAt: string; to: string }[];
};
// RelocatePreview is what Relocate Stack would do, blockers included.
export type RelocateMount = {
  kind: string;
  source: string;
  services: string[];
};
export type RelocatePreview = {
  source: string;
  destination: string;
  sizeBytes: number;
  files: number;
  // freeBytes is -1 when the Server could not tell.
  freeBytes: number;
  downtimeSeconds: number;
  containers: { id: string; name: string; service: string; running: boolean }[];
  moves: RelocateMount[];
  stays: RelocateMount[];
  blockers: string[];
  warnings: string[];
};
export type StackGitSource = {
  repositoryId: string;
  branch: string;
  commit: string;
  runDirectory: string;
  filePaths: string[];
  reclone: boolean;
};
export type StackConfiguration = {
  // "editor", "host" or "git".
  source: string;
  files: { name: string; content: string }[];
  hostFiles: string[];
  envFile: string;
  bindings: Record<string, string>;
  // deliveries are the bindings containers read from a file, by variable.
  deliveries?: Record<string, "file" | "memory">;
  // secretOwner is the user:group that owns the files in memory.
  secretOwner?: string;
  arguments: Record<string, string[]>;
  ignoredServices: string[];
  git?: StackGitSource;
  envFilePath?: string;
  additionalEnvFiles?: { path: string; track: boolean }[];
  links?: { label: string; url: string }[];
  prePull?: boolean;
  preBuild?: boolean;
  destroyBeforeDeploy?: boolean;
  webhook?: { enabled: boolean; auth: string; forceDeploy: boolean };
  // workingDirectory is where an adopted Git Stack, or a Stack of host
  // files taken over in place, runs on its Server.
  workingDirectory?: string;
  // hostEnvFiles are env files on the Server a Stack of host files reads.
  hostEnvFiles?: string[];
  // commands choose per action between Compose and the Stack's own script.
  commands?: Partial<Record<StackCommandAction, StackCommand>>;
};
export type StackCommandAction = "deploy" | "update" | "pull" | "stop" | "down";
// StackCommand is how one action of a Stack of host files runs: Compose
// (the default) or a command in its working directory, run without a shell.
export type StackCommand = {
  mode: "compose" | "script" | "";
  command?: string;
  env?: Record<string, string>;
  timeoutSeconds?: number;
};
// StackCommandDetection is what a Stack's working directory suggests.
export type StackCommandDetection = {
  directory: string;
  project?: string;
  suggestions: {
    action: StackCommandAction;
    command: string;
    file: string;
    note?: string;
  }[];
  error?: string;
};
export type ResourceKind =
  | "environment"
  | "stack"
  | "repository"
  | "checkout"
  | "build"
  | "builder"
  | "sync"
  | "automation"
  | "procedure"
  | "action"
  | "flow"
  | "schedule"
  | "registry"
  | "webhook";
export type ResourceLink = { title: string; url: string };
export type ResourceDetails = {
  description: string;
  tags: string[];
  links: ResourceLink[];
};
export type Resource = ResourceDetails & {
  kind: ResourceKind;
  id: string;
  name: string;
  context: string;
};
export type ResourcePage = {
  items: Resource[];
  total: number;
  offset: number;
  limit: number;
  kinds: Partial<Record<ResourceKind, number>>;
  tags: string[];
};
export type SearchResult = {
  kind: ResourceKind | "service" | "container" | "website";
  id: string;
  name: string;
  context: string;
  detail?: string;
  environmentId?: string;
  stackId?: string;
};
export type Summary = {
  environments: { total: number; docker: number; kubernetes: number };
  servers: {
    total: number;
    online: number;
    offline: number;
    asleep: number;
    revoked: number;
  };
  alerts: { open: number; critical: number };
  imageUpdates: { images: number; containers: number };
  executions?: {
    running: number;
    queued: number;
    failed: number;
    succeeded: number;
  };
  automation?: { total: number; failing: number; waiting: number };
  schedules?: { enabled: number; failed: number };
  certificates?: { expiring: number };
  backups?: { policies: number; attention: number; failing: number };
  generatedAt: string;
};
export type ContainerPage = {
  items: Container[];
  total: number;
  offset: number;
  limit: number;
  states: Record<string, number>;
};
// A step-up handler asks the person to confirm it's them, and resolves
// with a proof for the operation (empty when the session's assurance was
// raised instead), or null when they cancel. The app registers one.
type StepUp = (operation: string, reason: string) => Promise<string | null>;
let stepUp: StepUp | null = null;
export function onStepUp(handler: StepUp | null) {
  stepUp = handler;
}
/** confirmIdentity asks the person to confirm it's them now, raising the
 * session's assurance; it resolves false when they cancel. */
export async function confirmIdentity(reason: string) {
  if (!stepUp) return false;
  return (await stepUp("", reason)) !== null;
}
// ChangeRefused is a change a freeze window refused: 423 when blocked, 409
// when it needs an approved change request. decision says why and what may
// be done (docs/CHANGE-CALENDAR.md); retry runs the same request again,
// after an override or once a request is approved.
export class ChangeRefused extends Error {
  /** requestId names the refused request, when Core sent one. */
  requestId?: string;
  constructor(
    message: string,
    readonly status: number,
    readonly decision: unknown,
    readonly retry: () => Promise<unknown>,
  ) {
    super(message);
  }
}
/** The app shows a dialog for every refused change, wherever it started. */
export const changeRefusedEvent = "wmi-change-refused";
/** Core answers 503 with X-WMI-Maintenance while it updates its database. */
export const maintenanceEvent = "wmi-maintenance";
/** A request that started an execution, whose id is the event's detail: the
 * header follows it (modules/jobs/RunningExecutions.tsx). */
export const executionStartedEvent = "wmi-execution-started";
export async function api<T = unknown>(
  path: string,
  method = "GET",
  body?: unknown,
  proof = "",
): Promise<T> {
  return (await request<T>(path, method, body, proof)).data;
}

/** apiRead is a GET through api() that also returns the response headers,
 * for the page cache (lib/pagecache.ts), which reads the X-WMI-State-*
 * headers of a Server's cached state. signal gives the read up. */
export function apiRead<T = unknown>(path: string, signal?: AbortSignal) {
  return request<T>(path, "GET", undefined, "", false, signal);
}

/** apiFresh is a GET that reads past Core's performance cache, for
 * Refresh buttons: answers from other systems (Proxmox, registries, cloud
 * providers) are read live and the cache keeps the new answer
 * (docs/PERFORMANCE.md). */
export async function apiFresh<T = unknown>(path: string): Promise<T> {
  return (await request<T>(path, "GET", undefined, "", true)).data;
}

async function request<T>(
  path: string,
  method: string,
  body?: unknown,
  proof = "",
  fresh = false,
  signal?: AbortSignal,
): Promise<{ data: T; headers: Headers }> {
  // A Blob body (a file upload) is sent as it is; anything else as JSON.
  const raw = body instanceof Blob;
  const headers: Record<string, string> = {
    "Content-Type": raw ? "application/octet-stream" : "application/json",
    "X-WMI-Request": "1",
  };
  if (proof) headers["X-WMI-Step-Up"] = proof;
  if (fresh) headers["X-WMI-Refresh"] = "1";
  // The top bar and the clicked button show while this is in flight
  // (lib/loading.ts); background refreshes are left out there.
  // A step-up retry below is a request of its own.
  const settle = trackRequest();
  let response: Response;
  try {
    response = await fetch("/api" + path, {
      method,
      credentials: "same-origin",
      headers,
      body: body === undefined ? undefined : raw ? body : JSON.stringify(body),
      signal,
    });
  } catch (e) {
    settle();
    throw e;
  }
  // A body that isn't JSON comes from something in front of Core (a reverse
  // proxy's error page, a sign-in page) rather than Core; say which status.
  const data = await response.json().catch(() => ({
    error: `The server returned an unreadable response (HTTP ${response.status})${
      response.status >= 500
        ? "; a reverse proxy may have replaced Core's answer"
        : ""
    }`,
  }));
  settle();
  if (!response.ok) {
    // Core restarted into a database update; the app shows its progress.
    if (
      response.status === 503 &&
      response.headers.get("X-WMI-Maintenance") === "1"
    )
      window.dispatchEvent(new Event(maintenanceEvent));
    if (response.status === 401 && !path.startsWith("/auth") && path !== "/me")
      window.dispatchEvent(new Event("session-expired"));
    // Sensitive operations, and sessions below their role's assurance,
    // ask to confirm it's you; retry once with the proof.
    if (
      response.status === 403 &&
      data.stepUp &&
      stepUp &&
      !proof &&
      !path.startsWith("/me/step-up")
    ) {
      const next = await stepUp(data.operation || "", data.error || "");
      if (next !== null)
        return request<T>(path, method, body, next || "", fresh, signal);
    }
    const requestId = requestIdOf(data, response.headers);
    if (
      ((response.status === 423 && data.code === "frozen") ||
        (response.status === 409 && data.code === "approval-required")) &&
      data.decision
    ) {
      const refused = new ChangeRefused(
        data.error || "A freeze window holds this change",
        response.status,
        data.decision,
        () => api(path, method, body),
      );
      refused.requestId = requestId;
      window.dispatchEvent(
        new CustomEvent(changeRefusedEvent, { detail: refused }),
      );
      throw refused;
    }
    // The body stays on the error for callers that read structured
    // refusals, such as a 409 listing what still uses something.
    // 503 with Retry-After (and no maintenance) is a Server that has not
    // answered yet: Core goes on reading it (docs/CACHE.md).
    const retry =
      response.status === 503 &&
      response.headers.get("X-WMI-Maintenance") !== "1"
        ? Number(response.headers.get("Retry-After"))
        : NaN;
    throw Object.assign(new Error(data.error || "Request failed"), {
      status: response.status,
      body: data,
      requestId,
      ...(retry > 0 ? { retryAfter: retry } : {}),
    });
  }
  // Core answers accepted work with 202 and the execution's address.
  const execution =
    response.status === 202 &&
    /^\/api\/jobs\/([\w-]+)$/.exec(response.headers.get("Location") ?? "");
  if (execution)
    window.dispatchEvent(
      new CustomEvent(executionStartedEvent, { detail: execution[1] }),
    );
  return { data, headers: response.headers };
}

/** REQUEST_ID_HEADER is the response header in which Core names each
 * request; error bodies also carry it as request_id. */
export const REQUEST_ID_HEADER = "X-Request-ID";

/** requestIdOf reads a failed request's ID from its error body, falling
 * back to the response header; undefined from a Core that sends neither. */
export function requestIdOf(
  body: unknown,
  headers: { get(name: string): string | null },
): string | undefined {
  const fromBody =
    body && typeof body === "object"
      ? (body as { request_id?: unknown }).request_id
      : undefined;
  const id =
    typeof fromBody === "string" && fromBody
      ? fromBody
      : headers.get(REQUEST_ID_HEADER);
  // Only a plausible ID: short, without spaces or markup.
  return id && /^[\w.:-]{1,128}$/.test(id) ? id : undefined;
}

/** failure is the error for a refused request made with fetch() rather
 * than api(): it carries the request ID, so message() shows it. */
export function failure(
  text: string,
  body: unknown,
  headers: { get(name: string): string | null },
) {
  return Object.assign(new Error(text), {
    requestId: requestIdOf(body, headers),
  });
}

const requestIdSuffix = / \(Request ID: ([\w.:-]{1,128})\)$/;

/** message is the text to show for an error. An API error's request ID
 * is added as " (Request ID: <id>)", which ErrorBox shows apart, so
 * whoever reports the error can quote it. */
export const message = (error: unknown) => {
  if (!(error instanceof Error)) return "Something went wrong";
  const id = (error as { requestId?: unknown }).requestId;
  return typeof id === "string" && id && !requestIdSuffix.test(error.message)
    ? `${error.message} (Request ID: ${id})`
    : error.message;
};

/** splitRequestId separates the request ID message added from the text. */
export function splitRequestId(text: string): {
  text: string;
  requestId?: string;
} {
  const m = requestIdSuffix.exec(text);
  return m ? { text: text.slice(0, m.index), requestId: m[1] } : { text };
}
