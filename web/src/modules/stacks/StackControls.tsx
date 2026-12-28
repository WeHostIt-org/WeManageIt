// What can be done to a whole Stack: the buttons of the editor's bar and of
// the Stack's own page, with the confirmation both ask for. Each button has
// an icon and its name; where the bar is narrow only the icons stay
// (.stack-controls), with the name as the tip and for assistive technology.
import { useState } from "react";
import {
  ArrowRightLeft,
  Check,
  Download,
  FolderInput,
  PackageX,
  Play,
  RotateCw,
  Square,
  Trash2,
  Upload,
  type LucideIcon,
} from "lucide-react";
import { api, message, type Stack } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { ImpactGate } from "../../components/ImpactSummary";
import { ChangeGateNotice } from "../changes/Gate";
import { JobDialog, type Job } from "../jobs/Executions";
import { commandFor } from "./commands";
import PullImages from "./PullImages";
import type { Service } from "./StackServices";

export type StackAction =
  | "validate"
  | "deploy"
  | "pull"
  | "restart"
  | "start"
  | "stop"
  | "down"
  | "move"
  | "relocate"
  | "forget";

const buttons: Record<
  StackAction,
  { label: string; icon: LucideIcon; about: string }
> = {
  validate: {
    label: "Validate",
    icon: Check,
    about: "Check the saved definition on its Server",
  },
  deploy: {
    label: "Deploy",
    icon: Upload,
    about: "Apply the saved definition",
  },
  pull: {
    label: "Pull Images",
    icon: Download,
    about: "Pull the Stack's images again on its Server",
  },
  restart: {
    label: "Restart",
    icon: RotateCw,
    about: "Restart the containers as they are",
  },
  start: { label: "Start", icon: Play, about: "Start existing services" },
  stop: { label: "Stop", icon: Square, about: "Stop services" },
  down: {
    label: "Tear Down",
    icon: PackageX,
    about: "Remove the containers and networks",
  },
  move: {
    label: "Move",
    icon: ArrowRightLeft,
    about: "Move to another Server with its data",
  },
  relocate: {
    label: "Relocate…",
    icon: FolderInput,
    about: "Move out of another tool's directory on the same Server",
  },
  forget: {
    label: "Forget",
    icon: Trash2,
    about: "Forget the saved definition",
  },
};

/** allRunning says whether every container of a Stack runs, so there is
 * nothing to start. A Stack without containers, or whose containers could
 * not be read, is not. */
export function allRunning(services: Pick<Service, "containers">[]) {
  const containers = services.flatMap((s) => s.containers);
  return (
    containers.length > 0 && containers.every((c) => c.State === "running")
  );
}

export function StackButtons({
  actions,
  busy,
  reason,
  running,
  dirty = false,
  onAction,
}: {
  actions: StackAction[];
  busy: boolean;
  /** reason says why nothing can run now; Forget needs no Server. */
  reason: string;
  /** running: every container runs (allRunning). */
  running: boolean;
  dirty?: boolean;
  onAction: (action: StackAction) => void;
}) {
  return actions.map((a) => {
    const { label, icon: Icon, about } = buttons[a];
    const why =
      (dirty && "Save or undo your changes first") ||
      (a !== "forget" && reason) ||
      (a === "start" && running && "Every container already runs") ||
      "";
    return (
      <button
        key={a}
        type="button"
        aria-label={a === "start" || a === "forget" ? label + " Stack" : label}
        title={`${label}: ${why || about}`}
        disabled={busy || !!why}
        onClick={() => onAction(a)}
      >
        <Icon size={16} aria-hidden="true" />
        <span className="button-label">{label}</span>
      </button>
    );
  });
}

/** StackConfirm asks before an action, says what it affects and passes on
 * the yes. service limits it to one service. */
