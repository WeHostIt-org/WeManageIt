// Master Key: replace the key that seals every stored secret, while Core
// keeps running (docs/MASTER-KEY.md). It shows key IDs, never a key.
import { useEffect, useState, type ReactNode } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Button } from "../../components/Button";
import { ErrorBox, Modal } from "../../components/ui";
import { Facts, Panel, Status } from "../../components/workspace";
import { Loaded } from "./Loaded";
import { ReasonField } from "./Rotation";
import { reasonProblem } from "./model";

export type Phase = "idle" | "prepared" | "running" | "verified" | "reverting";
export type Step = "prepare" | "start" | "commit" | "revert";

export type MasterKey = {
  phase: Phase;
  current: string;
  next: string;
  message: string;
  available: boolean;
  needsFile: string;
  done: number;
  total: number;
  report: {
    tables:
      | { table: string; left: number; unknown?: string[]; error?: string }[]
      | null;
    read: number;
    left: number;
    verifiedAt: string | null;
  } | null;
  cores: { id: string; ready: boolean }[];
  history: {
    id: string;
    from: string;
    to: string;
    username: string;
    reason: string;
    approver: string;
    state: "running" | "committed" | "reverted";
    startedAt: string;
    endedAt: string | null;
  }[];
  needsApproval: boolean;
  pending: { kind: string; username: string; reason: string } | null;
};

const phaseText: Record<Phase, string> = {
  idle: "In Use",
  prepared: "New Key Prepared",
  running: "Moving Secrets",
  verified: "Verified",
  reverting: "Going Back",
};

const historyText = {
  running: "Under Way",
  committed: "Committed",
  reverted: "Reverted",
};

const stepText: Record<Step, { title: string; body: string; busy: string }> = {
  prepare: {
    title: "Prepare a New Key",
    body: "Core makes a new master key and writes it next to the old one in its data directory. Nothing is sealed with it yet. Back up the data directory afterwards.",
    busy: "Preparing…",
  },
  start: {
    title: "Start Moving Secrets",
    body: "New secrets are sealed with the new key from now on, and the others are moved to it. Everything keeps working. You can go back until you commit.",
    busy: "Starting…",
  },
  commit: {
    title: "Commit the New Key",
    body: "The new key replaces the old one for good. Make sure that a backup of the data directory has the new key: database backups from now on need it. Keep the old key for as long as you keep older database backups.",
    busy: "Committing…",
  },
  revert: {
    title: "Go Back to the Old Key",
    body: "Everything is moved back to the old key, and the new key is deleted.",
    busy: "Going Back…",
  },
};

/** staysText is what keeps the old key, or ends with it, told before a
 *  replacement starts (docs/MASTER-KEY.md). */
export const staysText = [
  "Links to unsubscribe in e-mails that were sent already keep working. Whoever has the old key could unsubscribe somebody with it, and nothing else.",
  "Infrastructure plans that wait for an apply, and CrowdSec plans, have to be made again after the commit.",
  "Audit entries from before the commit keep their digests. The commit fixes them with the new key, so nobody can change them with the old one.",
  "Database backups and copies made earlier still open with the old key.",
];

/** steps are what can be done now, the main one first. */
export function steps(
  m: Pick<MasterKey, "phase" | "available" | "needsFile">,
): Step[] {
  switch (m.phase) {
    case "idle":
      return m.available && !m.needsFile ? ["prepare"] : [];
    case "prepared":
      return ["start", "revert"];
    case "running":
      return ["revert"];
    case "verified":
      return ["commit", "revert"];
  }
  return [];
}

