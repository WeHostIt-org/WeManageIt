// Query editors by language: PromQL (builder and code), LogQL (label
// browser and code), TraceQL (fields and code), SQL (code), profiles (type
// and label selector) and a JSON editor for every other kind. Each edits
// one Grafana-shaped target.
import { useEffect, useId, useMemo, useState } from "react";
import { BookMarked, Plus, Sigma, Trash2, X } from "lucide-react";
import { EXPR, ExpressionEditor } from "./expression";
import { metadata, UID, type Datasource, type Target } from "./api";
import { Code } from "./common";
import { LogBuilder, SQLBuilder, TraceBuilder } from "./Builders";
import { loadTypes } from "../profiles/api";
import { HelpTip } from "../../../components/HelpTip";

// ---- Metadata, cached for the session ----

const cache = new Map<string, Promise<string[]>>();
export function useMeta(
  uid: string | undefined,
  what: string,
  opts: { label?: string; match?: string } = {},
  enabled = true,
) {
  const [list, setList] = useState<string[]>([]);
  const key = `${uid}|${what}|${opts.label ?? ""}|${opts.match ?? ""}`;
  useEffect(() => {
    if (!uid || !enabled || (what === "values" && !opts.label)) {
      setList([]);
      return;
    }
    let live = true;
    if (!cache.has(key)) {
      const p = metadata(uid, what, opts).catch(() => {
        cache.delete(key);
        return [] as string[];
      });
      cache.set(key, p);
    }
    void cache.get(key)!.then((x) => live && setList(x));
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled]);
  return list;
}

// ---- PromQL ----

type Filter = { label: string; op: string; value: string };
type Op = { id: string; param: string };

export const promOps: {
  id: string;
  name: string;
  param?: string;
  hint: string;
}[] = [
  {
    id: "rate",
    name: "Rate",
    param: "5m",
    hint: "Per-second rate of a counter over the range",
  },
  {
    id: "irate",
    name: "Instant rate",
    param: "5m",
    hint: "Rate from the last two samples",
  },
  {
    id: "increase",
    name: "Increase",
    param: "5m",
    hint: "Increase of a counter over the range",
  },
  {
    id: "sum",
    name: "Sum by",
    param: "",
    hint: "Sum, keeping the labels listed (comma separated)",
  },
  {
    id: "avg",
    name: "Average by",
    param: "",
    hint: "Average, keeping the labels listed",
  },
  {
    id: "max",
    name: "Maximum by",
    param: "",
    hint: "Maximum, keeping the labels listed",
  },
  {
    id: "histogram_quantile",
    name: "Histogram quantile",
    param: "0.95",
    hint: "A quantile from _bucket series (sum by le first)",
  },
  { id: "topk", name: "Top K", param: "10", hint: "The K largest series" },
];

const quote = (s: string) =>
  '"' + s.replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';

export function buildPromQL(metric: string, filters: Filter[], ops: Op[]) {
  const sel = filters
    .filter((f) => f.label && f.op)
    .map((f) => `${f.label}${f.op}${quote(f.value)}`)
    .join(", ");
  let e = (metric || "") + (sel || !metric ? `{${sel}}` : "");
  for (const o of ops) {
    const p = o.param.trim();
    switch (o.id) {
      case "rate":
      case "irate":
      case "increase":
        e = `${o.id}(${e}[${p || "5m"}])`;
        break;
      case "sum":
      case "avg":
      case "max":
        e = p ? `${o.id} by (${p}) (${e})` : `${o.id}(${e})`;
        break;
      case "histogram_quantile":
        e = `histogram_quantile(${p || "0.95"}, ${e})`;
        break;
      case "topk":
        e = `topk(${p || "10"}, ${e})`;
        break;
    }
  }
  return e;
}

// parseSimple reads a bare selector back into the builder.
function parseSimple(
  expr: string,
): { metric: string; filters: Filter[] } | null {
  const m = /^\s*([a-zA-Z_:][\w:]*)?\s*(?:\{([^}]*)\})?\s*$/.exec(expr);
  if (!m || (!m[1] && m[2] === undefined)) return null;
  const filters: Filter[] = [];
  for (const part of (m[2] ?? "").split(",")) {
    const f =
      /^\s*([a-zA-Z_]\w*)\s*(=~|!~|!=|=)\s*"((?:[^"\\]|\\.)*)"\s*$/.exec(part);
    if (f) filters.push({ label: f[1], op: f[2], value: f[3] });
  }
  return { metric: m[1] ?? "", filters };
}

