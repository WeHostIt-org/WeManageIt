// Pipelines builds data models from a folder's annotated SQL Actions into
// the workspace's data tables. The page shows the pipeline as a graph of
// sources and models in dependency order, each model's freshness, tests,
// contract, column lineage and versions (queried and rolled back), its
// runs step by step, backfills of partitioned models, and the measures
// and dimensions of its semantic layer.
import { useEffect, useState } from "react";
import { History, Play, Plus, RotateCcw, Settings2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  Status,
  Tabs,
  type Tone,
} from "../../components/workspace";
import { WorkspaceTitle } from "../workspaces/WorkspaceHome";
import type { Folder, Workspace } from "../workspaces/shared";
import { ResultTable, type Result } from "./DataTables";
import { DbtProjects } from "./pipelines/DbtProjects";
import { DuckLakePanel } from "./pipelines/DuckLakePanel";
import { MacroLibraries } from "./pipelines/MacroLibraries";
import { ModelGraph, type GraphNode } from "./pipelines/ModelGraph";
import "./connections.css";
import { HelpTip } from "../../components/HelpTip";

type Test = {
  kind: string;
  columns: string[];
  values?: string[];
  ref?: string;
};
type Column = { name: string; type: string };
type ModelState = {
  actionId: string;
  action: string;
  name: string;
  engine: "postgresql" | "duckdb";
  lake: boolean;
  uses: string[];
  materialize: string;
  key: string[];
  partition: { grain: string; column: string } | null;
  tests: Test[];
  contract: Column[];
  requires: { table: string; columns: string[] }[];
  freshness: string;
  reads: string[];
  upstream: string[];
  lineage: Record<string, string[]>;
  lastSuccess: string | null;
  lastRows: number | null;
  columns: Column[];
  fresh: "fresh" | "stale" | "never" | "unset";
  partitions: { partition: string; rows: number; at: string }[];
};
type Semantic = {
  measures:
    { name: string; model: string; sql: string; description: string }[] | null;
  dimensions:
    | { name: string; model: string; column: string; description: string }[]
    | null;
};
type Pipeline = {
  id: string;
  name: string;
  description: string;
  folderId: string | null;
  folder: string;
  autoRefresh: boolean;
  runOnSourceChange: boolean;
  semantic: Semantic;
  owner: string;
  version: number;
  updatedAt: string;
  access: "read" | "run" | "edit";
};
type Run = {
  id: string;
  jobId: string | null;
  reason: string;
  models: string[];
  partitions: string[];
  state: string;
  error: string;
  actor: string;
  createdAt: string;
  finishedAt: string | null;
  steps?: {
    model: string;
    partition: string;
    state: string;
    rows: number | null;
    tests: { test: Test; passed: boolean; failing: number }[];
    error: string;
  }[];
};
type Detail = Pipeline & {
  models: ModelState[];
  sources: string[];
  problems: { action: string; error: string }[];
  error?: string;
  runs: Run[];
};
type Snapshot = {
  model: string;
  runId: string | null;
  version: number;
  rows: number;
  columns: Column[];
  reason: string;
  createdAt: string;
};

const stateTone = (s: string): Tone =>
  s === "succeeded" || s === "fresh"
    ? "good"
    : s === "failed"
      ? "bad"
      : s === "stale" || s === "running" || s === "pending"
        ? "warn"
        : "neutral";
const freshLabel = {
  fresh: "Fresh",
  stale: "Stale",
  never: "Not built yet",
  unset: "No freshness",
};
const short = (name: string) => name.split(".").pop() ?? name;
const testLabel = (t: Test) =>
  t.kind === "relationship"
    ? `${t.columns[0]} → ${t.ref}`
    : t.kind === "accepted_values"
      ? `${t.columns[0]} in ${t.values?.join(", ")}`
      : `${t.kind.replace("_", " ")} ${t.columns.join(", ")}`;

