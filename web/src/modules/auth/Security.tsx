import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { api, confirmIdentity, message, type User } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { passkey } from "./passkeys";
import { SessionList, browser, type Session } from "./Identity";
import { MyConnectedApps } from "./ConnectedApps";
import { MyReviews } from "./IdentityLifecycle";
import { MyElevation } from "./IdentitySecurity";
import { AccountEmail } from "./AccountEmail";
import { QRCode } from "./QRCode";
import { clearAuthOutcome } from "../../lib/workspaces";
import { currentEdition, useEdition } from "../../lib/edition";
import { formatDate } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
type Info = {
  localPassword: boolean;
  totp: boolean;
  passkey: boolean;
  recoveryRemaining: number;
  passkeys: { id: string; name: string }[];
  identities: { id: string; name: string; kind: string }[];
  providers: { id: string; name: string; kind: string }[];
};
type LinkConflict = {
  providerId: string;
  provider: string;
  username: string;
  movable: boolean;
  reason: string;
  // The holding account's state; releasable when it is deleted,
  // offboarded or disabled. ownerId is sent to administrators only.
  state: string;
  releasable: boolean;
  autoCreated: boolean;
  ownerId?: string;
};
const keyRoles: Record<string, string> = {
  viewer: "Viewer",
  operator: "Operator",
  admin: "Administrator",
};
const heldWords: Record<string, string> = {
  deleted: "was deleted",
  offboarded: "was offboarded",
  disabled: "is disabled",
};
// What a provider link ended with (?auth=…), in words; {p} is the
// provider and {product} the app's name (lib/edition). The server never links by username or email.
const linkMessages: Record<string, [ok: boolean, text: string]> = {
  linked: [true, "{p} is linked. You can now sign in with it."],
  "link-same": [true, "This {p} sign-in was already linked to your account."],
  "link-other": [
    false,
    "This {p} sign-in is linked to another {product} account, so it was not linked here.",
  ],
  "link-held": [
    false,
    "This {p} sign-in still belongs to a removed {product} account, so it was not linked here.",
  ],
  "link-replace": [
    false,
    "Your account is already linked to a different {p} sign-in. Unlink that one first, then link again.",
  ],
  "link-expired": [
    false,
    "The link took too long, or your session ended. Nothing was linked; start again here.",
  ],
  "link-disabled": [
    false,
    "{p} was turned off while you were signing in, so nothing was linked. Ask an administrator.",
  ],
  "link-changed": [
    false,
    "{p}'s settings changed while you were signing in. Nothing was linked; start again.",
  ],
  "link-tenant": [
    false,
    "Your organization at {p} is not allowed to sign in here. Ask an administrator which provider to use.",
  ],
  "link-email": [
    false,
    "{p} did not give an email address in one of this tenant's verified domains, so nothing was linked. Ask a Tenant Owner.",
  ],
  "link-failed": [
    false,
    "{p} did not complete the sign-in, so nothing was linked. Try again, or ask an administrator to check the provider's health.",
  ],
};
type APIKey = {
  id: string;
  name: string;
  role: string;
  expiresAt: string;
  lastUsed: string;
};
/** Security is a person's sign-in and security, a card of Settings, Your
 * Account. limited is the person's own sign-in security only (password, factors, passkeys, sessions), for a tenant's
 * members (docs/TENANTS.md): API keys, elevation and access reviews belong
 * to the platform. */
