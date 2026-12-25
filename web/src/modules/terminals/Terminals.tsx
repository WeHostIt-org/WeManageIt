import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useState,
  type CSSProperties,
  type FormEvent,
} from "react";
import {
  KeyRound,
  Plus,
  RotateCcw,
  Settings2,
  SquareTerminal,
  X,
} from "lucide-react";
import {
  api,
  message,
  type Container,
  type Environment,
  type TerminalRequest,
} from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { usePane } from "../../lib/panes";
import Splitter from "../../components/Splitter";
// Asking for access when an access policy refuses a terminal (Remote Access).
const AccessAsk = lazy(() => import("../remote/AccessAsk"));
import type { ConnectionState } from "./TerminalView";
import { SSHLogins, type MySSHLogins } from "./SSHLogins";
import { useLive } from "../../lib/live";
import { AgentServerProvider } from "../../components/AgentOptionBlock";
import { parseBlock } from "../agents/agentOptions";
import {
  connectAsAllows,
  type TeleportLogins,
  type TeleportServerAccess,
} from "../teleport/types";
import { poll } from "../../lib/poll";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

const TerminalView = lazy(() => import("./TerminalView"));

type Session = {
  id: string;
  name: string;
  environmentId: string;
  environment: string;
  target: "server" | "container";
  container?: string;
  shell: string;
  // via teleport: a Teleport terminal as login; otherwise login is the
  // Unix user of an SSH Login terminal.
  via?: "teleport";
  login?: string;
  as?: "user" | "wemanageit";
  owner: string;
  state: "starting" | "running" | "exited";
  exitCode: number | null;
  attached: number;
  createdAt: string;
  // recorded: Remote Access records this session (docs/REMOTE-ACCESS.md).
  recorded?: boolean;
  // graphical: an RDP or VNC desktop, shown only in the tab that opened it.
  graphical?: "rdp" | "vnc";
};
type TerminalSettings = {
  serverEnabled: boolean;
  containerEnabled: boolean;
  defaultShell: string;
  idleMinutes: number;
};
const tone = (s: Session["state"]) =>
  s === "running" ? "good" : s === "exited" ? "neutral" : "warn";

