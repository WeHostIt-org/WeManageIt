import { useEffect, useState } from "react";
import {
  Braces,
  Copy,
  FileCode,
  Play,
  Plus,
  Server,
  Table2,
  Trash2,
  Workflow,
} from "lucide-react";
import { api, message } from "../../../lib/api";
import { Field } from "../../../components/ui";
import { Status } from "../../../components/workspace";
import type { InputSchema } from "../../actions/SchemaForm";
import {
  freeName,
  rename,
  type Definition,
  type PropSpec,
  type Query,
} from "../../../../../internal/appbuild/visual/engine";
import { Pairs, Steps, ValueField } from "./Fields";
import { NameInput } from "./Inspector";
import type { Snapshot } from "./model";

const icons = {
  script: FileCode,
  flow: Workflow,
  backend: Server,
  table: Table2,
  code: Braces,
} as const;
const kinds: [keyof typeof icons, string][] = [
  ["script", "A Script"],
  ["flow", "A Flow"],
  ["backend", "A Backend of This App"],
  ["table", "Rows of a Table"],
  ["code", "Code in the Page"],
];

type Item = { id: string; name: string };
type Result = {
  loading?: boolean;
  error?: string | null;
  result?: unknown;
  ranAt?: string | null;
  ms?: number | null;
};

// kindOf is how a schema's value is typed in.
const kindOf = (s: { type?: string | string[]; enum?: unknown[] }) => {
  const type = Array.isArray(s.type) ? s.type[0] : s.type;
  return type === "boolean"
    ? "bool"
    : type === "number" || type === "integer"
      ? "number"
      : type === "array" || type === "object"
        ? "data"
        : "text";
};

const tableArgs: PropSpec[] = [
  {
    name: "where",
    label: "Only Rows Where",
    kind: "data",
    hint: "Columns and the values they must have, such as ({ status: statusFilter.value }).",
  },
  { name: "columns", label: "Columns", kind: "columns", hint: "Empty: all." },
  { name: "orderBy", label: "Sort By", kind: "text" },
  { name: "descending", label: "Largest First", kind: "bool" },
  { name: "limit", label: "At Most", kind: "number", hint: "Rows to read." },
];

// said counts the rows; the canvas cuts long lists and says how many more
// there are.
const said = (r: Result) => {
  if (!Array.isArray(r.result)) return "Done";
  const more = /^… (\d+) more$/.exec(String(r.result.at(-1)));
  const n = more ? r.result.length - 1 + Number(more[1]) : r.result.length;
  return `${n} ${n === 1 ? "row" : "rows"}`;
};

