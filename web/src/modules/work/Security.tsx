// Security levels (docs/WORK.md): who may see an issue beyond its project's
// rights. The settings section, and the field that sets an issue's level.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import ActionGroup from "../../components/ActionGroup";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { ProjectScope } from "./ProjectScope";
import {
  can,
  workApi,
  type Principals,
  type Project,
  type SecurityLevel,
  type SecurityMember,
} from "./model";

const pathOf = (project: string) =>
  `/work/projects/${encodeURIComponent(project)}/security-levels`;

/** SecurityField chooses an issue's security level. It shows only where
 * the project has a level the person may choose, or the issue has one. */
export function SecurityField({
  project,
  value,
  current,
  creating,
  onChange,
}: {
  project: string;
  value: string;
  /** The level the issue has now, which may no longer be offered. */
  current?: { id: string; name: string };
  creating?: boolean;
  onChange: (id: string) => void;
}) {
  const [levels, setLevels] = useState<SecurityLevel[]>([]);
  useEffect(() => {
    if (!project) return;
    api<SecurityLevel[]>(pathOf(project))
      .then((l) => setLevels(l.filter((x) => x.usable)))
      .catch(() => setLevels([]));
  }, [project]);
  if (levels.length === 0 && !current?.id) return null;
  return (
    <Field
      label="Security Level"
      hint="Only the people in a level see the issue, with its reporter and assignee."
    >
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {creating && <option value="">Project Default</option>}
        <option value={creating ? "none" : ""}>None</option>
        {current?.id && !levels.some((l) => l.id === current.id) && (
          <option value={current.id}>{current.name}</option>
        )}
        {levels.map((l) => (
          <option key={l.id} value={l.id}>
            {l.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

/** SecurityLevels is the Security Levels section of Project Settings. */
export function SecurityLevels({ project }: { project: Project }) {
  const [list, setList] = useState<SecurityLevel[] | null>(null);
  const [editing, setEditing] = useState<SecurityLevel | "new" | null>(null);
  const [error, setError] = useState("");
  const admin = can(project, "administer");
  const load = () =>
    api<SecurityLevel[]>(pathOf(project.key))
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [project.key]);
  async function save(l: SecurityLevel, change: Partial<SecurityLevel>) {
    setError("");
    try {
      const next = { ...l, ...change };
      await api("/work/security-levels/" + l.id, "PUT", {
        name: next.name,
        description: next.description,
        members: next.members,
        default: next.default,
        archived: next.archived,
        version: next.version,
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Security Levels"
      meta={list ? String(list.length) : undefined}
      action={
        admin && (
          <Button onClick={() => setEditing("new")}>Add Security Level</Button>
        )
      }
    >
      <ProjectScope project={project} />
      <p className="help-text">
        An issue with a level is seen only by the level's people and groups, its
        reporter and assignee, the project lead and administrators. Sprint
        totals and capacity still count it.
      </p>
      {!list && !error && (
        <LoadingPlaceholder label="Loading security levels" />
      )}
      {list?.length === 0 && (
        <p className="muted">
          No security levels: everyone who may browse the project sees all its
          issues.
        </p>
      )}
      {list && list.length > 0 && (
        <ul className="work-list">
          {list.map((l) => (
            <li key={l.id}>
              <span className="work-summary">
                <strong>{l.name}</strong>
                {(l.members.length > 0 || l.description) && (
                  <small className="work-sub">
                    {l.description}
                    {l.description && l.members.length > 0 && " · "}
                    {l.members.map((m) => m.name).join(", ")}
                  </small>
                )}
              </span>
              {l.default && <Badge>Default</Badge>}
              {l.archived && <Badge>Archived</Badge>}
              {admin && (
                <>
                  <span className="work-muted">
                    {l.issues} {l.issues === 1 ? "issue" : "issues"}
                  </span>
                  <ActionGroup
                    target={l.name}
                    main={[{ label: "Edit", onSelect: () => setEditing(l) }]}
                    more={[
                      {
                        label: l.default ? "Remove Default" : "Make Default",
                        disabled: l.archived,
                        onSelect: () => save(l, { default: !l.default }),
                      },
                      {
                        label: l.archived ? "Restore" : "Archive",
                        onSelect: () =>
                          save(l, { archived: !l.archived, default: false }),
                      },
                    ]}
                  />
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      <ErrorBox error={error} />
      {editing && (
        <LevelForm
          project={project.key}
          level={editing === "new" ? null : editing}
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

function LevelForm({
  project,
  level,
  onClose,
  onSaved,
}: {
  project: string;
  level: SecurityLevel | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(level?.name ?? "");
  const [description, setDescription] = useState(level?.description ?? "");
  const [members, setMembers] = useState<SecurityMember[]>(
    level?.members ?? [],
  );
  const [isDefault, setDefault] = useState(level?.default ?? false);
  const [who, setWho] = useState<Principals>({
    people: [],
    groups: [],
    roles: [],
  });
  const [error, setError] = useState("");
  useEffect(() => {
    workApi
      .principals()
      .then(setWho)
      .catch(() => {});
  }, []);
  async function save() {
    setError("");
    const body = {
      name,
      description,
      members,
      default: isDefault,
      archived: level?.archived ?? false,
      version: level?.version ?? 0,
    };
    try {
      if (level) await api("/work/security-levels/" + level.id, "PUT", body);
      else await api(pathOf(project), "POST", body);
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  const add = (value: string) => {
    const kind = value.startsWith("group:") ? "group" : "user";
    const id = value.slice(value.indexOf(":") + 1);
    const p = (kind === "group" ? who.groups : who.people).find(
      (x) => x.id === id,
    );
    if (p) setMembers([...members, { kind, id, name: p.name }]);
  };
  const free = (kind: string, id: string) =>
    !members.some((m) => m.kind === kind && m.id === id);
  return (
    <Modal
      title={level ? `Edit ${level.name}` : "Add Security Level"}
      onClose={onClose}
    >
      <Field label="Name" required>
        <input
          value={name}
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
      <Field label="Add People and Groups">
        <select value="" onChange={(e) => add(e.target.value)}>
          <option value="">Choose</option>
          <optgroup label="Groups">
            {who.groups
              .filter((g) => free("group", g.id))
              .map((g) => (
                <option key={g.id} value={"group:" + g.id}>
                  {g.name}
                </option>
              ))}
          </optgroup>
          <optgroup label="People">
            {who.people
              .filter((p) => free("user", p.id))
              .map((p) => (
                <option key={p.id} value={"user:" + p.id}>
                  {p.name}
                </option>
              ))}
          </optgroup>
        </select>
      </Field>
      {members.length === 0 ? (
        <p className="help-text">
          Nobody yet: only administrators, the project lead, and an issue's own
          reporter and assignee.
        </p>
      ) : (
        <ul className="work-list">
          {members.map((m) => (
            <li key={m.kind + m.id}>
              <span className="work-summary">
                {m.name}
                <small className="work-sub">
                  {m.kind === "group" ? "Group" : "Person"}
                </small>
              </span>
              <button
                type="button"
                aria-label={"Remove " + m.name}
                onClick={() => setMembers(members.filter((x) => x !== m))}
              >
                Remove
              </button>
            </li>
          ))}
        </ul>
      )}
      <label className="check">
        <input
          type="checkbox"
          checked={isDefault}
          disabled={level?.archived}
          onChange={(e) => setDefault(e.target.checked)}
        />
        Give New Issues This Level
      </label>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" disabled={!name.trim()} onClick={save}>
          Save Security Level
        </Button>
      </div>
    </Modal>
  );
}
