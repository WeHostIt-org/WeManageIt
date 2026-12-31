// The approval page of connected apps (/oauth/apps/authorize,
// docs/CONNECTED-APPS.md): an app an administrator registered asks to act as
// you. Core checks the request; this page only shows it and carries the
// answer.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Brand, ErrorBox } from "../../components/ui";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import StepUp from "./StepUp";
import {
  rememberAppRequest,
  requestFrom,
  scopeWords,
  signInWords,
  type AppReview,
} from "./appRequest";

export default function ConnectApp() {
  const [review, setReview] = useState<AppReview | null>(null),
    [signIn, setSignIn] = useState(false),
    [error, setError] = useState("");
  const request = requestFrom(location.search);
  useEffect(() => {
    api<AppReview>("/me/connected-apps/review", "POST", request)
      .then((r) => {
        // Allowed before: go on without asking again.
        if (r.known) return answer(true);
        setReview(r);
      })
      .catch((e) => {
        if ((e as { status?: number }).status === 401) setSignIn(true);
        else setError(message(e));
      });
  }, []);
  async function answer(allow: boolean) {
    setError("");
    try {
      const out = await api<{ redirect: string }>(
        `/me/connected-apps/${allow ? "approve" : "decline"}`,
        "POST",
        request,
      );
      location.assign(out.redirect);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <main className="approval-page">
      <Brand />
      <ErrorBox error={error} stay />
      {signIn ? (
        <section className="panel">
          <h1>Sign In to Continue</h1>
          <p>An app asks to connect to your account.</p>
          <a className="button primary" href="/" onClick={rememberAppRequest}>
            Sign In
          </a>
        </section>
      ) : !review ? (
        !error && <LoadingPlaceholder label="Loading…" />
      ) : review.signIn ? (
        <section className="panel">
          <h1>Sign In to {review.name}?</h1>
          {review.description && <p>{review.description}</p>}
          <p>
            You are signed in as <strong>{review.username}</strong>.{" "}
            {review.name} will be told:
          </p>
          <ul>
            {review.scopes.map(
              (s) => signInWords[s] && <li key={s}>{signInWords[s]}</li>,
            )}
          </ul>
          <p>
            It can&apos;t see or do anything else here. Your browser goes back
            to <strong>{review.returnTo}</strong>. Only go on if you started
            from there.
          </p>
          <p className="muted">
            You are asked once. Disconnect it any time under Sign-In and
            Security in your settings.
          </p>
          <div className="form-actions">
            <Button
              type="button"
              busyLabel="Canceling…"
              onClick={() => answer(false)}
            >
              Cancel
            </Button>
            <Button
              type="button"
              className="primary"
              busyLabel="Signing in…"
              onClick={() => answer(true)}
            >
              Sign In
            </Button>
          </div>
        </section>
      ) : (
        <section className="panel">
          <h1>Allow {review.name} to Act as You?</h1>
          {review.description && <p>{review.description}</p>}
          <p>
            You are signed in as <strong>{review.username}</strong>.{" "}
            {review.name} asks to:
          </p>
          <ul>
            {review.scopes.map((s) => (
              <li key={s}>{scopeWords(s)}</li>
            ))}
          </ul>
          <p>
            What it does is recorded under your name. It has viewer access at
            most; in Work, a project&apos;s own rules decide what it may change.
            It can never change your account or sign-in.
          </p>
          <p>
            After you answer, your browser goes back to{" "}
            <strong>{review.returnTo}</strong>. Only allow this if you started
            it from there.
          </p>
          <p className="muted">
            The connection ends after {review.idleDays} days without use.
            Disconnect it any time under Sign-In and Security in your settings.
          </p>
          <div className="form-actions">
            <Button
              type="button"
              busyLabel="Declining…"
              onClick={() => answer(false)}
            >
              Decline
            </Button>
            <Button
              type="button"
              className="primary"
              busyLabel="Allowing…"
              onClick={() => answer(true)}
            >
              Allow
            </Button>
          </div>
        </section>
      )}
      <StepUp />
    </main>
  );
}
