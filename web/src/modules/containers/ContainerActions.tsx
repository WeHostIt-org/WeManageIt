import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  ArrowRightLeft,
  Code2,
  Eye,
  Globe,
  MoreHorizontal,
  Pause,
  Pencil,
  Play,
  RotateCw,
  ScrollText,
  Square,
  SquareTerminal,
  Terminal,
  Trash2,
} from "lucide-react";
import ContainerEditor, { type Definition } from "./ContainerEditor";
import LogViewer from "./LogViewer";
import MoveDialog from "../moves/MoveDialog";
import { JobDialog, type Job } from "../jobs/Executions";
import { WorkloadAccess } from "../pangolin/WorkloadAccess";
import {
  allows,
  api,
  message,
  type Environment,
  type Settings,
  type TerminalRequest,
  type User,
} from "../../lib/api";
import { Field, Modal } from "../../components/ui";

// Target is the one container these actions act on.
export type ActionTarget = {
  id: string;
  name: string;
  state: string;
  project?: string;
};

// What each lifecycle action does, so confirmations explain the impact.
const impact: Record<string, string> = {
  stop: "Stops the running processes. The container, its writable layer and its volumes stay; start it again to resume.",
  restart:
    "Stops and starts the same container. Its configuration and image are unchanged; connections drop briefly.",
  pause: "Freezes its processes without stopping them. Unpause to continue.",
  start: "Starts the existing container with its current configuration.",
  unpause: "Resumes the frozen processes.",
  remove:
    "Deletes the container and its writable layer. Named volumes and bind-mounted data are preserved. This cannot be undone.",
};

