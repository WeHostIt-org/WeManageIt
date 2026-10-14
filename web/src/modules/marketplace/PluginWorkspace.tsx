// An installed plugin's page under Integrations. Core draws everything from
// the plugin's manifest: the setup panel, tabs, tables, facts and forms. The
// data comes from the plugin's sandboxed handlers.
import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import {
  Copy,
  Download,
  MoreHorizontal,
  Plug,
  RefreshCw,
  Search,
  Settings2,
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
  bytes,
  type Tone,
} from "../../components/workspace";
import { FieldInputs, initial, missing, toArgs, type Values } from "./Fields";
import {
  reaches,
  tierLabel,
  type Action,
  type Column,
  type Installed,
  type View,
} from "./types";
import "./marketplace.css";

type Row = Record<string, unknown>;
type CallResult = { result?: unknown; error?: string; logs?: string };

// call runs a handler; a handler's own failure becomes an error with its logs.
async function call(
  plugin: string,
  handler: string,
  args: Record<string, unknown> = {},
) {
  const r = await api<CallResult>(
    `/plugins/${encodeURIComponent(plugin)}/call/${encodeURIComponent(handler)}`,
    "POST",
    { args },
  );
  if (r.error) {
    const e = new Error(r.error) as Error & { logs?: string };
    e.logs = r.logs;
    throw e;
  }
  return r.result;
}

