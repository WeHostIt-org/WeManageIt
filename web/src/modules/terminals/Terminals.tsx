import { lazy, Suspense, useEffect, useState, type FormEvent } from "react";
import { Plus, RotateCcw, Settings2, SquareTerminal, X } from "lucide-react";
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
import type { ConnectionState } from "./TerminalView";

const TerminalView = lazy(() => import("./TerminalView"));

type Session = {
  id: string;
  name: string;
  environmentId: string;
  environment: string;
  target: "server" | "container";
  container?: string;
  shell: string;
  owner: string;
  state: "starting" | "running" | "exited";
  exitCode: number | null;
  attached: number;
  createdAt: string;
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
  const [sessions, setSessions] = useState<Session[]>([]),
    [selected, setSelected] = useState(""),
    [error, setError] = useState(""),
    [creating, setCreating] = useState(false),
    [editing, setEditing] = useState(false),
    [settings, setSettings] = useState<TerminalSettings | null>(null),
    [connection, setConnection] = useState<{
      state: ConnectionState;
      detail?: string;
    }>({ state: "connecting" }),
    [attempt, setAttempt] = useState(0),
    [confirmClose, setConfirmClose] = useState(false);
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
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    }
  }
  useEffect(() => {
    void load();
    void api<TerminalSettings>("/terminals/settings")
      .then(setSettings)
      .catch(() => undefined);
    const timer = setInterval(load, 5000);
    return () => clearInterval(timer);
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
        eyebrow="HANDS ON"
        title="Terminals"
        description="Shells on your Servers and inside containers. Sessions keep running when you close the tab, and other administrators can join them."
        action={
          <div className="toolbar">
            <button onClick={() => setEditing(true)}>
              <Settings2 size={16} />
              Terminal settings
            </button>
            <button className="primary" onClick={() => setCreating(true)}>
              <Plus size={18} />
              New terminal
            </button>
          </div>
        }
      />
      <ErrorBox error={error} />
      <div className="terminals-layout">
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
                {s.target === "server" ? "Server" : "Container " + s.container}{" "}
                · {s.environment}
              </small>
              <small>
                {s.owner} · {s.attached} attached
              </small>
              <Badge tone={tone(s.state)}>
                {s.state === "exited" ? `exited ${s.exitCode ?? ""}` : s.state}
              </Badge>
            </button>
          ))}
        </aside>
        {!current ? (
          <Empty
            title="Open a terminal"
            action={
              <button className="primary" onClick={() => setCreating(true)}>
                <SquareTerminal size={16} />
                New terminal
              </button>
            }
          >
            Start a host shell on an agent-managed Server, or a shell inside any
            running container. You can also open one from Containers or a
            Stack's services.
          </Empty>
        ) : (
          <div className="panel terminal-panel">
            <div className="terminal-toolbar">
              <div>
                <strong>{current.name}</strong>
                <small>
                  {current.target === "server"
                    ? "Host shell"
                    : "Container " + current.container}{" "}
                  · {current.environment} · {current.shell}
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
                {current.state === "exited" ? "Remove" : "Close terminal"}
              </button>
            </div>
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
            <p className="muted terminal-hint">
              Closing this page detaches; the session keeps running until it is
              closed, exits or stays idle for{" "}
              {settings ? settings.idleMinutes : "the configured"} minutes with
              nobody attached. Core restarts end all sessions.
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
              Close terminal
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
    [target, setTarget] = useState<"server" | "container">("container"),
    [container, setContainer] = useState(""),
    [name, setName] = useState(""),
    [shell, setShell] = useState(""),
    [containers, setContainers] = useState<Container[]>([]),
    [busy, setBusy] = useState(false);
  const env = environments.find((e) => e.id === environmentId);
  const agent = env?.endpoint.startsWith("agent://");
  useEffect(() => {
    setContainers([]);
    if (!environmentId) return;
    api<Container[]>("/environments/" + environmentId + "/containers")
      .then((list) => setContainers(list.filter((c) => c.State === "running")))
      .catch(() => undefined);
  }, [environmentId]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    await onOpen({ environmentId, target, container, name, shell });
    setBusy(false);
  }
  return (
    <Modal title="New terminal" onClose={onClose}>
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
        </fieldset>
        {!agent && (
          <p className="muted">
            Server shells need an agent-managed Server started with{" "}
            <code>-terminal</code>.
          </p>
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
        <Field
          label="Shell"
          hint={
            "Optional path such as /bin/bash. Default: " +
            (settings?.defaultShell || "bash when available, otherwise sh")
          }
        >
          <input value={shell} onChange={(e) => setShell(e.target.value)} />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !environmentId}>
            <SquareTerminal size={16} />
            Open terminal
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
    <Modal title="Terminal settings" onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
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
          Turning a kind of terminal off closes the open ones. Server shells
          also need the agent's <code>-terminal</code> switch.
        </p>
        <Field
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
          <button className="primary">Save settings</button>
        </div>
      </form>
    </Modal>
  );
}
