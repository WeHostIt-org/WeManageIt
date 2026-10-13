import { useEffect, useState } from "react";
import { LogOut } from "lucide-react";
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
import type { Account, IdentityProvider, WorkspaceRef } from "./identityTypes";
import { ProviderDetail, ProviderList } from "./IdentityProviders";
import { Mappings } from "./IdentityMappings";
import { AccessInspector, Invitations } from "./IdentityAccessTools";
type Provider = IdentityProvider;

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

/** Identity & access: providers and their policy, users and why they have
 * access, role mappings, invitations and who can do what. */
export default function Identity() {
  const [tab, setTab] = useState(() =>
      new URLSearchParams(location.search).get("provider")
        ? "providers"
        : "users",
    ),
    [users, setUsers] = useState<Account[] | null>(null),
    [providers, setProviders] = useState<IdentityProvider[]>([]),
    [workspaces, setWorkspaces] = useState<WorkspaceRef[]>([]),
    [me, setMe] = useState(""),
    [open, setOpen] = useState(""),
    [provider, setProvider] = useState(
      () => new URLSearchParams(location.search).get("provider") ?? "",
    ),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const [u, p, self] = await Promise.all([
        api<Account[]>("/authentication/users"),
        api<IdentityProvider[]>("/authentication/providers"),
        api<{ username: string }>("/me"),
      ]);
      setUsers(u);
      setProviders(p);
      setMe(self.username);
      setError("");
    } catch (e) {
      setError(message(e));
    }
    // Workspaces are optional context: without them, workspace targets
    // are simply not offered.
    void api<WorkspaceRef[]>("/workspaces")
      .then((w) => setWorkspaces(w.map(({ id, name }) => ({ id, name }))))
      .catch(() => setWorkspaces([]));
  }
  useEffect(() => {
    void load();
    const q = new URLSearchParams(location.search);
    if (q.get("auth") === "tested")
      setNotice("Test sign-in finished. The result is under Last test.");
    if (q.get("auth") === "test-failed")
      setNotice("The test sign-in failed. The reason is under Last test.");
    if (q.get("auth"))
      history.replaceState(null, "", location.pathname + location.hash);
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
  if (provider)
    return (
      <>
        {notice && (
          <p className="success" role="status">
            {notice}
          </p>
        )}
        <ProviderDetail
          id={provider}
          providers={providers}
          workspaces={workspaces}
          onBack={() => {
            setProvider("");
            setNotice("");
          }}
          onChanged={load}
        />
      </>
    );
  return (
    <>
      <SectionTitle
        eyebrow="SECURITY & ACCESS"
        title="Identity & access"
        description="Who can sign in and how, what each person can do and why, and how provider groups map to access."
      />
      <ErrorBox error={error} />
      <Tabs
        label="Identity"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "users", label: "Users" },
          {
            id: "providers",
            label: "Providers",
            badge: providers.some((p) => (p.warnings?.length ?? 0) > 0)
              ? providers.reduce((n, p) => n + (p.warnings?.length ?? 0), 0)
              : undefined,
          },
          { id: "mappings", label: "Role mappings" },
          { id: "invitations", label: "Invitations" },
          { id: "inspector", label: "Who can access" },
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
        {tab === "providers" && (
          <ProviderList providers={providers} onOpen={setProvider} />
        )}
        {tab === "mappings" && (
          <Mappings
            providers={providers}
            workspaces={workspaces}
            currentUser={me}
            onChanged={() => void load()}
          />
        )}
        {tab === "invitations" && (
          <Invitations providers={providers} workspaces={workspaces} />
        )}
        {tab === "inspector" && (
          <AccessInspector workspaces={workspaces} onOpenUser={setOpen} />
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
