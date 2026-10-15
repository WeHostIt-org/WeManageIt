import { useEffect, useState, type FormEvent } from "react";
import { api, confirmIdentity, message, type User } from "../../lib/api";
import {
  Badge,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { passkey } from "./passkeys";
import { SessionList, browser, type Session } from "./Identity";
import { MyReviews } from "./IdentityLifecycle";
import { MyElevation } from "./IdentitySecurity";
import { AccountEmail } from "./AccountEmail";
import { QRCode } from "./QRCode";
type Info = {
  localPassword: boolean;
  totp: boolean;
  passkey: boolean;
  recoveryRemaining: number;
  passkeys: { id: string; name: string }[];
  identities: { id: string; name: string; kind: string }[];
  providers: { id: string; name: string; kind: string }[];
};
type APIKey = {
  id: string;
  name: string;
  role: string;
  expiresAt: string;
  lastUsed: string;
};
export default function Security({ user }: { user: User }) {
  const [info, setInfo] = useState<Info | null>(null),
    [keys, setKeys] = useState<APIKey[]>([]),
    [sessions, setSessions] = useState<Session[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [totp, setTotp] = useState<{
      challenge: string;
      secret: string;
      uri: string;
    } | null>(null),
    [codes, setCodes] = useState<string[]>([]),
    [directoryLink, setDirectoryLink] = useState<{
      id: string;
      name: string;
    } | null>(null),
    [token, setToken] = useState(""),
    [confirm, setConfirm] = useState<{ title: string; path: string } | null>(
      null,
    );
  async function load() {
    try {
      const [i, k, s] = await Promise.all([
        api<Info>("/me/security"),
        api<APIKey[]>("/me/api-keys"),
        api<Session[]>("/me/sessions").catch(() => []),
      ]);
      setInfo(i);
      setKeys(k);
      setSessions(s);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    if (new URLSearchParams(location.search).get("auth") === "linked") {
      setNotice("Login method linked.");
      history.replaceState(null, "", location.pathname);
    }
  }, []);
  async function run(action: () => Promise<void>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await action();
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function finishTOTP(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const code = new FormData(e.currentTarget).get("code");
    await run(async () => {
      const result = await api<{ recoveryCodes: string[] }>(
        "/me/totp/finish",
        "POST",
        { challenge: totp?.challenge, code },
      );
      setTotp(null);
      setCodes(result.recoveryCodes);
      setNotice("Authenticator enabled. Other sessions were signed out.");
    });
  }
  function addPasskey(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const name = String(f.get("name"));
    void run(async () => {
      const result = await passkey(true, name, f.get("passwordless") === "on");
      setCodes(result.recoveryCodes);
      setNotice("Passkey added. Previous recovery codes were replaced.");
    });
  }
  function createKey(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    void run(async () => {
      const result = await api<{ key: string }>("/me/api-keys", "POST", {
        name: f.get("name"),
        role: f.get("role"),
        days: Number(f.get("days")),
      });
      setToken(result.key);
    });
  }
  return (
    <>
      <SectionTitle
        eyebrow="YOUR ACCOUNT"
        title="Security & sign-in"
        description="Protect your account, connect login methods, and manage access for your tools."
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <p className="security-notice">
        Security changes require a sign-in within the last five minutes. If that
        window expires, sign out and sign in again.
      </p>
      {!info ? (
        <p role="status">Loading account security…</p>
      ) : (
        <div className="settings-grid">
          <section className="panel">
            <div className="card-top">
              <h3>Authenticator app</h3>
              <Badge tone={info.totp ? "good" : "neutral"}>
                {info.totp ? "Enabled" : "Not enabled"}
              </Badge>
            </div>
            <p>
              Use a six-digit code from your authenticator after your primary
              sign-in.
            </p>
            {info.totp ? (
              <button
                disabled={busy}
                onClick={() =>
                  setConfirm({
                    title: "Remove authenticator?",
                    path: "/me/totp",
                  })
                }
              >
                Remove authenticator
              </button>
            ) : (
              <button
                className="primary"
                disabled={busy}
                onClick={() =>
                  run(async () =>
                    setTotp(await api("/me/totp/begin", "POST", {})),
                  )
                }
              >
                Set up authenticator
              </button>
            )}
          </section>
          <section className="panel">
            <h3>Passkeys as a second factor</h3>
            <p>
              Verify sign-ins using a device PIN, biometric check, or security
              key.
            </p>
            {info.passkeys.map((k) => (
              <div className="security-row" key={k.id}>
                <span>{k.name}</span>
                <button
                  disabled={busy}
                  onClick={() =>
                    setConfirm({
                      title: "Remove " + k.name + "?",
                      path: "/me/passkeys/" + k.id,
                    })
                  }
                >
                  Remove passkey
                </button>
              </div>
            ))}
            <form onSubmit={addPasskey}>
              <Field label="Passkey name">
                <input
                  name="name"
                  required
                  maxLength={80}
                  placeholder="Work laptop"
                />
              </Field>
              <label className="check">
                <input name="passwordless" type="checkbox" />
                Also sign in with this passkey alone, without a password, where
                the administrator allows it
              </label>
              <button disabled={busy}>Add passkey</button>
            </form>
          </section>
          <section className="panel">
            <h3>Recovery codes</h3>
            <p>
              {info.recoveryRemaining} unused codes. Each code replaces your
              second factor once. Keep them somewhere safe outside this
              workspace.
            </p>
            <div className="button-row">
              <button
                disabled={busy || (!info.totp && !info.passkey)}
                onClick={() =>
                  run(async () => {
                    const result = await api<{ recoveryCodes: string[] }>(
                      "/me/recovery",
                      "POST",
                      {},
                    );
                    setCodes(result.recoveryCodes);
                  })
                }
              >
                Replace recovery codes
              </button>
              <button
                disabled={busy || (!info.totp && !info.passkey)}
                onClick={() =>
                  run(async () => {
                    if (
                      await confirmIdentity(
                        "Confirm with your second factor to check it still works.",
                      )
                    )
                      setNotice(
                        "Second factor confirmed. For an emergency account, this records that emergency access was tested.",
                      );
                  })
                }
              >
                Test my second factor
              </button>
            </div>
          </section>
          <AccountEmail />
          <section className="panel">
            <h3>Linked login methods</h3>
            <p>
              {info.localPassword
                ? "Local password is available."
                : "This account uses an external identity provider."}
            </p>
            {info.identities.map((i) => (
              <div className="security-row" key={i.id}>
                <span>{i.name}</span>
                <button
                  disabled={busy}
                  onClick={() =>
                    setConfirm({
                      title: "Unlink " + i.name + "?",
                      path: "/me/identities/" + i.id,
                    })
                  }
                >
                  Unlink
                </button>
              </div>
            ))}
            <div className="auth-providers">
              {info.providers
                .filter((p) => p.kind !== "ldap" && p.kind !== "ad")
                .map((p) => (
                  <button
                    key={p.id}
                    disabled={busy}
                    onClick={() =>
                      run(async () => {
                        const result = await api<{ url: string }>(
                          "/me/identities/" + p.id + "/link",
                          "POST",
                          {},
                        );
                        location.assign(result.url);
                      })
                    }
                  >
                    Link {p.name}
                  </button>
                ))}
            </div>
            {info.providers
              .filter((p) => p.kind === "ldap" || p.kind === "ad")
              .map((p) => (
                <button
                  key={p.id}
                  disabled={busy}
                  onClick={() => setDirectoryLink(p)}
                >
                  Link {p.name}
                </button>
              ))}
            {!info.localPassword && (
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  const password = new FormData(e.currentTarget).get(
                    "password",
                  );
                  void run(async () => {
                    await api("/me/password", "POST", {
                      current: "",
                      password,
                    });
                    window.dispatchEvent(new Event("session-expired"));
                  });
                }}
              >
                <Field label="Add a local password">
                  <input
                    name="password"
                    type="password"
                    required
                    minLength={12}
                    maxLength={72}
                    autoComplete="new-password"
                  />
                </Field>
                <button disabled={busy}>Set local password</button>
              </form>
            )}
          </section>
          <section className="panel">
            <h3>API keys</h3>
            <p>
              Keys inherit your account restrictions and can be limited to a
              lower role. They cannot change account-security settings.
            </p>
            {keys.map((k) => (
              <div className="security-row" key={k.id}>
                <span>
                  <strong>{k.name}</strong>
                  <small>
                    {k.role} · expires{" "}
                    {new Date(k.expiresAt).toLocaleDateString()}
                  </small>
                </span>
                <button
                  disabled={busy}
                  onClick={() =>
                    setConfirm({
                      title: "Revoke " + k.name + "?",
                      path: "/me/api-keys/" + k.id,
                    })
                  }
                >
                  Revoke key
                </button>
              </div>
            ))}
            <form onSubmit={createKey}>
              <Field label="API key name">
                <input name="name" required maxLength={80} />
              </Field>
              <Field label="API key role">
                <select name="role" defaultValue="viewer">
                  <option value="viewer">Viewer</option>
                  {user.role !== "viewer" && (
                    <option value="operator">Operator</option>
                  )}
                  {user.role === "admin" && (
                    <option value="admin">Administrator</option>
                  )}
                </select>
              </Field>
              <Field label="API key lifetime (days)">
                <input
                  name="days"
                  type="number"
                  required
                  min={1}
                  max={365}
                  defaultValue={30}
                />
              </Field>
              <button disabled={busy}>Create API key</button>
            </form>
          </section>
          <MyReviews />
          <MyElevation role={user.role} />
          <section
            className="panel security-sessions"
            aria-labelledby="sessions-title"
          >
            <h3 id="sessions-title">Signed-in sessions</h3>
            <p>
              Browsers signed in to your account. Sign out any you do not
              recognise, then change your password.
            </p>
            <SessionList
              sessions={sessions}
              onRevoke={(s) =>
                setConfirm({
                  title: "Sign out " + browser(s.userAgent) + "?",
                  path: "/me/sessions/" + s.id,
                })
              }
            />
          </section>
        </div>
      )}
      {user.role === "admin" && (
        <section className="panel moved-note" aria-labelledby="sso-moved">
          <h3 id="sso-moved">Single sign-on and accounts</h3>
          <p>
            Identity providers, sign-in settings, approvals and everyone&apos;s
            access are managed in Identity &amp; access.
          </p>
          <button
            type="button"
            onClick={() => {
              location.hash = "#" + encodeURIComponent("Identity & access");
            }}
          >
            Open Identity &amp; access
          </button>
        </section>
      )}
      {totp && (
        <Modal
          title="Set up your authenticator"
          onClose={() => !busy && setTotp(null)}
        >
          <ErrorBox error={error} />
          <p>
            Scan this code with your authenticator app, or add a time-based
            account named WeManageIt with the setup key below. Then enter its
            current code to enable protection.
          </p>
          <QRCode value={totp.uri} label="Authenticator QR code" />
          <Field label="Authenticator setup key">
            <input readOnly value={totp.secret} />
          </Field>
          <a href={totp.uri}>Open in an authenticator app</a>
          <form onSubmit={finishTOTP}>
            <Field label="Authenticator code">
              <input
                name="code"
                inputMode="numeric"
                pattern="[0-9]{6}"
                maxLength={6}
                autoComplete="one-time-code"
                required
              />
            </Field>
            <button className="primary" disabled={busy}>
              Enable authenticator
            </button>
          </form>
        </Modal>
      )}
      {codes.length > 0 && (
        <Modal title="Save your recovery codes" onClose={() => setCodes([])}>
          <p>
            These codes are shown once. Each works for one sign-in. Generating a
            new set replaces every previous code.
          </p>
          <Field label="Recovery codes">
            <textarea
              readOnly
              rows={8}
              value={codes.join("\n")}
              spellCheck={false}
            />
          </Field>
          <button className="primary" onClick={() => setCodes([])}>
            I saved my recovery codes
          </button>
        </Modal>
      )}
      {token && (
        <Modal title="Save your API key" onClose={() => setToken("")}>
          <p>
            This key is shown once. Store it securely. Send it as an
            Authorization: Bearer header; mutations also need X-WMI-Request: 1.
          </p>
          <Field label="New API key">
            <textarea readOnly rows={2} value={token} spellCheck={false} />
          </Field>
          <button className="primary" onClick={() => setToken("")}>
            I saved my API key
          </button>
        </Modal>
      )}
      {directoryLink && (
        <Modal
          title={"Link " + directoryLink.name}
          onClose={() => !busy && setDirectoryLink(null)}
        >
          <ErrorBox error={error} />
          <p>
            Verify the directory account to link it to your current account. An
            identity already linked elsewhere cannot be merged.
          </p>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const f = new FormData(e.currentTarget);
              void run(async () => {
                await api(
                  "/me/directory/" + directoryLink.id + "/link",
                  "POST",
                  { username: f.get("username"), password: f.get("password") },
                );
                setDirectoryLink(null);
                setNotice("Directory account linked.");
              });
            }}
          >
            <Field label="Directory username">
              <input name="username" required autoComplete="username" />
            </Field>
            <Field label="Directory password">
              <input
                name="password"
                type="password"
                required
                autoComplete="current-password"
              />
            </Field>
            <button className="primary" disabled={busy}>
              Link directory account
            </button>
          </form>
        </Modal>
      )}
      {confirm && (
        <Modal title={confirm.title} onClose={() => !busy && setConfirm(null)}>
          <ErrorBox error={error} />
          <p>
            This removes this credential from your account. Removing a login
            method signs out other sessions. Keep a working primary login and a
            recovery method.
          </p>
          <div className="form-actions">
            <button disabled={busy} onClick={() => setConfirm(null)}>
              Cancel
            </button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api(confirm.path, "DELETE");
                  setConfirm(null);
                })
              }
            >
              Confirm removal
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
