import { useState, type FormEvent } from "react";
import { message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { askAccess } from "./access-api";

/** AccessAsk asks for time-boxed access to a connection, or uses
 * break-glass on it (emergency access at once, with a reason). */
export default function AccessAsk({
  connection,
  breakGlass,
  onClose,
  onDone,
}: {
  connection: { id: string; name: string };
  breakGlass: boolean;
  onClose: () => void;
  onDone: (text: string) => void;
}) {
  const [minutes, setMinutes] = useState(60),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const least = breakGlass ? 20 : 10;
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (reason.trim().length < least) {
      setError(`Give a reason of at least ${least} characters.`);
      return;
    }
    setBusy(true);
    try {
      await askAccess({
        connectionId: connection.id,
        minutes,
        reason: reason.trim(),
        breakGlass,
      });
      onDone(
        breakGlass
          ? `Break-glass access to ${connection.name} is on. A critical alert was raised.`
          : `Access to ${connection.name} was requested. It appears in Access Requests.`,
      );
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={breakGlass ? "Break Glass" : "Request Access"}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        {breakGlass ? (
          <p className="remote-warning">
            Use break-glass only in an emergency. It opens {connection.name} at
            once without approval, raises a critical alert, is recorded in the
            audit trail and waits for a review.
          </p>
        ) : (
          <p>
            Ask to open {connection.name}. An approver answers in Approvals; the
            time starts once it is approved.
          </p>
        )}
        {!breakGlass && (
          <Field label="For (Minutes)">
            <select
              value={minutes}
              onChange={(e) => setMinutes(Number(e.target.value))}
            >
              {[15, 30, 60, 120, 240, 480, 1440].map((m) => (
                <option key={m} value={m}>
                  {m < 60
                    ? `${m} Minutes`
                    : m === 60
                      ? "1 Hour"
                      : `${m / 60} Hours`}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Reason" required>
          <textarea
            value={reason}
            required
            minLength={least}
            maxLength={500}
            rows={3}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className={breakGlass ? "danger" : "primary"} disabled={busy}>
            {breakGlass ? "Break Glass" : "Request Access"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
