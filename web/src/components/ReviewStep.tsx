import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import {
  approvalTag,
  changesTitle,
  checkTag,
  effectTag,
  reachTag,
  type Review,
} from "../lib/review";
import { message } from "../lib/api";
import { formatDateTime } from "../lib/datetime";
import { LoadingPlaceholder } from "./Skeleton";
import { Badge, ErrorBox, Modal } from "./ui";
import { Facts, Status } from "./workspace";

// The review step is the last step of a create, bulk or recovery action:
// what it is about, what changes, what it needs and uses, who hears about
// it and what happens at once, as Core worked it out (lib/review.ts).
// Nothing is applied until its confirm button.

const shownFirst = 8;

function Row({
  mark,
  children,
  detail,
}: {
  mark: ReactNode;
  children: ReactNode;
  detail?: string;
}) {
  return (
    <li>
      <span className="review-mark">{mark}</span>
      <div>
        {children}
        {detail && <p>{detail}</p>}
      </div>
    </li>
  );
}

/** ReviewSummary is the content of a review. */
export function ReviewSummary({ review: r }: { review: Review }) {
  const [all, setAll] = useState(false);
  const changes = all ? r.changes : r.changes.slice(0, shownFirst);
  const unlisted = r.total - r.changes.length;
  return (
    <div className="review">
      {r.target.length > 0 && (
        <Facts items={r.target.map((f) => [f.label, f.value])} />
      )}
      {(r.total > 0 || r.hidden > 0) && (
        <section>
          <h4>{changesTitle(r)}</h4>
          <ul className="review-list">
            {changes.map((c, i) => {
              const tag = effectTag(c.effect);
              return (
                <Row
                  key={i}
                  mark={<Badge tone={tag.tone}>{tag.label}</Badge>}
                  detail={c.detail}
                >
                  <strong>{c.name}</strong>{" "}
                  <span className="muted">
                    {c.kind}
                    {c.where && ` on ${c.where}`}
                  </span>
                </Row>
              );
            })}
          </ul>
          {r.changes.length > changes.length && (
            <button
              type="button"
              className="link-button"
              onClick={() => setAll(true)}
            >
              Show All {r.changes.length}
            </button>
          )}
          {unlisted > 0 && (
            <p className="muted small">And {unlisted} more, not listed here.</p>
          )}
          {r.hidden > 0 && (
            <p className="muted small">
              {r.hidden} more on resources you cannot see.
            </p>
          )}
        </section>
      )}
      {r.prerequisites.length > 0 && (
        <section>
          <h4>Prerequisites</h4>
          <ul className="review-list">
            {r.prerequisites.map((c, i) => {
              const tag = checkTag(c.state);
              return (
                <Row
                  key={i}
                  mark={<Status tone={tag.tone}>{tag.label}</Status>}
                  detail={c.detail}
                >
                  {c.label}
                </Row>
              );
            })}
          </ul>
        </section>
      )}
      {r.access.length > 0 && (
        <section>
          <h4>Permissions and Credentials</h4>
          <ul className="review-list">
            {r.access.map((a, i) => (
              <Row
                key={i}
                mark={<span className="muted">{a.label}</span>}
                detail={a.scope}
              >
                {a.value}
              </Row>
            ))}
          </ul>
        </section>
      )}
      {r.notifies.length > 0 && (
        <section>
          <h4>Notifications</h4>
          <ul className="review-list">
            {r.notifies.map((n, i) => {
              const tag = reachTag(n.reach);
              return (
                <Row
                  key={i}
                  mark={<Badge tone={tag.tone}>{tag.label}</Badge>}
                  detail={n.detail}
                >
                  <strong>{n.name}</strong>{" "}
                  <span className="muted">{n.kind}</span>
                </Row>
              );
            })}
          </ul>
        </section>
      )}
      {r.approval && (
        <section>
          <h4>Approval</h4>
          <ul className="review-list">
            <Row
              mark={
                <Status tone={approvalTag(r.approval.state).tone}>
                  {approvalTag(r.approval.state).label}
                </Status>
              }
            >
              {r.approval.detail}
            </Row>
          </ul>
        </section>
      )}
      {r.evidence && (
        <section>
          <h4>Dry Run</h4>
          {r.evidence.at && (
            <p className="muted small">
              Checked {formatDateTime(r.evidence.at)}
            </p>
          )}
          <ul className="review-list">
            {r.evidence.lines.map((l, i) => (
              <Row
                key={i}
                mark={
                  <Status tone={l.ready ? "good" : "bad"}>
                    {l.ready ? "Ready" : "Not Ready"}
                  </Status>
                }
                detail={l.detail}
              >
                {l.name}
              </Row>
            ))}
          </ul>
        </section>
      )}
      <section>
        <h4>What Happens</h4>
        <ul className="review-effects">
          <li>{r.runs || "Nothing runs right away"}</li>
          {r.effects.map((e, i) => (
            <li key={i}>{e}</li>
          ))}
        </ul>
      </section>
    </div>
  );
}

