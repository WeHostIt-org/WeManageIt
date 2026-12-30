// What the Agent Library holds (docs/AGENT-LIBRARY.md), and a select to
// choose from it in script settings and Flow nodes.
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import type { Sandbox } from "../actions/SandboxFields";
import type { GraphEdge, GraphNode } from "../flows/builder/graph";

export type AgentConfig = {
  credential: string;
  parameters: Record<string, unknown>;
  tools: GraphNode[];
  // The agent itself is "agent" here.
  edges: GraphEdge[];
};
export type SavedAgent = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  version: number;
  config: AgentConfig;
  usedBy: { flowId: string; name: string }[];
  updatedAt: string;
  updatedBy: string;
};
export type SandboxTemplate = {
  id: string;
  name: string;
  description: string;
  image: string;
  environmentId: string;
  environment: string;
  timeoutSeconds: number;
  profile: Sandbox;
  version: number;
  updatedAt: string;
  updatedBy: string;
};
export type AgentVolume = {
  id: string;
  name: string;
  description: string;
  environmentId: string;
  environment: string;
  limitMb: number;
  copyTo: string;
  usedBytes: number | null;
  copiedAt: string | null;
  copyError: string;
  inUse?: string;
  lastUsed: string | null;
  version: number;
  updatedAt: string;
};

export type LibraryKind = "configurations" | "sandboxes" | "volumes";
type Kinds = {
  configurations: SavedAgent;
  sandboxes: SandboxTemplate;
  volumes: AgentVolume;
};

/** useLibrary keeps one list of a workspace's Agent Library up to date. */
export function useLibrary<K extends LibraryKind>(
  kind: K,
  workspaceId: string | undefined,
) {
  const [list, setList] = useState<Kinds[K][] | null>(null),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    if (!workspaceId) return;
    try {
      setList(
        await api<Kinds[K][]>(
          `/agent-library/${kind}?workspaceId=${encodeURIComponent(workspaceId)}`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [kind, workspaceId]);
  useEffect(() => {
    setList(null);
    void load();
  }, [load]);
  useLive(["api:/agent-library/" + kind], load);
  return { list, error, reload: load };
}

/** libraryParam names the list a Flow node's parameter chooses from. */
export const libraryParam: Record<string, LibraryKind> = {
  agentConfig: "configurations",
  sandboxTemplate: "sandboxes",
  agentVolume: "volumes",
};
const none: Record<LibraryKind, string> = {
  configurations: "None: Set It Up Here",
  sandboxes: "None",
  volumes: "None",
};
const choose: Record<LibraryKind, string> = {
  configurations: "Choose a Configuration",
  sandboxes: "Choose a Template",
  volumes: "Choose a Volume",
};

// LibrarySelect chooses by what is stored: a volume by its name, the
// others by their ID.
export function LibrarySelect({
  id,
  kind,
  workspaceId,
  value,
  required,
  onChange,
  ...aria
}: {
  id?: string;
  kind: LibraryKind;
  workspaceId?: string;
  value: string;
  required?: boolean;
  onChange: (value: string) => void;
  "aria-label"?: string;
  "aria-describedby"?: string;
}) {
  const { list } = useLibrary(kind, workspaceId);
  const keyOf = (x: { id: string; name: string }) =>
    kind === "volumes" ? x.name : x.id;
  return (
    <select
      {...aria}
      id={id}
      value={value}
      onChange={(e) => onChange(e.target.value)}
    >
      <option value="">{required ? choose[kind] : none[kind]}</option>
      {value && !list?.some((x) => keyOf(x) === value) && (
        <option value={value}>
          {list ? "Not in the Agent Library any more" : "Loading…"}
        </option>
      )}
      {list?.map((x) => (
        <option key={x.id} value={keyOf(x)}>
          {x.name}
        </option>
      ))}
    </select>
  );
}

/** limitsText is a template's limits in a few words. */
export function limitsText(
  t: Pick<SandboxTemplate, "profile" | "timeoutSeconds">,
) {
  const { cpus, memoryMb } = t.profile;
  const out = [];
  if (cpus) out.push(`${cpus} CPU${cpus === 1 ? "" : "s"}`);
  if (memoryMb)
    out.push(
      memoryMb >= 1024
        ? `${Math.round((memoryMb / 1024) * 10) / 10} GB`
        : `${memoryMb} MB`,
    );
  if (t.timeoutSeconds)
    out.push(
      t.timeoutSeconds >= 60
        ? `${Math.round(t.timeoutSeconds / 6) / 10} min`
        : `${t.timeoutSeconds} s`,
    );
  return out.join(", ") || "None";
}

const MB = 1024 * 1024;
const size = (mb: number) =>
  mb >= 1024
    ? `${Math.round((mb / 1024) * 10) / 10} GB`
    : `${mb < 10 ? Math.round(mb * 10) / 10 : Math.round(mb)} MB`;

/** volumeSize is what a volume holds of what it may. */
export function volumeSize(v: Pick<AgentVolume, "usedBytes" | "limitMb">) {
  const used = v.usedBytes === null ? "" : size(v.usedBytes / MB);
  if (!v.limitMb) return used || "Not measured yet";
  return used ? `${used} of ${size(v.limitMb)}` : `Up to ${size(v.limitMb)}`;
}

/** toolsText names what a configuration's agent may use. */
export function toolsText(c: AgentConfig) {
  const names = c.edges
    .filter((e) => e.source === "agent")
    .map((e) => c.tools.find((t) => t.id === e.target)?.name)
    .filter(Boolean) as string[];
  if (c.parameters.webSearch === true) names.push("Web Search");
  return names.join(", ") || "None";
}

/** withoutTool drops a tool and the tools below it. */
export function withoutTool(c: AgentConfig, id: string): AgentConfig {
  const gone = new Set([id]);
  for (let grew = true; grew;) {
    grew = false;
    for (const e of c.edges)
      if (gone.has(e.source) && !gone.has(e.target)) {
        gone.add(e.target);
        grew = true;
      }
  }
  return {
    ...c,
    tools: c.tools.filter((t) => !gone.has(t.id)),
    edges: c.edges.filter((e) => !gone.has(e.target) && !gone.has(e.source)),
  };
}
