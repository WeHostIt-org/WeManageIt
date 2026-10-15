import type { InputSchema } from "../actions/SchemaForm";
import type { RuntimeSettings } from "../actions/RuntimeFields";

// OpenFlow, as the server stores it.
export type Transform =
  { type: "static"; value?: unknown } | { type: "javascript"; expr: string };
export type StepType =
  | "rawscript"
  | "script"
  | "flow"
  | "forloopflow"
  | "whileloopflow"
  | "branchone"
  | "branchall"
  | "identity"
  | "plugin";
export type Branch = {
  summary?: string;
  expr?: string;
  modules: Step[];
  skip_failure?: boolean;
};
export type StepValue = {
  type: StepType;
  content?: string;
  language?: string;
  path?: string;
  input_transforms?: Record<string, Transform>;
  iterator?: Transform;
  modules?: Step[];
  skip_failures?: boolean;
  parallel?: boolean;
  parallelism?: number;
  branches?: Branch[];
  default?: Step[];
  "x-wmi-runtime"?: string;
  "x-wmi-settings"?: RuntimeSettings;
  // tag routes a script step to workers with the tag.
  tag?: string;
  // x-wmi-connection names the connection a plugin step runs for.
  "x-wmi-connection"?: string;
};
export type Step = {
  id: string;
  summary?: string;
  value: StepValue;
  stop_after_if?: {
    expr: string;
    skip_if_stopped?: boolean;
    error_message?: string;
  };
  skip_if?: { expr: string };
  sleep?: Transform;
  cache_ttl?: number;
  timeout?: number;
  retry?: {
    constant?: { attempts: number; seconds: number };
    exponential?: { attempts: number; multiplier: number; seconds: number };
  };
  mock?: { enabled: boolean; return_value: unknown };
  continue_on_error?: boolean;
  // priority orders the step's executions among waiting work (−100 to 100).
  priority?: number;
  // delete_after_use deletes the step's arguments, output and result once
  // the flow has read it.
  delete_after_use?: boolean;
  // suspend waits for an approval after the step.
  suspend?: Suspend;
};
// Suspend is an approval step's options, as in OpenFlow.
export type Suspend = {
  required_events?: number;
  timeout?: number;
  resume_form?: { schema?: InputSchema };
  user_auth_required?: boolean;
  user_groups_required?: Transform;
  self_approval_disabled?: boolean;
  hide_cancel?: boolean;
  description?: string;
};
// newApproval is a pass-through step that waits for an approval.
export function newApproval(id: string): Step {
  return {
    id,
    summary: "Approval",
    value: { type: "identity" },
    suspend: { timeout: 7 * 24 * 3600, description: "" },
  };
}
export type Note = {
  id: string;
  text: string;
  x: number;
  y: number;
  width?: number;
  color?: string;
};
export type Group = {
  id: string;
  summary: string;
  modules: string[];
  collapsed?: boolean;
  color?: string;
};
export type OpenFlow = {
  summary: string;
  description?: string;
  value: {
    modules: Step[];
    failure_module?: Step;
    early_return?: string;
    notes?: Note[];
    groups?: Group[];
  };
  schema?: InputSchema | null;
};
export type StepRun = {
  path: string;
  id: string;
  summary?: string;
  type: string;
  state: string;
  jobIds?: string[];
  attempts?: number;
  startedAt: string;
  finishedAt?: string;
  error?: string;
  result?: unknown;
  note?: string;
};

// runtimeLanguages map Action runtimes to OpenFlow languages; runtimes
// OpenFlow does not name use x-wmi-runtime.
export const runtimeLanguages: Record<string, string> = {
  deno: "deno",
  bun: "bun",
  node: "nativets",
  python: "python3",
  go: "go",
  bash: "bash",
  powershell: "powershell",
  php: "php",
  rust: "rust",
  csharp: "csharp",
  nushell: "nu",
  java: "java",
  ruby: "ruby",
  duckdb: "duckdb",
  ansible: "ansible",
};
const sqlLanguages: Record<string, string> = {
  postgresql: "postgresql",
  mysql: "mysql",
  mssql: "mssql",
  oracle: "oracledb",
  bigquery: "bigquery",
  snowflake: "snowflake",
};
export const languageRuntimes: Record<string, string> = {
  ...Object.fromEntries(
    Object.entries(runtimeLanguages).map(([r, l]) => [l, r]),
  ),
  ...Object.fromEntries(Object.values(sqlLanguages).map((l) => [l, "sql"])),
};

// runtimeOf is the Action runtime a script step runs on.
export const runtimeOf = (v: StepValue) =>
  v["x-wmi-runtime"] || languageRuntimes[v.language ?? ""] || "deno";

