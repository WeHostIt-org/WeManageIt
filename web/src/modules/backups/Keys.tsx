import { useEffect, useState } from "react";
import { api, message, type Environment } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { useEdition } from "../../lib/edition";

type Keys = {
  shared: boolean;
  versions: {
    version: number;
    resticKey: string;
    state: string;
    createdBy: string;
    createdAt: string;
    retiredAt: string | null;
    message: string;
  }[];
  reveals: {
    version: number;
    revealedBy: string;
    reason: string;
    at: string;
  }[];
  keys: {
    id: string;
    user: string;
    host: string;
    created: string;
    current: boolean;
  }[];
  error?: string;
};

const tones: Record<string, string> = {
  active: "good",
  retired: "neutral",
  pending: "warn",
  failed: "bad",
};

// KeysDialog manages a repository's data key: its password versions,
// rotation to a brought or generated password, the restic keys the
// repository holds (revoking others), and a recorded reveal for recovery.
// These keys protect the backups themselves; Core's master.key only
// encrypts the passwords Core stores.
export function KeysDialog({
  repository,
  servers,
  onClose,
}: {
  repository: { id: string; name: string };
  servers: Environment[];
  onClose: () => void;
}) {
  const [server, setServer] = useState(servers[0]?.id ?? ""),
    [keys, setKeys] = useState<Keys | null>(null),
    [password, setPassword] = useState(""),
    [reason, setReason] = useState(""),
    [revealed, setRevealed] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const base = `/backup-repositories/${repository.id}/keys`,
    product = useEdition().product;
  async function load() {
    try {
      setKeys(await api<Keys>(`${base}?environmentId=${server}`));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [server]);
  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true);
    try {
      await fn();
      setNotice(done);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={"Keys of " + repository.name} onClose={onClose}>
      <p className="muted">
        The repository's password opens its restic key, which protects the
        backups. It is separate from Core's master.key, which only encrypts the
        passwords Core stores: keep a copy of this password somewhere Core is
        not, to restore without Core.
      </p>
      <ErrorBox error={error || keys?.error || ""} />
      {notice && <p role="status">{notice}</p>}
      <Field label="Through Server">
        <select value={server} onChange={(e) => setServer(e.target.value)}>
          {servers.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
      </Field>
      {keys?.shared ? (
        <p className="notice" role="note">
          This repository's password is a shared value. Rotate it outside{" "}
          {product}, then update the shared value.
        </p>
      ) : (
        <fieldset className="backup-source">
          <legend>Rotate</legend>
          <Field
            label="New password"
            hint="Bring your own (12 characters or more), or leave empty to generate one. The new key is added and checked before the old one is removed."
          >
            <input
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          <button
            disabled={busy || !server}
            onClick={() =>
              void act(async () => {
                await api(`${base}/rotate`, "POST", {
                  environmentId: server,
                  newPassword: password,
                });
                setPassword("");
              }, "Rotated. The new password is in use.")
            }
          >
            Rotate Key
          </button>
        </fieldset>
      )}
      {keys && (
        <>
          <h4>Password Versions</h4>
          <ul className="update-events" aria-label="Key versions">
            {keys.versions.map((v) => (
              <li key={v.version}>
                <Badge tone={tones[v.state] ?? "neutral"}>{v.state}</Badge>
                <span>
                  Version {v.version}
                  {v.resticKey && ` · key ${v.resticKey.slice(0, 8)}`}
                  {v.createdBy && ` · by ${v.createdBy}`}
                  {v.message && ` · ${v.message}`}
                </span>
                <time>{new Date(v.createdAt).toLocaleString()}</time>
              </li>
            ))}
          </ul>
          <h4>Keys in the Repository</h4>
          <ul className="update-events" aria-label="Repository keys">
            {keys.keys.map((k) => (
              <li key={k.id}>
                <span className="mono">{k.id.slice(0, 8)}</span>
                <span>
                  {k.current ? "in use by " + product : "another key"} ·{" "}
                  {k.user}@{k.host}
                </span>
                <time>{k.created && new Date(k.created).toLocaleString()}</time>
                {!k.current && (
                  <button
                    disabled={busy}
                    onClick={() =>
                      void act(
                        () =>
                          api(`${base}/${k.id.slice(0, 8)}/remove`, "POST", {
                            environmentId: server,
                          }),
                        "Key revoked.",
                      )
                    }
                  >
                    Revoke
                  </button>
                )}
              </li>
            ))}
          </ul>
          <h4>Reveal for Recovery</h4>
          <p className="muted small">
            Shows the password in use, after signing in within five minutes.
            Each reveal is recorded with its reason.
          </p>
          <div className="row">
            <input
              aria-label="Reason to reveal"
              placeholder="Reason"
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
            <button
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  const r = await api<{ password: string }>(
                    `${base}/reveal`,
                    "POST",
                    { reason },
                  );
                  setRevealed(r.password);
                }, "Revealed and recorded.")
              }
            >
              Reveal
            </button>
          </div>
          {revealed && (
            <pre className="mono" aria-label="Revealed password">
              {revealed}
            </pre>
          )}
          {keys.reveals.length > 0 && (
            <ul aria-label="Reveals">
              {keys.reveals.map((r, i) => (
                <li key={i}>
                  {r.revealedBy}: {r.reason} · {new Date(r.at).toLocaleString()}
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </Modal>
  );
}
