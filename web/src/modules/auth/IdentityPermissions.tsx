import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, Trash2, Users } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import { Panel, Status, Tabs } from "../../components/workspace";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import "../../components/section-filter.css";
import { SettingScope } from "../../components/SettingsSection";

// Groups, resource permissions, rights and role templates (see
// docs/PERMISSIONS.md). Everything here is enforced on the server.

type Ref = { id: string; username: string };
export type Group = {
  id: string;
  name: string;
  description: string;
  role: string;
  everyone: boolean;
  source: string;
  externalId: string;
  managers: Ref[];
  members: number;
  version: number;
  canManage: boolean;
};
type Member = {
  userId: string;
  username: string;
  status: string;
  source: string;
  via: string;
  addedBy: string;
  addedAt: string;
};
type Grant = {
  kind: string;
  target: string;
  level: string;
  specific: string[];
};
type Permission = Grant & {
  id: string;
  principal: string;
  principalName: string;
  targetName: string;
  note: string;
  expiresAt: string | null;
  createdBy: string;
};
type Right = {
  name: string;
  label: string;
  description: string;
  separated: boolean;
};
type Kind = { name: string; label: string; specific: string[] };
type Catalog = {
  kinds: Kind[];
  levels: string[];
  specifics: Record<string, string>;
  rights: Right[];
};
type Assignment = {
  principal: string;
  principalName: string;
  expiresAt: string | null;
  assignedBy: string;
};
type Template = {
  id: string;
  name: string;
  description: string;
  builtin: boolean;
  rights: string[];
  permissions: Grant[];
  assignments: Assignment[];
  version: number;
};
type Settings = {
  mode: "roles" | "resources";
  transparent: boolean;
  separateDuties: boolean;
  version: number;
};
type Person = { id: string; username: string };

const kindLabel = (catalog: Catalog | null, kind: string) =>
  catalog?.kinds.find((k) => k.name === kind)?.label ?? kind;

export function grantWords(
  g: Grant & { targetName?: string },
  catalog: Catalog | null,
) {
  const kinds = kindLabel(catalog, g.kind).toLowerCase();
  const target =
    g.target === "*"
      ? "all " + kinds
      : g.target.startsWith("re:")
        ? `${kinds} matching ${g.target.slice(3)}`
        : g.targetName || g.target;
  const extra = g.specific.length ? " + " + g.specific.join(", ") : "";
  return `${g.level} on ${target}${extra}`;
}

/** AccessControl is the Groups & permissions tab. */
export function AccessControl({ people }: { people: Person[] }) {
  const [tab, setTab] = useState("groups"),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    void api<Catalog>("/iam/catalog")
      .then(setCatalog)
      .catch((e) => setError(message(e)));
  }, []);
  return (
    <div className="identity-access-control">
      <ErrorBox error={error} />
      <Tabs
        label="Groups and permissions"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "groups", label: "Groups" },
          { id: "permissions", label: "Permissions" },
          { id: "roles", label: "Role Templates" },
          { id: "mode", label: "Mode" },
        ]}
      >
        {tab === "groups" && <Groups people={people} />}
        {tab === "permissions" && (
          <Permissions catalog={catalog} people={people} />
        )}
        {tab === "roles" && <Templates catalog={catalog} people={people} />}
        {tab === "mode" && <ModeSettings />}
      </Tabs>
    </div>
  );
}

