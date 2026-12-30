// A tenant's Roles and Groups pages (docs/TENANTS.md, "Roles" and "Groups")
// and the choice of a role, which other pages use too: the built-in ones and
// the tenant's own.
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { PanelTitle } from "./title";
import {
  roleLabel,
  tenantRoles,
  type OwnRole,
  type OwnRoles,
  type TenantGroup,
  type TenantMember,
} from "./types";
import type { TenantServer } from "./workloads";

const levels = { none: "Nothing", see: "See", change: "Change" };

/** useOwnRoles reads the tenant's own roles for someone who manages it, so
 * that they can be given; empty for everyone else and on the platform. */
export function useOwnRoles(load: boolean) {
  const [roles, setRoles] = useState<OwnRole[]>([]);
  useEffect(() => {
    if (load)
      api<OwnRoles>("/tenant/roles")
        .then((r) => setRoles(r.roles))
        .catch(() => {});
  }, [load]);
  return roles;
}

/** RoleOptions are the roles a list offers. now is the one it shows, which
 * stays in the list although it could not be chosen here. */
export function RoleOptions({
  builtIn,
  own,
  now,
}: {
  builtIn: readonly string[];
  own: OwnRole[];
  now?: { role: string; name?: string };
}) {
  const missing =
    now && !builtIn.includes(now.role) && !own.some((o) => o.id === now.role);
  return (
    <>
      {missing && (
        <option value={now.role}>{roleLabel(now.role, now.name)}</option>
      )}
      {builtIn.map((r) => (
        <option key={r} value={r}>
          {roleLabel(r)}
        </option>
      ))}
      {own.map((o) => (
        <option key={o.id} value={o.id}>
          {o.name}
        </option>
      ))}
    </>
  );
}

const does: Record<string, string> = {
  owner: "Everything, and who the Owners are",
  admin: "Everything but Owners and how people sign in",
  operator: "Runs servers and Stacks, and works in every other section",
  billing: "Looks, and reads usage and billing",
  viewer: "Looks, and changes nothing",
};

