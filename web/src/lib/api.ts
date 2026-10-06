export type User = {
  id: string;
  username: string;
  role: "admin" | "operator" | "viewer";
};
export type Environment = {
  id: string;
  name: string;
  endpoint: string;
  tags: string[];
  hasTLS: boolean;
  kind: "docker" | "kubernetes";
  connection?: {
    mode: "standard" | "async";
    checkinSeconds: number;
    snapshotAt: string | null;
    lastSeen: string;
    asleep: boolean;
  };
};
export type Health = {
  name: string;
  version: string;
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
};
export type TerminalRequest = {
  environmentId: string;
  target: "server" | "container";
  container?: string;
  name?: string;
};
export type Settings = {
  instanceName: string;
  refreshSeconds: number;
  allowContainerRemoval: boolean;
};
export type Stack = {
  id: string;
  environmentId: string;
  name: string;
  definition: string;
  updated: string;
  version: number;
  configuration: StackConfiguration;
};
export type StackConfiguration = {
  source: string;
  files: { name: string; content: string }[];
  hostFiles: string[];
  envFile: string;
  bindings: Record<string, string>;
  arguments: Record<string, string[]>;
  ignoredServices: string[];
};
export async function api<T = unknown>(
  path: string,
  method = "GET",
  body?: unknown,
): Promise<T> {
  const response = await fetch("/api" + path, {
    method,
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await response
    .json()
    .catch(() => ({ error: "The server returned an unreadable response" }));
  if (!response.ok) {
    if (response.status === 401 && !path.startsWith("/auth") && path !== "/me")
      window.dispatchEvent(new Event("session-expired"));
    throw new Error(data.error || "Request failed");
  }
  return data;
}
export const message = (error: unknown) =>
  error instanceof Error ? error.message : "Something went wrong";
