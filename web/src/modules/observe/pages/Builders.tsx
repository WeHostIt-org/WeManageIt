// Visual query builders: SQL (table, columns, filters, grouping, time
// buckets, order and limit), LogQL (selector, line filters, parser, label
// filters and a metric) and TraceQL (conditions joined with and/or). Each
// writes its query text as it changes; the builder's fields are kept on the
// target (builder) so it reopens as it was.
import { useEffect, useState } from "react";
import { Plus, X } from "lucide-react";
import { metadata, type Datasource, type Target } from "./api";
import {
  buildLogPipeline,
  buildSQL,
  buildTraceQL,
  dialectOf,
  emptyLog,
  emptySQL,
  lineFilterOps,
  sqlAggregations,
  sqlOperators,
  traceFields,
  type LogBuild,
  type SQLBuild,
  type TraceBuild,
} from "./querybuild";

function useColumns(uid: string, table: string, enabled: boolean) {
  const [cols, setCols] = useState<string[]>([]);
  useEffect(() => {
    if (!table || !enabled) {
      setCols([]);
      return;
    }
    let live = true;
    metadata(uid, "columns", { params: { table } })
      .then((c) => live && setCols(c))
      .catch(() => live && setCols([]));
    return () => {
      live = false;
    };
  }, [uid, table, enabled]);
  return cols;
}

function RemoveButton({
  label,
  onClick,
}: {
  label: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      className="icon-button"
      aria-label={label}
      onClick={onClick}
    >
      <X size={16} />
    </button>
  );
}

function ColumnInput({
  value,
  onChange,
  label,
  listId,
  allowStar,
}: {
  value: string;
  onChange: (v: string) => void;
  columns?: string[];
  label: string;
  listId: string;
  allowStar?: boolean;
}) {
  return (
    <label>
      {label}
      <input
        value={value}
        list={listId}
        placeholder={allowStar ? "* or a column" : "Column"}
        onChange={(e) => onChange(e.target.value)}
      />
    </label>
  );
}

const replaceAt = <T,>(list: T[], i: number, v: T) =>
  list.map((x, j) => (j === i ? v : x));

// ---- SQL ----

