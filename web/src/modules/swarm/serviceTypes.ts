import type { Tone } from "../../components/workspace";

export type ServiceMode =
  "replicated" | "global" | "replicated-job" | "global-job";

export type ServicePort = {
  target: number;
  published?: number;
  protocol: string;
  mode: string;
};

export type FileReference = {
  name: string;
  target?: string;
  uid?: string;
  gid?: string;
  mode?: string;
};

export type UpdatePolicy = {
  parallelism: number;
  delay?: string;
  failureAction?: string;
  monitor?: string;
  order?: string;
};

export type ServiceInput = {
  name: string;
  image: string;
  mode: ServiceMode;
  replicas?: number;
  command: string[];
  args: string[];
  env: string[];
  workdir: string;
  user: string;
  labels: Record<string, string>;
  containerLabels: Record<string, string>;
  ports: ServicePort[];
  networks: { target: string; aliases?: string[] }[];
  mounts: {
    type: string;
    source?: string;
    target: string;
    readOnly: boolean;
  }[];
  configs: FileReference[];
  secrets: FileReference[];
  placement: {
    constraints: string[];
    preferences: string[];
    maxReplicas: number;
  };
  resources: {
    cpuLimit: number;
    memoryLimit: number;
    cpuReservation: number;
    memoryReservation: number;
    pidsLimit: number;
  };
  restart: {
    condition: string;
    delay?: string;
    maxAttempts: number;
    window?: string;
  };
  update: UpdatePolicy;
  rollback: UpdatePolicy;
  version: number;
};

export type SwarmService = {
  id: string;
  name: string;
  image: string;
  mode: ServiceMode;
  replicas?: number;
  running: number;
  desired: number;
  completed: number;
  ports: ServicePort[];
  stack?: string;
  labels: Record<string, string>;
  updateState?: string;
  updateDetail?: string;
  rollback: boolean;
  version: number;
  createdAt: string;
  updatedAt: string;
};

export type SwarmTask = {
  id: string;
  serviceId: string;
  service: string;
  slot?: number;
  nodeId: string;
  node: string;
  desiredState: string;
  state: string;
  message: string;
  error?: string;
  containerId?: string;
  exitCode?: number;
  image: string;
  timestamp: string;
};

export type ServiceDetail = SwarmService & {
  input: ServiceInput;
  tasks: SwarmTask[];
};

export const modeWord: Record<ServiceMode, string> = {
  replicated: "Replicated",
  global: "Global",
  "replicated-job": "Replicated job",
  "global-job": "Global job",
};

// convergence says whether a service runs what it should, in words.
export function convergence(s: SwarmService): { tone: Tone; text: string } {
  if (s.updateState === "paused" || s.updateState === "rollback_paused")
    return { tone: "warn", text: "Update paused" };
  if (s.updateState === "updating" || s.updateState === "rollback_started")
    return {
      tone: "warn",
      text: `${s.updateState === "updating" ? "Updating" : "Rolling back"} · ${s.running}/${s.desired}`,
    };
  if (s.mode.endsWith("job"))
    return {
      tone: s.running > 0 ? "warn" : "neutral",
      text: s.running > 0 ? `${s.running} running` : `${s.completed} completed`,
    };
  if (s.desired === 0) return { tone: "neutral", text: "Scaled to zero" };
  if (s.running >= s.desired)
    return { tone: "good", text: `${s.running}/${s.desired} running` };
  if (s.running === 0) return { tone: "bad", text: `0/${s.desired} running` };
  return { tone: "warn", text: `${s.running}/${s.desired} running` };
}

export function taskTone(t: SwarmTask): Tone {
  if (t.state === "running") return "good";
  if (t.state === "complete" || t.state === "shutdown") return "neutral";
  if (["failed", "rejected", "orphaned"].includes(t.state)) return "bad";
  return "warn";
}

export const emptyInput = (): ServiceInput => ({
  name: "",
  image: "",
  mode: "replicated",
  replicas: 1,
  command: [],
  args: [],
  env: [],
  workdir: "",
  user: "",
  labels: {},
  containerLabels: {},
  ports: [],
  networks: [],
  mounts: [],
  configs: [],
  secrets: [],
  placement: { constraints: [], preferences: [], maxReplicas: 0 },
  resources: {
    cpuLimit: 0,
    memoryLimit: 0,
    cpuReservation: 0,
    memoryReservation: 0,
    pidsLimit: 0,
  },
  restart: { condition: "any", maxAttempts: 0 },
  update: { parallelism: 1, failureAction: "pause", order: "stop-first" },
  rollback: { parallelism: 1, failureAction: "pause", order: "stop-first" },
  version: 0,
});

export const ports = (list: ServicePort[]) =>
  list
    .map(
      (p) =>
        `${p.published ? p.published + "→" : ""}${p.target}/${p.protocol}${p.mode === "host" ? " (host)" : ""}`,
    )
    .join(", ");
