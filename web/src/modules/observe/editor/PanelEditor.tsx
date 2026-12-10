import { LoadingPlaceholder } from "../../../components/Skeleton";
// The panel editor (design §10.2): a full-screen view inside the
// dashboard with the live panel, the queries and transformations tabs
// below it, and the options pane on the right with the visualization
// picker and the options search. Back keeps the changes in the
// dashboard's edit session, Discard drops them, Save saves the dashboard.
import { useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowLeft,
  BookMarked,
  Info,
  Play,
  Search,
  Table2,
  Unlink,
} from "lucide-react";
import { message } from "../../../lib/api";
import { Field, Modal } from "../../../components/ui";
import { Tabs } from "../../../components/workspace";
import PanelView from "../panels/PanelView";
import { panelTypes, suggestPanels } from "../panels/registry";
import type { PanelJobResult } from "../lib/worker";
import type { Frame } from "../lib/frames";
import { QueryList, newTarget, nextRefId } from "../pages/QueryEditors";
import { EXPR } from "../pages/expression";
import { LibraryPicker, type SavedQuery } from "../pages/library";
import type {
  Datasource as PagesDatasource,
  Target as PagesTarget,
} from "../pages/api";
import type {
  AdHocFilter,
  Folder,
  LibraryPanel,
  Variable,
  Widget,
} from "../../dashboard/model";
import {
  createLibraryPanel,
  loadFolders,
  loadLibraryConnections,
  saveLibraryPanel,
} from "../../dashboard/model";
import {
  defaultSource,
  dsUID,
  loadDatasources,
  postQuery,
  framesOfResults,
  type Datasource,
  type QueryBody,
  type Target,
  type VarsPayload,
} from "../../dashboard/obsapi";
import {
  configOf,
  panelOptions,
  panelQuery,
  registryId,
  widgetType,
  type PanelConfig,
} from "../../dashboard/panels";
import { scopeOf } from "../../dashboard/variables";
import { describeRange, type Range } from "../../dashboard/time";
import OptionsPane, { type PanelModel } from "./OptionsPane";
import Transformations from "./Transformations";
import Inspector, { type InspectData } from "./Inspector";
import FramesTable from "./FramesTable";
import "./observe-editor.css";
import { HelpTip } from "../../../components/HelpTip";

export type PanelEditorProps = {
  widget: Widget;
  library?: LibraryPanel;
  dashboard: {
    uid: string;
    name: string;
    timezone?: string;
    keepColours?: boolean;
  };
  range: { from: number; to: number };
  rangeRaw: Range;
  vars: Variable[];
  varsPayload: VarsPayload;
  adhoc: AdHocFilter[];
  user?: string;
  canEdit: boolean;
  onApply: (w: Widget) => void;
  onDiscard: () => void;
  // onSave applies the panel and saves the dashboard; it answers an
  // error to show (a conflict, a validation problem) or nothing.
  onSave: (w: Widget) => Promise<string | void>;
};

const noData = new Set([
  "obs.text",
  "obs.news",
  "obs.dashlist",
  "obs.alertlist",
  "obs.annolist",
  "obs.placeholder",
]);

// isBlank tells a query nobody has written yet.
function isBlank(t: Target) {
  return !["expr", "query", "rawSql", "target", "labelSelector"].some(
    (k) => typeof t[k] === "string" && (t[k] as string).trim() !== "",
  );
}

function modelOf(w: Widget): PanelModel {
  const c = { ...(configOf(w) as Record<string, unknown>) };
  delete c.library;
  delete c.libraryPanel;
  return { title: w.title, type: w.type, config: c };
}

