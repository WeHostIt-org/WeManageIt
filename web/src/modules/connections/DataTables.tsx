// DataTables is Database Studio for a workspace's data tables: the
// PostgreSQL resource a workspace admin chose, its schemas and tables in a
// tree, each table's rows (edited by primary key), its structure (changes
// are previewed as SQL before they run), a SQL console and how often each
// table was read and written. The database's credentials stay on Core.
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Database, Pencil, Play, Plus, Table2, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Facts, Panel, Status, Tabs } from "../../components/workspace";
import { WorkspaceTitle } from "../workspaces/WorkspaceHome";
import type { Workspace } from "../workspaces/shared";
import type { ConnectionResource } from "./Connections";
import "./connections.css";
import { HelpTip } from "../../components/HelpTip";

type Config = {
  configured: boolean;
  resourceId: string;
  resource: string;
  searchPath: string[];
  configuredBy: string;
  configuredAt: string | null;
  error?: string;
};
type Column = {
  name: string;
  type: string;
  nullable: boolean;
  default: string | null;
};
type TableInfo = {
  name: string;
  kind: string;
  rows: number;
  columns: Column[];
  key: string[];
};
type SchemaInfo = { name: string; tables: TableInfo[] };
export type Result = {
  columns: { name: string; type: string }[];
  rows: unknown[][];
  affected: number;
  truncated: boolean;
  milliseconds: number;
  reads: string[] | null;
  writes: string[] | null;
};
type Asset = {
  name: string;
  reads: number;
  writes: number;
  lastReadAt: string | null;
  lastReadBy: string;
  lastReadJob: string | null;
  lastWriteAt: string | null;
  lastWriteBy: string;
  lastWriteJob: string | null;
};
type NewColumn = {
  name: string;
  type: string;
  nullable: boolean;
  default: string;
  key: boolean;
};
const types = [
  "text",
  "varchar(255)",
  "integer",
  "bigint",
  "smallint",
  "numeric",
  "real",
  "double precision",
  "boolean",
  "date",
  "timestamp",
  "timestamptz",
  "time",
  "interval",
  "uuid",
  "jsonb",
  "json",
  "bytea",
  "inet",
  "serial",
  "bigserial",
  "text[]",
  "integer[]",
];
const defaults = [
  "",
  "now()",
  "gen_random_uuid()",
  "true",
  "false",
  "0",
  "''",
  "'{}'::jsonb",
];
const rank = (role: string) =>
  ({ viewer: 1, operator: 2, developer: 3, admin: 4, owner: 5 })[role] ?? 0;
const times = (n: number) => (n === 1 ? "once" : `${n} times`);
const cell = (v: unknown) =>
  v === null || v === undefined
    ? "NULL"
    : typeof v === "object"
      ? JSON.stringify(v)
      : String(v);

