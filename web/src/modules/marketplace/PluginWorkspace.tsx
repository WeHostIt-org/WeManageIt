// An installed plugin's page under Integrations. Core draws everything from
// the plugin's manifest: the setup panel, tabs, tables, facts, forms and the
// blocks view handlers return. The data comes from the plugin's sandboxed
// handlers. A plugin with several connections has a connection picker, and
// its sections show the chosen one. API 4 adds charts, a detail dialog for
// one row of a table, files to download and the Events tab.
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type FormEvent,
} from "react";
import {
  Copy,
  Download,
  Plug,
  Plus,
  RefreshCw,
  Search,
  Settings2,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { PluginChart } from "./Chart";
import { EventsPanel } from "./Events";
import {
  Ago,
  Facts,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  type Tone,
} from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import { ViewBlocks } from "./Blocks";
import {
  FieldInputs,
  OptionsContext,
  initial,
  missing,
  toArgs,
  type Options,
  type Values,
} from "./Fields";
import {
  ActionDialog,
  Failure,
  call,
  format,
  saveFile,
  text,
  type Row,
} from "./parts";
import {
  reaches,
  tierLabel,
  type Action,
  type Detail,
  type Installed,
  type NamedConnection,
  type View,
} from "./types";
import "./marketplace.css";

// ConnectionContext is the connection handlers run for, on a plugin with
// several; "" otherwise.
const ConnectionContext = createContext("");

// BoundContext holds a detail's row values (API 4): every handler call in
// the detail gets them as input. RefreshContext lets an action or form in
// a detail refresh its other sections.
const BoundContext = createContext<Record<string, unknown>>({});
const RefreshContext = createContext({ at: 0, bump: () => {} });

// eventsTab is the tab Core adds for an API 4 plugin's events.
const eventsTab = "wmi-events";

const remembered = (plugin: string) => {
  try {
    return localStorage.getItem("wmi-plugin-connection:" + plugin) ?? "";
  } catch {
    return "";
  }
};
const remember = (plugin: string, id: string) => {
  try {
    localStorage.setItem("wmi-plugin-connection:" + plugin, id);
  } catch {
    /* only a convenience */
  }
};

export default function PluginWorkspace({
  id,
  tab,
  onTab,
  onMarketplace,
}: {
  id: string;
  tab: string;
  onTab: (tab: string) => void;
  onMarketplace: () => void;
}) {
  const [plugin, setPlugin] = useState<Installed | null>(null),
    [connections, setConnections] = useState<NamedConnection[] | null>(null),
    [selected, setSelected] = useState(""),
    [editing, setEditing] = useState<NamedConnection | null | undefined>(
      undefined,
    ),
    [error, setError] = useState(""),
    [setup, setSetup] = useState(false);
  async function load() {
    try {
      const p = await api<Installed>(`/plugins/${encodeURIComponent(id)}`);
      if (p.manifest.connection.multiple) {
        const list = await api<NamedConnection[]>(
          `/plugins/${encodeURIComponent(id)}/connections`,
        );
        setConnections(list);
        setSelected((current) => {
          const keep = current || remembered(id);
          return list.some((c) => c.id === keep) ? keep : (list[0]?.id ?? "");
        });
      }
      setPlugin(p);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setPlugin(null);
    setConnections(null);
    setSelected("");
    setSetup(false);
    setEditing(undefined);
    void load();
  }, [id]);
  if (error)
    return (
      <div className="plugin-page">
        <ResourceHeader
          crumbs={[{ label: "Integrations" }, { label: "Plugin" }]}
          title="Plugin"
        />
        <ErrorBox error={error} />
        <p>
          <button type="button" className="text-button" onClick={onMarketplace}>
            Open the Marketplace
          </button>
        </p>
      </div>
    );
  if (!plugin) return <p className="muted">Loading plugin…</p>;
  const m = plugin.manifest,
    tabs = [
      ...(m.page?.tabs ?? []),
      ...(m.api >= 4 && (m.sources?.length ?? 0) > 0
        ? [{ id: eventsTab, label: "Events", sections: [] }]
        : []),
    ],
    active = tabs.find((t) => t.id === tab) ?? tabs[0],
    multiple = !!m.connection.multiple,
    events = m.api >= 4 && (m.sources?.length ?? 0) > 0,
    current = connections?.find((c) => c.id === selected),
    state = multiple ? current : plugin,
    host = state?.configured ? reaches(m, state.values).join(", ") : "",
    connected = multiple
      ? !!current?.configured && current.testOk !== false
      : plugin.configured && !setup && plugin.testOk !== false;
  const choose = (c: string) => {
    setSelected(c);
    remember(plugin.id, c);
  };
  return (
    <div className="plugin-page">
      <ResourceHeader
        crumbs={[{ label: "Integrations" }, { label: m.page?.title ?? m.name }]}
        title={m.page?.title ?? m.name}
        kind="Plugin"
        meta={
          <>
            <span className="plugin-meta-facts">
              <span>{tierLabel(plugin.tier)}</span>
              <span>{m.publisher}</span>
              <span>v{plugin.version}</span>
              {host && <span>{host}</span>}
            </span>
            {state?.testOk === true ? (
              <Status tone="good">Connected</Status>
            ) : state?.testOk === false ? (
              <Status tone="bad">Connection failed</Status>
            ) : state?.configured ? (
              <Status tone="unknown">Not tested</Status>
            ) : (
              <Status tone="warn">Not connected</Status>
            )}
          </>
        }
        actions={
          multiple ? (
            <div className="plugin-connections">
              {connections && connections.length > 0 && (
                <select
                  aria-label="Connection"
                  value={selected}
                  onChange={(e) => choose(e.target.value)}
                >
                  {connections.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name}
                    </option>
                  ))}
                </select>
              )}
              {current && (
                <button type="button" onClick={() => setEditing(current)}>
                  <Settings2 size={16} aria-hidden="true" />
                  Connection
                </button>
              )}
              <button type="button" onClick={() => setEditing(null)}>
                <Plus size={16} aria-hidden="true" />
                Add connection
              </button>
            </div>
          ) : (
            plugin.configured && (
              <button type="button" onClick={() => setSetup(!setup)}>
                <Settings2 size={16} aria-hidden="true" />
                {setup ? "Close settings" : "Connection"}
              </button>
            )
          )
        }
      />
      {multiple && editing !== undefined && (
        <NamedSetup
          plugin={plugin}
          connection={editing}
          onClose={() => setEditing(undefined)}
          onSaved={async (saved) => {
            setEditing(undefined);
            if (saved) choose(saved);
            await load();
          }}
        />
      )}
      {multiple && connections && connections.length === 0 ? (
        <Panel title={`Connect ${m.name}`} className="plugin-setup">
          <p className="plugin-setup-intro">
            {m.name} keeps several connections. Add one to start; secrets are
            encrypted and never shown again.
          </p>
          <button
            type="button"
            className="primary"
            onClick={() => setEditing(null)}
          >
            <Plus size={16} aria-hidden="true" />
            Add connection
          </button>
        </Panel>
      ) : multiple && !connected && current ? (
        <Panel
          title={`${current.name} is not connected`}
          className="plugin-setup"
        >
          {current.testError && (
            <Status tone="bad">Last test: {current.testError}</Status>
          )}
          <p>
            <button
              type="button"
              className="primary"
              onClick={() => setEditing(current)}
            >
              <Settings2 size={16} aria-hidden="true" />
              Open its settings
            </button>
          </p>
        </Panel>
      ) : !multiple && (!connected || !active) ? (
        <Setup
          plugin={plugin}
          onSaved={async () => {
            await load();
            setSetup(false);
          }}
        />
      ) : !active ? null : (
        <ConnectionContext.Provider value={selected}>
          <Tabs
            label={m.name + " sections"}
            active={active.id}
            onChange={onTab}
            tabs={tabs.map((t) => ({ id: t.id, label: t.label }))}
          >
            <div className="plugin-sections" key={active.id}>
              {active.id === eventsTab && events ? (
                <EventsPanel plugin={plugin} connection={selected} />
              ) : (
                active.sections.map((v, i) => (
                  <Section key={i} plugin={plugin} view={v} />
                ))
              )}
            </div>
          </Tabs>
        </ConnectionContext.Provider>
      )}
    </div>
  );
}