export function MasterKeyTab() {
  const read = useList<MasterKey>("/secrets/master-key"),
    [step, setStep] = useState<Step | null>(null),
    [notice, setNotice] = useState("");
  const m = read.data;
  const busy =
    m?.phase === "running" || m?.phase === "reverting" || !!m?.pending;
  useEffect(() => {
    if (!busy) return;
    const t = setInterval(() => void read.reload(), 5000);
    return () => clearInterval(t);
  }, [busy]);
  return (
    <Loaded read={read} label="Loading the master key…">
      {(m) => (
        <>
          {notice && (
            <div className="notice" role="status">
              {notice}
            </div>
          )}
          {m.needsFile && (
            <p className="notice warning" role="status">
              Core uses the key {m.current} from <code>master.key.next</code> in
              its data directory. Copy that file over <code>{m.needsFile}</code>
              . Until then Core needs both files.
            </p>
          )}
          {m.pending && (
            <p className="notice warning" role="status">
              {m.pending.username} asked to{" "}
              {m.pending.kind.endsWith("commit")
                ? "commit the new key"
                : "start moving secrets"}
              . Another administrator has to approve it under Approvals. Reason:{" "}
              {m.pending.reason}
            </p>
          )}
          <Panel title="Master Key">
            <p className="help-text">
              This key seals every secret Core stores. Replace it when somebody
              who could read Core's data directory leaves, or when a copy may
              have leaked.
            </p>
            <Facts
              items={
                [
                  [
                    "State",
                    <Status
                      key="state"
                      tone={
                        m.phase === "idle" || m.phase === "verified"
                          ? "good"
                          : "warn"
                      }
                    >
                      {phaseText[m.phase]}
                    </Status>,
                  ],
                  ["Key", <code key="key">{m.current}</code>],
                  ...(m.next
                    ? [["New Key", <code key="next">{m.next}</code>]]
                    : []),
                ] as [string, ReactNode][]
              }
            />
            {(m.phase === "running" || m.phase === "reverting") && (
              <div role="status">
                <progress
                  aria-label="Tables done"
                  max={Math.max(m.total, 1)}
                  value={m.done}
                />{" "}
                {m.done} of {m.total} tables
                {m.message && <p>{m.message}</p>}
              </div>
            )}
            {m.phase === "prepared" && m.cores.some((c) => !c.ready) && (
              <p className="notice warning" role="status">
                {m.cores.filter((c) => !c.ready).length} of {m.cores.length}{" "}
                Cores do not have the new key yet. Copy{" "}
                <code>master.key.next</code> from this Core's data directory
                into theirs.
              </p>
            )}
            {!m.available && (
              <p className="notice warning" role="status">
                This Core has no data directory it could keep a new key in.
              </p>
            )}
            {(m.phase === "idle" || m.phase === "prepared") && (
              <details>
                <summary>What Does Not Move</summary>
                <ul>
                  {staysText.map((s) => (
                    <li key={s}>{s}</li>
                  ))}
                </ul>
              </details>
            )}
            <div className="form-actions">
              {steps(m).map((s, i) => (
                <button
                  key={s}
                  type="button"
                  className={i === 0 && s !== "revert" ? "primary" : ""}
                  disabled={!!m.pending && s !== "revert"}
                  onClick={() => {
                    setNotice("");
                    setStep(s);
                  }}
                >
                  {stepText[s].title}
                </button>
              ))}
            </div>
          </Panel>
          {m.report && <ReportPanel report={m.report} />}
          {m.history.length > 0 && <History list={m.history} />}
          {step && (
            <StepDialog
              step={step}
              approval={
                m.needsApproval && (step === "start" || step === "commit")
              }
              onClose={() => setStep(null)}
              onDone={(waiting) => {
                setStep(null);
                setNotice(
                  waiting
                    ? "Another administrator was asked to approve it."
                    : "Done.",
                );
                void read.reload();
              }}
            />
          )}
        </>
      )}
    </Loaded>
  );
}

function ReportPanel({ report }: { report: NonNullable<MasterKey["report"]> }) {
  const tables = report.tables ?? [];
  return (
    <Panel title="Verification Report">
      <p>
        {report.left === 0 ? (
          <Status tone="good">No value is left under the other key</Status>
        ) : (
          <Status tone="bad">{report.left} values are not moved yet</Status>
        )}{" "}
        {report.verifiedAt && formatDateTime(report.verifiedAt)}
      </p>
      {tables.length > 0 && (
        <ul className="plain-list">
          {tables.map((t) => (
            <li key={t.table}>
              <code>{t.table}</code>: {t.left > 0 && `${t.left} left. `}
              {t.error}
              {(t.unknown?.length ?? 0) > 0 &&
                `Text in ${t.unknown!.join(", ")} looks sealed and is not Core's. It was left as it is.`}
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

function History({ list }: { list: MasterKey["history"] }) {
  return (
    <Panel title="Earlier Replacements">
      <div className="table-scroll">
        <table aria-label="Earlier replacements">
          <thead>
            <tr>
              <th>STARTED</th>
              <th>KEYS</th>
              <th>BY</th>
              <th>REASON</th>
              <th>STATE</th>
            </tr>
          </thead>
          <tbody>
            {list.map((h) => (
              <tr key={h.id}>
                <td>{formatDateTime(h.startedAt)}</td>
                <td>
                  <code>{h.from}</code> to <code>{h.to}</code>
                </td>
                <td>
                  {h.username}
                  {h.approver && (
                    <div className="muted">Approved by {h.approver}</div>
                  )}
                </td>
                <td>{h.reason}</td>
                <td>
                  <Status tone={h.state === "committed" ? "good" : "neutral"}>
                    {historyText[h.state]}
                  </Status>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Panel>
  );
}

function StepDialog({
  step,
  approval,
  onClose,
  onDone,
}: {
  step: Step;
  approval: boolean;
  onClose: () => void;
  onDone: (waiting: boolean) => void;
}) {
  const [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const text = stepText[step];
  async function save() {
    setBusy(true);
    try {
      await api("/secrets/master-key/" + step, "POST", { reason });
      onDone(approval);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={text.title} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <p>{text.body}</p>
        {approval && <p>Another administrator has to approve this first.</p>}
        <ReasonField value={reason} onChange={setReason} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="submit"
            className={step === "revert" ? "danger" : "primary"}
            busy={busy}
            busyLabel={text.busy}
            disabled={!!reasonProblem(reason)}
          >
            {text.title}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