export default function Security({
  user,
  limited = false,
}: {
  user: User;
  limited?: boolean;
}) {
  // Authenticator apps list the account under the app's name (Core's
  // TOTP issuer).
  const product = useEdition().product;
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
    ),
    [conflict, setConflict] = useState<LinkConflict | null>(null),
    [retire, setRetire] = useState(true),
    [moving, setMoving] = useState(false),
    [moveError, setMoveError] = useState("");
  async function load() {
    try {
      const [i, k, s] = await Promise.all([
        api<Info>("/me/security"),
        limited
          ? Promise.resolve([] as APIKey[])
          : api<APIKey[]>("/me/api-keys"),
        api<Session[]>("/me/sessions").catch(() => []),
      ]);
      setInfo(i);
      setKeys(k);
      setSessions(s);
      return i;
    } catch (e) {
      setError(message(e));
      return null;
    }
  }
  useEffect(() => {
    const q = new URLSearchParams(location.search);
    const outcome = q.get("auth") ?? "",
      providerId = q.get("provider") ?? "";
    const said = linkMessages[outcome];
    if (said) clearAuthOutcome();
    void load().then((i) => {
      if (!said) return;
      // The provider's name comes from the list, never from the address.
      {
        const name =
          i?.providers.find((p) => p.id === providerId)?.name ?? "The provider";
        const text = said[1]
          .replace("{p}", name)
          .replace("{product}", currentEdition().product);
        if (said[0]) setNotice(text);
        else setError(text);
      }
    });
    if (outcome === "link-other" || outcome === "link-held")
      void api<LinkConflict>("/me/identities/conflict")
        .then((c) => {
          setConflict(c);
          setError(
            c.releasable
              ? `This ${c.provider} sign-in belongs to ${c.username}, an account that ${heldWords[c.state] ?? "is no longer active"}, so it was not linked here.`
              : `This ${c.provider} account is already linked to another ${currentEdition().product} user (${c.username}). Sign out of ${c.provider} and sign in as yourself, then link again.`,
          );
        })
        .catch(() => setConflict(null));
  }, []);
  async function moveHere() {
    setBusy(true);
    try {
      const r = await api<{ from: string; retired: boolean; provider: string }>(
        "/me/identities/conflict/move",
        "POST",
        { retire },
      );
      setConflict(null);
      setMoving(false);
      setError("");
      setMoveError("");
      setNotice(
        `${r.provider} now signs in to this account.` +
          (r.retired ? ` ${r.from} was retired.` : ""),
      );
      await load();
    } catch (e) {
      setMoveError(message(e));
    } finally {
      setBusy(false);
    }
  }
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
  // An account links each provider at most once (Core keeps one identity
  // per account and provider), so Link is offered only for the others.
  // Identities carry the provider's name and kind, not its id.
  const unlinked = (info?.providers ?? []).filter(
    (p) =>
      !info?.identities.some((i) => i.name === p.name && i.kind === p.kind),
  );
  return (
    <>
      {/* Inside Settings or a tenant's pages, whose heading is the h1. */}
      <h2>Sign-In and Security</h2>
      {!limited && (
        <HelpTip doc="auth" className="muted">
          Protect your account, connect login methods, and manage access for
          your tools.
        </HelpTip>
      )}
      <ErrorBox error={error} />
      {conflict?.releasable && !conflict.movable && (
        <div
          className="link-conflict"
          role="region"
          aria-label="How to free this sign-in"
        >
          <p>
            Deleted, offboarded and disabled accounts keep their sign-ins, so
            nobody can use them to get a fresh account. An administrator can
            release this one under{" "}
            <strong>
              Security &amp; Access → Identity &amp; Access → Users →{" "}
              {conflict.username} → Linked Sign-Ins
            </strong>
            . Then link {conflict.provider} here again.
          </p>
          {conflict.autoCreated && conflict.reason && (
            <p className="muted">
              Moving it here yourself is not possible right now.{" "}
              {conflict.reason}.
            </p>
          )}
          {conflict.ownerId && (
            <div className="button-row">
              <a
                className="button"
                href={
                  "/?user=" +
                  encodeURIComponent(conflict.ownerId) +
                  "#" +
                  encodeURIComponent("Identity & access")
                }
              >
                Open {conflict.username} to release it
              </a>
            </div>
          )}
        </div>
      )}
      {conflict?.movable && (
        <div
          className="link-conflict"
          role="region"
          aria-label="Move the sign-in from another account"
        >
          <p>
            <strong>Only if {conflict.username} is also you:</strong> it was
            created automatically at an earlier {conflict.provider} sign-in and
            holds nothing else, and you just signed in to {conflict.provider} as
            that account. You can move its sign-in to this account instead.
            {conflict.state === "deleted" &&
              " The deleted account stays deleted."}
          </p>
          <div className="button-row">
            <button disabled={busy} onClick={() => setMoving(true)}>
              Move This Sign-In to My Account
            </button>
            <button disabled={busy} onClick={() => setConflict(null)}>
              Not Now
            </button>
          </div>
        </div>
      )}
      {moving && conflict && (
        <Modal
          title={`Move ${conflict.provider} to This Account?`}
          onClose={() => setMoving(false)}
        >
          <p>
            {conflict.provider} will sign you in to{" "}
            <strong>{user.username}</strong> instead of{" "}
            <strong>{conflict.username}</strong>. Do this only if{" "}
            {conflict.username} is yours: whoever signs in to{" "}
            {conflict.provider} as that account will reach this one. Sessions of{" "}
            {conflict.username} end. Nothing else is merged.
          </p>
          {conflict.state !== "deleted" && (
            <label className="check">
              <input
                type="checkbox"
                checked={retire}
                onChange={(e) => setRetire(e.target.checked)}
              />
              Retire {conflict.username} (disable it; its history stays)
            </label>
          )}
          <ErrorBox error={moveError} />
          <div className="form-actions">
            <button onClick={() => setMoving(false)}>Cancel</button>
            <button
              className="primary"
              disabled={busy}
              onClick={() => void moveHere()}
            >
              Move Sign-In
            </button>
          </div>
        </Modal>
      )}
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
        <LoadingPlaceholder
          label="Loading account security…"
          kind="cards"
          rows={4}
          columns={2}
        />
      ) : (
        <div className="settings-grid security-grid">
          <div className="security-column">
            <section className="panel">
              <div className="card-top">
                <h3>Authenticator App</h3>
                <Badge tone={info.totp ? "good" : "neutral"}>
                  {info.totp ? "Enabled" : "Not enabled"}
                </Badge>
              </div>
              <HelpTip doc="auth">
                Use a six-digit code from your authenticator after your primary
                sign-in.
              </HelpTip>
              {info.totp ? (
                <button
                  disabled={busy}
                  onClick={() =>
                    setConfirm({
                      title: "Remove Authenticator?",
                      path: "/me/totp",
                    })
                  }
                >
                  Remove Authenticator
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
                  Set Up Authenticator
                </button>
              )}
            </section>
            <section className="panel">
              <h3>Passkeys as a Second Factor</h3>
              <HelpTip doc="auth">
                Verify sign-ins using a device PIN, biometric check, or security
                key.
              </HelpTip>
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
                    Remove Passkey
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
                  Also sign in with this passkey alone, without a password,
                  where the administrator allows it
                </label>
                <button disabled={busy}>Add Passkey</button>
              </form>
            </section>
            <section className="panel">
              <h3>Recovery Codes</h3>
              <p>
                {info.recoveryRemaining} unused codes.{" "}
                <HelpTip as="span" doc="auth">
                  Each code replaces your second factor once. Keep them
                  somewhere safe outside this workspace.
                </HelpTip>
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
                  Replace Recovery Codes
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
                  Test My Second Factor
                </button>
              </div>
            </section>
            <section className="panel">
              <h3>Linked Login Methods</h3>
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
              <div className="button-row security-links">
                {unlinked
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
                {unlinked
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
              </div>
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
                  <button disabled={busy}>Set Local Password</button>
                </form>
              )}
            </section>
            {!limited && <MyElevation role={user.role} />}
          </div>
          <div className="security-column">
            <AccountEmail />
            {!limited && (
              <section className="panel">
                <h3>API Keys</h3>
                <HelpTip doc="auth" section="API keys">
                  Keys inherit your account restrictions and can be limited to a
                  lower role. They cannot change account-security settings.
                </HelpTip>
                {keys.map((k) => (
                  <div className="security-row" key={k.id}>
                    <span>
                      <strong>
                        {k.name}{" "}
                        {k.role === "admin" && (
                          <Badge tone="warn">Platform Admin</Badge>
                        )}
                      </strong>
                      <small>
                        {keyRoles[k.role] ?? k.role} · expires{" "}
                        {formatDate(k.expiresAt)}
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
                      Revoke Key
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
                  {user.role === "admin" && (
                    <p className="muted">
                      Keys made here work on the platform. For a key that
                      belongs to a tenant, enter the tenant and make it on its
                      API Keys page.
                    </p>
                  )}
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
                  <button disabled={busy}>Create API Key</button>
                </form>
              </section>
            )}
            {!limited && <MyConnectedApps />}
          </div>
          {!limited && <MyReviews />}
          <section
            className="panel security-sessions"
            aria-labelledby="sessions-title"
          >
            <h3 id="sessions-title">Signed-In Sessions</h3>
            <p>
              Browsers signed in to your account. Sign out any you do not
              recognise, then change your password.
            </p>
            <SessionList
              sessions={sessions}
              onRevoke={(s) =>
                setConfirm({
                  title: "Sign Out " + browser(s.userAgent) + "?",
                  path: "/me/sessions/" + s.id,
                })
              }
            />
          </section>
        </div>
      )}
      {user.role === "admin" && !limited && (
        <section className="panel moved-note" aria-labelledby="sso-moved">
          <h3 id="sso-moved">Single Sign-On and Accounts</h3>
          <HelpTip doc="auth">
            Identity providers, sign-in settings, approvals and everyone&apos;s
            access are managed in Identity &amp; access.
          </HelpTip>
          <button
            type="button"
            onClick={() => {
              location.hash = "#" + encodeURIComponent("Identity & access");
            }}
          >
            Open Identity &amp; Access
          </button>
        </section>
      )}
      {totp && (
        <Modal
          title="Set Up Your Authenticator"
          onClose={() => !busy && setTotp(null)}
        >
          <ErrorBox error={error} />
          <p>
            Scan this code with your authenticator app, or add a time-based
            account named {product} with the setup key below. Then enter its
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
              Enable Authenticator
            </button>
          </form>
        </Modal>
      )}
      {codes.length > 0 && (
        <Modal
          closeOnBackdrop={false}
          title="Save Your Recovery Codes"
          onClose={() => setCodes([])}
        >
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
            I Saved My Recovery Codes
          </button>
        </Modal>
      )}
      {token && (
        <Modal
          closeOnBackdrop={false}
          title="Save Your API Key"
          onClose={() => setToken("")}
        >
          <p>
            This key is shown once. Store it securely.{" "}
            <HelpTip as="span" doc="auth">
              Send it as an Authorization: Bearer header; mutations also need
              X-WMI-Request: 1.
            </HelpTip>
          </p>
          <Field label="New API key">
            <textarea readOnly rows={2} value={token} spellCheck={false} />
          </Field>
          <button className="primary" onClick={() => setToken("")}>
            I Saved My API Key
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
              Link Directory Account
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
              Confirm Removal
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