// withRuntime sets a script step's runtime, keeping OpenFlow's language.
export function withRuntime(
  v: StepValue,
  runtime: string,
  settings: RuntimeSettings,
): StepValue {
  const next: StepValue = { ...v, "x-wmi-settings": settings };
  delete next["x-wmi-runtime"];
  if (runtime === "sql") {
    next.language = sqlLanguages[settings.dialect ?? "postgresql"];
  } else if (runtimeLanguages[runtime]) {
    next.language = runtimeLanguages[runtime];
  } else {
    next.language = runtime === "browser" ? "python3" : "bash";
    next["x-wmi-runtime"] = runtime;
  }
  if (!Object.keys(settings).length) delete next["x-wmi-settings"];
  return next;
}

export const blankFlow = (): OpenFlow => ({
  summary: "",
  value: { modules: [] },
  schema: null,
});

// children are the step lists inside a step, with how to name them.
export function children(s: Step): { label: string; list: Step[] }[] {
  const v = s.value;
  switch (v.type) {
    case "forloopflow":
    case "whileloopflow":
      return [{ label: "Loop body", list: v.modules ?? [] }];
    case "branchone":
      return [
        ...(v.branches ?? []).map((b, i) => ({
          label: b.summary || `Branch ${i + 1}`,
          list: b.modules,
        })),
        { label: "Default", list: v.default ?? [] },
      ];
    case "branchall":
      return (v.branches ?? []).map((b, i) => ({
        label: b.summary || `Branch ${i + 1}`,
        list: b.modules,
      }));
  }
  return [];
}

// every visits each step, nested ones included.
export function every(list: Step[], visit: (s: Step) => void) {
  for (const s of list) {
    visit(s);
    for (const c of children(s)) every(c.list, visit);
  }
}

export function allIds(f: OpenFlow): string[] {
  const out: string[] = [];
  every(f.value.modules, (s) => out.push(s.id));
  if (f.value.failure_module) out.push(f.value.failure_module.id);
  return out;
}

// locate finds the list holding a step, and its index.
export function locate(
  list: Step[],
  id: string,
): { list: Step[]; index: number } | null {
  const index = list.findIndex((s) => s.id === id);
  if (index >= 0) return { list, index };
  for (const s of list)
    for (const c of children(s)) {
      const found = locate(c.list, id);
      if (found) return found;
    }
  return null;
}

// nextId names a new step a, b, …, z, aa, ab… like OpenFlow editors do.
export function nextId(taken: string[], base?: string): string {
  if (base) {
    for (let i = 2; ; i++) {
      const id = `${base}_${i}`.slice(0, 32);
      if (!taken.includes(id)) return id;
    }
  }
  for (let n = 0; ; n++) {
    let id = "",
      x = n;
    do {
      id = String.fromCharCode(97 + (x % 26)) + id;
      x = Math.floor(x / 26) - 1;
    } while (x >= 0);
    if (!taken.includes(id)) return id;
  }
}

// copyStep duplicates a step with fresh IDs for it and its nested steps.
export function copyStep(s: Step, taken: string[]): Step {
  const copy: Step = structuredClone(s);
  every([copy], (c) => {
    const id = nextId(taken, c.id.replace(/_\d+$/, ""));
    taken.push(id);
    c.id = id;
  });
  return copy;
}

export function newStep(type: StepType, id: string): Step {
  switch (type) {
    case "rawscript":
      return {
        id,
        value: {
          type,
          language: "deno",
          content: "export function main() {\n  return null;\n}\n",
          input_transforms: {},
        },
      };
    case "script":
    case "flow":
    case "plugin":
      return { id, value: { type, path: "", input_transforms: {} } };
    case "forloopflow":
      return {
        id,
        value: {
          type,
          iterator: { type: "javascript", expr: "[]" },
          modules: [],
        },
      };
    case "whileloopflow":
      return { id, value: { type, modules: [] } };
    case "branchone":
      return {
        id,
        value: {
          type,
          branches: [{ summary: "", expr: "true", modules: [] }],
          default: [],
        },
      };
    case "branchall":
      return {
        id,
        value: {
          type,
          parallel: true,
          branches: [{ modules: [] }, { modules: [] }],
        },
      };
    default:
      return { id, value: { type: "identity" } };
  }
}

export const typeLabels: Record<StepType, string> = {
  rawscript: "Script",
  script: "Action",
  flow: "Subflow",
  forloopflow: "For loop",
  whileloopflow: "While loop",
  branchone: "Branch to one",
  branchall: "Branch to all",
  identity: "Pass through",
  plugin: "Plugin step",
};
