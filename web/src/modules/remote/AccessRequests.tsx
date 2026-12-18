import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw } from "lucide-react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { poll } from "../../lib/poll";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  cancelRequest,
  loadRequests,
  requestStatus,
  revokeRequest,
  reviewBreakGlass,
  type AccessRequest,
} from "./access-api";
import "./remote.css";

/** AccessRequests lists the person's access requests and break-glass uses
 * (administrators: everyone's). Requests are answered in Approvals. */
export default function AccessRequests({ admin }: { admin: boolean }) {
  const [all, setAll] = useState(false),
    [list, setList] = useState<AccessRequest[] | null>(null),
    [error, setError] = useState(""),
    [ending, setEnding] = useState<{
      request: AccessRequest;
      revoke: boolean;
    } | null>(null),
    [reviewing, setReviewing] = useState<AccessRequest | null>(null);
  async function load() {
    try {
      setList(await loadRequests(all));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    return poll(load, 30000);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [all]);

  return (
    <section className="remote-page">
      <SectionTitle
        helpDoc="remote-access"
        eyebrow="REMOTE ACCESS"
        title="Access Requests"
        description="Time-boxed access you asked for, and break-glass uses. Approvers answer requests in Approvals."
        action={
          <button onClick={() => void load()}>
            <RefreshCw size={16} />
            Refresh
          </button>
        }
      />
      <ErrorBox error={error} />
      {admin && (
        <div className="remote-filters" role="group" aria-label="Show">
          {(
            [
              [false, "My Requests"],
              [true, "Everyone"],
            ] as [boolean, string][]
          ).map(([value, label]) => (
            <button
              key={label}
              className={all === value ? "primary" : ""}
              aria-pressed={all === value}
              onClick={() => setAll(value)}
            >
              {label}
            </button>
          ))}
        </div>
      )}
      <p className="help-text">
        Ask for access from Remote Connections with Request Access. A request an
        approver accepts lets you open the connection for the minutes you asked,
        from the moment it is approved; open sessions end when it does.
      </p>
      {list === null ? (
        !error && <p className="muted">Loading requests…</p>
      ) : list.length === 0 ? (
        <Empty title="No Access Requests">
          Requests you make from Remote Connections appear here.
        </Empty>
      ) : (
        <TableWrap label="Access requests">
          <table className="remote-table">
            <thead>
              <tr>
                <th scope="col">Connection</th>
                {all && <th scope="col">Person</th>}
                <th scope="col">Asked</th>
                <th scope="col">State</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((q) => {
                const status = requestStatus(q);
                return (
                  <tr key={q.id}>
                    <td>
                      <strong className="remote-name">
                        {q.connectionName}
                      </strong>
                      <small className="remote-sub">
                        {q.breakGlass ? "Break-glass · " : ""}
                        {q.minutes} minutes · {q.reason}
                      </small>
                    </td>
                    {all && <td>{q.username}</td>}
                    <td>
                      <time dateTime={q.createdAt}>
                        {formatDateTime(q.createdAt)}
                      </time>
                    </td>
                    <td>
                      <span className="remote-tags">
                        <Badge tone={status.tone}>{status.label}</Badge>
                        {q.breakGlass && <Badge tone="bad">Break-Glass</Badge>}
                        {q.reviewState === "pending" && (
                          <Badge tone="warn">Review Due</Badge>
                        )}
                      </span>
                      {q.active && q.expiresAt && (
                        <small className="remote-sub">
                          Until {formatDateTime(q.expiresAt)}
                        </small>
                      )}
                      {q.responder && !q.breakGlass && (
                        <small className="remote-sub">
                          By {q.responder}
                          {q.response ? ": " + q.response : ""}
                        </small>
                      )}
                      {q.reviewState === "reviewed" && q.reviewedBy && (
                        <small className="remote-sub">
                          Reviewed by {q.reviewedBy}: {q.reviewNote}
                        </small>
                      )}
                    </td>
                    <td className="remote-actions">
                      <div className="remote-actions-row">
                        {q.canCancel && (
                          <button
                            onClick={() =>
                              setEnding({ request: q, revoke: false })
                            }
                            aria-label={
                              (q.state === "pending"
                                ? "Cancel Request for "
                                : "End Access to ") + q.connectionName
                            }
                          >
                            {q.state === "pending"
                              ? "Cancel Request"
                              : "End Access"}
                          </button>
                        )}
                        {q.canRevoke && q.userId !== "" && !q.canCancel && (
                          <button
                            className="danger"
                            onClick={() =>
                              setEnding({ request: q, revoke: true })
                            }
                            aria-label={`Revoke ${q.username}'s access to ${q.connectionName}`}
                          >
                            Revoke Access
                          </button>
                        )}
                        {q.canReview && (
                          <button
                            onClick={() => setReviewing(q)}
                            aria-label={`Review ${q.username}'s break-glass use on ${q.connectionName}`}
                          >
                            Review
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {ending && (
        <EndDialog
          request={ending.request}
          revoke={ending.revoke}
          onClose={() => setEnding(null)}
          onDone={() => {
            setEnding(null);
            void load();
          }}
        />
      )}
      {reviewing && (
        <ReviewDialog
          request={reviewing}
          onClose={() => setReviewing(null)}
          onDone={() => {
            setReviewing(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

function EndDialog({
  request,
  revoke,
  onClose,
  onDone,
}: {
  request: AccessRequest;
  revoke: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const pending = request.state === "pending";
  const title = revoke
    ? "Revoke Access"
    : pending
      ? "Cancel Request"
      : "End Access";
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      if (revoke) await revokeRequest(request.id, reason);
      else await cancelRequest(request.id, reason);
      onDone();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <form onSubmit={submit}>
        <p>
          {pending
            ? `This withdraws the request for ${request.connectionName}.`
            : `This ends access to ${request.connectionName} now. Open sessions it allowed end too.`}
        </p>
        <Field label="Reason">
          <input
            value={reason}
            maxLength={500}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Keep It
          </button>
          <button className="danger" disabled={busy}>
            {title}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ReviewDialog({
  request,
  onClose,
  onDone,
}: {
  request: AccessRequest;
  onClose: () => void;
  onDone: () => void;
}) {
  const [note, setNote] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <Modal title="Review Break-Glass Use" onClose={onClose}>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          try {
            await reviewBreakGlass(request.id, note);
            onDone();
          } catch (err) {
            setError(message(err));
            setBusy(false);
          }
        }}
      >
        <p>
          {request.username} opened {request.connectionName} with break-glass
          access on {formatDateTime(request.createdAt)}. Reason given:{" "}
          {request.reason}
        </p>
        <p className="help-text">
          Replay the sessions under Session Recordings before you sign this off.
        </p>
        <Field label="Review Note" required>
          <textarea
            value={note}
            required
            maxLength={500}
            rows={3}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Mark Reviewed
          </button>
        </div>
      </form>
    </Modal>
  );
}
