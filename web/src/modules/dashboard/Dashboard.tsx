import {
  createElement,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { Pencil, Plus, Redo2, RefreshCw, Search, Undo2 } from "lucide-react";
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
  limitsOf,
  loadCatalog,
  loadDashboard,
  loadDashboards,
  loadPreferences,
  loadTemplates,
  newID,
  preview,
  saveDashboard,
  useData,
  type Catalog,
  type Dashboard as Board,
  type DashboardSummary,
  type Data,
  type Template,
  type Widget,
} from "./model";
import { views, type Context } from "./widgets";
import WidgetSettings from "./Settings";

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
      <Empty title="Build your first dashboard">
        Start from a template and change anything: what each box shows, its size
        and where it sits.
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
    <Modal title="Add a widget" onClose={onClose} wide>
      <div className="dg-picker">
        <Field label="Search widgets">
          <input
            type="search"
            value={q}
            autoFocus
            onChange={(e) => setQ(e.target.value)}
          />
        </Field>
        {catalog.categories.map((cat) => {
          const items = catalog.widgets.filter(
            (s) => s.category === cat && match(s),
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

export default function Dashboard({
  user,
  refreshSeconds,
}: {
  user: User;
  refreshSeconds: number;
}) {
  const [list, setList] = useState<DashboardSummary[] | null>(null),
    [board, setBoard] = useState<Board | null>(null),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [ref, setRef] = useState(dashboardFromLocation),
    [session, setSession] = useState<Session | null>(null),
    [picking, setPicking] = useState(false),
    [configuring, setConfiguring] = useState<{
      id: string;
      live: boolean;
    } | null>(null),
    [error, setError] = useState(""),
    [saving, setSaving] = useState(false),
    [conflict, setConflict] = useState(false),
    [nonce, setNonce] = useState(0),
    [arranging, setArranging] = useState<string | null>(null);
  const [wrap, width] = useWidth();
  const bp: Breakpoint = breakpointFor(width);
  const cols = columns(bp);

  useEffect(() => {
    const follow = () => setRef(dashboardFromLocation());
    window.addEventListener("hashchange", follow);
    window.addEventListener("popstate", follow);
    return () => {
      window.removeEventListener("hashchange", follow);
      window.removeEventListener("popstate", follow);
    };
  }, []);
  useEffect(() => {
    loadCatalog()
      .then(setCatalog)
      .catch((e) => setError(message(e)));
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
          setSession(null);
          setError("");
        }
      } catch (e) {
        if (alive) setError(message(e));
      }
    })();
    return () => {
      alive = false;
    };
  }, [ref, list, nonce]);

  const shown = session?.draft ?? board;
  const {
    data,
    error: dataError,
    setData,
    reload,
  } = useData(board?.id, board?.version ?? 0, refreshSeconds);
  const limits = useMemo(
    () => limitsOf(shown?.widgets ?? [], catalog),
    [shown?.widgets, catalog],
  );
  const ids = useMemo(
    () => (shown?.widgets ?? []).map((w) => w.id),
    [shown?.widgets],
  );
  const { layout, custom } = useMemo(
    () =>
      shown
        ? layoutFor(shown.layouts, bp, ids, limits)
        : { layout: [] as Layout, custom: false },
    [shown, bp, ids, limits],
  );
  const labels = useMemo(() => {
    const out: Record<string, string> = {};
    for (const w of shown?.widgets ?? [])
      out[w.id] =
        w.title ||
        catalog?.widgets.find((s) => s.type === w.type)?.name ||
        w.type;
    return out;
  }, [shown?.widgets, catalog]);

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
    edit((d) => ({ ...d, layouts: { ...d.layouts, [bp]: l } }));

  // mergePreview reads data for a widget that is not saved yet.
  function mergePreview(w: Widget) {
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

  function add(type: string) {
    const spec = catalog?.widgets.find((s) => s.type === type);
    if (!spec) return;
    const w: Widget = { id: newID(type, ids), type };
    edit((d) => {
      const lims = {
        ...limitsOf(d.widgets, catalog),
        [w.id]: { minW: spec.minW, minH: spec.minH },
      };
      const lg = layoutFor(
        d.layouts,
        "lg",
        d.widgets.map((x) => x.id),
        lims,
      ).layout;
      const layouts = {
        ...d.layouts,
        lg: place(lg, { i: w.id, w: spec.w, h: spec.h }, 12, lims),
      };
      if (bp !== "lg" && d.layouts[bp]?.length)
        layouts[bp] = place(
          layout,
          { i: w.id, w: Math.min(spec.w, cols), h: spec.h },
          cols,
          lims,
        );
      return { ...d, widgets: [...d.widgets, w], layouts };
    });
    setPicking(false);
    mergePreview(w);
    setConfiguring({ id: w.id, live: false });
  }

  function remove(id: string) {
    edit((d) => ({
      ...d,
      widgets: d.widgets.filter((w) => w.id !== id),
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

  async function save(next: Board) {
    setSaving(true);
    try {
      const saved = await saveDashboard(next);
      setBoard(saved);
      setSession(null);
      setError("");
      setConflict(false);
      if (saved.slug !== board?.slug)
        history.replaceState(null, "", dashboardHash(saved.slug));
      void reloadList();
      return saved;
    } catch (e) {
      const text = message(e);
      setError(text);
      setConflict(/changed in another window/.test(text));
      throw e;
    } finally {
      setSaving(false);
    }
  }

  function menu(id: string, only = false): RowAction[] {
    const it = layout.find((x) => x.i === id);
    const w = shown?.widgets.find((x) => x.id === id);
    if (!it || !w) return [];
    if (!session)
      return board?.canEdit
        ? [
            {
              label: "Settings",
              onSelect: () => setConfiguring({ id, live: true }),
            },
          ]
        : [];
    const moveBy = (dx: number, dy: number) =>
      setLayout(
        moveTo(layout, id, it.x + dx, it.y + dy, cols, limits, shown!.compact),
      );
    const sizeBy = (dw: number, dh: number) =>
      setLayout(
        resizeTo(
          layout,
          id,
          it.w + dw,
          it.h + dh,
          cols,
          limits,
          shown!.compact,
        ),
      );
    const arrange: RowAction[] = [
      ...Object.entries(sizes).map(([name, [sw, sh]]) => ({
        label: `Size ${name}`,
        onSelect: () =>
          setLayout(
            resizeTo(
              layout,
              id,
              Math.min(sw, cols),
              sh,
              cols,
              limits,
              shown!.compact,
            ),
          ),
      })),
      {
        label: "Move left",
        onSelect: () => moveBy(-1, 0),
        disabled: it.x === 0,
      },
      {
        label: "Move right",
        onSelect: () => moveBy(1, 0),
        disabled: it.x + it.w >= cols,
      },
      { label: "Move up", onSelect: () => moveBy(0, -1), disabled: it.y === 0 },
      { label: "Move down", onSelect: () => moveBy(0, 1) },
      {
        label: "Wider",
        onSelect: () => sizeBy(1, 0),
        disabled: it.x + it.w >= cols,
      },
      {
        label: "Narrower",
        onSelect: () => sizeBy(-1, 0),
        disabled: it.w <= (limits[id]?.minW ?? 1),
      },
      { label: "Taller", onSelect: () => sizeBy(0, 1) },
      {
        label: "Shorter",
        onSelect: () => sizeBy(0, -1),
        disabled: it.h <= (limits[id]?.minH ?? 1),
      },
    ];
    if (only) return arrange;
    return [
      {
        label: "Settings",
        onSelect: () => setConfiguring({ id, live: false }),
      },
      { label: "Move or resize…", onSelect: () => setArranging(id) },
      {
        label: it.locked ? "Unlock position" : "Lock position",
        onSelect: () =>
          setLayout(
            layout.map((x) => (x.i === id ? { ...x, locked: !x.locked } : x)),
          ),
      },
      { label: "Duplicate", onSelect: () => duplicate(id) },
      { label: "Remove", onSelect: () => remove(id), danger: true },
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

  function frame(id: string, grip: ReactNode) {
    const w = shown?.widgets.find((x) => x.id === id);
    if (!w) return null;
    const view = views[w.type];
    const title = labels[id];
    const actions = menu(id);
    const body = (
      <Boundary label={title} compact>
        {view ? (
          createElement(view.view, context(w))
        ) : (
          <p className="dg-note">This widget needs a newer WeManageIt.</p>
        )}
      </Boundary>
    );
    const framed = view?.framed !== false || !!session;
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

  if (!list) return <p className="dg-note">Loading your dashboards…</p>;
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
  return (
    <div className="workspace-page dg-page">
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
      {shown && (
        <ResourceHeader
          title={shown.name}
          kind={session ? "Editing" : undefined}
          meta={
            <>
              {shown.description && <>{shown.description} · </>}
              {data ? <Ago at={data.at} prefix="updated " /> : "Loading data"}
              {custom && <> · Own layout for {bpLabel.toLowerCase()}</>}
            </>
          }
          actions={
            session ? (
              <>
                <button type="button" onClick={() => setPicking(true)}>
                  <Plus size={17} aria-hidden="true" /> Add widget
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
                    Use automatic layout here
                  </button>
                )}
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
                <button type="button" onClick={reload}>
                  <RefreshCw size={17} aria-hidden="true" /> Refresh
                </button>
              </>
            )
          }
        />
      )}
      {session && (
        <p className="dg-note" role="note">
          Editing the layout for {bpLabel.toLowerCase()} ({cols}{" "}
          {cols === 1 ? "column" : "columns"}). Drag a widget by its grip, or
          focus the grip and press Space, then use the arrow keys.
        </p>
      )}
      {error && (
        <p className="inline-error" role="alert">
          {error}
          {conflict && (
            <button
              type="button"
              className="text-button"
              onClick={() => setNonce((n) => n + 1)}
            >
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
      <div ref={wrap} className="dg-wrap">
        {shown && shown.widgets.length === 0 && !session ? (
          <Empty
            title="This dashboard is empty"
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
                  Add a widget
                </button>
              )
            }
          >
            Add widgets for the servers, alerts, monitors, notes and links you
            want to see together.
          </Empty>
        ) : (
          shown && (
            <Grid
              layout={layout}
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
          title={`Move or resize ${labels[arranging]}`}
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
      )}{" "}
      {picking && catalog && (
        <Picker
          catalog={catalog}
          onAdd={add}
          onClose={() => setPicking(false)}
        />
      )}
      {configWidget && catalog && (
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
    </div>
  );
}
