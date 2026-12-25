import { useEffect, useRef, useState, type FormEvent } from "react";
import { KeyRound, ShieldCheck } from "lucide-react";
import { api, message, onStepUp } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { ceremony, type Ceremony } from "./passkeys";

type Begin = {
  challenge: string;
  totp: boolean;
  passkey: boolean;
  password: boolean;
  options?: Ceremony["options"];
};
type Pending = {
  operation: string;
  reason: string;
  resolve: (proof: string | null) => void;
};

/** Confirms it's you inside the app, instead of signing out and in: a
 * sensitive operation, or a session below its role's required assurance,
 * asks for a second factor (or the password when none is set up). The
 * proof it returns is bound to that one request. */
export default function StepUp() {
  const [pending, setPending] = useState<Pending | null>(null),
    [begin, setBegin] = useState<Begin | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const queue = useRef<Pending[]>([]);
  useEffect(() => {
    onStepUp(
      (operation, reason) =>
        new Promise((resolve) => {
          const p = { operation, reason, resolve };
          if (queue.current.length === 0) setPending(p);
          queue.current.push(p);
        }),
    );
    return () => onStepUp(null);
  }, []);
  useEffect(() => {
    if (!pending) return;
    setBegin(null);
    setError("");
    api<Begin>("/me/step-up", "POST", { operation: pending.operation })
      .then(setBegin)
      .catch((e) => setError(message(e)));
  }, [pending]);
  function done(proof: string | null) {
    const current = queue.current.shift();
    current?.resolve(proof);
    setPending(queue.current[0] ?? null);
  }
  async function finish(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!begin) return;
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      const r = await api<{ proof?: string }>("/me/step-up/finish", "POST", {
        challenge: begin.challenge,
        code: String(f.get("code") ?? ""),
        password: String(f.get("password") ?? ""),
      });
      done(r.proof ?? "");
    } catch (err) {
      setError(message(err));
      // A failed attempt uses up the challenge: start a fresh one.
      api<Begin>("/me/step-up", "POST", { operation: pending?.operation ?? "" })
        .then(setBegin)
        .catch(() => undefined);
    } finally {
      setBusy(false);
    }
  }
  async function usePasskey() {
    if (!begin?.options) return;
    setBusy(true);
    try {
      const r = await ceremony<{ proof?: string }>(
        { challenge: begin.challenge, options: begin.options },
        "/me/step-up/finish",
        false,
      );
      done(r.proof ?? "");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  if (!pending) return null;
  return (
    <Modal title="Confirm It’s You" onClose={() => done(null)}>
      <div className="step-up">
        <p>
          {pending.operation
            ? "This change needs a fresh confirmation. It applies to this one request."
            : pending.reason ||
              "Your role needs a stronger sign-in for this session."}
        </p>
        <ErrorBox error={error} />
        {!begin ? (
          !error && <p className="muted">Preparing…</p>
        ) : (
          <>
            {begin.passkey && begin.options && (
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={() => void usePasskey()}
              >
                <KeyRound size={16} aria-hidden="true" />
                Use a Passkey
              </button>
            )}
            {(begin.totp || begin.password) && (
              <form className="form-stack" onSubmit={finish}>
                {begin.totp ? (
                  <Field label="Authenticator code">
                    <input
                      name="code"
                      inputMode="numeric"
                      autoComplete="one-time-code"
                      pattern="[0-9]{6}"
                      maxLength={6}
                      required
                      autoFocus={!begin.passkey}
                    />
                  </Field>
                ) : (
                  <Field
                    helpDoc="auth"
                    label="Password"
                    hint="Set up an authenticator app or passkey under Settings, Your Account to confirm with it instead."
                  >
                    <input
                      name="password"
                      type="password"
                      autoComplete="current-password"
                      required
                      autoFocus
                    />
                  </Field>
                )}
                <div className="form-actions">
                  <button type="button" onClick={() => done(null)}>
                    Cancel
                  </button>
                  <button
                    className={begin.passkey ? "" : "primary"}
                    disabled={busy}
                  >
                    <ShieldCheck size={16} aria-hidden="true" />
                    Confirm
                  </button>
                </div>
              </form>
            )}
          </>
        )}
      </div>
    </Modal>
  );
}
