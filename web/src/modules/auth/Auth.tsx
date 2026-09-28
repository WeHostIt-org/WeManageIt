import { useState, type FormEvent } from "react";
import { ArrowRight, ShieldCheck, Server, Layers3 } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { Brand, Field, ErrorBox } from "../../components/ui";
export default function Auth({
  setup,
  onLogin,
}: {
  setup: boolean;
  onLogin: (u: User) => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const f = new FormData(e.currentTarget);
    try {
      onLogin(
        await api<User>(setup ? "/auth/setup" : "/auth/login", "POST", {
          username: f.get("username"),
          password: f.get("password"),
          setupToken: setup ? f.get("token") : "",
        }),
      );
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
          OPEN SOURCE <span>•</span> MIT LICENSE <span>•</span> BUILT TO BE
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
        <form onSubmit={submit}>
          <ErrorBox error={error} />
          {setup && (
            <Field
              label="Setup token"
              hint="Find the one-time token in the WeManageIt server startup log."
            >
              <input name="token" type="password" required autoComplete="off" />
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
              minLength={setup ? 12 : 1}
              maxLength={72}
              autoComplete={setup ? "new-password" : "current-password"}
            />
          </Field>
          <button className="primary full" disabled={busy}>
            {busy ? "Please wait…" : setup ? "Create workspace" : "Sign in"}
            <ArrowRight size={18} />
          </button>
        </form>
        <p className="privacy">
          <ShieldCheck size={16} />
          Your servers. Your data. Your control.
        </p>
      </section>
    </div>
  );
}
