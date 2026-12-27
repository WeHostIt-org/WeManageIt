// People and Access (docs/WORK.md, Rights): a project's rules, what one
// person could do under them, and who holds each project role.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { differs, SettingScope } from "../../components/SettingsSection";
import { ProjectScope } from "./ProjectScope";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import {
  permissionGroups,
  permissionLabels,
  presets,
  workApi,
  type Permission,
  type Principals,
  type Project,
  type ProjectRole,
  type Role,
  type RoleMember,
  type Rule,
  type Rules,
  type RulesPreview,
} from "./model";

const kindLabels: Record<Rule["principalKind"], string> = {
  everyone: "",
  group: "Group",
  user: "Person",
  role: "Project role",
  reporter: "On issues they reported",
  assignee: "On issues assigned to them",
};

/** ownPresets are the sets offered for the reporter and the assignee. */
const ownPresets: Record<string, Permission[]> = {
  Commenter: ["comment"],
  Member: ["edit", "assign", "transition", "comment"],
};

/** rightsText names what a rule gives, wide rights without their parts. */
function rightsText(has: Permission[], parts: Rules["parts"]) {
  if (has.includes("administer")) return "Every right";
  const within = new Set(has.flatMap((p) => parts[p] ?? []));
  return (
    permissionGroups
      .flatMap((g) => g.rights.flatMap((p) => [p, ...(parts[p] ?? [])]))
      .filter((p) => has.includes(p) && !within.has(p))
      .map((p) => permissionLabels[p])
      .join(", ") || "None"
  );
}

/** RightsDialog picks what a rule gives. A wide right includes its parts:
 * give the parts alone for less. */
function RightsDialog({
  rule,
  rules,
  onClose,
  onDone,
}: {
  rule: Rule;
  rules: Rules;
  onClose: () => void;
  onDone: (r: Rule) => void;
}) {
  const own = ["reporter", "assignee"].includes(rule.principalKind);
  const [deny, setDeny] = useState(rule.deny);
  const [has, setHas] = useState<Permission[]>(rule.permissions);
  const all = has.includes("administer");
  const box = (p: Permission, included = false) => (
    <label key={p} className="check">
      <input
        type="checkbox"
        disabled={deny || included}
        checked={!deny && (included || has.includes(p))}
        onChange={(e) => {
          const parts = rules.parts[p] ?? [];
          setHas(
            e.target.checked
              ? [...has.filter((x) => !parts.includes(x)), p]
              : has.filter((x) => x !== p),
          );
        }}
      />
      {permissionLabels[p]}
    </label>
  );
  return (
    <Modal
      title={`Rights of ${own ? "the " + rule.principalKind : rule.principalName || "everyone signed in"}`}
      onClose={onClose}
      medium
    >
      {!own && (
        <label className="check">
          <input
            type="checkbox"
            checked={deny}
            onChange={(e) => setDeny(e.target.checked)}
          />
          Deny Every Right
        </label>
      )}
      {permissionGroups.map((g) => {
        const rights = g.rights.filter(
          (p) => !own || rules.onIssues.includes(p),
        );
        return (
          rights.length > 0 && (
            <fieldset key={g.label} className="work-rights">
              <legend>{g.label}</legend>
              <div className="work-check-grid">
                {rights
                  .filter((p) => !rules.parts[p])
                  .map((p) => box(p, all && p !== "administer"))}
              </div>
              {rights
                .filter((p) => rules.parts[p])
                .map((p) => (
                  <div key={p} className="work-rights-wide">
                    {box(p, all)}
                    <div
                      className="work-check-grid"
                      role="group"
                      aria-label={`Parts of ${permissionLabels[p]}`}
                    >
                      {rules.parts[p]!.map((x) =>
                        box(x, all || has.includes(p)),
                      )}
                    </div>
                  </div>
                ))}
            </fieldset>
          )
        );
      })}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          onClick={() =>
            onDone({ ...rule, deny, permissions: deny ? [] : has })
          }
        >
          Set Rights
        </button>
      </div>
    </Modal>
  );
}

