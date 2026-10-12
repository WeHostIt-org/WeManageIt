import { useState, useEffect, type FormEvent } from "react";
import { ArrowRight, ShieldCheck, Server, Layers3 } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { Brand, Field, ErrorBox } from "../../components/ui";
import { passkey } from "./passkeys";
export default function Auth({
  setup,
  onLogin,
}: {
  setup: boolean;
  onLogin: (u: User) => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [registration, setRegistration] = useState(false),
    [register, setRegister] = useState(false),
    [providers, setProviders] = useState<
      { id: string; name: string; kind: string }[]
    >([]),
    [directory, setDirectory] = useState(""),
    [mfa, setMfa] = useState<{ totp: boolean; passkey: boolean } | null>(null),
    // A reset link's token, read before the address is cleaned up.
    [reset, setReset] = useState(
      () => new URLSearchParams(location.search).get("reset") ?? "",
    ),
    [forgot, setForgot] = useState(false);
  async function requestReset(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const account = new FormData(e.currentTarget).get("account");
    setBusy(true);
    try {
      const r = await api<{ message: string }>("/auth/password-reset", "POST", {
        account,
      });
      setNotice(r.message);
      setError("");
      setForgot(false);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function confirmReset(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    if (form.get("password") !== form.get("again")) {
      setError("The passwords do not match");
      return;
    }
    setBusy(true);
    try {
      const r = await api<{ message: string }>(
        "/auth/password-reset/confirm",
        "POST",
        { token: reset, password: form.get("password") },
      );
      setNotice(r.message);
      setError("");
      setReset("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    if (setup) return;
    void api<{ registration: boolean; providers: typeof providers }>(
      "/auth/status",
    )
      .then((s) => {
        setRegistration(s.registration);
        setProviders(s.providers);
      })
      .catch((e) => setError(message(e)));
    const auth = new URLSearchParams(location.search).get("auth");
    if (auth === "mfa")
      void api<{ totp: boolean; passkey: boolean }>("/auth/challenge")
        .then(setMfa)
        .catch((e) => setError(message(e)));
    if (auth === "failed")
      setError(
        "Single sign-on failed. Check provider configuration or link this login method from your existing account.",
      );
    if (auth === "pending")
      setNotice(
        "Your account is awaiting approval or has been disabled. Contact an administrator.",
      );
    history.replaceState(null, "", location.pathname);
  }, [setup]);
  async function provider(id: string) {
    setBusy(true);
    setError("");
    try {
      const result = await api<{ url: string }>(
        "/auth/providers/" + id + "/start",
        "POST",
        {},
      );
      location.assign(result.url);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  async function verifyPasskey() {
    setBusy(true);
    setError("");
    try {
      onLogin(await passkey(false));
    } catch (e) {
      setError(message(e));
      setMfa(null);
    } finally {
      setBusy(false);
    }
  }
  async function verifyCode(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      onLogin(
        await api<User>("/auth/factor/totp", "POST", {
          code: new FormData(e.currentTarget).get("code"),
        }),
      );
    } catch (e) {
      setError(message(e));
      setMfa(null);
    } finally {
      setBusy(false);
    }
  }
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const f = new FormData(e.currentTarget);
    try {
      const result = await api<
        User & {
          mfaRequired?: boolean;
          totp: boolean;
          passkey: boolean;
          pending?: boolean;
        }
      >(
        setup
          ? "/auth/setup"
          : register
            ? "/auth/register"
            : directory
              ? "/auth/directory/" + directory + "/login"
              : "/auth/login",
        "POST",
        {
          username: f.get("username"),
          password: f.get("password"),
          setupToken: setup ? f.get("token") : "",
        },
      );
      if (register) {
        setRegister(false);
        setNotice(
          result.pending
            ? "Account created. An administrator must approve it before you sign in."
            : "Account created. You can now sign in.",
        );
      } else if (result.mfaRequired) {
        setMfa(result);
      } else {
        onLogin(result);
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="auth-layout">
      <section className="auth-story">
        <Brand />
        <div>
          <div className="eyebrow">A LITTLE ORDER. A LOT OF POSSIBILITY.</div>
          <h1>
            Everything running.
            <br />
            <em>Everyone in control.</em>
          </h1>
          <p>
            One thoughtful home for your containers, servers, and the work that
            connects them.
          </p>
          <div className="auth-diagram">
            <div>
              <Server />
              <span>Your environments</span>
            </div>
            <span className="connector" />
            <div className="central">
              <Layers3 />
              <span>WeManageIt</span>
            </div>
            <span className="connector" />
            <div>
              <ShieldCheck />
              <span>Your team</span>
            </div>
          </div>
        </div>
        <footer>
          SELF-HOSTED <span>•</span> AGPL-3.0 LICENSE <span>•</span> BUILT TO BE
          YOURS
        </footer>
      </section>
      <section className="auth-form">
        <span className="step">
          {setup ? "01 / MAKE IT YOURS" : "WELCOME BACK"}
        </span>
        <h2>
          {setup ? "Let’s get you set up." : "Your infrastructure awaits."}
        </h2>
        <p>
          {setup
            ? "Create your administrator account to begin."
            : "Sign in to your WeManageIt workspace."}
        </p>
        {notice && (
          <div className="success" role="status">
            {notice}
          </div>
        )}
        {reset && !setup ? (
          <form onSubmit={confirmReset} aria-label="Choose a new password">
            <h3>Choose a new password</h3>
            <ErrorBox error={error} />
            <Field label="New password" hint="12 to 72 characters.">
              <input
                name="password"
                type="password"
                required
                minLength={12}
                maxLength={72}
                autoComplete="new-password"
                autoFocus
              />
            </Field>
            <Field label="New password again">
              <input
                name="again"
                type="password"
                required
                minLength={12}
                maxLength={72}
                autoComplete="new-password"
              />
            </Field>
            <button className="primary full" disabled={busy}>
              Set password
            </button>
            <button type="button" onClick={() => setReset("")} disabled={busy}>
              Back to sign in
            </button>
          </form>
        ) : forgot && !setup ? (
          <form onSubmit={requestReset} aria-label="Reset your password">
            <h3>Reset your password</h3>
            <p className="muted">
              Enter your username or email address. If your account has a local
              password and an email address, a link to choose a new one is sent
              there; it works once, for 30 minutes.
            </p>
            <ErrorBox error={error} />
            <Field label="Username or email">
              <input name="account" required maxLength={254} autoFocus />
            </Field>
            <button className="primary full" disabled={busy}>
              Send reset link
            </button>
            <button
              type="button"
              onClick={() => setForgot(false)}
              disabled={busy}
            >
              Back to sign in
            </button>
          </form>
        ) : mfa ? (
          <>
            <h3>Verify your sign-in</h3>
            <ErrorBox error={error} />
            {mfa.passkey && (
              <button
                className="primary full"
                disabled={busy}
                onClick={verifyPasskey}
              >
                Use passkey
              </button>
            )}
            <form onSubmit={verifyCode}>
              <Field
                label={
                  mfa.totp ? "Authenticator or recovery code" : "Recovery code"
                }
              >
                <input
                  name="code"
                  required
                  autoComplete="one-time-code"
                  maxLength={20}
                />
              </Field>
              <button className="primary full" disabled={busy}>
                Verify code
              </button>
            </form>
            <button onClick={() => setMfa(null)} disabled={busy}>
              Back to sign in
            </button>
          </>
        ) : (
          <>
            <form onSubmit={submit}>
              <ErrorBox error={error} />
              {setup && (
                <Field
                  label="Setup token"
                  hint="Find the one-time token in the WeManageIt server startup log."
                >
                  <input
                    name="token"
                    type="password"
                    required
                    autoComplete="off"
                  />
                </Field>
              )}
              {!setup &&
                !register &&
                providers.some((p) => p.kind === "ldap" || p.kind === "ad") && (
                  <Field label="Sign-in method">
                    <select
                      value={directory}
                      onChange={(e) => setDirectory(e.target.value)}
                    >
                      <option value="">Local account</option>
                      {providers
                        .filter((p) => p.kind === "ldap" || p.kind === "ad")
                        .map((p) => (
                          <option key={p.id} value={p.id}>
                            {p.name}
                          </option>
                        ))}
                    </select>
                  </Field>
                )}
              <Field label="Username">
                <input
                  name="username"
                  required
                  minLength={3}
                  maxLength={64}
                  autoComplete="username"
                  autoFocus={!setup}
                />
              </Field>
              <Field
                label="Password"
                hint={
                  setup
                    ? "At least 12 characters. Use a unique password."
                    : undefined
                }
              >
                <input
                  name="password"
                  type="password"
                  required
                  minLength={setup || register ? 12 : 1}
                  maxLength={directory ? 1024 : 72}
                  autoComplete={
                    setup || register ? "new-password" : "current-password"
                  }
                />
              </Field>
              <button className="primary full" disabled={busy}>
                {busy
                  ? "Please wait…"
                  : setup
                    ? "Create workspace"
                    : register
                      ? "Create account"
                      : "Sign in"}
                <ArrowRight size={18} />
              </button>
            </form>
            {!setup && !register && (
              <div className="auth-providers">
                {providers
                  .filter((p) => p.kind !== "ldap" && p.kind !== "ad")
                  .map((p) => (
                    <button
                      className="full"
                      key={p.id}
                      disabled={busy}
                      onClick={() => provider(p.id)}
                    >
                      Continue with {p.name}
                    </button>
                  ))}
              </div>
            )}
            {!setup && !register && (
              <button
                className="text-button"
                disabled={busy}
                onClick={() => {
                  setForgot(true);
                  setError("");
                  setNotice("");
                }}
              >
                Forgot your password?
              </button>
            )}
            {!setup && registration && (
              <button
                className="text-button"
                disabled={busy}
                onClick={() => {
                  setRegister(!register);
                  setError("");
                  setNotice("");
                }}
              >
                {register ? "Back to sign in" : "Create an account"}
              </button>
            )}
          </>
        )}
        <p className="privacy">
          <ShieldCheck size={16} />
          Your servers. Your data. Your control.
        </p>
      </section>
    </div>
  );
}
