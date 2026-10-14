// An installed plugin's page under Integrations. Core draws everything from
// the plugin's manifest: the setup panel, tabs, tables, facts, forms and the
// blocks view handlers return. The data comes from the plugin's sandboxed
// handlers. A plugin with several connections has a connection picker, and
// its sections show the chosen one.
import {
  createContext,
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
import { FieldInputs, initial, missing, toArgs, type Values } from "./Fields";
import {
  ActionDialog,
  Failure,
  call,
  format,
  text,
  type Row,
} from "./parts";
import {
  reaches,
  tierLabel,
  type Action,
  type Installed,
  type NamedConnection,
  type View,
} from "./types";
import "./marketplace.css";

// ConnectionContext is the connection handlers run for, on a plugin with
// several; "" otherwise.
const ConnectionContext = createContext("");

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
    tabs = m.page?.tabs ?? [],
    active = tabs.find((t) => t.id === tab) ?? tabs[0],
    multiple = !!m.connection.multiple,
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
              {active.sections.map((v, i) =>
                v.type === "table" ? (
                  <TableView key={i} plugin={plugin} view={v} />
                ) : v.type === "facts" ? (
                  <FactsView key={i} plugin={plugin} view={v} />
                ) : v.type === "view" ? (
                  <ViewBlocks
                    key={i + selected}
                    title={v.title}
                    load={() =>
                      call(plugin.id, v.source!, v.args ?? {}, selected)
                    }
                    run={(handler, args) =>
                      call(plugin.id, handler, args, selected)
                    }
                    deps={[plugin.id, v.source, selected]}
                  />
                ) : (
                  <FormView key={i} plugin={plugin} view={v} />
                ),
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
  const key = JSON.stringify(args),
    connection = useContext(ConnectionContext);
  async function load() {
    if (!source || !enabled) return;
    setLoading(true);
    setError(null);
    try {
      setData(await call(plugin.id, source, args, connection));
      setAt(Date.now());
    } catch (e) {
      setError(e);
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
  }, [plugin.id, source, key, enabled, connection]);
  return { data, error, loading, at, reload: load };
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
    [notice, setNotice] = useState<{ tone: Tone; text: string } | null>(null);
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
    connection = useContext(ConnectionContext);
  async function run(action: Action, row: Row | undefined, values: Values) {
    const args: Record<string, unknown> = { ...(action.args ?? {}) };
    for (const [field, key] of Object.entries(action.bind ?? {}))
      args[field] = row?.[key];
    Object.assign(args, toArgs(action.fields, values));
    const result = (await call(
      plugin.id,
      action.handler,
      args,
      connection,
    )) as Row | null;
    setNotice({
      tone: "good",
      text: String(result?.message ?? `${action.label}: done`),
    });
    void s.reload();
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
                          {format(c, r[c.key])}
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
          onClose={() => setRunning(null)}
          onRun={(values) =>
            run(running.action, running.row, values).then(() =>
              setRunning(null),
            )
          }
        />
      )}
    </Panel>
  );
}

function FormView({ plugin, view }: { plugin: Installed; view: View }) {
  const fields = view.fields ?? [],
    connection = useContext(ConnectionContext);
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
      setResult(
        ((await call(
          plugin.id,
          view.handler!,
          toArgs(fields, values),
          connection,
        )) as Row) ?? {},
      );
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
