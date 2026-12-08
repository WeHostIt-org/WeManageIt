import { useEffect, useState } from "react";
import {
  CircleCheck,
  CircleX,
  Clock3,
  LoaderCircle,
  MinusCircle,
} from "lucide-react";
import type { Environment } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";

export type Member = {
  id: string;
  name: string;
  kind: "docker" | "kubernetes";
  edge: boolean;
  explicit: boolean;
};
export type Grant = {
  userId: string;
  username?: string;
  role: "viewer" | "operator";
};
export type Group = {
  id: string;
  name: string;
  kind: "environment" | "edge";
  purpose: "stage" | "customer" | "site" | "business-unit" | "other";
  description: string;
  environmentIds: string[];
  matchTags: string[];
  matchMode: "any" | "all";
  variables: Record<string, string>;
  members: Member[];
  access: Grant[];
  version: number;
  updatedAt: string;
  updatedBy: string;
  role: "admin" | "operator" | "viewer";
};
export type Target = {
  environmentId: string;
  environment: string;
  jobId?: string;
  state: string;
  digest: string;
  commit?: string;
  deployedAt: string | null;
  deployedBy?: string;
};
export type Deployment = {
  id: string;
  name: string;
  description: string;
  project: string;
  groupIds: string[];
  environmentIds: string[];
  source: "inline" | "git";
  compose: string;
  repositoryId: string;
  file: string;
  configDir: string;
  variables: Record<string, string>;
  autoReconcile: boolean;
  commit: string;
  reconciledAt: string | null;
  version: number;
  updatedAt: string;
  updatedBy: string;
  targets: Target[];
};
export type Finding = { rule: string; resource: string; message: string };
export type PlanTarget = {
  environmentId: string;
  environment: string;
  action: "create" | "update" | "unchanged" | "blocked";
  digest: string;
  missing: string[];
  findings: Finding[];
  problem?: string;
  diff?: string;
};
export type FleetPlan = {
  commit?: string;
  targets: PlanTarget[];
  summary: Record<string, number>;
};
export type Rules = {
  registries: {
    allowed: string[];
    requireDigest: boolean;
    forbidLatest: boolean;
  };
  docker: {
    forbidPrivileged: boolean;
    forbidHostNamespaces: boolean;
    forbidBindMounts: boolean;
    allowedBindPaths: string[];
    forbidDevices: boolean;
    forbidCapabilities: boolean;
    forbidSysctls: boolean;
    requireRestartPolicy: boolean;
    requireMemoryLimit: boolean;
    requiredLabels: string[];
  };
  kubernetes: {
    forbidDefaultNamespace: boolean;
    allowedNamespaces: string[];
    forbidPrivileged: boolean;
    forbidHostNamespaces: boolean;
    forbidHostPath: boolean;
    requireResourceLimits: boolean;
    requireNonRoot: boolean;
    allowedServiceTypes: string[];
    requiredLabels: string[];
  };
  selfService: {
    disabled: boolean;
    maxPerUser: number;
    allowedCatalogs: string[];
    requireApproval: boolean;
    namePrefix: string;
  };
};
export type Report = {
  environments: number;
  compliant: number;
  findings: (Finding & {
    environmentId: string;
    environment: string;
    source: string;
  })[];
  drift: {
    deploymentId: string;
    deployment: string;
    environmentId: string;
    environment: string;
    state: "changed" | "missing" | "pending";
  }[];
  problems: string[];
};
export type Policy = {
  id: string;
  name: string;
  description: string;
  groupIds: string[];
  enforce: boolean;
  autoRemediate: boolean;
  rules: Rules;
  report: Report | null;
  checkedAt: string | null;
  version: number;
  updatedAt: string;
  updatedBy: string;
};
export type EdgeRunTarget = {
  environmentId: string;
  environment: string;
  executionId?: string;
  state: string;
  problem?: string;
};
export type EdgeRun = {
  id: string;
  trigger: "manual" | "schedule";
  actor: string;
  startedAt: string;
  targets: EdgeRunTarget[];
  summary: Record<string, number>;
};
export type EdgeJob = {
  id: string;
  name: string;
  description: string;
  script: string;
  image: string;
  hostAccess: boolean;
  groupIds: string[];
  environmentIds: string[];
  schedule: string;
  timezone: string;
  enabled: boolean;
  nextRun: string | null;
  timeoutSeconds: number;
  version: number;
  updatedAt: string;
  updatedBy: string;
  lastRun: EdgeRun | null;
};