function PromQLEditor({
  ds,
  target,
  onChange,
  onRun,
}: {
  ds: Datasource;
  target: Target;
  onChange: (t: Target) => void;
  onRun: () => void;
}) {
  const expr = String(target.expr ?? "");
  const [mode, setMode] = useState<"builder" | "code">(
    target.editorMode === "builder" || (!expr && target.editorMode !== "code")
      ? "builder"
      : "code",
  );
  const parsed = useMemo(() => parseSimple(expr), []); // eslint-disable-line react-hooks/exhaustive-deps
  const [metric, setMetric] = useState(parsed?.metric ?? "");
  const [filters, setFilters] = useState<Filter[]>(parsed?.filters ?? []);
  const [ops, setOps] = useState<Op[]>([]);
  const [metricSearch, setMetricSearch] = useState("");
  const metrics = useMeta(ds.uid, "metrics");
  const labels = useMeta(ds.uid, "labels", { match: metric || undefined });
  const [valueLabel, setValueLabel] = useState("");
  const values = useMeta(ds.uid, "values", {
    label: valueLabel,
    match: metric || undefined,
  });
  const ids = useId();
  // The builder writes the expression as it changes.
  const update = (m: string, f: Filter[], o: Op[]) => {
    setMetric(m);
    setFilters(f);
    setOps(o);
    onChange({ ...target, expr: buildPromQL(m, f, o), editorMode: "builder" });
  };
  const counter = /_(total|count|sum|bucket)$/.test(metric);
  const hasRate = ops.some((o) => ["rate", "irate", "increase"].includes(o.id));
  const shown = metrics
    .filter(
      (m) =>
        !metricSearch || m.toLowerCase().includes(metricSearch.toLowerCase()),
    )
    .slice(0, 300);
  const completions = useMemo(
    () => ({
      metrics,
      labels,
      values: valueLabel ? { [valueLabel]: values } : {},
    }),
    [metrics, labels, values, valueLabel],
  );
  return (
    <div className="ox-editor">
      <ModeSwitch
        mode={mode}
        onMode={(m) => {
          setMode(m);
          onChange({ ...target, editorMode: m });
        }}
      />
      {mode === "builder" ? (
        <div className="ox-builder">
          <div className="ox-builder-row">
            <label htmlFor={ids + "-ms"}>Metric</label>
            <input
              id={ids + "-ms"}
              list={ids + "-metrics"}
              value={metricSearch || metric}
              placeholder={
                metrics.length
                  ? `Search ${metrics.length} metrics`
                  : "Metric name"
              }
              onChange={(e) => {
                setMetricSearch(e.target.value);
                if (metrics.includes(e.target.value)) {
                  setMetricSearch("");
                  update(e.target.value, filters, ops);
                }
              }}
              onBlur={() => {
                if (metricSearch) {
                  update(metricSearch, filters, ops);
                  setMetricSearch("");
                }
              }}
            />
            <datalist id={ids + "-metrics"}>
              {shown.map((m) => (
                <option key={m} value={m} />
              ))}
            </datalist>
          </div>
          <fieldset className="ox-builder-row">
            <legend>Label filters</legend>
            {filters.map((f, i) => (
              <div className="ox-filter" key={i}>
                <select
                  aria-label={`Label of filter ${i + 1}`}
                  value={f.label}
                  onChange={(e) => {
                    setValueLabel(e.target.value);
                    update(
                      metric,
                      filters.map((x, j) =>
                        j === i ? { ...x, label: e.target.value } : x,
                      ),
                      ops,
                    );
                  }}
                >
                  <option value="">Choose a label</option>
                  {[...new Set([f.label, ...labels].filter(Boolean))].map(
                    (l) => (
                      <option key={l}>{l}</option>
                    ),
                  )}
                </select>
                <select
                  aria-label={`Operator of filter ${i + 1}`}
                  value={f.op}
                  onChange={(e) =>
                    update(
                      metric,
                      filters.map((x, j) =>
                        j === i ? { ...x, op: e.target.value } : x,
                      ),
                      ops,
                    )
                  }
                >
                  <option value="=">equals (=)</option>
                  <option value="!=">does not equal (!=)</option>
                  <option value="=~">matches (=~)</option>
                  <option value="!~">does not match (!~)</option>
                </select>
                <input
                  aria-label={`Value of filter ${i + 1}`}
                  list={ids + "-values-" + i}
                  value={f.value}
                  onFocus={() => setValueLabel(f.label)}
                  onChange={(e) =>
                    update(
                      metric,
                      filters.map((x, j) =>
                        j === i ? { ...x, value: e.target.value } : x,
                      ),
                      ops,
                    )
                  }
                />
                <datalist id={ids + "-values-" + i}>
                  {(valueLabel === f.label ? values : [])
                    .slice(0, 300)
                    .map((v) => (
                      <option key={v} value={v} />
                    ))}
                </datalist>
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`Remove filter ${i + 1}`}
                  onClick={() =>
                    update(
                      metric,
                      filters.filter((_, j) => j !== i),
                      ops,
                    )
                  }
                >
                  <X size={16} />
                </button>
              </div>
            ))}
            <button
              type="button"
              onClick={() =>
                update(
                  metric,
                  [...filters, { label: "", op: "=", value: "" }],
                  ops,
                )
              }
            >
              <Plus size={16} aria-hidden="true" /> Add a Filter
            </button>
          </fieldset>
          <fieldset className="ox-builder-row">
            <legend>Operations, applied in order</legend>
            {ops.map((o, i) => {
              const spec = promOps.find((p) => p.id === o.id)!;
              return (
                <div className="ox-filter" key={i}>
                  <span className="kind-tag">{spec.name}</span>
                  {spec.param !== undefined && (
                    <input
                      aria-label={`${spec.name}: ${spec.id === "rate" || spec.id === "irate" || spec.id === "increase" ? "range" : spec.id === "topk" ? "K" : spec.id === "histogram_quantile" ? "quantile" : "labels"}`}
                      value={o.param}
                      placeholder={
                        spec.id.endsWith("by") ||
                        ["sum", "avg", "max"].includes(spec.id)
                          ? "instance, job"
                          : spec.param
                      }
                      onChange={(e) =>
                        update(
                          metric,
                          filters,
                          ops.map((x, j) =>
                            j === i ? { ...x, param: e.target.value } : x,
                          ),
                        )
                      }
                    />
                  )}
                  <HelpTip as="small" doc="observe" className="muted">
                    {spec.hint}
                  </HelpTip>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Remove ${spec.name}`}
                    onClick={() =>
                      update(
                        metric,
                        filters,
                        ops.filter((_, j) => j !== i),
                      )
                    }
                  >
                    <X size={16} />
                  </button>
                </div>
              );
            })}
            <select
              aria-label="Add an operation"
              value=""
              onChange={(e) => {
                const spec = promOps.find((p) => p.id === e.target.value);
                if (spec)
                  update(metric, filters, [
                    ...ops,
                    { id: spec.id, param: spec.param ?? "" },
                  ]);
              }}
            >
              <option value="">Add an operation…</option>
              {promOps.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </fieldset>
          {counter && !hasRate && (
            <p className="ox-hint" role="note">
              Hint: {metric} looks like a counter; consider Rate.
            </p>
          )}
          <p className="ox-preview">
            <span className="muted">Query: </span>
            <code>{expr || "—"}</code>
          </p>
        </div>
      ) : (
        <Code
          value={expr}
          onChange={(v) => onChange({ ...target, expr: v, editorMode: "code" })}
          language="promql"
          label={`PromQL query ${target.refId}`}
          onRun={onRun}
          completions={completions}
        />
      )}
      <div className="ox-options">
        <label>
          Legend
          <input
            value={String(target.legendFormat ?? "")}
            placeholder="{{instance}}"
            onChange={(e) =>
              onChange({ ...target, legendFormat: e.target.value })
            }
          />
        </label>
        <label>
          Type
          <select
            value={target.instant ? "instant" : "range"}
            onChange={(e) =>
              onChange({ ...target, instant: e.target.value === "instant" })
            }
          >
            <option value="range">Range</option>
            <option value="instant">Instant</option>
          </select>
        </label>
        <label>
          Format
          <select
            value={String(target.format ?? "time_series")}
            onChange={(e) => onChange({ ...target, format: e.target.value })}
          >
            <option value="time_series">Time series</option>
            <option value="table">Table</option>
            <option value="heatmap">Heatmap</option>
          </select>
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={!!target.exemplar}
            disabled={!!target.instant}
            onChange={(e) =>
              onChange({ ...target, exemplar: e.target.checked })
            }
          />
          Exemplars
        </label>
      </div>
    </div>
  );
}

function ModeSwitch<M extends string = "builder" | "code">({
  mode,
  onMode,
  builderLabel = "Builder",
  modes,
}: {
  mode: M;
  onMode: (m: M) => void;
  builderLabel?: string;
  // modes lists every mode with its button label; by default Builder and
  // Code.
  modes?: [M, string][];
}) {
  const list =
    modes ??
    ([
      ["builder", builderLabel],
      ["code", "Code"],
    ] as [M, string][]);
  return (
    <div className="button-row ox-mode" role="group" aria-label="Editor mode">
      {list.map(([m, label]) => (
        <button
          key={m}
          type="button"
          aria-pressed={mode === m}
          onClick={() => onMode(m)}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

// noBuilder drops a visual builder's fields once the query is written
// another way, so the builder does not overwrite it when opened again.
function noBuilder(t: Target): Target {
  const { builder: _builder, ...rest } = t;
  void _builder;
  return rest as Target;
}

// ---- LogQL ----

export function buildLogQL(sel: Filter[], contains: string, level: string) {
  let e = `{${sel
    .filter((f) => f.label)
    .map((f) => `${f.label}${f.op}${quote(f.value)}`)
    .join(", ")}}`;
  if (level) e += ` | level=${quote(level)}`;
  if (contains) e += ` |= ${quote(contains)}`;
  return e;
}

function LogQLEditor({
  ds,
  target,
  onChange,
  onRun,
}: {
  ds: Datasource;
  target: Target;
  onChange: (t: Target) => void;
  onRun: () => void;
}) {
  const expr = String(target.expr ?? "");
  const [mode, setMode] = useState<"builder" | "pipeline" | "code">(
    target.builder ? "pipeline" : expr ? "code" : "builder",
  );
  const labels = useMeta(ds.uid, "labels");
  const [browse, setBrowse] = useState("");
  const values = useMeta(ds.uid, "values", { label: browse });
  const [sel, setSel] = useState<Filter[]>([]);
  const [contains, setContains] = useState("");
  const [level, setLevel] = useState("");
  const update = (s: Filter[], c: string, l: string) => {
    setSel(s);
    setContains(c);
    setLevel(l);
    onChange({ ...noBuilder(target), expr: buildLogQL(s, c, l) });
  };
  const completions = useMemo(
    () => ({ labels, values: browse ? { [browse]: values } : {} }),
    [labels, values, browse],
  );
  return (
    <div className="ox-editor">
      <ModeSwitch
        mode={mode}
        onMode={setMode}
        modes={[
          ["builder", "Label Browser"],
          ["pipeline", "Builder"],
          ["code", "Code"],
        ]}
      />
      {mode === "pipeline" ? (
        <LogBuilder target={target} labels={labels} onChange={onChange} />
      ) : mode === "builder" ? (
        <div className="ox-builder">
          <div className="ox-browser">
            <div>
              <h4 id={"lb-" + target.refId}>Labels</h4>
              <ul className="chip-list" aria-labelledby={"lb-" + target.refId}>
                {labels.map((l) => (
                  <li key={l}>
                    <button
                      type="button"
                      aria-pressed={browse === l}
                      onClick={() => setBrowse(l)}
                    >
                      {l}
                    </button>
                  </li>
                ))}
                {labels.length === 0 && (
                  <li className="muted">No labels found in the last hours.</li>
                )}
              </ul>
            </div>
            {browse && (
              <div>
                <h4>Values of {browse}</h4>
                <ul className="chip-list">
                  {values.slice(0, 200).map((v) => {
                    const on = sel.some(
                      (f) => f.label === browse && f.value === v,
                    );
                    return (
                      <li key={v}>
                        <button
                          type="button"
                          aria-pressed={on}
                          onClick={() =>
                            update(
                              on
                                ? sel.filter(
                                    (f) =>
                                      !(f.label === browse && f.value === v),
                                  )
                                : [
                                    ...sel.filter((f) => f.label !== browse),
                                    { label: browse, op: "=", value: v },
                                  ],
                              contains,
                              level,
                            )
                          }
                        >
                          {v}
                        </button>
                      </li>
                    );
                  })}
                </ul>
              </div>
            )}
          </div>
          <div className="ox-options">
            <label>
              Line contains
              <input
                value={contains}
                onChange={(e) => update(sel, e.target.value, level)}
              />
            </label>
            <label>
              Level
              <select
                value={level}
                onChange={(e) => update(sel, contains, e.target.value)}
              >
                <option value="">Any level</option>
                {["critical", "error", "warning", "info", "debug"].map((l) => (
                  <option key={l}>{l}</option>
                ))}
              </select>
            </label>
          </div>
          <p className="ox-preview">
            <span className="muted">Query: </span>
            <code>{expr || "—"}</code>
          </p>
        </div>
      ) : (
        <Code
          value={expr}
          onChange={(v) => onChange({ ...noBuilder(target), expr: v })}
          language="logql"
          label={`LogQL query ${target.refId}`}
          onRun={onRun}
          completions={completions}
        />
      )}
      <div className="ox-options">
        <label>
          Line limit
          <input
            type="number"
            min={1}
            max={5000}
            value={Number(target.maxLines ?? 1000)}
            onChange={(e) =>
              onChange({ ...target, maxLines: Number(e.target.value) })
            }
          />
        </label>
        <label>
          Order
          <select
            value={String(target.direction ?? "backward")}
            onChange={(e) => onChange({ ...target, direction: e.target.value })}
          >
            <option value="backward">Newest first</option>
            <option value="forward">Oldest first</option>
          </select>
        </label>
      </div>
    </div>
  );
}

// ---- TraceQL ----

function TraceQLEditor({
  ds,
  target,
  onChange,
  onRun,
}: {
  ds: Datasource;
  target: Target;
  onChange: (t: Target) => void;
  onRun: () => void;
}) {
  const [mode, setMode] = useState<"builder" | "conditions" | "code">(
    target.builder ? "conditions" : target.query ? "code" : "builder",
  );
  const services = useMeta(ds.uid, "services");
  const set = (k: string, v: unknown) =>
    onChange({
      ...noBuilder(target),
      [k]: v,
      query: mode === "code" ? target.query : "",
    });
  const id = useId();
  return (
    <div className="ox-editor">
      <ModeSwitch
        mode={mode}
        onMode={setMode}
        modes={[
          ["builder", "Search"],
          ["conditions", "Builder"],
          ["code", "Code"],
        ]}
      />
      {mode === "conditions" ? (
        <TraceBuilder target={target} services={services} onChange={onChange} />
      ) : mode === "builder" ? (
        <div className="ox-options ox-trace-fields">
          <label>
            Service
            <select
              value={String(target.serviceName ?? "")}
              onChange={(e) => set("serviceName", e.target.value)}
            >
              <option value="">Any service</option>
              {services.map((s) => (
                <option key={s}>{s}</option>
              ))}
            </select>
          </label>
          <label>
            Span name
            <input
              value={String(target.spanName ?? "")}
              onChange={(e) => set("spanName", e.target.value)}
            />
          </label>
          <label>
            Longer than
            <input
              value={String(target.minDuration ?? "")}
              placeholder="500ms"
              onChange={(e) => set("minDuration", e.target.value)}
            />
          </label>
          <label>
            Shorter than
            <input
              value={String(target.maxDuration ?? "")}
              placeholder="5s"
              onChange={(e) => set("maxDuration", e.target.value)}
            />
          </label>
          <label className="check" htmlFor={id + "-err"}>
            <input
              id={id + "-err"}
              type="checkbox"
              checked={!!target.errorsOnly}
              onChange={(e) => set("errorsOnly", e.target.checked)}
            />
            Errors only (status error)
          </label>
          <label>
            Limit
            <input
              type="number"
              min={1}
              max={1000}
              value={Number(target.limit ?? 20)}
              onChange={(e) => set("limit", Number(e.target.value))}
            />
          </label>
        </div>
      ) : (
        <>
          <Code
            value={String(target.query ?? "")}
            onChange={(v) => onChange({ ...noBuilder(target), query: v })}
            language="traceql"
            label={`TraceQL query or trace ID ${target.refId}`}
            onRun={onRun}
            completions={{ metrics: services }}
          />
          <p className="muted ox-small">
            A trace ID, or a span set such as{" "}
            {'{ resource.service.name = "api" && duration > 500ms }'}.
          </p>
        </>
      )}
    </div>
  );
}

// ---- SQL and others ----

function SQLEditor({
  target,
  onChange,
  onRun,
  ds,
}: {
  ds: Datasource;
  target: Target;
  onChange: (t: Target) => void;
  onRun: () => void;
}) {
  const tables = useMeta(ds.uid, "tables", {}, ds.capabilities?.tables ?? true);
  const visual = ds.queryLanguage === "sql";
  const [mode, setMode] = useState<"builder" | "code">(
    visual && (target.builder || !String(target.rawSql ?? "").trim())
      ? "builder"
      : "code",
  );
  return (
    <div className="ox-editor">
      {visual && <ModeSwitch mode={mode} onMode={setMode} />}
      {visual && mode === "builder" ? (
        <SQLBuilder
          ds={ds}
          target={target}
          tables={tables}
          onChange={onChange}
        />
      ) : (
        <Code
          value={String(target.rawSql ?? "")}
          onChange={(v) => onChange({ ...noBuilder(target), rawSql: v })}
          language="sql"
          label={`SQL query ${target.refId}`}
          onRun={onRun}
        />
      )}
      <div className="ox-options">
        <label>
          Format
          <select
            value={String(target.format ?? "table")}
            onChange={(e) => onChange({ ...target, format: e.target.value })}
          >
            <option value="table">Table</option>
            <option value="time_series">Time series</option>
          </select>
        </label>
        {tables.length > 0 && !(visual && mode === "builder") && (
          <p className="muted ox-small ox-detail">
            Tables: {tables.slice(0, 30).join(", ")}
          </p>
        )}
      </div>
      <p className="muted ox-small">
        Macros: $__timeFilter(column), $__timeFrom(), $__timeTo(), $__interval.
      </p>
    </div>
  );
}

// ---- Graphite ----

// GraphiteEditor edits one Graphite target. While the target is a plain
// metric path, the next level of the tree is offered as suggestions.
function GraphiteEditor({
  ds,
  target,
  onChange,
  onRun,
}: {
  ds: Datasource;
  target: Target;
  onChange: (t: Target) => void;
  onRun: () => void;
}) {
  const id = useId();
  const text = String(target.target ?? "");
  const plain = /^[\w.*{},-]*$/.test(text);
  const prefix = plain ? text.slice(0, text.lastIndexOf(".") + 1) : "";
  const nodes = useMeta(ds.uid, "find", { match: prefix + "*" }, plain);
  return (
    <div className="ox-editor">
      <div className="ox-options">
        <label className="ox-wide" htmlFor={id}>
          Target
          <input
            id={id}
            className="ox-mono"
            list={`${id}-nodes`}
            value={text}
            placeholder="sumSeries(servers.*.cpu.user)"
            spellCheck={false}
            onChange={(e) => onChange({ ...target, target: e.target.value })}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                onRun();
              }
            }}
          />
          <datalist id={`${id}-nodes`}>
            {nodes.slice(0, 200).map((n) => (
              <option key={n} value={prefix + n} />
            ))}
          </datalist>
        </label>
      </div>
      <p className="help-text">
        A metric path with wildcards ({"servers.*.cpu"}), a tag query
        (seriesByTag('name=cpu')) or functions such as
        aliasByNode(servers.*.cpu, 1). Press Enter to run.
      </p>
    </div>
  );
}

function JSONEditor({
  target,
  onChange,
  onRun,
}: {
  target: Target;
  onChange: (t: Target) => void;
  onRun: () => void;
}) {
  const { refId, datasource, ...rest } = target;
  const [text, setText] = useState(JSON.stringify(rest, null, 2));
  const [error, setError] = useState("");
  return (
    <div className="ox-editor">
      <label className="ox-json">
        Query fields (JSON) for {refId}
        <textarea
          rows={6}
          spellCheck={false}
          value={text}
          aria-invalid={!!error}
          onChange={(e) => {
            setText(e.target.value);
            try {
              const v = JSON.parse(e.target.value || "{}");
              if (typeof v !== "object" || Array.isArray(v) || v === null)
                throw new Error("An object is expected");
              setError("");
              onChange({ ...v, refId, datasource });
            } catch (err) {
              setError((err as Error).message);
            }
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" && e.shiftKey) {
              e.preventDefault();
              onRun();
            }
          }}
        />
      </label>
      {error && <p className="ox-field-error">Not valid JSON: {error}</p>}
    </div>
  );
}

// ---- Profiles (Pyroscope) ----

// isProfilesSource reports a profiles data source: the built-in one, or an
// external Pyroscope.
export const isProfilesSource = (ds: Datasource | undefined) =>
  !!ds &&
  (ds.uid === UID.profiles ||
    ds.kind === "pyroscope" ||
    ds.queryLanguage === "pyroscope");

// useProfileTypes lists profile types: the built-in source's from the
// Profiles API, an external one's through its metadata (profileTypes).
function useProfileTypes(ds: Datasource) {
  const builtin = ds.uid === UID.profiles;
  const external = useMeta(ds.uid, "profileTypes", {}, !builtin);
  const [types, setTypes] = useState<{ id: string; label: string }[]>([]);
  useEffect(() => {
    if (!builtin) return;
    let live = true;
    void loadTypes({ from: "now-24h", to: "now" })
      .then((t) => live && setTypes(t))
      .catch(() => live && setTypes([]));
    return () => {
      live = false;
    };
  }, [builtin]);
  return builtin ? types : external.map((id) => ({ id, label: id }));
}

function ProfilesEditor({
  ds,
  target,
  onChange,
  onRun,
}: {
  ds: Datasource;
  target: Target;
  onChange: (t: Target) => void;
  onRun: () => void;
}) {
  const types = useProfileTypes(ds);
  const id = useId();
  const type = String(target.profileTypeId ?? "");
  // Pick the best type (CPU) once the list is known.
  useEffect(() => {
    if (!type && types.length)
      onChange({
        ...target,
        profileTypeId: (
          types.find((t) => /^process_cpu:cpu:/.test(t.id)) ?? types[0]
        ).id,
      });
    // onChange and target are the latest by render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [types.length, type]);
  return (
    <div className="ox-editor">
      <div className="ox-options">
        <label>
          Profile Type
          {types.length ? (
            <select
              value={type}
              onChange={(e) =>
                onChange({ ...target, profileTypeId: e.target.value })
              }
            >
              {!types.some((t) => t.id === type) && (
                <option value={type}>{type || "Choose a type"}</option>
              )}
              {types.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.label}
                </option>
              ))}
            </select>
          ) : (
            <input
              value={type}
              placeholder="process_cpu:cpu:nanoseconds:cpu:nanoseconds"
              onChange={(e) =>
                onChange({ ...target, profileTypeId: e.target.value })
              }
            />
          )}
        </label>
        <label className="ox-wide" htmlFor={id}>
          Label selector
          <input
            id={id}
            className="ox-mono"
            value={String(target.labelSelector ?? "{}")}
            placeholder='{service_name="api"}'
            onChange={(e) =>
              onChange({ ...target, labelSelector: e.target.value })
            }
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                onRun();
              }
            }}
          />
        </label>
        <label>
          Show
          <select
            value={String(target.queryType ?? "both")}
            onChange={(e) => onChange({ ...target, queryType: e.target.value })}
          >
            <option value="both">Timeline and flame graph</option>
            <option value="flamegraph">Flame graph</option>
            <option value="metrics">Timeline</option>
          </select>
        </label>
      </div>
      {Array.isArray(target.spanSelector) && target.spanSelector.length > 0 && (
        <p className="muted ox-small">
          Narrowed to spans {(target.spanSelector as string[]).join(", ")}.{" "}
          <button
            type="button"
            className="text-button"
            onClick={() => onChange({ ...target, spanSelector: undefined })}
          >
            Show All Spans
          </button>
        </p>
      )}
    </div>
  );
}

// QueryEditor picks the editor for the data source's language.
export function QueryEditor(props: {
  ds: Datasource;
  target: Target;
  onChange: (t: Target) => void;
  onRun: () => void;
}) {
  if (isProfilesSource(props.ds)) return <ProfilesEditor {...props} />;
  switch (props.ds.queryLanguage) {
    case "promql":
      return <PromQLEditor {...props} />;
    case "logql":
      return <LogQLEditor {...props} />;
    case "traceql":
      return <TraceQLEditor {...props} />;
    case "sql":
    case "influxql":
      return <SQLEditor {...props} />;
    case "graphite":
      return <GraphiteEditor {...props} />;
    default:
      return <JSONEditor {...props} />;
  }
}

// QueryList edits a list of targets on one data source, A to Z. In a panel
// (panel set) each query can also be shifted back in time and expressions
// can be added over the queries' results; onInsert offers the query library.
export function QueryList({
  ds,
  targets,
  onChange,
  onRun,
  panel,
  onInsert,
}: {
  ds: Datasource;
  targets: Target[];
  onChange: (t: Target[]) => void;
  onRun: () => void;
  panel?: boolean;
  onInsert?: () => void;
}) {
  const set = (i: number, n: Target) =>
    onChange(targets.map((x, j) => (j === i ? n : x)));
  const refIds = targets.map((t) => t.refId);
  return (
    <div className="ox-queries">
      {targets.map((t, i) =>
        t.datasource?.uid === EXPR ? (
          <ExpressionEditor
            key={t.refId + "expr"}
            q={t}
            refIds={refIds.filter((x) => x !== t.refId)}
            onChange={(n) => set(i, n)}
            onRemove={() => onChange(targets.filter((_, j) => j !== i))}
          />
        ) : (
          <section
            className="ox-query"
            key={t.refId + ds.uid}
            aria-label={`Query ${t.refId}`}
          >
            <header>
              <strong>{t.refId}</strong>
              <label className="check">
                <input
                  type="checkbox"
                  checked={!t.hide}
                  onChange={(e) => set(i, { ...t, hide: !e.target.checked })}
                />
                {panel ? "Show this query" : "Run this query"}
              </label>
              {panel && (
                <label className="ox-shift">
                  Time shift
                  <input
                    value={String(t.timeShift ?? "")}
                    placeholder="e.g. 1d"
                    size={6}
                    onChange={(e) =>
                      set(i, { ...t, timeShift: e.target.value || undefined })
                    }
                  />
                </label>
              )}
              {targets.length > 1 && (
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`Remove query ${t.refId}`}
                  onClick={() => onChange(targets.filter((_, j) => j !== i))}
                >
                  <Trash2 size={16} />
                </button>
              )}
            </header>
            <QueryEditor
              ds={ds}
              target={t}
              onChange={(n) => set(i, n)}
              onRun={onRun}
            />
          </section>
        ),
      )}
      <div className="button-row">
        {targets.length < 26 && (
          <button
            type="button"
            onClick={() => onChange([...targets, newTarget(ds, targets)])}
          >
            <Plus size={16} aria-hidden="true" /> Add a Query
          </button>
        )}
        {panel && targets.length < 26 && (
          <button
            type="button"
            onClick={() =>
              onChange([
                ...targets,
                {
                  refId: nextRefId(targets),
                  datasource: { uid: EXPR, type: EXPR },
                  type: "math",
                  expression: "",
                },
              ])
            }
          >
            <Sigma size={16} aria-hidden="true" /> Add Expression
          </button>
        )}
        {onInsert && (
          <button type="button" onClick={onInsert}>
            <BookMarked size={16} aria-hidden="true" /> Insert From Library
          </button>
        )}
      </div>
      {panel && targets.some((t) => t.datasource?.uid === EXPR) && (
        <p className="help-text">
          Expressions run on the server over the other queries' results ($A
          names query A). Untick Show this query to use a query only as an
          expression's input.
        </p>
      )}
    </div>
  );
}
export function nextRefId(taken: Target[]) {
  for (let i = 0; i < 26; i++) {
    const r = String.fromCharCode(65 + i);
    if (!taken.some((t) => t.refId === r)) return r;
  }
  return "Z";
}

export function newTarget(ds: Datasource, taken: Target[] = []): Target {
  const t: Target = {
    refId: nextRefId(taken),
    datasource: { uid: ds.uid, type: ds.kind },
  };
  if (ds.queryLanguage === "promql" || ds.queryLanguage === "logql")
    t.expr = "";
  if (ds.queryLanguage === "traceql") t.limit = 20;
  if (isProfilesSource(ds)) {
    t.profileTypeId = "";
    t.labelSelector = "{}";
    t.queryType = "both";
  }
  if (ds.queryLanguage === "sql") {
    t.rawSql = "";
    t.format = "table";
  }
  // The JSON editor starts from each source's fields, so they can be
  // filled in rather than looked up.
  switch (ds.queryLanguage) {
    case "graphite":
      t.target = "";
      break;
    case "azuremonitor":
      t.queryType = "Azure Monitor";
      t.azureMonitor = {
        resources: [
          { resourceGroup: "", metricNamespace: "", resourceName: "" },
        ],
        metricName: "",
        aggregation: "Average",
        timeGrain: "auto",
      };
      break;
    case "cloudmonitoring":
      t.queryType = "timeSeriesList";
      t.timeSeriesList = {
        projectName: "",
        filters: ["metric.type", "=", ""],
        perSeriesAligner: "ALIGN_MEAN",
        alignmentPeriod: "cloud-monitoring-auto",
      };
      break;
    case "googlesheets":
      t.spreadsheet = "";
      t.range = "";
      t.cacheDurationSeconds = 300;
      break;
    case "csv":
      t.format = "table";
      t.useTimeFilter = false;
      break;
  }
  return t;
}
