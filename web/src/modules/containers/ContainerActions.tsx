import { useState, type FormEvent } from "react";
import {
  ArrowRightLeft,
  Code2,
  Copy,
  Zap,
  Eye,
  FolderInput,
  Globe,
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
import { ImpactGate } from "../../components/ImpactSummary";
import LogViewer from "./LogViewer";
import { RemoveContainer } from "./RemoveContainer";
import { removalOff, settingsLink } from "./removal";
import MoveDialog from "../moves/MoveDialog";
import TakeOver from "../stacks/TakeOver";
import { serves, useEdition } from "../../lib/edition";
import { JobDialog, type Job } from "../jobs/Executions";
import {
  ContainerPanels,
  useContributions,
} from "../marketplace/Contributions";
import {
  allows,
  api,
  message,
  type ContainerManager,
  type ContainerOrigin,
  type Environment,
  type Settings,
  type TerminalRequest,
  type User,
} from "../../lib/api";
import ActionGroup, { type GroupAction } from "../../components/ActionGroup";
import { TargetScope } from "../../components/ConfirmDialog";
import { blockActions, type RowAction } from "../../components/RowMenu";
import { Field, Modal } from "../../components/ui";
import { targetTitle } from "../../lib/target";
import { HelpTip } from "../../components/HelpTip";

// Target is the one container these actions act on.
export type ActionTarget = {
  id: string;
  name: string;
  state: string;
  project?: string;
  // managedBy names what owns a container that is not standalone.
  managedBy?: ContainerManager;
  // origin names another tool whose labels it carries.
  origin?: ContainerOrigin;
};

// What each lifecycle action does, so confirmations explain the impact.
const impact: Record<string, string> = {
  stop: "Stops the running processes. The container, its writable layer and its volumes stay; start it again to resume.",
  restart:
    "Stops and starts the same container. Its configuration and image are unchanged; connections drop briefly.",
  pause: "Freezes its processes without stopping them. Unpause to continue.",
  start: "Starts the existing container with its current configuration.",
  unpause: "Resumes the frozen processes.",
};

// ContainerActions offers every action on one container with its dialogs.
// "row" shows the two everyday actions with the rest in a menu; "header"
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
  onRemoved,
  blocked = "",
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
  // onRemoved replaces onChanged after the container is removed.
  onRemoved?: () => void;
  // blocked says why no action can run now, such as a Server that cannot be
  // reached.
  blocked?: string;
}) {
  const [impactReady, setImpactReady] = useState(true);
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
    // Panels installed plugins add to containers, such as Pangolin's
    // Networking & access.
    panels = useContributions("containerPanel").list ?? [],
    [moving, setMoving] = useState(false),
    [signal, setSignal] = useState<string | null>(null),
    [removing, setRemoving] = useState(false),
    [takingOver, setTakingOver] = useState(false),
    [copy, setCopy] = useState<{
      name: string;
      keepPorts: boolean;
      start: boolean;
    } | null>(null);
  // Terminals and moves to another Server are parts of their own, which
  // standalone apps (WeSecureIt) leave out.
  const edition = useEdition();
  const admin = user.role === "admin",
    operator = user.role !== "viewer",
    running = target.state === "running",
    canLogs = allows(user.role, settings.logsRole ?? "operator"),
    canInspect = allows(user.role, settings.inspectRole ?? "admin"),
    canReveal = admin && !settings.maskEnvironment,
    base = `/environments/${environment}/containers/${target.id}`,
    unmanagedProject =
      target.managedBy?.kind === "compose"
        ? target.managedBy.name
        : target.origin?.project;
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
  async function kill(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(
        base +
          "/kill" +
          (signal && signal !== "SIGKILL" ? "?signal=" + signal : ""),
        "POST",
      );
      setSignal(null);
      setError("");
      onChanged();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function duplicate(e: FormEvent) {
    e.preventDefault();
    if (!copy) return;
    setBusy(true);
    try {
      const job = await api<Job>(base + "/duplicate", "POST", copy);
      setCopy(null);
      setError("");
      setJobId(job.id);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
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
  const why = !settings.allowContainerRemoval
    ? removalOff
    : target.managedBy?.reason;
  const self = {
    kind: "Container",
    names: [target.name],
    on: environments.find((e) => e.id === environment)?.name,
  };
  const change = (action: string, icon: typeof Play) => ({
    label: action[0].toUpperCase() + action.slice(1),
    icon,
    onSelect: () => setConfirm(action),
  });
  // The buttons: Restart (or Start) and Logs. Everything else is under More,
  // with what stops or removes the container in the destructive group.
  const main: GroupAction[] = [];
  if (operator)
    main.push(
      running
        ? change("restart", RotateCw)
        : change(target.state === "paused" ? "unpause" : "start", Play),
    );
  if (canLogs)
    main.push({
      label: "Logs",
      name: variant === "row" ? `Logs of ${target.name}` : undefined,
      icon: ScrollText,
      onSelect: () => (onLogs ? onLogs() : setLogs(true)),
    });
  const more: RowAction[] = [];
  if (admin && running && serves(edition, "terminals"))
    more.push({
      label: "Open Terminal",
      icon: SquareTerminal,
      onSelect: () =>
        onTerminal({
          environmentId: environment,
          target: "container",
          container: target.name,
        }),
    });
  if (admin && running)
    more.push({
      label: "Run a Command",
      icon: Terminal,
      onSelect: () => setCommand(true),
    });
  if (panels.length)
    more.push({
      label: panels.length === 1 ? panels[0].label : "Plugin Panels",
      icon: Globe,
      onSelect: () => setAccess(true),
    });
  if (canInspect)
    more.push({ label: "Inspect", icon: Code2, onSelect: () => void view() });
  if (operator && running) more.push(change("pause", Pause));
  if (
    admin &&
    !target.project &&
    environments.length > 1 &&
    serves(edition, "moves")
  )
    more.push({
      label: "Move to Another Server",
      icon: ArrowRightLeft,
      onSelect: () => setMoving(true),
    });
  if (admin)
    more.push(
      { label: "Edit / Redeploy", icon: Pencil, onSelect: () => void edit() },
      {
        label: "Duplicate",
        icon: Copy,
        onSelect: () =>
          setCopy({
            name: (target.name + "-copy").slice(0, 63),
            keepPorts: false,
            start: running,
          }),
      },
    );
  // A Compose project that is not a Stack yet: Take Over adopts it.
  if (admin && unmanagedProject)
    more.push({
      label: "Take Over Project",
      icon: FolderInput,
      onSelect: () => setTakingOver(true),
    });
  if (operator && running)
    more.push(
      { ...change("stop", Square), danger: true },
      {
        label: "Kill or Send a Signal",
        icon: Zap,
        danger: true,
        onSelect: () => setSignal("SIGKILL"),
      },
    );
  if (admin)
    more.push({
      label: "Remove",
      icon: Trash2,
      danger: true,
      disabled: !!why,
      reason: why,
      showReason: true,
      reasonLink: why === removalOff ? settingsLink : undefined,
      onSelect: () => setRemoving(true),
    });
  return (
    <div className={"container-actions " + variant}>
      <ActionGroup
        target={target.name}
        variant={variant}
        main={blockActions(main, blocked)}
        more={blockActions(more, blocked)}
      />
      {blocked && (
        <small className={variant === "row" ? "sr-only" : "menu-hint"}>
          {blocked}
        </small>
      )}
      {error && !confirm && !signal && !copy && (
        <span className="action-error" role="alert">
          {error}
        </span>
      )}
      {confirm && (
        <Modal
          title={targetTitle(confirm[0].toUpperCase() + confirm.slice(1), self)}
          onClose={() => {
            setConfirm("");
            setError("");
          }}
        >
          <TargetScope target={self} />
          <p>{impact[confirm]}</p>
          {["stop", "restart", "pause"].includes(confirm) && (
            <ImpactGate
              route={{
                method: "POST",
                path: `/api/environments/${environment}/containers/${encodeURIComponent(target.name)}/${confirm}`,
              }}
              name={target.name}
              onReady={(ok) => setImpactReady(ok)}
            />
          )}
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
              className={confirm === "stop" ? "danger" : "primary"}
              disabled={busy || !impactReady}
              onClick={act}
            >
              {busy
                ? "Working…"
                : `${confirm[0].toUpperCase() + confirm.slice(1)} Container`}
            </button>
          </div>
        </Modal>
      )}
      {removing && (
        <RemoveContainer
          environment={environment}
          id={target.id}
          name={target.name}
          onClose={() => setRemoving(false)}
          onRemoved={() => {
            setRemoving(false);
            (onRemoved ?? onChanged)();
          }}
        />
      )}
      {takingOver && unmanagedProject && (
        <TakeOver
          environment={environment}
          project={unmanagedProject}
          onClose={() => setTakingOver(false)}
          onDone={() => onChanged()}
        />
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
              <button onClick={() => view(true)}>
                <Eye size={14} /> Reveal Values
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
        <ContainerPanels
          environmentId={environment}
          container={target.name}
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
      {signal && (
        <Modal
          title={targetTitle(
            signal === "SIGKILL" ? "Kill" : "Send a Signal to",
            self,
          )}
          onClose={() => {
            setSignal(null);
            setError("");
          }}
        >
          <form onSubmit={kill}>
            <TargetScope target={self} />
            <Field
              label="Signal"
              keepHint
              hint="SIGKILL stops the container at once, without a clean shutdown. Other signals go to its main process."
            >
              <select
                value={signal}
                onChange={(e) => setSignal(e.target.value)}
              >
                <option value="SIGKILL">SIGKILL · stop immediately</option>
                <option value="SIGTERM">SIGTERM · ask to stop</option>
                <option value="SIGINT">SIGINT · interrupt</option>
                <option value="SIGHUP">
                  SIGHUP · often reloads configuration
                </option>
                <option value="SIGQUIT">SIGQUIT · quit</option>
                <option value="SIGUSR1">SIGUSR1</option>
                <option value="SIGUSR2">SIGUSR2</option>
              </select>
            </Field>
            {error && (
              <p className="inline-error" role="alert">
                {error}
              </p>
            )}
            <div className="form-actions">
              <button type="button" onClick={() => setSignal(null)}>
                Cancel
              </button>
              <button
                className={signal === "SIGKILL" ? "danger" : "primary"}
                disabled={busy}
              >
                {busy
                  ? "Sending…"
                  : signal === "SIGKILL"
                    ? "Kill Container"
                    : "Send " + signal}
              </button>
            </div>
          </form>
        </Modal>
      )}
      {copy && (
        <Modal
          title={"Duplicate " + target.name}
          onClose={() => {
            setCopy(null);
            setError("");
          }}
        >
          <form onSubmit={duplicate}>
            <HelpTip doc="containers" className="muted">
              Creates a new container with the same image and full
              configuration.
            </HelpTip>
            <p className="muted">
              Named volumes and bind mounts are shared with {target.name};
              anonymous volumes start empty.
              {target.project &&
                " The copy is not part of the " +
                  target.project +
                  " Compose project."}
            </p>
            <Field label="Name of the copy">
              <input
                required
                pattern="[a-zA-Z0-9][a-zA-Z0-9_.\-]{0,62}"
                value={copy.name}
                onChange={(e) => setCopy({ ...copy, name: e.target.value })}
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={copy.keepPorts}
                onChange={(e) =>
                  setCopy({ ...copy, keepPorts: e.target.checked })
                }
              />
              Publish the same host ports (they must be free, so usually stop
              the original first)
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={copy.start}
                onChange={(e) => setCopy({ ...copy, start: e.target.checked })}
              />
              Start the copy
            </label>
            {error && (
              <p className="inline-error" role="alert">
                {error}
              </p>
            )}
            <div className="form-actions">
              <button type="button" onClick={() => setCopy(null)}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                {busy ? "Queuing…" : "Duplicate Container"}
              </button>
            </div>
          </form>
        </Modal>
      )}
      {command && (
        <Modal
          title={"Run a command in " + target.name}
          onClose={() => setCommand(false)}
        >
          <form onSubmit={runCommand}>
            <Field
              helpDoc="containers"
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
                {busy ? "Starting…" : "Run Command"}
              </button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}