export function RolesPanel({ readOnly }: { readOnly: boolean }) {
  const [data, setData] = useState<OwnRoles | null>(null),
    [error, setError] = useState(""),
    [edit, setEdit] = useState<OwnRole | "new" | null>(null);
  useEffect(() => {
    api<OwnRoles>("/tenant/roles")
      .then(setData)
      .catch((e) => setError(message(e)));
  }, []);
  async function remove(r: OwnRole) {
    if (
      !(await confirmAction({
        title: `Remove “${r.name}”?`,
        body: "Nobody has it, so nobody loses anything.",
        confirmLabel: "Remove Role",
        danger: true,
      }))
    )
      return;
    try {
      setData(await api<OwnRoles>("/tenant/roles/" + r.id, "DELETE"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  const changes = (r: OwnRole, level: string) =>
    data!.areas
      .filter((a) => r.areas[a.key] === level)
      .map((a) => a.label)
      .join(", ") || "Nothing";
  if (!data)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  return (
    <>
      <ErrorBox error={error} />
      <section className="panel tenancy-panel" aria-labelledby="own-roles">
        <div className="tenancy-panel-head">
          <h2 id="own-roles">Your Roles</h2>
          {!readOnly && data.roles.length > 0 && (
            <button
              type="button"
              className="primary"
              onClick={() => setEdit("new")}
            >
              <Plus size={16} aria-hidden="true" /> New Role
            </button>
          )}
        </div>
        {data.roles.length === 0 ? (
          <Empty
            title="No Roles of Your Own"
            action={
              !readOnly && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setEdit("new")}
                >
                  <Plus size={16} aria-hidden="true" /> New Role
                </button>
              )
            }
          >
            Start from Operator or Viewer and close what the role does not need.
          </Empty>
        ) : (
          <TableWrap label="Your roles">
            <table>
              <thead>
                <tr>
                  <th scope="col">Role</th>
                  <th scope="col">Based On</th>
                  <th scope="col">Can Change</th>
                  <th scope="col">Can See</th>
                  <th scope="col">Members</th>
                  {!readOnly && <th scope="col">Actions</th>}
                </tr>
              </thead>
              <tbody>
                {data.roles.map((r) => (
                  <tr key={r.id}>
                    <th scope="row">{r.name}</th>
                    <td>{roleLabel(r.base)}</td>
                    <td>{changes(r, "change")}</td>
                    <td>{changes(r, "see")}</td>
                    <td>{r.members.toLocaleString()}</td>
                    {!readOnly && (
                      <td>
                        <div className="tenancy-actions">
                          <button
                            type="button"
                            aria-label={`Edit ${r.name}`}
                            onClick={() => setEdit(r)}
                          >
                            Edit
                          </button>
                          <button
                            type="button"
                            aria-label={`Remove ${r.name}`}
                            disabled={r.members + r.uses > 0}
                            title={
                              r.members + r.uses > 0
                                ? "Members, groups, invitations or provider groups still use it"
                                : undefined
                            }
                            onClick={() => void remove(r)}
                          >
                            Remove
                          </button>
                        </div>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </section>
      <section className="panel tenancy-panel" aria-labelledby="built-in">
        <h2 id="built-in">Built-In Roles</h2>
        <TableWrap label="Built-in roles">
          <table>
            <thead>
              <tr>
                <th scope="col">Role</th>
                <th scope="col">What It Does</th>
                <th scope="col">Members</th>
              </tr>
            </thead>
            <tbody>
              {tenantRoles.map((r) => (
                <tr key={r}>
                  <th scope="row">{roleLabel(r)}</th>
                  <td>{does[r]}</td>
                  <td>{(data.builtIn[r] ?? 0).toLocaleString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </section>
      {edit && (
        <RoleDialog
          data={data}
          role={edit === "new" ? undefined : edit}
          onClose={() => setEdit(null)}
          onDone={(d) => {
            setData(d);
            setEdit(null);
            setError("");
          }}
        />
      )}
    </>
  );
}

function RoleDialog({
  data,
  role,
  onClose,
  onDone,
}: {
  data: OwnRoles;
  role?: OwnRole;
  onClose: () => void;
  onDone: (d: OwnRoles) => void;
}) {
  const [base, setBase] = useState(role?.base ?? "operator"),
    [areas, setAreas] = useState<Record<string, string>>(role?.areas ?? {});
  return (
    <Dialog
      title={role ? `Edit ${role.name}` : "New Role"}
      submit="Save Role"
      onClose={onClose}
      onSubmit={async (f) =>
        onDone(
          await api<OwnRoles>(
            "/tenant/roles" + (role ? "/" + role.id : ""),
            role ? "PUT" : "POST",
            {
              name: f.get("name"),
              base,
              // Viewer changes nothing, so what was Change becomes See.
              areas: Object.fromEntries(
                Object.entries(areas).map(([k, v]) => [
                  k,
                  v === "change" && base === "viewer" ? "see" : v,
                ]),
              ),
              version: role?.version ?? 0,
            },
          ),
        )
      }
    >
      <div className="tenancy-form-grid">
        <Field label="Name">
          <input
            name="name"
            required
            maxLength={60}
            autoComplete="off"
            defaultValue={role?.name}
            placeholder="Deployer"
          />
        </Field>
        <Field
          label="Based on"
          hint="The role never does more than this one."
          keepHint
        >
          <select value={base} onChange={(e) => setBase(e.target.value)}>
            <option value="operator">{roleLabel("operator")}</option>
            <option value="viewer">{roleLabel("viewer")}</option>
          </select>
        </Field>
      </div>
      <TableWrap label="What the role opens">
        <table>
          <thead>
            <tr>
              <th scope="col">Section</th>
              <th scope="col">Allows</th>
            </tr>
          </thead>
          <tbody>
            {data.areas.map((a) => {
              const canChange = base === "operator" && a.change;
              const value = areas[a.key] ?? "none";
              return (
                <tr key={a.key}>
                  <th scope="row">{a.label}</th>
                  <td>
                    <select
                      aria-label={a.label}
                      value={value === "change" && !canChange ? "see" : value}
                      onChange={(e) =>
                        setAreas({ ...areas, [a.key]: e.target.value })
                      }
                    >
                      <option value="none">{levels.none}</option>
                      <option value="see">{levels.see}</option>
                      {canChange && <option value="change">{a.change}</option>}
                    </select>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
      <p className="muted">
        Everyone sees the tenant&apos;s overview, its members and their own
        account.
        {role && role.members > 0
          ? " The change applies to the members who have this role from their next click."
          : ""}
      </p>
    </Dialog>
  );
}

export function GroupsPanel({ readOnly }: { readOnly: boolean }) {
  const [groups, setGroups] = useState<TenantGroup[] | null>(null),
    [servers, setServers] = useState<TenantServer[]>([]),
    [members, setMembers] = useState<TenantMember[]>([]),
    [error, setError] = useState(""),
    [edit, setEdit] = useState<TenantGroup | "new" | null>(null);
  const own = useOwnRoles(true);
  useEffect(() => {
    api<TenantGroup[]>("/tenant/groups")
      .then(setGroups)
      .catch((e) => setError(message(e)));
    api<TenantServer[]>("/tenant/servers")
      .then(setServers)
      .catch(() => {});
    api<TenantMember[]>("/tenant/members")
      .then((m) => setMembers(m.filter((x) => !x.removedAt)))
      .catch(() => {});
  }, []);
  async function remove(g: TenantGroup) {
    if (
      !(await confirmAction({
        title: `Remove “${g.name}”?`,
        body: "Its members lose what the group gives them now. Their own roles stay.",
        confirmLabel: "Remove Group",
        danger: true,
      }))
    )
      return;
    try {
      setGroups(await api<TenantGroup[]>("/tenant/groups/" + g.id, "DELETE"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  const appliesTo = (g: TenantGroup) =>
    g.servers === null
      ? "Everything"
      : g.servers
          .map((id) => servers.find((s) => s.id === id)?.name ?? "Withdrawn")
          .join(", ");
  const people = (g: TenantGroup) =>
    [
      (g.members.length || !g.providerGroup) &&
        g.members.length.toLocaleString() + " added here",
      g.providerGroup &&
        `${g.fromProvider.toLocaleString()} from ${g.providerGroup}`,
    ]
      .filter(Boolean)
      .join(", ");
  const add = (
    <button type="button" className="primary" onClick={() => setEdit("new")}>
      <Plus size={16} aria-hidden="true" /> New Group
    </button>
  );
  return (
    <section className="panel tenancy-panel" aria-labelledby="groups-page">
      <div className="tenancy-panel-head">
        <PanelTitle id="groups-page">Groups</PanelTitle>
        <p className="muted">
          A group gives its members a role beside their own, everywhere or on
          some of your servers.
        </p>
        {!readOnly && !!groups?.length && add}
      </div>
      <ErrorBox error={error} />
      {!groups ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : groups.length === 0 ? (
        <Empty title="No Groups" action={!readOnly && add}>
          Give several people the same role at once, or let someone work on some
          of your servers only.
        </Empty>
      ) : (
        <TableWrap label="Groups">
          <table>
            <thead>
              <tr>
                <th scope="col">Group</th>
                <th scope="col">Role</th>
                <th scope="col">Applies To</th>
                <th scope="col">Members</th>
                {!readOnly && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {groups.map((g) => (
                <tr key={g.id}>
                  <th scope="row">{g.name}</th>
                  <td>{roleLabel(g.role, g.roleName)}</td>
                  <td>{appliesTo(g)}</td>
                  <td>{people(g)}</td>
                  {!readOnly && (
                    <td>
                      <div className="tenancy-actions">
                        <button
                          type="button"
                          aria-label={`Edit ${g.name}`}
                          onClick={() => setEdit(g)}
                        >
                          Edit
                        </button>
                        <button
                          type="button"
                          aria-label={`Remove ${g.name}`}
                          onClick={() => void remove(g)}
                        >
                          Remove
                        </button>
                      </div>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {edit && (
        <GroupDialog
          group={edit === "new" ? undefined : edit}
          own={own}
          servers={servers}
          members={members}
          onClose={() => setEdit(null)}
          onDone={(g) => {
            setGroups(g);
            setEdit(null);
            setError("");
          }}
        />
      )}
    </section>
  );
}

function GroupDialog({
  group,
  own,
  servers,
  members,
  onClose,
  onDone,
}: {
  group?: TenantGroup;
  own: OwnRole[];
  servers: TenantServer[];
  members: TenantMember[];
  onClose: () => void;
  onDone: (g: TenantGroup[]) => void;
}) {
  const [some, setSome] = useState(!!group?.servers);
  return (
    <Dialog
      title={group ? `Edit ${group.name}` : "New Group"}
      submit="Save Group"
      onClose={onClose}
      onSubmit={async (f) =>
        onDone(
          await api<TenantGroup[]>(
            "/tenant/groups" + (group ? "/" + group.id : ""),
            group ? "PUT" : "POST",
            {
              name: f.get("name"),
              role: f.get("role"),
              servers: some ? f.getAll("server") : null,
              providerGroup: f.get("providerGroup"),
              members: f.getAll("member"),
              version: group?.version ?? 0,
            },
          ),
        )
      }
    >
      <div className="tenancy-form-grid">
        <Field label="Name">
          <input
            name="name"
            required
            maxLength={60}
            autoComplete="off"
            defaultValue={group?.name}
            placeholder="Night Shift"
          />
        </Field>
        <Field label="Role">
          <select name="role" defaultValue={group?.role ?? "operator"}>
            <RoleOptions
              builtIn={["operator", "billing", "viewer"]}
              own={own}
              now={group && { role: group.role, name: group.roleName }}
            />
          </select>
        </Field>
        <Field
          label="Applies to"
          hint={
            some
              ? "Those servers' containers, Stacks, logs and metrics, and nothing else."
              : "Every server and every other section the role opens."
          }
          keepHint
        >
          <select
            value={some ? "some" : "all"}
            onChange={(e) => setSome(e.target.value === "some")}
          >
            <option value="all">Everything</option>
            <option value="some">Some Servers</option>
          </select>
        </Field>
        <Field
          label="Provider group (optional)"
          hint="Everyone your identity provider lists in it belongs to this group too."
          keepHint
        >
          <input
            name="providerGroup"
            maxLength={256}
            autoComplete="off"
            spellCheck={false}
            defaultValue={group?.providerGroup}
          />
        </Field>
      </div>
      {some && (
        <Choices
          legend="Servers"
          name="server"
          empty="Your provider has not offered this tenant a server yet."
          items={servers.map((s) => ({ id: s.id, label: s.name }))}
          chosen={group?.servers ?? []}
        />
      )}
      <Choices
        legend="Members"
        name="member"
        empty="This tenant has no members."
        items={members.map((m) => ({
          id: m.userId,
          label: m.displayName
            ? `${m.displayName} (${m.username})`
            : m.username,
        }))}
        chosen={group?.members ?? []}
      />
    </Dialog>
  );
}

/** Choices are checkboxes of one name; empty stands in for none. */
export function Choices({
  legend,
  name,
  items,
  chosen,
  empty,
}: {
  legend: string;
  name: string;
  items: { id: string; label: string }[];
  chosen: string[];
  empty: string;
}) {
  return (
    <fieldset className="tenancy-choices">
      <legend>{legend}</legend>
      {items.length === 0 && <p className="muted">{empty}</p>}
      {items.map((i) => (
        <label key={i.id} className="check">
          <input
            type="checkbox"
            name={name}
            value={i.id}
            defaultChecked={chosen.includes(i.id)}
          />{" "}
          {i.label}
        </label>
      ))}
    </fieldset>
  );
}

/** Dialog is a form that stays open, with the reason, when saving fails. */
export function Dialog({
  title,
  submit,
  onClose,
  onSubmit,
  children,
}: {
  title: string;
  submit: string;
  onClose: () => void;
  onSubmit: (f: FormData) => Promise<void>;
  children: ReactNode;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      await onSubmit(f);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <form onSubmit={save} className="tenancy-dialog">
        <ErrorBox error={error} stay />
        {children}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {submit}
          </button>
        </div>
      </form>
    </Modal>
  );
}
