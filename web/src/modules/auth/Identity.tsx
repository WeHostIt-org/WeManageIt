import { useEffect, useState, type FormEvent } from "react";
import { LogOut, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, SectionTitle } from "../../components/ui";
import {
  Ago,
  Breadcrumbs,
  Facts,
  Panel,
  Status,
  Tabs,
  type Tone,
} from "../../components/workspace";

type Account = { id: string; username: string; role: string; status: string };
type Provider = {
  id: string;
  name: string;
  kind: string;
  enabled: boolean;
  directory: { groups?: string };
};
type Mapping = {
  id: string;
  providerId: string;
  provider: string;
  group: string;
  role: string;
  allowAdmin: boolean;
  note: string;
  createdBy: string;
  createdAt: string;
};
type Decision = {
  role: string;
  source: string;
  changed: boolean;
  reason: string;
};
type Affected = {
  userId: string;
  username: string;
  groups: string[];
  before: string;
  decision: Decision;
};
type Simulation = {
  subject: { matched: Mapping[]; role: string };
  affected: Affected[];
  unread: number;
};
export type Session = {
  id: string;
  createdAt: string;
  lastSeen: string;
  expiresAt: string;
  userAgent: string;
  address: string;
  method: string;
  current: boolean;
};
type Operation = {
  method: string;
  path: string;
  title: string;
  access: string;
};
type Access = {
  id: string;
  username: string;
  role: string;
  roleSource: string;
  status: string;
  explanation: string[];
  identities: {
    providerId: string;
    provider: string;
    kind: string;
    groups: string[];
    groupsAt: string | null;
    lastLogin: string | null;
    matched: string[];
  }[];
  workspaces: { id: string; name: string; role: string; via: string }[];
  sessions: Session[];
  apiKeys: {
    name: string;
    role: string;
    expiresAt: string;
    lastUsed: string | null;
  }[];
  totp: boolean;
  passkeys: number;
  allowed: number;
  denied: Operation[];
};

const roles = ["viewer", "operator", "admin"];
const article = (word: string) => (/^[aeiou]/i.test(word) ? "an" : "a");
const statusTone: Record<string, Tone> = {
  active: "good",
  pending: "warn",
  disabled: "neutral",
};

// source says in words where a role comes from.
function source(s: string, providers: Provider[]) {
  if (s === "manual") return "Set by an administrator";
  if (s === "default") return "Default for new accounts";
  if (s.startsWith("provider:")) {
    const p = providers.find((x) => x.id === s.slice(9));
    return "Role mappings of " + (p?.name ?? "a removed provider");
  }
  return s;
}

// browser shortens a user agent to its browser and platform.
export function browser(agent: string) {
  if (!agent) return "Unknown browser";
  const name = /Edg\//.test(agent)
    ? "Edge"
    : /Firefox\//.test(agent)
      ? "Firefox"
      : /Chrome\//.test(agent)
        ? "Chrome"
        : /Safari\//.test(agent)
          ? "Safari"
          : "Browser";
  const os = /Windows/.test(agent)
    ? "Windows"
    : /Mac OS X/.test(agent)
      ? "macOS"
      : /Android/.test(agent)
        ? "Android"
        : /iPhone|iPad/.test(agent)
          ? "iOS"
          : /Linux/.test(agent)
            ? "Linux"
            : "";
  return os ? `${name} on ${os}` : name;
}

