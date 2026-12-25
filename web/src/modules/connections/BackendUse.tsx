// What Core does with a secret backend beyond reading: its health, what it
// can do, the transit key that wraps workspace keys and the database
// accounts it lent (docs/SECRETS.md "Secrets backends").
import { useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, Status, type Tone } from "../../components/workspace";

export type Capabilities = {
  read: boolean;
  write: boolean;
  rotate: boolean;
  dynamic: boolean;
  transit: boolean;
};
export type Health = {
  state: "" | "ok" | "sealed" | "unreachable" | "refused" | "unchecked";
  message: string;
  serverVersion: string;
  tokenExpiresAt: string | null;
  checkedAt: string | null;
};
export type Lease = {
  id: string;
  backend: string;
  role: string;
  resourceName: string;
  jobId: string;
  state: "pending" | "active" | "revoked" | "expired" | "unknown";
  renewals: number;
  issuedAt: string;
  expiresAt: string;
  endedAt: string | null;
  error: string;
};

const canDo: [keyof Capabilities, string][] = [
  ["read", "Read"],
  ["write", "Write"],
  ["rotate", "Rotate"],
  ["dynamic", "Database Accounts"],
  ["transit", "Transit"],
];

/** abilities names what Core can do with a backend. */
export const abilities = (c: Capabilities) =>
  canDo
    .filter(([k]) => c[k])
    .map(([, label]) => label)
    .join(", ");

const states: Record<Health["state"], { text: string; tone: Tone }> = {
  "": { text: "Not Checked Yet", tone: "neutral" },
  ok: { text: "Healthy", tone: "good" },
  sealed: { text: "Sealed", tone: "bad" },
  unreachable: { text: "Unreachable", tone: "bad" },
  refused: { text: "Sign-In Refused", tone: "bad" },
  unchecked: { text: "Sign-In Not Checked", tone: "warn" },
};

export function HealthCell({ health }: { health: Health }) {
  const s = states[health.state];
  return (
    <>
      <Status tone={s.tone}>{s.text}</Status>
      {health.message && <div className="muted">{health.message}</div>}
      {health.tokenExpiresAt && (
        <div className="muted">
          Token ends {formatDateTime(health.tokenExpiresAt)}
        </div>
      )}
      {health.checkedAt && (
        <div className="muted">
          Checked <Ago at={health.checkedAt} />
        </div>
      )}
    </>
  );
}

type Moved = {
  moved: number;
  left: number;
  error: string;
  waiting?: boolean;
};

/** movedText says what became of the workspace keys. */
export const movedText = (m: Moved) =>
  `${m.moved} ${m.moved === 1 ? "workspace key" : "workspace keys"} moved.` +
  (m.left ? ` ${m.left} could not be moved: ${m.error} Try again.` : "");

/** TransitDialog wraps the workspaces' encryption keys with a backend's
 * transit key, rotates that key, or stops wrapping. */