// ContainerActions offers every action on one container with its dialogs.
// "row" keeps routine actions visible and the rest under More; "header"
// does the same for a container's own page.
export default function ContainerActions({
  target,
  environment,
  environments,
  user,
  settings,
  variant,
  onTerminal,
  onChanged,
  onLogs,
}: {
  target: ActionTarget;
  environment: string;
  environments: Environment[];
  user: User;
  settings: Settings;
  variant: "row" | "header";
  onTerminal: (request: TerminalRequest) => void;
  onChanged: () => void;
  // onLogs replaces the logs dialog, for a page with its own Logs tab.
  onLogs?: () => void;
}) {
  const [confirm, setConfirm] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [jobId, setJobId] = useState(""),
    [logs, setLogs] = useState(false),
    [command, setCommand] = useState(false),
    [run, setRun] = useState({
      command: "",
      shell: true,
      user: "",
      workdir: "",
    }),
    [inspect, setInspect] = useState<{
      text: string;
      revealed: boolean;
    } | null>(null),
    [editing, setEditing] = useState<Definition | null>(null),
    [access, setAccess] = useState(false),
    [moving, setMoving] = useState(false),
    [menu, setMenu] = useState<{
      top: number;
      right: number;
      up: boolean;
    } | null>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  function place(button: HTMLButtonElement) {
    const r = button.getBoundingClientRect();
    // Open upwards near the bottom of the window.
    const up = r.bottom > window.innerHeight * 0.6;
    setMenu({
      top: up ? r.top - 6 : r.bottom + 6,
      right: window.innerWidth - r.right,
      up,
    });
  }
  function toggle(button: HTMLButtonElement) {
    if (menu) setMenu(null);
    else place(button);
  }
  const admin = user.role === "admin",
    operator = user.role !== "viewer",
    running = target.state === "running",
    canLogs = allows(user.role, settings.logsRole ?? "operator"),
    canInspect = allows(user.role, settings.inspectRole ?? "admin"),
    canReveal = admin && !settings.maskEnvironment,
    base = `/environments/${environment}/containers/${target.id}`;
  useEffect(() => {
    if (!menu) return;
    const close = (e: PointerEvent) => {
      if (!menuRef.current?.contains(e.target as Node)) setMenu(null);
    };
    // Follow the button when the page or a table scrolls.
    const away = () => {
      const button = menuRef.current?.querySelector<HTMLButtonElement>(
        "button[aria-haspopup]",
      );
      if (button) place(button);
    };
    document.addEventListener("pointerdown", close);
    window.addEventListener("scroll", away, true);
    window.addEventListener("resize", away);
    // Focus the first item, as a menu button does.
    menuRef.current
      ?.querySelector<HTMLButtonElement>(".action-menu-list button")
      ?.focus({ preventScroll: true });
    return () => {
      document.removeEventListener("pointerdown", close);
      window.removeEventListener("scroll", away, true);
      window.removeEventListener("resize", away);
    };
  }, [menu !== null]);
  async function act() {
    setBusy(true);
    try {
      await api(base + "/" + confirm, "POST");
      setConfirm("");
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function view(reveal = false) {
    setInspect({ text: "Loading…", revealed: reveal });
    try {
      const data = await api(
        base + "/inspect" + (reveal ? "?reveal=true" : ""),
      );
      setInspect({ text: JSON.stringify(data, null, 2), revealed: reveal });
    } catch (e) {
      setInspect({ text: message(e), revealed: false });
    }
  }
  async function edit() {
    try {
      setEditing(await api<Definition>(base + "/definition"));
    } catch (e) {
      setError(message(e));
    }
  }
  async function runCommand(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const job = await api<Job>(base + "/exec", "POST", run);
      setCommand(false);
      setJobId(job.id);
    } catch (err) {
      setError(message(err));
      setCommand(false);
    } finally {
      setBusy(false);
    }
  }
  const lifecycle = operator
    ? running
      ? (["stop", "restart"] as const)
      : ([target.state === "paused" ? "unpause" : "start"] as const)
    : [];
  const icons = {
    stop: Square,
    restart: RotateCw,
    start: Play,
    unpause: Play,
  };
  // More: everything that is not a routine action.
  const more: [string, typeof Square, () => void, boolean?][] = [
    ...(operator && running
      ? [
          ["Pause", Pause, () => setConfirm("pause")] as [
            string,
            typeof Square,
            () => void,
          ],
        ]
      : []),
    ...(admin && running
      ? [
          [
            "Open terminal",
            SquareTerminal,
            () =>
              onTerminal({
                environmentId: environment,
                target: "container",
                container: target.name,
              }),
          ] as [string, typeof Square, () => void],
          ["Run a command", Terminal, () => setCommand(true)] as [
            string,
            typeof Square,
            () => void,
          ],
        ]
      : []),
    ["Networking & access", Globe, () => setAccess(true)],
    ...(canInspect
      ? [
          ["Inspect", Code2, () => view()] as [
            string,
            typeof Square,
            () => void,
          ],
        ]
      : []),
    ...(admin && !target.project && environments.length > 1
      ? [
          ["Move to another server", ArrowRightLeft, () => setMoving(true)] as [
            string,
            typeof Square,
            () => void,
          ],
        ]
      : []),
    ...(admin
      ? [
          ["Edit / redeploy", Pencil, edit] as [
            string,
            typeof Square,
            () => void,
          ],
        ]
      : []),
    ...(admin && settings.allowContainerRemoval
      ? [
          ["Remove", Trash2, () => setConfirm("remove"), true] as [
            string,
            typeof Square,
            () => void,
            boolean,
          ],
        ]
      : []),
  ];
  return (
    <div className={"container-actions " + variant}>
      {lifecycle.map((a) => {
        const Icon = icons[a];
        const label = a[0].toUpperCase() + a.slice(1);
        return (
          <button
            key={a}
            type="button"
            className={variant === "row" ? "icon-button" : ""}
            aria-label={
              variant === "row" ? `${label} ${target.name}` : undefined
            }
            title={variant === "row" ? label : undefined}
            onClick={() => setConfirm(a)}
          >
            <Icon size={16} aria-hidden="true" />
            {variant === "header" && label}
          </button>
        );
      })}
      {canLogs && (
        <button
          type="button"
          className={variant === "row" ? "icon-button" : ""}
          aria-label={variant === "row" ? `Logs of ${target.name}` : undefined}
          title={variant === "row" ? "Logs" : undefined}
          onClick={() => (onLogs ? onLogs() : setLogs(true))}
        >
          <ScrollText size={16} aria-hidden="true" />
          {variant === "header" && "Logs"}
        </button>
      )}
      <div className="action-menu" ref={menuRef}>
        <button
          type="button"
          className={variant === "row" ? "icon-button" : ""}
          aria-label={`More actions for ${target.name}`}
          aria-haspopup="true"
          aria-expanded={menu !== null}
          onClick={(e) => toggle(e.currentTarget)}
          onKeyDown={(e) => {
            if (e.key === "Escape") setMenu(null);
          }}
        >
          <MoreHorizontal size={16} aria-hidden="true" />
          {variant === "header" && "More"}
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
                (
                  menuRef.current?.querySelector(
                    "button[aria-haspopup]",
                  ) as HTMLButtonElement | null
                )?.focus();
              }
            }}
          >
            {more.map(([label, Icon, run, danger]) => (
              <li key={label}>
                <button
                  type="button"
                  className={danger ? "destructive" : ""}
                  onClick={() => {
                    setMenu(null);
                    run();
                  }}
                >
                  <Icon size={16} aria-hidden="true" />
                  {label}
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
      {error && !confirm && (
        <span className="action-error" role="alert">
          {error}
        </span>
      )}
      {confirm && (
        <Modal
          title={`${confirm[0].toUpperCase() + confirm.slice(1)} ${target.name}?`}
          onClose={() => {
            setConfirm("");
            setError("");
          }}
        >
          <p>{impact[confirm]}</p>
          {error && (
            <p className="inline-error" role="alert">
              {error}
            </p>
          )}
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm("")}>
              Cancel
            </button>
            <button
              type="button"
              className={confirm === "remove" ? "danger" : "primary"}
              disabled={busy}
              onClick={act}
            >
              {busy
                ? "Working…"
                : `${confirm[0].toUpperCase() + confirm.slice(1)} container`}
            </button>
          </div>
        </Modal>
      )}
      {jobId && (
        <JobDialog
          id={jobId}
          onClose={() => {
            setJobId("");
            onChanged();
          }}
        />
      )}
      {logs && (
        <LogViewer
          title={target.name + " · logs"}
          path={base + "/logs"}
          onClose={() => setLogs(false)}
        />
      )}
      {inspect && (
        <Modal
          title={target.name + " · inspect"}
          onClose={() => setInspect(null)}
          wide
        >
          <p className="muted">
            {inspect.revealed
              ? "Environment values are shown. This view was recorded in Activity."
              : "Environment values are masked."}{" "}
            {canReveal && !inspect.revealed && (
              <button className="text-button" onClick={() => view(true)}>
                <Eye size={14} /> Reveal values
              </button>
            )}
          </p>
          <pre className="log-output">{inspect.text}</pre>
        </Modal>
      )}
      {editing && (
        <ContainerEditor
          environment={environment}
          containerId={target.id}
          definition={editing}
          onClose={() => setEditing(null)}
          onQueued={(id) => {
            setEditing(null);
            setJobId(id);
          }}
        />
      )}
      {access && (
        <WorkloadAccess
          environmentId={environment}
          container={target.name}
          admin={admin}
          onClose={() => setAccess(false)}
        />
      )}
      {moving && (
        <MoveDialog
          target={{
            kind: "container",
            environmentId: environment,
            container: target.name,
          }}
          name={target.name}
          sourceId={environment}
          environments={environments}
          onClose={() => setMoving(false)}
          onQueued={(id) => {
            setMoving(false);
            setJobId(id);
          }}
        />
      )}
      {command && (
        <Modal
          title={"Run a command in " + target.name}
          onClose={() => setCommand(false)}
        >
          <form onSubmit={runCommand}>
            <Field
              label="Command"
              hint="Runs once without a terminal, like docker exec. Output and the exit status are saved in Executions."
            >
              <textarea
                className="mono"
                rows={3}
                value={run.command}
                onChange={(e) => setRun({ ...run, command: e.target.value })}
                placeholder="ls -la /var/log"
                required
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={run.shell}
                onChange={(e) => setRun({ ...run, shell: e.target.checked })}
              />
              Run with /bin/sh -c (pipes, variables and quotes work)
            </label>
            <div className="form-grid">
              <Field label="User" hint="Optional, such as root or 1000:1000">
                <input
                  value={run.user}
                  onChange={(e) => setRun({ ...run, user: e.target.value })}
                />
              </Field>
              <Field label="Working directory" hint="Optional absolute path">
                <input
                  value={run.workdir}
                  onChange={(e) => setRun({ ...run, workdir: e.target.value })}
                />
              </Field>
            </div>
            <div className="form-actions">
              <button type="button" onClick={() => setCommand(false)}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                {busy ? "Starting…" : "Run command"}
              </button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}
