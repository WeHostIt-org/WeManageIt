import { useEffect, useMemo, useState, type FormEvent } from "react";
import { FolderTree, Link2, RefreshCw, Unlink } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status, type Tone } from "../../components/workspace";
import { base, password, type Ctx, type Message } from "./shared";

type Link = {
  id: string;
  master: string;
  linked: string;
  rights: "full" | "read";
  sendAs: boolean;
  status: "pending" | "linked" | "failed" | "unlinking";
  createdBy: string;
  createdAt: string;
  reconciledAt: string | null;
  folders: number;
  error: string;
};

type Folder = { name: string; rights: string[]; subscribed: boolean };

const tones: Record<Link["status"], Tone> = {
  linked: "good",
  pending: "unknown",
  unlinking: "unknown",
  failed: "bad",
};
const words: Record<Link["status"], string> = {
  linked: "Linked",
  pending: "Applying",
  unlinking: "Unlinking",
  failed: "Failed",
};

// Links shows mailboxes linked to master mailboxes: each linked mailbox's
// folders appear in the master's IMAP clients and SOGo under
// Shared/<linked>/, and the master may send as it.
export function Links({ ctx }: { ctx: Ctx }) {
  const [links, setLinks] = useState<Link[] | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [adding, setAdding] = useState<string | null>(null),
    [folders, setFolders] = useState<Link | null>(null);
  const s = ctx.server;
  async function load() {
    try {
      setLinks(await api<Link[]>(`${base(s)}/links`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setLinks(null);
    void load();
  }, [s.id]);
  // Follow links that are being applied.
  useEffect(() => {
    if (!links?.some((l) => l.status === "pending" || l.status === "unlinking"))
      return;
    const t = setTimeout(() => void load(), 2500);
    return () => clearTimeout(t);
  }, [links]);
  const q = ctx.query.trim().toLowerCase();
  const groups = useMemo(() => {
    const m = new Map<string, Link[]>();
    for (const l of links ?? []) {
      if (q && !l.master.includes(q) && !l.linked.includes(q)) continue;
      m.set(l.master, [...(m.get(l.master) ?? []), l]);
    }
    return [...m.entries()];
  }, [links, q]);
  async function unlink(l: Link) {
    if (
      !confirm(
        `Stop showing ${l.linked} in ${l.master}${l.sendAs ? " and sending as it" : ""}? Both mailboxes and their mail stay.`,
      )
    )
      return;
    try {
      await api(`${base(s)}/links/${l.id}`, "DELETE");
      setNotice(`Unlinking ${l.linked} from ${l.master}.`);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function reconcile() {
    try {
      await api(`${base(s)}/links/reconcile`, "POST");
      setNotice("Reconciling every link; see Executions for progress.");
      setTimeout(() => void load(), 2500);
    } catch (e) {
      setError(message(e));
    }
  }
  const noDovecot = !s.environmentId;
  return (
    <>
      <Panel
        title="Linked mailboxes"
        meta={
          s.reconciledAt ? (
            <Ago at={s.reconciledAt} prefix="Reconciled " />
          ) : links?.length ? (
            "Not reconciled yet"
          ) : undefined
        }
        action={
          <div className="toolbar mailcow-actions">
            <button
              disabled={noDovecot || !links?.length}
              onClick={() => void reconcile()}
            >
              <RefreshCw size={16} />
              Reconcile
            </button>
            <button
              className="primary"
              disabled={noDovecot}
              onClick={() => setAdding("")}
            >
              <Link2 size={16} />
              Link mailbox
            </button>
          </div>
        }
        flush
      >
        <p className="muted mailcow-pad">
          A linked mailbox stays a separate mailbox with its own address and
          password. Signing in as the master shows its folders under Shared in
          SOGo, Thunderbird and other IMAP clients, and with send-as the master
          can pick the address as From.{" "}
          {s.reconcileHours > 0
            ? `Links are re-applied every ${s.reconcileHours} hours, so folders created later are shared too.`
            : "Reconcile after creating folders to share them too."}
        </p>
        {noDovecot && (
          <p className="notice mailcow-pad" role="note">
            Choose the server that runs mailcow in this connection's settings:
            links are applied with doveadm in its Dovecot container, which
            mailcow's API cannot reach.
          </p>
        )}
        <ErrorBox error={error} />
        {notice && (
          <p className="notice mailcow-pad" role="status">
            {notice}
          </p>
        )}
        {links?.length === 0 && (
          <Empty title="No linked mailboxes">
            Link kyle@example.net to kyle@example.org, and signing in as
            kyle@example.org shows both.
          </Empty>
        )}
        {groups.length > 0 && (
          <div className="table-wrap">
            <table aria-label="Linked mailboxes">
              <thead>
                <tr>
                  <th>Master</th>
                  <th>Linked mailbox</th>
                  <th>Access</th>
                  <th>Status</th>
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {groups.flatMap(([master, list]) =>
                  list.map((l, i) => (
                    <tr key={l.id}>
                      {i === 0 ? (
                        <th
                          scope="rowgroup"
                          rowSpan={list.length}
                          className="mailcow-master"
                        >
                          <span className="mono">{master}</span>
                          <small>
                            {list.length} linked ·{" "}
                            <button
                              className="text-button"
                              onClick={() => setAdding(master)}
                            >
                              Add
                            </button>
                          </small>
                        </th>
                      ) : null}
                      <td className="mono">
                        {l.linked}
                        <small>
                          {l.folders
                            ? `${l.folders} folders shared`
                            : "Folders not shared yet"}
                        </small>
                      </td>
                      <td>
                        {l.rights === "full" ? "Read and change" : "Read only"}
                        <small>{l.sendAs ? "May send as" : "No send-as"}</small>
                      </td>
                      <td>
                        <Status tone={tones[l.status]}>
                          {words[l.status]}
                        </Status>
                        {l.error && (
                          <small className="mailcow-error">{l.error}</small>
                        )}
                        {!l.error && l.reconciledAt && (
                          <small>
                            <Ago at={l.reconciledAt} prefix="Applied " />
                          </small>
                        )}
                      </td>
                      <td className="mailcow-row-actions">
                        <button
                          className="icon-button"
                          aria-label={`Folders shared from ${l.linked}`}
                          onClick={() => setFolders(l)}
                          disabled={noDovecot}
                        >
                          <FolderTree size={16} />
                        </button>
                        <button
                          className="icon-button"
                          aria-label={`Unlink ${l.linked} from ${l.master}`}
                          onClick={() => void unlink(l)}
                          disabled={l.status === "unlinking"}
                        >
                          <Unlink size={16} />
                        </button>
                      </td>
                    </tr>
                  )),
                )}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="How mail clients show links">
        <dl className="facts">
          <div>
            <dt>SOGo</dt>
            <dd>
              Folders appear under the linked address; linked addresses are in
              the From list.
            </dd>
          </div>
          <div>
            <dt>Thunderbird</dt>
            <dd>
              Folders appear under Shared. Add each address with Manage
              Identities (same login), and turn on “Check this folder for new
              messages” on each shared Inbox.
            </dd>
          </div>
          <div>
            <dt>Phones and Outlook</dt>
            <dd>
              Most do not show shared folders; add the linked mailbox as its own
              account there.
            </dd>
          </div>
        </dl>
      </Panel>
      {adding !== null && (
        <LinkDialog
          ctx={ctx}
          master={adding}
          onClose={() => setAdding(null)}
          onLinked={(text) => {
            setAdding(null);
            setNotice(text);
            void load();
            ctx.refreshNames();
          }}
        />
      )}
      {folders && (
        <FoldersDialog
          ctx={ctx}
          link={folders}
          onClose={() => setFolders(null)}
        />
      )}
    </>
  );
}

function LinkDialog({
  ctx,
  master: initialMaster,
  onClose,
  onLinked,
}: {
  ctx: Ctx;
  master: string;
  onClose: () => void;
  onLinked: (text: string) => void;
}) {
  const [master, setMaster] = useState(initialMaster),
    [create, setCreate] = useState(false),
    [linked, setLinked] = useState(""),
    [local, setLocal] = useState(""),
    [domain, setDomain] = useState(""),
    [name, setName] = useState(""),
    [quota, setQuota] = useState("3072"),
    [rights, setRights] = useState<"full" | "read">("full"),
    [sendAs, setSendAs] = useState(true),
    [created, setCreated] = useState<{
      address: string;
      password: string;
    } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  // Suggest the master's local part at another domain.
  useEffect(() => {
    if (create && !local && master.includes("@"))
      setLocal(master.split("@")[0]);
  }, [create, master]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      let address = linked.trim().toLowerCase();
      let pw = "";
      if (create) {
        address = `${local.trim().toLowerCase()}@${domain}`;
        if (!ctx.mailboxes.includes(address)) {
          pw = password();
          await api<{ messages: Message[] }>(
            `${base(ctx.server)}/resources/mailbox`,
            "POST",
            {
              local_part: local.trim(),
              domain,
              name: name.trim(),
              quota: Number(quota) || 0,
              password: pw,
              password2: pw,
              active: 1,
            },
          );
        }
      }
      const res = await api<{ queued: boolean; link: { linked: string } }>(
        `${base(ctx.server)}/links`,
        "POST",
        {
          master,
          linked: address,
          rights,
          sendAs,
        },
      );
      const text = `${address} is being linked to ${master}${res.queued ? "" : " after the running execution"}.`;
      if (pw) {
        setCreated({ address, password: pw });
        setBusy(false);
        ctx.refreshNames();
        return;
      }
      onLinked(text);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  if (created)
    return (
      <Modal
        title={`Linked ${created.address}`}
        onClose={() =>
          onLinked(`${created.address} is being linked to ${master}.`)
        }
      >
        <p>
          The new mailbox's password, for adding it as its own account on
          phones. Copy it now (for example into Vaultwarden); it is not shown
          again.
        </p>
        <p className="mono mailcow-secret">{created.password}</p>
        <div className="form-actions">
          <button
            className="primary"
            onClick={() =>
              onLinked(`${created.address} is being linked to ${master}.`)
            }
          >
            Done
          </button>
        </div>
      </Modal>
    );
  const others = ctx.mailboxes.filter((m) => m !== master);
  return (
    <Modal title="Link a mailbox" onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field
          label="Master mailbox"
          hint="The mailbox people sign in as, such as their wehostit.org address."
        >
          <select
            value={master}
            onChange={(e) => setMaster(e.target.value)}
            required
          >
            <option value="">Choose a mailbox</option>
            {ctx.mailboxes.map((m) => (
              <option key={m}>{m}</option>
            ))}
          </select>
        </Field>
        <div className="segmented" role="group" aria-label="Linked mailbox">
          <button
            type="button"
            aria-pressed={!create}
            onClick={() => setCreate(false)}
          >
            Existing mailbox
          </button>
          <button
            type="button"
            aria-pressed={create}
            onClick={() => setCreate(true)}
          >
            Create a mailbox
          </button>
        </div>
        {!create ? (
          <Field
            label="Mailbox to link"
            hint="Its folders appear in the master's account. An alias cannot be linked: replace it with a mailbox first."
          >
            <select
              value={linked}
              onChange={(e) => setLinked(e.target.value)}
              required
            >
              <option value="">Choose a mailbox</option>
              {others.map((m) => (
                <option key={m}>{m}</option>
              ))}
            </select>
          </Field>
        ) : (
          <div className="mailcow-form">
            <Field label="Local part">
              <input
                className="mono"
                value={local}
                onChange={(e) => setLocal(e.target.value)}
                required
              />
            </Field>
            <Field label="Domain">
              <select
                value={domain}
                onChange={(e) => setDomain(e.target.value)}
                required
              >
                <option value="">Choose a domain</option>
                {ctx.domains.map((d) => (
                  <option key={d}>{d}</option>
                ))}
              </select>
            </Field>
            <Field label="Full name">
              <input value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <Field label="Quota (MiB)">
              <input
                type="number"
                min={0}
                value={quota}
                onChange={(e) => setQuota(e.target.value)}
              />
            </Field>
            <p className="muted">
              A random password is generated and shown once.
            </p>
          </div>
        )}
        <Field label="Master's access">
          <select
            value={rights}
            onChange={(e) => setRights(e.target.value as "full" | "read")}
          >
            <option value="full">
              Read and change: read, flag, move, file and delete mail
            </option>
            <option value="read">Read only</option>
          </select>
        </Field>
        <label className="check mailcow-check">
          <input
            type="checkbox"
            checked={sendAs}
            onChange={(e) => setSendAs(e.target.checked)}
          />
          The master may send as the linked address
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy || !master}>
            Link
          </button>
        </div>
      </form>
    </Modal>
  );
}

function FoldersDialog({
  ctx,
  link,
  onClose,
}: {
  ctx: Ctx;
  link: Link;
  onClose: () => void;
}) {
  const [list, setList] = useState<Folder[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Folder[]>(`${base(ctx.server)}/links/${link.id}/folders`)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [link.id]);
  return (
    <Modal title={`${link.linked} in ${link.master}`} onClose={onClose} wide>
      <p className="muted">
        What Dovecot grants {link.master} now, read live from the Dovecot
        container.
      </p>
      <ErrorBox error={error} />
      {!list && !error && <p className="muted">Reading Dovecot…</p>}
      {list && (
        <div className="table-wrap">
          <table aria-label="Shared folders">
            <thead>
              <tr>
                <th>Folder</th>
                <th>Rights</th>
                <th>Subscribed</th>
              </tr>
            </thead>
            <tbody>
              {list.map((f) => (
                <tr key={f.name}>
                  <td className="mono">{f.name}</td>
                  <td>
                    {f.rights.length ? (
                      <span className="mono">{f.rights.join(" ")}</span>
                    ) : (
                      <Status tone="bad">Not shared</Status>
                    )}
                  </td>
                  <td>
                    {f.subscribed ? (
                      <Status tone="good">Yes</Status>
                    ) : (
                      <Status tone="warn">No</Status>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {list && list.some((f) => !f.rights.length || !f.subscribed) && (
        <p className="notice" role="note">
          Some folders are not shared or subscribed yet; Reconcile applies the
          link again.
        </p>
      )}
    </Modal>
  );
}
