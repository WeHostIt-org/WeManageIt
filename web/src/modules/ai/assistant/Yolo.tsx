// YOLO Mode (docs/YOLO-MODE.md): turning it on step by step in the chat,
// the banner on every page while it is on, and what it did once it ended.
// Every step is checked by the server (internal/modules/ai/yolo.go).
import { useCallback, useEffect, useRef, useState } from "react";
import { Check, Hand, Zap } from "lucide-react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import { Status } from "../../../components/workspace";
import { pageHash } from "../../../lib/workspaces";
import { newConversation, snapshot } from "./store";
import {
  clock,
  lasted,
  lengthLabel,
  lengthText,
  phrase,
  phraseOk,
  runsUnasked,
  secondsLeft,
  stillAsks,
  usd,
  type Yolo,
  type YoloState,
  type YoloStep,
} from "./yolo-model";
import "./yolo.css";

const changed = "wmi:yolo";
/** yoloChanged tells the chat and the banner to read again at once. */
export const yoloChanged = () => window.dispatchEvent(new Event(changed));

/** useYolo reads YOLO Mode for a conversation (or none), again when it
 * changes here or elsewhere, and at the moment one runs out. */
export function useYolo(conversation?: string) {
  const [state, setState] = useState<YoloState | null>(null);
  const load = useCallback(
    () =>
      api<YoloState>(
        `/ai/yolo${conversation ? `?conversation=${conversation}` : ""}`,
      )
        .then(setState)
        .catch(() => setState(null)),
    [conversation],
  );
  useEffect(() => {
    void load();
    const again = () => void load();
    window.addEventListener(changed, again);
    return () => window.removeEventListener(changed, again);
  }, [load]);
  useLive(["api:/ai"], load);
  const ends = Math.min(
    ...(state?.active ?? []).map((y) => Date.parse(y.expiresAt ?? "")),
  );
  useEffect(() => {
    if (!Number.isFinite(ends)) return;
    const t = window.setTimeout(
      () => void load(),
      Math.max(500, ends - Date.now() + 500),
    );
    return () => window.clearTimeout(t);
  }, [ends, load]);
  return state;
}

/** useNow ticks every second. */
function useNow() {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, []);
  return now;
}

/** TimeLeft counts down each second; it is not a live region. */
export function TimeLeft({ y }: { y: Yolo }) {
  const now = useNow();
  return (
    <span className="yolo-clock">
      <span className="sr-only">Time left </span>
      {clock(secondsLeft(y, now))}
    </span>
  );
}