// Go encodes empty lists as null; the page reads them as arrays.
function normalize(d: Detail): Detail {
  return {
    ...d,
    sources: d.sources ?? [],
    problems: d.problems ?? [],
    runs: (d.runs ?? []).map((r) => ({
      ...r,
      models: r.models ?? [],
      partitions: r.partitions ?? [],
    })),
    models: (d.models ?? []).map((m) => ({
      ...m,
      uses: m.uses ?? [],
      key: m.key ?? [],
      tests: m.tests ?? [],
      contract: m.contract ?? [],
      requires: m.requires ?? [],
      reads: m.reads ?? [],
      upstream: m.upstream ?? [],
      lineage: m.lineage ?? {},
      columns: m.columns ?? [],
      partitions: m.partitions ?? [],
    })),
  };
}

// describe says what a model's box holds: where it is built, how, and when
// it was built last.
function describe(m: ModelState) {
  const where = m.lake
    ? "DuckLake"
    : m.engine === "duckdb"
      ? "DuckDB"
      : "PostgreSQL";
  return `${where}, ${m.materialize}${m.partition ? ` by ${m.partition.grain}` : ""}`;
}

// source names a source for people: a file in storage, or a table.
const isFile = (name: string) => name.startsWith("storage://");
const sourceName = (name: string) =>
  isFile(name) ? name.slice("storage://".length) : short(name);

function nodes(detail: Detail): GraphNode[] {
  return [
    ...detail.sources.map((name) => ({
      id: name,
      name: sourceName(name),
      reads: [],
      meta: isFile(name) ? "Files in storage" : "Data table",
    })),
    ...detail.models.map((m) => ({
      id: m.name,
      name: m.lake ? m.name : short(m.name),
      reads: m.reads,
      meta: describe(m),
      status: (
        <Status tone={stateTone(m.fresh)}>
          {freshLabel[m.fresh]}
          {m.lastRows === null
            ? ""
            : `, ${m.lastRows.toLocaleString()} row${m.lastRows === 1 ? "" : "s"}`}
        </Status>
      ),
      open: true,
    })),
  ];
}

