import { useEffect, useState } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  CircleHelp,
  Wrench,
  XCircle,
} from "lucide-react";
import { api } from "../../lib/api";
import {
  criticalityLabels,
  healthLabels,
  type HealthState,
  type KindInfo,
  type Kinds,
  type Project,
} from "./types";
import { formatDateTime } from "../../lib/datetime";

// HealthBadge shows a state with its icon and word, never by colour alone
// (Graphite rule).
export function HealthBadge({
  state,
  atRisk,
}: {
  state: HealthState;
  atRisk?: boolean;
}) {
  const Icon = {
    down: XCircle,
    degraded: AlertTriangle,
    maintenance: Wrench,
    ok: CheckCircle2,
    unknown: CircleHelp,
  }[state];
  const tone = {
    down: "bad",
    degraded: "warn",
    maintenance: "neutral",
    ok: "good",
    unknown: "neutral",
  }[state];
  return (
    <span className={"inv-health " + tone}>
      <Icon size={14} aria-hidden="true" />
      {healthLabels[state]}
      {atRisk && state !== "down" && (
        <span className="inv-risk" title="Something it relies on is down">
          · at risk
        </span>
      )}
    </span>
  );
}

// CriticalityBadge shows a criticality, and where an effective one comes
// from when it differs from the asset's own.
export function CriticalityBadge({
  own,
  effective,
}: {
  own: number;
  effective: number;
}) {
  if (!effective && !own) return <span className="muted">—</span>;
  const shown = effective || own;
  return (
    <span
      className={"inv-crit c" + shown}
      title={
        own && own !== effective
          ? `Set to ${criticalityLabels[own]}; effectively ${criticalityLabels[shown]} through what depends on it`
          : !own
            ? `Effectively ${criticalityLabels[shown]} through what depends on it`
            : undefined
      }
    >
      {shown} · {criticalityLabels[shown]}
      {own !== effective && own > 0 && (
        <span className="muted"> (set {own})</span>
      )}
    </span>
  );
}

// useKinds loads the kind catalog once per page.
let kindsCache: Promise<Kinds> | null = null;
export function useKinds() {
  const [kinds, setKinds] = useState<Kinds | null>(null);
  useEffect(() => {
    kindsCache ??= api<Kinds>("/inventory/kinds").catch((e) => {
      kindsCache = null;
      throw e;
    });
    kindsCache.then(setKinds).catch(() => setKinds(null));
  }, []);
  return kinds;
}

export function kindLabel(kinds: Kinds | null, kind: string) {
  return kinds?.kinds.find((k) => k.kind === kind)?.label ?? kind;
}

export function kindInfo(kinds: Kinds | null, kind: string): KindInfo | null {
  return kinds?.kinds.find((k) => k.kind === kind) ?? null;
}

// useGroups lists the IAM groups the person may see, for owner pickers;
// people who may not list groups get an empty list.
export function useGroups() {
  const [groups, setGroups] = useState<{ id: string; name: string }[]>([]);
  useEffect(() => {
    api<{ id: string; name: string }[]>("/iam/groups")
      .then(setGroups)
      .catch(() => setGroups([]));
  }, []);
  return groups;
}

export function useProjects(key: unknown = 0) {
  const [projects, setProjects] = useState<Project[]>([]);
  useEffect(() => {
    api<Project[]>("/inventory/projects")
      .then(setProjects)
      .catch(() => setProjects([]));
  }, [key]);
  return projects;
}

export const stages = ["production", "staging", "development", "test"];
export const lifecycles = [
  "planned",
  "ordered",
  "in-stock",
  "deployed",
  "maintenance",
  "retired",
  "disposed",
];

export function when(iso: string | null | undefined) {
  if (!iso) return "—";
  const d = new Date(iso);
  return isNaN(d.getTime()) ? "—" : formatDateTime(d);
}

// download saves an export through the API (it is audited there).
export async function download(path: string, filename: string) {
  const response = await fetch("/api" + path, { credentials: "same-origin" });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw new Error(data.error || "Export failed");
  }
  const blob = await response.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
