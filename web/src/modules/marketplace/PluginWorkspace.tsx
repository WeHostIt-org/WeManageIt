import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
// An installed plugin's page, under Integrations or the workspace area it
// appears in (AppearsIn). Core draws everything from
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
  useId,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import {
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  Plug,
  Plus,
  RefreshCw,
  Search,
  Settings2,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { InTenant } from "../../lib/in-tenant";
import { ErrorBox, Modal } from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import { PluginChart } from "./Chart";
import { EventsPanel } from "./Events";
import { PluginConsole } from "./Console";
import { FrameSection } from "./Frame";
import { QuietTimes } from "../changes/QuietTimes";
import { addressOf, type Addresses } from "./frames";
import {
  Ago,
  Facts,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  type Tone,
} from "../../components/workspace";
import { DangerGroup } from "../../components/ActionGroup";
import { ErrorSummary } from "../../components/ErrorSummary";
import RowMenu, { splitActions } from "../../components/RowMenu";
import { Blocks, ViewBlocks, type Block } from "./Blocks";
import {
  FieldInputs,
  OptionsContext,
  initial,
  missing,
  problem,
  toArgs,
  type Options,
  type Values,
} from "./Fields";
import {
  ActionDialog,
  asksNothing,
  confirmDanger,
  confirmWanted,
  Failure,
  SecretDialog,
  TextOutput,
  call,
  format,
  pluginPath,
  saveFile,
  secretOf,
  text,
  type Row,
  type Secret,
} from "./parts";
import {
  eventsTab,
  ownEventsLabel,
  reaches,
  tierLabel,
  type Action,
  type Detail,
  type Installed,
  type NamedConnection,
  type View,
} from "./types";
import AppearsIn from "./AppearsIn";
import BeforeYouConnect from "./BeforeYouConnect";
import {
  ConnectionDetails,
  ConnectionStatus,
  connectionVerdict,
} from "../../components/ConnectionStatus";
import {
  connectionRecord,
  forgetReads,
  merged,
  partsOf,
  useLiveReads,
} from "./reads";
import { changedGuarded, heldMessage } from "./guarded";
import { areaTitle, type WorkspaceArea } from "../../lib/workspaces";
import "./marketplace.css";

// ConnectionContext is the connection handlers run for, on a plugin with
// several; "" otherwise.
const ConnectionContext = createContext("");
// AddressContext holds the chosen connection's settings that are no secret,
// for a frame's address (API 25).
const AddressContext = createContext<Addresses>({});
// ConnectionsContext lists the plugin's instance connections that are set
// up, for tables with rows from every connection (API 17).
type ConnectionRef = { id: string; name: string };
const ConnectionsContext = createContext<ConnectionRef[]>([]);

// BoundContext holds a detail's row values (API 4): every handler call in
// the detail gets them as input. RefreshContext lets an action or form in
// a detail refresh its other sections.
const BoundContext = createContext<Record<string, unknown>>({});
const RefreshContext = createContext({ at: 0, bump: () => {} });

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

// Capabilities are what the connected service offers (API 5), read with
// the page's capabilities handler. Until they are read, tabs and sections
// that require one are hidden; if they cannot be read, everything shows.
type Capabilities = {
  flags: Record<string, unknown> | null;
  error: unknown;
  ready: boolean;
};
const CapabilitiesContext = createContext<Capabilities>({
  flags: null,
  error: null,
  ready: true,
});

function allows(c: Capabilities, requires?: string) {
  if (!requires) return true;
  if (!c.ready) return false;
  if (!c.flags) return true;
  const on = c.flags[requires.replace(/^!/, "")] === true;
  return requires.startsWith("!") ? !on : on;
}

function useCapabilities(
  plugin: Installed | null,
  connection: string,
  enabled: boolean,
  key: string,
): Capabilities {
  const handler = plugin?.manifest.page?.capabilities;
  const [state, setState] = useState<Capabilities>({
    flags: null,
    error: null,
    ready: true,
  });
  useEffect(() => {
    if (!plugin || !handler || !enabled) {
      setState({ flags: null, error: null, ready: !handler });
      return;
    }
    let live = true;
    setState({ flags: null, error: null, ready: false });
    call(plugin.id, handler, {}, connection)
      .then(
        (r) =>
          live &&
          setState({
            flags:
              r && typeof r === "object" ? (r as Record<string, unknown>) : {},
            error: null,
            ready: true,
          }),
      )
      .catch((e) => live && setState({ flags: null, error: e, ready: true }));
    return () => {
      live = false;
    };
  }, [plugin?.id, handler, connection, enabled, key]);
  return state;
}

// TabSections draws a tab's sections with one refresh for all of them
// (API 5): a form, a view's action or a write action refreshes the rest.
function TabSections({ children }: { children: ReactNode }) {
  const [at, setAt] = useState(0);
  const refresh = useMemo(
    () => ({ at, bump: () => setAt((n) => n + 1) }),
    [at],
  );
  return (
    <RefreshContext.Provider value={refresh}>
      <div className="plugin-sections">{children}</div>
    </RefreshContext.Provider>
  );
}

export default function PluginWorkspace({
  id,
  tab,
  detail,
  connection: linkedConnection,
  area = "Integrations",
  own,
  onTab,
  onTabs,
  onMarketplace,
}: {
  id: string;
  tab: string;
  // area is the workspace area the page is shown in, for its breadcrumbs.
  area?: WorkspaceArea;
  // own is the title of the plugin's own area (API 25), whose sidebar lists
  // the tabs in place of the page.
  own?: string;
  // onTabs hears which tabs this connection offers.
  onTabs?: (tabs: string[]) => void;
  // detail is a deep link's row key: #plugin/<id>/<tab>?detail=<key>.
  detail?: string;
  // connection is a link's connection: #plugin/<id>/<tab>?connection=<id>
  // (API 17), chosen when the plugin has it.
  connection?: string;
  onTab: (tab: string) => void;
  // onMarketplace opens the plugin's list: the Marketplace, or the
  // tenant's Plugins.
  onMarketplace: () => void;
}) {
  const inTenant = useContext(InTenant);
  const [plugin, setPlugin] = useState<Installed | null>(null),
    [connections, setConnections] = useState<NamedConnection[] | null>(null),
    [selected, setSelected] = useState(""),
    [editing, setEditing] = useState<NamedConnection | null | undefined>(
      undefined,
    ),
    [error, setError] = useState(""),
    [setup, setSetup] = useState(false);
  // A connection is asked for data unless its newest evidence is a failed
  // test.
  const usable = (s?: Installed | NamedConnection | null) =>
    connectionVerdict(connectionRecord(s ?? undefined, {})).usable;
  const pageReads = useLiveReads(id, selected);
  const chosen = connections?.find((c) => c.id === selected),
    caps = useCapabilities(
      plugin,
      selected,
      usable(plugin?.manifest.connection.multiple ? chosen : plugin),
      String((chosen ?? plugin)?.testedAt ?? ""),
    );
  async function load() {
    let list: NamedConnection[] = [];
    try {
      const p = await api<Installed>(pluginPath(id));
      if (p.manifest.connection.multiple) {
        list = await api<NamedConnection[]>(`${pluginPath(id)}/connections`);
        setConnections(list);
        setSelected((current) => {
          const keep = linkedConnection || current || remembered(id);
          return list.some((c) => c.id === keep) ? keep : (list[0]?.id ?? "");
        });
      }
      setPlugin(p);
      setError("");
    } catch (e) {
      setError(message(e));
    }
    return list;
  }
  useEffect(() => {
    setPlugin(null);
    setConnections(null);
    setSelected("");
    setSetup(false);
    setEditing(undefined);
    void load();
  }, [id]);
  // A link to another connection of the open plugin chooses it.
  useEffect(() => {
    if (linkedConnection && connections?.some((c) => c.id === linkedConnection))
      setSelected(linkedConnection);
  }, [linkedConnection]);
  const offered = plugin
    ? (plugin.manifest.page?.tabs ?? [])
        .filter((t) => allows(caps, t.requires) && (inTenant || !t.tenantsOnly))
        .map((t) => t.id)
        .join(" ")
    : "";
  useEffect(() => {
    if (offered) onTabs?.(offered.split(" "));
  }, [id, offered]);
  if (error)
    return (
      <div className="plugin-page">
        <ResourceHeader
          crumbs={[{ label: areaTitle(area) }, { label: "Plugin" }]}
          title="Plugin"
        />
        <ErrorBox error={error} />
        <p>
          <button type="button" onClick={onMarketplace}>
            {inTenant ? "Back to Plugins" : "Open the Marketplace"}
          </button>
        </p>
      </div>
    );
  if (!plugin)
    return <LoadingPlaceholder label="Loading plugin…" kind="detail" />;
  const m = plugin.manifest,
    // In a tenant its Owners and Admins keep the connections of a plugin
    // with settings of its own; Core sends the fields to nobody else.
    manages = !inTenant || (m.connection.fields ?? []).length > 0,
    tabs = [
      ...(m.page?.tabs ?? []).filter(
        (t) => allows(caps, t.requires) && (inTenant || !t.tenantsOnly),
      ),
      ...(m.api >= 4 && (m.sources?.length ?? 0) > 0
        ? [
            {
              id: eventsTab,
              label: own ? ownEventsLabel : "Events",
              sections: [],
            },
          ]
        : []),
    ],
    active = tabs.find((t) => t.id === tab) ?? tabs[0],
    multiple = !!m.connection.multiple,
    events = m.api >= 4 && (m.sources?.length ?? 0) > 0,
    current = connections?.find((c) => c.id === selected),
    state = multiple ? current : plugin,
    host = state?.configured ? reaches(m, state.values).join(", ") : "",
    connected = multiple ? usable(current) : !setup && usable(plugin),
    reads = merged(plugin, state?.reads, pageReads),
    record = connectionRecord(state, reads),
    // A deep link (API 5) opens a row in the tab's first table with a
    // detail.
    linked = active?.sections.findIndex((v) => v.type === "table" && v.detail);
  const heading = (own && active?.label) || m.page?.title || m.name;
  const choose = (c: string) => {
    setSelected(c);
    remember(plugin.id, c);
  };
  const addresses: Addresses = multiple
    ? Object.fromEntries((connections ?? []).map((c) => [c.id, c.values]))
    : { "": plugin.values };
  const instanceConnections: ConnectionRef[] = (connections ?? [])
    .filter((c) => !c.workspace && c.configured)
    .map((c) => ({ id: c.id, name: c.name }));
  const sections = active && (
    <TabSections key={active.id}>
      {active.id === eventsTab && events ? (
        <EventsPanel plugin={plugin} connection={selected} />
      ) : (
        active.sections.map((v, i) => (
          <Section
            key={i}
            plugin={plugin}
            view={v}
            deepLink={i === linked ? detail : undefined}
            onDeepLink={() => onTab(active.id)}
          />
        ))
      )}
    </TabSections>
  );
  return (
    <div className="plugin-page">
      <ResourceHeader
        crumbs={[
          inTenant
            ? { label: "Plugins", onClick: onMarketplace }
            : { label: own ?? areaTitle(area) },
          { label: heading },
        ]}
        title={heading}
        kind="Plugin"
        meta={
          <>
            <span className="plugin-meta-facts">
              <span>{tierLabel(plugin.tier)}</span>
              <span>{m.publisher}</span>
              <span>v{plugin.version}</span>
              {host && <span>{host}</span>}
            </span>
            {manages && <ConnectionStatus record={record} />}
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
              {current && manages && (
                <button type="button" onClick={() => setEditing(current)}>
                  <Settings2 size={16} aria-hidden="true" />
                  Connection
                </button>
              )}
              {manages && (
                <button type="button" onClick={() => setEditing(null)}>
                  <Plus size={16} aria-hidden="true" />
                  Add Connection
                </button>
              )}
            </div>
          ) : (
            plugin.configured && (
              <button type="button" onClick={() => setSetup(!setup)}>
                <Settings2 size={16} aria-hidden="true" />
                {setup ? "Close Settings" : "Connection"}
              </button>
            )
          )
        }
      />
      {state?.configured && manages && (
        <ConnectionDetails
          record={record}
          parts={partsOf(plugin, tabs, reads)}
        />
      )}
      {multiple && editing !== undefined && (
        <NamedSetup
          plugin={plugin}
          connection={editing}
          onClose={() => setEditing(undefined)}
          onSaved={async (saved, close) => {
            if (editing) forgetReads(plugin.id, editing.id);
            if (saved) choose(saved);
            const list = await load();
            // Saving keeps the dialog on the saved connection, to test it.
            setEditing(close ? undefined : list.find((c) => c.id === saved));
          }}
        />
      )}
      {multiple && connections && connections.length === 0 && !manages ? (
        <Panel title="Nothing to Show Yet" className="plugin-setup">
          <p className="plugin-setup-intro">
            {m.tenancy?.mode === "scoped"
              ? `Your provider has not given your tenant anything in ${m.name} yet.`
              : `Ask an Owner or Admin of your tenant to connect ${m.name}.`}
          </p>
        </Panel>
      ) : multiple && connections && connections.length === 0 ? (
        <>
          {!inTenant && <BeforeYouConnect manifest={m} />}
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
              Add Connection
            </button>
          </Panel>
        </>
      ) : multiple && !connected && current ? (
        <Panel
          title={`${current.name}: Not Connected`}
          className="plugin-setup"
        >
          {current.testError && (
            <>
              <Status tone="bad">Last test failed</Status>
              <ErrorSummary
                text={current.testError}
                explained={current.testExplained}
              />
            </>
          )}
          {manages ? (
            <button
              type="button"
              className="primary"
              onClick={() => setEditing(current)}
            >
              <Settings2 size={16} aria-hidden="true" />
              Open Its Settings
            </button>
          ) : (
            <p className="plugin-setup-intro">
              Ask an Owner or Admin of your tenant to check its settings.
            </p>
          )}
        </Panel>
      ) : connected && !caps.ready ? (
        <LoadingPlaceholder label="Reading what this connection offers…" />
      ) : !multiple && (!connected || !active) ? (
        <>
          {!plugin.configured && <BeforeYouConnect manifest={m} />}
          <Setup
            plugin={plugin}
            onSaved={async (connected) => {
              forgetReads(plugin.id, "");
              // Saving keeps the panel open, to test what was saved.
              setSetup(!connected);
              await load();
            }}
          />
          {m.page && <AppearsIn plugin={plugin} onSaved={setPlugin} />}
        </>
      ) : !active ? null : (
        <AddressContext.Provider value={addresses}>
          <ConnectionContext.Provider value={selected}>
            <ConnectionsContext.Provider value={instanceConnections}>
              <CapabilitiesContext.Provider value={caps}>
                {caps.error !== null && (
                  <div
                    className="plugin-notice plugin-capabilities"
                    role="status"
                  >
                    <Status tone="warn">
                      {`What this connection offers could not be read (${message(caps.error)}), so every tab is shown.`}
                    </Status>
                  </div>
                )}
                {own || (tabs.length === 1 && active.tenantsOnly) ? (
                  sections
                ) : (
                  <Tabs
                    label={m.name + " sections"}
                    active={active.id}
                    onChange={onTab}
                    tabs={tabs.map((t) => ({ id: t.id, label: t.label }))}
                  >
                    {sections}
                  </Tabs>
                )}
              </CapabilitiesContext.Provider>
            </ConnectionsContext.Provider>
          </ConnectionContext.Provider>
        </AddressContext.Provider>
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
  /** connected: the test passed, so the page can open. */
  onSaved: (connected: boolean) => Promise<void>;
}) {
  const m = plugin.manifest,
    fields = m.connection.fields ?? [];
  const [values, setValues] = useState<Values>(() =>
      initial(fields, plugin.values),
    ),
    [kept, setKept] = useState(() => JSON.stringify(values)),
    [busy, setBusy] = useState<"" | "save" | "test">(""),
    [error, setError] = useState<unknown>(null),
    [result, setResult] = useState<string>(""),
    [confirmed, setConfirmed] = useState("");
  const guarded = changedGuarded(fields, values, plugin.values, m.api);
  const unsaved = !plugin.configured || JSON.stringify(values) !== kept;
  async function save(e: FormEvent) {
    e.preventDefault();
    const gap = missing(fields, values, plugin.saved);
    if (gap) return setError(new Error(`${gap.label} is required`));
    setBusy("save");
    setError(null);
    setResult("");
    try {
      const res = await api(
        `/plugins/${encodeURIComponent(plugin.id)}/connection`,
        "PUT",
        {
          values,
          revision: plugin.revision,
          ...(guarded.length > 0 ? { confirmed } : {}),
        },
      );
      const held = heldMessage(res);
      if (held) {
        setResult(`${held}.`);
        return;
      }
      setKept(JSON.stringify(values));
      setConfirmed("");
      setResult(savedText);
      await onSaved(false);
    } catch (e) {
      setError(e);
    } finally {
      setBusy("");
    }
  }
  async function test() {
    setBusy("test");
    setError(null);
    setResult("");
    try {
      const t = await api<{ ok: boolean; error?: string }>(
        `/plugins/${encodeURIComponent(plugin.id)}/connection/test`,
        "POST",
      );
      if (!t.ok) setError(new Error(testFailedText(t.error)));
      await onSaved(t.ok);
    } catch (e) {
      setError(e);
    } finally {
      setBusy("");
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
          <>
            <Status tone="bad">Last test failed</Status>
            <ErrorSummary
              text={plugin.testError}
              explained={plugin.testExplained}
            />
          </>
        )}
        <FieldInputs
          fields={fields}
          values={values}
          onChange={setValues}
          saved={plugin.saved}
        />
        {guarded.length > 0 && (
          <GuardedConfirm
            id="plugin-connection-confirm"
            name={m.name}
            fields={guarded}
            value={confirmed}
            onChange={setConfirmed}
          />
        )}
        {error !== null && <Failure error={error} />}
        {result && <Status tone="good">{result}</Status>}
        <div className="plugin-setup-actions">
          <button type="submit" className="primary" disabled={!!busy}>
            {busy === "save" ? "Saving…" : "Save"}
          </button>
          <TestButton
            unsaved={unsaved}
            busy={busy}
            onTest={() => void test()}
          />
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

const savedText = "Saved. Test the connection to check these settings.";

/** testFailedText says why a test failed and that the settings are kept. */
export function testFailedText(why?: string) {
  const reason = (why || "The service gave no reason").replace(/\.$/, "");
  return `The test failed: ${reason}. Your settings are saved and kept. Correct them and save, or test again.`;
}

// TestButton tests what is saved, so it waits until the form is.
function TestButton({
  unsaved,
  busy,
  onTest,
}: {
  unsaved: boolean;
  busy: string;
  onTest: () => void;
}) {
  const note = useId();
  return (
    <>
      <button
        type="button"
        disabled={!!busy || unsaved}
        aria-describedby={unsaved ? note : undefined}
        onClick={onTest}
      >
        <Plug size={16} aria-hidden="true" />
        {busy === "test" ? "Testing…" : "Test Connection"}
      </button>
      {unsaved && (
        <span id={note} className="muted">
          Save first. The test uses the saved settings.
        </span>
      )}
    </>
  );
}

// NamedSetup adds or changes one of a plugin's named connections: its
// name and fields, saved and tested separately.
function NamedSetup({
  plugin,
  connection,
  onClose,
  onSaved,
}: {
  plugin: Installed;
  connection: NamedConnection | null;
  onClose: () => void;
  onSaved: (id: string, close: boolean) => Promise<void>;
}) {
  const m = plugin.manifest,
    fields = m.connection.fields ?? [],
    base = `${pluginPath(plugin.id)}/connections`;
  const [name, setName] = useState(connection?.name ?? ""),
    [values, setValues] = useState<Values>(() =>
      initial(fields, connection?.values),
    ),
    [kept, setKept] = useState(() => JSON.stringify([name, values])),
    [busy, setBusy] = useState<"" | "save" | "test">(""),
    [error, setError] = useState<unknown>(null),
    [confirmed, setConfirmed] = useState(""),
    [held, setHeld] = useState("");
  const guarded = changedGuarded(fields, values, connection?.values, m.api);
  const unsaved =
    !connection?.configured || JSON.stringify([name, values]) !== kept;
  async function save(e: FormEvent) {
    e.preventDefault();
    const gap = missing(fields, values, connection?.saved);
    if (!name.trim()) return setError(new Error("Name the connection"));
    if (gap) return setError(new Error(`${gap.label} is required`));
    setBusy("save");
    setError(null);
    setHeld("");
    try {
      const saved = await api<{ id: string }>(
        connection ? `${base}/${connection.id}` : base,
        connection ? "PUT" : "POST",
        {
          name,
          values,
          revision: connection?.revision ?? 0,
          ...(guarded.length > 0 ? { confirmed } : {}),
        },
      );
      const wait = heldMessage(saved);
      if (wait) {
        setHeld(`${wait}.`);
        return;
      }
      setKept(JSON.stringify([name, values]));
      setConfirmed("");
      setHeld(savedText);
      await onSaved(saved.id, false);
    } catch (err) {
      setError(err);
    } finally {
      setBusy("");
    }
  }
  async function test() {
    if (!connection) return;
    setBusy("test");
    setError(null);
    setHeld("");
    try {
      const t = await api<{ ok: boolean; error?: string }>(
        `${base}/${connection.id}/test`,
        "POST",
      );
      if (!t.ok) setError(new Error(testFailedText(t.error)));
      await onSaved(connection.id, t.ok);
    } catch (err) {
      setError(err);
    } finally {
      setBusy("");
    }
  }
  async function remove() {
    if (!connection) return;
    if (
      !(await confirmAction({
        title: `Remove Connection “${connection.name}”?`,
        body: "Nothing changes in the service it reaches.",
        confirmLabel: "Remove Connection",
        danger: true,
      }))
    )
      return;
    try {
      await api(`${base}/${connection.id}`, "DELETE");
      await onSaved("", true);
    } catch (err) {
      setError(err);
    }
  }
  return (
    <Modal
      title={
        connection
          ? `${connection.name}: Connection`
          : `Add a ${m.name} Connection`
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
        {guarded.length > 0 && (
          <GuardedConfirm
            id="plugin-named-connection-confirm"
            name={connection?.name ?? (name.trim() || "the connection's name")}
            fields={guarded}
            value={confirmed}
            onChange={setConfirmed}
          />
        )}
        {error !== null && <Failure error={error} />}
        {held && <Status tone="good">{held}</Status>}
        <div className="plugin-dialog-actions">
          {connection && (
            <Button
              busyLabel="Removing…"
              type="button"
              className="danger"
              onClick={() => remove()}
            >
              <Trash2 size={16} aria-hidden="true" />
              Remove
            </Button>
          )}
          <button type="button" onClick={onClose}>
            {connection ? "Close" : "Cancel"}
          </button>
          <TestButton
            unsaved={unsaved}
            busy={busy}
            onTest={() => void test()}
          />
          <button type="submit" className="primary" disabled={!!busy}>
            {busy === "save" ? "Saving…" : "Save"}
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
  // all reads the source on each of these connections and joins the rows,
  // each marked with its connection (API 17).
  all?: ConnectionRef[],
) {
  const [data, setData] = useState<unknown>(undefined),
    [error, setError] = useState<unknown>(null),
    [failed, setFailed] = useState<string[]>([]),
    [loading, setLoading] = useState(false),
    [at, setAt] = useState<number>();
  const connection = useContext(ConnectionContext),
    bound = useContext(BoundContext),
    refresh = useContext(RefreshContext).at,
    input = { ...args, ...bound },
    key = JSON.stringify(input) + JSON.stringify(all ?? null);
  async function load() {
    if (!source || !enabled) return;
    setLoading(true);
    setError(null);
    try {
      if (all) {
        // At most maxWideConnections are read; the table says so.
        const read = wideTargets(all);
        const answers = await Promise.allSettled(
          read.map((c) => call(plugin.id, source, input, c.id)),
        );
        const rows: Row[] = [],
          missed: string[] = [];
        answers.forEach((a, i) => {
          if (a.status === "rejected") return void missed.push(all[i].name);
          const v = a.value as Row[] | { rows?: unknown } | null;
          const list = Array.isArray(v)
            ? v
            : Array.isArray(v?.rows)
              ? (v.rows as Row[])
              : [];
          for (const r of list)
            rows.push({
              ...r,
              [rowConnection]: all[i].id,
              [rowConnectionName]: all[i].name,
            });
        });
        const first = answers.find((a) => a.status === "rejected");
        if (read.length > 0 && missed.length === read.length && first)
          throw (first as PromiseRejectedResult).reason;
        setFailed(missed);
        setData(rows);
      } else setData(await call(plugin.id, source, input, connection));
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
  return { data, error, failed, loading, at, reload: load };
}

// FrameView shows a page of the connected service (API 25).
function FrameView({ plugin, view }: { plugin: Installed; view: View }) {
  const { data, error } = useSource(plugin, view.source, view.args ?? {});
  // The connection the answer is from: a row of a table across connections
  // may be of another one than the page shows.
  const address = addressOf(
    useContext(AddressContext),
    useContext(ConnectionContext),
    view.address,
  );
  return (
    <FrameSection
      title={view.title ?? plugin.manifest.name}
      name={plugin.manifest.name}
      help={view.help}
      address={address}
      answer={data}
      error={error}
    />
  );
}

// useEvery reads again every so many seconds while the page is in view
// (API 24).
function useEvery(seconds: number | undefined, reload: () => Promise<void>) {
  const latest = useRef(reload);
  latest.current = reload;
  useEffect(() => {
    if (!seconds) return;
    const t = setInterval(
      () => {
        if (!document.hidden) void latest.current();
      },
      Math.max(30, seconds) * 1000,
    );
    return () => clearInterval(t);
  }, [seconds]);
}

// maxWideConnections is the most connections a table across connections
// reads at once (API 17 review), as live search does.
export const maxWideConnections = 10;

// wideTargets are the connections a table across connections reads.
export function wideTargets<T>(all: T[]): T[] {
  return all.slice(0, maxWideConnections);
}

// rowConnection and rowConnectionName mark a row of a table with rows from
// every connection (API 17) with the connection it came from.
const rowConnection = "__wmiConnection",
  rowConnectionName = "__wmiConnectionName";

// useOptions loads optionsFrom choices on the plugin's page: the handler
// gets the detail's bound values and extra input, such as a row action's
// bound row values, for the chosen connection.
function useOptions(
  plugin: Installed,
  extra?: Record<string, unknown>,
  // on overrides the chosen connection, for a row from another (API 17).
  on?: string,
): Options {
  const chosen = useContext(ConnectionContext),
    connection = on || chosen,
    bound = useContext(BoundContext),
    key = JSON.stringify(extra ?? {});
  return useCallback(
    (handler, input) =>
      call(
        plugin.id,
        handler,
        { ...bound, ...extra, ...input },
        connection,
      ) as Promise<{ value: string; label: string }[]>,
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
// A section that requires a capability the connection lacks is left out.
function Section({
  plugin,
  view,
  deepLink,
  onDeepLink,
}: {
  plugin: Installed;
  view: View;
  deepLink?: string;
  onDeepLink?: () => void;
}) {
  const options = useOptions(plugin),
    caps = useContext(CapabilitiesContext);
  if (!allows(caps, view.requires)) return null;
  return (
    <OptionsContext.Provider value={options}>
      <SectionBody
        plugin={plugin}
        view={view}
        deepLink={deepLink}
        onDeepLink={onDeepLink}
      />
    </OptionsContext.Provider>
  );
}

function SectionBody({
  plugin,
  view: v,
  deepLink,
  onDeepLink,
}: {
  plugin: Installed;
  view: View;
  deepLink?: string;
  onDeepLink?: () => void;
}) {
  const connection = useContext(ConnectionContext),
    bound = useContext(BoundContext),
    refresh = useContext(RefreshContext);
  switch (v.type) {
    case "table":
      return (
        <TableView
          plugin={plugin}
          view={v}
          deepLink={deepLink}
          onDeepLink={onDeepLink}
        />
      );
    case "facts":
      return <FactsView plugin={plugin} view={v} />;
    case "chart":
      return <ChartView plugin={plugin} view={v} />;
    case "frame":
      return <FrameView plugin={plugin} view={v} />;
    case "quiet":
      return (
        <QuietTimes
          key={connection}
          plugin={plugin.id}
          connection={connection}
          name={plugin.manifest.name}
          tells={plugin.manifest.host?.includes("servers.read")}
        />
      );
    case "console": {
      const c = plugin.manifest.consoles?.find((c) => c.id === v.console);
      if (!c) return null;
      return (
        <PluginConsole
          plugin={plugin.id}
          console={c.id}
          label={v.title ?? c.label}
          connection={connection}
          args={bound}
        />
      );
    }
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
        <LoadingPlaceholder label="Loading…" />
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

// DetailPage is a detail with page (API 24): the row in place of its table,
// with the row's actions as buttons and the sections in tabs.
function DetailPage({
  plugin,
  view,
  detail,
  row,
  subject,
  notice,
  onRun,
  onClose,
}: {
  plugin: Installed;
  view: View;
  detail: Detail;
  row: Row;
  subject: string;
  notice: ReactNode;
  onRun: (a: Action) => void;
  onClose: () => void;
}) {
  const outer = useContext(BoundContext),
    heading = useRef<HTMLHeadingElement>(null),
    caps = useContext(CapabilitiesContext),
    shown = detail.sections.filter((v) => allows(caps, v.requires)),
    names = [...new Set(shown.map((v) => v.tab ?? "Overview"))],
    [chosen, setTab] = useState(names[0]),
    tab = names.includes(chosen) ? chosen : names[0];
  const bound = useMemo(() => {
    const out: Record<string, unknown> = { ...outer };
    for (const [input, key] of Object.entries(detail.bind ?? {}))
      out[input] = row[key];
    return out;
  }, [outer, detail, JSON.stringify(row)]);
  useEffect(() => heading.current?.focus(), []);
  const sections = (
    <BoundContext.Provider value={bound}>
      <div className="plugin-sections">
        {shown
          .filter((v) => (v.tab ?? "Overview") === tab)
          .map((v, i) => (
            <Section key={tab + i} plugin={plugin} view={v} />
          ))}
      </div>
    </BoundContext.Provider>
  );
  return (
    <div className="plugin-detail-page">
      <button
        type="button"
        className="text-button plugin-back"
        onClick={onClose}
      >
        <ArrowLeft size={16} aria-hidden="true" />
        {view.title ?? "Back"}
      </button>
      <header>
        <div className="plugin-detail-name">
          <h2 ref={heading} tabIndex={-1}>
            {subject}
          </h2>
          {view.card?.text && (
            <p className="muted">{text(row[view.card.text])}</p>
          )}
        </div>
        <CardStatus view={view} row={row} />
        <RowButtons actions={view.actions ?? []} row={row} onRun={onRun} />
      </header>
      {notice}
      {names.length > 1 ? (
        <Tabs
          label={subject}
          tabs={names.map((t) => ({ id: t, label: t }))}
          active={tab}
          onChange={setTab}
        >
          {sections}
        </Tabs>
      ) : (
        sections
      )}
    </div>
  );
}

// CardStatus is a card's state, as its column says it.
function CardStatus({ view, row }: { view: View; row: Row }) {
  const c = view.columns?.find((c) => c.key === view.card?.status);
  return c ? <>{format(c, row[c.key])}</> : null;
}

// offered are a row's actions whose conditions the row meets.
export function offered(actions: Action[], row: Row) {
  return actions.filter((a) =>
    Object.entries(a.when ?? {}).every(([k, v]) => text(row[k]) === v),
  );
}

// RowButtons shows a row's actions as buttons, on a card or its page.
function RowButtons({
  actions,
  row,
  onRun,
}: {
  actions: Action[];
  row: Row;
  onRun: (a: Action) => void;
}) {
  return (
    <>
      {offered(actions, row).map((a) => (
        <button
          key={a.label}
          type="button"
          className={a.danger ? "danger" : undefined}
          onClick={() => onRun(a)}
        >
          {a.label}
        </button>
      ))}
    </>
  );
}

// CardShell holds a table's cards (API 24) in place of a panel: the cards
// are the panels.
function CardShell({
  title,
  meta,
  action,
  children,
}: {
  title: string;
  meta?: ReactNode;
  action?: ReactNode;
  flush?: boolean;
  children: ReactNode;
}) {
  return (
    <section className="plugin-card-shell" aria-label={title}>
      <div className="plugin-card-head">
        <h2>{title}</h2>
        <span className="muted">{meta}</span>
        {action}
      </div>
      {children}
    </section>
  );
}

// Cards draws a table's rows as cards (API 24).
function Cards({
  view,
  rows,
  name,
  onOpen,
  onRun,
}: {
  view: View;
  rows: Row[];
  name: (r: Row) => string;
  onOpen?: (r: Row) => void;
  onRun: (a: Action, r: Row) => void;
}) {
  const card = view.card!,
    apart = [card.title, card.text, card.status];
  return (
    <ul className="plugin-cards">
      {rows.map((r, i) => (
        <li key={text(r[view.key ?? card.title]) || i}>
          <div className="plugin-card-top">
            <div>
              <h3>{text(r[card.title]) || name(r)}</h3>
              {card.text && <p className="muted">{text(r[card.text])}</p>}
            </div>
            <CardStatus view={view} row={r} />
          </div>
          <dl>
            {(view.columns ?? [])
              .filter((c) => !apart.includes(c.key))
              .map((c) => (
                <div key={c.key}>
                  <dt>{c.label}</dt>
                  <dd>{format(c, r[c.key])}</dd>
                </div>
              ))}
          </dl>
          <div className="plugin-card-actions">
            <RowButtons
              actions={view.actions ?? []}
              row={r}
              onRun={(a) => onRun(a, r)}
            />
            {onOpen && (
              <button
                type="button"
                className="plugin-card-open"
                aria-label={`Open ${name(r)}`}
                onClick={() => onOpen(r)}
              >
                Open
                <ChevronRight size={16} aria-hidden="true" />
              </button>
            )}
          </div>
        </li>
      ))}
    </ul>
  );
}

function FactsView({ plugin, view }: { plugin: Installed; view: View }) {
  const s = useSource(plugin, view.source, view.args ?? {});
  useEvery(view.refresh, s.reload);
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
        <LoadingPlaceholder label="Loading…" />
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

// Shown is what a table action or a form returned to show (API 5): text
// with Copy and Download, a secret shown once, or blocks.
type Shown =
  | { kind: "text"; title: string; text: string; name: string }
  | { kind: "secret"; secret: Secret; message?: string }
  | { kind: "blocks"; title: string; blocks: Block[] };

function shownOf(
  result: Row | null,
  title: string,
  name: string,
  blocks: boolean,
): Shown | null {
  const secret = secretOf(result);
  if (secret)
    return {
      kind: "secret",
      secret,
      message: typeof result?.message === "string" ? result.message : undefined,
    };
  if (blocks && Array.isArray(result?.blocks))
    return {
      kind: "blocks",
      title: typeof result?.title === "string" ? result.title : title,
      blocks: result.blocks as Block[],
    };
  if (typeof result?.text === "string")
    return { kind: "text", title, text: result.text, name };
  return null;
}

// ResultDialog shows a result; its blocks' actions call the plugin with
// the section's input, and replace them when they return blocks.
function ResultDialog({
  plugin,
  shown,
  onClose,
}: {
  plugin: Installed;
  shown: Shown;
  onClose: () => void;
}) {
  const connection = useContext(ConnectionContext),
    bound = useContext(BoundContext),
    [current, setCurrent] = useState(shown);
  if (current.kind === "secret")
    return (
      <SecretDialog
        secret={current.secret}
        message={current.message}
        onClose={onClose}
      />
    );
  return (
    <Modal title={current.title} onClose={onClose} wide>
      {current.kind === "text" ? (
        <TextOutput text={current.text} name={current.name} />
      ) : (
        <Blocks
          blocks={current.blocks}
          run={(handler, args) =>
            call(plugin.id, handler, { ...bound, ...args }, connection)
          }
          reload={onClose}
          replace={(title, blocks) =>
            setCurrent({
              kind: "blocks",
              title: title ?? current.title,
              blocks,
            })
          }
        />
      )}
    </Modal>
  );
}

// TableView draws a table section. API 5 lets its source page and search
// the rows (paging and search "server"): the source gets page, pageSize,
// cursor and query and returns { rows, total?, next? }.
function TableView({
  plugin,
  view,
  deepLink,
  onDeepLink,
}: {
  plugin: Installed;
  view: View;
  deepLink?: string;
  onDeepLink?: () => void;
}) {
  const filters = view.filters ?? [],
    paged = view.paging === "server",
    remote = view.search === "server",
    size = view.pageSize ?? 50,
    api5 = plugin.manifest.api >= 5,
    everyConnection = useContext(ConnectionsContext),
    wide = view.connections === "all" && !!plugin.manifest.connection.multiple,
    instanceCount = everyConnection.length;
  const [filterValues, setFilterValues] = useState<Values>(() =>
      initial(filters),
    ),
    [applied, setApplied] = useState<Values>(() => initial(filters)),
    [query, setQuery] = useState(""),
    // asked is the query sent to the source, after typing pauses.
    [asked, setAsked] = useState(""),
    [page, setPage] = useState(1),
    [cursor, setCursor] = useState<unknown>(undefined),
    // earlier holds the rows of pages before a Load more.
    [earlier, setEarlier] = useState<Row[]>([]),
    [shown, setShown] = useState(200),
    [running, setRunning] = useState<{ action: Action; row?: Row } | null>(
      null,
    ),
    [notice, setNotice] = useState<{ tone: Tone; text: string } | null>(null),
    [opened, setOpened] = useState<Row | null>(null),
    [result, setResult] = useState<{ shown: Shown; refresh: boolean } | null>(
      null,
    );
  // A new query or filter starts again at the first page.
  const restart = () => {
    setPage(1);
    setCursor(undefined);
    setEarlier([]);
  };
  useEffect(() => {
    if (!remote || query.trim() === asked) return;
    const t = setTimeout(() => {
      setAsked(query.trim());
      restart();
    }, 300);
    return () => clearTimeout(t);
  }, [query]);
  const ready = !missing(filters, applied);
  const s = useSource(
    plugin,
    view.source,
    {
      ...(view.args ?? {}),
      ...toArgs(filters, applied),
      ...(paged
        ? { page, pageSize: size, ...(cursor !== undefined ? { cursor } : {}) }
        : {}),
      ...(remote && asked ? { query: asked } : {}),
    },
    ready,
    wide ? everyConnection : undefined,
  );
  useEvery(view.refresh, s.reload);
  const data = s.data as
    Row[] | { rows?: unknown; total?: unknown; next?: unknown } | undefined;
  const pageRows = Array.isArray(data)
      ? data
      : Array.isArray(data?.rows)
        ? (data.rows as Row[])
        : [],
    total =
      !Array.isArray(data) && typeof data?.total === "number"
        ? data.total
        : undefined,
    next =
      !Array.isArray(data) && data?.next !== undefined && data?.next !== null
        ? data.next
        : undefined;
  const rows = useMemo(() => [...earlier, ...pageRows], [earlier, s.data]);
  // A table with rows from every connection shows which, second.
  const columns = useMemo(() => {
    const list = view.columns ?? [];
    return wide
      ? [
          ...list.slice(0, 1),
          { key: rowConnectionName, label: "Connection" },
          ...list.slice(1),
        ]
      : list;
  }, [view.columns, wide]);
  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    return q && !remote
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
  const rowOn = (r?: Row) => (r ? text(r[rowConnection]) : "");
  const actionOptions = useOptions(
    plugin,
    running ? actionInput({}, running.action, running.row) : undefined,
    rowOn(running?.row),
  );
  // A deep link opens its row's detail once the rows are read; a row on
  // another page opens with its key alone.
  const linked = useRef("");
  useEffect(() => {
    if (!deepLink) linked.current = "";
    if (
      !deepLink ||
      linked.current === deepLink ||
      !view.detail ||
      s.data === undefined
    )
      return;
    linked.current = deepLink;
    const key = view.key ?? columns[0]?.key ?? "";
    setOpened(
      rows.find((r) => text(r[key]) === deepLink) ?? { [key]: deepLink },
    );
    onDeepLink?.();
  }, [deepLink, s.data]);
  async function run(
    action: Action,
    row: Row | undefined,
    values: Values,
    confirmed = "",
  ) {
    const args = actionInput(bound, action, row);
    Object.assign(args, toArgs(action.fields, values));
    const out = (await call(
      plugin.id,
      action.handler,
      args,
      rowOn(row) || connection,
      confirmed,
    )) as Row | null;
    const file = saveFile(out),
      then = action.then ?? "refresh",
      show = api5
        ? shownOf(
            out,
            action.label,
            `${plugin.id}-${action.handler}.txt`,
            then === "open" || then === "replace",
          )
        : null;
    if (show) setResult({ shown: show, refresh: then !== "none" });
    if (out?.message || file || !show)
      setNotice({
        tone: "good",
        text: String(
          out?.message ??
            (file
              ? `Downloaded ${(out?.file as { name?: string })?.name ?? "the file"}`
              : `${action.label}: done`),
        ),
      });
    // A read action (a download) changes nothing to reload; opened blocks
    // refresh the tab when they close.
    if (
      reads[action.handler]?.mode !== "read" &&
      then !== "none" &&
      show?.kind !== "blocks"
    )
      refresh.bump();
  }
  const tools = splitActions(view.toolbar ?? []);
  async function start(action: Action, row?: Row) {
    setNotice(null);
    // A destructive action always asks, also when its plugin does not.
    if (
      asksNothing(action) &&
      action.danger &&
      !(await confirmDanger(
        action.label,
        row ? subject(row) : plugin.manifest.name,
      ))
    )
      return;
    if (asksNothing(action)) {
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
  const title = view.title ?? "Items",
    pages = total !== undefined ? Math.max(1, Math.ceil(total / size)) : 0,
    count =
      s.data === undefined || s.error
        ? undefined
        : paged
          ? total !== undefined
            ? `${total} ${total === 1 ? "item" : "items"}`
            : `${rows.length} shown`
          : `${visible.length === rows.length ? rows.length : `${visible.length} of ${rows.length}`} ${rows.length === 1 ? "item" : "items"}`;
  const pager =
    !paged || s.data === undefined || s.error ? null : next !== undefined ||
      cursor !== undefined ? (
      <div className="plugin-pager">
        <span className="muted" aria-live="polite">
          {total !== undefined
            ? `${rows.length} of ${total} loaded`
            : next !== undefined
              ? `${rows.length} loaded`
              : `All ${rows.length} loaded`}
        </span>
        {next !== undefined && (
          <button
            type="button"
            disabled={s.loading}
            onClick={() => {
              setEarlier(rows);
              setCursor(next);
              setPage(page + 1);
            }}
          >
            {s.loading ? "Loading…" : "Load More"}
          </button>
        )}
      </div>
    ) : page > 1 || pages > 1 || pageRows.length >= size ? (
      <nav className="plugin-pager" aria-label={`Pages of ${title}`}>
        <button
          type="button"
          disabled={page <= 1 || s.loading}
          onClick={() => setPage(page - 1)}
        >
          <ChevronLeft size={16} aria-hidden="true" />
          Previous
        </button>
        <span aria-live="polite">
          Page {page}
          {pages ? ` of ${pages}` : ""}
        </span>
        <button
          type="button"
          disabled={
            s.loading || (pages ? page >= pages : pageRows.length < size)
          }
          onClick={() => setPage(page + 1)}
        >
          Next
          <ChevronRight size={16} aria-hidden="true" />
        </button>
      </nav>
    ) : null;
  const said = notice && (
    <div className="plugin-notice" role="status">
      <Status tone={notice.tone}>{notice.text}</Status>
    </div>
  );
  const dialogs = (
    <>
      {running && (
        <ActionDialog
          action={running.action}
          subject={running.row ? subject(running.row) : undefined}
          row={running.row}
          options={actionOptions}
          confirmText={confirmWanted(
            running.action,
            actionInput(bound, running.action, running.row),
          )}
          onClose={() => setRunning(null)}
          onRun={(values, confirmed) =>
            run(running.action, running.row, values, confirmed).then(() =>
              setRunning(null),
            )
          }
        />
      )}
      {result && (
        <ResultDialog
          plugin={plugin}
          shown={result.shown}
          onClose={() => {
            if (result.shown.kind === "blocks" && result.refresh)
              refresh.bump();
            setResult(null);
          }}
        />
      )}
    </>
  );
  if (opened && view.detail?.page) {
    // The row as last read, so its state and buttons follow.
    const key = view.key ?? columns[0]?.key ?? "";
    const row = rows.find((r) => text(r[key]) === text(opened[key])) ?? opened;
    return (
      <ConnectionContext.Provider value={rowOn(opened) || connection}>
        <DetailPage
          plugin={plugin}
          view={view}
          detail={view.detail}
          row={row}
          subject={subject(row)}
          notice={said}
          onRun={(a) => void start(a, row)}
          onClose={() => {
            setOpened(null);
            setNotice(null);
          }}
        />
        {dialogs}
      </ConnectionContext.Provider>
    );
  }
  const Shell = view.card ? CardShell : Panel;
  return (
    <Shell
      title={title}
      flush
      meta={count}
      action={
        <div className="plugin-table-tools">
          {tools.routine.map((a) => (
            <button key={a.label} type="button" onClick={() => start(a)}>
              {a.label}
            </button>
          ))}
          <button
            type="button"
            className="icon-button"
            aria-label={`Refresh ${title}`}
            onClick={() => void s.reload()}
            disabled={s.loading || !ready}
          >
            <RefreshCw size={16} aria-hidden="true" />
          </button>
          {tools.danger.length > 0 && (
            <DangerGroup>
              {tools.danger.map((a) => (
                <button
                  key={a.label}
                  type="button"
                  className="danger"
                  onClick={() => start(a)}
                >
                  {a.label}
                </button>
              ))}
            </DangerGroup>
          )}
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
                restart();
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
              <span className="sr-only">Search {title}</span>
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
      {said}
      {wide && instanceCount > maxWideConnections && (
        <div className="plugin-notice" role="status">
          <Status tone="neutral">
            {`Rows from the first ${maxWideConnections} of ${instanceCount} connections are shown. Choose a connection at the top to see the others.`}
          </Status>
        </div>
      )}
      {wide && s.failed.length > 0 && !s.error && (
        <div className="plugin-notice" role="status">
          <Status tone="warn">
            {"Rows from " +
              s.failed.join(", ") +
              " could not be read, so they are missing here."}
          </Status>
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
        <LoadingPlaceholder label="Loading…" />
      ) : rows.length === 0 ? (
        <p className="plugin-empty">
          {remote && asked
            ? `Nothing matches “${asked}”.`
            : (view.empty ?? "Nothing here yet.")}
        </p>
      ) : visible.length === 0 ? (
        <p className="plugin-empty">Nothing matches “{query}”.</p>
      ) : view.card ? (
        <Cards
          view={view}
          rows={visible}
          name={subject}
          onOpen={view.detail ? setOpened : undefined}
          onRun={(a, r) => void start(a, r)}
        />
      ) : (
        <div
          className="table-scroll"
          tabIndex={0}
          aria-busy={s.loading || undefined}
        >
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
              {visible.slice(0, paged ? undefined : shown).map((r, i) => {
                const available = offered(rowActions, r);
                return (
                  <tr
                    key={
                      (text(r[view.key ?? ""]) || i) +
                      (wide ? "@" + rowOn(r) : "")
                    }
                  >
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
          {!paged && visible.length > shown && (
            <p className="plugin-more">
              <button type="button" onClick={() => setShown(shown + 200)}>
                Show 200 More of {visible.length - shown}
              </button>
            </p>
          )}
        </div>
      )}
      {pager}
      {dialogs}
      {opened && view.detail && !view.detail.page && (
        <ConnectionContext.Provider value={rowOn(opened) || connection}>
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
        </ConnectionContext.Provider>
      )}
    </Shell>
  );
}

// FormView draws a form section. API 5 can start it from a read handler
// (values), mark it dangerous and confirm it, and show a secret or blocks
// it returns.
function FormView({ plugin, view }: { plugin: Installed; view: View }) {
  const fields = view.fields ?? [],
    connection = useContext(ConnectionContext),
    bound = useContext(BoundContext),
    refresh = useContext(RefreshContext),
    api5 = plugin.manifest.api >= 5;
  const [values, setValues] = useState<Values>(() => initial(fields)),
    [started, setStarted] = useState(!view.values),
    [startError, setStartError] = useState<unknown>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState<unknown>(null),
    [result, setResult] = useState<Row | null>(null),
    [opened, setOpened] = useState<Shown | null>(null),
    [confirming, setConfirming] = useState(false);
  async function readValues() {
    if (!view.values) return;
    setStartError(null);
    try {
      const r = await call(
        plugin.id,
        view.values,
        { ...(view.args ?? {}), ...bound },
        connection,
      );
      setValues(
        initial(
          fields,
          r && typeof r === "object" ? (r as Record<string, unknown>) : {},
        ),
      );
      setStarted(true);
    } catch (e) {
      setStartError(e);
    }
  }
  useEffect(() => {
    void readValues();
  }, [plugin.id, view.values, connection, JSON.stringify(bound)]);
  function submit(e: FormEvent) {
    e.preventDefault();
    const gap = problem(fields, values);
    if (gap) return setError(new Error(gap));
    if (view.confirm) return setConfirming(true);
    void send();
  }
  async function send() {
    setConfirming(false);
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
      // Text stays in the form, as before API 5; secrets and blocks open.
      const show = api5 ? shownOf(out, view.title ?? "Result", "", true) : null;
      if (show && show.kind !== "text") setOpened(show);
      setResult(out);
      if (plugin.manifest.handlers[view.handler!]?.mode !== "read") {
        if (view.values) await readValues();
        else setValues(initial(fields));
        refresh.bump();
      }
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  const out = result?.text !== undefined ? String(result.text) : null,
    submitLabel = view.submit ?? "Submit";
  return (
    <Panel
      title={view.title ?? "Form"}
      className={view.danger ? "plugin-danger-form" : undefined}
    >
      <form className="plugin-form" onSubmit={submit}>
        {view.help && <p className="muted">{view.help}</p>}
        {startError !== null ? (
          <Failure error={startError} onRetry={() => void readValues()} />
        ) : !started ? (
          <LoadingPlaceholder label="Loading…" />
        ) : (
          <FieldInputs fields={fields} values={values} onChange={setValues} />
        )}
        <div>
          <button
            type="submit"
            className={view.danger ? "danger" : undefined}
            disabled={busy || !started}
          >
            {busy ? "Working…" : submitLabel}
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
          <TextOutput
            text={out}
            name={`${plugin.id}-${view.handler}.csv`}
            type="text/csv"
          />
        )}
      </form>
      {confirming && (
        <Modal
          title={view.title ? `${submitLabel}: ${view.title}` : submitLabel}
          onClose={() => setConfirming(false)}
        >
          <div className="plugin-action">
            <p>{view.confirm}</p>
            <div className="plugin-dialog-actions">
              <button type="button" onClick={() => setConfirming(false)}>
                Cancel
              </button>
              <button
                type="button"
                className={view.danger ? "danger" : "primary"}
                onClick={() => void send()}
              >
                {submitLabel}
              </button>
            </div>
          </div>
        </Modal>
      )}
      {opened && (
        <ResultDialog
          plugin={plugin}
          shown={opened}
          onClose={() => {
            if (opened.kind === "blocks") refresh.bump();
            setOpened(null);
          }}
        />
      )}
    </Panel>
  );
}

// GuardedConfirm asks for the connection's name before a change to fields
// that steer guarded actions (plugin API 15) is saved.
function GuardedConfirm({
  id,
  name,
  fields,
  value,
  onChange,
}: {
  id: string;
  name: string;
  fields: string[];
  value: string;
  onChange: (v: string) => void;
}) {
  return (
    <div className="field">
      <label htmlFor={id}>Type the Connection Name to Confirm</label>
      <input
        id={id}
        value={value}
        autoComplete="off"
        required
        onChange={(e) => onChange(e.target.value)}
      />
      <p className="help-text muted small">
        {fields.join(", ")} decide what guarded actions send, so changing{" "}
        {fields.length === 1 ? "it" : "them"} needs {name} typed and a recent
        sign-in. Save the change on its own, without other settings or a new
        name. When one of those actions needs an approval, the change waits for
        another administrator.
      </p>
    </div>
  );
}