function Versions({
  pipeline,
  model,
  canEdit,
  onChanged,
  onClose,
}: {
  pipeline: string;
  model: string;
  canEdit: boolean;
  onChanged: () => void;
  onClose: () => void;
}) {
  const [list, setList] = useState<Snapshot[]>([]),
    [rows, setRows] = useState<Result | null>(null),
    [viewing, setViewing] = useState(0),
    [error, setError] = useState("");
  const load = () =>
    api<Snapshot[]>(
      `/pipelines/${pipeline}/snapshots?model=${encodeURIComponent(model)}`,
    )
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [model]);
  return (
    <Modal title={`Versions of ${short(model)}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      <p className="muted small">
        The last five versions are kept.
        <HelpTip as="span" doc="connections">
          {" "}
          Rolling back publishes an old version's rows as a new version.
        </HelpTip>
      </p>
      {list.length === 0 ? (
        <p className="muted">No versions yet.</p>
      ) : (
        <TableWrap>
          <table aria-label="Versions" className="cn-files">
            <thead>
              <tr>
                <th>Version</th>
                <th className="numeric">Rows</th>
                <th>Columns</th>
                <th>From</th>
                <th>When</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {list.map((s) => (
                <tr key={s.version}>
                  <th scope="row">v{s.version}</th>
                  <td className="numeric">{s.rows}</td>
                  <td>{s.columns.map((c) => c.name).join(", ")}</td>
                  <td>{s.runId ? "A pipeline run" : s.reason}</td>
                  <td>
                    <Ago at={s.createdAt} />
                  </td>
                  <td>
                    <span className="button-row">
                      <button
                        onClick={() =>
                          api<Result>(
                            `/pipelines/${pipeline}/snapshots/rows?model=${encodeURIComponent(model)}&version=${s.version}&limit=50`,
                          )
                            .then((r) => {
                              setRows(r);
                              setViewing(s.version);
                            })
                            .catch((e) => setError(message(e)))
                        }
                      >
                        View Rows
                      </button>
                      {canEdit && s.version !== list[0].version && (
                        <button
                          onClick={() =>
                            api(`/pipelines/${pipeline}/rollback`, "POST", {
                              model,
                              version: s.version,
                            })
                              .then(() => {
                                void load();
                                onChanged();
                              })
                              .catch((e) => setError(message(e)))
                          }
                        >
                          <RotateCcw size={16} /> Roll Back
                        </button>
                      )}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {rows && (
        <>
          <h3>Version {viewing}</h3>
          <ResultTable result={rows} label={`Rows of version ${viewing}`} />
        </>
      )}
    </Modal>
  );
}

function Settings({
  workspace,
  pipeline,
  onSaved,
  onClose,
}: {
  workspace: Workspace;
  pipeline: Pipeline | null;
  onSaved: (id: string) => void;
  onClose: () => void;
}) {
  const [folders, setFolders] = useState<Folder[]>([]),
    [name, setName] = useState(pipeline?.name ?? ""),
    [description, setDescription] = useState(pipeline?.description ?? ""),
    [folder, setFolder] = useState(pipeline?.folderId ?? ""),
    [auto, setAuto] = useState(pipeline?.autoRefresh ?? false),
    [sources, setSources] = useState(pipeline?.runOnSourceChange ?? false),
    [semantic, setSemantic] = useState(
      JSON.stringify(
        pipeline?.semantic ?? { measures: [], dimensions: [] },
        null,
        2,
      ),
    ),
    [error, setError] = useState("");
  useEffect(() => {
    api<Folder[]>(`/workspaces/${workspace.id}/folders`)
      .then(setFolders)
      .catch(() => setFolders([]));
  }, [workspace.id]);
  return (
    <Modal
      title={pipeline ? `${pipeline.name} Settings` : "New Pipeline"}
      onClose={onClose}
      wide
    >
      <form
        className="cn-form"
        onSubmit={(e) => {
          e.preventDefault();
          let parsed;
          try {
            parsed = JSON.parse(semantic || "{}");
          } catch {
            setError("The semantic layer is not valid JSON");
            return;
          }
          api<{ id: string }>(
            "/pipelines" + (pipeline ? "/" + pipeline.id : ""),
            pipeline ? "PUT" : "POST",
            {
              workspaceId: workspace.id,
              name,
              description,
              folderId: folder,
              autoRefresh: auto,
              runOnSourceChange: sources,
              semantic: parsed,
              version: pipeline?.version ?? 0,
            },
          )
            .then((d) => onSaved(d.id))
            .catch((e) => setError(message(e)));
        }}
      >
        <ErrorBox error={error} />
        <div className="cn-row">
          <Field label="Name">
            <input
              value={name}
              required
              maxLength={80}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field
            helpDoc="connections"
            label="Models folder"
            hint="Its SQL and DuckDB scripts with an @model header are the pipeline's models."
          >
            <select
              value={folder}
              required
              onChange={(e) => setFolder(e.target.value)}
            >
              <option value="">Choose a folder</option>
              {folders.map((f) => (
                <option key={f.id} value={f.id}>
                  {f.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Field label="Description">
          <input
            value={description}
            maxLength={500}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={auto}
            onChange={(e) => setAuto(e.target.checked)}
          />
          Refresh models when their freshness lapses
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={sources}
            onChange={(e) => setSources(e.target.checked)}
          />
          Run models when a table they read is written through Data Tables
        </label>
        <p className="muted small">
          Automatic runs act as you, the last person to save the pipeline.
        </p>
        <label className="field">
          <span className="field-label">
            Semantic layer (measures and dimensions, JSON)
          </span>
          <textarea
            className="actions-arguments"
            rows={8}
            value={semantic}
            spellCheck={false}
            onChange={(e) => setSemantic(e.target.value)}
          />
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">
            {pipeline ? "Save Pipeline" : "Create Pipeline"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// The page's tabs: pipelines of scripts, dbt projects and the macro
// libraries DuckDB models use.
export default function Pipelines({ workspace }: { workspace: Workspace }) {
  const [tab, setTab] = useState("pipelines");
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="Pipelines"
        description="Models built from this workspace's tables and files, in dependency order, tested and versioned."
        action={<></>}
      />
      <Tabs
        label="Pipelines"
        tabs={[
          { id: "pipelines", label: "Pipelines" },
          { id: "dbt", label: "dbt Projects" },
          { id: "macros", label: "Macro Libraries" },
        ]}
        active={tab}
        onChange={setTab}
      >
        {tab === "pipelines" && <ScriptPipelines workspace={workspace} />}
        {tab === "dbt" && <DbtProjects workspace={workspace} />}
        {tab === "macros" && <MacroLibraries workspace={workspace} />}
      </Tabs>
    </>
  );
}

function ScriptPipelines({ workspace }: { workspace: Workspace }) {
  const [list, setList] = useState<Pipeline[] | null>(null),
    [current, setCurrent] = useState<string>(""),
    [detail, setDetail] = useState<Detail | null>(null),
    [model, setModel] = useState(""),
    [run, setRun] = useState<Run | null>(null),
    [modal, setModal] = useState(""),
    [backfill, setBackfill] = useState({ from: "", to: "" }),
    [measures, setMeasures] = useState<string[]>([]),
    [dimensions, setDimensions] = useState<string[]>([]),
    [metrics, setMetrics] = useState<Result | null>(null),
    [error, setError] = useState("");
  const develop = ["owner", "admin", "developer"].includes(workspace.role);
  async function load(select = current) {
    try {
      const l = await api<Pipeline[]>(`/pipelines?workspaceId=${workspace.id}`);
      setList(l);
      const id = select || l[0]?.id || "";
      setCurrent(id);
      setDetail(id ? normalize(await api<Detail>(`/pipelines/${id}`)) : null);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setCurrent("");
    setModel("");
    void load("");
  }, [workspace.id]);
  // Follow a run until it ends.
  useEffect(() => {
    if (!run || !detail || (run.state !== "pending" && run.state !== "running"))
      return;
    const t = setTimeout(() => {
      api<Run>(`/pipelines/${detail.id}/runs/${run.id}`)
        .then((r) => {
          setRun(r);
          if (r.state !== "pending" && r.state !== "running")
            void load(detail.id);
        })
        .catch((e) => setError(message(e)));
    }, 1000);
    return () => clearTimeout(t);
  }, [run, detail?.id]);
  // A new run replaces the last one's status straight away.
  const start = (body: Record<string, unknown>, path = "run") => {
    if (!detail) return;
    setRun(null);
    return api<Run>(`/pipelines/${detail.id}/${path}`, "POST", body)
      .then((r) => {
        setRun(r);
        setError("");
      })
      .catch((e) => setError(message(e)));
  };
  const selected = detail?.models.find((m) => m.name === model);
  const canRun = detail?.access === "run" || detail?.access === "edit";
  return (
    <>
      <ErrorBox error={error} />
      {list?.length === 0 && (
        <Empty
          title="No Pipelines Yet"
          action={
            develop ? (
              <button type="button" onClick={() => setModal("new")}>
                New Pipeline
              </button>
            ) : undefined
          }
        >
          {develop ? (
            <HelpTip as="span" doc="connections">
              Put SQL or DuckDB scripts with an @model header in a folder, then
              create a pipeline for that folder.
            </HelpTip>
          ) : (
            "Developers create pipelines from folders of SQL models."
          )}
        </Empty>
      )}
      {list && list.length > 0 && (
        <div className="pl-bar">
          <label className="field">
            <span className="field-label">Pipeline</span>
            <select
              value={current}
              onChange={(e) => {
                setModel("");
                setRun(null);
                void load(e.target.value);
              }}
            >
              {list.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
          {develop && (
            <button onClick={() => setModal("new")}>
              <Plus size={18} /> New Pipeline
            </button>
          )}
        </div>
      )}
      {detail && (
        <>
          <Panel
            title={detail.name}
            meta={
              detail.folder
                ? `Folder ${detail.folder}`
                : "Its folder was deleted"
            }
            action={
              <span className="button-row">
                {detail.access === "edit" && (
                  <button onClick={() => setModal("settings")}>
                    <Settings2 size={16} /> Settings
                  </button>
                )}
                {canRun && (
                  <button
                    className="primary"
                    onClick={() => void start({})}
                    disabled={
                      run?.state === "pending" || run?.state === "running"
                    }
                  >
                    <Play size={16} /> Run Pipeline
                  </button>
                )}
              </span>
            }
          >
            {detail.description && (
              <p className="muted">{detail.description}</p>
            )}
            {detail.error && <Status tone="bad">{detail.error}</Status>}
            <Facts
              items={[
                ["Models", String(detail.models.length)],
                [
                  "Sources",
                  detail.sources.map(sourceName).join(", ") || "None",
                ],
                [
                  "Refreshes",
                  [
                    detail.autoRefresh && "when stale",
                    detail.runOnSourceChange && "when sources change",
                  ]
                    .filter(Boolean)
                    .join(", ") || "Only when run",
                ],
                ["Runs as", detail.owner],
              ]}
            />
            {run && (
              <p role="status" className="pl-run-status">
                <Status tone={stateTone(run.state)}>
                  {run.state === "pending" || run.state === "running"
                    ? "Running…"
                    : run.state === "succeeded"
                      ? "The run succeeded"
                      : "The run failed: " + run.error}
                </Status>
              </p>
            )}
          </Panel>
          {detail.problems.length > 0 && (
            <Panel
              title="Scripts That Are Not Models"
              className="cn-storage-files"
            >
              <ul className="plain-list">
                {detail.problems.map((p) => (
                  <li key={p.action}>
                    <strong>{p.action}</strong>:{" "}
                    <span className="muted">{p.error}</span>
                  </li>
                ))}
              </ul>
            </Panel>
          )}
          <div
            className={
              "cn-layout cn-storage-files" +
              (selected ? " with-inspector wide" : "")
            }
          >
            <Panel title="Graph" flush>
              {detail.models.length === 0 ? (
                <Empty title="No Models in This Folder">
                  Add SQL or DuckDB scripts that start with -- @model
                  schema.table.
                </Empty>
              ) : (
                <ModelGraph
                  label="Pipeline graph"
                  nodes={nodes(detail)}
                  selected={model}
                  onSelect={setModel}
                />
              )}
            </Panel>
            {selected && (
              <Panel
                title={short(selected.name)}
                meta={<span className="kind-tag">{selected.materialize}</span>}
                className="cn-inspector pl-inspector"
                action={
                  canRun && (
                    <button
                      onClick={() =>
                        void start({
                          models: [selected.name],
                          downstream: true,
                        })
                      }
                    >
                      <Play size={16} /> Run With Downstream
                    </button>
                  )
                }
              >
                <Facts
                  items={[
                    ["Builds", selected.name],
                    [
                      "Built with",
                      selected.engine === "duckdb"
                        ? "DuckDB, on a Docker server"
                        : "PostgreSQL, in the data tables",
                    ],
                    ...(selected.uses.length
                      ? ([["Macros", selected.uses.join(", ")]] as [
                          string,
                          string,
                        ][])
                      : []),
                    [
                      "Freshness",
                      <Status key="f" tone={stateTone(selected.fresh)}>
                        {freshLabel[selected.fresh]}
                        {selected.freshness ? ` (${selected.freshness})` : ""}
                      </Status>,
                    ],
                    [
                      "Last built",
                      selected.lastSuccess ? (
                        <Ago key="l" at={selected.lastSuccess} />
                      ) : (
                        "Never"
                      ),
                    ],
                    [
                      "Rows",
                      selected.lastRows === null
                        ? "Unknown"
                        : String(selected.lastRows),
                    ],
                    ["Key", selected.key.join(", ") || "—"],
                    [
                      "Partitioned",
                      selected.partition
                        ? `by ${selected.partition.grain} of ${selected.partition.column}`
                        : "No",
                    ],
                    ["Script", selected.action],
                  ]}
                />
                <h3>Tests</h3>
                {selected.tests.length === 0 ? (
                  <p className="muted small">No data tests.</p>
                ) : (
                  <ul className="plain-list">
                    {selected.tests.map((t, i) => (
                      <li key={i}>
                        <code>{testLabel(t)}</code>
                      </li>
                    ))}
                  </ul>
                )}
                {(selected.contract.length > 0 ||
                  selected.requires.length > 0) && (
                  <>
                    <h3>Contract</h3>
                    <ul className="plain-list">
                      {selected.contract.map((c) => (
                        <li key={c.name}>
                          <code>
                            {c.name} {c.type}
                          </code>
                        </li>
                      ))}
                      {selected.requires.map((r) => (
                        <li key={r.table}>
                          Requires{" "}
                          <code>
                            {r.table}({r.columns.join(", ")})
                          </code>
                        </li>
                      ))}
                    </ul>
                  </>
                )}
                <h3>Column Lineage</h3>
                {Object.keys(selected.lineage).length === 0 ? (
                  <p className="muted small">
                    The SQL's columns could not be traced.
                  </p>
                ) : (
                  <TableWrap>
                    <table aria-label="Column lineage" className="cn-files">
                      <thead>
                        <tr>
                          <th>Column</th>
                          <th>From</th>
                        </tr>
                      </thead>
                      <tbody>
                        {Object.entries(selected.lineage).map(([col, from]) => (
                          <tr key={col}>
                            <th scope="row">
                              <code>{col}</code>
                            </th>
                            <td>
                              {from.length
                                ? from.map((f) => (
                                    <code key={f} className="pl-lineage">
                                      {f}
                                    </code>
                                  ))
                                : "—"}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </TableWrap>
                )}
                {selected.partition && (
                  <>
                    <h3>Partitions</h3>
                    {selected.partitions.length === 0 ? (
                      <p className="muted small">None built yet.</p>
                    ) : (
                      <ul className="plain-list">
                        {selected.partitions.slice(0, 10).map((p) => (
                          <li key={p.partition}>
                            <code>{p.partition}</code> · {p.rows} rows ·{" "}
                            <Ago at={p.at} />
                          </li>
                        ))}
                      </ul>
                    )}
                    {canRun && selected.partition.grain !== "key" && (
                      <button onClick={() => setModal("backfill")}>
                        Backfill Partitions
                      </button>
                    )}
                  </>
                )}
                {selected.materialize !== "view" && !selected.lake && (
                  <div className="form-actions">
                    <button onClick={() => setModal("versions")}>
                      <History size={16} /> Versions
                    </button>
                  </div>
                )}
              </Panel>
            )}
          </div>
          {(detail.semantic.measures?.length ?? 0) > 0 && (
            <Panel title="Semantic Layer" className="cn-storage-files" flush>
              <form
                className="cn-console"
                onSubmit={(e) => {
                  e.preventDefault();
                  api<Result>(`/pipelines/${detail.id}/metrics`, "POST", {
                    measures,
                    dimensions,
                  })
                    .then(setMetrics)
                    .catch((err) => setError(message(err)));
                }}
              >
                <fieldset className="pl-choices">
                  <legend>Measures</legend>
                  {detail.semantic.measures!.map((m) => (
                    <label className="check" key={m.name}>
                      <input
                        type="checkbox"
                        checked={measures.includes(m.name)}
                        onChange={(e) =>
                          setMeasures(
                            e.target.checked
                              ? [...measures, m.name]
                              : measures.filter((x) => x !== m.name),
                          )
                        }
                      />
                      {m.name}{" "}
                      <small className="muted">{m.description || m.sql}</small>
                    </label>
                  ))}
                </fieldset>
                <fieldset className="pl-choices">
                  <legend>By</legend>
                  {(detail.semantic.dimensions ?? []).map((d) => (
                    <label className="check" key={d.name}>
                      <input
                        type="checkbox"
                        checked={dimensions.includes(d.name)}
                        onChange={(e) =>
                          setDimensions(
                            e.target.checked
                              ? [...dimensions, d.name]
                              : dimensions.filter((x) => x !== d.name),
                          )
                        }
                      />
                      {d.name}
                    </label>
                  ))}
                </fieldset>
                <div className="form-actions">
                  <button disabled={measures.length === 0}>
                    Show Measures
                  </button>
                </div>
              </form>
              {metrics && <ResultTable result={metrics} label="Measures" />}
            </Panel>
          )}
          <Panel title="Runs" flush className="cn-storage-files">
            {detail.runs.length === 0 ? (
              <Empty
                title="No Runs Yet"
                action={
                  canRun ? (
                    <button
                      type="button"
                      onClick={() => void start({})}
                      disabled={
                        run?.state === "pending" || run?.state === "running"
                      }
                    >
                      Run Pipeline
                    </button>
                  ) : undefined
                }
              >
                Run the pipeline to build its models.
              </Empty>
            ) : (
              <TableWrap className="flush">
                <table aria-label="Runs" className="cn-files">
                  <thead>
                    <tr>
                      <th>Run</th>
                      <th>State</th>
                      <th>Models</th>
                      <th>By</th>
                      <th>Started</th>
                    </tr>
                  </thead>
                  <tbody>
                    {detail.runs.map((r) => (
                      <tr key={r.id}>
                        <th scope="row">
                          <button
                            className="text-button row-link"
                            onClick={() =>
                              api<Run>(
                                `/pipelines/${detail.id}/runs/${r.id}`,
                              ).then((x) => {
                                setRun(x);
                                setModal("run");
                              })
                            }
                          >
                            {r.reason}
                          </button>
                        </th>
                        <td>
                          <Status tone={stateTone(r.state)}>{r.state}</Status>
                        </td>
                        <td>
                          {r.models.length
                            ? r.models.map(short).join(", ")
                            : "All"}
                          {r.partitions.length
                            ? ` · ${r.partitions.length} partition(s)`
                            : ""}
                        </td>
                        <td>{r.actor}</td>
                        <td>
                          <Ago at={r.createdAt} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </Panel>
        </>
      )}
      {list && <DuckLakePanel workspace={workspace} />}
      {(modal === "new" || modal === "settings") && (
        <Settings
          workspace={workspace}
          pipeline={modal === "settings" ? detail : null}
          onClose={() => setModal("")}
          onSaved={(id) => {
            setModal("");
            void load(id);
          }}
        />
      )}
      {modal === "versions" && detail && selected && (
        <Versions
          pipeline={detail.id}
          model={selected.name}
          canEdit={detail.access === "edit"}
          onClose={() => setModal("")}
          onChanged={() => void load(detail.id)}
        />
      )}
      {modal === "backfill" && detail && selected?.partition && (
        <Modal
          title={`Backfill ${short(selected.name)}`}
          onClose={() => setModal("")}
        >
          <form
            className="cn-form"
            onSubmit={(e) => {
              e.preventDefault();
              setModal("");
              void start({ model: selected.name, ...backfill }, "backfill");
            }}
          >
            <HelpTip doc="connections" className="muted small">
              Rebuilds each {selected.partition.grain} from the first to the
              last, then the models downstream.
            </HelpTip>
            <div className="cn-row">
              <Field label="From">
                <input
                  type={selected.partition.grain === "day" ? "date" : "month"}
                  required
                  value={backfill.from}
                  onChange={(e) =>
                    setBackfill({ ...backfill, from: e.target.value })
                  }
                />
              </Field>
              <Field label="To">
                <input
                  type={selected.partition.grain === "day" ? "date" : "month"}
                  required
                  value={backfill.to}
                  onChange={(e) =>
                    setBackfill({ ...backfill, to: e.target.value })
                  }
                />
              </Field>
            </div>
            <div className="form-actions">
              <button type="button" onClick={() => setModal("")}>
                Cancel
              </button>
              <button className="primary">Backfill</button>
            </div>
          </form>
        </Modal>
      )}
      {modal === "run" && run && (
        <Modal title={run.reason} onClose={() => setModal("")} wide>
          <p>
            <Status tone={stateTone(run.state)}>{run.state}</Status>{" "}
            {run.error && <span className="muted">{run.error}</span>}
          </p>
          <TableWrap>
            <table aria-label="Run steps" className="cn-files">
              <thead>
                <tr>
                  <th>Model</th>
                  <th>State</th>
                  <th className="numeric">Rows</th>
                  <th>Tests</th>
                </tr>
              </thead>
              <tbody>
                {(run.steps ?? []).map((s) => (
                  <tr key={s.model + s.partition}>
                    <th scope="row">
                      {short(s.model)}
                      {s.partition && (
                        <small className="muted"> {s.partition}</small>
                      )}
                    </th>
                    <td>
                      <Status tone={stateTone(s.state)}>{s.state}</Status>
                      {s.error && <small className="muted"> {s.error}</small>}
                    </td>
                    <td className="numeric">{s.rows ?? "—"}</td>
                    <td>
                      {s.tests.length === 0
                        ? "—"
                        : s.tests.map((t, i) => (
                            <span key={i} className="pl-test">
                              <Status tone={t.passed ? "good" : "bad"}>
                                {testLabel(t.test)}
                                {t.passed ? "" : ` (${t.failing})`}
                              </Status>
                            </span>
                          ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </Modal>
      )}
    </>
  );
}
