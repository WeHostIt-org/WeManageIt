// My Access on the File Share page, after the approved mockup
// (docs/design/file-sharing/portal-access.html): the file access password,
// SSH keys, and how to connect each file program.
import { useCallback, useEffect, useState } from "react";
import { ErrorBox, Field, Modal, TableWrap } from "../components/ui";
import { message } from "../lib/api";
import { tabKeys, Status } from "../components/workspace";
import {
  expiryText,
  keyProblem,
  lastUsedText,
  type Secret,
} from "../modules/fileshare/model";
import { call, Failure, type Connect, type Me } from "./api";
import { HelpTip } from "../components/HelpTip";

type Access = {
  secrets: Secret[];
  selfService: boolean;
  accountPassword: boolean;
  signIn: string;
  provider: string;
};

const day = (d: string) => (d ? new Date(d + "T23:59:59").toISOString() : null);

function shortPrint(fp: string) {
  return fp.length > 20 ? fp.slice(0, 11) + "…" + fp.slice(-4) : fp;
}

function CopyRow({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="fs-copy">
      <code>{text}</code>
      <button
        type="button"
        onClick={() =>
          void navigator.clipboard?.writeText(text).then(() => {
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          })
        }
      >
        {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}

export default function MyAccess({ me }: { me: Me }) {
  const [access, setAccess] = useState<Access | null>(null);
  const [error, setError] = useState("");
  const [fresh, setFresh] = useState(false);
  const [shown, setShown] = useState("");
  const [choosing, setChoosing] = useState(false);
  const [adding, setAdding] = useState(false);
  const load = useCallback(async () => {
    try {
      setAccess(await call<Access>("/access"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  // A change needs a recent sign-in: the answer says so, and signing in
  // again gives one.
  function failed(e: unknown) {
    const f = e as Failure;
    if (f.status === 403 && f.body?.stepUp) setFresh(true);
    else setError(message(f));
  }
  async function add(body: Record<string, unknown>) {
    setError("");
    try {
      const out = await call<{ password?: string }>("/access", "POST", body);
      if (out.password) setShown(out.password);
      await load();
      return true;
    } catch (e) {
      failed(e);
      return false;
    }
  }
  async function revoke(s: Secret) {
    setError("");
    try {
      await call(`/access/${s.id}/revoke`, "POST");
      if (s.kind === "password") setShown("");
      await load();
    } catch (e) {
      failed(e);
    }
  }
  const password = access?.secrets.find(
    (s) => s.kind === "password" && s.state === "active",
  );
  const keys = access?.secrets.filter(
    (s) => s.kind === "ssh-key" && s.state !== "revoked",
  );
  const via =
    access?.signIn === "sso"
      ? access.provider || "single sign-on"
      : access?.signIn === "ldap"
        ? "your directory account"
        : "";
  const locked = access && !access.selfService;
  return (
    <>
      <h1>My Access</h1>
      <p className="muted">
        {via
          ? `You sign in here with ${via}. `
          : "File programs (SFTP, FTPS, WebDAV) sign in with a file access password or an SSH key. "}
        {access?.signIn === "sso" &&
          `File programs cannot use ${via}, so they use a file access password or an SSH key instead.`}
        {access?.accountPassword &&
          "Your account password also works in file programs until you turn on two-factor."}
      </p>
      <ErrorBox error={error} />
      {fresh && (
        <p className="fs-callout info">
          Changing your file access needs a recent sign-in.{" "}
          <button
            type="button"
            onClick={() =>
              void call("/auth/logout", "POST", undefined, "/api").finally(() =>
                location.assign("/files/~access"),
              )
            }
          >
            Sign In Again
          </button>
        </p>
      )}
      {locked && (
        <p className="fs-callout">
          Your administrator manages your file access. Ask them to change your
          password or keys.
        </p>
      )}
      <div className="fs-two-col">
        <div className="fs-form">
          <section className="panel">
            <div className="panel-heading">
              <h2>File Access Password</h2>
              <span className="spacer" />
              {password ? (
                <Status tone="good">
                  Set
                  {password.expiresAt
                    ? ` · expires ${expiryText(password.expiresAt)}`
                    : ""}
                </Status>
              ) : (
                <Status tone="neutral">Not Set</Status>
              )}
            </div>
            <div className="panel-body fs-form">
              {password && (
                <p className="muted">
                  Created {expiryText(password.createdAt)} · last used{" "}
                  {password.lastUsed
                    ? `${lastUsedText(password.lastUsed, password.lastVia)}${password.lastIp ? " from " + password.lastIp : ""}`
                    : "never"}
                </p>
              )}
              {shown && (
                <>
                  <p className="fs-callout info">New password, shown once:</p>
                  <CopyRow text={shown} />
                </>
              )}
              {!locked && (
                <div className="toolbar">
                  <button
                    className="primary"
                    onClick={() =>
                      void add({ kind: "password", generate: true })
                    }
                  >
                    Generate New Password
                  </button>
                  <button onClick={() => setChoosing(true)}>
                    Choose My Own
                  </button>
                  {password && (
                    <button
                      className="danger"
                      onClick={() => void revoke(password)}
                    >
                      Revoke
                    </button>
                  )}
                </div>
              )}
              {access?.signIn === "sso" && (
                <p className="muted">
                  Changing it asks you to sign in with {via} again.
                </p>
              )}
            </div>
          </section>
          <section className="panel">
            <div className="panel-heading">
              <h2>SSH Keys</h2>
              <span className="spacer" />
              {!locked && (
                <button className="primary" onClick={() => setAdding(true)}>
                  Add SSH Key
                </button>
              )}
            </div>
            {keys && keys.length > 0 ? (
              <TableWrap>
                <table aria-label="SSH keys">
                  <thead>
                    <tr>
                      <th>Name</th>
                      <th>Fingerprint</th>
                      <th>Last Used</th>
                      <th>Expires</th>
                      <th aria-label="Actions" />
                    </tr>
                  </thead>
                  <tbody>
                    {keys.map((k) => (
                      <tr key={k.id}>
                        <th scope="row">
                          {k.name || "Unnamed key"}
                          <span className="fs-sub">{k.keyType}</span>
                        </th>
                        <td className="mono" title={k.fingerprint}>
                          {shortPrint(k.fingerprint)}
                        </td>
                        <td>{lastUsedText(k.lastUsed, k.lastVia)}</td>
                        <td>
                          {k.state === "expired" ? (
                            <Status tone="neutral">Expired</Status>
                          ) : (
                            expiryText(k.expiresAt)
                          )}
                        </td>
                        <td>
                          <button
                            className="text-button danger"
                            onClick={() => void revoke(k)}
                          >
                            Revoke
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            ) : (
              <p className="panel-note">No SSH keys.</p>
            )}
          </section>
        </div>
        <ConnectPanel me={me} />
      </div>
      {choosing && (
        <ChooseDialog
          onClose={() => setChoosing(false)}
          onSave={async (password, expires) => {
            if (
              await add({ kind: "password", password, expiresAt: day(expires) })
            )
              setChoosing(false);
          }}
        />
      )}
      {adding && (
        <KeyDialog
          onClose={() => setAdding(false)}
          onSave={async (publicKey, name, expires) => {
            if (
              await add({
                kind: "ssh-key",
                publicKey,
                name,
                expiresAt: day(expires),
              })
            )
              setAdding(false);
          }}
        />
      )}
    </>
  );
}

function ConnectPanel({ me }: { me: Me }) {
  const list: Connect[] = me.connect ?? [];
  const [tab, setTab] = useState(list[0]?.protocol ?? "");
  const c = list.find((x) => x.protocol === tab);
  return (
    <section className="panel">
      <div className="panel-heading">
        <h2>Connect</h2>
      </div>
      <div className="panel-body fs-form">
        {list.length === 0 ? (
          <p className="muted">
            No file programs are turned on for this server yet.
          </p>
        ) : (
          <>
            <div className="tabs" role="tablist" aria-label="Protocol">
              {list.map((x) => (
                <button
                  key={x.protocol}
                  type="button"
                  role="tab"
                  aria-selected={x.protocol === tab}
                  tabIndex={x.protocol === tab ? 0 : -1}
                  onKeyDown={tabKeys}
                  onClick={() => setTab(x.protocol)}
                >
                  {x.label}
                </button>
              ))}
            </div>
            {c && <ConnectDetail c={c} me={me} />}
          </>
        )}
      </div>
    </section>
  );
}

function ConnectDetail({ c, me }: { c: Connect; me: Me }) {
  if (!c.available)
    return (
      <p className="fs-callout">
        {c.note || `${c.label} is not available on this server.`}
      </p>
    );
  const user = me.user.username;
  const blocked = me.shares.filter((s) => !s.protocols.includes(c.protocol));
  const usable = me.shares.filter((s) => s.protocols.includes(c.protocol));
  if (c.protocol === "webdav")
    return (
      <>
        <CopyRow text={c.url} />
        <HelpTip doc="fileshare">
          <strong>Windows:</strong> File Explorer → This PC → Map Network Drive
          → paste the address → sign in with your username and file access
          password.
        </HelpTip>
        <HelpTip doc="fileshare">
          <strong>macOS:</strong> Finder → Go → Connect To Server (⌘K) → paste
          the address.
        </HelpTip>
        <HelpTip doc="fileshare" className="muted">
          Large uploads are faster and resumable on this page or over SFTP.
        </HelpTip>
      </>
    );
  return (
    <>
      <dl className="facts">
        <dt>Host</dt>
        <dd className="mono">{c.host}</dd>
        <dt>Port</dt>
        <dd className="mono">{c.port}</dd>
        <dt>Username</dt>
        <dd className="mono">{user}</dd>
        <dt>Password</dt>
        <dd>
          {c.protocol === "sftp"
            ? "Your file access password, or an SSH key"
            : "Your file access password"}
        </dd>
      </dl>
      {c.fingerprint && (
        <>
          <h3>Check the Server on First Connect</h3>
          <CopyRow text={c.fingerprint} />
        </>
      )}
      {c.command && (
        <>
          <h3>Command Line</h3>
          <CopyRow text={c.command.replace("{user}", user)} />
        </>
      )}
      <p className="muted">
        {c.note}
        {usable.length > 0 && (
          <>
            {" "}
            Your shares appear as folders:{" "}
            {usable.map((s, i) => (
              <span key={s.slug}>
                {i > 0 && ", "}
                <code>/{s.slug}</code>
              </span>
            ))}
            .
          </>
        )}
        {blocked.length > 0 &&
          ` ${blocked.map((s) => s.name).join(", ")} ${blocked.length === 1 ? "does" : "do"} not allow ${c.label} for you.`}
      </p>
    </>
  );
}

function ChooseDialog({
  onClose,
  onSave,
}: {
  onClose: () => void;
  onSave: (password: string, expires: string) => Promise<void>;
}) {
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");
  const [expires, setExpires] = useState("");
  const [error, setError] = useState("");
  return (
    <Modal title="Choose My Own" onClose={onClose}>
      <form
        className="fs-form"
        onSubmit={(e) => {
          e.preventDefault();
          const n = new TextEncoder().encode(password).length;
          if (n < 12 || n > 72)
            return setError("Use a password of 12–72 bytes.");
          if (password !== again) return setError("The passwords differ.");
          void onSave(password, expires);
        }}
      >
        <ErrorBox error={error} />
        <Field label="File Access Password" hint="At least 12 characters">
          <input
            type="password"
            autoComplete="new-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </Field>
        <Field label="Again">
          <input
            type="password"
            autoComplete="new-password"
            value={again}
            onChange={(e) => setAgain(e.target.value)}
          />
        </Field>
        <Field label="Expires" hint="Empty for never">
          <input
            type="date"
            value={expires}
            onChange={(e) => setExpires(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Set Password</button>
        </div>
      </form>
    </Modal>
  );
}

function KeyDialog({
  onClose,
  onSave,
}: {
  onClose: () => void;
  onSave: (publicKey: string, name: string, expires: string) => Promise<void>;
}) {
  const [key, setKey] = useState("");
  const [name, setName] = useState("");
  const [expires, setExpires] = useState("");
  const [error, setError] = useState("");
  return (
    <Modal title="Add SSH Key" onClose={onClose}>
      <form
        className="fs-form"
        onSubmit={(e) => {
          e.preventDefault();
          const p =
            keyProblem(key) || (key.trim() ? "" : "Paste a public key.");
          if (p) return setError(p);
          void onSave(key.trim(), name, expires);
        }}
      >
        <ErrorBox error={error} />
        <Field
          label="Public Key"
          keepHint
          hint="Paste the contents of ~/.ssh/id_ed25519.pub. Never the private key."
        >
          <textarea
            className="mono"
            rows={3}
            placeholder="ssh-ed25519 AAAA… name@computer"
            value={key}
            onChange={(e) => setKey(e.target.value)}
          />
        </Field>
        <div className="form-grid">
          <Field label="Name">
            <input
              value={name}
              maxLength={80}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Expires">
            <input
              type="date"
              value={expires}
              onChange={(e) => setExpires(e.target.value)}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Add Key</button>
        </div>
      </form>
    </Modal>
  );
}
