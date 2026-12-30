import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  createElement,
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import {
  ArrowLeft,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  Info,
  House,
  Pencil,
  Plus,
  Redo2,
  RefreshCw,
  RotateCcw,
  Search,
  Settings as SettingsIcon,
  Share2,
  Undo2,
} from "lucide-react";
import { message, type User } from "../../lib/api";
import { Ago, ResourceHeader, Status } from "../../components/workspace";
import { Empty, Field, Modal } from "../../components/ui";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import Grid from "../../components/grid/Grid";
import {
  breakpointFor,
  breakpoints,
  columns,
  describe,
  layoutFor,
  moveTo,
  place,
  resizeTo,
  type Breakpoint,
  type Layout,
} from "../../components/grid/layout";
import Boundary from "../webviews/Boundary";
import {
  createDashboard,
  dashboardFromLocation,
  dashboardHash,
  hashParams,
  isConflict,
  limitsOf,
  loadCatalog,
  loadDashboard,
  loadDashboards,
  loadPreferences,
  loadTemplates,
  newID,
  preview,
  resetDashboard,
  saveDashboard,
  savePreferences,
  setHashParams,
  useData,
  type Catalog,
  type Dashboard as Board,
  type DashboardLink,
  type DashboardSummary,
  type Data,
  type PreferencesView,
  type Template,
  type Widget,
} from "./model";
import { views, widgetHidden, widgetServed, type Context } from "./widgets";
import { sectionView } from "../../lib/sections";
import { OpenView } from "../../lib/pagewidth";
import WidgetSettings from "./Settings";
import DashboardSettings from "./DashboardSettings";
import { CustomizeButton, ResetHome } from "./Home";
import Share from "./Share";
import {
  AnnotationToggles,
  RefreshPicker,
  TimePicker,
  VariablesBar,
} from "./Toolbar";
import { useVariables } from "./useVariables";
import {
  adhocFilters,
  interpolate,
  payload,
  scopeOf,
  valuesOf,
} from "./variables";
import { defaultSource, loadDatasources, type Datasource } from "./obsapi";
import {
  durationMs,
  MIN_REFRESH_SECONDS,
  resolveRange,
  type Range,
} from "./time";
import {
  configOf,
  isPanel,
  panelOptions,
  panelQuery,
  registryId,
  resolve,
  rowOf,
  runsQueries,
  useAnnotations,
  annotationsForPanel,
  useLibrary,
  useListItems,
  useObsData,
  viewLayout,
  withDeploys,
  type Instance,
  type PanelConfig,
  type RowConfig,
} from "./panels";
import "../observe/editor/observe-editor.css";
import { poll } from "../../lib/poll";
import { clampRefresh, refreshMsOf, useLiveSettings } from "./live";
import { LiveAnnouncer } from "./LiveStatus";
import { currentEdition, pageServed } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";
import PanelActions, { type PanelAction } from "./PanelActions";
import { chromeOf, withoutKiosk } from "./chrome";
import { setCustomUnits, type CustomUnit } from "../observe/lib/units";
import { PlaylistBar } from "./Playlists";
import { QuickRanges } from "./QuickRanges";
import { panelStyle, setSeriesPalette } from "../observe/lib/palette";

const PanelView = lazy(() => import("../observe/panels/PanelView"));

const PanelEditor = lazy(() => import("../observe/editor/PanelEditor"));
const Inspector = lazy(() => import("../observe/editor/Inspector"));
const Import = lazy(() => import("./Import"));

const sizes: Record<string, [number, number]> = {
  S: [3, 4],
  M: [6, 6],
  L: [6, 12],
  XL: [12, 12],
};

type Session = { draft: Board; undo: Board[]; redo: Board[] };

