// Start Run (docs/RECOVERY.md#starting-a-run): declare the disaster for a
// plan's published version. The dialog shows what the run involves first:
// steps that replace data, an Approval or a Change Calendar freeze that
// holds it, and anything that stops it from starting.
import { useEffect, useState } from "react";
import { Play } from "lucide-react";
import { api, message } from "../../lib/api";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import type { CutoverPreview, Run, RunPreview } from "./runModel";
import { runsLink, ttlText } from "./runModel";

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
          cutovers: Object.fromEntries(
            (preview.cutovers ?? []).map((c) => [c.stepId, c.key]),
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
            {(preview.cutovers ?? []).length > 0 && (
              <CutoverChanges cutovers={preview.cutovers ?? []} />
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

// CutoverChanges shows every record each cutover and maintenance step
// changes, with the value the run saves and the one it gets.
function CutoverChanges({ cutovers }: { cutovers: CutoverPreview[] }) {
  return (
    <section aria-label="Traffic this run switches">
      <p>
        These steps switch production traffic. The run saves each record&apos;s
        value now; Revert puts it back. They need the run&apos;s Approval and an
        administrator.
      </p>
      {cutovers.map((c) => (
        <div key={c.stepId} className="recovery-cutover">
          <p>
            <strong>{c.title}</strong>
            {c.providerName && (
              <span className="muted"> · {c.providerName}</span>
            )}
            {c.type === "maintenance" &&
              ` · ${c.maintenance === "off" ? "takes the maintenance page away" : "shows a maintenance page"}`}
          </p>
          {c.problem ? (
            <p className="notice warning" role="status">
              {c.problem}
            </p>
          ) : (
            <div className="table-wrap">
              <table>
                <caption className="sr-only">Records {c.title} changes</caption>
                <thead>
                  <tr>
                    <th scope="col">Record</th>
                    <th scope="col">Now</th>
                    {c.type === "cutover" && <th scope="col">Becomes</th>}
                  </tr>
                </thead>
                <tbody>
                  {c.records.map((r) => (
                    <tr key={r.zone + "/" + r.id}>
                      <td className="recovery-wrap">
                        <strong>{r.type}</strong> {r.name}
                      </td>
                      <td className="recovery-wrap">
                        <code>{r.from}</code>{" "}
                        <span className="muted">({ttlText(r.fromTtl)})</span>
                      </td>
                      {c.type === "cutover" && (
                        <td className="recovery-wrap">
                          <code>{r.to}</code>{" "}
                          <span className="muted">
                            ({r.ttl ? ttlText(r.ttl) : "TTL kept"})
                          </span>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {c.type === "cutover" && !c.problem && (
            <p className="muted">
              Checked from outside for up to {c.minutes} minutes, as long as
              caches may keep the old values.
            </p>
          )}
        </div>
      ))}
    </section>
  );
}