export function SQLBuilder({
  ds,
  target,
  tables,
  onChange,
}: {
  ds: Datasource;
  target: Target;
  tables: string[];
  onChange: (t: Target) => void;
}) {
  const b: SQLBuild = {
    ...emptySQL(),
    ...((target.builder as SQLBuild) ?? {}),
  };
  const dialect = dialectOf(ds.kind);
  const columns = useColumns(ds.uid, b.table, ds.capabilities?.tables ?? true);
  const listId = `sql-cols-${target.refId}-${ds.uid}`;
  const set = (n: Partial<SQLBuild>) => {
    const next = { ...b, ...n };
    onChange({
      ...target,
      builder: next,
      rawSql: buildSQL(next, dialect),
      format:
        next.timeColumn && next.timeBucket ? "time_series" : target.format,
    });
  };
  return (
    <div className="ox-builder ox-sql-builder">
      <datalist id={listId}>
        {columns.map((c) => (
          <option key={c} value={c} />
        ))}
      </datalist>
      <div className="ox-options">
        <label>
          Table
          <input
            value={b.table}
            list={`${listId}-tables`}
            onChange={(e) => set({ table: e.target.value })}
            placeholder="schema.table"
          />
          <datalist id={`${listId}-tables`}>
            {tables.map((t) => (
              <option key={t} value={t} />
            ))}
          </datalist>
        </label>
        <ColumnInput
          label="Time column"
          value={b.timeColumn}
          columns={columns}
          listId={listId}
          onChange={(v) => set({ timeColumn: v })}
        />
        <label>
          Time bucket
          <select
            value={b.timeBucket}
            onChange={(e) => set({ timeBucket: e.target.value })}
            disabled={!b.timeColumn}
          >
            <option value="">No bucket</option>
            <option value="auto">Automatic (the panel interval)</option>
            {["1m", "5m", "15m", "1h", "1d"].map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        </label>
      </div>
      <fieldset className="ox-rows">
        <legend>Columns</legend>
        {b.columns.map((c, i) => (
          <div className="ox-options" key={i}>
            <label>
              Aggregation
              <select
                value={c.aggregation}
                onChange={(e) =>
                  set({
                    columns: replaceAt(b.columns, i, {
                      ...c,
                      aggregation: e.target.value,
                    }),
                  })
                }
              >
                {sqlAggregations.map((a) => (
                  <option key={a} value={a}>
                    {a || "None"}
                  </option>
                ))}
              </select>
            </label>
            <ColumnInput
              label="Column"
              value={c.column}
              columns={columns}
              listId={listId}
              allowStar
              onChange={(v) =>
                set({ columns: replaceAt(b.columns, i, { ...c, column: v }) })
              }
            />
            <label>
              Alias
              <input
                value={c.alias}
                onChange={(e) =>
                  set({
                    columns: replaceAt(b.columns, i, {
                      ...c,
                      alias: e.target.value,
                    }),
                  })
                }
              />
            </label>
            {b.columns.length > 1 && (
              <RemoveButton
                label={`Remove column ${i + 1}`}
                onClick={() =>
                  set({ columns: b.columns.filter((_, j) => j !== i) })
                }
              />
            )}
          </div>
        ))}
        <button
          type="button"
          onClick={() =>
            set({
              columns: [
                ...b.columns,
                { column: "", aggregation: "", alias: "" },
              ],
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> Add Column
        </button>
      </fieldset>
      <fieldset className="ox-rows">
        <legend>Filters</legend>
        {b.filters.map((f, i) => (
          <div className="ox-options" key={i}>
            <ColumnInput
              label="Column"
              value={f.column}
              columns={columns}
              listId={listId}
              onChange={(v) =>
                set({ filters: replaceAt(b.filters, i, { ...f, column: v }) })
              }
            />
            <label>
              Operator
              <select
                value={f.op}
                onChange={(e) =>
                  set({
                    filters: replaceAt(b.filters, i, {
                      ...f,
                      op: e.target.value,
                    }),
                  })
                }
              >
                {sqlOperators.map((o) => (
                  <option key={o}>{o}</option>
                ))}
              </select>
            </label>
            {!f.op.startsWith("IS ") && (
              <label>
                Value
                <input
                  value={f.value}
                  onChange={(e) =>
                    set({
                      filters: replaceAt(b.filters, i, {
                        ...f,
                        value: e.target.value,
                      }),
                    })
                  }
                />
              </label>
            )}
            <RemoveButton
              label={`Remove filter ${i + 1}`}
              onClick={() =>
                set({ filters: b.filters.filter((_, j) => j !== i) })
              }
            />
          </div>
        ))}
        <button
          type="button"
          onClick={() =>
            set({ filters: [...b.filters, { column: "", op: "=", value: "" }] })
          }
        >
          <Plus size={16} aria-hidden="true" /> Add Filter
        </button>
      </fieldset>
      <div className="ox-options">
        <label>
          Group by
          <input
            value={b.groupBy.join(", ")}
            placeholder="host, region"
            onChange={(e) =>
              set({ groupBy: e.target.value.split(",").map((s) => s.trim()) })
            }
          />
        </label>
        <ColumnInput
          label="Order by"
          value={b.orderBy}
          columns={columns}
          listId={listId}
          onChange={(v) => set({ orderBy: v })}
        />
        <label className="check">
          <input
            type="checkbox"
            checked={b.orderDesc}
            onChange={(e) => set({ orderDesc: e.target.checked })}
          />
          Descending
        </label>
        <label>
          Limit
          <input
            type="number"
            min={0}
            max={100000}
            value={b.limit}
            onChange={(e) =>
              set({ limit: Math.max(0, Number(e.target.value)) })
            }
          />
        </label>
      </div>
      <p className="help-text">
        Group by applies when a column has an aggregation. A time bucket groups
        rows with $__timeGroup and keeps them to the time range with
        $__timeFilter.
      </p>
      <pre className="ox-preview">
        <code>{String(target.rawSql ?? "") || "Choose a table."}</code>
      </pre>
    </div>
  );
}

// ---- LogQL ----

export function LogBuilder({
  target,
  labels,
  onChange,
}: {
  target: Target;
  labels: string[];
  onChange: (t: Target) => void;
}) {
  const b: LogBuild = {
    ...emptyLog(),
    ...((target.builder as LogBuild) ?? {}),
  };
  const set = (n: Partial<LogBuild>) => {
    const next = { ...b, ...n };
    onChange({ ...target, builder: next, expr: buildLogPipeline(next) });
  };
  const listId = `log-labels-${target.refId}`;
  const labelRows = (
    key: "selector" | "labelFilters",
    ops: string[],
    legend: string,
    addLabel: string,
  ) => (
    <fieldset className="ox-rows">
      <legend>{legend}</legend>
      {b[key].map((l, i) => (
        <div className="ox-options" key={i}>
          <label>
            Label
            <input
              value={l.label}
              list={listId}
              onChange={(e) =>
                set({
                  [key]: replaceAt(b[key], i, { ...l, label: e.target.value }),
                })
              }
            />
          </label>
          <label>
            Operator
            <select
              value={l.op}
              onChange={(e) =>
                set({
                  [key]: replaceAt(b[key], i, { ...l, op: e.target.value }),
                })
              }
            >
              {ops.map((o) => (
                <option key={o}>{o}</option>
              ))}
            </select>
          </label>
          <label>
            Value
            <input
              value={l.value}
              onChange={(e) =>
                set({
                  [key]: replaceAt(b[key], i, { ...l, value: e.target.value }),
                })
              }
            />
          </label>
          <RemoveButton
            label={`Remove ${legend.toLowerCase()} ${i + 1}`}
            onClick={() => set({ [key]: b[key].filter((_, j) => j !== i) })}
          />
        </div>
      ))}
      <button
        type="button"
        onClick={() =>
          set({ [key]: [...b[key], { label: "", op: "=", value: "" }] })
        }
      >
        <Plus size={16} aria-hidden="true" /> {addLabel}
      </button>
    </fieldset>
  );
  return (
    <div className="ox-builder">
      <datalist id={listId}>
        {labels.map((l) => (
          <option key={l} value={l} />
        ))}
      </datalist>
      {labelRows(
        "selector",
        ["=", "!=", "=~", "!~"],
        "Streams",
        "Add Stream Label",
      )}
      <fieldset className="ox-rows">
        <legend>Line filters</legend>
        {b.lineFilters.map((f, i) => (
          <div className="ox-options" key={i}>
            <label>
              Line
              <select
                value={f.op}
                onChange={(e) =>
                  set({
                    lineFilters: replaceAt(b.lineFilters, i, {
                      ...f,
                      op: e.target.value,
                    }),
                  })
                }
              >
                {lineFilterOps.map(([op, words]) => (
                  <option key={op} value={op}>
                    {words}
                  </option>
                ))}
              </select>
            </label>
            <label className="ox-wide">
              Text
              <input
                value={f.text}
                onChange={(e) =>
                  set({
                    lineFilters: replaceAt(b.lineFilters, i, {
                      ...f,
                      text: e.target.value,
                    }),
                  })
                }
              />
            </label>
            <RemoveButton
              label={`Remove line filter ${i + 1}`}
              onClick={() =>
                set({ lineFilters: b.lineFilters.filter((_, j) => j !== i) })
              }
            />
          </div>
        ))}
        <button
          type="button"
          onClick={() =>
            set({ lineFilters: [...b.lineFilters, { op: "|=", text: "" }] })
          }
        >
          <Plus size={16} aria-hidden="true" /> Add Line Filter
        </button>
      </fieldset>
      <div className="ox-options">
        <label>
          Parser
          <select
            value={b.parser}
            onChange={(e) =>
              set({ parser: e.target.value as LogBuild["parser"] })
            }
          >
            <option value="">None</option>
            <option value="json">JSON</option>
            <option value="logfmt">logfmt</option>
            <option value="pattern">Pattern</option>
            <option value="regexp">Regular expression</option>
          </select>
        </label>
        {(b.parser === "pattern" || b.parser === "regexp") && (
          <label className="ox-wide">
            {b.parser === "pattern" ? "Pattern" : "Expression"}
            <input
              value={b.parserArg}
              placeholder={
                b.parser === "pattern"
                  ? "<ip> - <_> <status>"
                  : "(?P<status>\\d{3})"
              }
              onChange={(e) => set({ parserArg: e.target.value })}
            />
          </label>
        )}
      </div>
      {b.parser &&
        labelRows(
          "labelFilters",
          ["=", "!=", "=~", "!~", ">", ">=", "<", "<="],
          "Label filters",
          "Add Label Filter",
        )}
      <div className="ox-options">
        <label className="ox-wide">
          Line format
          <input
            value={b.lineFormat}
            placeholder="{{.status}} {{.path}}"
            onChange={(e) => set({ lineFormat: e.target.value })}
          />
        </label>
      </div>
      <div className="ox-options">
        <label>
          Metric
          <select
            value={b.metric}
            onChange={(e) =>
              set({ metric: e.target.value as LogBuild["metric"] })
            }
          >
            <option value="">None: show the lines</option>
            <option value="count_over_time">Count lines</option>
            <option value="rate">Lines per second</option>
            <option value="bytes_over_time">Bytes</option>
            <option value="bytes_rate">Bytes per second</option>
          </select>
        </label>
        {b.metric && (
          <>
            <label>
              Over
              <input
                value={b.range}
                size={5}
                onChange={(e) => set({ range: e.target.value })}
              />
            </label>
            <label>
              Sum by
              <input
                value={b.sumBy.join(", ")}
                list={listId}
                placeholder="service, level"
                onChange={(e) =>
                  set({ sumBy: e.target.value.split(",").map((s) => s.trim()) })
                }
              />
            </label>
          </>
        )}
      </div>
      <p className="ox-preview">
        <span className="muted">Query: </span>
        <code>{String(target.expr ?? "") || "—"}</code>
      </p>
    </div>
  );
}

// ---- TraceQL ----

export function TraceBuilder({
  target,
  services,
  onChange,
}: {
  target: Target;
  services: string[];
  onChange: (t: Target) => void;
}) {
  const b: TraceBuild = (target.builder as TraceBuild | undefined) ?? {
    all: true,
    conditions: [{ field: "resource.service.name", op: "=", value: "" }],
  };
  const set = (n: Partial<TraceBuild>) => {
    const next = { ...b, ...n };
    onChange({ ...target, builder: next, query: buildTraceQL(next) });
  };
  const listId = `trace-fields-${target.refId}`;
  return (
    <div className="ox-builder">
      <datalist id={listId}>
        {traceFields.map((f) => (
          <option key={f} value={f} />
        ))}
      </datalist>
      <datalist id={listId + "-services"}>
        {services.map((s) => (
          <option key={s} value={s} />
        ))}
      </datalist>
      <fieldset className="ox-rows">
        <legend>Spans where</legend>
        <div
          className="button-row"
          role="group"
          aria-label="Join conditions with"
        >
          <button
            type="button"
            aria-pressed={b.all}
            onClick={() => set({ all: true })}
          >
            All conditions
          </button>
          <button
            type="button"
            aria-pressed={!b.all}
            onClick={() => set({ all: false })}
          >
            Any condition
          </button>
        </div>
        {b.conditions.map((c, i) => (
          <div className="ox-options" key={i}>
            <label>
              Field
              <input
                value={c.field}
                list={listId}
                onChange={(e) =>
                  set({
                    conditions: replaceAt(b.conditions, i, {
                      ...c,
                      field: e.target.value,
                    }),
                  })
                }
              />
            </label>
            <label>
              Operator
              <select
                value={c.op}
                onChange={(e) =>
                  set({
                    conditions: replaceAt(b.conditions, i, {
                      ...c,
                      op: e.target.value,
                    }),
                  })
                }
              >
                {["=", "!=", "=~", "!~", ">", ">=", "<", "<="].map((o) => (
                  <option key={o}>{o}</option>
                ))}
              </select>
            </label>
            <label>
              Value
              <input
                value={c.value}
                list={
                  c.field === "resource.service.name"
                    ? listId + "-services"
                    : undefined
                }
                placeholder={
                  c.field === "duration"
                    ? "500ms"
                    : c.field === "status"
                      ? "error"
                      : ""
                }
                onChange={(e) =>
                  set({
                    conditions: replaceAt(b.conditions, i, {
                      ...c,
                      value: e.target.value,
                    }),
                  })
                }
              />
            </label>
            <RemoveButton
              label={`Remove condition ${i + 1}`}
              onClick={() =>
                set({ conditions: b.conditions.filter((_, j) => j !== i) })
              }
            />
          </div>
        ))}
        <button
          type="button"
          onClick={() =>
            set({
              conditions: [...b.conditions, { field: "", op: "=", value: "" }],
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> Add Condition
        </button>
      </fieldset>
      <p className="ox-preview">
        <span className="muted">Query: </span>
        <code>{String(target.query ?? "") || "{ }"}</code>
      </p>
    </div>
  );
}
