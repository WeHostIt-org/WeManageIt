// Start Drill (docs/RECOVERY.md#drills): rehearse a plan's published
// version on a drill target. The dialog shows first what isolation was
// checked, which backups are restored onto the target, which messages are
// not sent and anything that stops the drill from starting.
import { useEffect, useState } from "react";
import { FlaskConical } from "lucide-react";
import { api, message } from "../../lib/api";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import type { Run } from "./runModel";
import { runsLink } from "./runModel";
import {
  drillsLink,
  type DrillPreview,
  type DrillTargetList,
} from "./drillModel";

export default function StartDrill({
  planID,
  planName,
  onClose,
}: {
  planID: string;
  planName: string;
  onClose: () => void;
}) {
  const [targets, setTargets] = useState<DrillTargetList | null>(null),
    [target, setTarget] = useState(""),
    [env, setEnv] = useState(""),
    [preview, setPreview] = useState<DrillPreview | null>(null),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<DrillTargetList>("/recovery/drill-targets")
      .then((t) => {
        setTargets(t);
        const first = t.targets.find((x) => x.enabled && x.isolated);
        if (first) setTarget(first.id);
      })
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    if (!target) return;
    let live = true;
    const q = new URLSearchParams({ target });
    if (env) q.set("environment", env);
    api<DrillPreview>(
      `/recovery/plans/${encodeURIComponent(planID)}/drill-preview?${q}`,
    )
      .then((p) => live && setPreview(p))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [planID, target, env]);
  async function start() {
    if (!preview) return;
    setBusy(true);
    try {
      const run = await api<Run>(
        `/recovery/plans/${encodeURIComponent(planID)}/drills`,
        "POST",
        {
          version: preview.version,
          hash: preview.hash,
          target,
          environment: env,
          reason,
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
  const usable = targets?.targets.filter((t) => t.enabled) ?? [];
  const ready =
    !!preview &&
    preview.problems.length === 0 &&
    !preview.activeDrill &&
    reason.trim() !== "";
  return (
    <Modal title={`Start Drill of ${planName}`} onClose={onClose} medium>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) void start();
        }}
      >
        <ErrorBox error={error} stay />
        {!targets && !error && <LoadingPlaceholder label="Loading…" />}
        {targets && usable.length === 0 && (
          <p className="notice warning" role="status">
            There is no drill target yet. Tag a Server with{" "}
            <code>{targets.drillTag}</code> and add it on the{" "}
            <a href={drillsLink()}>Recovery Drills</a> page.
          </p>
        )}
        {targets && usable.length > 0 && (
          <>
            <p>
              A drill rehearses version {preview?.version ?? "…"} of the plan on
              a drill target only. It never touches the Servers the plan names,
              sends no notifications and is cleaned up when it ends.
            </p>
            <Field label="Drill Target" required>
              <select
                value={target}
                onChange={(e) => setTarget(e.target.value)}
              >
                {!target && <option value="">Choose a Target</option>}
                {usable.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                    {t.serverName ? ` (${t.serverName})` : ""}
                    {t.isolated ? "" : " – not set apart"}
                  </option>
                ))}
              </select>
            </Field>
            {preview && preview.environments.length > 0 && (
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
          </>
        )}
        {target && !preview && !error && (
          <LoadingPlaceholder label="Loading…" />
        )}
        {preview && (
          <>
            {preview.activeDrill && (
              <p className="notice warning" role="status">
                A drill already runs on this Server.{" "}
                <a href={runsLink(preview.activeDrill)}>Open the Drill</a>
              </p>
            )}
            {preview.problems.length > 0 && (
              <ul className="notice warning plain-list" role="status">
                {preview.problems.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            )}
            {preview.isolation.length > 0 && (
              <section aria-label="Isolation checks">
                <p>Checked now, and again before every step:</p>
                <ul className="plain-list">
                  {preview.isolation.map((c) => (
                    <li key={c}>{c}</li>
                  ))}
                </ul>
              </section>
            )}
            {preview.restores.some((r) => r.label) && (
              <section aria-label="Backups to restore">
                <p>
                  Restores run as restore tests on the drill target, from these
                  backups:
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
            {(preview.notes ?? []).length > 0 && (
              <section aria-label="What the drill target receives">
                <ul className="plain-list">
                  {(preview.notes ?? []).map((n) => (
                    <li key={n}>{n}</li>
                  ))}
                </ul>
              </section>
            )}
            {preview.needsSignIn && (
              <p className="muted">
                Starting a drill that restores needs a recent sign-in and the
                right to use each backup policy.
              </p>
            )}
            {preview.notSent.length > 0 && (
              <p className="muted">
                Not sent in a drill:{" "}
                {preview.notSent.map((n) => n.title).join(", ")}.
              </p>
            )}
            <Field
              label="Reason"
              required
              hint="Why you run the drill: the first entry of its record. No secrets."
            >
              <textarea
                maxLength={1000}
                rows={3}
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button type="submit" className="primary" disabled={busy || !ready}>
            <FlaskConical size={16} aria-hidden="true" /> Start Drill
          </button>
        </div>
      </form>
    </Modal>
  );
}
