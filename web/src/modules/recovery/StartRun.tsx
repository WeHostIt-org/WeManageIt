// Start Run (docs/RECOVERY.md#starting-a-run): declare the disaster for a
// plan's published version. The dialog shows what the run involves first:
// steps that replace data, an Approval or a Change Calendar freeze that
// holds it, and anything that stops it from starting.
import { useEffect, useState } from "react";
import { Play } from "lucide-react";
import { api, message } from "../../lib/api";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import type { Run, RunPreview } from "./runModel";
import { runsLink } from "./runModel";

export default function StartRun({
  planID,
  planName,
  onClose,
}: {
  planID: string;
  planName: string;
  onClose: () => void;
}) {
  const [env, setEnv] = useState(""),
    [preview, setPreview] = useState<RunPreview | null>(null),
    [reason, setReason] = useState(""),
    [confirm, setConfirm] = useState(""),
    [breakGlass, setBreakGlass] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    api<RunPreview>(
      `/recovery/plans/${encodeURIComponent(planID)}/run-preview` +
        (env ? "?environment=" + encodeURIComponent(env) : ""),
    )
      .then((p) => live && setPreview(p))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [planID, env]);
  async function start() {
    if (!preview) return;
    setBusy(true);
    try {
      const run = await api<Run>(
        `/recovery/plans/${encodeURIComponent(planID)}/runs`,
        "POST",
        {
          version: preview.version,
          hash: preview.hash,
          environment: env,
          reason,
          confirm,
          breakGlass,
          snapshots: Object.fromEntries(
            preview.restores.map((r) => [r.stepId, r.snapshot]),
          ),
        },
      );
      location.hash = runsLink(run.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const held = preview && (preview.frozen || preview.needsApproval);
  const ready =
    !!preview &&
    preview.problems.length === 0 &&
    !preview.activeRun &&
    reason.trim() !== "" &&
    (!preview.confirm || confirm === preview.confirm) &&
    (!preview.frozen || breakGlass);
  return (
    <Modal title={`Start Run of ${planName}`} onClose={onClose} medium>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) void start();
        }}
      >
        <ErrorBox error={error} stay />
        {!preview && !error && <LoadingPlaceholder label="Loading…" />}
        {preview && (
          <>
            <p>
              This runs version {preview.version} of the plan now, step by step,
              with your rights. Every step and every choice is recorded.
            </p>
            {preview.environments.length > 0 && (
              <Field label="Environment">
                <select value={env} onChange={(e) => setEnv(e.target.value)}>
                  <option value="">Default Values</option>
                  {preview.environments.map((n) => (
                    <option key={n} value={n}>
                      {n}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {preview.activeRun && (
              <p className="notice warning" role="status">
                This plan is already running.{" "}
                <a href={runsLink(preview.activeRun)}>Open the Run</a>
              </p>
            )}
            {preview.problems.length > 0 && (
              <ul className="notice warning plain-list" role="status">
                {preview.problems.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            )}
            {preview.destructive.length > 0 && (
              <section
                className="notice warning"
                aria-label="Steps that replace data"
              >
                <p>These steps replace data and cannot be undone:</p>
                <ul className="plain-list">
                  {preview.destructive.map((d) => (
                    <li key={d.stepId}>
                      <strong>{d.title}</strong>
                      {d.rollback && " (rollback)"}: {d.replaces}
                    </li>
                  ))}
                </ul>
              </section>
            )}
            {preview.restores.some((r) => r.label) && (
              <section aria-label="Backups to restore">
                <p>
                  Restore steps use these backups, chosen now and kept for every
                  attempt:
                </p>
                <ul className="plain-list">
                  {preview.restores
                    .filter((r) => r.label)
                    .map((r) => (
                      <li key={r.stepId}>
                        <strong>{r.title}</strong>: {r.label}
                      </li>
                    ))}
                </ul>
              </section>
            )}
            {preview.frozen && (
              <p className="notice warning" role="status">
                The Change Calendar freezes this run: {preview.frozenReason}.
              </p>
            )}
            {preview.needsApproval && (
              <p className="muted">
                The run waits for an Approval from someone else before its first
                step.
              </p>
            )}
            <Field
              label="Reason"
              required
              hint="Why you start it: the first entry of the run's record. No secrets."
            >
              <textarea
                maxLength={1000}
                rows={3}
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
            {preview.confirm && (
              <Field label={`Type ${preview.confirm} to Confirm`} required>
                <input
                  autoComplete="off"
                  value={confirm}
                  onChange={(e) => setConfirm(e.target.value)}
                />
              </Field>
            )}
            {held && preview.canBreakGlass && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={breakGlass}
                  onChange={(e) => setBreakGlass(e.target.checked)}
                />{" "}
                Break-Glass
                <small className="help-text">
                  Starts now, without the Approval and during a freeze. It is
                  recorded and audited.
                </small>
              </label>
            )}
            <p className="muted">Starting needs a recent sign-in.</p>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button
            type="submit"
            className={preview?.confirm ? "danger" : "primary"}
            disabled={busy || !ready}
          >
            <Play size={16} aria-hidden="true" /> Start Run
          </button>
        </div>
      </form>
    </Modal>
  );
}
