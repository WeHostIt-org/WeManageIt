import { ItemStar } from "../../components/QuickAccessStar";
import { sshItem } from "../../lib/quickaccess";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import ActionGroup from "../../components/ActionGroup";
import { api, message } from "../../lib/api";
import { targetTitle } from "../../lib/target";
import { Badge, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import type { Workspace } from "../workspaces/shared";
import {
  listSSHServers,
  removeSSHServer,
  saveSSHServer,
  sshCredentials,
  type Credential,
  type SSHServer,
} from "./api";
import { ConfirmDialog } from "./dialogs";
import "./files.css";
import { poll } from "../../lib/poll";
import { HelpTip } from "../../components/HelpTip";

/** An agent-managed server an SSH Server can be linked to. */
export type LinkTarget = { id: string; name: string };

const address = (s: SSHServer) =>
  s.host.includes(":")
    ? `[${s.host}]:${s.port}`
    : s.port === 22
      ? s.host
      : `${s.host}:${s.port}`;

/** SSHServers lists the servers reached over SFTP with an SSH Credential,
 * with adding, editing and removing them; each opens its Files page. */
export default function SSHServers({
  servers: agents,
  onOpen,
}: {
  servers: LinkTarget[];
  onOpen: (id: string) => void;
}) {
  const [list, setList] = useState<SSHServer[] | null>(null),
    [error, setError] = useState(""),
    [edit, setEdit] = useState<SSHServer | "new" | null>(null),
    [remove, setRemove] = useState<SSHServer | null>(null),
    [busy, setBusy] = useState(false),
    [removeError, setRemoveError] = useState("");
  async function load() {
    try {
      setList(await listSSHServers());
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  const latest = useRef(load);
  latest.current = load;
  useEffect(() => {
    void latest.current();
    return poll(() => void latest.current(), 15000);
  }, []);
  async function confirmRemove() {
    if (!remove) return;
    setBusy(true);
    setRemoveError("");
    try {
      await removeSSHServer(remove.id);
      setRemove(null);
      await load();
    } catch (e) {
      setRemoveError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const linkName = (id: string) =>
    agents.find((a) => a.id === id)?.name ?? "Unknown Server";
  return (
    <section className="fleet-keys" aria-label="SSH Servers">
      <div className="fleet-keys-head">
        <h2>SSH Servers</h2>
        <button className="primary" onClick={() => setEdit("new")}>
          <Plus size={16} aria-hidden="true" />
          Add SSH Server
        </button>
      </div>
      <HelpTip doc="files" className="muted">
        Servers reached over SFTP with an SSH Credential, without an agent. Each
        opens a Files page.
      </HelpTip>
      <ErrorBox error={error} />
      {list === null ? (
        !error && <LoadingPlaceholder label="Loading SSH Servers…" rows={2} />
      ) : list.length === 0 ? (
        <p>No SSH Servers yet.</p>
      ) : (
        <TableWrap>
          <table aria-label="SSH Servers">
            <thead>
              <tr>
                <th>NAME</th>
                <th>ADDRESS</th>
                <th>CREDENTIAL</th>
                <th>START FOLDER</th>
                <th>LINKED SERVER</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {list.map((s) => (
                <tr key={s.id}>
                  <td>
                    <button
                      type="button"
                      className="row-link"
                      onClick={() => onOpen(s.id)}
                    >
                      {s.name}
                    </button>
                    <ItemStar item={sshItem(s.id)} name={s.name} />
                  </td>
                  <td className="mono">{address(s)}</td>
                  <td>
                    {s.credentialName || (
                      <Badge tone="bad">Credential Deleted</Badge>
                    )}
                  </td>
                  <td className="mono">{s.startPath}</td>
                  <td>{s.environment ? linkName(s.environment) : "—"}</td>
                  <td className="file-actions">
                    <ActionGroup
                      target={s.name}
                      main={[
                        {
                          label: "Edit",
                          name: "Edit SSH Server " + s.name,
                          icon: Pencil,
                          onSelect: () => setEdit(s),
                        },
                      ]}
                      more={[
                        {
                          label: "Remove SSH Server",
                          icon: Trash2,
                          danger: true,
                          onSelect: () => {
                            setRemoveError("");
                            setRemove(s);
                          },
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {edit && (
        <SSHServerDialog
          server={edit === "new" ? null : edit}
          agents={agents}
          onSaved={() => void load()}
          onClose={() => setEdit(null)}
        />
      )}
      {remove && (
        <ConfirmDialog
          title={targetTitle("Remove", {
            kind: "SSH Server",
            names: [remove.name],
          })}
          action="Remove SSH Server"
          danger
          busy={busy}
          error={removeError}
          onConfirm={() => void confirmRemove()}
          onClose={() => setRemove(null)}
        >
          <p>
            This only removes {remove.name} from WeManageIt. Nothing on the
            server changes, and its SSH Credential is kept.
          </p>
        </ConfirmDialog>
      )}
    </section>
  );
}

/** SSHServerDialog adds or edits an SSH Server. */
export function SSHServerDialog({
  server,
  agents,
  onSaved,
  onClose,
}: {
  server: SSHServer | null;
  agents: LinkTarget[];
  onSaved: (s: SSHServer) => void;
  onClose: () => void;
}) {
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]),
    [workspace, setWorkspace] = useState(server?.workspace ?? ""),
    [credentials, setCredentials] = useState<Credential[] | null>(null),
    [credential, setCredential] = useState(server?.credential ?? ""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    api<Workspace[]>("/workspaces")
      .then((list) => {
        setWorkspaces(list);
        setWorkspace(
          (w) => w || list.find((x) => x.default)?.id || list[0]?.id || "",
        );
      })
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(() => {
    if (!workspace) return;
    let live = true;
    setCredentials(null);
    sshCredentials(workspace)
      .then((list) => {
        if (!live) return;
        setCredentials(list);
        setCredential((c) =>
          list.some((x) => x.id === c) ? c : (list[0]?.id ?? ""),
        );
      })
      .catch((e) => live && (setCredentials([]), setError(message(e))));
    return () => {
      live = false;
    };
  }, [workspace]);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      const saved = await saveSSHServer(
        {
          name: String(f.get("name") || "").trim(),
          host: String(f.get("host") || "").trim(),
          port: Number(f.get("port") || 22),
          workspace,
          credential,
          startPath: String(f.get("startPath") || "").trim() || "/",
          environment: String(f.get("environment") || ""),
        },
        server?.id,
      );
      onSaved(saved);
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={server ? "Edit SSH Server" : "Add SSH Server"}
      onClose={() => !busy && onClose()}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            name="name"
            required
            maxLength={100}
            defaultValue={server?.name}
            placeholder="web-01"
          />
        </Field>
        <Field
          helpDoc="files"
          label="Host"
          hint="A host name or address, without a port."
        >
          <input
            name="host"
            required
            maxLength={253}
            defaultValue={server?.host}
            placeholder="web-01.example.org"
            spellCheck={false}
            autoComplete="off"
          />
        </Field>
        <Field label="Port">
          <input
            name="port"
            type="number"
            min={1}
            max={65535}
            required
            defaultValue={server?.port ?? 22}
          />
        </Field>
        <Field
          label="Workspace"
          hint="The workspace whose SSH Credential logs in."
        >
          <select
            value={workspace}
            onChange={(e) => setWorkspace(e.target.value)}
            required
          >
            {!workspace && <option value="">Choose a workspace</option>}
            {workspaces.map((w) => (
              <option key={w.id} value={w.id}>
                {w.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="SSH Credential"
          keepHint={credentials?.length === 0}
          hint={
            credentials && credentials.length === 0
              ? "No SSH Credentials in this workspace yet. Add one under Connections → Credentials."
              : "Logs in as its user, with its key or password. Its pinned host keys and allowed hosts apply."
          }
        >
          <select
            value={credential}
            onChange={(e) => setCredential(e.target.value)}
            required
            disabled={!credentials?.length}
          >
            {credentials === null ? (
              <option value="">Loading…</option>
            ) : credentials.length === 0 ? (
              <option value="">No SSH Credentials</option>
            ) : (
              credentials.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))
            )}
          </select>
        </Field>
        <Field label="Start Folder" hint="The folder the Files page opens.">
          <input
            name="startPath"
            defaultValue={server?.startPath ?? "/"}
            className="mono"
            spellCheck={false}
            autoComplete="off"
          />
        </Field>
        <Field
          helpDoc="files"
          label="Linked Server"
          hint="Optional: an agent-managed Server whose Files tab also offers this SFTP route."
        >
          <select name="environment" defaultValue={server?.environment ?? ""}>
            <option value="">None</option>
            {agents.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !credential}>
            {busy ? "Saving…" : server ? "Save SSH Server" : "Add SSH Server"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