export default function PanelEditor(props: PanelEditorProps) {
  const { widget, dashboard, range, vars, varsPayload, adhoc } = props;
  const [model, setModel] = useState<PanelModel>(() => modelOf(widget));
  const [library, setLibrary] = useState<LibraryPanel | undefined>(
    props.library,
  );
  const [sources, setSources] = useState<Datasource[]>([]);
  const [tab, setTab] = useState("queries");
  const [tableView, setTableView] = useState(false);
  const [picker, setPicker] = useState(false);
  const [pickQ, setPickQ] = useState("");
  const [data, setData] = useState<InspectData>({ frames: [] });
  const [running, setRunning] = useState(false);
  const [processed, setProcessed] = useState<PanelJobResult | null>(null);
  const [inspect, setInspect] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [savingLibrary, setSavingLibrary] = useState(false);
  const [usage, setUsage] = useState<number | null>(null);
  const [inserting, setInserting] = useState(false);
  const preview = useRef<HTMLDivElement>(null);
  const c = model.config as PanelConfig;

  useEffect(() => {
    loadDatasources()
      .then(setSources)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    if (!library) return;
    loadLibraryConnections(library.uid)
      .then((x) => setUsage(x.count))
      .catch(() => setUsage(null));
  }, [library?.uid]);

  const fallback = defaultSource(sources);
  const dsId = dsUID(c.datasource) || fallback?.uid || "wmi-metrics";
  const ds = sources.find((s) => s.uid === dsId) ?? fallback;
  const scope = useMemo(
    () =>
      scopeOf(vars, {
        from: range.from,
        to: range.to,
        dashboard: dashboard.name,
        user: props.user,
      }),
    [vars, range, dashboard.name, props.user],
  );

  // run runs the panel's queries for the preview.
  const runSeq = useRef(0);
  const run = (m: PanelModel = model) => {
    if (noData.has(m.type)) {
      setData({ frames: [] });
      return;
    }
    const width = preview.current?.clientWidth ?? 800;
    const q = panelQuery(
      "editor",
      { id: "editor", type: m.type, config: m.config },
      width,
      range,
      {},
      dsId,
    );
    if (!q) {
      setData({ frames: [], request: null });
      return;
    }
    const body: QueryBody = {
      from: String(range.from),
      to: String(range.to),
      panels: [q],
      vars: varsPayload,
      adhoc,
      dashboard: dashboard.uid,
      timezone: dashboard.timezone,
    };
    const mine = ++runSeq.current;
    const started = performance.now();
    setRunning(true);
    postQuery(body)
      .then((r) => {
        if (mine !== runSeq.current) return;
        const f = framesOfResults(r.panels?.editor?.results);
        setData({
          frames: f.frames,
          error: f.error,
          status: f.status,
          request: body,
          tookMs: performance.now() - started,
          at: Date.now(),
        });
      })
      .catch(
        (e) =>
          mine === runSeq.current &&
          setData({ frames: [], error: message(e), request: body }),
      )
      .finally(() => mine === runSeq.current && setRunning(false));
  };
  // Run once the data sources are known, and when the time or variables
  // change.
  useEffect(() => {
    if (sources.length) run();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sources.length, range.from, range.to, JSON.stringify(varsPayload)]);

  const setConfig = (k: keyof PanelConfig, v: unknown) =>
    setModel((m) => ({ ...m, config: { ...m.config, [k]: v } }));
  const current = (): Widget => {
    if (library)
      return {
        ...widget,
        type: model.type,
        title: model.title,
        config: { library: library.uid },
      };
    return {
      ...widget,
      type: model.type,
      title: model.title,
      config: model.config,
    };
  };

  const changeSource = (uid: string) => {
    const next = sources.find((s) => s.uid === uid);
    if (!next) return;
    const sameLanguage = next.queryLanguage === ds?.queryLanguage;
    // Expressions stay: they read the queries, not a data source.
    const exprs = (c.targets ?? []).filter((t) => dsUID(t.datasource) === EXPR);
    const targets = sameLanguage
      ? (c.targets ?? []).map((t) =>
          dsUID(t.datasource) === EXPR
            ? t
            : { ...t, datasource: { uid: next.uid, type: next.kind } },
        )
      : [
          newTarget(
            next as unknown as PagesDatasource,
            exprs as unknown as PagesTarget[],
          ) as unknown as Target,
          ...exprs,
        ];
    const m = {
      ...model,
      config: {
        ...model.config,
        datasource: { uid: next.uid, type: next.kind },
        targets,
      },
    };
    setModel(m);
    run(m);
  };

  // insertSaved adds a saved query's queries to the panel under free
  // letters. From another data source they replace the panel's queries and
  // data source, keeping its expressions.
  const insertSaved = (s: SavedQuery) => {
    const same = s.datasourceUid === ds?.uid;
    const keep = same
      ? (c.targets ?? []).filter(
          (t) => dsUID(t.datasource) === EXPR || !isBlank(t),
        )
      : (c.targets ?? []).filter((t) => dsUID(t.datasource) === EXPR);
    const taken = [...keep] as unknown as PagesTarget[];
    const added = s.queries.map((q) => {
      const n = {
        ...q,
        refId: nextRefId(taken),
        datasource: { uid: s.datasourceUid, type: s.datasourceType },
      };
      taken.push(n);
      return n as unknown as Target;
    });
    const m = {
      ...model,
      config: {
        ...model.config,
        ...(same
          ? {}
          : { datasource: { uid: s.datasourceUid, type: s.datasourceType } }),
        targets: [...keep, ...added],
      },
    };
    setModel(m);
    run(m);
  };

  const changeType = (rid: string) => {
    const type = widgetType(rid);
    const fc = (c.fieldConfig ?? {}) as {
      defaults?: Record<string, unknown>;
      overrides?: unknown[];
    };
    const defaults = { ...(fc.defaults ?? {}) };
    delete defaults.custom;
    const m: PanelModel = {
      ...model,
      type,
      config: {
        ...model.config,
        options: rid === registryId(model.type) ? c.options : {},
        fieldConfig: { defaults, overrides: fc.overrides ?? [] },
      },
    };
    setModel(m);
    setPicker(false);
    if (noData.has(model.type) && !noData.has(type)) run(m);
  };

  async function applyLibrary(): Promise<boolean> {
    if (!library) return true;
    try {
      const saved = await saveLibraryPanel({
        ...library,
        name: library.name,
        type: model.type,
        model: { ...model.config, title: model.title },
      });
      setLibrary(saved);
      return true;
    } catch (e) {
      setError("The library panel could not be saved: " + message(e));
      return false;
    }
  }

  const back = async () => {
    if (!(await applyLibrary())) return;
    props.onApply(current());
  };
  const save = async () => {
    setSaving(true);
    setError("");
    try {
      if (!(await applyLibrary())) return;
      const problem = await props.onSave(current());
      if (problem) setError(problem);
    } finally {
      setSaving(false);
    }
  };

  const frames: Frame[] = data.frames;
  const suggestions = useMemo(() => suggestPanels(frames), [frames]);
  const fieldNames = useMemo(
    () => [
      ...new Set(
        (processed?.raw ?? frames).flatMap((f) =>
          f.fields.map((x) => x.state?.displayName ?? x.name),
        ),
      ),
    ],
    [processed, frames],
  );
  const rid = registryId(model.type);
  const typeInfo = panelTypes[rid];
  const types = Object.entries(panelTypes).filter(
    ([id, t]) =>
      id !== "placeholder" &&
      (!pickQ ||
        (t.name + " " + t.description)
          .toLowerCase()
          .includes(pickQ.toLowerCase())),
  );
  const transformations = (c.transformations ?? []) as {
    id: string;
    options?: unknown;
    disabled?: boolean;
  }[];
  const items = useMemo(() => ({}) as Record<string, unknown[]>, []);
  const options = useMemo(
    () =>
      panelOptions(
        { id: "editor", type: model.type, config: model.config },
        scope,
        items,
      ),
    [model, scope, items],
  );

  return (
    <div
      className="oe-editor"
      role="region"
      aria-label={`Edit panel ${model.title || typeInfo?.name || ""}`}
    >
      <header className="oe-head">
        <button type="button" onClick={() => void back()}>
          <ArrowLeft size={16} aria-hidden="true" /> Back to Dashboard
        </button>
        <h2>{model.title || "Untitled Panel"}</h2>
        {library && (
          <span className="status-text neutral">
            <BookMarked size={15} aria-hidden="true" /> Library panel “
            {library.name}”
            {usage !== null
              ? `, used on ${usage} ${usage === 1 ? "dashboard" : "dashboards"}`
              : ""}
          </span>
        )}
        <div className="oe-head-actions">
          <span className="dg-note">
            {describeRange(props.rangeRaw, dashboard.timezone)}
          </span>
          <label className="check">
            <input
              type="checkbox"
              checked={tableView}
              onChange={(e) => setTableView(e.target.checked)}
            />
            <Table2 size={15} aria-hidden="true" /> Table view
          </label>
          <button type="button" onClick={() => setInspect(true)}>
            <Info size={15} aria-hidden="true" /> Inspect
          </button>
          {library ? (
            <button
              type="button"
              onClick={() => {
                setLibrary(undefined);
                setNote(
                  "Unlinked: this panel now keeps its own copy. The library panel is unchanged.",
                );
              }}
            >
              <Unlink size={15} aria-hidden="true" /> Unlink
            </button>
          ) : (
            <button
              type="button"
              onClick={() => setSavingLibrary(true)}
              disabled={!props.canEdit}
            >
              <BookMarked size={15} aria-hidden="true" /> Save as Library Panel
            </button>
          )}
          <button type="button" onClick={props.onDiscard}>
            Discard
          </button>
          <button
            type="button"
            className="primary"
            disabled={saving || !props.canEdit}
            onClick={() => void save()}
          >
            {saving ? "Saving…" : "Save Dashboard"}
          </button>
        </div>
      </header>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <p className="sr-only" aria-live="polite">
        {note}
      </p>
      {note && <p className="dg-note">{note}</p>}
      <div className="oe-body">
        <div className="oe-main">
          <div
            className={"oe-preview" + (c.transparent ? " transparent" : "")}
            ref={preview}
            aria-label="Preview"
          >
            {tableView ? (
              <FramesTable
                frames={processed?.raw ?? frames}
                label="Panel data"
              />
            ) : (
              <PanelView
                type={rid}
                title={model.title || typeInfo?.name || "Panel"}
                options={options}
                fieldConfig={c.fieldConfig as never}
                transformations={transformations as never}
                frames={noData.has(model.type) ? [] : frames}
                timeRange={range}
                timeZone={dashboard.timezone}
                loading={running}
                error={data.error}
                status={data.status}
                keepColours={dashboard.keepColours}
                links={c.links}
                debug
                onData={setProcessed}
              />
            )}
          </div>
          <div className="oe-tabs">
            <Tabs
              label="Panel data"
              active={tab}
              onChange={setTab}
              tabs={[
                { id: "queries", label: `Queries ${(c.targets ?? []).length}` },
                {
                  id: "transformations",
                  label: `Transformations ${transformations.length}`,
                },
              ]}
            >
              {tab === "queries" &&
                (noData.has(model.type) ? (
                  <p className="dg-note">
                    This panel type does not run queries.
                  </p>
                ) : (
                  <div className="oe-queries">
                    <div className="oe-row">
                      <label>
                        Data source
                        <select
                          value={ds?.uid ?? ""}
                          onChange={(e) => changeSource(e.target.value)}
                        >
                          {sources.map((s) => (
                            <option key={s.uid} value={s.uid}>
                              {s.name}
                              {s.builtin ? " (built in)" : ""}
                            </option>
                          ))}
                        </select>
                      </label>
                      <button
                        type="button"
                        className="primary"
                        onClick={() => run()}
                        aria-busy={running || undefined}
                      >
                        <Play size={15} aria-hidden="true" />{" "}
                        {running ? "Running…" : "Run Queries"}
                      </button>
                    </div>
                    <fieldset className="oe-query-options">
                      <legend>Query options</legend>
                      <label>
                        Max data points
                        <input
                          type="number"
                          min={1}
                          max={100000}
                          placeholder="Panel width"
                          value={c.maxDataPoints ?? ""}
                          onChange={(e) =>
                            setConfig(
                              "maxDataPoints",
                              e.target.value === ""
                                ? undefined
                                : Number(e.target.value),
                            )
                          }
                        />
                      </label>
                      <label>
                        Min interval
                        <input
                          placeholder="e.g. 1m"
                          value={c.interval ?? ""}
                          onChange={(e) =>
                            setConfig("interval", e.target.value || undefined)
                          }
                        />
                      </label>
                      <label>
                        Relative time
                        <input
                          placeholder="e.g. 1h"
                          value={c.timeFrom ?? ""}
                          onChange={(e) =>
                            setConfig("timeFrom", e.target.value || undefined)
                          }
                        />
                      </label>
                      <label>
                        Time shift
                        <input
                          placeholder="e.g. 1d"
                          value={c.timeShift ?? ""}
                          onChange={(e) =>
                            setConfig("timeShift", e.target.value || undefined)
                          }
                        />
                      </label>
                      <label>
                        Compare with
                        <select
                          value={c.compareTo ?? ""}
                          onChange={(e) =>
                            setConfig("compareTo", e.target.value || undefined)
                          }
                        >
                          <option value="">Nothing</option>
                          <option value="1h">An hour earlier</option>
                          <option value="1d">A day earlier</option>
                          <option value="1w">A week earlier</option>
                          <option value="30d">30 days earlier</option>
                          {c.compareTo &&
                            !["1h", "1d", "1w", "30d"].includes(
                              c.compareTo,
                            ) && (
                              <option value={c.compareTo}>
                                {c.compareTo} earlier
                              </option>
                            )}
                        </select>
                      </label>
                      <label>
                        Cache timeout
                        <input
                          placeholder="e.g. 5m"
                          value={c.cacheTimeout ?? ""}
                          onChange={(e) =>
                            setConfig(
                              "cacheTimeout",
                              e.target.value || undefined,
                            )
                          }
                        />
                      </label>
                      <label className="check">
                        <input
                          type="checkbox"
                          checked={!!c.hideTimeOverride}
                          onChange={(e) =>
                            setConfig(
                              "hideTimeOverride",
                              e.target.checked || undefined,
                            )
                          }
                        />{" "}
                        Hide the time override
                      </label>
                      <p className="help-text oe-wide">
                        Compare with draws each series again, dashed, from that
                        far back. Cache timeout lets results be reused for up to
                        an hour, but never longer than the refresh interval.
                      </p>
                    </fieldset>
                    {ds ? (
                      <QueryList
                        ds={ds as unknown as PagesDatasource}
                        targets={
                          (c.targets?.length
                            ? c.targets
                            : [
                                newTarget(ds as unknown as PagesDatasource, []),
                              ]) as unknown as PagesTarget[]
                        }
                        onChange={(t) => setConfig("targets", t)}
                        onRun={() => run()}
                        panel
                        onInsert={() => setInserting(true)}
                      />
                    ) : (
                      <LoadingPlaceholder label="Loading data sources…" inset />
                    )}
                  </div>
                ))}
              {tab === "transformations" && (
                <Transformations
                  value={transformations}
                  onChange={(t) =>
                    setConfig("transformations", t.length ? t : undefined)
                  }
                  input={frames}
                  steps={processed?.steps}
                />
              )}
            </Tabs>
          </div>
        </div>
        <aside className="oe-side" aria-label="Panel options">
          <div className="oe-viz">
            <button
              type="button"
              aria-expanded={picker}
              onClick={() => setPicker((p) => !p)}
            >
              Visualization: <strong>{typeInfo?.name ?? model.type}</strong>
            </button>
            {picker && (
              <div className="oe-viz-list">
                <label>
                  <span className="sr-only">Search visualizations</span>
                  <input
                    type="search"
                    placeholder="Search visualizations"
                    value={pickQ}
                    onChange={(e) => setPickQ(e.target.value)}
                    autoFocus
                  />
                </label>
                {suggestions.length > 0 && !pickQ && (
                  <>
                    <h3>Suggestions for This Data</h3>
                    <ul>
                      {suggestions.slice(0, 4).map((s) => (
                        <li key={s.type}>
                          <button
                            type="button"
                            aria-pressed={s.type === rid}
                            onClick={() => changeType(s.type)}
                          >
                            <strong>{s.name}</strong>
                            <span>
                              Fits the data{" "}
                              {s.score >= 80
                                ? "well"
                                : s.score >= 50
                                  ? "fairly"
                                  : "loosely"}
                            </span>
                          </button>
                        </li>
                      ))}
                    </ul>
                  </>
                )}
                <h3>All Visualizations</h3>
                <ul>
                  {types.map(([id, t]) => (
                    <li key={id}>
                      <button
                        type="button"
                        aria-pressed={id === rid}
                        onClick={() => changeType(id)}
                      >
                        <strong>{t.name}</strong>
                        <span>{t.description}</span>
                      </button>
                    </li>
                  ))}
                  {!types.length && (
                    <li className="dg-note">
                      <Search size={15} aria-hidden="true" /> No visualization
                      matches.
                    </li>
                  )}
                </ul>
              </div>
            )}
          </div>
          <OptionsPane
            model={model}
            onChange={setModel}
            variables={vars.filter(
              (v) => v.type !== "adhoc" && v.type !== "constant",
            )}
            registryId={rid}
            fieldNames={fieldNames}
          />
        </aside>
      </div>
      {inspect && (
        <Inspector
          title={model.title || "Panel"}
          data={{ ...data, processed: processed?.frames }}
          panelJSON={{ type: model.type, title: model.title, ...model.config }}
          onClose={() => setInspect(false)}
          onApplyJSON={(v) => {
            const { type, title, ...config } = v as {
              type?: string;
              title?: string;
            } & Record<string, unknown>;
            if (
              type !== undefined &&
              (typeof type !== "string" || !type.startsWith("obs."))
            )
              return "type must be a panel type such as obs.timeseries.";
            if (config.targets !== undefined && !Array.isArray(config.targets))
              return "targets must be a list of queries.";
            const m: PanelModel = {
              type: type ?? model.type,
              title: typeof title === "string" ? title : model.title,
              config,
            };
            setModel(m);
            run(m);
          }}
        />
      )}
      {inserting && (
        <LibraryPicker
          sources={sources as unknown as PagesDatasource[]}
          ds={ds?.uid}
          useLabel="Insert"
          onClose={() => setInserting(false)}
          onUse={(s) => {
            setInserting(false);
            insertSaved(s);
          }}
        />
      )}
      {savingLibrary && (
        <SaveLibrary
          name={model.title || "Panel"}
          onClose={() => setSavingLibrary(false)}
          onSave={async (name, folderId) => {
            const p = await createLibraryPanel({
              name,
              type: model.type,
              model: { ...model.config, title: model.title },
              folderId,
            });
            setLibrary(p);
            setSavingLibrary(false);
            setNote(
              `Saved as the library panel “${p.name}”. Other dashboards can now add it.`,
            );
          }}
        />
      )}
    </div>
  );
}