export function ResultTable({
  result,
  label,
}: {
  result: Result;
  label: string;
}) {
  if (result.columns.length === 0)
    return (
      <p className="muted cn-none">
        {result.affected} row{result.affected === 1 ? "" : "s"} affected ·{" "}
        {result.milliseconds} ms
      </p>
    );
  return (
    <>
      <TableWrap className="flush cn-grid" grid>
        <table aria-label={label}>
          <thead>
            <tr>
              {result.columns.map((c) => (
                <th key={c.name} title={c.type}>
                  {c.name}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {result.rows.map((r, i) => (
              <tr key={i}>
                {r.map((v, j) => (
                  <td key={j} className={v === null ? "muted" : ""}>
                    {cell(v)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      <p className="muted small cn-none">
        {result.rows.length} row{result.rows.length === 1 ? "" : "s"}
        {result.truncated && " (the first 1000)"} · {result.milliseconds} ms
      </p>
    </>
  );
}

function Configure({
  workspace,
  config,
  onSaved,
  onClose,
}: {
  workspace: Workspace;
  config: Config;
  onSaved: () => void;
  onClose: () => void;
}) {
  const [resources, setResources] = useState<ConnectionResource[]>([]),
    [resourceId, setResourceId] = useState(config.resourceId),
    [path, setPath] = useState(
      (config.searchPath ?? []).join(", ") || "public",
    ),
    [error, setError] = useState("");
  useEffect(() => {
    api<ConnectionResource[]>(
      `/connection-resources?workspaceId=${workspace.id}&type=postgresql`,
    )
      .then((l) => setResources(l.filter((r) => r.access !== "read")))
      .catch((e) => setError(message(e)));
  }, [workspace.id]);
  return (
    <Modal title="Data Tables Database" onClose={onClose}>
      <form
        className="cn-form"
        onSubmit={(e) => {
          e.preventDefault();
          api(`/workspaces/${workspace.id}/datatables`, "PUT", {
            resourceId,
            searchPath: path
              .split(",")
              .map((s) => s.trim())
              .filter(Boolean),
          })
            .then(onSaved)
            .catch((e) => setError(message(e)));
        }}
      >
        <ErrorBox error={error} />
        <HelpTip doc="connections" className="muted small">
          The workspace's tables live in one of its PostgreSQL resources.
          Queries use it as you, checked each time.
        </HelpTip>
        <Field label="PostgreSQL resource">
          <select
            value={resourceId}
            required
            onChange={(e) => setResourceId(e.target.value)}
          >
            <option value="">Choose a database</option>
            {resources.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          helpDoc="connections"
          label="Schemas"
          hint="The search path, first first: unqualified table names resolve in these schemas."
        >
          <input value={path} onChange={(e) => setPath(e.target.value)} />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={!resourceId}>
            Use This Database
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ColumnFields({
  value,
  onChange,
  withKey,
}: {
  value: NewColumn;
  onChange: (c: NewColumn) => void;
  withKey: boolean;
}) {
  return (
    <div className="cn-column">
      <input
        aria-label="Column name"
        value={value.name}
        required
        pattern="[A-Za-z_][A-Za-z0-9_$]*"
        onChange={(e) => onChange({ ...value, name: e.target.value })}
      />
      <select
        aria-label="Column type"
        value={value.type}
        onChange={(e) => onChange({ ...value, type: e.target.value })}
      >
        {types.map((t) => (
          <option key={t}>{t}</option>
        ))}
      </select>
      <select
        aria-label="Column default"
        value={value.default}
        onChange={(e) => onChange({ ...value, default: e.target.value })}
      >
        {defaults.map((d) => (
          <option key={d} value={d}>
            {d ? "default " + d : "no default"}
          </option>
        ))}
      </select>
      <label className="check">
        <input
          type="checkbox"
          checked={value.nullable}
          onChange={(e) => onChange({ ...value, nullable: e.target.checked })}
        />
        Nullable
      </label>
      {withKey && (
        <label className="check">
          <input
            type="checkbox"
            checked={value.key}
            onChange={(e) => onChange({ ...value, key: e.target.checked })}
          />
          Key
        </label>
      )}
    </div>
  );
}

// Change previews a schema change's SQL before it runs.
function Change({
  workspace,
  title,
  body,
  onDone,
  onClose,
  children,
}: {
  workspace: Workspace;
  title: string;
  body: () => Record<string, unknown>;
  onDone: () => void;
  onClose: () => void;
  children?: React.ReactNode;
}) {
  const [sql, setSQL] = useState(""),
    [error, setError] = useState("");
  const path = `/workspaces/${workspace.id}/datatables/change`;
  async function preview(e: FormEvent) {
    e.preventDefault();
    try {
      const out = await api<{ sql: string }>(path, "POST", {
        ...body(),
        preview: true,
      });
      setSQL(out.sql);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={title} onClose={onClose} wide>
      <form className="cn-form" onSubmit={preview}>
        <ErrorBox error={error} />
        {children}
        {sql && (
          <pre className="cn-schema" aria-label="Statement">
            {sql}
          </pre>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button>Preview SQL</button>
          <button
            type="button"
            className="primary"
            disabled={!sql}
            onClick={() =>
              void api(path, "POST", body())
                .then(onDone)
                .catch((e) => setError(message(e)))
            }
          >
            Run It
          </button>
        </div>
      </form>
    </Modal>
  );
}

function RowEditor({
  table,
  row,
  onSave,
  onClose,
}: {
  table: TableInfo;
  row: Record<string, unknown> | null;
  onSave: (values: Record<string, unknown>) => Promise<void>;
  onClose: () => void;
}) {
  const [values, setValues] = useState<Record<string, string>>(
      Object.fromEntries(
        table.columns.map((c) => [
          c.name,
          row && row[c.name] !== null && row[c.name] !== undefined
            ? cell(row[c.name])
            : "",
        ]),
      ),
    ),
    [nulls, setNulls] = useState<string[]>(
      row
        ? table.columns.filter((c) => row[c.name] === null).map((c) => c.name)
        : [],
    ),
    [error, setError] = useState("");
  return (
    <Modal title={row ? "Edit Row" : "Add a Row"} onClose={onClose}>
      <form
        className="cn-form"
        onSubmit={(e) => {
          e.preventDefault();
          const out: Record<string, unknown> = {};
          for (const c of table.columns) {
            const changed =
              !row ||
              cell(row[c.name]) !== values[c.name] ||
              nulls.includes(c.name) !== (row[c.name] === null);
            if (!changed) continue;
            if (nulls.includes(c.name)) out[c.name] = null;
            else if (values[c.name] !== "" || row) out[c.name] = values[c.name];
          }
          onSave(out).catch((e) => setError(message(e)));
        }}
      >
        <ErrorBox error={error} />
        {table.columns.map((c) => (
          <div className="field" key={c.name}>
            <label>
              <span className="field-label">
                {c.name}{" "}
                <small className="muted">
                  {c.type}
                  {table.key.includes(c.name) ? " · key" : ""}
                </small>
              </span>
              <input
                value={values[c.name]}
                disabled={nulls.includes(c.name)}
                placeholder={c.default ? "default " + c.default : ""}
                onChange={(e) =>
                  setValues({ ...values, [c.name]: e.target.value })
                }
              />
            </label>
            {c.nullable && (
              <label className="check small">
                <input
                  type="checkbox"
                  checked={nulls.includes(c.name)}
                  onChange={(e) =>
                    setNulls(
                      e.target.checked
                        ? [...nulls, c.name]
                        : nulls.filter((n) => n !== c.name),
                    )
                  }
                />
                NULL
              </label>
            )}
          </div>
        ))}
        <HelpTip doc="connections" className="muted small">
          Values are sent as text; PostgreSQL converts them to each column's
          type. Empty fields use the column's default.
        </HelpTip>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">{row ? "Save Row" : "Add Row"}</button>
        </div>
      </form>
    </Modal>
  );
}

export default function DataTables({ workspace }: { workspace: Workspace }) {
  const [config, setConfig] = useState<Config | null>(null),
    [schemas, setSchemas] = useState<SchemaInfo[]>([]),
    [selected, setSelected] = useState<{
      schema: string;
      table: string;
    } | null>(null),
    [tab, setTab] = useState("data"),
    [data, setData] = useState<Result | null>(null),
    [offset, setOffset] = useState(0),
    [sql, setSQL] = useState("SELECT * FROM "),
    [params, setParams] = useState(""),
    [consoleResult, setConsoleResult] = useState<Result | null>(null),
    [assets, setAssets] = useState<Asset[]>([]),
    [editing, setEditing] = useState<
      Record<string, unknown> | null | undefined
    >(undefined),
    [modal, setModal] = useState(""),
    [newTable, setNewTable] = useState({
      schema: "",
      name: "",
      columns: [
        {
          name: "id",
          type: "bigserial",
          nullable: false,
          default: "",
          key: true,
        },
      ] as NewColumn[],
    }),
    [newColumn, setNewColumn] = useState<NewColumn>({
      name: "",
      type: "text",
      nullable: true,
      default: "",
      key: false,
    }),
    [error, setError] = useState("");
  const base = `/workspaces/${workspace.id}/datatables`;
  const role = rank(workspace.role);
  const develop = role >= 3;
  async function load() {
    try {
      const c = await api<Config>(base);
      setConfig(c);
      if (c.configured && !c.error && develop)
        setSchemas(await api<SchemaInfo[]>(`${base}/schema`));
      setAssets(await api<Asset[]>(`${base}/assets`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setSelected(null);
    void load();
  }, [workspace.id]);
  const table = useMemo(
    () =>
      schemas
        .find((s) => s.name === selected?.schema)
        ?.tables.find((t) => t.name === selected?.table) ?? null,
    [schemas, selected],
  );
  async function browse(at = offset) {
    if (!selected) return;
    try {
      const order = table?.key[0] ?? "";
      setData(
        await api<Result>(
          `${base}/rows?schema=${encodeURIComponent(selected.schema)}&table=${encodeURIComponent(selected.table)}&offset=${at}&limit=100` +
            (order ? "&order=" + encodeURIComponent(order) : ""),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setOffset(0);
    setData(null);
    if (selected) void browse(0);
  }, [selected?.schema, selected?.table, table?.key.join()]);
  const rowObject = (r: unknown[]) =>
    Object.fromEntries((data?.columns ?? []).map((c, i) => [c.name, r[i]]));
  async function saveRow(values: Record<string, unknown>) {
    if (!selected || !table) return;
    const row = editing;
    await api(`${base}/rows`, row ? "PUT" : "POST", {
      ...selected,
      values,
      ...(row
        ? { key: Object.fromEntries(table.key.map((k) => [k, row[k]])) }
        : {}),
    });
    setEditing(undefined);
    await browse();
  }
  async function runConsole(e: FormEvent) {
    e.preventDefault();
    try {
      const p = params.trim() ? JSON.parse(params) : [];
      setConsoleResult(
        await api<Result>(`${base}/query`, "POST", {
          sql,
          params: Array.isArray(p) ? p : [p],
        }),
      );
      setError("");
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  const asset = (name: string) => assets.find((a) => a.name === name);
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="Data Tables"
        description="The workspace's PostgreSQL tables: browse, edit and change them, and query them from runs with wmi.datatable."
        action={
          config?.configured &&
          !config.error &&
          develop && (
            <button
              onClick={() => {
                setNewTable({
                  ...newTable,
                  schema: config.searchPath[0] ?? "public",
                });
                setModal("table");
              }}
            >
              <Plus size={18} />
              New Table
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {config && (
        <Panel
          title="Database"
          action={
            role >= 4 && (
              <button onClick={() => setModal("configure")}>
                {config.configured ? "Change" : "Choose a Database"}
              </button>
            )
          }
        >
          {config.configured ? (
            <>
              <Facts
                items={[
                  ["Resource", config.resource],
                  ["Schemas", config.searchPath.join(", ")],
                  [
                    "Chosen by",
                    <span key="c">
                      {config.configuredBy}
                      {config.configuredAt && (
                        <>
                          {" "}
                          · <Ago at={config.configuredAt} />
                        </>
                      )}
                    </span>,
                  ],
                ]}
              />
              {config.error && <Status tone="bad">{config.error}</Status>}
            </>
          ) : (
            <p className="muted">
              {role >= 4
                ? "Choose a PostgreSQL resource of this workspace for its data tables."
                : "A workspace admin chooses this workspace's database."}
            </p>
          )}
        </Panel>
      )}
      {config?.configured && !config.error && !develop && (
        <Panel title="Tables" flush className="cn-storage-files">
          {assets.length === 0 ? (
            <Empty title="No Table History Yet">No reads or writes yet.</Empty>
          ) : (
            <AssetTable assets={assets} />
          )}
        </Panel>
      )}
      {config?.configured && !config.error && develop && (
        <div className="cn-studio">
          <Panel title="Tables" flush className="cn-tree">
            <nav aria-label="Tables">
              {schemas.map((s) => (
                <div key={s.name}>
                  <p className="cn-schema-name">
                    <Database size={14} aria-hidden="true" /> {s.name}
                  </p>
                  {s.tables.length === 0 && (
                    <p className="muted small cn-indent">No tables</p>
                  )}
                  {s.tables.map((t) => (
                    <button
                      key={t.name}
                      className={
                        "cn-tree-item" +
                        (selected?.schema === s.name &&
                        selected.table === t.name
                          ? " selected"
                          : "")
                      }
                      aria-current={
                        selected?.schema === s.name && selected.table === t.name
                          ? "true"
                          : undefined
                      }
                      onClick={() =>
                        setSelected({ schema: s.name, table: t.name })
                      }
                    >
                      <Table2 size={14} aria-hidden="true" /> {t.name}
                      {t.kind !== "table" && (
                        <span className="kind-tag">{t.kind}</span>
                      )}
                    </button>
                  ))}
                </div>
              ))}
            </nav>
          </Panel>
          <div className="cn-studio-main">
            <Tabs
              label="Database studio"
              tabs={[
                { id: "data", label: "Data" },
                { id: "structure", label: "Structure" },
                { id: "sql", label: "SQL" },
                {
                  id: "history",
                  label: "History",
                  badge: assets.length || undefined,
                },
              ]}
              active={tab}
              onChange={(next) => {
                setTab(next);
                if (next === "history")
                  void api<Asset[]>(`${base}/assets`)
                    .then(setAssets)
                    .catch((e) => setError(message(e)));
              }}
            >
              {tab === "data" && (
                <Panel
                  title={
                    selected ? `${selected.schema}.${selected.table}` : "Rows"
                  }
                  flush
                  meta={
                    table &&
                    `${table.rows >= 0 ? "about " + table.rows + " rows" : "rows not counted yet"}`
                  }
                  action={
                    table?.kind === "table" && (
                      <button onClick={() => setEditing(null)}>
                        <Plus size={16} /> Add Row
                      </button>
                    )
                  }
                >
                  {!selected ? (
                    <Empty title="Choose a Table">
                      Pick a table on the left to browse its rows.
                    </Empty>
                  ) : data && table ? (
                    <>
                      <TableWrap className="flush cn-grid" grid>
                        <table aria-label="Rows">
                          <thead>
                            <tr>
                              {data.columns.map((c) => (
                                <th key={c.name} title={c.type}>
                                  {c.name}
                                </th>
                              ))}
                              <th aria-label="Actions" />
                            </tr>
                          </thead>
                          <tbody>
                            {data.rows.map((r, i) => (
                              <tr key={i}>
                                {r.map((v, j) => (
                                  <td
                                    key={j}
                                    className={v === null ? "muted" : ""}
                                  >
                                    {cell(v)}
                                  </td>
                                ))}
                                <td>
                                  {table.key.length > 0 &&
                                    table.kind === "table" && (
                                      <span className="button-row">
                                        <button
                                          className="icon-button"
                                          aria-label={`Edit row ${i + 1}`}
                                          onClick={() =>
                                            setEditing(rowObject(r))
                                          }
                                        >
                                          <Pencil size={16} />
                                        </button>
                                        <button
                                          className="icon-button"
                                          aria-label={`Delete row ${i + 1}`}
                                          onClick={() =>
                                            void api(`${base}/rows`, "DELETE", {
                                              ...selected,
                                              key: Object.fromEntries(
                                                table.key.map((k) => [
                                                  k,
                                                  rowObject(r)[k],
                                                ]),
                                              ),
                                            })
                                              .then(() => browse())
                                              .catch((e) =>
                                                setError(message(e)),
                                              )
                                          }
                                        >
                                          <Trash2 size={16} />
                                        </button>
                                      </span>
                                    )}
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </TableWrap>
                      {table.key.length === 0 && table.kind === "table" && (
                        <p className="muted small cn-none">
                          This table has no primary key, so rows are edited in
                          the SQL console.
                        </p>
                      )}
                      <div className="form-actions cn-more">
                        <button
                          disabled={offset === 0}
                          onClick={() => {
                            const at = Math.max(0, offset - 100);
                            setOffset(at);
                            void browse(at);
                          }}
                        >
                          Previous
                        </button>
                        <span className="muted small">
                          Rows {data.rows.length ? offset + 1 : 0}–
                          {offset + data.rows.length}
                        </span>
                        <button
                          disabled={data.rows.length < 100}
                          onClick={() => {
                            const at = offset + 100;
                            setOffset(at);
                            void browse(at);
                          }}
                        >
                          Next
                        </button>
                      </div>
                    </>
                  ) : null}
                </Panel>
              )}
              {tab === "structure" && (
                <Panel
                  title={
                    selected
                      ? `${selected.schema}.${selected.table}`
                      : "Structure"
                  }
                  flush
                  action={
                    table?.kind === "table" && (
                      <span className="button-row">
                        <button onClick={() => setModal("column")}>
                          <Plus size={16} /> Add Column
                        </button>
                        <button
                          className="danger"
                          onClick={() => setModal("drop")}
                        >
                          <Trash2 size={16} /> Drop Table
                        </button>
                      </span>
                    )
                  }
                >
                  {!table ? (
                    <Empty title="Choose a Table">
                      Pick a table on the left to see its columns.
                    </Empty>
                  ) : (
                    <TableWrap className="flush">
                      <table aria-label="Columns" className="cn-files">
                        <thead>
                          <tr>
                            <th>Column</th>
                            <th>Type</th>
                            <th>Nullable</th>
                            <th>Default</th>
                            <th aria-label="Actions" />
                          </tr>
                        </thead>
                        <tbody>
                          {table.columns.map((c) => (
                            <tr key={c.name}>
                              <th scope="row">
                                {c.name}{" "}
                                {table.key.includes(c.name) && (
                                  <span className="kind-tag">key</span>
                                )}
                              </th>
                              <td>
                                <code>{c.type}</code>
                              </td>
                              <td>{c.nullable ? "Yes" : "No"}</td>
                              <td>
                                {c.default ? <code>{c.default}</code> : "—"}
                              </td>
                              <td>
                                {table.kind === "table" &&
                                  !table.key.includes(c.name) && (
                                    <button
                                      className="icon-button"
                                      aria-label={`Drop column ${c.name}`}
                                      onClick={() =>
                                        setModal("dropcolumn:" + c.name)
                                      }
                                    >
                                      <Trash2 size={16} />
                                    </button>
                                  )}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </TableWrap>
                  )}
                </Panel>
              )}
              {tab === "sql" && (
                <Panel title="SQL Console" flush>
                  <form className="cn-console" onSubmit={runConsole}>
                    <label className="field">
                      <span className="field-label">Statement</span>
                      <textarea
                        className="actions-arguments"
                        rows={6}
                        value={sql}
                        spellCheck={false}
                        onChange={(e) => setSQL(e.target.value)}
                      />
                    </label>
                    <label className="field">
                      <span className="field-label">
                        Parameters ($1, $2 …) as a JSON list
                      </span>
                      <input
                        value={params}
                        placeholder='[42, "open"]'
                        onChange={(e) => setParams(e.target.value)}
                      />
                    </label>
                    <div className="form-actions">
                      <button className="primary">
                        <Play size={16} /> Run Statement
                      </button>
                    </div>
                  </form>
                  {consoleResult && (
                    <ResultTable result={consoleResult} label="Query result" />
                  )}
                </Panel>
              )}
              {tab === "history" && (
                <Panel title="Table History" flush>
                  {assets.length === 0 ? (
                    <Empty title="No Reads or Writes Yet">
                      No table has been read or written yet.
                    </Empty>
                  ) : (
                    <AssetTable assets={assets} />
                  )}
                </Panel>
              )}
            </Tabs>
            {selected && table && (
              <p className="muted small">
                {asset(`${selected.schema}.${selected.table}`)
                  ? `Read ${times(asset(`${selected.schema}.${selected.table}`)!.reads)} and written ${times(asset(`${selected.schema}.${selected.table}`)!.writes)} through WeManageIt.`
                  : "Not read or written through WeManageIt yet."}
              </p>
            )}
          </div>
        </div>
      )}
      {modal === "configure" && config && (
        <Configure
          workspace={workspace}
          config={config}
          onClose={() => setModal("")}
          onSaved={() => {
            setModal("");
            void load();
          }}
        />
      )}
      {modal === "table" && (
        <Change
          workspace={workspace}
          title="New Table"
          body={() => ({
            action: "create_table",
            schema: newTable.schema,
            table: newTable.name,
            columns: newTable.columns,
          })}
          onClose={() => setModal("")}
          onDone={() => {
            setModal("");
            void load().then(() =>
              setSelected({ schema: newTable.schema, table: newTable.name }),
            );
          }}
        >
          <div className="cn-row">
            <Field label="Schema">
              <select
                value={newTable.schema}
                onChange={(e) =>
                  setNewTable({ ...newTable, schema: e.target.value })
                }
              >
                {schemas.map((s) => (
                  <option key={s.name}>{s.name}</option>
                ))}
              </select>
            </Field>
            <Field label="Table name">
              <input
                value={newTable.name}
                required
                pattern="[A-Za-z_][A-Za-z0-9_$]*"
                onChange={(e) =>
                  setNewTable({ ...newTable, name: e.target.value })
                }
              />
            </Field>
          </div>
          <fieldset className="cn-typed">
            <legend>Columns</legend>
            {newTable.columns.map((c, i) => (
              <div className="cn-column-row" key={i}>
                <ColumnFields
                  value={c}
                  withKey
                  onChange={(next) =>
                    setNewTable({
                      ...newTable,
                      columns: newTable.columns.map((x, j) =>
                        j === i ? next : x,
                      ),
                    })
                  }
                />
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`Remove column ${i + 1}`}
                  onClick={() =>
                    setNewTable({
                      ...newTable,
                      columns: newTable.columns.filter((_, j) => j !== i),
                    })
                  }
                >
                  <Trash2 size={16} />
                </button>
              </div>
            ))}
            <button
              type="button"
              onClick={() =>
                setNewTable({
                  ...newTable,
                  columns: [
                    ...newTable.columns,
                    {
                      name: "",
                      type: "text",
                      nullable: true,
                      default: "",
                      key: false,
                    },
                  ],
                })
              }
            >
              <Plus size={16} /> Add a Column
            </button>
          </fieldset>
        </Change>
      )}
      {modal === "column" && selected && (
        <Change
          workspace={workspace}
          title={`Add a Column to ${selected.table}`}
          body={() => ({
            action: "add_column",
            ...selected,
            columns: [newColumn],
          })}
          onClose={() => setModal("")}
          onDone={() => {
            setModal("");
            setNewColumn({
              name: "",
              type: "text",
              nullable: true,
              default: "",
              key: false,
            });
            void load();
          }}
        >
          <ColumnFields
            value={newColumn}
            onChange={setNewColumn}
            withKey={false}
          />
        </Change>
      )}
      {modal === "drop" && selected && (
        <Change
          workspace={workspace}
          title={`Drop ${selected.schema}.${selected.table}?`}
          body={() => ({ action: "drop_table", ...selected })}
          onClose={() => setModal("")}
          onDone={() => {
            setModal("");
            setSelected(null);
            void load();
          }}
        >
          <p>
            The table and all its rows are deleted from the database. This
            cannot be undone here.
          </p>
        </Change>
      )}
      {modal.startsWith("dropcolumn:") && selected && (
        <Change
          workspace={workspace}
          title={`Drop Column ${modal.slice(11)}?`}
          body={() => ({
            action: "drop_column",
            ...selected,
            column: modal.slice(11),
          })}
          onClose={() => setModal("")}
          onDone={() => {
            setModal("");
            void load();
          }}
        >
          <p>The column and its values are deleted from every row.</p>
        </Change>
      )}
      {editing !== undefined && table && (
        <RowEditor
          table={table}
          row={editing}
          onClose={() => setEditing(undefined)}
          onSave={saveRow}
        />
      )}
    </>
  );
}

function AssetTable({ assets }: { assets: Asset[] }) {
  return (
    <TableWrap className="flush">
      <table aria-label="Table history" className="cn-files">
        <thead>
          <tr>
            <th>Table</th>
            <th className="numeric">Reads</th>
            <th>Last read</th>
            <th className="numeric">Writes</th>
            <th>Last written</th>
          </tr>
        </thead>
        <tbody>
          {assets.map((a) => (
            <tr key={a.name}>
              <th scope="row">
                <code>{a.name}</code>
              </th>
              <td className="numeric">{a.reads}</td>
              <td>
                {a.lastReadAt ? (
                  <>
                    <Ago at={a.lastReadAt} /> ·{" "}
                    {a.lastReadJob ? "a run by " : ""}
                    {a.lastReadBy}
                  </>
                ) : (
                  "—"
                )}
              </td>
              <td className="numeric">{a.writes}</td>
              <td>
                {a.lastWriteAt ? (
                  <>
                    <Ago at={a.lastWriteAt} /> ·{" "}
                    {a.lastWriteJob ? "a run by " : ""}
                    {a.lastWriteBy}
                  </>
                ) : (
                  "—"
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}