export default function Terminals({
  environments,
  request,
  onRequestHandled,
}: {
  environments: Environment[];
  request: TerminalRequest | null;
  onRequestHandled: () => void;
}) {
  const [listSize, setListSize] = usePane("terminals/sessions", 14);
  const [sessions, setSessions] = useState<Session[]>([]),
    [selected, setSelected] = useState(""),
    [error, setError] = useState(""),
    // The Server's connection a refused terminal may be asked for.
    [requestable, setRequestable] = useState(""),
    [asking, setAsking] = useState(false),
    [creating, setCreating] = useState(false),
    [editing, setEditing] = useState(false),
    [settings, setSettings] = useState<TerminalSettings | null>(null),
    [connection, setConnection] = useState<{
      state: ConnectionState;
      detail?: string;
    }>({ state: "connecting" }),
    [attempt, setAttempt] = useState(0),
    [confirmClose, setConfirmClose] = useState(false),
    [rules, setRules] = useState(false);
  async function load() {
    try {
      const list = await api<Session[]>("/terminals");
      setSessions(list);
      setSelected((old) =>
        list.some((s) => s.id === old) ? old : list[0]?.id || "",
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function open(body: TerminalRequest & { shell?: string }) {
    try {
      const s = await api<Session>("/terminals", "POST", body);
      setSessions((list) => [...list, s]);
      setSelected(s.id);
      setAttempt((n) => n + 1);
      setError("");
      setRequestable("");
      return true;
    } catch (e) {
      setError(message(e));
      setRequestable(
        (e as { body?: { requestConnection?: string } }).body
          ?.requestConnection ?? "",
      );
      return false;
    }
  }
  useEffect(() => {
    void load();
    void api<TerminalSettings>("/terminals/settings")
      .then(setSettings)
      .catch(() => undefined);
    return poll(load, 5000);
  }, []);
  useEffect(() => {
    if (!request) return;
    onRequestHandled();
    void open(request);
  }, [request]);
  const current = sessions.find((s) => s.id === selected);
  async function close() {
    if (!current) return;
    try {
      await api("/terminals/" + current.id, "DELETE");
      setConfirmClose(false);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section>
      <SectionTitle
        helpDoc="terminals"
        eyebrow="HANDS ON"
        title="Terminals"
        description="Shells on your Servers and in containers. Sessions keep running when you close the tab."
        action={
          <div className="toolbar">
            <button onClick={() => setRules(true)}>
              <KeyRound size={16} />
              SSH Logins
            </button>
            <button onClick={() => setEditing(true)}>
              <Settings2 size={16} />
              Terminal Settings
            </button>
            <button className="primary" onClick={() => setCreating(true)}>
              <Plus size={18} />
              New Terminal
            </button>
          </div>
        }
      />
      <ErrorBox error={error} />
      {error && requestable && (
        <p className="help-text">
          An access policy holds terminals on this Server.{" "}
          <button type="button" onClick={() => setAsking(true)}>
            Request Access
          </button>
        </p>
      )}
      {asking && requestable && (
        <Suspense fallback={null}>
          <AccessAsk
            connection={{ id: requestable, name: "This Server" }}
            breakGlass={false}
            onClose={() => setAsking(false)}
            onDone={(text) => {
              setAsking(false);
              setRequestable("");
              setError(text);
            }}
          />
        </Suspense>
      )}
      <div
        className="terminals-layout pane-split"
        style={{ "--side": listSize + "%" } as CSSProperties}
      >
        <aside className="actions-list" aria-label="Terminal sessions">
          {sessions.length === 0 && <p className="muted">No open terminals.</p>}
          {sessions.map((s) => (
            <button
              key={s.id}
              className={s.id === selected ? "active" : ""}
              onClick={() => {
                setSelected(s.id);
                setAttempt((n) => n + 1);
              }}
            >
              <strong>{s.name}</strong>
              <small>
                {s.target !== "server"
                  ? "Container " + s.container
                  : s.via === "teleport"
                    ? "Teleport " + s.login
                    : s.login
                      ? "SSH Login as " + s.login
                      : "Server"}{" "}
                · {s.environment}
              </small>
              <small>
                {s.owner} · {s.attached} attached
              </small>
              <Badge tone={tone(s.state)}>
                {s.state === "exited" ? `exited ${s.exitCode ?? ""}` : s.state}
              </Badge>
              {s.recorded && <Badge tone="warn">Recorded</Badge>}
              {s.graphical && (
                <Badge tone="neutral">
                  Desktop {s.graphical.toUpperCase()}
                </Badge>
              )}
            </button>
          ))}
        </aside>
        <Splitter
          label="Resize the session list"
          orientation="vertical"
          value={listSize}
          min={8}
          max={35}
          floor={200}
          grow={1}
          onChange={setListSize}
        />
        {!current ? (
          <Empty
            title="Open a Terminal"
            action={
              <button className="primary" onClick={() => setCreating(true)}>
                <SquareTerminal size={16} />
                New Terminal
              </button>
            }
          >
            No terminal is selected.
          </Empty>
        ) : (
          <div className="panel terminal-panel">
            <div className="terminal-toolbar">
              <div>
                <strong>{current.name}</strong>
                <small>
                  {current.target !== "server"
                    ? "Container " + current.container
                    : current.via === "teleport"
                      ? `Teleport · ${current.login}${current.as === "wemanageit" ? " as WeManageIt" : ""}`
                      : current.login
                        ? "SSH Login as " + current.login
                        : "Host shell"}{" "}
                  · {current.environment}
                  {!current.login && " · " + current.shell}
                </small>
              </div>
              <span className="terminal-status" role="status">
                {connection.state === "connected" && "Connected"}
                {connection.state === "connecting" && "Connecting…"}
                {connection.state === "ended" && "Session ended"}
                {connection.state === "closed" &&
                  (connection.detail || "Disconnected")}
              </span>
              {connection.state === "closed" && (
                <button onClick={() => setAttempt((n) => n + 1)}>
                  <RotateCcw size={16} />
                  Reconnect
                </button>
              )}
              <button className="danger" onClick={() => setConfirmClose(true)}>
                <X size={16} />
                {current.state === "exited" ? "Remove" : "Close Terminal"}
              </button>
            </div>
            {connection.state === "closed" && parseBlock(connection.detail) && (
              <AgentServerProvider
                id={current.environmentId}
                name={current.environment}
              >
                <ErrorBox error={connection.detail ?? ""} />
              </AgentServerProvider>
            )}
            {current.graphical ? (
              <p className="help-text">
                This is an {current.graphical.toUpperCase()} desktop opened from
                Remote Connections. A desktop shows only in the tab that opened
                it and cannot be attached here; Close Terminal ends its session.
              </p>
            ) : (
              <Suspense
                fallback={
                  <div className="terminal-host loading">Loading terminal…</div>
                }
              >
                <TerminalView
                  key={current.id}
                  id={current.id}
                  attempt={attempt}
                  onState={(state, detail) => {
                    setConnection({ state, detail });
                    if (state === "connected" || state === "ended") void load();
                  }}
                />
              </Suspense>
            )}
            <p className="muted terminal-hint">
              Closing this page detaches. The session ends after{" "}
              {settings ? settings.idleMinutes : "the configured"} idle minutes
              with nobody attached, or when Core restarts.
            </p>
          </div>
        )}
      </div>
      {creating && (
        <NewTerminal
          environments={environments}
          settings={settings}
          onClose={() => setCreating(false)}
          onOpen={async (body) => {
            if (await open(body)) setCreating(false);
          }}
        />
      )}
      {rules && <SSHLogins onClose={() => setRules(false)} />}
      {editing && settings && (
        <SettingsDialog
          settings={settings}
          onClose={() => setEditing(false)}
          onSaved={(s) => {
            setSettings(s);
            setEditing(false);
            void load();
          }}
        />
      )}
      {confirmClose && current && (
        <Modal
          title={"Close " + current.name}
          onClose={() => setConfirmClose(false)}
        >
          <p>
            {current.state === "exited"
              ? "This removes the ended session and its output."
              : "This hangs up the shell for everyone attached. Programs started from it receive a hangup signal."}
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirmClose(false)}>Cancel</button>
            <button className="danger" onClick={() => void close()}>
              Close Terminal
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}

function NewTerminal({
  environments,
  settings,
  onClose,
  onOpen,
}: {
  environments: Environment[];
  settings: TerminalSettings | null;
  onClose: () => void;
  onOpen: (body: TerminalRequest & { shell?: string }) => Promise<void>;
}) {
  const [environmentId, setEnvironmentId] = useState(environments[0]?.id || ""),
    [target, setTarget] = useState<"server" | "container" | "teleport">(
      "container",
    ),
    [teleport, setTeleport] = useState<TeleportServerAccess | null>(null),
    [as, setAs] = useState<"user" | "wemanageit">("user"),
    [logins, setLogins] = useState<TeleportLogins | null>(null),
    [loginError, setLoginError] = useState(""),
    [login, setLogin] = useState(""),
    [container, setContainer] = useState(""),
    [name, setName] = useState(""),
    [shell, setShell] = useState(""),
    [containers, setContainers] = useState<Container[]>([]),
    [busy, setBusy] = useState(false),
    [ssh, setSSH] = useState<MySSHLogins | null>(null),
    [sshLogin, setSSHLogin] = useState("");
  const env = environments.find((e) => e.id === environmentId);
  const agent = env?.endpoint.startsWith("agent://");
  // SSH Logins this person may use on the Server (step-ca add-on).
  const loadSSH = useCallback(async () => {
    if (!agent || !environmentId) {
      setSSH(null);
      return;
    }
    try {
      setSSH(
        await api<MySSHLogins>(
          "/ssh-logins/mine?server=" + encodeURIComponent(environmentId),
        ),
      );
    } catch {
      setSSH(null);
    }
  }, [agent, environmentId]);
  useEffect(() => void loadSSH(), [loadSSH]);
  useLive(
    ["api:/ssh-logins", "api:/servers/" + environmentId + "/ssh"],
    loadSSH,
  );
  const sshLogins =
    ssh?.enabled && ssh.ready ? ssh.logins.map((l) => l.login) : [];
  const sshOnly = !!ssh?.requireSsh;
  const chosen = target === "server" ? sshLogin : "";
  useEffect(() => {
    setContainers([]);
    setSSHLogin("");
    if (!environmentId) return;
    api<Container[]>("/environments/" + environmentId + "/containers")
      .then((list) => setContainers(list.filter((c) => c.State === "running")))
      .catch(() => undefined);
  }, [environmentId]);
  // Teleport Terminals: the connections that reach this Server, and the
  // logins Teleport allows the chosen identity there.
  const loadTeleport = useCallback(async () => {
    if (!environmentId) return setTeleport(null);
    try {
      setTeleport(
        await api<TeleportServerAccess>(
          "/servers/" + environmentId + "/teleport",
        ),
      );
    } catch {
      setTeleport(null);
    }
  }, [environmentId]);
  useEffect(() => {
    void loadTeleport();
  }, [loadTeleport]);
  useLive(
    environmentId
      ? [
          "api:/servers/" + environmentId + "/teleport",
          "api:/teleport/connections",
        ]
      : [],
    loadTeleport,
  );
  const option = teleport?.terminals[0];
  useEffect(() => {
    if (option && !connectAsAllows(option.connectAs, as))
      setAs(option.connectAs === "wemanageit" ? "wemanageit" : "user");
  }, [option, as]);
  useEffect(() => {
    setLogins(null);
    setLoginError("");
    if (target !== "teleport" || !option) return;
    let live = true;
    api<TeleportLogins>(
      "/servers/" + environmentId + "/teleport/logins?as=" + as,
    )
      .then((l) => {
        if (!live) return;
        setLogins(l);
        setLogin((cur) => (l.logins.includes(cur) ? cur : l.logins[0] || ""));
      })
      .catch((e) => live && setLoginError(message(e)));
    return () => {
      live = false;
    };
  }, [target, option, environmentId, as]);
  useEffect(() => {
    if (target === "teleport" && !option) setTarget("container");
  }, [target, option]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    await onOpen(
      target === "teleport"
        ? { environmentId, target: "server", via: "teleport", login, as, name }
        : {
            environmentId,
            target,
            container,
            name,
            shell,
            login: chosen || undefined,
          },
    );
    setBusy(false);
  }
  return (
    <Modal title="New Terminal" onClose={onClose}>
      <form onSubmit={submit}>
        <Field label="Environment">
          <select
            value={environmentId}
            onChange={(e) => setEnvironmentId(e.target.value)}
          >
            {environments.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
        <fieldset className="terminal-choice">
          <legend>Open a shell</legend>
          <label>
            <input
              type="radio"
              checked={target === "container"}
              disabled={settings?.containerEnabled === false}
              onChange={() => setTarget("container")}
            />
            Inside a container
          </label>
          <label>
            <input
              type="radio"
              checked={target === "server"}
              disabled={!agent || settings?.serverEnabled === false}
              onChange={() => setTarget("server")}
            />
            On the Server
          </label>
          <label>
            <input
              type="radio"
              checked={target === "teleport"}
              disabled={!option}
              onChange={() => setTarget("teleport")}
            />
            On the Server, Through Teleport
          </label>
        </fieldset>
        {!agent && target !== "teleport" && (
          <p className="muted">
            Server shells need an agent-managed Server started with{" "}
            <code>-terminal</code>.
          </p>
        )}
        {target === "server" && (sshLogins.length > 0 || sshOnly) && (
          <Field
            helpDoc="terminals"
            label="Log In As"
            hint={
              sshOnly
                ? "This Server allows only SSH Logins."
                : "An SSH Login logs in to the Server's sshd as this user with a certificate that lasts 5 minutes. A host shell runs as the agent's user."
            }
          >
            <select
              value={chosen}
              required={sshOnly}
              onChange={(e) => setSSHLogin(e.target.value)}
            >
              {sshOnly ? (
                <option value="">Choose a login</option>
              ) : (
                <option value="">Host shell (agent)</option>
              )}
              {sshLogins.map((l) => (
                <option key={l} value={l}>
                  SSH Login as {l}
                </option>
              ))}
            </select>
          </Field>
        )}
        {target === "container" && (
          <Field label="Container">
            <select
              value={container}
              required
              onChange={(e) => setContainer(e.target.value)}
            >
              <option value="">Choose a running container</option>
              {containers.map((c) => {
                const n = c.Names?.[0]?.replace(/^\//, "") || c.Id.slice(0, 12);
                return (
                  <option key={c.Id} value={n}>
                    {n} ({c.Image})
                  </option>
                );
              })}
            </select>
          </Field>
        )}
        {target === "teleport" && option && (
          <>
            {option.connectAs === "both" && (
              <Field
                helpDoc="terminals"
                label="Connect as"
                hint="As yourself, Teleport's roles and recordings name you."
              >
                <select
                  value={as}
                  onChange={(e) =>
                    setAs(e.target.value as "user" | "wemanageit")
                  }
                >
                  <option value="user">As the Signed-In User</option>
                  <option value="wemanageit">As WeManageIt</option>
                </select>
              </Field>
            )}
            <Field
              label="Login"
              keepHint
              hint={
                logins
                  ? `Logins Teleport ${option.name} allows ${logins.user} on ${logins.node}.`
                  : "Asking Teleport…"
              }
            >
              <select
                value={login}
                required
                disabled={!logins?.logins.length}
                onChange={(e) => setLogin(e.target.value)}
              >
                {logins?.logins.length === 0 && (
                  <option value="">No logins allowed</option>
                )}
                {logins?.logins.map((l) => (
                  <option key={l} value={l}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            {loginError && <ErrorBox error={loginError} />}
          </>
        )}
        <Field
          label="Name"
          hint="Optional; defaults to the Server or container."
        >
          <input
            value={name}
            maxLength={80}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        {!chosen && (
          <Field
            helpDoc="terminals"
            label="Shell"
            hint={
              "Optional path such as /bin/bash. Default: " +
              (settings?.defaultShell || "bash when available, otherwise sh")
            }
          >
            <input
              value={shell}
              disabled={target === "teleport"}
              onChange={(e) => setShell(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={
              busy || !environmentId || (target === "teleport" && !login)
            }
          >
            <SquareTerminal size={16} />
            Open Terminal
          </button>
        </div>
      </form>
    </Modal>
  );
}

function SettingsDialog({
  settings,
  onClose,
  onSaved,
}: {
  settings: TerminalSettings;
  onClose: () => void;
  onSaved: (s: TerminalSettings) => void;
}) {
  const [draft, setDraft] = useState(settings),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      onSaved(await api<TerminalSettings>("/terminals/settings", "PUT", draft));
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Terminal Settings" onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <SettingScope scope="instance" value={draft} saved={settings} />
        <label className="check">
          <input
            type="checkbox"
            checked={draft.serverEnabled}
            onChange={(e) =>
              setDraft({ ...draft, serverEnabled: e.target.checked })
            }
          />
          Allow Server terminals
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={draft.containerEnabled}
            onChange={(e) =>
              setDraft({ ...draft, containerEnabled: e.target.checked })
            }
          />
          Allow container terminals
        </label>
        <p className="muted">
          Turning a kind of terminal off closes the open ones.
        </p>
        <HelpTip doc="terminals" className="muted">
          Server shells also need the agent's <code>-terminal</code> switch.
        </HelpTip>
        <Field
          helpDoc="terminals"
          label="Default shell"
          hint="Path without arguments. Empty uses bash when available, otherwise sh."
        >
          <input
            value={draft.defaultShell}
            onChange={(e) =>
              setDraft({ ...draft, defaultShell: e.target.value })
            }
          />
        </Field>
        <Field
          helpDoc="terminals"
          label="Idle timeout (minutes)"
          hint="Sessions with nobody attached and no activity are closed after this long."
        >
          <input
            type="number"
            min={5}
            max={10080}
            value={draft.idleMinutes}
            onChange={(e) =>
              setDraft({ ...draft, idleMinutes: Number(e.target.value) })
            }
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Save Settings</button>
        </div>
      </form>
    </Modal>
  );
}