// useWidth reports an element's width as it changes.
function useWidth() {
  const [el, setEl] = useState<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(1200);
  useEffect(() => {
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setWidth(e.contentRect.width));
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return [setEl, width] as const;
}

// Starter offers the templates when someone has no dashboard yet.
export function Starter({ onCreated }: { onCreated: (d: Board) => void }) {
  const [templates, setTemplates] = useState<Template[] | null>(null),
    [busy, setBusy] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    loadTemplates()
      .then(setTemplates)
      .catch((e) => setError(message(e)));
  }, []);
  return (
    <div className="dg-starter">
      <Empty title="Build Your First Dashboard">
        Start from a template below, or{" "}
        <a href="#dashboard/import">import a Grafana dashboard</a>.
      </Empty>
      {error && <p className="inline-error">{error}</p>}
      <ul className="dg-templates">
        {templates?.map((t) => (
          <li key={t.key}>
            <strong>{t.name}</strong>
            <span>{t.description}</span>
            <small>
              {t.widgets.length ? `${t.widgets.length} widgets` : "No widgets"}
            </small>
            <button
              type="button"
              disabled={!!busy}
              onClick={() => {
                setBusy(t.key);
                createDashboard({ template: t.key })
                  .then(onCreated)
                  .catch((e) => setError(message(e)))
                  .finally(() => setBusy(""));
              }}
            >
              {busy === t.key ? "Creating…" : `Use ${t.name}`}
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}

// Picker adds a widget from the catalog.
function Picker({
  catalog,
  onAdd,
  onClose,
}: {
  catalog: Catalog;
  onAdd: (type: string) => void;
  onClose: () => void;
}) {
  const [q, setQ] = useState("");
  const match = (s: Catalog["widgets"][number]) =>
    !q ||
    (s.name + " " + s.description + " " + s.category)
      .toLowerCase()
      .includes(q.toLowerCase());
  return (
    <Modal title="Add a Widget or Panel" onClose={onClose} wide>
      <div className="dg-picker">
        <Field label="Search widgets and panels">
          <input
            type="search"
            value={q}
            autoFocus
            onChange={(e) => setQ(e.target.value)}
          />
        </Field>
        {catalog.categories.map((cat) => {
          const items = catalog.widgets.filter(
            (s) =>
              s.category === cat && match(s) && s.type !== "obs.placeholder",
          );
          return items.length ? (
            <section key={cat} aria-label={cat}>
              <h3>{cat}</h3>
              <ul>
                {items.map((s) => (
                  <li key={s.type}>
                    <div>
                      <strong>{s.name}</strong>
                      <span>{s.description}</span>
                    </div>
                    <button
                      type="button"
                      aria-label={`Add ${s.name}`}
                      onClick={() => onAdd(s.type)}
                    >
                      <Plus size={16} aria-hidden="true" /> Add
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          ) : null;
        })}
        {!catalog.widgets.some(match) && (
          <p className="dg-note">
            <Search size={16} aria-hidden="true" /> No widget matches “{q}”.
          </p>
        )}
      </div>
    </Modal>
  );
}

// The page: #dashboard/import imports; anything else shows a dashboard.
export default function Dashboard(props: {
  user: User;
  refreshSeconds: number;
}) {
  const [ref, setRef] = useState(dashboardFromLocation);
  useEffect(() => {
    const follow = () => setRef(dashboardFromLocation());
    window.addEventListener("hashchange", follow);
    window.addEventListener("popstate", follow);
    return () => {
      window.removeEventListener("hashchange", follow);
      window.removeEventListener("popstate", follow);
    };
  }, []);
  if (ref === "import")
    return (
      <Suspense fallback={<LoadingPlaceholder label="Loading…" inset />}>
        <Import />
      </Suspense>
    );
  return <DashboardView {...props} ref_={ref} />;
}

function dashboardLinkHref(
  l: DashboardLink,
  params: URLSearchParams,
  url: string,
) {
  const keep = new URLSearchParams();
  if (l.keepTime)
    for (const k of ["from", "to"])
      if (params.get(k)) keep.set(k, params.get(k)!);
  if (l.includeVars)
    for (const [k, v] of params) if (k.startsWith("var-")) keep.append(k, v);
  const q = keep.toString();
  if (!q) return url;
  return url + (url.includes("?") ? "&" : "?") + q;
}

function DashboardView({
  user,
  refreshSeconds,
  ref_: ref,
}: {
  user: User;
  refreshSeconds: number;
  ref_: string;
}) {
  const [list, setList] = useState<DashboardSummary[] | null>(null),
    [board, setBoard] = useState<Board | null>(null),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [session, setSession] = useState<Session | null>(null),
    [picking, setPicking] = useState(false),
    [prefs, setPrefs] = useState<PreferencesView | null>(null),
    [resetting, setResetting] = useState(false),
    [configuring, setConfiguring] = useState<{
      id: string;
      live: boolean;
    } | null>(null),
    [error, setError] = useState(""),
    [saving, setSaving] = useState(false),
    [conflict, setConflict] = useState(false),
    [nonce, setNonce] = useState(0),
    [arranging, setArranging] = useState<string | null>(null),
    [range, setRange] = useState<Range>({ from: "now-6h", to: "now" }),
    [timezone, setTimezone] = useState<string | undefined>(undefined),
    [refresh, setRefresh] = useState(""),
    [tick, setTick] = useState(0),
    [collapsed, setCollapsed] = useState<Record<string, boolean>>({}),
    [viewPanel, setViewPanel] = useState<string | null>(null),
    [editPanel, setEditPanel] = useState<string | null>(null),
    [inspecting, setInspecting] = useState<string | null>(null),
    [settings, setSettings] = useState(false),
    [sharing, setSharing] = useState<{ panelId?: string } | null>(null),
    [annoOn, setAnnoOn] = useState<Record<string, boolean>>({}),
    [sources, setSources] = useState<Datasource[]>([]),
    [paused, setPaused] = useState(false),
    [manual, setManual] = useState(0),
    [chrome, setChrome] = useState(() => chromeOf(hashParams()));
  // Kiosk mode and hidden controls follow the link (Grafana's parameters).
  useEffect(() => {
    const follow = () => setChrome(chromeOf(hashParams()));
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, []);
  useEffect(() => {
    document.body.classList.toggle("dg-kiosk", chrome.kiosk);
    if (!chrome.kiosk) return;
    const leave = (e: globalThis.KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      if (document.querySelector("[role=dialog],[role=alertdialog]")) return;
      setHashParams(withoutKiosk(hashParams()));
      setChrome(chromeOf(hashParams()));
    };
    window.addEventListener("keydown", leave);
    return () => {
      window.removeEventListener("keydown", leave);
      document.body.classList.remove("dg-kiosk");
    };
  }, [chrome.kiosk]);
  const liveSettings = useLiveSettings();
  const effectiveRefresh = clampRefresh(
    refresh,
    liveSettings.minRefreshSeconds,
  );
  const [wrap, width] = useWidth();
  const bp: Breakpoint = breakpointFor(width);

  useEffect(() => {
    loadCatalog()
      .then(setCatalog)
      .catch((e) => setError(message(e)));
  }, []);
  // The home page the person has, and what it can be reset to.
  const reloadPrefs = () =>
    loadPreferences()
      .then(setPrefs)
      .catch(() => undefined);
  useEffect(() => {
    void reloadPrefs();
  }, []);
  const reloadList = () =>
    loadDashboards()
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void reloadList();
  }, []);
  // Which dashboard: the link's, else the default, else the first.
  useEffect(() => {
    if (!list) return;
    let alive = true;
    (async () => {
      let target = ref;
      if (!target) {
        const prefs = await loadPreferences().catch(() => null);
        target =
          list.find((d) => d.id === prefs?.defaultDashboardId)?.slug ??
          list[0]?.slug ??
          "";
      }
      if (!target) {
        setBoard(null);
        return;
      }
      try {
        const d = await loadDashboard(target);
        if (alive) {
          setBoard(d);
          setError("");
          // A link with edit=1 (Customize) opens it ready to change.
          const p = hashParams();
          const edit = p.get("edit") === "1" && !!d.canEdit;
          setSession(edit ? { draft: d, undo: [], redo: [] } : null);
          setPicking(edit);
          if (p.has("edit")) {
            p.delete("edit");
            setHashParams(p);
          }
        }
      } catch (e) {
        if (alive) setError(message(e));
      }
    })();
    return () => {
      alive = false;
    };
  }, [ref, list, nonce]);

  // A new dashboard takes its time, refresh and view from the link, or
  // from its own settings.
  useEffect(() => {
    if (!board) return;
    const p = hashParams();
    setRange({
      from: p.get("from") || board.time?.from || "now-6h",
      to: p.get("to") || board.time?.to || "now",
    });
    setTimezone(p.get("timezone") || board.time?.timezone || undefined);
    setRefresh(p.get("refresh") ?? board.time?.refresh ?? "");
    setViewPanel(p.get("viewPanel"));
    setEditPanel(null);
    setSettings(false);
    setCollapsed({});
    // Only a different dashboard resets these.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [board?.id]);

  const shown = session?.draft ?? board;
  // What the person may do with it as a home page.
  const mine = !!board && board.ownerId === user.id && !board.folderId;
  const opensFirst =
    prefs?.startPage === "dashboard" && prefs.defaultDashboardId === board?.id;
  const choose = (startPage: "overview" | "dashboard", id: string) =>
    savePreferences({ startPage, defaultDashboardId: id })
      .then(reloadPrefs)
      .catch((e) => setError(message(e)));
  const homeActions: RowAction[] =
    !board || !prefs?.ownHome || !pageServed(currentEdition(), "Overview")
      ? []
      : [
          opensFirst
            ? {
                label: "Open on Overview Instead",
                icon: House,
                onSelect: () => choose("overview", board.id),
              }
            : {
                label: "Open After I Sign In",
                icon: House,
                onSelect: () => choose("dashboard", board.id),
              },
          ...(mine &&
          prefs.defaultDashboardId === board.id &&
          prefs.home?.dashboardId !== board.id
            ? [
                {
                  label: "Reset to the Default…",
                  icon: RotateCcw,
                  onSelect: () => setResetting(true),
                },
              ]
            : []),
        ];
  // The dashboard's own series palette, while it is shown.
  setSeriesPalette(
    (shown?.look as { palette?: string[] } | undefined)?.palette ?? null,
  );
  setCustomUnits(
    (shown?.look as { units?: CustomUnit[] } | undefined)?.units ?? null,
  );
  useEffect(
    () => () => {
      setSeriesPalette(null);
      setCustomUnits(null);
    },
    [],
  );
  const wide = shown?.columns === 24 ? 24 : 12;
  const cols = columns(bp, wide);
  const hasObs =
    !!shown &&
    (shown.widgets.some((w) => w.type.startsWith("obs.")) ||
      (shown.variables?.length ?? 0) > 0 ||
      (shown.annotations?.length ?? 0) > 0);
  useEffect(() => {
    if (hasObs && !sources.length)
      loadDatasources()
        .then(setSources)
        .catch(() => setSources([]));
  }, [hasObs, sources.length]);

  // The link follows the time range, refresh and the panel on view.
  useEffect(() => {
    if (!board) return;
    const p = hashParams();
    const set = (k: string, v: string | null | undefined, dflt?: string) =>
      v && v !== dflt ? p.set(k, v) : p.delete(k);
    set("from", range.from, board.time?.from || "now-6h");
    set("to", range.to, board.time?.to || "now");
    set("timezone", timezone, board.time?.timezone);
    set("refresh", refresh, board.time?.refresh || "");
    set("viewPanel", viewPanel);
    setHashParams(p);
  }, [board, range, timezone, refresh, viewPanel]);

  const timeOpts = {
    timezone,
    weekStart: shown?.time?.weekStart,
    fiscalYearStartMonth: shown?.time?.fiscalYearStartMonth,
  };
  // abs is resolved again on each refresh, so "now" moves on.
  const abs = useMemo(
    () => resolveRange(range, timeOpts),
    [range.from, range.to, timezone, tick],
  ); // eslint-disable-line react-hooks/exhaustive-deps

  const variables = useVariables(
    board?.variables,
    `${board?.id}:${board?.version}`,
    {
      range: abs,
      rangeKey: `${range.from}|${range.to}`,
      dashboard: board?.uid ?? board?.name ?? "",
      timezone,
    },
  );
  const vars = variables.vars;
  const varsPayload = useMemo(() => payload(vars, abs), [vars, abs]);
  const adhoc = useMemo(() => adhocFilters(vars), [vars]);

  const {
    data,
    error: dataError,
    setData,
    reload,
  } = useData(board?.id, board?.version ?? 0, refreshSeconds);
  const { library, reloadLibrary } = useLibrary(shown?.widgets ?? []);
  const resolved = useMemo(() => {
    const out: Record<string, ReturnType<typeof resolve>> = {};
    for (const w of shown?.widgets ?? []) out[w.id] = resolve(w, library);
    return out;
  }, [shown?.widgets, library]);
  const limits = useMemo(
    () => limitsOf(shown?.widgets ?? [], catalog, wide),
    [shown?.widgets, catalog, wide],
  );
  const ids = useMemo(
    () => (shown?.widgets ?? []).map((w) => w.id),
    [shown?.widgets],
  );
  const { layout, custom } = useMemo(
    () =>
      shown
        ? layoutFor(shown.layouts, bp, ids, limits, wide)
        : { layout: [] as Layout, custom: false },
    [shown, bp, ids, limits, wide],
  );
  const view = useMemo(
    () =>
      viewLayout(
        layout,
        (shown?.widgets ?? []).map((w) => resolved[w.id]?.widget ?? w),
        vars,
        cols,
        { editing: !!session, collapsed },
      ),
    [layout, shown?.widgets, resolved, vars, cols, session, collapsed],
  );
  const labels = useMemo(() => {
    const out: Record<string, string> = {};
    for (const it of view.layout) {
      const w = view.instances[it.i]?.widget;
      if (!w) continue;
      const base =
        w.type === "obs.row" ? ((w.config ?? {}) as RowConfig).title : w.title;
      const scope = scopeOf(vars, { repeat: view.instances[it.i]?.repeat });
      out[it.i] = interpolate(
        base || catalog?.widgets.find((s) => s.type === w.type)?.name || w.type,
        scope,
        { format: "text" },
      );
    }
    return out;
  }, [view, vars, catalog]);

  // One batched query for every panel on view.
  const colWidth = width / Math.max(1, cols);
  const panelQueries = useMemo(() => {
    const def = defaultSource(sources)?.uid ?? "wmi-metrics";
    const out = [];
    for (const it of view.layout) {
      if (it.hidden) continue;
      if (viewPanel && it.i !== viewPanel) continue;
      const inst = view.instances[it.i];
      if (!inst || !runsQueries(inst.widget.type)) continue;
      const scope = scopeOf([], { repeat: inst.repeat });
      const q = panelQuery(
        it.i,
        inst.widget,
        viewPanel ? width : it.w * colWidth,
        abs,
        scope,
        def,
      );
      if (q) out.push(q);
    }
    return out;
  }, [view, sources, abs, colWidth, viewPanel, width]);
  const queryInput = {
    dashboard: board?.uid ?? "",
    range: abs,
    vars: varsPayload,
    adhoc,
    timezone,
    defaultDatasource: "",
  };
  // Live updates: at the refresh interval (never below the instance's
  // minimum), by one panel stream when the range ends now, else by
  // polling; paused on request and while the page is hidden.
  const refreshMs = paused ? 0 : refreshMsOf(effectiveRefresh);
  const obs = useObsData(
    panelQueries,
    queryInput,
    tick,
    variables.ready && !editPanel && !settings,
    {
      stream: liveSettings.streaming,
      refreshMs,
      range,
      nonce: manual,
    },
  );
  // The tick still moves "now" for annotations and list panels; while the
  // stream runs it is slower, as the stream keeps the panels current.
  useEffect(() => {
    if (!refreshMs) return;
    return poll(
      () => setTick((t) => t + 1),
      obs.streaming ? Math.max(60000, refreshMs) : refreshMs,
    );
  }, [refreshMs, obs.streaming]);
  // Deploys are marked on every dashboard with Observe panels, scoped by
  // its Server, Stack or container variable.
  const charts = !!shown?.widgets.some((w) => w.type.startsWith("obs."));
  const annoQueries = useMemo(
    () =>
      charts
        ? withDeploys(shown?.annotations ?? [], varsPayload)
        : (shown?.annotations ?? []),
    [charts, shown?.annotations, varsPayload],
  );
  const annotations = useAnnotations(annoQueries, annoOn, queryInput, tick);
  const listTypes = useMemo(
    () =>
      view.layout
        .filter((it) => !it.hidden)
        .map((it) => view.instances[it.i]?.widget.type ?? ""),
    [view],
  );
  const items = useListItems(listTypes, abs, tick);

  // edit changes the draft, remembering the step for Undo.
  function edit(change: (d: Board) => Board) {
    setSession((s) =>
      s
        ? {
            draft: change(s.draft),
            undo: [...s.undo.slice(-49), s.draft],
            redo: [],
          }
        : s,
    );
  }
  const setLayout = (l: Layout) =>
    edit((d) => ({
      ...d,
      layouts: {
        ...d.layouts,
        [bp]: l
          .filter((it) => !view.instances[it.i]?.copyOf)
          .map((it) => ({ ...it, hidden: undefined })),
      },
    }));

  // mergePreview reads data for a widget that is not saved yet.
  function mergePreview(w: Widget) {
    if (w.type.startsWith("obs.")) return;
    preview(w)
      .then((p: Data) =>
        setData((d) =>
          d
            ? {
                ...d,
                keys: { ...d.keys, ...p.keys },
                widgets: { ...d.widgets, [w.id]: p.widgets.preview ?? [] },
              }
            : { ...p, widgets: { [w.id]: p.widgets.preview ?? [] } },
        ),
      )
      .catch(() => undefined);
  }

  function starterConfig(type: string): Record<string, unknown> | undefined {
    if (type === "obs.row") return { title: "Row", panels: [] };
    if (!type.startsWith("obs.") || !runsQueries(type))
      return type === "obs.text"
        ? { options: { mode: "markdown", content: "" } }
        : undefined;
    const ds = defaultSource(sources);
    const uid = ds?.uid ?? "wmi-metrics";
    const target: Record<string, unknown> = {
      refId: "A",
      datasource: { uid, type: ds?.kind },
    };
    if (!ds || ds.queryLanguage === "promql" || ds.queryLanguage === "logql")
      target.expr = "";
    return { datasource: { uid, type: ds?.kind }, targets: [target] };
  }

  function add(type: string) {
    const spec = catalog?.widgets.find((s) => s.type === type);
    if (!spec || !board) return;
    const w: Widget = { id: newID(type, ids), type };
    const cfg = starterConfig(type);
    if (cfg) w.config = cfg;
    const scale = wide === 24 ? 2 : 1;
    const change = (d: Board) => {
      const lims = {
        ...limitsOf(d.widgets, catalog, wide),
        [w.id]: { minW: spec.minW, minH: spec.minH },
      };
      const lg = layoutFor(
        d.layouts,
        "lg",
        d.widgets.map((x) => x.id),
        lims,
        wide,
      ).layout;
      const wW = type === "obs.row" ? wide : spec.w * scale;
      const layouts = {
        ...d.layouts,
        lg: place(lg, { i: w.id, w: wW, h: spec.h }, wide, lims),
      };
      if (bp !== "lg" && d.layouts[bp]?.length)
        layouts[bp] = place(
          layout,
          { i: w.id, w: Math.min(wW, cols), h: spec.h },
          cols,
          lims,
        );
      return { ...d, widgets: [...d.widgets, w], layouts };
    };
    if (session) edit(change);
    else setSession({ draft: change(board), undo: [board], redo: [] });
    setPicking(false);
    if (isPanel(type) && runsQueries(type)) setEditPanel(w.id);
    else if (!type.startsWith("obs.")) {
      mergePreview(w);
      setConfiguring({ id: w.id, live: false });
    } else if (type === "obs.text") setEditPanel(w.id);
  }

  function remove(id: string) {
    edit((d) => ({
      ...d,
      widgets: d.widgets
        .filter((w) => w.id !== id)
        .map((w) =>
          w.type === "obs.row"
            ? {
                ...w,
                config: {
                  ...(w.config ?? {}),
                  panels: (((w.config ?? {}) as RowConfig).panels ?? []).filter(
                    (k) => k !== id,
                  ),
                },
              }
            : w,
        ),
      layouts: Object.fromEntries(
        Object.entries(d.layouts).map(([k, l]) => [
          k,
          (l ?? []).filter((it) => it.i !== id),
        ]),
      ),
    }));
  }

  function duplicate(id: string) {
    const w = shown?.widgets.find((x) => x.id === id);
    const it = layout.find((x) => x.i === id);
    if (!w || !it) return;
    const copy = { ...w, id: newID(w.type, ids) };
    edit((d) => ({
      ...d,
      widgets: [...d.widgets, copy],
      layouts: {
        ...d.layouts,
        [bp]: place(layout, { i: copy.id, w: it.w, h: it.h }, cols, {
          ...limits,
          [copy.id]: limits[id],
        }),
      },
    }));
    mergePreview(copy);
  }

  // moveToRow puts a panel into a row (or takes it out with "").
  function moveToRow(id: string, row: string) {
    edit((d) => ({
      ...d,
      widgets: d.widgets.map((w) => {
        if (w.type !== "obs.row") return w;
        const rc = (w.config ?? {}) as RowConfig;
        const panels = (rc.panels ?? []).filter((k) => k !== id);
        if (w.id === row) panels.push(id);
        return { ...w, config: { ...rc, panels } };
      }),
    }));
  }

  async function save(next: Board) {
    setSaving(true);
    try {
      const saved = await saveDashboard(next);
      setBoard(saved);
      setSession(null);
      setError("");
      setConflict(false);
      if (saved.ownerId === user.id && saved.slug !== board?.slug)
        history.replaceState(null, "", dashboardHash(saved.slug, hashParams()));
      void reloadList();
      return saved;
    } catch (e) {
      const text = message(e);
      setError(text);
      setConflict(isConflict(text));
      throw e;
    } finally {
      setSaving(false);
    }
  }

  // savePanel saves the dashboard with a panel changed; it answers the
  // error to show in the editor.
  async function savePanel(w: Widget): Promise<string | void> {
    const base = session?.draft ?? board;
    if (!base) return "The dashboard is not loaded";
    try {
      await save({
        ...base,
        widgets: base.widgets.map((x) => (x.id === w.id ? w : x)),
      });
      setEditPanel(null);
      reloadLibrary();
    } catch (e) {
      const text = message(e);
      return isConflict(text)
        ? `${text}. Your panel changes are kept in this editor; copy what you need, then reload the dashboard.`
        : text;
    }
  }

  function applyPanel(w: Widget) {
    if (!board) return;
    const change = (d: Board) => ({
      ...d,
      widgets: d.widgets.map((x) => (x.id === w.id ? w : x)),
    });
    if (session) edit(change);
    else setSession({ draft: change(board), undo: [board], redo: [] });
    setEditPanel(null);
    reloadLibrary();
  }

  const startEdit = useCallback((id: string) => {
    setEditPanel(id);
    setViewPanel(null);
  }, []);

  function menu(id: string, only = false): RowAction[] {
    const inst = view.instances[id];
    const base = inst?.copyOf ?? id;
    const it = layout.find((x) => x.i === base);
    const w = shown?.widgets.find((x) => x.id === base);
    if (!it || !w) return [];
    const obsPanel = isPanel(w.type);
    const panelActions: RowAction[] = obsPanel
      ? [
          {
            label: viewPanel === id ? "Back to the Dashboard (v)" : "View (v)",
            onSelect: () => setViewPanel(viewPanel === id ? null : id),
          },
          ...(board?.canEdit
            ? [{ label: "Edit (e)", onSelect: () => startEdit(base) }]
            : []),
          { label: "Inspect (i)", onSelect: () => setInspecting(id) },
          { label: "Share", onSelect: () => setSharing({ panelId: id }) },
        ]
      : [];
    if (!session)
      return [
        ...panelActions,
        ...(board?.canEdit && !obsPanel && w.type !== "obs.row"
          ? [
              {
                label: "Settings",
                onSelect: () => setConfiguring({ id, live: true }),
              },
            ]
          : []),
      ];
    const moveBy = (dx: number, dy: number) =>
      setLayout(
        moveTo(
          layout,
          base,
          it.x + dx,
          it.y + dy,
          cols,
          limits,
          shown!.compact,
        ),
      );
    const sizeBy = (dw: number, dh: number) =>
      setLayout(
        resizeTo(
          layout,
          base,
          it.w + dw,
          it.h + dh,
          cols,
          limits,
          shown!.compact,
        ),
      );
    const scale = cols === 24 ? 2 : 1;
    const arrange: RowAction[] = [
      ...Object.entries(sizes).map(([name, [sw, sh]]) => ({
        label: `Size ${name}`,
        onSelect: () =>
          setLayout(
            resizeTo(
              layout,
              base,
              Math.min(sw * scale, cols),
              sh,
              cols,
              limits,
              shown!.compact,
            ),
          ),
      })),
      {
        label: "Move Left",
        onSelect: () => moveBy(-1, 0),
        disabled: it.x === 0,
      },
      {
        label: "Move Right",
        onSelect: () => moveBy(1, 0),
        disabled: it.x + it.w >= cols,
      },
      { label: "Move Up", onSelect: () => moveBy(0, -1), disabled: it.y === 0 },
      { label: "Move Down", onSelect: () => moveBy(0, 1) },
      {
        label: "Wider",
        onSelect: () => sizeBy(1, 0),
        disabled: it.x + it.w >= cols,
      },
      {
        label: "Narrower",
        onSelect: () => sizeBy(-1, 0),
        disabled: it.w <= (limits[base]?.minW ?? 1),
      },
      { label: "Taller", onSelect: () => sizeBy(0, 1) },
      {
        label: "Shorter",
        onSelect: () => sizeBy(0, -1),
        disabled: it.h <= (limits[base]?.minH ?? 1),
      },
    ];
    if (only) return arrange;
    const rows = shown!.widgets.filter((x) => x.type === "obs.row");
    const inRow = rowOf(shown!.widgets)[base];
    const rowActions: RowAction[] =
      w.type !== "obs.row" && rows.length
        ? [
            ...rows
              .filter((r) => r.id !== inRow)
              .map((r) => ({
                label: `Put in row “${((r.config ?? {}) as RowConfig).title || r.id}”`,
                onSelect: () => moveToRow(base, r.id),
              })),
            ...(inRow
              ? [
                  {
                    label: "Take out of its row",
                    onSelect: () => moveToRow(base, ""),
                  },
                ]
              : []),
          ]
        : [];
    return [
      ...(obsPanel
        ? [{ label: "Edit (e)", onSelect: () => startEdit(base) }]
        : w.type === "obs.row"
          ? [
              {
                label: "Row settings",
                onSelect: () => setConfiguring({ id: base, live: false }),
              },
            ]
          : [
              {
                label: "Settings",
                onSelect: () => setConfiguring({ id: base, live: false }),
              },
            ]),
      { label: "Move or Resize…", onSelect: () => setArranging(base) },
      {
        label: it.locked ? "Unlock Position" : "Lock Position",
        onSelect: () =>
          setLayout(
            layout.map((x) => (x.i === base ? { ...x, locked: !x.locked } : x)),
          ),
      },
      ...rowActions,
      { label: "Duplicate", onSelect: () => duplicate(base) },
      { label: "Remove", onSelect: () => remove(base), danger: true },
    ];
  }

  function context(w: Widget): Context {
    return {
      widget: w,
      config: (w.config ?? {}) as Record<string, unknown>,
      data,
      user,
      editing: !!session,
      canEdit: !!board?.canEdit,
      setConfig: async (config) => {
        if (!board) return;
        await save({
          ...board,
          widgets: board.widgets.map((x) =>
            x.id === w.id ? { ...x, config } : x,
          ),
        });
      },
      render: (child) => (
        <Boundary label={child.title || child.type} compact>
          {views[child.type] ? (
            createElement(views[child.type].view, context(child))
          ) : (
            <p className="dg-note">Unknown widget</p>
          )}
        </Boundary>
      ),
    };
  }

  const varMap = useMemo(
    () =>
      Object.fromEntries(
        vars
          .filter((v) => v.type !== "adhoc")
          .map((v) => [v.name, valuesOf(v)]),
      ),
    [vars],
  );

  function panelKey(e: KeyboardEvent, id: string, base: string) {
    const t = e.target as HTMLElement;
    if (
      e.ctrlKey ||
      e.metaKey ||
      e.altKey ||
      /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) ||
      t.isContentEditable
    )
      return;
    if (e.key === "v") {
      e.preventDefault();
      setViewPanel(viewPanel === id ? null : id);
    } else if (e.key === "e" && board?.canEdit) {
      e.preventDefault();
      startEdit(base);
    } else if (e.key === "i") {
      e.preventDefault();
      setInspecting(id);
    } else if (e.key === "Escape" && viewPanel) {
      e.preventDefault();
      setViewPanel(null);
    }
  }

  function obsBody(id: string, inst: Instance, height?: number) {
    const w = inst.widget;
    const c = configOf(w);
    const d = obs.data[id];
    const scope = scopeOf(vars, {
      from: abs.from,
      to: abs.to,
      dashboard: board?.name,
      user: user.username,
      repeat: inst.repeat,
    });
    const err = resolved[inst.copyOf ?? id]?.error;
    return (
      <Suspense fallback={<LoadingPlaceholder label="Loading…" inset />}>
        <PanelView
          type={registryId(w.type)}
          title={labels[id] ?? "Panel"}
          options={panelOptions(w, scope, items)}
          fieldConfig={c.fieldConfig as never}
          transformations={c.transformations as never}
          frames={runsQueries(w.type) ? d?.frames : []}
          timeRange={d ? { from: d.from, to: d.to } : abs}
          timeZone={timezone}
          loading={runsQueries(w.type) && (obs.loading || !d)}
          error={
            err ||
            d?.error ||
            (runsQueries(w.type) && !d ? obs.error : "") ||
            undefined
          }
          status={d?.status}
          updatedAt={
            effectiveRefresh && runsQueries(w.type) ? d?.at : undefined
          }
          stale={runsQueries(w.type) ? d?.stale : undefined}
          keepColours={shown?.keepColours}
          links={(c.links ?? []).map((l) => ({
            ...l,
            url: interpolate(l.url, scope, { format: "percentencode" }),
          }))}
          annotations={annotationsForPanel(
            annotations.annotations,
            annoQueries,
            inst.copyOf ?? id,
          )}
          vars={varMap}
          height={height}
          onChangeTimeRange={(r) =>
            setRange({
              from: String(Math.round(r.from)),
              to: String(Math.round(r.to)),
            })
          }
          onOpenTrace={(t) =>
            (location.hash = `#observe/traces/${encodeURIComponent(t)}`)
          }
        />
      </Suspense>
    );
  }

  function frame(id: string, grip: ReactNode) {
    const inst = view.instances[id];
    const w = inst?.widget;
    if (!w) return null;
    const title = labels[id];
    const actions = menu(id);
    if (w.type === "obs.row") {
      const rc = (w.config ?? {}) as RowConfig;
      const base = inst.copyOf ?? id;
      const isCollapsed =
        collapsed[id] ??
        (session
          ? false
          : !!(
              (shown?.widgets.find((x) => x.id === base)?.config ??
                {}) as RowConfig
            ).collapsed);
      const count = (rc.panels ?? []).length;
      return (
        <section className="dg-row" aria-label={`Row ${title}`}>
          {grip}
          <h2>
            <button
              type="button"
              aria-expanded={!isCollapsed}
              onClick={() =>
                setCollapsed((c) => ({ ...c, [id]: !isCollapsed }))
              }
              disabled={!!session}
            >
              {isCollapsed ? (
                <ChevronRight size={17} aria-hidden="true" />
              ) : (
                <ChevronDown size={17} aria-hidden="true" />
              )}
              {title}
              <small>
                {count} {count === 1 ? "panel" : "panels"}
                {isCollapsed ? ", collapsed" : ""}
              </small>
            </button>
          </h2>
          {actions.length > 0 && (
            <RowMenu label={`Row ${title}`} actions={actions} />
          )}
        </section>
      );
    }
    if (w.type.startsWith("obs.")) {
      const c = configOf(w) as PanelConfig;
      const base = inst.copyOf ?? id;
      return (
        <section
          className={
            "dg-widget framed obs" + (c.transparent ? " transparent" : "")
          }
          style={panelStyle(
            c.style as Parameters<typeof panelStyle>[0] | undefined,
          )}
          aria-label={title}
          tabIndex={0}
          onKeyDown={(e) => panelKey(e, id, base)}
          aria-keyshortcuts="v e i"
        >
          <header>
            {grip}
            <h2>{title}</h2>
            {c.timeFrom && !c.hideTimeOverride && (
              <small className="dg-override">
                Last {c.timeFrom}
                {c.timeShift ? `, ${c.timeShift} earlier` : ""}
              </small>
            )}
            {!c.timeFrom && c.timeShift && !c.hideTimeOverride && (
              <small className="dg-override">{c.timeShift} earlier</small>
            )}
            {c.description && (
              <details className="dg-info">
                <summary aria-label={`About ${title}`}>
                  <Info size={15} aria-hidden="true" />
                </summary>
                <p>
                  {interpolate(
                    c.description,
                    scopeOf(vars, { repeat: inst.repeat }),
                    { format: "text" },
                  )}
                </p>
              </details>
            )}
            {Array.isArray(c.actions) && board && (
              <PanelActions
                actions={c.actions as PanelAction[]}
                dashboardId={board.id}
                panelId={base}
                panelTitle={title}
                fill={(s) =>
                  interpolate(s, scopeOf(vars, { repeat: inst.repeat }), {
                    format: "text",
                  })
                }
              />
            )}
            {actions.length > 0 && <RowMenu label={title} actions={actions} />}
          </header>
          <div className="dg-body obs-body">
            <Boundary label={title} compact>
              {obsBody(id, inst)}
            </Boundary>
          </div>
        </section>
      );
    }
    const view_ = views[w.type];
    const body = (
      <Boundary label={title} compact>
        {!widgetServed(currentEdition(), w.type) ? (
          <p className="dg-note">
            This widget is not included in {currentEdition().product}.
          </p>
        ) : widgetHidden(sectionView(), w.type) ? (
          <p className="dg-note">Hidden in your sections.</p>
        ) : view_ ? (
          createElement(view_.view, context(w))
        ) : (
          <p className="dg-note">
            This widget needs a newer {currentEdition().product}.
          </p>
        )}
      </Boundary>
    );
    const framed = view_?.framed !== false || !!session;
    return (
      <section
        className={"dg-widget" + (framed ? " framed" : " bare")}
        aria-label={title}
      >
        {framed && (
          <header>
            {grip}
            <h2>{title}</h2>
            {actions.length > 0 && <RowMenu label={title} actions={actions} />}
          </header>
        )}
        <div className="dg-body">{body}</div>
      </section>
    );
  }

  if (!list)
    return <LoadingPlaceholder label="Loading your dashboards…" inset />;
  if (list.length === 0)
    return (
      <div className="workspace-page">
        <ResourceHeader title="Dashboard" />
        <Starter
          onCreated={(d) => {
            void reloadList();
            location.hash = dashboardHash(d.slug);
          }}
        />
      </div>
    );

  const configWidget =
    configuring && shown?.widgets.find((w) => w.id === configuring.id);
  const bpLabel = breakpoints.find((b) => b.id === bp)!.label;
  const editing = editPanel && shown?.widgets.find((w) => w.id === editPanel);
  const params = hashParams();
  const panelsForShare = view.layout
    .filter(
      (it) =>
        !it.hidden &&
        view.instances[it.i] &&
        runsQueries(view.instances[it.i].widget.type),
    )
    .map((it) => ({ id: it.i, title: labels[it.i] ?? it.i }));
  const framesForShare = Object.fromEntries(
    Object.entries(obs.data).map(([k, v]) => [k, v.frames]),
  );

  if (editing && shown) {
    const r = resolve(editing, library);
    return (
      <div className="workspace-page dg-page">
        <Suspense
          fallback={
            <LoadingPlaceholder
              label="Loading the panel editor…"
              kind="detail"
              inset
            />
          }
        >
          <OpenView name="Dashboard/Panel Editor" />
          <PanelEditor
            widget={r.widget}
            library={r.library}
            dashboard={{
              uid: shown.uid ?? shown.id,
              name: shown.name,
              timezone,
              keepColours: shown.keepColours,
            }}
            range={abs}
            rangeRaw={range}
            vars={vars}
            varsPayload={varsPayload}
            adhoc={adhoc}
            user={user.username}
            canEdit={!!board?.canEdit}
            onApply={(w) => applyPanel(w)}
            onDiscard={() => setEditPanel(null)}
            onSave={savePanel}
          />
        </Suspense>
      </div>
    );
  }

  if (settings && board) {
    return (
      <div className="workspace-page dg-page">
        <DashboardSettings
          board={session?.draft ?? board}
          range={abs}
          onClose={() => setSettings(false)}
          onSave={async (d) => {
            try {
              await save(d);
            } catch (e) {
              return message(e);
            }
          }}
          onRestored={(d) => {
            setBoard(d);
            setSession(null);
            setSettings(false);
          }}
        />
      </div>
    );
  }

  const viewing = viewPanel && view.instances[viewPanel] ? viewPanel : null;
  const links = shown?.links ?? [];
  return (
    <div
      className={
        "workspace-page dg-page" + (chrome.kiosk ? " dg-page-kiosk" : "")
      }
    >
      <PlaylistBar />
      {chrome.kiosk && (
        <button
          type="button"
          className="dg-kiosk-exit"
          onClick={() => {
            setHashParams(withoutKiosk(hashParams()));
            setChrome(chromeOf(hashParams()));
          }}
        >
          Exit Kiosk Mode (Escape)
        </button>
      )}
      {!chrome.kiosk && (
        <nav className="dg-strip" aria-label="Your dashboards">
          {list.map((d) => (
            <a
              key={d.id}
              href={dashboardHash(d.slug)}
              aria-current={d.id === board?.id ? "page" : undefined}
            >
              {d.name}
            </a>
          ))}
          <a className="dg-manage" href="#Manage dashboards">
            Manage
          </a>
        </nav>
      )}
      {shown && !chrome.kiosk && (
        <ResourceHeader
          title={shown.name}
          kind={session ? "Editing" : undefined}
          meta={
            <>
              {shown.description && <>{shown.description} · </>}
              {opensFirst && <>Opens after you sign in · </>}
              {data ? <Ago at={data.at} prefix="updated " /> : "Loading data"}
              {custom && <> · Own layout for {bpLabel.toLowerCase()}</>}
              {(shown.tags ?? []).length > 0 && (
                <> · Tags: {shown.tags!.join(", ")}</>
              )}
            </>
          }
          actions={
            session ? (
              <>
                <button type="button" onClick={() => setPicking(true)}>
                  <Plus size={17} aria-hidden="true" /> Add
                </button>
                <button
                  type="button"
                  aria-label="Undo"
                  disabled={!session.undo.length}
                  onClick={() =>
                    setSession(
                      (s) =>
                        s && {
                          draft: s.undo.at(-1)!,
                          undo: s.undo.slice(0, -1),
                          redo: [s.draft, ...s.redo],
                        },
                    )
                  }
                >
                  <Undo2 size={17} aria-hidden="true" />
                </button>
                <button
                  type="button"
                  aria-label="Redo"
                  disabled={!session.redo.length}
                  onClick={() =>
                    setSession(
                      (s) =>
                        s && {
                          draft: s.redo[0],
                          undo: [...s.undo, s.draft],
                          redo: s.redo.slice(1),
                        },
                    )
                  }
                >
                  <Redo2 size={17} aria-hidden="true" />
                </button>
                {custom && (
                  <button
                    type="button"
                    onClick={() =>
                      edit((d) => {
                        const layouts = { ...d.layouts };
                        delete layouts[bp];
                        return { ...d, layouts };
                      })
                    }
                  >
                    Use Automatic Layout Here
                  </button>
                )}
                <button type="button" onClick={() => setSettings(true)}>
                  <SettingsIcon size={17} aria-hidden="true" /> Settings
                </button>
                <button type="button" onClick={() => setSession(null)}>
                  Cancel
                </button>
                <button
                  type="button"
                  className="primary"
                  disabled={saving}
                  onClick={() =>
                    void save(session.draft).catch(() => undefined)
                  }
                >
                  {saving ? "Saving…" : "Done"}
                </button>
              </>
            ) : (
              <>
                {board?.canEdit && (
                  <button
                    type="button"
                    onClick={() =>
                      setSession({ draft: board, undo: [], redo: [] })
                    }
                  >
                    <Pencil size={17} aria-hidden="true" /> Edit
                  </button>
                )}
                <button type="button" onClick={() => setSharing({})}>
                  <Share2 size={17} aria-hidden="true" /> Share
                </button>
                <button type="button" onClick={() => setSettings(true)}>
                  <SettingsIcon size={17} aria-hidden="true" /> Settings
                </button>
                {board &&
                  !board.canEdit &&
                  prefs?.home?.dashboardId === board.id && (
                    <CustomizeButton user={user} />
                  )}
                {!hasObs && (
                  <button type="button" onClick={reload}>
                    <RefreshCw size={17} aria-hidden="true" /> Refresh
                  </button>
                )}
                {homeActions.length > 0 && (
                  <RowMenu
                    label={shown.name}
                    text="More"
                    actions={homeActions}
                  />
                )}
              </>
            )
          }
        />
      )}
      {shown && hasObs && !chrome.kiosk && (
        <div
          className="dg-toolbar"
          role="toolbar"
          aria-label="Time, refresh and variables"
        >
          <div className="dg-toolbar-row">
            {!chrome.hideVariables && (
              <VariablesBar
                vars={vars}
                loading={variables.loading}
                errors={variables.errors}
                sources={sources}
                onChange={variables.set}
                onFilters={variables.setFilters}
              />
            )}
            <div className="dg-toolbar-time">
              {!shown.time?.hidePicker && !chrome.hideTimePicker && (
                <QuickRanges
                  ranges={shown.time?.quickRanges}
                  value={range}
                  onChange={setRange}
                />
              )}
              {!shown.time?.hidePicker && !chrome.hideTimePicker && (
                <TimePicker
                  value={range}
                  timezone={timezone}
                  onChange={setRange}
                  onTimezone={(tz) =>
                    setTimezone(tz === "browser" ? undefined : tz)
                  }
                  weekStart={shown.time?.weekStart}
                  fiscalYearStartMonth={shown.time?.fiscalYearStartMonth}
                />
              )}
              {!chrome.hideRefresh && (
                <RefreshPicker
                  value={refresh}
                  choices={shown.time?.refreshIntervals?.filter(
                    (c) => durationMs(c) >= MIN_REFRESH_SECONDS * 1000,
                  )}
                  minSeconds={liveSettings.minRefreshSeconds}
                  onChange={(v) => {
                    setRefresh(v);
                    setPaused(false);
                  }}
                  busy={obs.loading}
                  paused={paused}
                  onPause={setPaused}
                  streaming={obs.streaming}
                  onRefresh={() => {
                    setTick((t) => t + 1);
                    setManual((n) => n + 1);
                    reload();
                  }}
                />
              )}
              <LiveAnnouncer
                refresh={effectiveRefresh}
                paused={paused}
                streaming={obs.streaming}
                stale={Object.values(obs.data).some((d) => !!d.stale)}
              />
            </div>
          </div>
          {variables.cycles.length > 0 && (
            <p className="inline-error" role="alert">
              Some variables use each other in a loop:{" "}
              {variables.cycles.join("; ")}
            </p>
          )}
          <AnnotationToggles
            queries={annoQueries}
            enabled={annoOn}
            onToggle={(n, on) => setAnnoOn((a) => ({ ...a, [n]: on }))}
            errors={annotations.errors}
          />
          {links.length > 0 && !chrome.hideLinks && (
            <DashboardLinks
              links={links}
              params={params}
              list={list}
              current={board?.id}
            />
          )}
        </div>
      )}
      {session && (
        <p className="dg-note" role="note">
          Editing the layout for {bpLabel.toLowerCase()} ({cols}{" "}
          {cols === 1 ? "column" : "columns"}). Drag a widget by its grip, or
          focus the grip, press Space and use the arrow keys.
        </p>
      )}
      {error && (
        <p className="inline-error" role="alert">
          {error}
          {conflict && (
            <button type="button" onClick={() => setNonce((n) => n + 1)}>
              Reload
            </button>
          )}
        </p>
      )}
      {dataError && (
        <p className="dg-note">
          <Status tone="unknown">
            Some data could not be read: {dataError}
          </Status>
        </p>
      )}
      {obs.error && hasObs && (
        <p className="dg-note">
          <Status tone="unknown">
            The panels' data could not be read: {obs.error}
          </Status>
        </p>
      )}
      <div ref={wrap} className="dg-wrap">
        {viewing ? (
          <div className="dg-view-panel">
            <button type="button" onClick={() => setViewPanel(null)}>
              <ArrowLeft size={16} aria-hidden="true" /> Back to the Dashboard
            </button>
            <div className="dg-view-body">{frame(viewing, null)}</div>
          </div>
        ) : shown && shown.widgets.length === 0 && !session ? (
          <Empty
            title="This Dashboard Is Empty"
            action={
              board?.canEdit && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => {
                    setSession({ draft: board, undo: [], redo: [] });
                    setPicking(true);
                  }}
                >
                  Add a Widget or Panel
                </button>
              )
            }
          >
            No widgets or panels yet.
          </Empty>
        ) : (
          shown && (
            <Grid
              layout={view.layout}
              cols={cols}
              editing={!!session}
              limits={limits}
              gravity={shown.compact}
              labels={labels}
              onChange={setLayout}
              renderItem={frame}
            />
          )
        )}
      </div>
      {arranging && session && layout.some((it) => it.i === arranging) && (
        <Modal
          title={`Move or Resize ${labels[arranging]}`}
          onClose={() => setArranging(null)}
        >
          <p className="dg-note" aria-live="polite">
            {labels[arranging]}:{" "}
            {describe(
              layout.find((it) => it.i === arranging)!,
              cols,
            )}
          </p>
          <div className="dg-arrange">
            {menu(arranging, true).map((a) => (
              <button
                key={a.label}
                type="button"
                disabled={a.disabled}
                onClick={a.onSelect}
              >
                {a.label}
              </button>
            ))}
          </div>
          <div className="form-actions">
            <button
              type="button"
              className="primary"
              onClick={() => setArranging(null)}
            >
              Close
            </button>
          </div>
        </Modal>
      )}
      {picking && catalog && (
        <Picker
          catalog={catalog}
          onAdd={add}
          onClose={() => setPicking(false)}
        />
      )}
      {configWidget && catalog && configWidget.type === "obs.row" && (
        <RowSettings
          widget={configWidget}
          variables={vars.filter((v) => v.type !== "adhoc").map((v) => v.name)}
          onClose={() => setConfiguring(null)}
          onSave={(w) => {
            edit((d) => ({
              ...d,
              widgets: d.widgets.map((x) => (x.id === w.id ? w : x)),
            }));
            setConfiguring(null);
          }}
        />
      )}
      {configWidget && catalog && configWidget.type !== "obs.row" && (
        <WidgetSettings
          widget={configWidget}
          catalog={catalog}
          onClose={() => setConfiguring(null)}
          onSave={(w) => {
            if (configuring.live && board) {
              void save({
                ...board,
                widgets: board.widgets.map((x) => (x.id === w.id ? w : x)),
              })
                .then(() => setConfiguring(null))
                .catch(() => undefined);
              return;
            }
            edit((d) => ({
              ...d,
              widgets: d.widgets.map((x) => (x.id === w.id ? w : x)),
            }));
            mergePreview(w);
            setConfiguring(null);
          }}
        />
      )}
      {inspecting && view.instances[inspecting] && (
        <Suspense fallback={null}>
          <Inspector
            title={labels[inspecting] ?? "Panel"}
            data={{
              frames: obs.data[inspecting]?.frames ?? [],
              error: obs.data[inspecting]?.error,
              status: obs.data[inspecting]?.status,
              request: {
                from: String(abs.from),
                to: String(abs.to),
                panels: panelQueries.filter((p) => p.id === inspecting),
                vars: varsPayload,
                adhoc,
                dashboard: board?.uid,
              },
              at: obs.at,
            }}
            panelJSON={{
              type: view.instances[inspecting].widget.type,
              title: view.instances[inspecting].widget.title,
              ...(view.instances[inspecting].widget.config ?? {}),
            }}
            onClose={() => setInspecting(null)}
          />
        </Suspense>
      )}
      {resetting && board && (
        <ResetHome
          name={board.name}
          from={prefs?.home?.name ?? ""}
          onClose={() => setResetting(false)}
          onReset={() => resetDashboard(board.id).then(setBoard)}
        />
      )}
      {sharing && board && (
        <Share
          board={board}
          link={location.href}
          panelId={sharing.panelId}
          frames={framesForShare}
          panels={panelsForShare}
          onClose={() => setSharing(null)}
        />
      )}
    </div>
  );
}

// DashboardLinks shows the dashboard's links: addresses, and dashboards
// with given tags (as a list or a menu).
function DashboardLinks({
  links,
  params,
  list,
  current,
}: {
  links: DashboardLink[];
  params: URLSearchParams;
  list: DashboardSummary[];
  current?: string;
}) {
  return (
    <nav className="dg-links" aria-label="Dashboard links">
      {links.map((l, i) => {
        if ((l.type ?? "link") === "link") {
          const href = dashboardLinkHref(l, params, l.url ?? "");
          const safe =
            /^(https?:|#|\/)/i.test(href) || !/^[a-z][a-z0-9+.-]*:/i.test(href);
          return safe ? (
            <a
              key={i}
              href={href}
              title={l.tooltip}
              target={l.targetBlank ? "_blank" : undefined}
              rel={l.targetBlank ? "noopener noreferrer" : undefined}
            >
              {l.title}
              {l.targetBlank && (
                <>
                  <ExternalLink size={13} aria-hidden="true" />
                  <span className="sr-only"> (opens in a new tab)</span>
                </>
              )}
            </a>
          ) : null;
        }
        const tagged = list.filter(
          (d) =>
            d.id !== current &&
            (l.tags ?? []).every((t) => (d.tags ?? []).includes(t)),
        );
        const items = tagged.map((d) => (
          <a
            key={d.id}
            href={dashboardLinkHref(l, params, dashboardHash(d.slug))}
          >
            {d.name}
          </a>
        ));
        return l.asDropdown ? (
          <details key={i} className="dg-links-menu">
            <summary>{l.title || "Dashboards"}</summary>
            <div>
              {items.length ? (
                items
              ) : (
                <span className="dg-note">No dashboards with these tags</span>
              )}
            </div>
          </details>
        ) : (
          <span key={i} className="dg-links-group">
            {items}
          </span>
        );
      })}
    </nav>
  );
}

// RowSettings edits a row's title and repeat.
function RowSettings({
  widget,
  variables,
  onClose,
  onSave,
}: {
  widget: Widget;
  variables: string[];
  onClose: () => void;
  onSave: (w: Widget) => void;
}) {
  const rc = (widget.config ?? {}) as RowConfig;
  const [title, setTitle] = useState(rc.title ?? "");
  const [repeat, setRepeat] = useState(rc.repeat ?? "");
  const [isCollapsed, setCollapsed] = useState(!!rc.collapsed);
  return (
    <Modal title="Row Settings" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const config: RowConfig = {
            ...rc,
            title: title.trim() || "Row",
            collapsed: isCollapsed || undefined,
            repeat: repeat || undefined,
          };
          onSave({ ...widget, config: config as Record<string, unknown> });
        }}
      >
        <Field label="Title" hint="Variables like $server are filled in">
          <input
            value={title}
            maxLength={200}
            autoFocus
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <Field
          label="Repeat for each value of"
          hint="The row and its panels are copied for each value, up to 48"
          keepHint
        >
          <select value={repeat} onChange={(e) => setRepeat(e.target.value)}>
            <option value="">Do not repeat</option>
            {variables.map((v) => (
              <option key={v} value={v}>
                ${v}
              </option>
            ))}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={isCollapsed}
            onChange={(e) => setCollapsed(e.target.checked)}
          />{" "}
          Collapsed when the dashboard opens
        </label>
        <HelpTip doc="dashboard" className="dg-note">
          Put panels in this row from each panel's menu while editing.
        </HelpTip>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Apply
          </button>
        </div>
      </form>
    </Modal>
  );
}