function Groups({ people }: { people: Person[] }) {
  const [groups, setGroups] = useState<Group[]>([]),
    [open, setOpen] = useState<Group | null>(null),
    [editing, setEditing] = useState<Group | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setGroups(await api<Group[]>("/iam/groups"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  return (
    <Panel
      title="Groups"
      meta={
        <HelpTip as="span" doc="auth">
          Teams of people. A group&apos;s role raises its members; its
          permissions and role templates apply to them.
        </HelpTip>
      }
      action={
        <button
          onClick={() =>
            setEditing({
              id: "",
              name: "",
              description: "",
              role: "",
              everyone: false,
              source: "manual",
              externalId: "",
              managers: [],
              members: 0,
              version: 0,
              canManage: true,
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> New Group
        </button>
      }
    >
      <ErrorBox error={error} />
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>GROUP</th>
              <th>ROLE</th>
              <th>MEMBERS</th>
              <th>SOURCE</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => (
              <tr key={g.id}>
                <td>
                  <strong>{g.name}</strong>
                  {g.description && (
                    <>
                      <br />
                      <small className="muted">{g.description}</small>
                    </>
                  )}
                </td>
                <td>{g.role || "—"}</td>
                <td>{g.members}</td>
                <td>{g.everyone ? "Every account" : g.source}</td>
                <td className="button-row">
                  <button onClick={() => setOpen(g)}>
                    <Users size={14} aria-hidden="true" /> Members
                  </button>
                  {!g.everyone && (
                    <button onClick={() => setEditing(g)}>Edit</button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {open && (
        <GroupMembers
          group={open}
          people={people}
          onClose={() => {
            setOpen(null);
            void load();
          }}
        />
      )}
      {editing && (
        <GroupForm
          group={editing}
          people={people}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

function GroupForm({
  group,
  people,
  onClose,
  onSaved,
}: {
  group: Group;
  people: Person[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(group.name),
    [description, setDescription] = useState(group.description),
    [role, setRole] = useState(group.role),
    [managers, setManagers] = useState<string[]>(
      group.managers.map((m) => m.id),
    ),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const body = {
        name,
        description,
        role,
        managers,
        version: group.version,
      };
      await api(
        group.id ? `/iam/groups/${group.id}` : "/iam/groups",
        group.id ? "PUT" : "POST",
        body,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  async function remove() {
    if (
      !(await confirmAction({
        title: `Remove Group “${group.name}”?`,
        body: "Its members lose what it gives them.",
        confirmLabel: "Remove Group",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/iam/groups/${group.id}`, "DELETE");
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={group.id ? "Edit Group" : "New Group"} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={name}
            required
            maxLength={80}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Description">
          <input
            value={description}
            maxLength={500}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field
          helpDoc="auth"
          label="Instance role"
          hint="Members get at least this role while they belong. Administrator needs a super administrator."
        >
          <select value={role} onChange={(e) => setRole(e.target.value)}>
            <option value="">None (permissions only)</option>
            <option value="viewer">viewer</option>
            <option value="operator">operator</option>
            <option value="admin">admin</option>
          </select>
        </Field>
        <fieldset>
          <legend>
            Managers (may add and remove members without being administrators)
          </legend>
          {people.map((p) => (
            <label className="check" key={p.id}>
              <input
                type="checkbox"
                checked={managers.includes(p.id)}
                onChange={(e) =>
                  setManagers(
                    e.target.checked
                      ? [...managers, p.id]
                      : managers.filter((x) => x !== p.id),
                  )
                }
              />
              {p.username}
            </label>
          ))}
        </fieldset>
        <div className="button-row">
          <button className="primary" type="submit">
            Save Group
          </button>
          {group.id && (
            <Button
              busyLabel="Removing…"
              type="button"
              className="danger"
              onClick={() => remove()}
            >
              Remove Group
            </Button>
          )}
        </div>
      </form>
    </Modal>
  );
}

function GroupMembers({
  group,
  people,
  onClose,
}: {
  group: Group;
  people: Person[];
  onClose: () => void;
}) {
  const [members, setMembers] = useState<Member[]>([]),
    [add, setAdd] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setMembers(await api<Member[]>(`/iam/groups/${group.id}/members`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [group.id]);
  async function change(user: string, method: "PUT" | "DELETE") {
    try {
      await api(`/iam/groups/${group.id}/members/${user}`, method);
      setAdd("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const outside = people.filter((p) => !members.some((m) => m.userId === p.id));
  return (
    <Modal title={`Members of ${group.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {group.canManage && (
        <form
          className="inline-form"
          onSubmit={(e) => {
            e.preventDefault();
            if (add) void change(add, "PUT");
          }}
        >
          <Field label="Add a person">
            <select value={add} onChange={(e) => setAdd(e.target.value)}>
              <option value="">Choose…</option>
              {outside.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.username}
                </option>
              ))}
            </select>
          </Field>
          <button disabled={!add}>Add</button>
        </form>
      )}
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>PERSON</th>
              <th>FROM</th>
              <th>ADDED</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {members.map((m) => (
              <tr key={m.userId}>
                <td>
                  {m.username}{" "}
                  {m.status !== "active" && (
                    <Status tone="warn">{m.status}</Status>
                  )}
                </td>
                <td>{m.via}</td>
                <td>{formatDate(m.addedAt)}</td>
                <td>
                  {group.canManage && m.source === "manual" && (
                    <button
                      className="icon-button"
                      aria-label={`Remove ${m.username}`}
                      onClick={() => void change(m.userId, "DELETE")}
                    >
                      <Trash2 size={16} />
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Modal>
  );
}

function PrincipalSelect({
  value,
  onChange,
  people,
  groups,
}: {
  value: string;
  onChange: (v: string) => void;
  people: Person[];
  groups: Group[];
}) {
  return (
    <select value={value} onChange={(e) => onChange(e.target.value)} required>
      <option value="">Choose…</option>
      <optgroup label="Groups">
        {groups.map((g) => (
          <option key={g.id} value={"group:" + g.id}>
            {g.name}
          </option>
        ))}
      </optgroup>
      <optgroup label="People">
        {people.map((p) => (
          <option key={p.id} value={"user:" + p.id}>
            {p.username}
          </option>
        ))}
      </optgroup>
    </select>
  );
}

function GrantFields({
  grant,
  onChange,
  catalog,
}: {
  grant: Grant;
  onChange: (g: Grant) => void;
  catalog: Catalog;
}) {
  const kind = catalog.kinds.find((k) => k.name === grant.kind);
  return (
    <>
      <Field label="Resource kind">
        <select
          value={grant.kind}
          onChange={(e) =>
            onChange({ ...grant, kind: e.target.value, specific: [] })
          }
        >
          {catalog.kinds.map((k) => (
            <option key={k.name} value={k.name}>
              {k.label}
            </option>
          ))}
        </select>
      </Field>
      <Field
        label="Which"
        keepHint
        hint="* for all, a resource ID, or re:<regular expression> on names"
      >
        <input
          value={grant.target}
          onChange={(e) => onChange({ ...grant, target: e.target.value })}
        />
      </Field>
      <Field label="Level">
        <select
          value={grant.level}
          onChange={(e) => onChange({ ...grant, level: e.target.value })}
        >
          {catalog.levels.map((l) => (
            <option key={l}>{l}</option>
          ))}
        </select>
      </Field>
      {(kind?.specific.length ?? 0) > 0 && (
        <fieldset>
          <legend>Also</legend>
          {kind!.specific.map((s) => (
            <label className="check" key={s}>
              <input
                type="checkbox"
                checked={grant.specific.includes(s)}
                onChange={(e) =>
                  onChange({
                    ...grant,
                    specific: e.target.checked
                      ? [...grant.specific, s]
                      : grant.specific.filter((x) => x !== s),
                  })
                }
              />
              {catalog.specifics[s] ?? s}
            </label>
          ))}
        </fieldset>
      )}
    </>
  );
}

/** filterPermissions keeps the permissions of people or groups, on a kind,
 * whose person, target, level or note has every word. */
export function filterPermissions(
  list: Permission[],
  f: { query: string; who: string; kind: string },
  catalog: Catalog | null,
) {
  const words = f.query.toLowerCase().split(/\s+/).filter(Boolean);
  return list.filter((p) => {
    if (f.who && !p.principal.startsWith(f.who + ":")) return false;
    if (f.kind && p.kind !== f.kind) return false;
    const text = [p.principalName, grantWords(p, catalog), p.note, p.createdBy]
      .join(" ")
      .toLowerCase();
    return words.every((w) => text.includes(w));
  });
}

function Permissions({
  catalog,
  people,
}: {
  catalog: Catalog | null;
  people: Person[];
}) {
  const [list, setList] = useState<Permission[]>([]),
    [groups, setGroups] = useState<Group[]>([]),
    [principal, setPrincipal] = useState(""),
    [grant, setGrant] = useState<Grant>({
      kind: "server",
      target: "*",
      level: "read",
      specific: [],
    }),
    [expires, setExpires] = useState(""),
    [note, setNote] = useState(""),
    [filter, setFilter] = useState({ query: "", who: "", kind: "" }),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const shown = filterPermissions(list, filter, catalog);
  async function load() {
    try {
      const [p, g] = await Promise.all([
        api<Permission[]>("/iam/permissions"),
        api<Group[]>("/iam/groups"),
      ]);
      setList(p);
      setGroups(g);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function add(e: FormEvent) {
    e.preventDefault();
    try {
      await api("/iam/permissions", "POST", {
        principal,
        ...grant,
        note,
        expiresAt: expires ? new Date(expires).toISOString() : null,
      });
      setNotice("Permission granted.");
      setNote("");
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  async function revoke(p: Permission) {
    try {
      await api(`/iam/permissions/${p.id}`, "DELETE");
      setNotice("Permission revoked.");
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Panel
      title="Resource Permissions"
      meta={
        <HelpTip as="span" doc="auth">
          Read, execute or write on Servers, Stacks, builds and more, for people
          and groups.
        </HelpTip>
      }
    >
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {catalog && (
        <form className="form-grid" onSubmit={add}>
          <Field label="Grant to">
            <PrincipalSelect
              value={principal}
              onChange={setPrincipal}
              people={people}
              groups={groups}
            />
          </Field>
          <GrantFields grant={grant} onChange={setGrant} catalog={catalog} />
          <Field label="Expires (optional)">
            <input
              type="datetime-local"
              value={expires}
              onChange={(e) => setExpires(e.target.value)}
            />
          </Field>
          <Field label="Note (optional)">
            <input
              value={note}
              maxLength={500}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          <div className="button-row">
            <button className="primary" disabled={!principal}>
              Grant
            </button>
          </div>
        </form>
      )}
      <div className="permission-filter" role="search">
        <Field label="Search Permissions">
          <input
            type="search"
            value={filter.query}
            placeholder="A person, group or resource"
            onChange={(e) => setFilter({ ...filter, query: e.target.value })}
          />
        </Field>
        <Field label="Held By">
          <select
            value={filter.who}
            onChange={(e) => setFilter({ ...filter, who: e.target.value })}
          >
            <option value="">People and Groups</option>
            <option value="user">People</option>
            <option value="group">Groups</option>
          </select>
        </Field>
        <Field label="On">
          <select
            value={filter.kind}
            onChange={(e) => setFilter({ ...filter, kind: e.target.value })}
          >
            <option value="">Every Kind</option>
            {catalog?.kinds.map((k) => (
              <option key={k.name} value={k.name}>
                {k.label}
              </option>
            ))}
          </select>
        </Field>
        <span role="status" className="muted">
          {shown.length} of {list.length}
        </span>
      </div>
      <TableWrap>
        <table>
          <thead>
            <tr>
              <th>WHO</th>
              <th>PERMISSION</th>
              <th>EXPIRES</th>
              <th>BY</th>
              <th>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {shown.length === 0 && (
              <tr>
                <td colSpan={5}>
                  {list.length
                    ? "No permission matches."
                    : "No permissions yet."}
                </td>
              </tr>
            )}
            {shown.map((p) => (
              <tr key={p.id}>
                <td>
                  {p.principal.startsWith("group:") ? "Group " : ""}
                  {p.principalName}
                </td>
                <td>
                  {grantWords(p, catalog)}
                  {p.note && (
                    <>
                      <br />
                      <small className="muted">{p.note}</small>
                    </>
                  )}
                </td>
                <td>{p.expiresAt ? formatDateTime(p.expiresAt) : "—"}</td>
                <td>{p.createdBy}</td>
                <td>
                  <button
                    className="icon-button"
                    aria-label="Revoke"
                    onClick={() => void revoke(p)}
                  >
                    <Trash2 size={16} />
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </Panel>
  );
}

function Templates({
  catalog,
  people,
}: {
  catalog: Catalog | null;
  people: Person[];
}) {
  const [list, setList] = useState<Template[]>([]),
    [groups, setGroups] = useState<Group[]>([]),
    [editing, setEditing] = useState<Template | null>(null),
    [assignTo, setAssignTo] = useState<Record<string, string>>({}),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const [t, g] = await Promise.all([
        api<Template[]>("/iam/roles"),
        api<Group[]>("/iam/groups"),
      ]);
      setList(t);
      setGroups(g);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function act(work: () => Promise<unknown>, done: string) {
    try {
      await work();
      setNotice(done);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const rightLabel = (n: string) =>
    catalog?.rights.find((r) => r.name === n)?.label ?? n;
  return (
    <Panel
      title="Role Templates"
      meta={
        <HelpTip as="span" doc="auth">
          Reusable bundles of rights and permissions, assigned to people and
          groups.
        </HelpTip>
      }
      action={
        <button
          onClick={() =>
            setEditing({
              id: "",
              name: "",
              description: "",
              builtin: false,
              rights: [],
              permissions: [],
              assignments: [],
              version: 0,
            })
          }
        >
          <Plus size={16} aria-hidden="true" /> New Template
        </button>
      }
    >
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {list.map((t) => (
        <section className="identity-template" key={t.id} aria-label={t.name}>
          <h3>
            {t.name} {t.builtin && <span className="kind-tag">built-in</span>}
          </h3>
          <p className="muted">{t.description}</p>
          <p>
            <strong>Rights:</strong>{" "}
            {t.rights.length ? t.rights.map(rightLabel).join(", ") : "none"}
            <br />
            <strong>Permissions:</strong>{" "}
            {t.permissions.length
              ? t.permissions.map((g) => grantWords(g, catalog)).join("; ")
              : "none"}
          </p>
          <p>
            <strong>Assigned to:</strong>{" "}
            {t.assignments.length === 0 && "nobody"}
            {t.assignments.map((a) => (
              <span className="identity-chip" key={a.principal}>
                {a.principalName}
                {a.expiresAt && ` until ${formatDate(a.expiresAt)}`}
                <button
                  className="icon-button"
                  aria-label={`Remove ${a.principalName}`}
                  onClick={() =>
                    void act(
                      () =>
                        api(
                          `/iam/roles/${t.id}/assignments/${encodeURIComponent(a.principal)}`,
                          "DELETE",
                        ),
                      `${t.name} removed from ${a.principalName}.`,
                    )
                  }
                >
                  <Trash2 size={14} />
                </button>
              </span>
            ))}
          </p>
          <div className="inline-form">
            <PrincipalSelect
              value={assignTo[t.id] ?? ""}
              onChange={(v) => setAssignTo({ ...assignTo, [t.id]: v })}
              people={people}
              groups={groups}
            />
            <button
              disabled={!assignTo[t.id]}
              onClick={() =>
                void act(
                  () =>
                    api(`/iam/roles/${t.id}/assignments`, "POST", {
                      principal: assignTo[t.id],
                    }),
                  `${t.name} assigned.`,
                )
              }
            >
              Assign
            </button>
            {!t.builtin && <button onClick={() => setEditing(t)}>Edit</button>}
            {!t.builtin && (
              <button
                className="danger"
                onClick={async () => {
                  if (
                    await confirmAction({
                      title: `Remove Role “${t.name}”?`,
                      confirmLabel: "Remove Role",
                      danger: true,
                    })
                  )
                    void act(
                      () => api(`/iam/roles/${t.id}`, "DELETE"),
                      `${t.name} removed.`,
                    );
                }}
              >
                Remove
              </button>
            )}
          </div>
        </section>
      ))}
      {editing && catalog && (
        <TemplateForm
          template={editing}
          catalog={catalog}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

function TemplateForm({
  template,
  catalog,
  onClose,
  onSaved,
}: {
  template: Template;
  catalog: Catalog;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [t, setT] = useState(template),
    [find, setFind] = useState(""),
    [error, setError] = useState("");
  const rights = catalog.rights.filter((r) =>
    (r.label + " " + r.description)
      .toLowerCase()
      .includes(find.trim().toLowerCase()),
  );
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const body = {
        name: t.name,
        description: t.description,
        rights: t.rights,
        permissions: t.permissions,
        version: t.version,
      };
      await api(
        t.id ? `/iam/roles/${t.id}` : "/iam/roles",
        t.id ? "PUT" : "POST",
        body,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={t.id ? "Edit Template" : "New Template"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={t.name}
            required
            maxLength={80}
            onChange={(e) => setT({ ...t, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            value={t.description}
            maxLength={500}
            onChange={(e) => setT({ ...t, description: e.target.value })}
          />
        </Field>
        <fieldset>
          <legend>Rights</legend>
          <Field label="Search Rights">
            <input
              type="search"
              value={find}
              onChange={(e) => setFind(e.target.value)}
            />
          </Field>
          {rights.length === 0 && <p className="muted">No right matches.</p>}
          {rights.map((r) => (
            <label className="check" key={r.name}>
              <input
                type="checkbox"
                checked={t.rights.includes(r.name)}
                onChange={(e) =>
                  setT({
                    ...t,
                    rights: e.target.checked
                      ? [...t.rights, r.name]
                      : t.rights.filter((x) => x !== r.name),
                  })
                }
              />
              <span>
                <strong>{r.label}</strong>
                {r.separated && " (separated from administration)"}
                <br />
                <small className="muted">{r.description}</small>
              </span>
            </label>
          ))}
        </fieldset>
        <fieldset>
          <legend>Permissions</legend>
          {t.permissions.map((g, i) => (
            <div className="form-grid" key={i}>
              <GrantFields
                grant={g}
                catalog={catalog}
                onChange={(next) =>
                  setT({
                    ...t,
                    permissions: t.permissions.map((x, j) =>
                      j === i ? next : x,
                    ),
                  })
                }
              />
              <button
                type="button"
                onClick={() =>
                  setT({
                    ...t,
                    permissions: t.permissions.filter((_, j) => j !== i),
                  })
                }
              >
                Remove Permission
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setT({
                ...t,
                permissions: [
                  ...t.permissions,
                  { kind: "server", target: "*", level: "read", specific: [] },
                ],
              })
            }
          >
            <Plus size={14} aria-hidden="true" /> Add a Permission
          </button>
        </fieldset>
        <div className="button-row">
          <button className="primary" type="submit">
            Save Template
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ModeSettings() {
  const [s, setS] = useState<Settings | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    void api<Settings>("/iam/settings")
      .then(setS)
      .catch((e) => setError(message(e)));
  }, []);
  if (!s) return <ErrorBox error={error} />;
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      setS(await api<Settings>("/iam/settings", "PUT", s));
      setNotice("Saved. It applies to the next request.");
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Panel title="How Permissions Apply">
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      <form onSubmit={save}>
        <SettingScope scope="instance" value={s} />

        <fieldset>
          <legend>Mode</legend>
          <label className="check">
            <input
              type="radio"
              checked={s.mode === "roles"}
              onChange={() => setS({ ...s, mode: "roles" })}
            />
            <span>
              <strong>Roles</strong> — viewers and operators reach every
              resource as their role allows; permissions add to that.
            </span>
          </label>
          <label className="check">
            <input
              type="radio"
              checked={s.mode === "resources"}
              onChange={() => setS({ ...s, mode: "resources" })}
            />
            <span>
              <strong>Resources</strong> — people who are not administrators
              reach only the Servers, Stacks and other resources permitted to
              them, their groups or Everyone.
            </span>
          </label>
        </fieldset>
        <label className="check">
          <input
            type="checkbox"
            checked={s.transparent}
            disabled={s.mode !== "resources"}
            onChange={(e) => setS({ ...s, transparent: e.target.checked })}
          />
          Transparent: everyone can read every resource (running and changing
          still need permissions)
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={s.separateDuties}
            onChange={(e) => setS({ ...s, separateDuties: e.target.checked })}
          />
          Separate duties: destructive restores, backup deletion,
          recovery-material export, remediation approval and authentication
          policy need their right, even for administrators (super administrators
          keep them)
        </label>
        <button className="primary" type="submit">
          Save
        </button>
      </form>
    </Panel>
  );
}

type Effective = {
  role: string;
  roleSource: string;
  superAdmin: boolean;
  devops: boolean;
  groups: { id: string; name: string; role: string; via: string }[];
  grants: (Grant & { source: string; expiresAt: string | null })[];
  rights: { name: string; label: string; sources: string[] }[];
  settings: Settings;
};

/** UserPrivileges shows a person's groups, permissions and rights, and
 * the super administrator and DevOps switches. */
export function UserPrivileges({
  id,
  onChanged,
}: {
  id: string;
  onChanged: () => void;
}) {
  const [e, setE] = useState<Effective | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setE(await api<Effective>(`/iam/users/${id}/effective`));
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  useEffect(() => {
    void load();
  }, [id]);
  async function toggle(path: string, body: unknown, done: string) {
    try {
      await api(`/iam/users/${id}/${path}`, "PUT", body);
      setNotice(done);
      await load();
      onChanged();
    } catch (err) {
      setError(message(err));
    }
  }
  if (!e) return <ErrorBox error={error} />;
  return (
    <Panel
      title="Groups, Permissions and Rights"
      meta={`Permission mode: ${e.settings.mode}`}
    >
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      <div className="button-row">
        <label className="check">
          <input
            type="checkbox"
            checked={e.superAdmin}
            disabled={e.role !== "admin"}
            onChange={(x) =>
              void toggle(
                "super-admin",
                { superAdmin: x.target.checked },
                x.target.checked
                  ? "Now a super administrator."
                  : "No longer a super administrator.",
              )
            }
          />
          Super administrator (makes administrators and changes other
          administrators)
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={e.devops}
            onChange={(x) =>
              void toggle(
                "devops",
                { devops: x.target.checked },
                x.target.checked ? "DevOps given." : "DevOps removed.",
              )
            }
          />
          DevOps (instance settings, audit and service logs read-only; workers)
        </label>
      </div>
      <h3>Groups</h3>
      <ul>
        {e.groups.map((g) => (
          <li key={g.id}>
            {g.name}
            {g.role && ` (${g.role})`} — {g.via}
          </li>
        ))}
      </ul>
      <h3>Permissions</h3>
      {e.grants.length === 0 ? (
        <p className="muted">None beyond the role.</p>
      ) : (
        <ul>
          {e.grants.map((g, i) => (
            <li key={i}>
              {grantWords(g, null)} — {g.source}
              {g.expiresAt && `, until ${formatDateTime(g.expiresAt)}`}
            </li>
          ))}
        </ul>
      )}
      <h3>Rights</h3>
      {e.rights.length === 0 ? (
        <p className="muted">None.</p>
      ) : (
        <ul>
          {e.rights.map((r) => (
            <li key={r.name}>
              {r.label} — {r.sources.join(", ")}
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}
