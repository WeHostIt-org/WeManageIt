import { LoadingPlaceholder } from "../../components/Skeleton";
// The Share Users page of the File Sharing workspace (docs/FILE-SHARING.md):
// accounts that reach only the shares granted to them, and the New Share
// User dialog, after the approved mockup
// (docs/design/file-sharing/share-users.html).
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import {
  addressProblem,
  expiryText,
  keyProblem,
  lastUsedText,
  protocolSecrets,
  shareUserState,
  signsInWith,
  soon,
  splitList,
  type Share,
  type ShareUser,
  type SignInProvider,
} from "./model";
import "./fileshare.css";
import { HelpTip } from "../../components/HelpTip";

type Created = {
  user?: ShareUser;
  password?: string;
  invitation?: string;
  link?: string;
  mailed: boolean;
  warning?: string;
};

export default function ShareUsers() {
  const [list, setList] = useState<ShareUser[] | null>(null);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [source, setSource] = useState("");
  const [state, setState] = useState("active");
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<ShareUser | null>(null);
  const [shown, setShown] = useState<{ title: string; text: string } | null>(
    null,
  );
  const load = useCallback(async () => {
    try {
      setList(
        await api<ShareUser[]>(
          `/share-users?state=${state}&source=${source}&q=${encodeURIComponent(query)}`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [state, source, query]);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/share-users"], load, {
    dirty: () => creating || !!editing,
  });
  async function act(u: ShareUser, path: string, body?: unknown) {
    setError("");
    try {
      const out = await api<{ password?: string }>(
        `/share-users/${u.id}/${path}`,
        "POST",
        body,
      );
      if (out?.password)
        setShown({
          title: `New Password for ${u.displayName || u.username}`,
          text: out.password,
        });
      if (path === "invite")
        setShown({
          title: "Invitation Sent",
          text: `A set-up link valid for 72 hours went to ${u.email}.`,
        });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <SectionTitle
        helpDoc="fileshare"
        eyebrow="FILE SHARING"
        title="Share Users"
        description="Accounts that reach only the shares granted to them. They also appear in Identity & Access → Users with the Share User tag."
        action={
          <button className="primary" onClick={() => setCreating(true)}>
            New Share User
          </button>
        }
      />
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      <Panel title="Share Users" flush>
        <div className="toolbar">
          <input
            type="search"
            placeholder="Filter by name or email"
            aria-label="Filter Share Users"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <select
            aria-label="Sign-in"
            value={source}
            onChange={(e) => setSource(e.target.value)}
          >
            <option value="">All Sign-In Kinds</option>
            <option value="local">Local</option>
            <option value="ldap">LDAP</option>
            <option value="sso">SSO</option>
          </select>
          <select
            aria-label="State"
            value={state}
            onChange={(e) => setState(e.target.value)}
          >
            <option value="active">Active</option>
            <option value="suspended">Suspended</option>
            <option value="expired">Expired</option>
            <option value="">All</option>
          </select>
        </div>
        {!list ? (
          <LoadingPlaceholder label="Loading Share Users…" inset />
        ) : list.length === 0 ? (
          <Empty
            title={
              query || source || state !== "active"
                ? "No Share User Matches"
                : "No Share Users Yet"
            }
            action={
              query || source || state !== "active" ? (
                <button
                  type="button"
                  onClick={() => {
                    setQuery("");
                    setSource("");
                    setState("active");
                  }}
                >
                  Clear Filters
                </button>
              ) : (
                <button type="button" onClick={() => setCreating(true)}>
                  New Share User
                </button>
              )
            }
          >
            <HelpTip as="span" doc="fileshare">
              Share Users are people outside your organisation who reach only
              the shares you grant them.
            </HelpTip>
          </Empty>
        ) : (
          <TableWrap>
            <table aria-label="Share Users">
              <thead>
                <tr>
                  <th>Share User</th>
                  <th>Signs in With</th>
                  <th>Protocol Secrets</th>
                  <th>Shares</th>
                  <th>Last Used</th>
                  <th>Expires</th>
                  <th>State</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {list.map((u) => {
                  const st = shareUserState(u);
                  const active = u.state === "active";
                  return (
                    <tr key={u.id}>
                      <th scope="row">
                        <button
                          type="button"
                          className="link-button"
                          onClick={() => setEditing(u)}
                        >
                          {u.displayName || u.username}
                        </button>
                        <span className="fs-sub">
                          {[
                            u.username,
                            u.directoryName && u.source === "ldap"
                              ? u.directoryName
                              : "",
                            u.email,
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </span>
                      </th>
                      <td>{signsInWith(u)}</td>
                      <td>{protocolSecrets(u)}</td>
                      <td>{u.shares.length ? u.shares.join(", ") : "None"}</td>
                      <td>{lastUsedText(u.lastUsed, u.lastProtocol)}</td>
                      <td>
                        {soon(u.expiresAt) ? (
                          <Status tone="warn">{expiryText(u.expiresAt)}</Status>
                        ) : (
                          expiryText(u.expiresAt)
                        )}
                      </td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                      </td>
                      <td>
                        <RowMenu
                          label={`Actions for ${u.displayName || u.username}`}
                          actions={[
                            { label: "Edit", onSelect: () => setEditing(u) },
                            ...(u.source === "local" && u.email && active
                              ? [
                                  {
                                    label: "Send Invitation",
                                    onSelect: () => void act(u, "invite"),
                                  },
                                ]
                              : []),
                            ...(u.source === "local" && active
                              ? [
                                  {
                                    label: "Generate New Password",
                                    onSelect: () =>
                                      void act(u, "password", {
                                        generate: true,
                                      }),
                                  },
                                ]
                              : []),
                            active
                              ? {
                                  label: "Suspend",
                                  onSelect: () => void act(u, "suspend"),
                                }
                              : {
                                  label: "Resume",
                                  onSelect: () => void act(u, "resume"),
                                },
                          ]}
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
        <HelpTip as="div" doc="fileshare" className="panel-note">
          Expired Share Users are suspended, never removed. Membership of a
          directory group with access can create Share Users on first sign-in.
        </HelpTip>
      </Panel>
      {(creating || editing) && (
        <ShareUserDialog
          user={editing ?? undefined}
          onClose={() => {
            setCreating(false);
            setEditing(null);
          }}
          onSaved={(out) => {
            setCreating(false);
            setEditing(null);
            if (out?.password)
              setShown({
                title: "Password for the New Share User",
                text: out.password,
              });
            else if (out?.link)
              setShown({
                title: "Invitation Created",
                text: out.link,
              });
            else if (out?.warning)
              setShown({ title: "Share User Created", text: out.warning });
            void load();
          }}
        />
      )}
      {shown && (
        <Modal title={shown.title} onClose={() => setShown(null)}>
          <div className="fs-form">
            <p className="muted">
              Shown once. Pass it on securely; WeManageIt keeps only a hash.
            </p>
            <code className="fs-secret">{shown.text}</code>
            <div className="form-actions">
              <button
                type="button"
                onClick={() => void navigator.clipboard?.writeText(shown.text)}
              >
                Copy
              </button>
              <button className="primary" onClick={() => setShown(null)}>
                Done
              </button>
            </div>
          </div>
        </Modal>
      )}
    </>
  );
}

type KeyRow = { publicKey: string; name: string; expires: string };
type Kind = "local" | "ldap" | "sso";
type PasswordMode = "invite" | "generate" | "none";

const day = (d: string) => (d ? new Date(d + "T23:59:59").toISOString() : null);

function ShareUserDialog({
  user,
  onClose,
  onSaved,
}: {
  user?: ShareUser;
  onClose: () => void;
  onSaved: (out?: Created) => void;
}) {
  const [kind, setKind] = useState<Kind>(user?.source ?? "local");
  const [username, setUsername] = useState(user?.username ?? "");
  const [displayName, setDisplayName] = useState(user?.displayName ?? "");
  const [email, setEmail] = useState(user?.email ?? "");
  const [expires, setExpires] = useState(user?.expiresAt?.slice(0, 10) ?? "");
  const [mode, setMode] = useState<PasswordMode>("invite");
  const [keys, setKeys] = useState<KeyRow[]>([
    { publicKey: "", name: "", expires: "" },
  ]);
  const [selfService, setSelfService] = useState(user?.selfService ?? true);
  const [providers, setProviders] = useState<SignInProvider[]>([]);
  const [provider, setProvider] = useState("");
  const [account, setAccount] = useState("");
  const [found, setFound] = useState("");
  const [shares, setShares] = useState<Share[]>([]);
  const [share, setShare] = useState("");
  const [level, setLevel] = useState("upload");
  const [addresses, setAddresses] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (user) return;
    api<SignInProvider[]>("/share-users/providers")
      .then(setProviders)
      .catch(() => setProviders([]));
    api<Share[]>("/file-shares?state=active")
      .then(setShares)
      .catch(() => setShares([]));
  }, [user]);
  const directories = providers.filter(
    (p) => p.kind === "ldap" || p.kind === "ad",
  );
  const sso = providers.filter((p) => p.kind !== "ldap" && p.kind !== "ad");
  useEffect(() => {
    const list = kind === "ldap" ? directories : kind === "sso" ? sso : [];
    if (list.length && !list.some((p) => p.id === provider))
      setProvider(list[0].id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [kind, providers]);
  useEffect(() => {
    setFound("");
    if (kind !== "ldap" || !provider || !account.trim()) return;
    const t = setTimeout(() => {
      api<{ name: string; dn: string }>(
        `/share-users/directory?provider=${provider}&username=${encodeURIComponent(account.trim())}`,
      )
        .then((d) => setFound(`Found: ${d.name} · ${d.dn}`))
        .catch((e) => setFound(message(e)));
    }, 400);
    return () => clearTimeout(t);
  }, [kind, provider, account]);
  async function save(e: React.FormEvent) {
    e.preventDefault();
    setError("");
    if (user) {
      setBusy(true);
      try {
        await api(`/share-users/${user.id}`, "PUT", {
          displayName,
          email,
          expiresAt: day(expires),
          selfService,
          note: user.note,
        });
        onSaved();
      } catch (e) {
        setError(message(e));
        setBusy(false);
      }
      return;
    }
    const bad = addressProblem(addresses);
    if (bad) return setError(bad);
    const sshKeys = keys
      .filter((k) => k.publicKey.trim())
      .map((k) => ({
        publicKey: k.publicKey.trim(),
        name: k.name,
        expiresAt: day(k.expires),
      }));
    for (const k of sshKeys) {
      const p = keyProblem(k.publicKey);
      if (p) return setError(p);
    }
    if (kind === "local" && mode === "none" && !sshKeys.length)
      return setError("Without a password, add at least one SSH key.");
    if (kind === "local" && mode === "invite" && !email.trim())
      return setError("Add an email address to send the invitation to.");
    setBusy(true);
    try {
      const out = await api<Created>("/share-users", "POST", {
        source: kind,
        username: kind === "ldap" ? account.trim() : username.trim(),
        displayName,
        email,
        expiresAt: day(expires),
        passwordMode: kind === "local" ? mode : "none",
        sshKeys: kind === "local" ? sshKeys : [],
        selfService,
        providerId: kind === "local" ? "" : provider,
        directoryUsername: kind === "ldap" ? account.trim() : "",
        grants: share
          ? [{ shareId: share, level, allowCidrs: splitList(addresses) }]
          : [],
      });
      onSaved(out);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const expiresField = (
    <Field label="Expires" hint="Suspended at expiry">
      <input
        type="date"
        value={expires}
        onChange={(e) => setExpires(e.target.value)}
      />
    </Field>
  );
  return (
    <Modal
      title={user ? "Edit Share User" : "New Share User"}
      onClose={onClose}
      wide
    >
      <form className="fs-form" onSubmit={save}>
        <ErrorBox error={error} />
        {!user && (
          <fieldset>
            <legend>Signs In With</legend>
            <div
              className="fs-choices"
              role="radiogroup"
              aria-label="Signs In With"
            >
              {(
                [
                  [
                    "local",
                    "Local Account",
                    "Password and/or SSH keys kept by WeManageIt",
                  ],
                  [
                    "ldap",
                    "LDAP Directory",
                    "Directory password, checked live on every sign-in",
                  ],
                  [
                    "sso",
                    "Single Sign-On",
                    "OIDC or SAML on the File Share page; a file access password or key for protocols",
                  ],
                ] as [Kind, string, string][]
              ).map(([id, label, detail]) => (
                <button
                  key={id}
                  type="button"
                  role="radio"
                  className="fs-choice"
                  aria-checked={kind === id}
                  onClick={() => setKind(id)}
                >
                  <strong>{label}</strong>
                  <small>{detail}</small>
                </button>
              ))}
            </div>
          </fieldset>
        )}
        {(kind === "local" || user) && (
          <>
            <div className="form-grid">
              <Field label="Username">
                <input
                  className="mono"
                  value={username}
                  disabled={!!user}
                  required={!user}
                  minLength={3}
                  maxLength={64}
                  autoComplete="off"
                  onChange={(e) => setUsername(e.target.value)}
                />
              </Field>
              <Field label="Display Name">
                <input
                  value={displayName}
                  maxLength={80}
                  onChange={(e) => setDisplayName(e.target.value)}
                />
              </Field>
              <Field label="Email">
                <input
                  type="email"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                />
              </Field>
              {expiresField}
            </div>
            {!user && (
              <>
                <fieldset>
                  <legend>Password</legend>
                  <div
                    className="fs-choices"
                    role="radiogroup"
                    aria-label="Password"
                  >
                    {(
                      [
                        [
                          "invite",
                          "Send Invitation",
                          "They choose a password from an emailed link (72 hours)",
                        ],
                        [
                          "generate",
                          "Set Now",
                          "Generate one to pass on yourself",
                        ],
                        ["none", "No Password", "SSH keys only"],
                      ] as [PasswordMode, string, string][]
                    ).map(([id, label, detail]) => (
                      <button
                        key={id}
                        type="button"
                        role="radio"
                        className="fs-choice"
                        aria-checked={mode === id}
                        onClick={() => setMode(id)}
                      >
                        <strong>{label}</strong>
                        <small>{detail}</small>
                      </button>
                    ))}
                  </div>
                </fieldset>
                <fieldset>
                  <legend>SSH Keys</legend>
                  {keys.map((k, i) => (
                    <div key={i} className="fs-form">
                      <Field
                        label="Public Key"
                        keepHint
                        hint={
                          keyProblem(k.publicKey) ||
                          "ed25519, ECDSA, or RSA of 3072 bits or more"
                        }
                      >
                        <textarea
                          className="mono"
                          rows={3}
                          value={k.publicKey}
                          onChange={(e) =>
                            setKeys((list) =>
                              list.map((x, j) =>
                                j === i
                                  ? { ...x, publicKey: e.target.value }
                                  : x,
                              ),
                            )
                          }
                        />
                      </Field>
                      <div className="form-grid">
                        <Field label="Key Name">
                          <input
                            value={k.name}
                            maxLength={80}
                            onChange={(e) =>
                              setKeys((list) =>
                                list.map((x, j) =>
                                  j === i ? { ...x, name: e.target.value } : x,
                                ),
                              )
                            }
                          />
                        </Field>
                        <Field label="Key Expires">
                          <input
                            type="date"
                            value={k.expires}
                            onChange={(e) =>
                              setKeys((list) =>
                                list.map((x, j) =>
                                  j === i
                                    ? { ...x, expires: e.target.value }
                                    : x,
                                ),
                              )
                            }
                          />
                        </Field>
                      </div>
                    </div>
                  ))}
                  <div>
                    <button
                      type="button"
                      disabled={keys.length >= 20}
                      onClick={() =>
                        setKeys((list) => [
                          ...list,
                          { publicKey: "", name: "", expires: "" },
                        ])
                      }
                    >
                      Add Another Key
                    </button>
                  </div>
                </fieldset>
              </>
            )}
            <label className="fs-check">
              <input
                type="checkbox"
                checked={selfService}
                onChange={(e) => setSelfService(e.target.checked)}
              />
              <span>
                Self-Service
                <HelpTip as="small" doc="fileshare">
                  They may change their password, add or revoke keys and set a
                  file access password on the File Share page
                </HelpTip>
              </span>
            </label>
          </>
        )}
        {kind === "ldap" && !user && (
          <>
            <div className="form-grid">
              <Field label="Directory">
                <select
                  value={provider}
                  onChange={(e) => setProvider(e.target.value)}
                >
                  {directories.length === 0 && (
                    <option value="">No LDAP or AD providers</option>
                  )}
                  {directories.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field helpDoc="fileshare" label="Directory Account" hint={found}>
                <input
                  className="mono"
                  value={account}
                  required
                  onChange={(e) => setAccount(e.target.value)}
                />
              </Field>
              {expiresField}
            </div>
            <HelpTip doc="fileshare" className="fs-callout info">
              Protocols check the directory password live. SMB cannot, so it
              needs a file access password.
            </HelpTip>
          </>
        )}
        {kind === "sso" && !user && (
          <>
            <div className="form-grid">
              <Field label="Provider">
                <select
                  value={provider}
                  onChange={(e) => setProvider(e.target.value)}
                >
                  {sso.length === 0 && (
                    <option value="">No single sign-on providers</option>
                  )}
                  {sso.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field
                helpDoc="fileshare"
                label="Email"
                hint="Linked at their first sign-in with this provider"
              >
                <input
                  type="email"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                />
              </Field>
              {expiresField}
            </div>
            <HelpTip doc="fileshare" className="fs-callout info">
              They sign in to the File Share page with SSO. For SFTP, WebDAV or
              FTPS they create a file access password or add an SSH key on{" "}
              <strong>My Access</strong>, after a fresh SSO sign-in.
            </HelpTip>
          </>
        )}
        {!user && (
          <fieldset>
            <legend>Initial Access</legend>
            <div className="form-grid">
              <Field label="Share">
                <select
                  value={share}
                  onChange={(e) => setShare(e.target.value)}
                >
                  <option value="">None yet</option>
                  {shares.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Level">
                <select
                  value={level}
                  disabled={!share}
                  onChange={(e) => setLevel(e.target.value)}
                >
                  <option value="upload">Upload Only</option>
                  <option value="read">Read</option>
                  <option value="write">Read and Write</option>
                </select>
              </Field>
              <Field label="Allowed Addresses">
                <input
                  className="mono"
                  value={addresses}
                  disabled={!share}
                  onChange={(e) => setAddresses(e.target.value)}
                />
              </Field>
            </div>
          </fieldset>
        )}
        <div className="form-actions">
          <HelpTip as="span" doc="fileshare" className="muted">
            They cannot open the main WeManageIt app and have no role in it.
          </HelpTip>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {user ? "Save Changes" : "Create Share User"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