export const purposes: Record<Group["purpose"], string> = {
  stage: "Stage (dev, staging, production)",
  customer: "Customer",
  site: "Site or location",
  "business-unit": "Business unit",
  other: "Other",
};

export const when = (s: string | null | undefined) =>
  s ? formatDateTime(s) : "never";

// ExecutionState shows a job's state in words with an icon.
export function ExecutionState({ state }: { state: string }) {
  const map: Record<string, [string, string, typeof CircleCheck]> = {
    succeeded: ["good", "Succeeded", CircleCheck],
    failed: ["bad", "Failed", CircleX],
    cancelled: ["neutral", "Cancelled", MinusCircle],
    running: ["warn", "Running", LoaderCircle],
    pending: ["neutral", "Queued", Clock3],
    skipped: ["neutral", "Skipped", MinusCircle],
  };
  const [tone, label, Icon] = map[state] ?? [
    "unknown",
    state || "Not deployed",
    MinusCircle,
  ];
  return (
    <span className={"status-text " + tone}>
      <Icon size={16} aria-hidden />
      {label}
    </span>
  );
}

// TargetPicker chooses groups and individual environments.
export function TargetPicker({
  groups,
  environments,
  groupIds,
  environmentIds,
  onChange,
  only,
}: {
  groups: Group[];
  environments: Environment[];
  groupIds: string[];
  environmentIds: string[];
  onChange: (groupIds: string[], environmentIds: string[]) => void;
  only?: (e: Environment) => boolean;
}) {
  const toggle = (list: string[], id: string, on: boolean) =>
    on ? [...list, id] : list.filter((x) => x !== id);
  const shown = only ? environments.filter(only) : environments;
  return (
    <div className="fleet-targets">
      <fieldset>
        <legend>Groups</legend>
        {groups.length === 0 && (
          <p className="muted">No groups yet. Create one under Groups.</p>
        )}
        {groups.map((g) => (
          <label key={g.id} className="check">
            <input
              type="checkbox"
              checked={groupIds.includes(g.id)}
              onChange={(e) =>
                onChange(
                  toggle(groupIds, g.id, e.target.checked),
                  environmentIds,
                )
              }
            />
            {g.name}
            <span className="muted">
              {g.kind === "edge" ? "Edge · " : ""}
              {g.members.length} environment{g.members.length === 1 ? "" : "s"}
            </span>
          </label>
        ))}
      </fieldset>
      <fieldset>
        <legend>Individual environments</legend>
        {shown.map((e) => (
          <label key={e.id} className="check">
            <input
              type="checkbox"
              checked={environmentIds.includes(e.id)}
              onChange={(ev) =>
                onChange(
                  groupIds,
                  toggle(environmentIds, e.id, ev.target.checked),
                )
              }
            />
            {e.name}
          </label>
        ))}
      </fieldset>
    </div>
  );
}

// VariablesField edits variables as NAME=value lines.
export function VariablesField({
  value,
  onChange,
  label = "Variables",
  hint,
}: {
  value: Record<string, string>;
  onChange: (v: Record<string, string>) => void;
  label?: string;
  hint?: string;
}) {
  const [text, setText] = useState(() => toLines(value));
  const [problem, setProblem] = useState("");
  useEffect(() => setText(toLines(value)), [value]);
  return (
    <div className="field">
      <label>
        {label}
        <textarea
          rows={4}
          spellCheck={false}
          className="mono"
          value={text}
          placeholder={"REGION=eu-west\nREPLICAS=2"}
          onChange={(e) => setText(e.target.value)}
          onBlur={() => {
            const parsed = fromLines(text);
            if (typeof parsed === "string") setProblem(parsed);
            else {
              setProblem("");
              onChange(parsed);
            }
          }}
        />
      </label>
      {hint && <small>{hint}</small>}
      {problem && (
        <small className="inline-problem" role="alert">
          {problem}
        </small>
      )}
    </div>
  );
}

const toLines = (v: Record<string, string>) =>
  Object.entries(v)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, val]) => `${k}=${val}`)
    .join("\n");

function fromLines(text: string): Record<string, string> | string {
  const out: Record<string, string> = {};
  for (const [i, raw] of text.split("\n").entries()) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    const eq = line.indexOf("=");
    const name = eq > 0 ? line.slice(0, eq).trim() : "";
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name))
      return `Line ${i + 1}: use NAME=value`;
    out[name] = line.slice(eq + 1);
  }
  return out;
}

export const splitList = (s: string) =>
  s
    .split(/[,\n]/)
    .map((x) => x.trim())
    .filter(Boolean);
