import { Suspense, lazy, useEffect, useState, type FormEvent } from "react";
import { Plus, Save, Sparkles, Trash2, UserPlus } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { WorkspaceTitle } from "./WorkspaceHome";
import Groups from "./Groups";
import { ErrorHandler } from "./ErrorHandler";
import WorkspaceKey from "../connections/WorkspaceKey";
import {
  canManage,
  colors,
  when,
  type Invitation,
  type Member,
  type Workspace,
  memberRoles,
  roleLabel,
} from "./shared";
import { HelpTip } from "../../components/HelpTip";
import { LoadingPlaceholder } from "../../components/Skeleton";

const WorkspaceAI = lazy(() => import("../aisessions/WorkspaceAI"));

// Settings holds a workspace's settings, members and invitations, and
// lets administrators create and delete workspaces.
export default function Settings({
  workspace,
  userId,
  onChanged,
  onCreated,
  onLeft,
}: {
  workspace: Workspace;
  userId: string;
  onChanged: () => void;
  onCreated: (id: string) => void;
  onLeft: () => void;
}) {
  const manage = canManage(workspace),
    owner = workspace.role === "owner";
  const [form, setForm] = useState(workspace),
    [members, setMembers] = useState<Member[]>([]),
    [invitations, setInvitations] = useState<Invitation[]>([]),
    [invite, setInvite] = useState({ username: "", role: "viewer" }),
    [created, setCreated] = useState(""),
    [removing, setRemoving] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const [ai, setAi] = useState(false);
  const base = `/workspaces/${workspace.id}`;
  async function load() {
    try {
      const m = await api<{ members: Member[]; invitations: Invitation[] }>(
        `${base}/members`,
      );
      setMembers(m.members);
      setInvitations(m.invitations);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setForm(workspace);
    setNotice("");
    void load();
  }, [workspace.id, workspace.version]);
  async function act(work: () => Promise<unknown>, done: string) {
    try {
      await work();
      setNotice(done);
      setError("");
      await load();
      onChanged();
    } catch (e) {
      setNotice("");
      setError(message(e));
    }
  }
  function save(e: FormEvent) {
    e.preventDefault();
    void act(
      () =>
        api(base, "PUT", {
          name: form.name,
          description: form.description,
          color: form.color,
          trashDays: form.trashDays,
          version: workspace.version,
        }),
      "Workspace saved.",
    );
  }
  if (ai)
    return (
      <Suspense fallback={<LoadingPlaceholder label="Loading settings…" />}>
        <WorkspaceAI workspace={workspace} onBack={() => setAi(false)} />
      </Suspense>
    );
  return (
    <>
      <WorkspaceTitle
        workspace={workspace}
        title="Workspace Settings"
        description="Settings, members and invitations of this workspace."
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <div className="workspace-settings">
        <form className="panel" onSubmit={save} aria-label="Workspace details">
          <div className="form-grid">
            <Field label="Workspace Name">
              <input
                value={form.name}
                disabled={!manage}
                maxLength={80}
                required
                onChange={(e) => setForm({ ...form, name: e.target.value })}
              />
            </Field>
            <Field label="Colour">
              <select
                value={form.color}
                disabled={!manage}
                onChange={(e) => setForm({ ...form, color: e.target.value })}
              >
                {colors.map((c) => (
                  <option key={c} value={c}>
                    {c ? c[0].toUpperCase() + c.slice(1) : "None"}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Description">
              <input
                value={form.description}
                disabled={!manage}
                maxLength={500}
                onChange={(e) =>
                  setForm({ ...form, description: e.target.value })
                }
              />
            </Field>
            <Field
              label="Keep Deleted Items (Days)"
              keepHint
              hint="Items in the trash are removed for good afterwards."
            >
              <input
                type="number"
                min={1}
                max={365}
                value={form.trashDays}
                disabled={!manage}
                onChange={(e) =>
                  setForm({ ...form, trashDays: Number(e.target.value) })
                }
              />
            </Field>
          </div>
          {manage && (
            <div className="form-actions">
              <button className="primary">
                <Save size={16} />
                Save Workspace
              </button>
            </div>
          )}
        </form>
        {["developer", "admin", "owner"].includes(workspace.role) && (
          <section className="panel" aria-label="AI in This Workspace">
            <h3>AI in This Workspace</h3>
            <p className="muted">
              Whether AI Sessions are shown, and the models, tools and skills
              they use.
            </p>
            <button type="button" onClick={() => setAi(true)}>
              <Sparkles size={16} aria-hidden="true" /> Open AI Settings
            </button>
          </section>
        )}
        <section className="panel" aria-label="Members">
          <h3>Members</h3>
          <HelpTip doc="workspaces" className="muted small">
            Members read the workspace&apos;s items; workspace admins also
            manage members, settings and folders. Only administrators create,
            edit, run, move or restore items.
          </HelpTip>
          {members.length === 0 ? (
            <p className="muted">No members yet.</p>
          ) : (
            <TableWrap>
              <table aria-label="Workspace members">
                <thead>
                  <tr>
                    <th>User</th>
                    <th>Role</th>
                    <th>Added</th>
                    <th aria-label="Actions" />
                  </tr>
                </thead>
                <tbody>
                  {members.map((m) => (
                    <tr key={m.userId}>
                      <td>{m.username}</td>
                      <td>
                        {manage ? (
                          <select
                            aria-label={"Role of " + m.username}
                            value={m.role}
                            onChange={(e) =>
                              void act(
                                () =>
                                  api(`${base}/members/${m.userId}`, "PUT", {
                                    role: e.target.value,
                                  }),
                                `${m.username} is now ${roleLabel(e.target.value).toLowerCase()}.`,
                              )
                            }
                          >
                            {memberRoles.map((r) => (
                              <option key={r.role} value={r.role}>
                                {r.label}
                              </option>
                            ))}
                          </select>
                        ) : (
                          roleLabel(m.role)
                        )}
                      </td>
                      <td>
                        {when(m.addedAt)}
                        <small className="muted">by {m.addedBy}</small>
                      </td>
                      <td>
                        {(manage || m.userId === userId) && (
                          <button
                            onClick={() =>
                              m.userId === userId
                                ? void api(
                                    `${base}/members/${m.userId}`,
                                    "DELETE",
                                  )
                                    .then(onLeft)
                                    .catch((e) => setError(message(e)))
                                : void act(
                                    () =>
                                      api(
                                        `${base}/members/${m.userId}`,
                                        "DELETE",
                                      ),
                                    `Removed ${m.username}.`,
                                  )
                            }
                          >
                            {m.userId === userId ? "Leave" : "Remove"}
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {manage && (
            <form
              className="invite-form"
              aria-label="Invite"
              onSubmit={(e) => {
                e.preventDefault();
                void act(
                  () => api(`${base}/invitations`, "POST", invite),
                  `Invited ${invite.username}.`,
                ).then(() => setInvite({ ...invite, username: "" }));
              }}
            >
              <Field label="Invite by User Name">
                <input
                  value={invite.username}
                  required
                  onChange={(e) =>
                    setInvite({ ...invite, username: e.target.value })
                  }
                />
              </Field>
              <Field label="Invited Role">
                <select
                  value={invite.role}
                  onChange={(e) =>
                    setInvite({ ...invite, role: e.target.value })
                  }
                >
                  {memberRoles.map((r) => (
                    <option key={r.role} value={r.role} title={r.hint}>
                      {r.label}
                    </option>
                  ))}
                </select>
              </Field>
              <button className="primary">
                <UserPlus size={16} />
                Invite
              </button>
            </form>
          )}
          {manage && (
            <p className="muted small">
              Use an existing account's exact user name.{" "}
              <HelpTip as="span" doc="workspaces">
                They accept the invitation under Automation.
              </HelpTip>
            </p>
          )}
          {manage && invitations.length > 0 && (
            <>
              <h4>Pending Invitations</h4>
              <ul
                className="plain-list pending"
                aria-label="Pending invitations"
              >
                {invitations.map((i) => (
                  <li key={i.id}>
                    <span>
                      {i.username} as {roleLabel(i.role).toLowerCase()} ·
                      expires {when(i.expiresAt)}
                    </span>
                    <button
                      onClick={() =>
                        void act(
                          () => api(`${base}/invitations/${i.id}`, "DELETE"),
                          `Revoked the invitation for ${i.username}.`,
                        )
                      }
                    >
                      Revoke
                    </button>
                  </li>
                ))}
              </ul>
            </>
          )}
        </section>
        <Groups workspaceId={workspace.id} manage={manage} members={members} />
        {manage && <ErrorHandler workspaceId={workspace.id} owner={owner} />}
        <WorkspaceKey workspace={workspace} />
        {owner && (
          <section className="panel" aria-label="Workspaces">
            <h3>Workspaces</h3>
            <form
              className="invite-form"
              onSubmit={(e) => {
                e.preventDefault();
                void api<Workspace>("/workspaces", "POST", { name: created })
                  .then((w) => {
                    setCreated("");
                    onCreated(w.id);
                  })
                  .catch((e) => setError(message(e)));
              }}
            >
              <Field label="New Workspace Name">
                <input
                  value={created}
                  required
                  maxLength={80}
                  onChange={(e) => setCreated(e.target.value)}
                />
              </Field>
              <button>
                <Plus size={16} />
                Create Workspace
              </button>
            </form>
            {!workspace.default && (
              <button
                className="danger"
                disabled={workspace.items > 0}
                title={
                  workspace.items > 0
                    ? "Move or delete its items first"
                    : undefined
                }
                onClick={() => setRemoving(true)}
              >
                <Trash2 size={16} />
                Delete {workspace.name}
              </button>
            )}
          </section>
        )}
      </div>
      {removing && (
        <Modal
          title={`Delete ${workspace.name}?`}
          onClose={() => setRemoving(false)}
        >
          <p>
            Its folders, members, invitations and trash are deleted with it.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(false)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(base, "DELETE", { version: workspace.version })
                  .then(onLeft)
                  .catch((e) => {
                    setRemoving(false);
                    setError(message(e));
                  })
              }
            >
              Delete Workspace
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
