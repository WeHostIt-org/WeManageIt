import { LoadingPlaceholder } from "../../components/Skeleton";
// A share's Links and Protocols tabs (phase F5), after the approved mockup
// (docs/design/file-sharing/share-detail.html): the share's links with
// the New Link dialog, and the protocols and anonymous access it allows.
import { useCallback, useEffect, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  anonymousProtocols,
  defaultLinkExpiry,
  expiryText,
  latestLinkExpiry,
  linkExpiryAt,
  linkHint,
  linkKind,
  linkProblem,
  linkProtection,
  linkState,
  linkUse,
  parseSize,
  protocolLabel,
  protocols,
  soon,
  type FileProtocol,
  type Link,
  type LinkCreated,
  type Share,
} from "./model";
import { formatTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

/** shareUpdate is a share as PUT /api/file-shares/{id} takes it. */
const shareUpdate = (s: Share) => ({
  name: s.name,
  slug: s.slug,
  description: s.description,
  readOnly: s.readOnly,
  allowSystem: s.allowSystem,
  quotaBytes: s.quotaBytes,
  maxFileBytes: s.maxFileBytes,
  protocols: s.protocols,
  showHidden: s.showHidden,
  anonymous: s.anonymous,
  version: s.version,
});

export function LinksTab({
  share,
  manager,
}: {
  share: Share;
  manager: boolean;
}) {
  const [links, setLinks] = useState<Link[] | null>(null);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<LinkCreated | null>(null);
  const [revoking, setRevoking] = useState<Link | null>(null);
  const load = useCallback(async () => {
    try {
      setLinks(await api<Link[]>(`/file-shares/${share.id}/links`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [share.id]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/file-shares"], load, {
    dirty: () => creating || !!created || !!revoking,
  });
  const web = share.protocols.includes("web");
  const canCreate = manager && share.state === "active" && web;
  return (
    <>
      <Panel
        title="Links"
        flush
        action={
          canCreate && (
            <button className="primary" onClick={() => setCreating(true)}>
              New Link
            </button>
          )
        }
      >
        <ErrorBox error={error} />
        {!web && share.state === "active" && (
          <p className="fs-callout">
            Links are web pages: allow Web on this share before making one.
          </p>
        )}
        {!links ? (
          !error && <LoadingPlaceholder label="Loading links…" inset />
        ) : links.length === 0 ? (
          <p className="panel-note">
            No links yet.{" "}
            <HelpTip as="span" doc="fileshare">
              A link lets anyone who has it download files, or upload them to a
              drop box, without an account.
            </HelpTip>
          </p>
        ) : (
          <TableWrap>
            <table aria-label="Links">
              <thead>
                <tr>
                  <th>Link</th>
                  <th>Kind</th>
                  <th>Folder or File</th>
                  <th>Protection</th>
                  <th>Downloads</th>
                  <th>Expires</th>
                  <th>Created By</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {links.map((l) => {
                  const st = linkState(l.state);
                  return (
                    <tr key={l.id}>
                      <td>
                        {l.label}
                        <span className="fs-sub mono">{linkHint(l.hint)}</span>
                      </td>
                      <td>{linkKind(l)}</td>
                      <td className="mono">{l.path}</td>
                      <td>{linkProtection(l)}</td>
                      <td>
                        {linkUse(l)}
                        {l.state === "limit" && (
                          <>
                            {" "}
                            <Status tone={st.tone}>{st.text}</Status>
                          </>
                        )}
                      </td>
                      <td>
                        {l.state === "active" || l.state === "limit" ? (
                          soon(l.expiresAt) ? (
                            <Status tone="warn">
                              <Ago at={l.expiresAt} />
                            </Status>
                          ) : (
                            expiryText(l.expiresAt)
                          )
                        ) : (
                          <>
                            <Status tone={st.tone}>{st.text}</Status>
                            <span className="fs-sub">
                              {l.state === "revoked" && l.revokedAt
                                ? expiryText(l.revokedAt)
                                : l.state === "locked" && l.lockedUntil
                                  ? `Until ${formatTime(l.lockedUntil)}`
                                  : expiryText(l.expiresAt)}
                            </span>
                          </>
                        )}
                      </td>
                      <td>{l.createdByName || "—"}</td>
                      <td>
                        {manager && l.state !== "revoked" && (
                          <button
                            className="link-button fs-danger"
                            onClick={() => setRevoking(l)}
                          >
                            Revoke
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
        <div className="table-footer">
          <span>
            Links are shown once, when they are made. Links stop working when
            their creator loses access.
          </span>
        </div>
      </Panel>
      {creating && (
        <NewLinkDialog
          share={share}
          onClose={() => setCreating(false)}
          onCreated={(c) => {
            setCreating(false);
            setCreated(c);
            void load();
          }}
        />
      )}
      {created && (
        <Modal
          closeOnBackdrop={false}
          title="Link Created"
          onClose={() => setCreated(null)}
        >
          <div className="fs-form">
            <p className="muted">
              Shown once. Copy it now: WeManageIt keeps only a hash, so this
              address will not be shown again.
            </p>
            <code className="fs-secret">{created.url}</code>
            <div className="form-actions">
              <button
                type="button"
                onClick={() => void navigator.clipboard?.writeText(created.url)}
              >
                Copy
              </button>
              <button className="primary" onClick={() => setCreated(null)}>
                Done
              </button>
            </div>
          </div>
        </Modal>
      )}
      {revoking && (
        <Modal title="Revoke Link" onClose={() => setRevoking(null)}>
          <p>
            “{revoking.label}” stops working at once for everyone who has it.
            This cannot be undone; make a new link to share again.
          </p>
          <div className="form-actions">
            <button onClick={() => setRevoking(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                api(
                  `/file-shares/${share.id}/links/${revoking.id}/revoke`,
                  "POST",
                )
                  .then(() => {
                    setRevoking(null);
                    void load();
                  })
                  .catch((e) => {
                    setRevoking(null);
                    setError(message(e));
                  })
              }
            >
              Revoke
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

function NewLinkDialog({
  share,
  onClose,
  onCreated,
}: {
  share: Share;
  onClose: () => void;
  onCreated: (c: LinkCreated) => void;
}) {
  const [kind, setKind] = useState<"files" | "dropbox">("files");
  const [path, setPath] = useState("/");
  const [label, setLabel] = useState("");
  const [expires, setExpires] = useState(() => defaultLinkExpiry());
  const [maxDownloads, setMaxDownloads] = useState("");
  const [password, setPassword] = useState("");
  const [maxUpload, setMaxUpload] = useState("");
  const [allowUpload, setAllowUpload] = useState(false);
  const [notify, setNotify] = useState(true);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const uploads = kind === "dropbox" || allowUpload;
  const maxUploadBytes = uploads ? parseSize(maxUpload) : null;
  async function save(e: React.FormEvent) {
    e.preventDefault();
    const bad = linkProblem({
      path: path.trim(),
      expires,
      password,
      maxDownloads: kind === "files" ? maxDownloads : "",
      maxUploadBytes,
    });
    if (bad) return setError(bad);
    setBusy(true);
    setError("");
    try {
      onCreated(
        await api<LinkCreated>(`/file-shares/${share.id}/links`, "POST", {
          kind,
          path: path.trim(),
          allowUpload: kind === "files" && allowUpload,
          password,
          expiresAt: linkExpiryAt(expires),
          maxDownloads:
            kind === "files" && maxDownloads.trim()
              ? Number(maxDownloads)
              : null,
          maxUploadBytes,
          notify,
          label: label.trim(),
          message: note.trim(),
        }),
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="New Link" onClose={onClose} medium>
      <form className="fs-form" onSubmit={save}>
        <ErrorBox error={error} />
        <div className="fs-choices" role="radiogroup" aria-label="Kind">
          {(
            [
              [
                "files",
                "Files",
                "A page listing a folder, or one file, to download",
              ],
              [
                "dropbox",
                "Drop Box",
                "Upload only; visitors never see other files",
              ],
            ] as ["files" | "dropbox", string, string][]
          ).map(([id, title, detail]) => (
            <button
              key={id}
              type="button"
              role="radio"
              className="fs-choice"
              aria-checked={kind === id}
              disabled={id === "dropbox" && !share.writable}
              onClick={() => setKind(id)}
            >
              <strong>{title}</strong>
              <small>{detail}</small>
            </button>
          ))}
        </div>
        {!share.writable && (
          <p className="fs-callout">
            Only download links can be made now: {share.writesUnavailable}.
          </p>
        )}
        <div className="form-grid">
          <Field
            helpDoc="fileshare"
            label={kind === "dropbox" ? "Folder" : "Folder or File"}
            hint="A path in the share; / is the whole share."
          >
            <input
              className="mono"
              value={path}
              autoFocus
              onChange={(e) => setPath(e.target.value)}
            />
          </Field>
          <Field label="Label" hint="Empty: the folder’s or file’s name.">
            <input
              value={label}
              maxLength={120}
              onChange={(e) => setLabel(e.target.value)}
            />
          </Field>
          <Field label="Expires" hint="Required · at most 365 days">
            <input
              type="date"
              value={expires}
              // Tomorrow: 7 days after 6 days ago.
              min={defaultLinkExpiry(new Date(Date.now() - 6 * 86400_000))}
              max={latestLinkExpiry()}
              required
              onChange={(e) => setExpires(e.target.value)}
            />
          </Field>
          {kind === "files" && (
            <Field label="Download Limit" hint="Empty for no limit.">
              <input
                type="number"
                min={1}
                max={1000000}
                value={maxDownloads}
                onChange={(e) => setMaxDownloads(e.target.value)}
              />
            </Field>
          )}
          <Field label="Password" hint="Optional · 8 to 72 characters">
            <input
              type="password"
              autoComplete="new-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          {uploads && (
            <Field label="Upload Size Limit" hint="Per file · empty for none.">
              <input
                value={maxUpload}
                placeholder="2 GB"
                onChange={(e) => setMaxUpload(e.target.value)}
              />
            </Field>
          )}
        </div>
        <Field label="Message" hint="Shown to visitors on the link’s page.">
          <input
            value={note}
            maxLength={1000}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        {kind === "files" && (
          <label className="fs-check">
            <input
              type="checkbox"
              checked={allowUpload}
              disabled={!share.writable}
              onChange={(e) => setAllowUpload(e.target.checked)}
            />
            <span>
              Allow Upload
              <HelpTip as="small" doc="fileshare">
                Visitors may add files to this folder. Existing files are never
                replaced.
              </HelpTip>
            </span>
          </label>
        )}
        <label className="fs-check">
          <input
            type="checkbox"
            checked={notify}
            onChange={(e) => setNotify(e.target.checked)}
          />
          <span>
            Notify Me
            <HelpTip as="small" doc="fileshare">
              {kind === "dropbox"
                ? "When someone uploads"
                : "When someone uploads or the download limit is reached"}
            </HelpTip>
          </span>
        </label>
        <div className="form-actions">
          <span className="muted">
            Recorded as <code>fileshare.link.create</code>
          </span>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Create Link
          </button>
        </div>
      </form>
    </Modal>
  );
}

const portOf = (listen: string, fallback: number) =>
  Number(/:(\d+)$/.exec(listen)?.[1] ?? fallback);

/** ProtocolsTab is a share's protocols and anonymous access. */
export function ProtocolsTab({
  share,
  user,
  manager,
  onSaved,
}: {
  share: Share;
  user: User;
  manager: boolean;
  onSaved: (s: Share) => void;
}) {
  const [instance, setInstance] = useState<FileProtocol[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    // The instance's protocol settings are for administrators.
    if (user.role !== "admin") return;
    api<FileProtocol[]>("/file-protocols")
      .then(setInstance)
      .catch(() => setInstance(null));
  }, [user.role]);
  async function save(change: Partial<Share>) {
    setBusy(true);
    setError("");
    try {
      onSaved(
        await api<Share>(
          `/file-shares/${share.id}`,
          "PUT",
          shareUpdate({ ...share, ...change }),
        ),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const row = (p: string) => instance?.find((x) => x.protocol === p);
  const sftp = row("sftp");
  const sshPort = sftp ? portOf(sftp.listen, 2222) : 2222;
  // on says whether the instance serves a protocol: true, false, or
  // undefined when this user cannot see the instance's settings.
  const on = (p: string): boolean | undefined => {
    if (p === "web") return true;
    if (!instance) return undefined;
    if (p === "scp") return !!sftp?.enabled && !!sftp.options.scp;
    return !!row(p)?.enabled;
  };
  const instanceText = (p: string) => {
    const o = on(p);
    if (o === undefined) return <span className="muted">—</span>;
    if (!o) return <Status tone="neutral">Off</Status>;
    if (p === "sftp" || p === "scp")
      return <Status tone="good">On · :{sshPort}</Status>;
    if (p === "webdav") return <Status tone="good">On · /dav/</Status>;
    return <Status tone="good">On</Status>;
  };
  const host = location.hostname;
  const slug = encodeURIComponent(share.slug);
  const address = (p: string) => {
    if (!share.protocols.includes(p)) return "—";
    switch (p) {
      case "web":
        return `${location.origin}/files/${slug}/`;
      case "sftp":
        return `sftp://${host}:${sshPort}/${slug}`;
      case "scp":
        return `scp://${host}:${sshPort}/${slug}`;
      case "webdav":
        return `${location.origin}/dav/${slug}/`;
    }
    return "—";
  };
  const anon = share.anonymous.protocols;
  const admin = user.role === "admin";
  return (
    <div className="fs-two-col">
      <Panel title="Protocols for This Share" flush>
        <ErrorBox error={error} />
        <TableWrap>
          <table aria-label="Protocols">
            <thead>
              <tr>
                <th>Protocol</th>
                <th>Instance Setting</th>
                <th>This Share</th>
                <th>Address</th>
              </tr>
            </thead>
            <tbody>
              {protocols.map((p) => {
                const allowed = share.protocols.includes(p.id);
                const off = on(p.id) === false;
                return (
                  <tr key={p.id}>
                    <td>
                      {p.id === "web" ? "Web (File Share Page)" : p.label}
                    </td>
                    <td>{instanceText(p.id)}</td>
                    <td>
                      <label className="check">
                        <input
                          type="checkbox"
                          role="switch"
                          aria-label={p.label}
                          checked={allowed}
                          disabled={
                            busy ||
                            !manager ||
                            share.state !== "active" ||
                            (off && !allowed)
                          }
                          onChange={(e) =>
                            void save({
                              protocols: e.target.checked
                                ? [...share.protocols, p.id]
                                : share.protocols.filter((x) => x !== p.id),
                            })
                          }
                        />
                        <span>{allowed ? "On" : "Off"}</span>
                      </label>
                    </td>
                    <td
                      className={
                        off && !allowed ? "muted" : allowed ? "mono" : undefined
                      }
                    >
                      {off && !allowed ? "Turn on in Protocols" : address(p.id)}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      </Panel>
      <Panel title="Anonymous Access">
        <div className="fs-form">
          <fieldset>
            <legend>Allow Anonymous Read</legend>
            {anonymousProtocols.map((p) => {
              const checked = anon.includes(p);
              const allowed = share.protocols.includes(p);
              return (
                <label key={p} className="fs-check">
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={
                      busy ||
                      !admin ||
                      share.state !== "active" ||
                      (!checked && !allowed)
                    }
                    onChange={(e) =>
                      void save({
                        anonymous: {
                          protocols: e.target.checked
                            ? [...anon, p]
                            : anon.filter((x) => x !== p),
                          upload: false,
                        },
                      })
                    }
                  />
                  <span>
                    {protocolLabel(p)}
                    {!allowed && (
                      <small>
                        Allow {protocolLabel(p)} on this share first
                      </small>
                    )}
                  </span>
                </label>
              );
            })}
          </fieldset>
          <HelpTip doc="fileshare" className="muted">
            Username <code>anonymous</code> with any password. Anonymous access
            only lists and downloads.
          </HelpTip>
          {!admin && (
            <p className="fs-callout">
              Only an instance administrator can change anonymous access.
            </p>
          )}
          <HelpTip doc="fileshare" className="fs-callout info">
            Grants can narrow protocols further. A grant that lists none uses
            the protocols allowed here.
          </HelpTip>
        </div>
      </Panel>
    </div>
  );
}