export function DataDock({
  workspace,
  def,
  snapshot,
  backends,
  tables,
  chosen,
  setChosen,
  onChange,
  onRun,
}: {
  workspace: string;
  def: Definition;
  snapshot: Snapshot;
  backends: { name: string; schema: InputSchema | null }[];
  tables: string[];
  chosen: string;
  setChosen: (id: string) => void;
  onChange: (def: Definition, key?: string) => void;
  onRun: (id: string) => void;
}) {
  const [scripts, setScripts] = useState<Item[]>([]),
    [flows, setFlows] = useState<Item[]>([]),
    [schema, setSchema] = useState<InputSchema | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Item[]>("/actions?workspace=" + workspace)
      .then(setScripts)
      .catch((e) => setError(message(e)));
    api<Item[]>("/flows?workspace=" + workspace)
      .then(setFlows)
      .catch(() => undefined);
  }, [workspace]);
  const q = def.queries.find((q) => q.id === chosen) ?? def.queries[0];
  // The inputs of what the query runs.
  useEffect(() => {
    let current = true;
    setSchema(null);
    if (!q?.target) return;
    if (q.kind === "script")
      api<{ schema?: InputSchema }>("/actions/" + q.target)
        .then((a) => current && setSchema(a.schema ?? {}))
        .catch(() => undefined);
    else if (q.kind === "flow")
      api<{ definition?: { schema?: InputSchema } }>("/flows/" + q.target)
        .then((f) => current && setSchema(f.definition?.schema ?? {}))
        .catch(() => undefined);
    return () => {
      current = false;
    };
  }, [q?.kind, q?.target]);
  const add = () => {
    const id = freeName(def, "query");
    onChange({
      ...def,
      queries: [
        ...def.queries,
        { id, kind: "script", target: "", onLoad: true, onChange: true },
      ],
    });
    setChosen(id);
  };
  const set = (patch: Partial<Query>, key = "") =>
    q &&
    onChange(
      {
        ...def,
        queries: def.queries.map((o) =>
          o.id === q.id ? { ...o, ...patch } : o,
        ),
      },
      key ? `${q.id}.${key}` : undefined,
    );
  const result = (q && (snapshot[q.id] as Result | undefined)) || {};
  const names = { def, snapshot, except: q?.id };
  const inputs =
    q?.kind === "backend"
      ? (backends.find((b) => b.name === q.target)?.schema ?? null)
      : schema;
  const args: PropSpec[] =
    q?.kind === "table"
      ? tableArgs
      : Object.entries(inputs?.properties ?? {}).map(([name, s]) => ({
          name,
          label: name,
          kind: kindOf(s as { type?: string }),
          hint: (s as { description?: string }).description,
        }));
  const extra = Object.fromEntries(
    Object.entries(q?.args ?? {}).filter(
      ([k]) => !args.some((a) => a.name === k),
    ),
  );
  const targets: Item[] =
    q?.kind === "script"
      ? scripts
      : q?.kind === "flow"
        ? flows
        : (q?.kind === "backend" ? backends.map((b) => b.name) : tables).map(
            (n) => ({ id: n, name: n }),
          );
  return (
    <section className="va-dock" aria-label="Data">
      <div className="va-queries" role="navigation" aria-label="Queries">
        <button type="button" onClick={add}>
          <Plus size={16} aria-hidden="true" /> New Query
        </button>
        {def.queries.map((o) => {
          const Icon = icons[o.kind as keyof typeof icons] ?? Braces;
          const failed = !!(snapshot[o.id] as Result | undefined)?.error;
          return (
            <button
              key={o.id}
              type="button"
              className="va-query"
              aria-current={o.id === q?.id ? "true" : undefined}
              onClick={() => setChosen(o.id)}
            >
              <Icon size={16} aria-hidden="true" />
              <span>{o.id}</span>
              {failed && <small className="va-problem">Failed</small>}
            </button>
          );
        })}
      </div>
      {!q ? (
        <p className="muted va-none">
          A query runs one of your scripts or Flows, or reads a table. What it
          answers fills the components.
        </p>
      ) : (
        <>
          <div className="va-edit" key={q.id}>
            {error && <p className="va-problem">{error}</p>}
            <header className="va-head">
              <NameInput
                def={def}
                id={q.id}
                onRename={(to) => {
                  onChange(rename(def, q.id, to));
                  setChosen(to);
                }}
              />
              <button
                type="button"
                className="va-icon"
                aria-label="Duplicate Query"
                onClick={() => {
                  const id = freeName(def, q.id.replace(/\d+$/, ""));
                  onChange({
                    ...def,
                    queries: [...def.queries, { ...structuredClone(q), id }],
                  });
                  setChosen(id);
                }}
              >
                <Copy size={16} aria-hidden="true" />
              </button>
              <button
                type="button"
                className="va-icon"
                aria-label="Delete Query"
                onClick={() =>
                  onChange({
                    ...def,
                    queries: def.queries.filter((o) => o.id !== q.id),
                  })
                }
              >
                <Trash2 size={16} aria-hidden="true" />
              </button>
            </header>
            <div className="va-two">
              <Field label="Runs">
                <select
                  value={q.kind}
                  onChange={(e) =>
                    set({
                      kind: e.target.value,
                      target: e.target.value === "code" ? undefined : "",
                      args: undefined,
                      ...(e.target.value === "code"
                        ? { code: q.code ?? "return null;", onChange: false }
                        : {}),
                    })
                  }
                >
                  {kinds.map(([v, l]) => (
                    <option key={v} value={v}>
                      {l}
                    </option>
                  ))}
                </select>
              </Field>
              {q.kind !== "code" && (
                <Field
                  label={
                    { script: "Script", flow: "Flow", backend: "Backend" }[
                      q.kind
                    ] ?? "Table"
                  }
                >
                  <select
                    value={q.target ?? ""}
                    onChange={(e) =>
                      set({ target: e.target.value, args: undefined })
                    }
                  >
                    {!targets.some((t) => t.id === q.target) && (
                      <option value={q.target ?? ""}>
                        {q.target
                          ? "Not in this workspace any more"
                          : targets.length
                            ? "Choose one"
                            : "There are none yet"}
                      </option>
                    )}
                    {targets.map((t) => (
                      <option key={t.id} value={t.id}>
                        {t.name}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
              <Field label="When">
                <select
                  value={
                    q.kind === "code"
                      ? q.onLoad
                        ? "load"
                        : "asked"
                      : q.onLoad && q.onChange
                        ? "both"
                        : q.onLoad
                          ? "load"
                          : q.onChange
                            ? "change"
                            : "asked"
                  }
                  onChange={(e) =>
                    set({
                      onLoad: ["both", "load"].includes(e.target.value),
                      onChange: ["both", "change"].includes(e.target.value),
                    })
                  }
                >
                  {q.kind !== "code" && (
                    <option value="both">
                      The Page Opens, and Its Inputs Change
                    </option>
                  )}
                  <option value="load">The Page Opens</option>
                  {q.kind !== "code" && (
                    <option value="change">Its Inputs Change</option>
                  )}
                  <option value="asked">Only When a Step Runs It</option>
                </select>
              </Field>
              <Field label="Again Every (Seconds)">
                <input
                  type="number"
                  min={1}
                  placeholder="Never"
                  value={q.everySeconds ?? ""}
                  onChange={(e) =>
                    set(
                      {
                        everySeconds: Number(e.target.value) || undefined,
                      },
                      "every",
                    )
                  }
                />
              </Field>
            </div>
            {q.kind === "code" ? (
              <Field
                label="Code"
                keepHint
                hint="Runs in the page. It reads and sets state, runs queries with getOrders.run(), and what it returns is its result."
              >
                <textarea
                  className="mono"
                  rows={8}
                  spellCheck={false}
                  value={q.code ?? ""}
                  onChange={(e) => set({ code: e.target.value }, "code")}
                />
              </Field>
            ) : (
              <>
                {args.map((a) => (
                  <ValueField
                    key={a.name}
                    spec={a}
                    value={q.args?.[a.name]}
                    names={names}
                    onChange={(v) => {
                      const next = { ...q.args };
                      if (v === undefined) delete next[a.name];
                      else next[a.name] = v;
                      set({ args: next }, "args." + a.name);
                    }}
                  />
                ))}
                {(Object.keys(extra).length > 0 ||
                  (args.length === 0 && q.target && q.kind !== "table")) && (
                  <details open={Object.keys(extra).length > 0}>
                    <summary>Other Inputs</summary>
                    <Pairs
                      value={extra}
                      names={names}
                      onChange={(v) => {
                        const known = Object.fromEntries(
                          Object.entries(q.args ?? {}).filter(([k]) =>
                            args.some((a) => a.name === k),
                          ),
                        );
                        set({ args: { ...known, ...v } }, "args");
                      }}
                    />
                  </details>
                )}
              </>
            )}
            <details open={!!(q.success?.length || q.failure?.length)}>
              <summary>Afterwards</summary>
              <Steps
                label="When It Works"
                value={q.success}
                names={names}
                onChange={(success) => set({ success }, "success")}
              />
              <Steps
                label="When It Fails"
                value={q.failure}
                names={names}
                onChange={(failure) => set({ failure }, "failure")}
              />
            </details>
          </div>
          <div className="va-result" aria-label="Result" role="region">
            <header className="va-head">
              <h3>Result</h3>
              <span role="status">
                {result.loading ? (
                  <Status tone="neutral">Running…</Status>
                ) : result.error ? (
                  <Status tone="bad">Failed</Status>
                ) : result.ranAt ? (
                  <Status tone="good">
                    {said(result)} in {result.ms} ms
                  </Status>
                ) : null}
              </span>
              <button
                type="button"
                disabled={!!result.loading || (q.kind !== "code" && !q.target)}
                onClick={() => onRun(q.id)}
              >
                <Play size={15} aria-hidden="true" /> Run
              </button>
            </header>
            <pre tabIndex={0}>
              {result.error
                ? result.error
                : result.ranAt
                  ? JSON.stringify(result.result, null, 2)
                  : "It has not run yet."}
            </pre>
          </div>
        </>
      )}
    </section>
  );
}
