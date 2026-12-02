import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, ChangeRefused, changeRefusedEvent, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, Modal, StateIcon } from "../../components/ui";
import { Status } from "../../components/workspace";
import {
  classLabel,
  modeLabel,
  modeTone,
  untilWords,
  type ChangeRequest,
  type Decision,
  type Freeze,
  type Override,
} from "./model";
import "./changes.css";

export const calendarHash = "#Change%20calendar";

// useActiveFreezes lists the freeze windows on now that reach what the
// person may read, kept live.
export function useActiveFreezes() {
  const [list, setList] = useState<Freeze[]>([]);
  const load = useCallback(
    () =>
      api<Freeze[]>("/changes/freezes/active")
        .then(setList)
        .catch(() => setList([])),
    [],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/changes"], load);
  return list;
}

// FreezeBanner is the app shell's notice while a freeze window is on.
export function FreezeBanner() {
  const list = useActiveFreezes();
  if (!list.length) return null;
  const strictest =
    list.find((f) => f.mode === "block") ??
    list.find((f) => f.mode === "approval") ??
    list[0];
  return (
    <div
      className={`notice change-banner state-surface state-${strictest.mode === "block" ? "bad" : "warn"} ${strictest.mode}`}
      role="status"
    >
      <StateIcon state={strictest.mode === "block" ? "bad" : "warn"} />
      <span>
        <strong>
          {list.length === 1
            ? "Change freeze: " + strictest.title
            : `${list.length} change freezes are on`}
        </strong>{" "}
        {modeLabel(strictest.mode).toLowerCase()}{" "}
        {untilWords(strictest.current?.to)}
        {strictest.appliesTo === "automatic" && " · automatic changes only"}
      </span>
      <a href={calendarHash}>Open Change Calendar</a>
    </div>
  );
}

// useChangeGate previews what freeze windows would do to a change now,
// kept live; null while loading or when nothing is known.
export function useChangeGate(
  kind: string,
  servers: string[] = [],
  stacks: string[] = [],
  enabled = true,
) {
  const [decision, setDecision] = useState<Decision | null>(null);
  const key = [kind, ...servers, "|", ...stacks].join(",");
  const load = useCallback(() => {
    if (!enabled || !kind) return Promise.resolve();
    return api<Decision>("/changes/check", "POST", { kind, servers, stacks })
      .then(setDecision)
      .catch(() => setDecision(null));
    // key carries kind, servers and stacks by value.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/changes"], load, { enabled });
  return decision;
}

// ChangeGateNotice is the callout a confirm dialog shows when a freeze
// window holds the change it is about to start.
export function ChangeGateNotice({
  kind,
  servers,
  stacks,
}: {
  kind: string;
  servers?: string[];
  stacks?: string[];
}) {
  const d = useChangeGate(kind, servers, stacks);
  if (!d || d.outcome === "allow") return null;
  const state = d.outcome === "warn" ? "warn" : "bad";
  return (
    <div
      className={`notice change-gate state-surface state-${state} ${d.outcome === "warn" ? "warn" : ""}`}
      role="note"
    >
      <StateIcon state={state} />
      <span>
        {d.reason}.{" "}
        {d.outcome === "block" &&
          (d.canOverride
            ? "You may override it with a reason when you confirm."
            : "It will be refused.")}
        {d.outcome === "approval" &&
          "Confirming asks for an approval first; start it again once approved."}
      </span>
    </div>
  );
}

// FrozenChip marks a Server or Stack while a freeze window holds deploys
// to it.
export function FrozenChip({
  servers,
  stacks,
}: {
  servers?: string[];
  stacks?: string[];
}) {
  const d = useChangeGate("compose.deploy", servers, stacks);
  if (!d || d.outcome === "allow") return null;
  const label =
    d.outcome === "approval"
      ? "Approval Required"
      : d.outcome === "warn"
        ? "Freeze Warning"
        : "Frozen";
  return (
    <a
      href={calendarHash}
      className="change-chip"
      title={d.reason}
      aria-label={label + ": " + d.reason}
    >
      <Status tone={d.outcome === "warn" ? "warn" : "bad"}>
        {label} {untilWords(d.until)}
      </Status>
    </a>
  );
}

// ChangeRefusedDialog opens whenever a freeze window refuses a change,
// wherever it was started: it says why and, as the freeze allows, asks for
// an approval or overrides it with a reason, then tries again.
export function ChangeRefusedDialog() {
  const [refused, setRefused] = useState<ChangeRefused | null>(null);
  useEffect(() => {
    const on = (e: Event) =>
      setRefused((e as CustomEvent<ChangeRefused>).detail);
    window.addEventListener(changeRefusedEvent, on);
    return () => window.removeEventListener(changeRefusedEvent, on);
  }, []);
  if (!refused) return null;
  return (
    <RefusalDialog
      key={String(refused.decision && (refused.decision as Decision).reason)}
      refused={refused}
      onClose={() => setRefused(null)}
    />
  );
}

function RefusalDialog({
  refused,
  onClose,
}: {
  refused: ChangeRefused;
  onClose: () => void;
}) {
  const d = refused.decision as Decision;
  const [mode, setMode] = useState<"" | "request" | "override">("");
  const [reason, setReason] = useState("");
  const [minutes, setMinutes] = useState(60);
  const [incident, setIncident] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState("");
  const approval = d.outcome === "approval";
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      if (mode === "request") {
        const r = await api<ChangeRequest>("/changes/requests", "POST", {
          ...d.change,
          reason,
        });
        setDone(
          `Change request #${r.number} is waiting for an approval. Start the change again once it is approved; it is let through once.`,
        );
      } else {
        const c = d.change;
        const named = !!c && c.servers.length + c.stacks.length > 0;
        await api<Override>("/changes/overrides", "POST", {
          freezeIds: d.freezes.map((f) => f.id),
          scope: {
            everything: !named,
            servers: c?.servers ?? [],
            stacks: c?.stacks ?? [],
            tags: [],
            environments: [],
          },
          classes: c?.class ? [c.class] : [],
          minutes,
          reason,
          incident,
        });
        await refused.retry();
        onClose();
        return;
      }
    } catch (err) {
      if (err instanceof ChangeRefused) {
        setError(err.message);
      } else setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={approval ? "Approval Required" : "Change Frozen"}
      onClose={onClose}
    >
      <div className="change-refusal">
        <p>{d.reason}.</p>
        <ul className="change-freeze-list">
          {d.freezes.map((f) => (
            <li key={f.id}>
              <Status tone={modeTone(f.mode)}>
                {f.title} · {modeLabel(f.mode)} {untilWords(f.until)}
              </Status>
            </li>
          ))}
        </ul>
        {d.change && (
          <p className="muted">
            {classLabel(d.change.class)}: {d.change.label || d.change.kind}
          </p>
        )}
        <ErrorBox error={error} />
        {done ? (
          <>
            <p role="status">{done}</p>
            <div className="form-actions">
              <a href="#Approvals">Open Approvals</a>
              <button type="button" className="primary" onClick={onClose}>
                Close
              </button>
            </div>
          </>
        ) : mode ? (
          <form onSubmit={submit}>
            <Field
              label={mode === "request" ? "Why it cannot wait" : "Reason"}
              hint="10 characters or more. Secrets are redacted."
            >
              <textarea
                value={reason}
                required
                minLength={10}
                maxLength={2000}
                rows={3}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
            {mode === "override" && (
              <div className="form-grid">
                <Field label="For (minutes)">
                  <input
                    type="number"
                    min={1}
                    max={1440}
                    value={minutes}
                    onChange={(e) => setMinutes(Number(e.target.value))}
                  />
                </Field>
                <Field
                  label="Incident"
                  hint={
                    d.requireIncident
                      ? "Required: the incident this override is for."
                      : "Optional: its number or ID."
                  }
                >
                  <input
                    value={incident}
                    required={d.requireIncident}
                    onChange={(e) => setIncident(e.target.value)}
                  />
                </Field>
              </div>
            )}
            {mode === "override" && (
              <p className="muted">
                The override is audited, sent to Alerters and lifts the freeze
                for this change's Servers and Stacks until it ends or is
                revoked.
              </p>
            )}
            <div className="form-actions">
              <button type="button" onClick={() => setMode("")}>
                Back
              </button>
              <button
                type="submit"
                className={mode === "override" ? "danger" : "primary"}
                disabled={busy}
              >
                {mode === "request"
                  ? busy
                    ? "Requesting…"
                    : "Request Approval"
                  : busy
                    ? "Overriding…"
                    : "Override And Retry"}
              </button>
            </div>
          </form>
        ) : (
          <div className="form-actions">
            <a href={calendarHash} onClick={onClose}>
              Open Change Calendar
            </a>
            <button type="button" onClick={onClose}>
              Close
            </button>
            {approval && d.change && (
              <button
                type="button"
                className="primary"
                onClick={() => setMode("request")}
              >
                Request Approval
              </button>
            )}
            {d.canOverride && (
              <button
                type="button"
                className="danger"
                onClick={() => setMode("override")}
              >
                Override Freeze
              </button>
            )}
          </div>
        )}
      </div>
    </Modal>
  );
}
