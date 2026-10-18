// Types of the container and machine recovery API (docs/openapi.json,
// /api/backup-recovery/*).

export type RecoveryItem = {
  kind: "container" | "machine";
  name: string;
  host: string;
  policies: string[];
  points: number;
  latest: string;
  latestId: string;
  bytes: number;
  mode?: "filesystem" | "block";
  testStatus: string;
  testedAt: string | null;
};

export type RecoveryPoint = {
  id: string;
  snapshot: string;
  time: string;
  repository: string;
  repositoryId: string;
  policy: string;
  host: string;
  bytes: number;
  files: number;
  part: string;
  capture: string;
  image: boolean;
  held: boolean;
  testStatus: string;
  testedAt: string | null;
};

export type ContainerManifest = {
  name: string;
  host: string;
  capturedAt: string;
  image: string;
  imageId: string;
  repoDigests: string[];
  architecture: string;
  consistency: string;
  running: boolean;
  mounts: {
    type: string;
    name?: string;
    source: string;
    destination: string;
    readOnly: boolean;
    data: boolean;
    reason?: string;
  }[];
  networks: string[];
  compose?: { project: string; service: string; configFiles: string[] };
  imageFile?: string;
};

export type MachineManifest = {
  hostname: string;
  capturedAt: string;
  mode: "filesystem" | "block";
  boot: string;
  loader: string;
  kernel: string;
  os: string;
  disks: {
    path: string;
    size: number;
    model: string;
    serial: string;
    table: string;
    partitions: {
      path: string;
      number: number;
      size: number;
      fstype: string;
      mountpoint: string;
    }[];
  }[];
  mounts: { device: string; mountpoint: string; fstype: string }[];
  lvm: { name: string }[];
  unsupported: string[];
};

export type Manifest =
  | { kind: "container"; server: string; manifest: ContainerManifest }
  | { kind: "machine"; server: string; manifest: MachineManifest };

export type RecoveryDisk = {
  path: string;
  size: number;
  model: string;
  serial: string;
  partitions: string[];
  mounted: string[];
  removable: boolean;
};

export type ContainerPlan = {
  name: string;
  mode: string;
  image: { ref: string; action: "present" | "load" | "pull"; pull?: string };
  volumes: {
    original: string;
    name: string;
    destination: string;
    files: number;
    bytes: number;
  }[];
  binds: {
    source: string;
    destination: string;
    target: string;
    action: "restore" | "keep";
    files: number;
    bytes: number;
  }[];
  networks: { name: string; action: "join" | "create" }[];
  ports: string[];
  replaces?: string;
  conflicts: string[];
  warnings: string[];
  files: number;
  bytes: number;
};

export type MachinePlan = {
  hostname: string;
  mode: string;
  boot: string;
  erase: RecoveryDisk[];
  mapping: { original: string; size: number; target: string }[];
  steps: string[];
  conflicts: string[];
  warnings: string[];
};

export type RecoveryPlan = {
  id: string;
  kind: "container" | "machine";
  snapshotId: string;
  snapshot: string;
  time: string;
  repository: string;
  host: string;
  server: string;
  environmentId: string;
  container?: ContainerPlan;
  machine?: MachinePlan;
  digest: string;
  confirm: string;
  status: string;
  jobId: string;
  expiresAt: string;
  // result is the agent's once the plan ran: steps, and what a container
  // restore created before it stopped.
  result?: { steps?: string[]; created?: string[]; error?: string };
};
