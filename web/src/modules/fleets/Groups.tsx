import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, Save, Trash2, Users } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  purposes,
  splitList,
  VariablesField,
  type Grant,
  type Group,
  type Member,
} from "./shared";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Draft = Omit<
  Group,
  "id" | "members" | "access" | "updatedAt" | "updatedBy" | "role"
> & {
  id?: string;
};
const blank = (): Draft => ({
  name: "",
  kind: "environment",
  purpose: "stage",
  description: "",
  environmentIds: [],
  matchTags: [],
  matchMode: "any",
  variables: {},
  version: 0,
});

export default function Groups({
  groups,
  environments,
  admin,
  onChanged,
}: {
  groups: Group[];
  environments: Environment[];
  admin: boolean;
  onChanged: () => void;
}) {
  const [draft, setDraft] = useState<Draft | null>(null),
    [selected, setSelected] = useState(""),
    [access, setAccess] = useState<Group | null>(null),
    [devices, setDevices] = useState<Environment | null>(null);
  const group = groups.find((g) => g.id === selected) ?? groups[0];
  return (
    <div className="tab-panel">
      <section className="rpanel" aria-labelledby="fleet-groups-title">
        <header>
          <h2 id="fleet-groups-title">Groups</h2>
          {admin && (
            <button className="primary" onClick={() => setDraft(blank())}>
              <Plus size={16} aria-hidden />
              New Group
            </button>
          )}
        </header>
        {groups.length === 0 ? (
          <div className="quiet-state">
            <strong>No groups yet</strong>
            <HelpTip doc="fleets" section="Groups">
              Group environments, or gather agent-managed Servers into an Edge
              group. Fleet deployments, Edge jobs, policies and access then
              target the group instead of each environment.
            </HelpTip>
          </div>
        ) : (
          <div className="table-scroll" tabIndex={0} aria-label="Groups">
            <table>
              <thead>
                <tr>
                  <th scope="col">Group</th>
                  <th scope="col">Segments</th>
                  <th scope="col">Members</th>
                  <th scope="col">Chosen By</th>
                  <th scope="col">Your Access</th>
                </tr>
              </thead>
              <tbody>
                {groups.map((g) => (
                  <tr key={g.id} aria-selected={g.id === group?.id}>
                    <th scope="row">
                      <button
                        className="row-link"
                        onClick={() => setSelected(g.id)}
                      >
                        {g.name}
                      </button>
                      {g.kind === "edge" && (
                        <span className="kind-tag">Edge</span>
                      )}
                      {g.description && (
                        <span className="row-detail">{g.description}</span>
                      )}
                    </th>
                    <td>{purposes[g.purpose]}</td>
                    <td>{g.members.length}</td>
                    <td>
                      {[
                        g.environmentIds.length &&
                          `${g.environmentIds.length} chosen`,
                        g.matchTags.length &&
                          `tags ${g.matchMode === "all" ? "all of" : "any of"} ${g.matchTags.join(", ")}`,
                      ]
                        .filter(Boolean)
                        .join(" · ") || "—"}
                    </td>
                    <td className="capitalize">{g.role}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {group && (
        <section className="rpanel" aria-labelledby="fleet-group-detail">
          <header>
            <h2 id="fleet-group-detail">{group.name}</h2>
            {admin && (
              <div className="rpanel-aside">
                <button onClick={() => setAccess(group)}>
                  <Users size={16} aria-hidden />
                  Access
                </button>
                <button
                  onClick={() =>
                    setDraft({
                      id: group.id,
                      name: group.name,
                      kind: group.kind,
                      purpose: group.purpose,
                      description: group.description,
                      environmentIds: group.environmentIds,
                      matchTags: group.matchTags,
                      matchMode: group.matchMode,
                      variables: group.variables,
                      version: group.version,
                    })
                  }
                >
                  Edit
                </button>
              </div>
            )}
          </header>
          <div className="rpanel-body">
            <dl className="facts">
              <div>
                <dt>Kind</dt>
                <dd>
                  {group.kind === "edge"
                    ? "Edge group (agent Servers only)"
                    : "Environment group"}
                </dd>
              </div>
              <div>
                <dt>Segments</dt>
                <dd>{purposes[group.purpose]}</dd>
              </div>
              <div>
                <dt>Variables</dt>
                <dd>
                  {group.role === "admin"
                    ? Object.keys(group.variables).join(", ") || "None"
                    : "Administrators only"}
                </dd>
              </div>
              <div>
                <dt>People with access</dt>
                <dd>
                  {group.role === "admin"
                    ? group.access
                        .map((a) => `${a.username} (${a.role})`)
                        .join(", ") || "Administrators only"
                    : "—"}
                </dd>
              </div>
              <div>
                <dt>Updated</dt>
                <dd>
                  {formatDateTime(group.updatedAt)} by {group.updatedBy || "—"}
                </dd>
              </div>
            </dl>
          </div>
          <MemberTable
            members={group.members}
            onVariables={
              admin
                ? (id) =>
                    setDevices(environments.find((e) => e.id === id) ?? null)
                : undefined
            }
          />
        </section>
      )}
      {draft && (
        <GroupEditor
          draft={draft}
          environments={environments}
          onClose={() => setDraft(null)}
          onSaved={(id) => {
            setDraft(null);
            setSelected(id);
            onChanged();
          }}
        />
      )}
      {access && (
        <AccessEditor
          group={access}
          onClose={() => setAccess(null)}
          onSaved={() => {
            setAccess(null);
            onChanged();
          }}
        />
      )}
      {devices && (
        <DeviceVariables
          environment={devices}
          onClose={() => setDevices(null)}
        />
      )}
    </div>
  );
}

function MemberTable({
  members,
  onVariables,
}: {
  members: Member[];
  onVariables?: (id: string) => void;
}) {
  if (members.length === 0)
    return (
      <p className="panel-note">
        No environments match yet.{" "}
        <HelpTip as="span" doc="fleets">
          Choose environments or tags; Edge groups only hold agent-managed
          Servers.
        </HelpTip>
      </p>
    );
  return (
    <div className="table-scroll" tabIndex={0} aria-label="Members">
      <table>
        <thead>
          <tr>
            <th scope="col">Environment</th>
            <th scope="col">Type</th>
            <th scope="col">Member Because</th>
            {onVariables && <th scope="col">Device Variables</th>}
          </tr>
        </thead>
        <tbody>
          {members.map((m) => (
            <tr key={m.id}>
              <th scope="row">{m.name}</th>
              <td>
                {m.kind === "kubernetes"
                  ? "Kubernetes"
                  : m.edge
                    ? "Agent Server"
                    : "Docker"}
              </td>
              <td>{m.explicit ? "Chosen" : "Tag match"}</td>
              {onVariables && (
                <td>
                  <button
                    className="text-button"
                    onClick={() => onVariables(m.id)}
                  >
                    Edit
                  </button>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function GroupEditor({
  draft: initial,
  environments,
  onClose,
  onSaved,
}: {
  draft: Draft;
  environments: Environment[];
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [draft, setDraft] = useState(initial),
    [tags, setTags] = useState(initial.matchTags.join(", ")),
    [preview, setPreview] = useState<Member[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState(false);
  const body = () => ({ ...draft, matchTags: splitList(tags) });
  useEffect(() => {
    const t = setTimeout(() => {
      api<Member[]>("/fleets/preview", "POST", { ...body(), id: undefined })
        .then(setPreview)
        .catch(() => setPreview(null));
    }, 300);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draft, tags]);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const { id, ...rest } = body();
      const saved = await api<Group>(
        id ? "/fleets/groups/" + id : "/fleets/groups",
        id ? "PUT" : "POST",
        { ...rest, matchTags: splitList(tags) },
      );
      onSaved(saved.id);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    try {
      await api("/fleets/groups/" + draft.id, "DELETE");
      onSaved("");
    } catch (err) {
      setError(message(err));
      setConfirm(false);
    }
  }
  const choosable =
    draft.kind === "edge"
      ? environments.filter((e) => e.endpoint.startsWith("agent://"))
      : environments;
  return (
    <Modal title={draft.id ? "Edit Group" : "New Group"} onClose={onClose} wide>
      <form onSubmit={save} className="fleet-form">
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={draft.name}
              required
              maxLength={80}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </Field>
          <Field label="Segments by">
            <select
              value={draft.purpose}
              onChange={(e) =>
                setDraft({
                  ...draft,
                  purpose: e.target.value as Group["purpose"],
                })
              }
            >
              {Object.entries(purposes).map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <fieldset className="terminal-choice">
          <legend>Kind</legend>
          <label>
            <input
              type="radio"
              checked={draft.kind === "environment"}
              onChange={() => setDraft({ ...draft, kind: "environment" })}
            />
            Environment group
          </label>
          <label>
            <input
              type="radio"
              checked={draft.kind === "edge"}
              onChange={() =>
                setDraft({
                  ...draft,
                  kind: "edge",
                  environmentIds: draft.environmentIds.filter((id) =>
                    environments
                      .find((e) => e.id === id)
                      ?.endpoint.startsWith("agent://"),
                  ),
                })
              }
            />
            Edge group (agent-managed servers)
          </label>
        </fieldset>
        <Field label="Description">
          <input
            value={draft.description}
            maxLength={500}
            onChange={(e) =>
              setDraft({ ...draft, description: e.target.value })
            }
          />
        </Field>
        <div className="form-grid">
          <Field
            helpDoc="fleets"
            label="Match tags"
            hint="Environments with these tags join automatically. Tags stay a separate feature."
          >
            <input
              value={tags}
              placeholder="production, eu"
              onChange={(e) => setTags(e.target.value)}
            />
          </Field>
          <Field label="Match">
            <select
              value={draft.matchMode}
              onChange={(e) =>
                setDraft({
                  ...draft,
                  matchMode: e.target.value as "any" | "all",
                })
              }
            >
              <option value="any">Any of the tags</option>
              <option value="all">All of the tags</option>
            </select>
          </Field>
        </div>
        <fieldset className="fleet-checks">
          <legend>Also include</legend>
          {choosable.length === 0 && (
            <p className="muted">No agent-managed Servers are enrolled yet.</p>
          )}
          {choosable.map((e) => (
            <label key={e.id} className="check">
              <input
                type="checkbox"
                checked={draft.environmentIds.includes(e.id)}
                onChange={(ev) =>
                  setDraft({
                    ...draft,
                    environmentIds: ev.target.checked
                      ? [...draft.environmentIds, e.id]
                      : draft.environmentIds.filter((id) => id !== e.id),
                  })
                }
              />
              {e.name}
            </label>
          ))}
        </fieldset>
        <VariablesField
          label="Group variables"
          value={draft.variables}
          onChange={(variables) => setDraft({ ...draft, variables })}
          hint="Applied over the deployment's own values. Stored encrypted."
        />
        <p className="muted" aria-live="polite">
          {preview === null
            ? "Checking members…"
            : `${preview.length} environment${preview.length === 1 ? "" : "s"} now: ${
                preview.map((m) => m.name).join(", ") || "none"
              }`}
        </p>
        <div className="form-actions">
          {draft.id &&
            (confirm ? (
              <button
                type="button"
                className="danger"
                onClick={() => void remove()}
              >
                Delete {draft.name}
              </button>
            ) : (
              <button type="button" onClick={() => setConfirm(true)}>
                <Trash2 size={16} aria-hidden />
                Delete
              </button>
            ))}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            <Save size={16} aria-hidden />
            {busy ? "Saving…" : "Save Group"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function AccessEditor({
  group,
  onClose,
  onSaved,
}: {
  group: Group;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [users, setUsers] = useState<
      { id: string; username: string; role: string }[]
    >([]),
    [grants, setGrants] = useState<Grant[]>(group.access),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ id: string; username: string; role: string }[]>("/users")
      .then(setUsers)
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api("/fleets/groups/" + group.id + "/access", "PUT", {
        grants: grants.map(({ userId, role }) => ({ userId, role })),
      });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={"Access to " + group.name} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <p className="muted">Access covers every environment in the group.</p>
        <HelpTip doc="fleets" className="muted">
          Operators deploy fleet deployments, run Edge jobs and deploy catalog
          applications there; viewers see them. Platform viewers never operate,
          whatever is chosen here. Administrators always have full access.
        </HelpTip>
        <div className="table-scroll">
          <table>
            <thead>
              <tr>
                <th scope="col">Person</th>
                <th scope="col">Access</th>
              </tr>
            </thead>
            <tbody>
              {users
                .filter((u) => u.role !== "admin")
                .map((u) => {
                  const grant = grants.find((g) => g.userId === u.id);
                  return (
                    <tr key={u.id}>
                      <th scope="row">
                        {u.username}
                        <span className="row-detail">
                          Platform role: {u.role}
                        </span>
                      </th>
                      <td>
                        <select
                          aria-label={"Access for " + u.username}
                          value={grant?.role ?? ""}
                          onChange={(e) => {
                            const rest = grants.filter(
                              (g) => g.userId !== u.id,
                            );
                            setGrants(
                              e.target.value
                                ? [
                                    ...rest,
                                    {
                                      userId: u.id,
                                      role: e.target.value as Grant["role"],
                                    },
                                  ]
                                : rest,
                            );
                          }}
                        >
                          <option value="">None</option>
                          <option value="viewer">Viewer</option>
                          <option value="operator">Operator</option>
                        </select>
                      </td>
                    </tr>
                  );
                })}
            </tbody>
          </table>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Save Access</button>
        </div>
      </form>
    </Modal>
  );
}

function DeviceVariables({
  environment,
  onClose,
}: {
  environment: Environment;
  onClose: () => void;
}) {
  const [vars, setVars] = useState<Record<string, string> | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ variables: Record<string, string> }>(
      "/fleets/devices/" + environment.id + "/variables",
    )
      .then((r) => setVars(r.variables))
      .catch((e) => setError(message(e)));
  }, [environment.id]);
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api("/fleets/devices/" + environment.id + "/variables", "PUT", {
        variables: vars ?? {},
      });
      onClose();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={"Variables for " + environment.name} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        {vars === null ? (
          <LoadingPlaceholder label="Loading…" />
        ) : (
          <VariablesField
            label="Device variables"
            value={vars}
            onChange={setVars}
            hint="Applied last: they win over the deployment's and its groups'."
          />
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">Save Variables</button>
        </div>
      </form>
    </Modal>
  );
}
