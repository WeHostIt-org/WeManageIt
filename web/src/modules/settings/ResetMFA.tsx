import { useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";

// ResetMFA removes another person's second factors, for someone who lost
// them, after asking why; they are signed out everywhere and set up again
// at their next sign-in.
export function ResetMFA({
  user,
  onClose,
  onDone,
}: {
  user: { id: string; username: string };
  onClose: () => void;
  onDone: (message: string) => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const reason = new FormData(e.currentTarget).get("reason");
    setBusy(true);
    try {
      await api(`/users/${user.id}/mfa/reset`, "POST", { reason });
      onDone(
        `Second factors of ${user.username} removed; they are signed out and set up again at their next sign-in.`,
      );
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={"Reset second factors of " + user.username + "?"}
      onClose={() => !busy && onClose()}
    >
      <p>
        This removes their authenticator, passkeys and recovery codes and signs
        them out everywhere. Confirm who is asking first: whoever controls the
        password can then sign in with it alone until they set up again.
      </p>
      <ErrorBox error={error} />
      <form onSubmit={submit}>
        <Field
          label="Reason"
          hint="Recorded in Activity, such as how you confirmed who asked."
        >
          <input name="reason" required minLength={5} maxLength={500} />
        </Field>
        <button className="destructive" disabled={busy}>
          Reset second factors
        </button>
      </form>
    </Modal>
  );
}
