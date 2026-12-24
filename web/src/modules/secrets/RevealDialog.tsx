// RevealDialog shows one secret's value after a written reason. Core asks
// for a recent sign-in (the app's own dialog, lib/api) and records the
// reveal before it answers. The value lives in this dialog's state only: it
// is dropped when it is hidden, when the time is up and when the dialog
// closes, and it is never put in the page cache, the address or storage.
import { useEffect, useReducer, useRef, useState } from "react";
import { Copy, EyeOff } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  clearCopied,
  reasonProblem,
  revealStep,
  type RevealState,
  type Revealed,
} from "./model";

/** RevealView draws a reveal's state; the dialog around it does the work. */
export function RevealView({
  name,
  state,
  secondApprover,
  approved = false,
  tenant = false,
  breakGlass = false,
  mine = false,
  reason,
  onReason,
  onSend,
  onHide,
  onCopy,
  onClose,
}: {
  name: string;
  state: RevealState;
  secondApprover: boolean;
  /** approved: another administrator said yes already, so no reason is
   * asked again. */
  approved?: boolean;
  /** tenant: one of a tenant's own secrets, answered by its Admins. */
  tenant?: boolean;
  /** breakGlass: shown at once, and everybody hears of it. */
  breakGlass?: boolean;
  /** mine: asked by somebody who is no administrator. */
  mine?: boolean;
  reason: string;
  onReason: (reason: string) => void;
  onSend: () => void;
  onHide: () => void;
  onCopy: () => void;
  onClose: () => void;
}) {
  if (state.step === "shown")
    return (
      <>
        <Field label={`Value of ${name}`}>
          <textarea
            className="secret-value"
            readOnly
            rows={Math.min(8, state.value.split("\n").length + 1)}
            value={state.value}
            spellCheck={false}
            autoComplete="off"
          />
        </Field>
        <p className="muted" role="timer">
          Hidden in {state.left} {state.left === 1 ? "second" : "seconds"}.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onCopy}>
            <Copy size={16} aria-hidden="true" /> Copy Value
          </button>
          <button type="button" className="primary" onClick={onHide}>
            <EyeOff size={16} aria-hidden="true" /> Hide Value
          </button>
        </div>
      </>
    );
  if (state.step === "waiting" || state.step === "hidden")
    return (
      <>
        <p role="status">
          {state.step === "waiting"
            ? tenant
              ? "Waiting for another Owner or Admin to approve this on the Secrets tab. Once approved, open it under Reveal Requests. It can be opened once."
              : mine
                ? "Waiting for an administrator to approve this. Once approved, open it under Your Reveals. It can be opened once."
                : "Waiting for another administrator to approve this under Approvals. Once approved, open it from this secret's requests. It can be opened once."
            : "The value is hidden again."}
        </p>
        <div className="form-actions">
          <button type="button" className="primary" onClick={onClose}>
            Close
          </button>
        </div>
      </>
    );
  const sending = state.step === "sending";
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        onSend();
      }}
    >
      {state.step === "ask" && <ErrorBox error={state.error} />}
      {approved ? (
        <p>This reveal is approved. The value can be opened once.</p>
      ) : (
        <>
          {breakGlass && (
            <p className="notice warning" role="status">
              For emergencies. Every administrator and the owner are told at
              once, a critical alert opens, and your reason is recorded.
            </p>
          )}
          <p className="help-text">
            {secondApprover
              ? "Another administrator approves the reveal first. Your name and reason are recorded in the audit trail."
              : "Your name and reason are recorded in the audit trail before the value is shown."}
          </p>
          <Field label="Reason" hint="5 to 500 characters." required>
            <textarea
              rows={3}
              minLength={5}
              maxLength={500}
              required
              value={reason}
              onChange={(e) => onReason(e.target.value)}
            />
          </Field>
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          type="submit"
          className="primary"
          busy={sending}
          disabled={!approved && !!reasonProblem(reason)}
        >
          {approved
            ? "Open Value"
            : breakGlass
              ? "Break Glass and Reveal"
              : secondApprover
                ? "Ask for Approval"
                : "Reveal Value"}
        </Button>
      </div>
    </form>
  );
}

export default function RevealDialog({
  id,
  name,
  secondApprover,
  request,
  tenant = false,
  breakGlass = false,
  mine = false,
  onClose,
}: {
  id: string;
  name: string;
  secondApprover: boolean;
  /** request is an approved request to open instead of asking anew. */
  request?: string;
  /** tenant reveals one of the current tenant's own secrets. */
  tenant?: boolean;
  /** breakGlass reveals at once what needs a second administrator. */
  breakGlass?: boolean;
  mine?: boolean;
  /** onClose hears whether anything was asked, so the page reads again. */
  onClose: (asked: boolean) => void;
}) {
  const [state, dispatch] = useReducer(revealStep, {
      step: "ask",
      error: "",
    } as RevealState),
    [reason, setReason] = useState(""),
    [asked, setAsked] = useState(false),
    [copied, setCopied] = useState("");
  const shown = state.step === "shown";
  useEffect(() => {
    if (!shown) return;
    const t = setInterval(() => dispatch({ type: "tick" }), 1000);
    return () => clearInterval(t);
  }, [shown]);
  // The clipboard outlives the dialog, so what was copied from it goes when
  // the value is hidden, however that happens.
  const taken = useRef("");
  useEffect(() => {
    if (!shown) return;
    return () => {
      const value = taken.current;
      taken.current = "";
      if (!value) return;
      const clear = () =>
        void clearCopied(navigator.clipboard, value).then((gone) =>
          setCopied(
            gone
              ? "The clipboard no longer holds the value."
              : "The browser did not allow clearing the clipboard. Copy something else over the value.",
          ),
        );
      // Browsers let only the page in use touch the clipboard, and the
      // value was copied to be pasted elsewhere.
      if (document.hasFocus()) clear();
      else window.addEventListener("focus", clear, { once: true });
    };
  }, [shown]);
  async function send() {
    dispatch({ type: "send" });
    try {
      const base = tenant ? "/tenant/secrets" : "/secrets";
      const answer = request
        ? await api<Revealed>(
            tenant
              ? `/tenant/secret-requests/${request}/open`
              : `${base}/${id}/reveal/${request}/open`,
            "POST",
          )
        : await api<Revealed>(
            `${base}/${id}/${breakGlass ? "break-glass" : "reveal"}`,
            "POST",
            { reason },
          );
      setAsked(true);
      dispatch({ type: "answer", answer });
    } catch (e) {
      dispatch({ type: "fail", error: message(e) });
    }
  }
  async function copy() {
    if (state.step !== "shown") return;
    taken.current = state.value;
    try {
      await navigator.clipboard.writeText(state.value);
      setCopied(
        "Copied. The clipboard is cleared when the value is hidden here.",
      );
    } catch {
      taken.current = "";
      setCopied("The browser did not allow copying. Select the value instead.");
    }
  }
  return (
    <Modal
      title={`${breakGlass ? "Break Glass for" : "Reveal"} “${name}”`}
      onClose={() => onClose(asked)}
    >
      <RevealView
        name={name}
        state={state}
        secondApprover={secondApprover}
        approved={!!request}
        tenant={tenant}
        breakGlass={breakGlass}
        mine={mine}
        reason={reason}
        onReason={setReason}
        onSend={() => void send()}
        onHide={() => dispatch({ type: "hide" })}
        onCopy={() => void copy()}
        onClose={() => onClose(asked)}
      />
      <p className="small muted" role="status">
        {copied}
      </p>
    </Modal>
  );
}
