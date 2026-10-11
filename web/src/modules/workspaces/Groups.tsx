import { useEffect, useState, type FormEvent } from "react";
import { Plus, Users } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import type { Member } from "./shared";

type Group = {
  id: string;
  name: string;
  description: string;
  members: { id: string; username: string }[];
  version: number;
};

// Groups are named sets of a workspace's members; approvals can be
// limited to a group.
export default function Groups({
  workspaceId,
  manage,
  members,
}: {
  workspaceId: string;
  manage: boolean;
  members: Member[];
}) {
  const base = `/workspaces/${workspaceId}/groups`;
  const [groups, setGroups] = useState<Group[]>([]),
    [editing, setEditing] = useState<Group | null | undefined>(undefined),
    [name, setName] = useState(""),
    [description, setDescription] = useState(""),
    [chosen, setChosen] = useState<string[]>([]),
    [error, setError] = useState("");
  const load = () =>
    api<Group[]>(base)
      .then(setGroups)
      .catch((e) => setError(message(e)));
  useEffect(() => void load(), [workspaceId]);
  function open(g: Group | null) {
    setEditing(g);
    setName(g?.name ?? "");
    setDescription(g?.description ?? "");
    setChosen(g?.members.map((m) => m.id) ?? []);
    setError("");
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(
        base + (editing ? "/" + editing.id : ""),
        editing ? "PUT" : "POST",
        {
          name,
          description,
          members: chosen,
          version: editing?.version ?? 0,
        },
      );
      setEditing(undefined);
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel" aria-label="Groups">
      <div className="panel-heading">
        <h3>
          <Users size={17} /> Groups
        </h3>
        {manage && (
          <button
            type="button"
            className="text-button"
            onClick={() => open(null)}
          >
            <Plus size={16} /> New group
          </button>
        )}
      </div>
      <p className="muted">
        Approvals in workflows and Flows can be limited to a group's members.
      </p>
      {editing === undefined && <ErrorBox error={error} />}
      {groups.length === 0 ? (
        <p className="muted">No groups yet.</p>
      ) : (
        <ul className="plain-list" aria-label="Workspace groups">
          {groups.map((g) => (
            <li key={g.id}>
              <span>
                <strong>{g.name}</strong> ·{" "}
                {g.members.map((m) => m.username).join(", ") || "no members"}
                {g.description ? ` · ${g.description}` : ""}
              </span>
              {manage && (
                <span>
                  <button type="button" onClick={() => open(g)}>
                    Edit
                  </button>{" "}
                  <button
                    type="button"
                    onClick={() =>
                      void api(`${base}/${g.id}`, "DELETE", {
                        version: g.version,
                      })
                        .then(load)
                        .catch((e) => setError(message(e)))
                    }
                  >
                    Delete
                  </button>
                </span>
              )}
            </li>
          ))}
        </ul>
      )}
      {editing !== undefined && (
        <Modal
          title={editing ? "Edit group" : "New group"}
          onClose={() => setEditing(undefined)}
        >
          <form onSubmit={save}>
            <ErrorBox error={error} />
            <Field label="Group name">
              <input
                required
                maxLength={80}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field label="Description">
              <input
                maxLength={500}
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </Field>
            <fieldset className="scope-list">
              <legend>Members</legend>
              {members.length === 0 && (
                <p className="muted">Invite members to the workspace first.</p>
              )}
              {members.map((m) => (
                <label key={m.userId} className="check">
                  <input
                    type="checkbox"
                    checked={chosen.includes(m.userId)}
                    onChange={(e) =>
                      setChosen(
                        e.target.checked
                          ? [...chosen, m.userId]
                          : chosen.filter((x) => x !== m.userId),
                      )
                    }
                  />{" "}
                  {m.username}
                </label>
              ))}
            </fieldset>
            <div className="form-actions">
              <button type="button" onClick={() => setEditing(undefined)}>
                Cancel
              </button>
              <button className="primary">Save group</button>
            </div>
          </form>
        </Modal>
      )}
    </section>
  );
}