function Failure({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const logs = (error as { logs?: string })?.logs;
  return (
    <div className="plugin-failure" role="alert">
      <Status tone="bad">{message(error)}</Status>
      {logs && (
        <details>
          <summary>Handler output</summary>
          <pre>{logs}</pre>
        </details>
      )}
      {onRetry && (
        <button type="button" onClick={onRetry}>
          <RefreshCw size={16} aria-hidden="true" />
          Try again
        </button>
      )}
    </div>
  );
}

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
    [error, setError] = useState(""),
    [setup, setSetup] = useState(false);
  async function load() {
    try {
      setPlugin(await api<Installed>(`/plugins/${encodeURIComponent(id)}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setPlugin(null);
    setSetup(false);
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
    host = plugin.configured ? reaches(m, plugin.values).join(", ") : "",
    connected = plugin.configured && !setup && plugin.testOk !== false;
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
            {plugin.testOk === true ? (
              <Status tone="good">Connected</Status>
            ) : plugin.testOk === false ? (
              <Status tone="bad">Connection failed</Status>
            ) : plugin.configured ? (
              <Status tone="unknown">Not tested</Status>
            ) : (
              <Status tone="warn">Not connected</Status>
            )}
          </>
        }
        actions={
          plugin.configured && (
            <button type="button" onClick={() => setSetup(!setup)}>
              <Settings2 size={16} aria-hidden="true" />
              {setup ? "Close settings" : "Connection"}
            </button>
          )
        }
      />
      {!connected || !active ? (
        <Setup
          plugin={plugin}
          onSaved={async () => {
            await load();
            setSetup(false);
          }}
        />
      ) : (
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
              ) : (
                <FormView key={i} plugin={plugin} view={v} />
              ),
            )}
          </div>
        </Tabs>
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
  const key = JSON.stringify(args);
  async function load() {
    if (!source || !enabled) return;
    setLoading(true);
    setError(null);
    try {
      setData(await call(plugin.id, source, args));
      setAt(Date.now());
    } catch (e) {
      setError(e);
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
  }, [plugin.id, source, key, enabled]);
  return { data, error, loading, at, reload: load };
}

// format shows a value by its column's format. Unknown values are a dash,
// never zero.
function format(c: Column, v: unknown) {
  if (v === null || v === undefined || v === "") return "—";
  switch (c.format) {
    case "bytes":
      return bytes(Number(v));
    case "number":
      return Number.isFinite(Number(v))
        ? Number(v).toLocaleString()
        : String(v);
    case "date": {
      const d = new Date(String(v));
      return isNaN(d.getTime()) ? String(v) : <Ago at={d} />;
    }
    case "bool":
      return v === true || v === "true" || v === 1 ? "Yes" : "No";
    case "list":
      return Array.isArray(v) ? (v.length ? v.join(", ") : "—") : String(v);
    case "mono":
      return (
        <code>{typeof v === "object" ? JSON.stringify(v) : String(v)}</code>
      );
    case "status": {
      const s = String(v).replace(/^./, (x) => x.toUpperCase());
      const tone: Tone =
        ((c.tones?.[String(v)] ?? c.tones?.[s]) as Tone) ??
        (s === "Unknown" ? "unknown" : "neutral");
      return <Status tone={tone}>{s}</Status>;
    }
  }
  return typeof v === "object" ? JSON.stringify(v) : String(v);
}

const text = (v: unknown) =>
  v === null || v === undefined
    ? ""
    : Array.isArray(v)
      ? v.join(" ")
      : typeof v === "object"
        ? JSON.stringify(v)
        : String(v);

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
  const rowActions = view.actions ?? [];
  async function run(action: Action, row: Row | undefined, values: Values) {
    const args: Record<string, unknown> = { ...(action.args ?? {}) };
    for (const [field, key] of Object.entries(action.bind ?? {}))
      args[field] = row?.[key];
    Object.assign(args, toArgs(action.fields, values));
    const result = (await call(plugin.id, action.handler, args)) as Row | null;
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
                            actions={available}
                            onPick={(a) => start(a, r)}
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

function RowMenu({
  label,
  actions,
  onPick,
}: {
  label: string;
  actions: Action[];
  onPick: (a: Action) => void;
}) {
  const [menu, setMenu] = useState<{
    top: number;
    right: number;
    up: boolean;
  } | null>(null);
  const ref = useRef<HTMLDivElement>(null);
  function place(button: HTMLButtonElement) {
    const r = button.getBoundingClientRect();
    const up = r.bottom > window.innerHeight * 0.6;
    setMenu({
      top: up ? r.top - 6 : r.bottom + 6,
      right: window.innerWidth - r.right,
      up,
    });
  }
  useEffect(() => {
    if (!menu) return;
    const close = (e: PointerEvent) => {
      if (!ref.current?.contains(e.target as Node)) setMenu(null);
    };
    const away = () => setMenu(null);
    document.addEventListener("pointerdown", close);
    window.addEventListener("scroll", away, true);
    window.addEventListener("resize", away);
    ref.current
      ?.querySelector<HTMLButtonElement>(".action-menu-list button")
      ?.focus({ preventScroll: true });
    return () => {
      document.removeEventListener("pointerdown", close);
      window.removeEventListener("scroll", away, true);
      window.removeEventListener("resize", away);
    };
  }, [menu !== null]);
  return (
    <div className="action-menu" ref={ref}>
      <button
        type="button"
        className="icon-button"
        aria-label={`Actions for ${label}`}
        aria-haspopup="true"
        aria-expanded={menu !== null}
        onClick={(e) => (menu ? setMenu(null) : place(e.currentTarget))}
      >
        <MoreHorizontal size={16} aria-hidden="true" />
      </button>
      {menu && (
        <ul
          className="action-menu-list"
          style={{
            right: menu.right,
            ...(menu.up
              ? { bottom: window.innerHeight - menu.top }
              : { top: menu.top }),
          }}
          onKeyDown={(e) => {
            const items = Array.from(
              e.currentTarget.querySelectorAll<HTMLButtonElement>("button"),
            );
            const i = items.indexOf(
              document.activeElement as HTMLButtonElement,
            );
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              items[
                (i + (e.key === "ArrowDown" ? 1 : -1) + items.length) %
                  items.length
              ]?.focus();
            }
            if (e.key === "Escape") {
              setMenu(null);
              ref.current
                ?.querySelector<HTMLButtonElement>("button[aria-haspopup]")
                ?.focus();
            }
          }}
        >
          {actions.map((a) => (
            <li key={a.label}>
              <button
                type="button"
                className={a.danger ? "destructive" : ""}
                onClick={() => {
                  setMenu(null);
                  onPick(a);
                }}
              >
                {a.label}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function ActionDialog({
  action,
  subject,
  onClose,
  onRun,
}: {
  action: Action;
  subject?: string;
  onClose: () => void;
  onRun: (values: Values) => Promise<void>;
}) {
  const [values, setValues] = useState<Values>(() => initial(action.fields)),
    [busy, setBusy] = useState(false),
    [error, setError] = useState<unknown>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const gap = missing(action.fields, values);
    if (gap) return setError(new Error(`${gap.label} is required`));
    setBusy(true);
    setError(null);
    try {
      await onRun(values);
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  }
  return (
    <Modal
      title={subject ? `${action.label}: ${subject}` : action.label}
      onClose={onClose}
    >
      <form className="plugin-action" onSubmit={submit}>
        {action.confirm && <p>{action.confirm}</p>}
        {action.fields && action.fields.length > 0 && (
          <FieldInputs
            fields={action.fields}
            values={values}
            onChange={setValues}
          />
        )}
        {error !== null && <Failure error={error} />}
        <div className="plugin-dialog-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className={action.danger ? "danger" : "primary"}
            disabled={busy}
          >
            {busy ? "Working…" : action.label}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function FormView({ plugin, view }: { plugin: Installed; view: View }) {
  const fields = view.fields ?? [];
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