export function StackConfirm({
  action,
  service = "",
  stack,
  onClose,
  onRun,
}: {
  action: string;
  service?: string;
  stack: Pick<Stack, "id" | "name" | "configuration">;
  onClose: () => void;
  onRun: () => void;
}) {
  const [ready, setReady] = useState(true);
  const script =
    !service && (action === "deploy" || action === "stop" || action === "down")
      ? commandFor(stack.configuration, action)
      : undefined;
  return (
    <Modal
      title={
        action === "forget"
          ? "Forget Saved Definition?"
          : "Run Compose " + action + (service ? " for " + service : "") + "?"
      }
      onClose={onClose}
    >
      <p>
        {action === "forget"
          ? "This removes the saved definition only. Deployed services remain running. Accepted executions keep their saved configuration; cancel them in Executions first if you do not want them to run."
          : action === "down"
            ? "This removes this project’s containers and networks. Named volumes are preserved."
            : action === "restart"
              ? `This restarts ${service ? "the containers of " + service : "every container of this Stack"} as they are, with a short interruption. Saved changes are not applied; Deploy applies them.`
              : service
                ? `This ${action} targets only ${service}. Service deployment does not start dependencies or remove project orphans.`
                : action === "deploy"
                  ? "This applies the saved definition and may recreate services or remove orphan containers in this project."
                  : "This changes the state of the existing services in this project."}
      </p>
      {script && (
        <p className="notice" role="note">
          Runs the Stack&apos;s script instead of Compose:{" "}
          <code>{script.command}</code>
        </p>
      )}
      {action === "deploy" && (
        <p className="muted">
          Core first asks each image's registry for its latest version and pulls
          the images that have a newer one. Images that are already the latest,
          pinned by digest or whose registry cannot be reached are used as they
          are on the Server.
        </p>
      )}
      {action !== "forget" && action !== "start" && !service && (
        <ImpactGate
          route={{ method: "POST", path: `/api/stacks/${stack.id}/${action}` }}
          name={stack.name}
          onReady={(ok) => setReady(ok)}
        />
      )}
      {action !== "forget" && (
        <ChangeGateNotice kind={"compose." + action} stacks={[stack.id]} />
      )}
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button
          className={
            action === "down" || action === "forget" ? "danger" : "primary"
          }
          disabled={!ready && action !== "forget"}
          onClick={onRun}
        >
          Confirm {action}
        </button>
      </div>
    </Modal>
  );
}

const pageActions: StackAction[] = [
  "deploy",
  "pull",
  "restart",
  "start",
  "stop",
  "down",
];

/** StackControls is the bar of a Stack's own page: it runs the saved
 * definition as it is. */
export default function StackControls({
  stack,
  server,
  services,
  blocked = "",
  onChanged,
}: {
  stack: Stack;
  server: string;
  services: Service[];
  blocked?: string;
  /** onChanged is called once what was started has been looked at. */
  onChanged: () => void;
}) {
  const [confirm, setConfirm] = useState<StackAction | "">(""),
    [pulling, setPulling] = useState(false),
    [jobId, setJobId] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function run(action: string) {
    setConfirm("");
    setBusy(true);
    setError("");
    try {
      const job = await api<Job>(`/stacks/${stack.id}/${action}`, "POST", {
        version: stack.version,
        services: [],
      });
      setJobId(job.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="stack-controls">
      <div className="button-row" role="group" aria-label="Stack Controls">
        <StackButtons
          actions={pageActions}
          busy={busy}
          reason={blocked}
          running={allRunning(services)}
          onAction={(a) => (a === "pull" ? setPulling(true) : setConfirm(a))}
        />
      </div>
      <ErrorBox error={error} />
      {confirm && (
        <StackConfirm
          action={confirm}
          stack={stack}
          onClose={() => setConfirm("")}
          onRun={() => void run(confirm)}
        />
      )}
      {pulling && (
        <PullImages
          stack={stack.id}
          name={stack.name}
          server={server}
          version={stack.version}
          services={[
            ...new Set([
              ...(stack.services ?? []).map((s) => s.name),
              ...services.map((s) => s.name),
            ]),
          ].sort()}
          initial={[]}
          scripts={{
            update: commandFor(stack.configuration, "update")?.command,
            pull: commandFor(stack.configuration, "pull")?.command,
          }}
          onClose={() => setPulling(false)}
          onQueued={(id) => {
            setPulling(false);
            setJobId(id);
          }}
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
    </div>
  );
}
