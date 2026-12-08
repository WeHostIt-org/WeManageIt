import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { Boxes } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { ErrorBox, Field, LiveNotice, TableWrap } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";

type Member = { userId: string; username?: string; role: string };
type Workspace = {
  id: string;
  name: string;
  color: string;
  trashDays: number;
  default: boolean;
  items: number;
  members: number;
  admins: number;
};
type Instance = {
  superAdmin: boolean;
  workspaces: Workspace[];
  defaults: {
    color: string;
    trashDays: number;
    members: Member[];
    version: number;
  };
};
const colors = [
  "",
  "cyan",
  "magenta",
  "green",
  "amber",
  "blue",
  "violet",
  "red",
  "gray",
];
const roles = ["viewer", "operator", "developer", "admin"];
const roleLabel = (r: string) =>
  r === "admin" ? "Workspace admin" : r[0].toUpperCase() + r.slice(1);
const colorLabel = (c: string) =>
  c ? c[0].toUpperCase() + c.slice(1) : "None";

// InstanceWorkspaces shows every workspace's settings in one table, lets
// super administrators change many at once, and sets the defaults new
// workspaces start with.
export function InstanceWorkspaces() {
  const [inst, setInst] = useState<Instance | null>(null),
    [people, setPeople] = useState<User[]>([]),
    [selected, setSelected] = useState<string[]>([]),
    [change, setChange] = useState<"trashDays" | "color" | "add" | "remove">(
      "trashDays",
    ),
    [days, setDays] = useState(30),
    [color, setColor] = useState(""),
    [person, setPerson] = useState(""),
    [role, setRole] = useState("viewer"),
    [defaults, setDefaults] = useState<Instance["defaults"] | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  function show(v: Instance) {
    setInst(v);
    setDefaults(v.defaults);
  }
  const load = () => api<Instance>("/instance/workspaces").then(show);
  const live = useSettingsCard(
    "workspaces",
    ["api:/instance/workspace*", "api:/workspaces"],
    load,
    !!inst &&
      !!defaults &&
      JSON.stringify(defaults) !== JSON.stringify(inst.defaults),
  );
  useEffect(() => {
    load().catch((e) => setError(message(e)));
    void api<User[]>("/users")
      .then((list) => setPeople(list.filter((u) => u.role !== "admin")))
      .catch(() => {});
  }, []);
  if (!inst || !defaults)
    return (
      <section className="panel" aria-label="Workspaces across the instance">
        <h3>
          <Boxes size={20} />
          Workspaces Across the Instance
        </h3>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" kind="card" />
        )}
      </section>
    );
  const sup = inst.superAdmin;
  async function act(fn: () => Promise<Instance>, done: string) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      show(await fn());
      setNotice(done);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function apply() {
    const body: Record<string, unknown> = { ids: selected };
    if (change === "trashDays") body.trashDays = days;
    if (change === "color") body.color = color;
    if (change === "add") body.addMembers = [{ userId: person, role }];
    if (change === "remove") body.removeMembers = [person];
    void act(
      async () =>
        (
          await api<{ changed: number; instance: Instance }>(
            "/instance/workspaces",
            "PUT",
            body,
          )
        ).instance,
      `Changed ${selected.length} workspace${selected.length === 1 ? "" : "s"}.`,
    );
  }
  const all = selected.length === inst.workspaces.length;
  const ready =
    selected.length > 0 &&
    (change === "trashDays" || change === "color" || person !== "");
  return (
    <section
      className="panel instance-workspaces"
      aria-label="Workspaces across the instance"
    >
      <h3>
        <Boxes size={20} />
        Workspaces Across the Instance
      </h3>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <HelpTip doc="settings.workspaces" className="muted">
        Super administrators change settings for many workspaces at once and
        choose what new workspaces start with.
      </HelpTip>
      {!sup && (
        <p>
          <Status tone="neutral">
            Read only: only super administrators change these
          </Status>
        </p>
      )}
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <TableWrap>
        <table aria-label="Workspaces">
          <thead>
            <tr>
              {sup && (
                <th scope="col">
                  <input
                    type="checkbox"
                    aria-label="Select every workspace"
                    checked={all}
                    onChange={() =>
                      setSelected(all ? [] : inst.workspaces.map((w) => w.id))
                    }
                  />
                </th>
              )}
              <th scope="col">Workspace</th>
              <th scope="col">Colour</th>
              <th scope="col" className="num">
                Trash kept
              </th>
              <th scope="col" className="num">
                Items
              </th>
              <th scope="col" className="num">
                Members
              </th>
            </tr>
          </thead>
          <tbody>
            {inst.workspaces.map((w) => (
              <tr key={w.id}>
                {sup && (
                  <td>
                    <input
                      type="checkbox"
                      aria-label={"Select " + w.name}
                      checked={selected.includes(w.id)}
                      onChange={(e) =>
                        setSelected(
                          e.target.checked
                            ? [...selected, w.id]
                            : selected.filter((s) => s !== w.id),
                        )
                      }
                    />
                  </td>
                )}
                <th scope="row">
                  {w.name}
                  {w.default && <small>Default workspace</small>}
                </th>
                <td>{colorLabel(w.color)}</td>
                <td className="num">{w.trashDays} days</td>
                <td className="num">{w.items}</td>
                <td className="num">
                  {w.members}
                  {w.admins > 0 && <small>{w.admins} workspace admins</small>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {sup && (
        <div className="instance-bulk" aria-label="Change selected workspaces">
          <Field label={`Change ${selected.length} selected`}>
            <select
              value={change}
              onChange={(e) => setChange(e.target.value as typeof change)}
            >
              <option value="trashDays">Trash retention</option>
              <option value="color">Colour</option>
              <option value="add">Add a member, or change their role</option>
              <option value="remove">Remove a member</option>
            </select>
          </Field>
          {change === "trashDays" && (
            <Field label="Keep deleted items (days)">
              <input
                type="number"
                min={1}
                max={365}
                value={days}
                onChange={(e) => setDays(Number(e.target.value))}
              />
            </Field>
          )}
          {change === "color" && (
            <Field label="Colour">
              <select value={color} onChange={(e) => setColor(e.target.value)}>
                {colors.map((c) => (
                  <option key={c} value={c}>
                    {colorLabel(c)}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {(change === "add" || change === "remove") && (
            <Field label="Person">
              <select
                value={person}
                onChange={(e) => setPerson(e.target.value)}
              >
                <option value="">Choose someone</option>
                {people.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.username}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {change === "add" && (
            <Field label="Role">
              <select value={role} onChange={(e) => setRole(e.target.value)}>
                {roles.map((r) => (
                  <option key={r} value={r}>
                    {roleLabel(r)}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <button type="button" disabled={busy || !ready} onClick={apply}>
            Apply to {selected.length} Workspace
            {selected.length === 1 ? "" : "s"}
          </button>
        </div>
      )}
      <form
        className="instance-defaults"
        aria-label="Defaults for new workspaces"
        onSubmit={(e) => {
          e.preventDefault();
          void act(
            () =>
              api<Instance>("/instance/workspace-defaults", "PUT", {
                color: defaults.color,
                trashDays: defaults.trashDays,
                members: defaults.members.map((m) => ({
                  userId: m.userId,
                  role: m.role,
                })),
                version: defaults.version,
              }),
            "New workspaces start with these settings.",
          );
        }}
      >
        <h4>New Workspaces Start With</h4>
        <div className="form-grid">
          <Field label="Colour">
            <select
              value={defaults.color}
              disabled={!sup}
              onChange={(e) =>
                setDefaults({ ...defaults, color: e.target.value })
              }
            >
              {colors.map((c) => (
                <option key={c} value={c}>
                  {colorLabel(c)}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Keep deleted items (days)">
            <input
              type="number"
              min={1}
              max={365}
              disabled={!sup}
              value={defaults.trashDays}
              onChange={(e) =>
                setDefaults({ ...defaults, trashDays: Number(e.target.value) })
              }
            />
          </Field>
        </div>
        <p className="muted small">
          Members every new workspace gets (administrators have every workspace
          already):
        </p>
        {defaults.members.length === 0 ? (
          <p className="muted">None.</p>
        ) : (
          <ul className="plain-list">
            {defaults.members.map((m) => (
              <li key={m.userId}>
                {m.username ??
                  people.find((p) => p.id === m.userId)?.username ??
                  m.userId}{" "}
                · {roleLabel(m.role)}
                {sup && (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() =>
                      setDefaults({
                        ...defaults,
                        members: defaults.members.filter(
                          (x) => x.userId !== m.userId,
                        ),
                      })
                    }
                  >
                    Remove
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
        {sup && (
          <div className="instance-bulk">
            <Field label="Add a default member">
              <select
                value={person}
                onChange={(e) => setPerson(e.target.value)}
              >
                <option value="">Choose someone</option>
                {people
                  .filter(
                    (p) => !defaults.members.some((m) => m.userId === p.id),
                  )
                  .map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.username}
                    </option>
                  ))}
              </select>
            </Field>
            <Field label="Role">
              <select value={role} onChange={(e) => setRole(e.target.value)}>
                {roles.map((r) => (
                  <option key={r} value={r}>
                    {roleLabel(r)}
                  </option>
                ))}
              </select>
            </Field>
            <button
              type="button"
              disabled={!person}
              onClick={() => {
                setDefaults({
                  ...defaults,
                  members: [...defaults.members, { userId: person, role }],
                });
                setPerson("");
              }}
            >
              Add
            </button>
          </div>
        )}
        {sup && (
          <div className="button-row">
            <button type="submit" disabled={busy}>
              Save Defaults
            </button>
          </div>
        )}
      </form>
    </section>
  );
}