export function TransitDialog({
  backend,
  onClose,
}: {
  backend: { id: string; name: string; transitKey: string };
  onClose: () => void;
}) {
  const [key, setKey] = useState(backend.transitKey),
    [on, setOn] = useState(!!backend.transitKey),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [stopping, setStopping] = useState(false),
    [reason, setReason] = useState("");
  async function run(action: "wrap" | "rotate" | "unwrap") {
    if (
      action === "wrap" &&
      !(await confirmAction({
        title: `Wrap Workspace Keys with ${backend.name}?`,
        body: `Credentials then open only while ${backend.name} answers. If its transit key is lost, every Credential is lost with it. Back up ${backend.name} first.`,
        confirmLabel: "Wrap Keys",
      }))
    )
      return;
    setBusy(true);
    setNotice("");
    try {
      const got = await api<Moved>(
        `/secret-backends/${backend.id}/transit`,
        "POST",
        { action, key: key.trim(), reason: reason.trim() },
      );
      if (got.waiting) {
        setError("");
        setNotice(
          "Another administrator was asked. Choose Stop Wrapping again once it is approved.",
        );
        setBusy(false);
        return;
      }
      setStopping(false);
      setOn(action !== "unwrap" || got.left > 0);
      setError(got.left ? movedText(got) : "");
      setNotice(got.left ? "" : movedText(got));
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  return (
    <Modal title={`Workspace Keys in ${backend.name}`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void run("wrap");
        }}
      >
        <ErrorBox error={error} />
        {notice && (
          <div className="notice" role="status">
            {notice}
          </div>
        )}
        <p className="help-text">
          A transit key encrypts each workspace's encryption key once more. The
          database and Core's master key together then no longer open a
          Credential. {backend.name} never sees a workspace key itself.
        </p>
        <Field
          label="Transit Key"
          hint="mount/key, such as transit/wemanageit."
        >
          <input
            required
            pattern="[A-Za-z0-9_\-]+/[A-Za-z0-9_.\-]+"
            autoComplete="off"
            spellCheck={false}
            disabled={on || busy}
            value={key}
            onChange={(e) => setKey(e.target.value)}
          />
        </Field>
        {on && (
          <p className="notice warning">
            Every Credential depends on this transit key. If it is lost, no
            backup of Core opens them. Keep a backup of {backend.name} and its
            unseal keys outside Core.
          </p>
        )}
        {stopping && (
          <>
            <p className="notice warning">
              The database and Core's master key together then open every
              Credential again. Another administrator has to approve this.
            </p>
            <Field label="Reason" hint="5 to 500 characters.">
              <textarea
                rows={2}
                maxLength={500}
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
          {on ? (
            <>
              <button
                type="button"
                disabled={busy || (stopping && reason.trim().length < 5)}
                onClick={() =>
                  stopping ? void run("unwrap") : setStopping(true)
                }
              >
                Stop Wrapping
              </button>
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={() => void run("rotate")}
              >
                Rotate Transit Key
              </button>
            </>
          ) : (
            <Button
              type="submit"
              className="primary"
              busy={busy}
              busyLabel="Wrapping…"
            >
              Wrap Workspace Keys
            </Button>
          )}
        </div>
      </form>
    </Modal>
  );
}

const leaseStates: Record<Lease["state"], { text: string; tone: Tone }> = {
  pending: { text: "Being Lent", tone: "neutral" },
  active: { text: "Active", tone: "good" },
  revoked: { text: "Revoked", tone: "neutral" },
  expired: { text: "Expired", tone: "neutral" },
  unknown: { text: "Not Known", tone: "warn" },
};

export function LeasesTable({
  leases,
  onRevoke,
}: {
  leases: Lease[];
  onRevoke: (l: Lease) => void;
}) {
  return (
    <TableWrap className="flush">
      <table className="cn-backends" aria-label="Lent database accounts">
        <thead>
          <tr>
            <th>Resource</th>
            <th>Role</th>
            <th>Lent</th>
            <th>Ends</th>
            <th>State</th>
            <th>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {leases.map((l) => (
            <tr key={l.id}>
              <th scope="row">{l.resourceName}</th>
              <td>
                {l.backend}
                <div className="muted">{l.role}</div>
              </td>
              <td>
                <Ago at={l.issuedAt} />
                <div className="muted">
                  {l.jobId ? "For a run" : "For a test or a page"}
                </div>
              </td>
              <td>
                {l.endedAt ? (
                  <Ago at={l.endedAt} />
                ) : (
                  formatDateTime(l.expiresAt)
                )}
              </td>
              <td>
                <Status tone={leaseStates[l.state].tone}>
                  {leaseStates[l.state].text}
                </Status>
                {l.error && <div className="muted">{l.error}</div>}
              </td>
              <td>
                {l.state === "active" && (
                  <button
                    type="button"
                    aria-label={`Revoke the account of ${l.resourceName}`}
                    onClick={() => onRevoke(l)}
                  >
                    Revoke
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

/** Leases lists the accounts backends lent to runs; nothing while there
 * are none. */
export function Leases() {
  const read = useList<Lease[]>("/secret-leases");
  const [error, setError] = useState("");
  if (!read.data?.length && !read.error) return null;
  async function revoke(l: Lease) {
    if (
      !(await confirmAction({
        title: `Revoke the Account of ${l.resourceName}?`,
        body: "The database drops the account at once. A run that uses it fails.",
        confirmLabel: "Revoke Account",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/secret-leases/${l.id}/revoke`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void read.reload();
  }
  return (
    <Panel title="Lent Database Accounts" className="cn-backends-panel" flush>
      <ErrorBox error={error || (read.error ? message(read.error) : "")} />
      <LeasesTable leases={read.data ?? []} onRevoke={(l) => void revoke(l)} />
    </Panel>
  );
}