function SaveLibrary({
  name,
  onClose,
  onSave,
}: {
  name: string;
  onClose: () => void;
  onSave: (name: string, folderId: string) => Promise<void>;
}) {
  const [value, setValue] = useState(name);
  const [folders, setFolders] = useState<Folder[]>([]);
  const [folder, setFolder] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    loadFolders()
      .then((f) =>
        setFolders(
          f.filter((x) => x.access === "edit" || x.access === "admin"),
        ),
      )
      .catch(() => setFolders([]));
  }, []);
  return (
    <Modal title="Save as Library Panel" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setBusy(true);
          onSave(value.trim(), folder)
            .catch((err) => setError(message(err)))
            .finally(() => setBusy(false));
        }}
      >
        <HelpTip doc="observe">
          A library panel is kept once and can be added to many dashboards.
        </HelpTip>
        <p>Editing it changes it everywhere.</p>
        <Field label="Name">
          <input
            value={value}
            maxLength={80}
            required
            autoFocus
            onChange={(e) => setValue(e.target.value)}
          />
        </Field>
        <Field
          helpDoc="observe"
          label="Folder"
          hint="People who may see the folder may use the panel; without a folder only you can"
        >
          <select value={folder} onChange={(e) => setFolder(e.target.value)}>
            <option value="">No folder (only you)</option>
            {folders.map((f) => (
              <option key={f.id} value={f.id}>
                {f.title}
              </option>
            ))}
          </select>
        </Field>
        {error && <p className="inline-error">{error}</p>}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Library Panel"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