export function YoloBanner() {
  const state = useYolo();
  const [error, setError] = useState("");
  async function end(y: Yolo) {
    try {
      await api(`/ai/yolo/${y.id}/end`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    yoloChanged();
  }
  return (
    <>
      {state?.active.map((y) => (
        <div
          key={y.id}
          className="notice yolo-banner state-surface state-warn"
          role="status"
        >
          <span className="yolo-banner-text">
            <strong>YOLO Mode is on.</strong> AI acts in “{y.title}” without
            asking.
          </span>
          <TimeLeft y={y} />
          <span>
            {usd(y.spentUsd)} of {usd(y.capUsd)}
          </span>
          <button type="button" className="danger" onClick={() => void end(y)}>
            End Now
          </button>
        </div>
      ))}
      <ErrorBox error={error} />
    </>
  );
}

/** YoloControl sits above a conversation: the button that starts the
 * steps, or that it is on. People who may not use it see nothing. */
export function YoloControl({
  state,
  disabled,
}: {
  state: YoloState | null;
  disabled: boolean;
}) {
  const [conversation, setConversation] = useState("");
  if (state?.last?.on) return <Status tone="warn">YOLO Mode On</Status>;
  if (!state?.allowed) return null;
  return (
    <>
      <button
        type="button"
        className="yolo-start"
        disabled={disabled}
        onClick={() => {
          void (async () => {
            // It belongs to one conversation, so there has to be one.
            if (!snapshot().conversation) await newConversation();
            setConversation(snapshot().conversation?.id ?? "");
          })();
        }}
      >
        <Zap size={16} aria-hidden="true" />
        Turn On YOLO Mode…
      </button>
      {conversation && (
        <YoloDialog
          state={state}
          conversation={conversation}
          title={snapshot().conversation?.title || "New Conversation"}
          onClose={() => setConversation("")}
        />
      )}
    </>
  );
}

const statements = [
  "It can break something before I notice.",
  "Everything it does is logged under my name.",
  "I will keep watching. End Now and Kill All both stop it.",
];

function YoloDialog({
  state,
  conversation,
  title,
  onClose,
}: {
  state: YoloState;
  conversation: string;
  title: string;
  onClose: () => void;
}) {
  const steps = state.method === "password" ? 3 : 4;
  const [step, setStep] = useState<YoloStep | null>(null);
  const [minutes, setMinutes] = useState(
    state.minutes.includes(60) ? 60 : (state.minutes.at(-1) ?? 15),
  );
  const [cap, setCap] = useState(String(Math.min(5, state.maxUsd)));
  const [agreed, setAgreed] = useState([false, false, false]);
  const [password, setPassword] = useState("");
  const [typed, setTyped] = useState("");
  const [wait, setWait] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const box = useRef<HTMLFormElement>(null);
  const at = step?.step ?? 1;
  useEffect(() => {
    if (wait <= 0) return;
    const t = window.setTimeout(() => setWait(wait - 1), 1000);
    return () => window.clearTimeout(t);
  }, [wait]);
  // Each step starts at its first control.
  useEffect(() => {
    box.current?.querySelector<HTMLElement>("input,button")?.focus();
  }, [at]);

  async function next() {
    if (busy) return;
    setBusy(true);
    try {
      const s = step
        ? await api<YoloStep>(`/ai/yolo/${step.id}/confirm`, "POST", {
            step: step.step,
            ...(at === 2 && { agreed }),
            ...(at === 3 &&
              (step.method === "password" ? { password } : { phrase: typed })),
          })
        : await api<YoloStep>("/ai/yolo", "POST", {
            conversationId: conversation,
            minutes,
            maxUsd: Number(cap),
          });
      setError("");
      setPassword("");
      if (s.on) {
        yoloChanged();
        onClose();
        return;
      }
      // The server counts from its own clock; one second more is safe.
      setWait(s.waitSeconds ? s.waitSeconds + 1 : 0);
      setStep(s);
    } catch (e) {
      setError(message(e));
      setPassword("");
    } finally {
      setBusy(false);
    }
  }

  const capOk = Number(cap) > 0 && Number(cap) <= state.maxUsd;
  const scope = (
    <>
      for {lengthText(minutes)}, up to {usd(Number(cap) || 0)}, in “{title}”
      only
    </>
  );
  const ready =
    at === 1
      ? capOk
      : at === 2
        ? agreed.every(Boolean)
        : at === 3
          ? state.method === "password"
            ? !!password
            : phraseOk(typed)
          : wait === 0;
  const last = at === steps;
  const heading =
    at === 1
      ? "Turn On YOLO Mode?"
      : at === 2
        ? "Know What You Are Agreeing To"
        : at === 4
          ? "Last Chance to Back Out"
          : state.method === "password"
            ? "Confirm It’s You"
            : "Type It Out";
  return (
    <Modal title={heading} onClose={onClose}>
      <form
        ref={box}
        className="yolo-steps"
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) void next();
        }}
      >
        <p className="yolo-step">
          Step {at} of {steps}
        </p>
        {at === 1 && (
          <>
            <p>
              The assistant acts without asking you each time. It can still only
              do what you are allowed to do.
            </p>
            <fieldset className="yolo-lengths">
              <legend>How Long</legend>
              {state.minutes.map((m) => (
                <label key={m}>
                  <input
                    type="radio"
                    name="yolo-length"
                    checked={minutes === m}
                    onChange={() => setMinutes(m)}
                  />
                  {lengthLabel(m)}
                </label>
              ))}
            </fieldset>
            <Field
              label="Stop After Spending (US Dollars)"
              hint={`Your administrator allows up to ${usd(state.maxUsd)}.`}
            >
              <input
                type="number"
                min={0.01}
                max={state.maxUsd}
                step="any"
                value={cap}
                onChange={(e) => setCap(e.target.value)}
              />
            </Field>
            <div className="yolo-lists">
              <div>
                <h3>Runs Without Asking</h3>
                <ul>
                  {runsUnasked(state).map((x) => (
                    <li key={x}>
                      <Check size={18} className="good" aria-hidden="true" />
                      {x}
                    </li>
                  ))}
                </ul>
              </div>
              <div>
                <h3>Always Asks</h3>
                <ul>
                  {stillAsks(state).map((x) => (
                    <li key={x}>
                      <Hand size={18} className="warn" aria-hidden="true" />
                      {x}
                    </li>
                  ))}
                </ul>
              </div>
            </div>
          </>
        )}
        {at === 2 &&
          statements.map((s, i) => (
            <label key={s} className="check">
              <input
                type="checkbox"
                checked={agreed[i]}
                onChange={(e) =>
                  setAgreed(
                    agreed.map((v, j) => (j === i ? e.target.checked : v)),
                  )
                }
              />
              {s}
            </label>
          ))}
        {at === 3 && state.method === "password" && (
          <>
            <p>YOLO Mode {scope}.</p>
            <Field label="Your Password">
              <input
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </Field>
          </>
        )}
        {at === 3 && state.method === "prompts" && (
          <>
            <p>
              You sign in with SSO, so there is no password to check. Type{" "}
              <strong>{phrase}</strong> to go on.
            </p>
            <Field label={`Type ${phrase}`}>
              <input
                className="yolo-phrase"
                autoComplete="off"
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
              />
            </Field>
          </>
        )}
        {at === 4 && <p>From here the assistant stops asking, {scope}.</p>}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            {at === 4 ? "Keep Asking Me" : "Cancel"}
          </button>
          <button
            type="submit"
            className={last ? "danger" : "primary"}
            disabled={!ready || busy}
          >
            {!last
              ? "Continue"
              : wait > 0
                ? `Turn It On (${wait})`
                : at === 4
                  ? "Turn It On"
                  : "Turn On YOLO Mode"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** YoloEnded sums up the conversation's last one, once it is over. */
export function YoloEnded({ y }: { y: Yolo }) {
  return (
    <div className="yolo-ended" role="note">
      <p>
        <strong>YOLO Mode Ended</strong>{" "}
        <a href={pageHash("AI tools and access")}>See Everything It Did</a>
      </p>
      <p className="muted small">
        {y.endedWhy} The assistant asks before every change again.
      </p>
      <dl>
        {lasted(y) && (
          <div>
            <dt>Lasted</dt>
            <dd>{lasted(y)}</dd>
          </div>
        )}
        <div>
          <dt>Without Asking</dt>
          <dd>{y.acted}</dd>
        </div>
        <div>
          <dt>Asked</dt>
          <dd>{y.asked}</dd>
        </div>
        <div>
          <dt>Spent</dt>
          <dd>{usd(y.spentUsd)}</dd>
        </div>
      </dl>
    </div>
  );
}