/** Identity & access: users and why they have access, and role mappings. */
export default function Identity() {
  const [tab, setTab] = useState("users"),
    [users, setUsers] = useState<Account[] | null>(null),
    [providers, setProviders] = useState<Provider[]>([]),
    [open, setOpen] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const [u, p] = await Promise.all([
        api<Account[]>("/authentication/users"),
        api<Provider[]>("/authentication/providers"),
      ]);
      setUsers(u);
      setProviders(p);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  if (open)
    return (
      <UserAccess
        id={open}
        providers={providers}
        onBack={() => {
          setOpen("");
          void load();
        }}
      />
    );
  return (
    <>
      <SectionTitle
        eyebrow="SECURITY & ACCESS"
        title="Identity & access"
        description="Who can sign in, what each person can do and why, and how provider groups map to roles."
      />
      <ErrorBox error={error} />
      <Tabs
        label="Identity"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "users", label: "Users" },
          { id: "mappings", label: "Role mappings" },
        ]}
      >
        {tab === "users" && (
          <Panel
            title="Users"
            meta={users ? `${users.length} accounts` : ""}
            flush
          >
            {!users ? (
              <p className="panel-note">Loading…</p>
            ) : (
              <div className="table-scroll">
                <table>
                  <caption className="sr-only">Accounts</caption>
                  <thead>
                    <tr>
                      <th scope="col">User</th>
                      <th scope="col">Role</th>
                      <th scope="col">Status</th>
                      <th scope="col">
                        <span className="sr-only">Open</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {users.map((u) => (
                      <tr key={u.id}>
                        <th scope="row">{u.username}</th>
                        <td>{u.role}</td>
                        <td>
                          <Status tone={statusTone[u.status] ?? "unknown"}>
                            {u.status}
                          </Status>
                        </td>
                        <td>
                          <button
                            type="button"
                            className="text-button"
                            onClick={() => setOpen(u.id)}
                          >
                            Why {u.username} has access
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
        )}
        {tab === "mappings" && (
          <Mappings providers={providers} onChanged={() => void load()} />
        )}
      </Tabs>
    </>
  );
}

function UserAccess({
  id,
  providers,
  onBack,
}: {
  id: string;
  providers: Provider[];
  onBack: () => void;
}) {
  const [a, setA] = useState<Access | null>(null),
    [role, setRole] = useState(""),
    [confirm, setConfirm] = useState<"role" | "sessions" | null>(null),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const x = await api<Access>(`/authentication/users/${id}/access`);
      setA(x);
      setRole(x.role);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [id]);
  async function act(work: () => Promise<string>) {
    setBusy(true);
    try {
      setNotice(await work());
      setConfirm(null);
      await load();
    } catch (e) {
      setError(message(e));
      setConfirm(null);
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <Breadcrumbs
        items={[
          { label: "Security & access" },
          { label: "Identity & access", onClick: onBack },
          { label: a?.username ?? "User" },
        ]}
      />
      <ErrorBox error={error} />
      {!a ? (
        <p>Loading…</p>
      ) : (
        <div className="identity-detail">
          <header className="resource-head">
            <div className="resource-head-row">
              <div className="resource-identity">
                <div className="resource-title">
                  <h1>{a.username}</h1>
                  <span className="kind-tag">{a.role}</span>
                </div>
                <p className="resource-meta">
                  <Status tone={statusTone[a.status] ?? "unknown"}>
                    {a.status}
                  </Status>{" "}
                  · {source(a.roleSource, providers)}
                </p>
              </div>
            </div>
          </header>
          {notice && (
            <p className="success" role="status">
              {notice}
            </p>
          )}
          <Panel title="Why this access">
            <ul className="identity-why">
              {a.explanation.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
            <form
              className="inline-form"
              onSubmit={(e) => {
                e.preventDefault();
                setConfirm("role");
              }}
            >
              <Field
                label="Role"
                hint="Setting it by hand makes it manual: role mappings never lower it."
              >
                <select value={role} onChange={(e) => setRole(e.target.value)}>
                  {roles.map((r) => (
                    <option key={r}>{r}</option>
                  ))}
                </select>
              </Field>
              <button disabled={busy || role === a.role}>Change role</button>
            </form>
          </Panel>
          <div className="identity-columns">
            <Panel title="Sign-in identities" meta={`${a.identities.length}`}>
              {a.identities.length === 0 ? (
                <p className="muted">
                  Local account only: no provider identity is linked.
                </p>
              ) : (
                a.identities.map((i) => (
                  <div key={i.providerId} className="identity-link">
                    <Facts
                      items={[
                        ["Provider", `${i.provider} (${i.kind})`],
                        [
                          "Last sign-in",
                          i.lastLogin ? (
                            <Ago at={i.lastLogin} />
                          ) : (
                            "Not recorded"
                          ),
                        ],
                        [
                          "Groups reported",
                          i.groupsAt ? <Ago at={i.groupsAt} /> : "Not read yet",
                        ],
                        [
                          "Mapped",
                          i.matched.length
                            ? i.matched.join("; ")
                            : "No rule matches",
                        ],
                      ]}
                    />
                    {i.groups.length > 0 && (
                      <ul
                        className="chip-list"
                        aria-label={`Groups from ${i.provider}`}
                      >
                        {i.groups.map((g) => (
                          <li key={g}>
                            <code>{g}</code>
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                ))
              )}
            </Panel>
            <Panel
              title="Automation workspaces"
              meta={`${a.workspaces.length}`}
            >
              {a.workspaces.length === 0 ? (
                <p className="muted">No workspace memberships.</p>
              ) : (
                <ul className="identity-list">
                  {a.workspaces.map((w) => (
                    <li key={w.id + w.via}>
                      <strong>{w.name}</strong> {w.role}
                      <small className="muted"> · {w.via}</small>
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
          </div>
          <Panel
            title="Sessions"
            flush
            meta={`${a.sessions.length} signed in`}
            action={
              a.sessions.length > 0 ? (
                <button type="button" onClick={() => setConfirm("sessions")}>
                  <LogOut size={16} aria-hidden="true" />
                  Sign out everywhere
                </button>
              ) : undefined
            }
          >
            <SessionList sessions={a.sessions} />
          </Panel>
          <div className="identity-columns">
            <Panel title="Credentials">
              <Facts
                items={[
                  ["Authenticator app", a.totp ? "Enrolled" : "Not enrolled"],
                  ["Passkeys", String(a.passkeys)],
                  ["Active API keys", String(a.apiKeys.length)],
                ]}
              />
              {a.apiKeys.length > 0 && (
                <ul className="identity-list">
                  {a.apiKeys.map((k) => (
                    <li key={k.name}>
                      <strong>{k.name}</strong> {k.role} · expires{" "}
                      <Ago at={k.expiresAt} />
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
            <Panel
              title="What the role cannot do"
              meta={`${a.allowed} operations allowed, ${a.denied.length} not`}
            >
              {a.denied.length === 0 ? (
                <p className="muted">Every API operation is allowed.</p>
              ) : (
                <details>
                  <summary>
                    {a.denied.length} operations need a higher role
                  </summary>
                  <ul className="identity-list">
                    {a.denied.slice(0, 200).map((o) => (
                      <li key={o.method + o.path}>
                        {o.title}{" "}
                        <small className="muted">
                          {o.method} {o.path} · {o.access}
                        </small>
                      </li>
                    ))}
                  </ul>
                </details>
              )}
            </Panel>
          </div>
        </div>
      )}
      {confirm && a && (
        <Modal
          title={
            confirm === "role"
              ? `Make ${a.username} ${article(role)} ${role}?`
              : `Sign ${a.username} out everywhere?`
          }
          onClose={() => setConfirm(null)}
        >
          <p>
            {confirm === "role"
              ? `The role takes effect on their next request and becomes manual. API keys above ${role} are lowered to it.`
              : "Every browser session ends now, except your own. API keys keep working; remove them separately."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(null)}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  if (confirm === "role") {
                    await api(`/authentication/users/${id}/role`, "PUT", {
                      role,
                    });
                    return `${a.username} is now ${article(role)} ${role}.`;
                  }
                  const r = await api<{ revoked: number }>(
                    `/authentication/users/${id}/sessions`,
                    "DELETE",
                  );
                  return `Signed out ${r.revoked} session${r.revoked === 1 ? "" : "s"}.`;
                })
              }
            >
              {confirm === "role" ? "Change role" : "Sign out everywhere"}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

export function SessionList({
  sessions,
  onRevoke,
}: {
  sessions: Session[];
  onRevoke?: (s: Session) => void;
}) {
  if (sessions.length === 0) return <p className="panel-note">No sessions.</p>;
  return (
    <div className="table-scroll">
      <table>
        <caption className="sr-only">Sessions</caption>
        <thead>
          <tr>
            <th scope="col">Browser</th>
            <th scope="col">Signed in</th>
            <th scope="col">Last active</th>
            <th scope="col">Address</th>
            {onRevoke && (
              <th scope="col">
                <span className="sr-only">Sign out</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {sessions.map((s) => (
            <tr key={s.id}>
              <th scope="row">
                {browser(s.userAgent)}
                {s.current && <span className="kind-tag">This browser</span>}
              </th>
              <td>
                <Ago at={s.createdAt} />
                <small className="muted session-method">
                  {s.method || "Unknown"}
                </small>
              </td>
              <td>
                <Ago at={s.lastSeen} />
              </td>
              <td>{s.address || "Unknown"}</td>
              {onRevoke && (
                <td>
                  {!s.current && (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => onRevoke(s)}
                    >
                      Sign out
                    </button>
                  )}
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Mappings({
  providers,
  onChanged,
}: {
  providers: Provider[];
  onChanged: () => void;
}) {
  const ready = providers.filter((p) => p.kind !== "github");
  const [providerId, setProviderId] = useState(ready[0]?.id ?? ""),
    [rules, setRules] = useState<Mapping[]>([]),
    [form, setForm] = useState({
      group: "",
      role: "operator",
      allowAdmin: false,
      note: "",
    }),
    [groups, setGroups] = useState(""),
    [sim, setSim] = useState<Simulation | null>(null),
    [applied, setApplied] = useState<Affected[] | null>(null),
    [removing, setRemoving] = useState<Mapping | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const provider = providers.find((p) => p.id === providerId);
  async function load() {
    if (!providerId) return;
    try {
      setRules(
        await api<Mapping[]>("/authentication/mappings?provider=" + providerId),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setSim(null);
    setApplied(null);
    void load();
  }, [providerId]);
  async function act(work: () => Promise<void>) {
    setBusy(true);
    try {
      await work();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const simulate = () =>
    act(async () => {
      setApplied(null);
      setSim(
        await api<Simulation>("/authentication/mappings/simulate", "POST", {
          providerId,
          groups: groups
            .split("\n")
            .map((g) => g.trim())
            .filter(Boolean),
        }),
      );
    });
  function add(e: FormEvent) {
    e.preventDefault();
    void act(async () => {
      await api("/authentication/mappings", "POST", {
        providerId,
        ...form,
        allowAdmin: form.role === "admin" && form.allowAdmin,
      });
      setForm({ group: "", role: "operator", allowAdmin: false, note: "" });
      setSim(null);
      await load();
      onChanged();
    });
  }
  const confirmRemove = removing && (
    <Modal
      title={`Remove the rule for ${removing.group}?`}
      onClose={() => setRemoving(null)}
    >
      <p>
        Roles this rule granted are removed at each user's next sign-in or
        directory sync, or when you apply the rules. Roles set by hand stay.
      </p>
      <div className="form-actions">
        <button type="button" onClick={() => setRemoving(null)}>
          Cancel
        </button>
        <button
          className="danger"
          disabled={busy}
          onClick={() =>
            void act(async () => {
              await api("/authentication/mappings/" + removing.id, "DELETE");
              setRemoving(null);
              setSim(null);
              await load();
            })
          }
        >
          Remove rule
        </button>
      </div>
    </Modal>
  );
  if (ready.length === 0)
    return (
      <Panel title="Role mappings">
        <p className="muted">
          Add an OIDC, Google, LDAP or Active Directory provider in Security
          first. GitHub sign-in does not report groups.
        </p>
      </Panel>
    );
  return (
    <div className="identity-mappings">
      {confirmRemove}
      <ErrorBox error={error} />
      <Field label="Provider">
        <select
          value={providerId}
          onChange={(e) => setProviderId(e.target.value)}
        >
          {ready.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
      </Field>
      {!provider?.directory.groups ? (
        <p className="notice" role="status">
          {provider?.name} does not report groups yet. Set its groups claim
          (OIDC) or group attribute (directory) in Security, then add rules
          here.
        </p>
      ) : (
        <p className="muted">
          Groups come from the <code>{provider.directory.groups}</code>{" "}
          {provider.kind === "ldap" || provider.kind === "ad"
            ? "attribute"
            : "claim"}
          . Rules match the exact value, so use stable identifiers rather than
          display names. A rule changes only roles it granted and never lowers
          one set by hand. Rules apply at each sign-in and directory sync.
        </p>
      )}
      <Panel title="Rules" meta={`${rules.length}`} flush>
        {rules.length === 0 ? (
          <p className="panel-note">
            No rules: {provider?.name} grants no roles.
          </p>
        ) : (
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Role mappings</caption>
              <thead>
                <tr>
                  <th scope="col">Group</th>
                  <th scope="col">Role</th>
                  <th scope="col">Added</th>
                  <th scope="col">
                    <span className="sr-only">Remove</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rules.map((r) => (
                  <tr key={r.id}>
                    <th scope="row">
                      <code>{r.group}</code>
                      {r.note && <small className="muted"> · {r.note}</small>}
                    </th>
                    <td>{r.role}</td>
                    <td>
                      {r.createdBy}, <Ago at={r.createdAt} />
                    </td>
                    <td>
                      <button
                        type="button"
                        disabled={busy}
                        aria-label={`Remove the rule for ${r.group}`}
                        onClick={() => setRemoving(r)}
                      >
                        <Trash2 size={16} aria-hidden="true" />
                        Remove
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {provider?.directory.groups && (
        <Panel title="Add a rule">
          <form className="identity-rule" onSubmit={add}>
            <Field
              label="Group identifier"
              hint="The exact value the provider reports, such as a group ID or DN."
            >
              <input
                value={form.group}
                maxLength={512}
                required
                onChange={(e) => setForm({ ...form, group: e.target.value })}
              />
            </Field>
            <Field label="Role">
              <select
                value={form.role}
                onChange={(e) => setForm({ ...form, role: e.target.value })}
              >
                {roles.map((r) => (
                  <option key={r}>{r}</option>
                ))}
              </select>
            </Field>
            <Field label="Note (optional)">
              <input
                value={form.note}
                maxLength={500}
                onChange={(e) => setForm({ ...form, note: e.target.value })}
              />
            </Field>
            {form.role === "admin" && (
              <label className="check identity-admin">
                <input
                  type="checkbox"
                  checked={form.allowAdmin}
                  onChange={(e) =>
                    setForm({ ...form, allowAdmin: e.target.checked })
                  }
                />
                Members of this group become administrators, with full control
                of every server and secret
              </label>
            )}
            <button
              disabled={busy || (form.role === "admin" && !form.allowAdmin)}
            >
              <Plus size={16} aria-hidden="true" />
              Add rule
            </button>
          </form>
        </Panel>
      )}
      <Panel title="Test and apply">
        <div className="identity-sim">
          <Field
            label="Test groups"
            hint="One group per line, as the provider would report them."
          >
            <textarea
              rows={3}
              value={groups}
              onChange={(e) => setGroups(e.target.value)}
            />
          </Field>
          <div className="button-row">
            <button
              type="button"
              disabled={busy}
              onClick={() => void simulate()}
            >
              Test the rules
            </button>
          </div>
          {sim && (
            <div className="identity-result" role="status">
              <p>
                {sim.subject.role ? (
                  <Status tone="good">
                    Grants {sim.subject.role} through{" "}
                    {sim.subject.matched.map((m) => m.group).join(", ")}
                  </Status>
                ) : (
                  <Status tone="neutral">No rule matches these groups</Status>
                )}
              </p>
              <p>
                {sim.affected.length === 0
                  ? "Applying the rules now changes no one's role."
                  : `Applying the rules now changes ${sim.affected.length} user${sim.affected.length === 1 ? "" : "s"}:`}
                {sim.unread > 0 &&
                  ` ${sim.unread} linked user${sim.unread === 1 ? " has" : "s have"} no recorded groups and will be evaluated at their next sign-in.`}
              </p>
              {sim.affected.length > 0 && (
                <>
                  <ul className="identity-list">
                    {sim.affected.map((x) => (
                      <li key={x.userId}>
                        <strong>{x.username}</strong> {x.before} →{" "}
                        {x.decision.role}
                        <small className="muted"> · {x.decision.reason}</small>
                      </li>
                    ))}
                  </ul>
                  <button
                    type="button"
                    className="primary"
                    disabled={busy}
                    onClick={() =>
                      void act(async () => {
                        setApplied(
                          await api<Affected[]>(
                            `/authentication/providers/${providerId}/reconcile`,
                            "POST",
                          ),
                        );
                        setSim(null);
                        onChanged();
                      })
                    }
                  >
                    Apply to {sim.affected.length} user
                    {sim.affected.length === 1 ? "" : "s"}
                  </button>
                </>
              )}
            </div>
          )}
          {applied && (
            <p className="success" role="status">
              {applied.length === 0
                ? "No roles changed."
                : `Changed ${applied
                    .map((x) => `${x.username} to ${x.decision.role}`)
                    .join(", ")}.`}
            </p>
          )}
        </div>
      </Panel>
    </div>
  );
}
