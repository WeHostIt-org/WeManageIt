import { useEffect, useState } from "react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Modal } from "../../components/ui";
import { api, message, type TakeOverPlan } from "../../lib/api";

// takeOverPath is the take-over endpoint of a Compose project on a Server.
export const takeOverPath = (environment: string, project: string) =>
  `/environments/${encodeURIComponent(environment)}/compose-projects/${encodeURIComponent(project)}/take-over`;

// TakeOver adopts a Compose project already running on a Server as a Stack
// in place: its files, directory and .env stay where they are, and nothing
// is recreated until the Stack is deployed.
export default function TakeOver({
  environment,
  project,
  onClose,
  onDone,
}: {
  environment: string;
  project: string;
  onClose: () => void;
  onDone: (stackId: string) => void;
}) {
  const [plan, setPlan] = useState<TakeOverPlan | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [done, setDone] = useState("");
  useEffect(() => {
    api<TakeOverPlan>(takeOverPath(environment, project))
      .then(setPlan)
      .catch((e) => setError(message(e)));
  }, [environment, project]);
  async function takeOver() {
    setBusy(true);
    setError("");
    try {
      const r = await api<{ id: string }>(
        takeOverPath(environment, project),
        "POST",
      );
      setDone(r.id);
      onDone(r.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Take Over ${project}?`} onClose={onClose}>
      {!plan && !error && <LoadingPlaceholder label="Loading…" />}
      {plan && !done && (
        <>
          <dl className="removal-facts">
            <dt>Project</dt>
            <dd>{plan.project}</dd>
            <dt>Services</dt>
            <dd>
              {plan.services} ({plan.containers}{" "}
              {plan.containers === 1 ? "container" : "containers"})
            </dd>
            {plan.workingDirectory && (
              <>
                <dt>Directory</dt>
                <dd className="mono">{plan.workingDirectory}</dd>
              </>
            )}
            {plan.hostFiles.length > 0 && (
              <>
                <dt>Compose files</dt>
                <dd className="mono">{plan.hostFiles.join(", ")}</dd>
              </>
            )}
            {plan.hostEnvFiles.length > 0 && (
              <>
                <dt>Env files</dt>
                <dd className="mono">{plan.hostEnvFiles.join(", ")}</dd>
              </>
            )}
          </dl>
          {plan.ready ? (
            <>
              <p className="help-text">
                Saves the project as a Stack where it is. No file is moved or
                rewritten and no container is recreated until you deploy it.
              </p>
              {plan.warning && (
                <p className="notice" role="note">
                  {plan.warning}
                </p>
              )}
              {plan.workingDirectory && (
                <p className="notice" role="note">
                  The Server must allow {plan.workingDirectory} with
                  WMI_STACK_DIRS before the Stack runs Compose there.
                </p>
              )}
            </>
          ) : (
            <p className="notice" role="note">
              {plan.reason}.
            </p>
          )}
        </>
      )}
      {done && (
        <p role="status">
          {project} is now a Stack. Find it under Compose Stacks.
        </p>
      )}
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          {done ? "Close" : "Cancel"}
        </button>
        {plan?.ready && !done && (
          <button
            type="button"
            className="primary"
            disabled={busy}
            onClick={takeOver}
          >
            {busy ? "Taking Over…" : "Take Over"}
          </button>
        )}
      </div>
    </Modal>
  );
}