// Setup is the connection panel, shown until the plugin is connected and
// again from Connection.
function Setup({
  plugin,
  onSaved,
}: {
  plugin: Installed;
  onSaved: () => Promise<void>;
}) {
  const m = plugin.manifest,
    fields = m.connection.fields ?? [];
  const [values, setValues] = useState<Values>(() =>
      initial(fields, plugin.values),
    ),
    [busy, setBusy] = useState(false),
    [error, setError] = useState<unknown>(null),
    [result, setResult] = useState<string>("");
  async function save(e: FormEvent) {
    e.preventDefault();
    const gap = missing(fields, values, plugin.saved);
    if (gap) return setError(new Error(`${gap.label} is required`));
    setBusy(true);
    setError(null);
    setResult("");
    try {
      await api(`/plugins/${encodeURIComponent(plugin.id)}/connection`, "PUT", {
        values,
        revision: plugin.revision,
      });
      const t = await api<{ ok: boolean; error?: string }>(
        `/plugins/${encodeURIComponent(plugin.id)}/connection/test`,
        "POST",
      );
      if (!t.ok) {
        setError(new Error(`Saved, but the test failed: ${t.error}`));
        await onSaved();
        return;
      }
      setResult("Connected.");
      await onSaved();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title={`Connect ${m.name}`} className="plugin-setup">
      <form onSubmit={save}>
        <p className="plugin-setup-intro">
          {m.name} reaches {reaches(m).join("; ") || "no network hosts"} with
          these settings. Secrets are encrypted and never shown again.
        </p>
        {plugin.testError && !error && (
          <Status tone="bad">Last test: {plugin.testError}</Status>
        )}
        <FieldInputs
          fields={fields}
          values={values}
          onChange={setValues}
          saved={plugin.saved}
        />
        {error !== null && <Failure error={error} />}
        {result && <Status tone="good">{result}</Status>}
        <div className="plugin-setup-actions">
          <button type="submit" className="primary" disabled={busy}>
            <Plug size={16} aria-hidden="true" />
            {busy ? "Testing…" : "Save and test"}
          </button>
          {plugin.testedAt && (
            <span className="muted">
              Last tested <Ago at={plugin.testedAt} />
            </span>
          )}
        </div>
      </form>
    </Panel>
  );
}

// NamedSetup adds or changes one of a plugin's named connections: its
// name and fields, saved and then tested.
function NamedSetup({
  plugin,
  connection,
  onClose,
  onSaved,
}: {
  plugin: Installed;
  connection: NamedConnection | null;
  onClose: () => void;
  onSaved: (id: string) => Promise<void>;
}) {
  const m = plugin.manifest,
    fields = m.connection.fields ?? [],
    base = `/plugins/${encodeURIComponent(plugin.id)}/connections`;
  const [name, setName] = useState(connection?.name ?? ""),
    [values, setValues] = useState<Values>(() =>
      initial(fields, connection?.values),
    ),
    [busy, setBusy] = useState(false),
    [error, setError] = useState<unknown>(null);
  async function save(e: FormEvent) {
    e.preventDefault();
    const gap = missing(fields, values, connection?.saved);
    if (!name.trim()) return setError(new Error("Name the connection"));
    if (gap) return setError(new Error(`${gap.label} is required`));
    setBusy(true);
    setError(null);
    try {
      const saved = await api<{ id: string }>(
        connection ? `${base}/${connection.id}` : base,
        connection ? "PUT" : "POST",
        { name, values, revision: connection?.revision ?? 0 },
      );
      const t = await api<{ ok: boolean; error?: string }>(
        `${base}/${saved.id}/test`,
        "POST",
      );
      if (!t.ok) {
        setError(new Error(`Saved, but the test failed: ${t.error}`));
        await onSaved(saved.id);
        return;
      }
      await onSaved(saved.id);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    if (!connection) return;
    if (
      !confirm(
        `Remove ${connection.name}? Nothing changes in the service it reaches.`,
      )
    )
      return;
    try {
      await api(`${base}/${connection.id}`, "DELETE");
      await onSaved("");
    } catch (err) {
      setError(err);
    }
  }
  return (
    <Modal
      title={
        connection
          ? `${connection.name}: connection`
          : `Add a ${m.name} connection`
      }
      onClose={onClose}
    >
      <form className="plugin-setup" onSubmit={save}>
        <p className="plugin-setup-intro">
          {m.name} reaches {reaches(m).join("; ") || "no network hosts"} with
          these settings. Secrets are encrypted and never shown again.
        </p>
        <div className="field">
          <label htmlFor="plugin-connection-name">Name</label>
          <input
            id="plugin-connection-name"
            value={name}
            required
            maxLength={80}
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        <FieldInputs
          fields={fields}
          values={values}
          onChange={setValues}
          saved={connection?.saved}
        />
        {error !== null && <Failure error={error} />}
        <div className="plugin-dialog-actions">
          {connection && (
            <button
              type="button"
              className="danger"
              onClick={() => void remove()}
            >
              <Trash2 size={16} aria-hidden="true" />
              Remove
            </button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            <Plug size={16} aria-hidden="true" />
            {busy ? "Testing…" : "Save and test"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function useSource(
  plugin: Installed,
  source: string | undefined,
  args: Record<string, unknown>,
  enabled = true,
) {
  const [data, setData] = useState<unknown>(undefined),
    [error, setError] = useState<unknown>(null),
    [loading, setLoading] = useState(false),
    [at, setAt] = useState<number>();
  const connection = useContext(ConnectionContext),
    bound = useContext(BoundContext),
    refresh = useContext(RefreshContext).at,
    input = { ...args, ...bound },
    key = JSON.stringify(input);
  async function load() {
    if (!source || !enabled) return;
    setLoading(true);
    setError(null);
    try {
      setData(await call(plugin.id, source, input, connection));
      setAt(Date.now());
    } catch (e) {
      setError(e);
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
  }, [plugin.id, source, key, enabled, connection, refresh]);
  return { data, error, loading, at, reload: load };
}

// useOptions loads optionsFrom choices on the plugin's page: the handler
// gets the detail's bound values and extra input, such as a row action's
// bound row values, for the chosen connection.
function useOptions(
  plugin: Installed,
  extra?: Record<string, unknown>,
): Options {
  const connection = useContext(ConnectionContext),
    bound = useContext(BoundContext),
    key = JSON.stringify(extra ?? {});
  return useCallback(
    (handler) =>
      call(plugin.id, handler, { ...bound, ...extra }, connection) as Promise<
        { value: string; label: string }[]
      >,
    [plugin.id, connection, bound, key],
  );
}

// actionInput is what an action's handler gets before its fields: the
// detail's bound values, the action's args and the row values it binds.
function actionInput(
  bound: Record<string, unknown>,
  action: Action,
  row: Row | undefined,
) {
  const args: Record<string, unknown> = { ...bound, ...(action.args ?? {}) };
  for (const [field, key] of Object.entries(action.bind ?? {}))
    args[field] = row?.[key];
  return args;
}

// Section draws one section of a tab or of a row's detail, its fields
// loading their options with the section's input.
function Section({ plugin, view }: { plugin: Installed; view: View }) {
  return (
    <OptionsContext.Provider value={useOptions(plugin)}>
      <SectionBody plugin={plugin} view={view} />
    </OptionsContext.Provider>
  );
}

function SectionBody({ plugin, view: v }: { plugin: Installed; view: View }) {
  const connection = useContext(ConnectionContext),
    bound = useContext(BoundContext),
    refresh = useContext(RefreshContext);
  switch (v.type) {
    case "table":
      return <TableView plugin={plugin} view={v} />;
    case "facts":
      return <FactsView plugin={plugin} view={v} />;
    case "chart":
      return <ChartView plugin={plugin} view={v} />;
    case "view":
      return (
        <ViewBlocks
          title={v.title}
          load={() =>
            call(
              plugin.id,
              v.source!,
              { ...(v.args ?? {}), ...bound },
              connection,
            )
          }
          run={async (handler, args) => {
            const out = await call(
              plugin.id,
              handler,
              { ...bound, ...args },
              connection,
            );
            refresh.bump();
            return out;
          }}
          deps={[
            plugin.id,
            v.source,
            connection,
            JSON.stringify(bound),
            refresh.at,
          ]}
        />
      );
    default:
      return <FormView plugin={plugin} view={v} />;
  }
}

// ChartView draws a chart section (API 4) from its read handler's rows.
function ChartView({ plugin, view }: { plugin: Installed; view: View }) {
  const filters = view.filters ?? [];
  const [filterValues, setFilterValues] = useState<Values>(() =>
      initial(filters),
    ),
    [applied, setApplied] = useState<Values>(() => initial(filters));
  const ready = !missing(filters, applied);
  const s = useSource(
    plugin,
    view.source,
    { ...(view.args ?? {}), ...toArgs(filters, applied) },
    ready,
  );
  const title = view.title ?? "Chart";
  return (
    <Panel
      title={title}
      meta={
        s.at ? (
          <>
            Read <Ago at={s.at} />
          </>
        ) : undefined
      }
      action={
        <button
          type="button"
          className="icon-button"
          aria-label={`Refresh ${title}`}
          onClick={() => void s.reload()}
          disabled={s.loading || !ready}
        >
          <RefreshCw size={16} aria-hidden="true" />
        </button>
      }
    >
      {filters.length > 0 && (
        <form
          className="plugin-filter-form"
          onSubmit={(e) => {
            e.preventDefault();
            setApplied(filterValues);
          }}
        >
          <FieldInputs
            fields={filters}
            values={filterValues}
            onChange={setFilterValues}
            inline
          />
          <button type="submit">Show</button>
        </form>
      )}
      {!ready ? (
        <p className="muted">
          Fill in {missing(filters, applied)?.label} and choose Show.
        </p>
      ) : s.error ? (
        <Failure error={s.error} onRetry={() => void s.reload()} />
      ) : s.data === undefined ? (
        <p className="muted">Loading…</p>
      ) : (
        <PluginChart
          chart={view.chart ?? "line"}
          x={view.x ?? ""}
          series={view.series ?? []}
          unit={view.unit}
          rows={s.data}
          label={title}
        />
      )}
    </Panel>
  );
}

// DetailDialog opens one row of a table (API 4): the detail's sections,
// each given the row values its bind names.
function DetailDialog({
  plugin,
  detail,
  row,
  subject,
  onClose,
}: {
  plugin: Installed;
  detail: Detail;
  row: Row;
  subject: string;
  onClose: () => void;
}) {
  const outer = useContext(BoundContext),
    [at, setAt] = useState(0);
  const bound = useMemo(() => {
    const out: Record<string, unknown> = { ...outer };
    for (const [input, key] of Object.entries(detail.bind ?? {}))
      out[input] = row[key];
    return out;
  }, [outer, detail, row]);
  const refresh = useMemo(
    () => ({ at, bump: () => setAt((n) => n + 1) }),
    [at],
  );
  return (
    <Modal
      title={detail.title ? `${detail.title}: ${subject}` : subject}
      onClose={onClose}
      wide
    >
      <BoundContext.Provider value={bound}>
        <RefreshContext.Provider value={refresh}>
          <div className="plugin-sections plugin-detail">
            {(detail.sections ?? []).map((v, i) => (
              <Section key={i} plugin={plugin} view={v} />
            ))}
          </div>
        </RefreshContext.Provider>
      </BoundContext.Provider>
    </Modal>
  );
}

function FactsView({ plugin, view }: { plugin: Installed; view: View }) {
  const s = useSource(plugin, view.source, view.args ?? {});
  const row = (s.data ?? {}) as Row;
  return (
    <Panel
      title={view.title ?? "Details"}
      meta={
        s.at ? (
          <>
            Read <Ago at={s.at} />
          </>
        ) : undefined
      }
      action={
        <button
          type="button"
          className="icon-button"
          aria-label={`Refresh ${view.title ?? "details"}`}
          onClick={() => void s.reload()}
          disabled={s.loading}
        >
          <RefreshCw size={16} aria-hidden="true" />
        </button>
      }
    >
      {s.error ? (
        <Failure error={s.error} onRetry={() => void s.reload()} />
      ) : s.data === undefined ? (
        <p className="muted">Loading…</p>
      ) : (
        <Facts
          items={(view.items ?? []).map((c) => [
            c.label,
            format(c, row[c.key]),
          ])}
        />
      )}
    </Panel>
  );
}

function TableView({ plugin, view }: { plugin: Installed; view: View }) {
  const filters = view.filters ?? [];
  const [filterValues, setFilterValues] = useState<Values>(() =>
      initial(filters),
    ),
    [applied, setApplied] = useState<Values>(() => initial(filters)),
    [query, setQuery] = useState(""),
    [shown, setShown] = useState(200),
    [running, setRunning] = useState<{ action: Action; row?: Row } | null>(
      null,
    ),
    [notice, setNotice] = useState<{ tone: Tone; text: string } | null>(null),
    [opened, setOpened] = useState<Row | null>(null);
  const ready = !missing(filters, applied);
  const s = useSource(
    plugin,
    view.source,
    { ...(view.args ?? {}), ...toArgs(filters, applied) },
    ready,
  );
  const rows = useMemo(
    () => (Array.isArray(s.data) ? (s.data as Row[]) : []),
    [s.data],
  );
  const columns = view.columns ?? [];
  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    return q
      ? rows.filter((r) =>
          columns.some((c) => text(r[c.key]).toLowerCase().includes(q)),
        )
      : rows;
  }, [rows, query]);
  const rowActions = view.actions ?? [],
    connection = useContext(ConnectionContext),
    bound = useContext(BoundContext),
    refresh = useContext(RefreshContext),
    reads = plugin.manifest.handlers;
  // A row action's fields load their options with the row's values.
  const actionOptions = useOptions(
    plugin,
    running ? actionInput({}, running.action, running.row) : undefined,
  );
  async function run(action: Action, row: Row | undefined, values: Values) {
    const args = actionInput(bound, action, row);
    Object.assign(args, toArgs(action.fields, values));
    const result = (await call(
      plugin.id,
      action.handler,
      args,
      connection,
    )) as Row | null;
    const file = saveFile(result);
    setNotice({
      tone: "good",
      text: String(
        result?.message ??
          (file
            ? `Downloaded ${(result?.file as { name?: string })?.name ?? "the file"}`
            : `${action.label}: done`),
      ),
    });
    // A read action (a download) changes nothing to reload.
    if (reads[action.handler]?.mode !== "read") {
      void s.reload();
      refresh.bump();
    }
  }
  function start(action: Action, row?: Row) {
    setNotice(null);
    if (!action.fields?.length && !action.confirm) {
      run(action, row, {}).catch((e) =>
        setNotice({ tone: "bad", text: message(e) }),
      );
      return;
    }
    setRunning({ action, row });
  }
  const label = (r: Row) =>
    text(r[view.key ?? columns[0]?.key ?? ""]) || "this row";
  // A detail is named by what the row shows first, such as a name.
  const subject = (r: Row) => text(r[columns[0]?.key ?? ""]) || label(r);
  return (
    <Panel
      title={view.title ?? "Items"}
      flush
      meta={
        s.data !== undefined && !s.error
          ? `${visible.length === rows.length ? rows.length : `${visible.length} of ${rows.length}`} ${rows.length === 1 ? "item" : "items"}`
          : undefined
      }
      action={
        <div className="plugin-table-tools">
          {(view.toolbar ?? []).map((a) => (
            <button
              key={a.label}
              type="button"
              className={a.danger ? "danger" : ""}
              onClick={() => start(a)}
            >
              {a.label}
            </button>
          ))}
          <button
            type="button"
            className="icon-button"
            aria-label={`Refresh ${view.title ?? "items"}`}
            onClick={() => void s.reload()}
            disabled={s.loading || !ready}
          >
            <RefreshCw size={16} aria-hidden="true" />
          </button>
        </div>
      }
    >
      {(filters.length > 0 || view.search) && (
        <div className="plugin-table-filters">
          {filters.length > 0 && (
            <form
              className="plugin-filter-form"
              onSubmit={(e) => {
                e.preventDefault();
                setApplied(filterValues);
              }}
            >
              <FieldInputs
                fields={filters}
                values={filterValues}
                onChange={setFilterValues}
                inline
              />
              <button type="submit">Show</button>
            </form>
          )}
          {view.search && (
            <label className="plugin-search">
              <Search size={16} aria-hidden="true" />
              <span className="sr-only">Search {view.title ?? "items"}</span>
              <input
                type="search"
                value={query}
                placeholder="Search"
                onChange={(e) => setQuery(e.target.value)}
              />
            </label>
          )}
        </div>
      )}
      {notice && (
        <div className="plugin-notice" role="status">
          <Status tone={notice.tone}>{notice.text}</Status>
        </div>
      )}
      {!ready ? (
        <p className="plugin-empty">
          Fill in {missing(filters, applied)?.label} and choose Show.
        </p>
      ) : s.error ? (
        <div className="plugin-empty">
          <Failure error={s.error} onRetry={() => void s.reload()} />
        </div>
      ) : s.data === undefined ? (
        <p className="plugin-empty">Loading…</p>
      ) : rows.length === 0 ? (
        <p className="plugin-empty">{view.empty ?? "Nothing here yet."}</p>
      ) : visible.length === 0 ? (
        <p className="plugin-empty">Nothing matches “{query}”.</p>
      ) : (
        <div className="table-scroll" tabIndex={0}>
          <table>
            <thead>
              <tr>
                {columns.map((c) => (
                  <th key={c.key} scope="col">
                    {c.label}
                  </th>
                ))}
                {rowActions.length > 0 && (
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {visible.slice(0, shown).map((r, i) => {
                const available = rowActions.filter((a) =>
                  Object.entries(a.when ?? {}).every(
                    ([k, v]) => text(r[k]) === v,
                  ),
                );
                return (
                  <tr key={text(r[view.key ?? ""]) || i}>
                    {columns.map((c, ci) =>
                      ci === 0 ? (
                        <th key={c.key} scope="row">
                          {view.detail ? (
                            <button
                              type="button"
                              className="row-link"
                              aria-label={`Open ${subject(r)}`}
                              onClick={() => setOpened(r)}
                            >
                              {format(c, r[c.key])}
                            </button>
                          ) : (
                            format(c, r[c.key])
                          )}
                        </th>
                      ) : (
                        <td key={c.key}>{format(c, r[c.key])}</td>
                      ),
                    )}
                    {rowActions.length > 0 && (
                      <td className="plugin-row-actions">
                        {available.length > 0 && (
                          <RowMenu
                            label={label(r)}
                            actions={available.map((a) => ({
                              label: a.label,
                              danger: a.danger,
                              onSelect: () => start(a, r),
                            }))}
                          />
                        )}
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
          {visible.length > shown && (
            <p className="plugin-more">
              <button type="button" onClick={() => setShown(shown + 200)}>
                Show 200 more of {visible.length - shown}
              </button>
            </p>
          )}
        </div>
      )}
      {running && (
        <ActionDialog
          action={running.action}
          subject={running.row ? label(running.row) : undefined}
          options={actionOptions}
          onClose={() => setRunning(null)}
          onRun={(values) =>
            run(running.action, running.row, values).then(() =>
              setRunning(null),
            )
          }
        />
      )}
      {opened && view.detail && (
        <DetailDialog
          plugin={plugin}
          detail={view.detail}
          row={opened}
          subject={subject(opened)}
          onClose={() => {
            setOpened(null);
            void s.reload();
          }}
        />
      )}
    </Panel>
  );
}

function FormView({ plugin, view }: { plugin: Installed; view: View }) {
  const fields = view.fields ?? [],
    connection = useContext(ConnectionContext),
    bound = useContext(BoundContext),
    refresh = useContext(RefreshContext);
  const [values, setValues] = useState<Values>(() => initial(fields)),
    [busy, setBusy] = useState(false),
    [error, setError] = useState<unknown>(null),
    [result, setResult] = useState<Row | null>(null),
    [copied, setCopied] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const gap = missing(fields, values);
    if (gap) return setError(new Error(`${gap.label} is required`));
    setBusy(true);
    setError(null);
    setResult(null);
    try {
      const out =
        ((await call(
          plugin.id,
          view.handler!,
          { ...bound, ...toArgs(fields, values) },
          connection,
        )) as Row) ?? {};
      if (saveFile(out))
        out.message ??= `Downloaded ${(out.file as { name?: string }).name}`;
      setResult(out);
      if (plugin.manifest.handlers[view.handler!]?.mode !== "read") {
        setValues(initial(fields));
        refresh.bump();
      }
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  const out = result?.text !== undefined ? String(result.text) : null;
  return (
    <Panel title={view.title ?? "Form"}>
      <form className="plugin-form" onSubmit={submit}>
        {view.help && <p className="muted">{view.help}</p>}
        <FieldInputs fields={fields} values={values} onChange={setValues} />
        <div>
          <button type="submit" disabled={busy}>
            {busy ? "Working…" : (view.submit ?? "Submit")}
          </button>
        </div>
        {error !== null && <Failure error={error} />}
        {result && out === null && (
          <div className="plugin-result" role="status">
            {String(result.message ?? "Done")
              .split("\n")
              .map((line, i) =>
                i === 0 ? (
                  <Status key={i} tone="good">
                    {line}
                  </Status>
                ) : (
                  <p key={i}>{line}</p>
                ),
              )}
          </div>
        )}
        {out !== null && (
          <div className="plugin-output">
            <div className="plugin-output-tools">
              <button
                type="button"
                onClick={() => {
                  void navigator.clipboard
                    ?.writeText(out)
                    .then(() => setCopied(true));
                }}
              >
                <Copy size={16} aria-hidden="true" />
                {copied ? "Copied" : "Copy"}
              </button>
              <button
                type="button"
                onClick={() => {
                  const a = document.createElement("a");
                  a.href = URL.createObjectURL(
                    new Blob([out], { type: "text/csv" }),
                  );
                  a.download = `${plugin.id}-${view.handler}.csv`;
                  a.click();
                  URL.revokeObjectURL(a.href);
                }}
              >
                <Download size={16} aria-hidden="true" />
                Download
              </button>
            </div>
            <pre>{out}</pre>
          </div>
        )}
      </form>
    </Panel>
  );
}