export function ProjectRules({ project }: { project: Project }) {
  const [rules, setRules] = useState<Rules | null>(null);
  const [list, setList] = useState<Rule[]>([]);
  const [who, setWho] = useState<Principals>({
    people: [],
    groups: [],
    roles: [],
  });
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");
  const [editing, setEditing] = useState<number | null>(null);
  const path = `/work/projects/${encodeURIComponent(project.key)}/rules`;
  const load = () =>
    api<Rules>(path)
      .then((r) => {
        setRules(r);
        setList(r.rules);
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    workApi
      .principals()
      .then(setWho)
      .catch(() => {});
  }, [project.key]);
  async function save() {
    setError("");
    setSaved("");
    try {
      const r = await api<Rules>(path, "PUT", {
        rules: list,
        fingerprint: rules?.fingerprint,
      });
      setRules(r);
      setList(r.rules);
      setSaved("Rights saved.");
    } catch (e) {
      setError(message(e));
    }
  }
  const set = (i: number, r: Rule) =>
    setList(list.map((x, n) => (n === i ? r : x)));
  if (!rules) return <ErrorBox error={error} />;
  const unsaved = differs({ rules: list }, { rules: rules.rules });
  return (
    <Panel title="People and Access" meta={String(list.length)}>
      <ProjectScope project={project} changed={unsaved} />
      <p className="help-text">
        The lead and administrators hold every right. A rule gives people,
        groups, project roles or everyone signed in a set of rights; a rule for
        the reporter or the assignee adds rights on their own issues. A deny
        rule takes every right away from whoever it names, whatever other rules
        say.
      </p>
      {list.length === 0 ? (
        <p className="help-text">
          No rules: only the lead and administrators see this project.
        </p>
      ) : (
        <TableWrap label="Rules">
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">Applies To</th>
                <th scope="col">Rights</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((r, i) => (
                <tr key={i}>
                  <td>
                    {r.principalKind === "everyone"
                      ? "Everyone signed in"
                      : r.principalName || r.principalId}
                    <small className="work-sub">
                      {kindLabels[r.principalKind]}
                    </small>
                  </td>
                  <td>
                    {r.deny ? (
                      <Status tone="bad">Every right denied</Status>
                    ) : (
                      rightsText(r.permissions, rules.parts)
                    )}
                  </td>
                  <td className="work-cell-actions">
                    <button
                      type="button"
                      aria-label={`Change the rights of ${r.principalName || kindLabels[r.principalKind]}`}
                      onClick={() => setEditing(i)}
                    >
                      Change Rights
                    </button>
                    <button
                      type="button"
                      aria-label={`Remove the rule for ${r.principalName || kindLabels[r.principalKind]}`}
                      onClick={() => setList(list.filter((_, n) => n !== i))}
                    >
                      Remove
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {editing !== null && list[editing] && (
        <RightsDialog
          rule={list[editing]}
          rules={rules}
          onClose={() => setEditing(null)}
          onDone={(r) => {
            set(editing, r);
            setEditing(null);
          }}
        />
      )}
      <AddRule who={who} onAdd={(r) => setList([...list, r])} />
      <ErrorBox error={error} />
      <p className="work-note" role="status">
        {saved}
      </p>
      <div className="form-actions">
        <button type="button" onClick={() => setList(rules.rules)}>
          Undo Changes
        </button>
        <Button className="primary" onClick={save}>
          Save Rights
        </Button>
      </div>
      <RightsPreview
        key={project.key}
        path={path + "/preview"}
        people={who.people}
        rules={list}
        edited={unsaved}
      />
    </Panel>
  );
}

/** RightsPreview asks Core what one person could do under the rules shown
 * above, saved or not, and which rule gives or denies each right. */
function RightsPreview({
  path,
  people,
  rules,
  edited,
}: {
  path: string;
  people: Principals["people"];
  rules: Rule[];
  edited: boolean;
}) {
  const [person, setPerson] = useState("");
  const [shown, setShown] = useState<{
    rules: Rule[];
    person: string;
    answer: RulesPreview;
  } | null>(null);
  const [error, setError] = useState("");
  // An answer for other rules or another person would mislead.
  const answer =
    shown?.rules === rules && shown.person === person ? shown.answer : null;
  async function preview() {
    setError("");
    try {
      const a = await api<RulesPreview>(path, "POST", {
        userId: person,
        rules,
      });
      setShown({ rules, person, answer: a });
    } catch (e) {
      setShown(null);
      setError(message(e));
    }
  }
  return (
    <section className="work-preview" aria-labelledby="rights-preview">
      <h3 id="rights-preview">Preview Rights</h3>
      <p className="help-text">
        See what one person could do under the rules above
        {edited ? ", with your unsaved changes" : ""}, and which rule decides
        it. Nothing is saved.
      </p>
      <div className="work-filters">
        <Field label="Person">
          <select value={person} onChange={(e) => setPerson(e.target.value)}>
            <option value="">Choose</option>
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <div>
          <Button disabled={!person} onClick={preview}>
            Preview Rights
          </Button>
        </div>
      </div>
      <ErrorBox error={error} />
      <p className="sr-only" role="status">
        {answer &&
          `${answer.name} would have ${answer.rights.filter((r) => r.allowed).length} of ${answer.rights.length} rights.`}
      </p>
      {answer && (
        <TableWrap label={`Rights of ${answer.name}`}>
          <table className="work-table">
            <thead>
              <tr>
                <th scope="col">Right</th>
                <th scope="col">Result</th>
                <th scope="col">Why</th>
              </tr>
            </thead>
            <tbody>
              {answer.rights.map((r) => (
                <tr key={r.permission}>
                  <th scope="row">
                    {permissionLabels[r.permission] ?? r.permission}
                  </th>
                  <td>
                    <Status tone={r.allowed ? "good" : "neutral"}>
                      {r.allowed ? "Allowed" : "Not allowed"}
                    </Status>
                  </td>
                  <td>{r.why}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </section>
  );
}

function AddRule({
  who,
  onAdd,
}: {
  who: Principals;
  onAdd: (r: Rule) => void;
}) {
  const [kind, setKind] = useState<Rule["principalKind"]>("user");
  const [id, setId] = useState("");
  const [preset, setPreset] = useState("Member");
  const named = kind === "user" || kind === "group" || kind === "role";
  const own = kind === "reporter" || kind === "assignee";
  const choices =
    kind === "group" ? who.groups : kind === "role" ? who.roles : who.people;
  return (
    <div className="work-filters">
      <Field label="Applies To">
        <select
          value={kind}
          onChange={(e) => {
            setKind(e.target.value as Rule["principalKind"]);
            setId("");
            if (["reporter", "assignee"].includes(e.target.value))
              setPreset("Commenter");
          }}
        >
          <option value="user">A Person</option>
          <option value="group">A Group</option>
          <option value="role">A Project Role</option>
          <option value="everyone">Everyone Signed In</option>
          <option value="reporter">The Issue's Reporter</option>
          <option value="assignee">The Issue's Assignee</option>
        </select>
      </Field>
      {named && (
        <Field
          label={
            kind === "group" ? "Group" : kind === "role" ? "Role" : "Person"
          }
        >
          <select value={id} onChange={(e) => setId(e.target.value)}>
            <option value="">Choose</option>
            {choices.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      <Field label="Rights">
        <select value={preset} onChange={(e) => setPreset(e.target.value)}>
          {Object.keys(own ? ownPresets : presets).map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
          {!own && <option value="Deny">Deny</option>}
        </select>
      </Field>
      <div>
        <button
          type="button"
          disabled={named && !id}
          onClick={() => {
            onAdd({
              principalKind: kind,
              principalId: named ? id : "",
              principalName: named
                ? choices.find((c) => c.id === id)?.name
                : kindLabels[kind],
              permissions:
                preset === "Deny"
                  ? []
                  : [...(own ? ownPresets : presets)[preset]],
              deny: preset === "Deny",
            });
            setId("");
          }}
        >
          Add Rule
        </button>
      </div>
    </div>
  );
}

/** ProjectRoles sets who holds each project role here. */
export function ProjectRoles({ project }: { project: Project }) {
  const path = `/work/projects/${encodeURIComponent(project.key)}/roles`;
  const [roles, setRoles] = useState<ProjectRole[] | null>(null);
  const [who, setWho] = useState<Principals | null>(null);
  const [edit, setEdit] = useState<ProjectRole | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api<ProjectRole[]>(path)
      .then(setRoles)
      .catch((e) => setError(message(e)));
    workApi
      .principals()
      .then(setWho)
      .catch(() => {});
  }, [path]);
  return (
    <Panel
      title="Project Roles"
      meta={roles ? String(roles.length) : undefined}
    >
      <p className="help-text">
        Every project has the same roles, each with its own people. A rule for a
        role gives its rights to whoever holds it here.
      </p>
      <ErrorBox error={error} />
      {roles?.length === 0 && (
        <Empty title="No Roles Yet">
          Administrators add project roles in Work Settings.
        </Empty>
      )}
      {!!roles?.length && (
        <ul className="work-list">
          {roles.map((x) => (
            <li key={x.id}>
              <strong>{x.name}</strong>
              <span className="work-summary work-muted">
                {x.members.map((y) => y.name).join(", ") || "Nobody"}
              </span>
              <button
                type="button"
                aria-label={`Change who holds ${x.name}`}
                onClick={() => setEdit(x)}
              >
                Change People
              </button>
            </li>
          ))}
        </ul>
      )}
      {edit && who && (
        <RoleDialog
          role={edit}
          who={who}
          path={path + "/" + edit.id}
          onClose={() => setEdit(null)}
          onSaved={(l) => {
            setRoles(l);
            setEdit(null);
          }}
        />
      )}
    </Panel>
  );
}

function RoleDialog({
  role,
  who,
  path,
  onClose,
  onSaved,
}: {
  role: ProjectRole;
  who: Principals;
  path: string;
  onClose: () => void;
  onSaved: (l: ProjectRole[]) => void;
}) {
  const [members, setMembers] = useState(role.members);
  const [error, setError] = useState("");
  const add = (kind: RoleMember["kind"], from: Principals["people"]) => (
    <Field label={kind === "user" ? "Add a Person" : "Add a Group"}>
      <select
        value=""
        onChange={(e) => {
          const x = from.find((y) => y.id === e.target.value);
          if (x) setMembers([...members, { kind, id: x.id, name: x.name }]);
        }}
      >
        <option value="">Choose</option>
        {from
          .filter((x) => !members.some((y) => y.kind === kind && y.id === x.id))
          .map((x) => (
            <option key={x.id} value={x.id}>
              {x.name}
            </option>
          ))}
      </select>
    </Field>
  );
  return (
    <Modal title={`People in ${role.name}`} onClose={onClose}>
      {role.description && <p className="work-note">{role.description}</p>}
      {members.length === 0 ? (
        <p className="muted">Nobody holds this role here.</p>
      ) : (
        <ul className="work-list">
          {members.map((x) => (
            <li key={x.kind + x.id}>
              <strong>{x.name || x.id}</strong>
              <span className="work-summary work-muted">
                {x.kind === "group" ? "Group" : "Person"}
              </span>
              <button
                type="button"
                aria-label={`Remove ${x.name || x.id}`}
                onClick={() => setMembers(members.filter((y) => y !== x))}
              >
                Remove
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="work-form">
        {add("user", who.people)}
        {who.groups.length > 0 && add("group", who.groups)}
      </div>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          className="primary"
          onClick={async () => {
            setError("");
            try {
              onSaved(
                await api<ProjectRole[]>(path, "PUT", {
                  members,
                  was: role.members,
                }),
              );
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          Save People
        </Button>
      </div>
    </Modal>
  );
}

/** RoleSettings is the roles every project shares, for administrators. */
export function RoleSettings({ admin }: { admin: boolean }) {
  const [list, setList] = useState<Role[] | null>(null);
  const [edit, setEdit] = useState<Partial<Role> | null>(null);
  const [error, setError] = useState("");
  const load = () =>
    workApi
      .roles()
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => void load(), []);
  async function change(method: "PUT" | "POST" | "DELETE", x: Partial<Role>) {
    setError("");
    try {
      await api(
        "/work/roles" + (x.id ? "/" + x.id : ""),
        method,
        method === "DELETE"
          ? undefined
          : { name: x.name ?? "", description: x.description ?? "" },
      );
      setEdit(null);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Project Roles"
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <button type="button" onClick={() => setEdit({})}>
            Add Role
          </button>
        )
      }
    >
      <SettingScope scope="workspace" detail="in every Work project" />
      <p className="help-text">
        A role such as Developer or Tester has one name everywhere and its own
        people in each project. Give rights to roles in projects' rules or a
        shared scheme, and choose who holds them under a project's People and
        Access.
      </p>
      {!edit && <ErrorBox error={error} />}
      {list?.length === 0 && (
        <Empty title="No Roles Yet">
          Add the roles your projects have in common.
        </Empty>
      )}
      {!!list?.length && (
        <ul className="work-list">
          {list.map((x) => (
            <li key={x.id}>
              <strong>{x.name}</strong>
              <span className="work-summary work-muted">
                {x.description}
                {x.description && " · "}
                {x.projects === 1 ? "1 project" : `${x.projects} projects`}
              </span>
              {admin && (
                <>
                  <button
                    type="button"
                    aria-label={`Edit ${x.name}`}
                    onClick={() => setEdit(x)}
                  >
                    Edit
                  </button>
                  <Button
                    aria-label={`Remove ${x.name}`}
                    onClick={async () => {
                      if (
                        await confirmAction({
                          title: `Remove Role “${x.name}”?`,
                          body: "Whoever holds it in a project loses it.",
                          confirmLabel: "Remove Role",
                          danger: true,
                        })
                      )
                        await change("DELETE", x);
                    }}
                  >
                    Remove
                  </Button>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      {edit && (
        <Modal
          title={edit.id ? "Edit Role" : "Add Role"}
          onClose={() => {
            setEdit(null);
            setError("");
          }}
        >
          <div className="work-form">
            <Field label="Name" required>
              <input
                value={edit.name ?? ""}
                maxLength={60}
                onChange={(e) => setEdit({ ...edit, name: e.target.value })}
              />
            </Field>
            <Field label="Description">
              <input
                value={edit.description ?? ""}
                maxLength={500}
                onChange={(e) =>
                  setEdit({ ...edit, description: e.target.value })
                }
              />
            </Field>
          </div>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={() => setEdit(null)}>
              Cancel
            </button>
            <Button
              className="primary"
              onClick={() => change(edit.id ? "PUT" : "POST", edit)}
            >
              Save Role
            </Button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}