/** ReviewStep shows a review with Back and the action's button. Focus moves
 * to its heading; the form that opened it stays mounted, hidden, so Back
 * finds every value as it was. */
export function ReviewStep({
  review,
  title = "Review",
  confirmLabel = review.action,
  busyLabel = "Applying…",
  danger = false,
  busy = false,
  ready = true,
  error = "",
  backLabel = "Back",
  onBack,
  onConfirm,
  children,
}: {
  review: Review;
  title?: string;
  confirmLabel?: string;
  busyLabel?: string;
  danger?: boolean;
  busy?: boolean;
  /** ready is false while children still ask for something. */
  ready?: boolean;
  error?: string;
  backLabel?: string;
  onBack: () => void;
  onConfirm: () => void;
  /** children sit above the buttons: a reason, a typed confirmation. */
  children?: ReactNode;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  const titleId = useId(),
    blockedId = useId();
  useEffect(() => heading.current?.focus(), []);
  return (
    <section className="review-step" aria-labelledby={titleId}>
      <h3 ref={heading} id={titleId} tabIndex={-1}>
        {title}
      </h3>
      <ReviewSummary review={review} />
      {children}
      <ErrorBox error={error} stay />
      <div className="form-actions">
        {review.blocked && (
          <p id={blockedId} className="review-blocked">
            Fix what is not met first.
          </p>
        )}
        <button type="button" disabled={busy} onClick={onBack}>
          {backLabel}
        </button>
        <button
          type="button"
          className={danger ? "danger" : "primary"}
          disabled={busy || review.blocked || !ready}
          aria-describedby={review.blocked ? blockedId : undefined}
          onClick={onConfirm}
        >
          {busy ? busyLabel : confirmLabel}
        </button>
      </div>
    </section>
  );
}

/** useReview keeps a form's review and the request it was made for, and
 * brings focus back to where the person was. */
export function useReview<B, R extends Review = Review>() {
  const [step, setStep] = useState<{ body: B; review: R } | null>(null);
  const opener = useRef<HTMLElement | null>(null);
  const back = useRef(false);
  useEffect(() => {
    if (step || !back.current) return;
    back.current = false;
    if (opener.current?.isConnected) opener.current.focus();
  }, [step]);
  return {
    step,
    /** open asks for the review of body and shows it; a refusal is thrown
     * to the form. */
    async open(body: B, ask: (body: B) => Promise<R>) {
      opener.current = document.activeElement as HTMLElement | null;
      setStep({ body, review: await ask(body) });
    },
    close() {
      back.current = true;
      setStep(null);
    },
  };
}

/** ReviewDialog reviews an action that has no form of its own: it asks Core
 * what the action would do, and applies it on confirm. */
export function ReviewDialog({
  title,
  load,
  confirmLabel,
  busyLabel,
  danger,
  ready,
  onConfirm,
  onClose,
  children,
}: {
  title: string;
  load: () => Promise<Review>;
  confirmLabel?: string;
  busyLabel?: string;
  danger?: boolean;
  ready?: boolean;
  /** onConfirm applies the action; what it throws is shown here. */
  onConfirm: () => Promise<void>;
  onClose: () => void;
  children?: ReactNode;
}) {
  const [review, setReview] = useState<Review | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let live = true;
    setError("");
    load().then(
      (r) => live && setReview(r),
      (e) => live && setError(message(e)),
    );
    return () => {
      live = false;
    };
    // load is asked again only by Try Again.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [attempt]);
  async function confirm() {
    setBusy(true);
    setError("");
    try {
      await onConfirm();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose} wide>
      {review ? (
        <ReviewStep
          review={review}
          confirmLabel={confirmLabel}
          busyLabel={busyLabel}
          danger={danger}
          ready={ready}
          busy={busy}
          error={error}
          backLabel="Cancel"
          onBack={onClose}
          onConfirm={() => void confirm()}
        >
          {children}
        </ReviewStep>
      ) : error ? (
        <>
          <ErrorBox error={error} stay />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button type="button" onClick={() => setAttempt(attempt + 1)}>
              Try Again
            </button>
          </div>
        </>
      ) : (
        <LoadingPlaceholder
          kind="dialog"
          label="Working out what this affects…"
        />
      )}
    </Modal>
  );
}

/** StepHeading starts a wizard's step: focus moves to it when the step
 * opens. */
export function StepHeading({
  id,
  children,
}: {
  id?: string;
  children: ReactNode;
}) {
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => ref.current?.focus(), []);
  return (
    <h3 ref={ref} id={id} tabIndex={-1}>
      {children}
    </h3>
  );
}

/** StepList names a wizard's steps and marks the current one. */
export function StepList({
  steps,
  current,
}: {
  steps: string[];
  current: number;
}) {
  return (
    <ol className="step-list" aria-label="Steps">
      {steps.map((s, i) => (
        <li
          key={s}
          aria-current={i === current ? "step" : undefined}
          data-done={i < current || undefined}
        >
          <span aria-hidden="true">{i + 1}</span>
          {s}
          {i < current && <span className="sr-only"> (done)</span>}
        </li>
      ))}
    </ol>
  );
}
