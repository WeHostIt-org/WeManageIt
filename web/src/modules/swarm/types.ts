// Shapes of the Docker Swarm API (internal/modules/swarm).
import type { Tone } from "../../components/workspace";

export type SwarmHealthState = "healthy" | "degraded" | "down" | "unknown";

export type Swarm = {
  id: string;
  name: string;
  description: string;
  clusterId: string;
  managers: { environmentId: string; name: string }[];
  health: SwarmHealthState;
  healthSummary: string;
  checkedAt: string | null;
  version: number;
  createdBy: string;
  createdAt: string;
};

export type SwarmHealth = {
  state: SwarmHealthState;
  summary: string;
  problems: string[];
  clusterId: string;
  via: string;
  managers: {
    environmentId: string;
    name: string;
    reachable: boolean;
    error?: string;
    nodeId?: string;
    leader: boolean;
  }[];
  nodes: {
    total: number;
    ready: number;
    down: number;
    drained: number;
    paused: number;
    managers: number;
    managersReachable: number;
  };
  quorum: boolean;
  services: number;
  servicesDegraded: number;
  tasks: { desired: number; running: number; completed: number };
  engineVersion: string;
  checkedAt: string;
};

export type SwarmNode = {
  id: string;
  hostname: string;
  role: "manager" | "worker";
  availability: "active" | "pause" | "drain";
  state: string;
  message: string;
  addr: string;
  leader: boolean;
  reachability?: string;
  managerAddr?: string;
  engineVersion: string;
  os: string;
  architecture: string;
  cpus: number;
  memory: number;
  labels: Record<string, string>;
  engineLabels: Record<string, string>;
  via: boolean;
  version: number;
};

export const healthTone: Record<SwarmHealthState, Tone> = {
  healthy: "good",
  degraded: "warn",
  down: "bad",
  unknown: "unknown",
};

export const healthWord: Record<SwarmHealthState, string> = {
  healthy: "Healthy",
  degraded: "Degraded",
  down: "Down",
  unknown: "Not checked",
};

// pairs reads key=value lines, as the network and volume forms do.
export function pairs(label: string, text: string) {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    const at = line.indexOf("=");
    if (at < 1) throw new Error(`Write ${label} as key=value: ${line}`);
    out[line.slice(0, at).trim()] = line.slice(at + 1).trim();
  }
  return out;
}

export const lines = (m: Record<string, string> | undefined) =>
  Object.entries(m ?? {})
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");
