import type { MonitoredServer } from "../../lib/api";
import { pageHash } from "../../lib/workspaces";
import { toLocation } from "../jobs/filters";

// GET /api/infrastructure/overview (internal/modules/monitoring/overview.go).
export type AgentState = {
  online: boolean;
  lastSeen: string;
  mode: string;
  approved: boolean;
  revoked: boolean;
};
export type InfrastructureServer = MonitoredServer & {
  kind: string;
  agent: AgentState | null;
};
export type InfrastructureItem = {
  id: string;
  source: "alert" | "threshold" | "agent" | "image-updates" | "deployment";
  category: string;
  level: "critical" | "warning" | "info";
  title: string;
  detail: string;
  environmentId: string;
  environment: string;
  resourceKind: string;
  resourceId: string;
  resourceName: string;
  page: string;
  jobId?: string;
  incident: { number: number; title: string; state: string } | null;
  at: string;
};
export type InfrastructureOverview = {
  generatedAt: string;
  liveSeconds: number;
  intervalSeconds: number;
  counts: {
    servers: number;
    online: number;
    offline: number;
    critical: number;
    warnings: number;
    firing: number;
    imageUpdates: number;
    failedDeployments: number;
  };
  servers: InfrastructureServer[];
  items: InfrastructureItem[];
  unavailable: string[];
};

const part = encodeURIComponent;

/** Where an item is handled. Executions is for administrators; others
 * review a failed deployment on its Stack. */
export function itemHref(i: InfrastructureItem, admin: boolean) {
  switch (i.source) {
    case "threshold":
      return pageHash("Monitoring");
    case "image-updates":
      return pageHash("Image updates");
    case "deployment":
      if (admin && i.jobId) return toLocation("", i.jobId);
      if (i.resourceKind === "stack") return "#stack/" + part(i.resourceId);
      return "#server/" + part(i.environmentId);
  }
  switch (i.resourceKind) {
    case "stack":
      return "#stack/" + part(i.resourceId);
    case "container": {
      if (i.category === "Kubernetes") return pageHash("Kubernetes");
      const name = i.resourceId.slice(i.environmentId.length + 1);
      return name
        ? "#container/" + part(i.environmentId) + "/" + part(name)
        : pageHash("Containers");
    }
    case "swarm":
      return pageHash("Docker Swarm");
  }
  return i.environmentId
    ? "#server/" + part(i.environmentId)
    : pageHash("Servers");
}

export type Health = {
  tone: "good" | "warn" | "bad" | "neutral";
  label: string;
};

/** A Server card's badge: offline agents first, then threshold alerts. */
export function serverHealth(s: InfrastructureServer): Health {
  if (s.agent && s.agent.revoked) return { tone: "neutral", label: "Revoked" };
  if (s.agent && !s.agent.approved)
    return { tone: "neutral", label: "Waiting for approval" };
  if (s.agent && !s.agent.online) return { tone: "bad", label: "Offline" };
  if (s.alerts.some((a) => a.level === "critical"))
    return { tone: "bad", label: "Critical" };
  if (s.alerts.length) return { tone: "warn", label: "Warning" };
  if (s.kind === "kubernetes") return { tone: "neutral", label: "Cluster" };
  if (!s.supported) return { tone: "neutral", label: "Direct connection" };
  if (!s.latest) return { tone: "neutral", label: "No data" };
  return { tone: "good", label: "Healthy" };
}

export type Filter = "all" | "attention" | "offline";

/** The Servers a filter shows, keeping the server's order (by name). */
export function filterServers(list: InfrastructureServer[], f: Filter) {
  if (f === "offline")
    return list.filter((s) => serverHealth(s).label === "Offline");
  if (f === "attention")
    return list.filter((s) => ["bad", "warn"].includes(serverHealth(s).tone));
  return list;
}

/** "4s ago", "3 min ago": how fresh a sample is, to the second. */
export function freshness(at: string, now: number) {
  const s = Math.max(0, Math.round((now - new Date(at).getTime()) / 1000));
  if (s < 60) return s + "s ago";
  if (s < 3600) return Math.floor(s / 60) + " min ago";
  if (s < 86400) return Math.floor(s / 3600) + " h ago";
  return Math.floor(s / 86400) + " d ago";
}
