import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { LogOut } from "lucide-react";
import { api, message } from "../../lib/api";
import { currentEdition, serves, useEdition } from "../../lib/edition";
import { titleCase } from "../../lib/workspaces";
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
import { RenameUser } from "./RenameUser";
import type { IdentityProvider, WorkspaceRef } from "./identityTypes";
import {
  AllSessions,
  Elevations,
  SecurityPolicyPanel,
} from "./IdentitySecurity";
import {
  LifecycleReport,
  Reviews,
  UsersTable,
  statusTone,
  statusWords,
  type AuthUser,
} from "./IdentityLifecycle";
import { ProviderDetail, ProviderList } from "./IdentityProviders";
import { Mappings } from "./IdentityMappings";
import {
  IdentityTab,
  PersonPanels,
  useContributions,
} from "../marketplace/Contributions";
import {
  NewProvider,
  SignInSettingsPanel,
  type SignInSettings,
} from "./IdentityConnection";
import { AccessInspector, Invitations } from "./IdentityAccessTools";
import { AccessControl, UserPrivileges } from "./IdentityPermissions";
import { ConnectedApps } from "./ConnectedApps";
import { ServiceAccounts } from "./IdentityServices";
import { ScimConnectors } from "./IdentitySCIM";
import { SectionPolicies } from "../settings/Sections";
import { QuickAccessDefaults } from "../settings/QuickAccessDefaults";
import { HelpTip } from "../../components/HelpTip";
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
  amr?: string[];
  assurance?: string;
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
  roleSourceName?: string;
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
    // Administrators only: the provider's ID for the person, and whether
    // the account's state lets them release the sign-in.
    subject?: string;
    releasable: boolean;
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
  statusReason: string;
  email: string;
  owner: string;
  ownerId: string;
  createdAt: string;
  lastSeen: string | null;
  expiresAt: string | null;
  offboarded: string | null;
  emergency: boolean;
  history: {
    at: string;
    actor: string;
    action: string;
    resource: string;
    outcome: string;
  }[];
  reviews: {
    reviewId: string;
    review: string;
    decision: string;
    decidedBy: string;
    note: string;
    appliedAt: string | null;
  }[];
  scope: "admin" | "owner";
};

const roles = ["viewer", "operator", "admin"];
const article = (word: string) => (/^[aeiou]/i.test(word) ? "an" : "a");

// source says in words where a role comes from.
function source(s: string, providers: Provider[], group = "") {
  if (s === "manual") return "Set by an administrator";
  if (s.startsWith("group:")) return "From the group " + (group || "(removed)");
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
  // Tabs installed plugins add, such as Pangolin roles, as plugin:<id>.
  const pluginTabs = useContributions("identityTab").list ?? [];
  // ?tab=<id> after the page's hash opens a tab, as Settings links to
  // Groups & Permissions.
  const [tab, setTab] = useState(() =>
      new URLSearchParams(location.search).get("provider")
        ? "providers"
        : (new URLSearchParams(location.hash.split("?")[1] ?? "").get("tab") ??
          "users"),
    ),
    [users, setUsers] = useState<AuthUser[] | null>(null),
    [providers, setProviders] = useState<IdentityProvider[]>([]),
    [workspaces, setWorkspaces] = useState<WorkspaceRef[]>([]),
    [me, setMe] = useState(""),
    [settings, setSettings] = useState<SignInSettings | null>(null),
    // ?user=<id> opens an account directly, as the link from a refused
    // provider link does.
    [open, setOpen] = useState(
      () => new URLSearchParams(location.search).get("user") ?? "",
    ),
    [provider, setProvider] = useState(
      () => new URLSearchParams(location.search).get("provider") ?? "",
    ),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const [u, p, self, s] = await Promise.all([
        api<AuthUser[]>("/authentication/users"),
        api<IdentityProvider[]>("/authentication/providers"),
        api<{ username: string }>("/me"),
        api<SignInSettings>("/authentication/settings"),
      ]);
      setSettings(s);
      setUsers(u);
      setProviders(p);
      setMe(self.username);
      setError("");
    } catch (e) {
      setError(message(e));
    }
    // Workspaces are optional context: without them, workspace targets
    // are simply not offered. A standalone app has none.
    if (!serves(currentEdition(), "workspaces")) return;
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
    if (q.get("auth") || q.get("user"))
      history.replaceState(null, "", location.pathname + location.hash);
  }, []);
  if (open)
    return (
      <UserAccess
        id={open}
        providers={providers}
        users={users ?? []}
        onBack={() => {
          setOpen("");
          void load();
        }}
        onRenamed={() => void load()}
      />
    );
  if (provider === "new")
    return (
      <NewProvider
        publicURL={settings?.publicURL ?? ""}
        onBack={() => setProvider("")}
        onCreated={async (id) => {
          await load();
          setNotice(
            "Provider saved. Register its callback with the provider, test a sign-in, then enable it.",
          );
          setProvider(id);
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
          publicURL={settings?.publicURL ?? ""}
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
        helpDoc="auth"
        eyebrow="SECURITY & ACCESS"
        title="Identity & Access"
        description="Who can sign in and how, what each person can do and why, and how provider groups map to access."
      />
      <ErrorBox error={error} />
      <Tabs
        label="Identity"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "users", label: "Users", group: "People" },
          { id: "access", label: "Groups & Permissions", group: "People" },
          { id: "services", label: "Service Accounts", group: "People" },
          { id: "connected-apps", label: "Connected Apps", group: "People" },
          { id: "invitations", label: "Invitations", group: "People" },
          {
            id: "providers",
            group: "Sign-In",
            label: "Providers",
            badge: providers.some((p) => (p.warnings?.length ?? 0) > 0)
              ? providers.reduce((n, p) => n + (p.warnings?.length ?? 0), 0)
              : undefined,
          },
          { id: "scim", label: "Provisioning", group: "Sign-In" },
          { id: "mappings", label: "Role Mappings", group: "Sign-In" },
          { id: "sessions", label: "Sessions", group: "Sign-In" },
          { id: "policy", label: "Security Policy", group: "Sign-In" },
          { id: "inspector", label: "Who Can Access", group: "Access" },
          { id: "reviews", label: "Access Reviews", group: "Access" },
          { id: "lifecycle", label: "Lifecycle", group: "Access" },
          { id: "elevation", label: "Elevation", group: "Access" },
          { id: "sections", label: "Sections", group: "Access" },
          ...pluginTabs.map((c) => ({
            id: "plugin:" + c.plugin,
            label: titleCase(c.label),
            group: "Plugins",
          })),
        ]}
      >
        {tab === "users" && (
          <UsersTable
            users={users}
            providers={providers}
            onOpen={setOpen}
            onChanged={load}
          />
        )}
        {tab === "providers" && (
          <div className="identity-detail">
            <ProviderList
              providers={providers}
              onOpen={setProvider}
              onAdd={() => setProvider("new")}
            />
            <SignInSettingsPanel
              settings={settings}
              providers={providers}
              onSaved={load}
            />
          </div>
        )}
        {tab === "access" && (
          <AccessControl
            people={(users ?? []).map((u) => ({
              id: u.id,
              username: u.username,
            }))}
          />
        )}
        {tab === "services" && (
          <ServiceAccounts
            people={(users ?? []).map((u) => ({
              id: u.id,
              username: u.username,
              kind: u.kind,
            }))}
          />
        )}
        {tab === "connected-apps" && <ConnectedApps />}
        {tab === "scim" && <ScimConnectors providers={providers} />}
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
        {tab === "reviews" && (
          <Reviews
            providers={providers}
            workspaces={workspaces}
            me={me}
            onChanged={load}
          />
        )}
        {tab === "lifecycle" && <LifecycleReport onOpen={setOpen} />}
        {tab === "elevation" && <Elevations me={me} />}
        {tab === "sessions" && (
          <AllSessions browser={browser} onOpenUser={setOpen} />
        )}
        {tab === "policy" && <SecurityPolicyPanel />}
        {tab === "sections" && (
          <>
            <SectionPolicies
              people={(users ?? []).map((u) => ({
                id: u.id,
                username: u.username,
              }))}
            />
            <QuickAccessDefaults
              people={(users ?? []).map((u) => ({
                id: u.id,
                username: u.username,
              }))}
            />
          </>
        )}
        {pluginTabs
          .filter((c) => tab === "plugin:" + c.plugin)
          .map((c) => (
            <IdentityTab key={c.plugin} contribution={c} />
          ))}
        {tab === "inspector" && (
          <AccessInspector
            workspaces={workspaces}
            people={(users ?? []).map((u) => ({
              id: u.id,
              username: u.username,
            }))}
            onOpenUser={setOpen}
          />
        )}
      </Tabs>
    </>
  );
}

type StateChange = "suspended" | "disabled" | "active" | "delete";

function UserAccess({
  id,
  providers,
  users,
  onBack,
  onRenamed,
}: {
  id: string;
  providers: Provider[];
  users: AuthUser[];
  onBack: () => void;
  onRenamed: () => void;
}) {
  const workspaces = serves(useEdition(), "workspaces");
  const [a, setA] = useState<Access | null>(null),
    [role, setRole] = useState(""),
    [confirm, setConfirm] = useState<"role" | "sessions" | null>(null),
    [change, setChange] = useState<StateChange | null>(null),
    [reason, setReason] = useState(""),
    [releasing, setReleasing] = useState<Access["identities"][number] | null>(
      null,
    ),
    [renaming, setRenaming] = useState(false),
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
          { label: "Security & Access" },
          { label: "Identity & Access", onClick: onBack },
          { label: a?.username ?? "User" },
        ]}
      />
      <ErrorBox error={error} />
      {!a ? (
        <LoadingPlaceholder label="Loading…" />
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
                    {statusWords(a)}
                  </Status>{" "}
                  · {source(a.roleSource, providers, a.roleSourceName)}
                </p>
              </div>
            </div>
          </header>
          {notice && (
            <p className="success" role="status">
              {notice}
            </p>
          )}
          <Panel title="Why This Access">
            <ul className="identity-why">
              {a.explanation.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
            {a.scope === "admin" && (
              <form
                className="inline-form"
                onSubmit={(e) => {
                  e.preventDefault();
                  setConfirm("role");
                }}
              >
                <Field
                  helpDoc="auth"
                  label="Role"
                  hint="Setting it by hand makes it manual: role mappings never lower it."
                >
                  <select
                    value={role}
                    onChange={(e) => setRole(e.target.value)}
                  >
                    {roles.map((r) => (
                      <option key={r}>{r}</option>
                    ))}
                  </select>
                </Field>
                <button disabled={busy || role === a.role}>Change Role</button>
              </form>
            )}
          </Panel>
          {a.scope === "admin" && (
            <UserPrivileges id={id} onChanged={() => void load()} />
          )}
          <AccountPanel
            a={a}
            users={users}
            busy={busy}
            onRename={() => setRenaming(true)}
            onOwner={(ownerId) =>
              void act(async () => {
                await api(`/authentication/users/${id}/owner`, "PUT", {
                  ownerId,
                });
                return ownerId ? "Owner changed." : "Owner cleared.";
              })
            }
            onChange={(c) => {
              setReason("");
              setChange(c);
            }}
            onEmergency={(on) =>
              void act(async () => {
                await api(`/authentication/users/${id}/emergency`, "PUT", {
                  emergency: on,
                });
                return on
                  ? `${a.username} is an emergency account. Every sign-in alerts administrators.`
                  : `${a.username} is no longer an emergency account.`;
              })
            }
          />
          <div className="identity-columns">
            <Panel title="Linked Sign-Ins" meta={`${a.identities.length}`}>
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
                        [
                          "Subject",
                          i.subject ? (
                            <code className="identity-subject">
                              {i.subject}
                            </code>
                          ) : undefined,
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
                    {i.releasable && (
                      <div className="identity-release">
                        <p className="muted">
                          This account is {statusWords(a).toLowerCase()}, so its{" "}
                          {i.provider} sign-in can be released and linked to the
                          account the person uses now.
                        </p>
                        <button
                          type="button"
                          disabled={busy}
                          onClick={() => {
                            setReason("");
                            setReleasing(i);
                          }}
                        >
                          Release Linked Sign-In
                        </button>
                      </div>
                    )}
                  </div>
                ))
              )}
            </Panel>
            {workspaces && (
              <Panel
                title="Automation Workspaces"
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
            )}
          </div>
          {a.scope === "admin" && <PersonPanels userId={id} />}
          <Panel
            title="Sessions"
            flush
            meta={`${a.sessions.length} signed in`}
            action={
              a.sessions.length > 0 && a.scope === "admin" ? (
                <button type="button" onClick={() => setConfirm("sessions")}>
                  <LogOut size={16} aria-hidden="true" />
                  Sign Out Everywhere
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
              title="What the Role Cannot Do"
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
          <Panel
            title="History"
            meta={`${a.history.length} recent events`}
            flush
          >
            {a.history.length === 0 ? (
              <p className="panel-note">Nothing recorded yet.</p>
            ) : (
              <div className="table-scroll">
                <table>
                  <caption className="sr-only">Recent events</caption>
                  <thead>
                    <tr>
                      <th scope="col">When</th>
                      <th scope="col">Event</th>
                      <th scope="col">By</th>
                      <th scope="col">Outcome</th>
                    </tr>
                  </thead>
                  <tbody>
                    {a.history.map((h, i) => (
                      <tr key={i}>
                        <td>
                          <Ago at={h.at} />
                        </td>
                        <th scope="row">
                          <code>{h.action}</code>
                        </th>
                        <td>{h.actor}</td>
                        <td className="identity-claim">{h.outcome}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Panel>
        </div>
      )}
      {renaming && a && (
        <RenameUser
          account={a}
          users={users}
          onClose={() => setRenaming(false)}
          onRenamed={(text) => {
            setRenaming(false);
            setNotice(text);
            void load();
            onRenamed();
          }}
        />
      )}
      {change && a && (
        <Modal
          title={
            change === "delete"
              ? `Delete ${a.username}?`
              : change === "active"
                ? a.status === "pending"
                  ? `Approve ${a.username}?`
                  : `Reactivate ${a.username}?`
                : change === "suspended"
                  ? `Suspend ${a.username}?`
                  : `Disable ${a.username}?`
          }
          onClose={() => setChange(null)}
        >
          <p>
            {change === "suspended"
              ? "A reversible hold: sessions and pending sign-ins end and live terminals close. The role, memberships and API keys stay, but nothing works until the account is reactivated."
              : change === "disabled"
                ? "Sessions, pending sign-ins, live terminals and API keys end. The role and memberships stay."
                : change === "delete"
                  ? "Personal data, credentials, sessions and memberships are removed. The username, linked sign-ins and history stay, so the same sign-in can never create a new account. This cannot be undone. To hand over what they own, offboard them first."
                  : a.offboarded || a.status === "deleted"
                    ? "This account was offboarded. Reactivating it restores sign-in deliberately; memberships and keys removed at offboarding do not come back."
                    : a.status === "pending"
                      ? "They can sign in with the " +
                        a.role +
                        " role. Confirm this person should have access."
                      : "They can sign in again with their existing role."}
          </p>
          {change !== "active" && change !== "delete" && (
            <Field label="Reason (optional)">
              <input
                maxLength={300}
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
          )}
          <div className="form-actions">
            <button type="button" onClick={() => setChange(null)}>
              Cancel
            </button>
            <button
              className={change === "active" ? "primary" : "danger"}
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  if (change === "delete") {
                    await api(`/authentication/users/${id}`, "DELETE");
                    setChange(null);
                    return `${a.username} was deleted.`;
                  }
                  await api(`/authentication/users/${id}`, "PUT", {
                    status: change,
                    reason,
                    reactivate: change === "active",
                  });
                  setChange(null);
                  return change === "active"
                    ? a.status === "pending"
                      ? `${a.username} is approved.`
                      : `${a.username} is active again.`
                    : `${a.username} is ${change}.`;
                })
              }
            >
              {change === "delete"
                ? "Delete Account"
                : change === "active"
                  ? a.status === "pending"
                    ? "Approve"
                    : "Reactivate"
                  : change === "suspended"
                    ? "Suspend"
                    : "Disable"}
            </button>
          </div>
        </Modal>
      )}
      {releasing && a && (
        <ReleaseSignIn
          account={a.username}
          identity={releasing}
          reason={reason}
          onReason={setReason}
          busy={busy}
          onClose={() => setReleasing(null)}
          onRelease={(typed) =>
            void act(async () => {
              await api(
                `/authentication/users/${id}/identities/${releasing.providerId}/release`,
                "POST",
                { reason, ...typed },
              );
              setReleasing(null);
              return `The ${releasing.provider} sign-in of ${a.username} was released. The person can now link it under Settings, Your Account.`;
            })
          }
        />
      )}
      {confirm && a && (
        <Modal
          title={
            confirm === "role"
              ? `Make ${a.username} ${article(role)} ${role}?`
              : `Sign ${a.username} Out Everywhere?`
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
              {confirm === "role" ? "Change Role" : "Sign Out Everywhere"}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

/** Releasing a deleted, offboarded or disabled account's provider sign-in,
 * confirmed by typing the provider and subject, with a reason. */
function ReleaseSignIn({
  account,
  identity,
  reason,
  onReason,
  busy,
  onClose,
  onRelease,
}: {
  account: string;
  identity: Access["identities"][number];
  reason: string;
  onReason: (r: string) => void;
  busy: boolean;
  onClose: () => void;
  onRelease: (typed: {
    confirmProvider: string;
    confirmSubject: string;
  }) => void;
}) {
  const [provider, setProvider] = useState(""),
    [subject, setSubject] = useState("");
  const subjectValue = identity.subject ?? "";
  const ready =
    reason.trim() !== "" &&
    provider.trim().toLowerCase() === identity.provider.toLowerCase() &&
    subject.trim() === subjectValue;
  return (
    <Modal
      title={`Release ${account}'s ${identity.provider} Sign-In?`}
      onClose={onClose}
    >
      <form
        className="release-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (ready)
            onRelease({ confirmProvider: provider, confirmSubject: subject });
        }}
      >
        <p>
          The link between <strong>{account}</strong> and this{" "}
          {identity.provider} sign-in is removed, along with the access it
          granted. The account and its history stay.
        </p>
        <p>
          Afterwards the sign-in creates no account on its own. It reaches
          {currentEdition().product} again only when someone links it under
          Account &amp; security, or accepts an invitation with it. The release
          is audited and alerts administrators.
        </p>
        <Field
          helpDoc="auth"
          label="Reason"
          hint="Kept in the audit log, for example: duplicate created at first sign-in."
        >
          <input
            required
            maxLength={300}
            value={reason}
            onChange={(e) => onReason(e.target.value)}
          />
        </Field>
        <Field label={`Type ${identity.provider} to confirm the provider`}>
          <input
            autoComplete="off"
            spellCheck={false}
            value={provider}
            onChange={(e) => setProvider(e.target.value)}
          />
        </Field>
        <p className="muted release-subject">
          Subject: <code>{subjectValue}</code>
        </p>
        <Field label="Type the subject to confirm">
          <input
            className="mono"
            autoComplete="off"
            spellCheck={false}
            value={subject}
            onChange={(e) => setSubject(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="danger" disabled={busy || !ready}>
            Release Sign-In
          </button>
        </div>
      </form>
    </Modal>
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
            <th scope="col">Signed In</th>
            <th scope="col">Last Active</th>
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
                  {s.assurance &&
                    ` · ${{ single: "one factor", mfa: "second factor", "phishing-resistant": "passkey" }[s.assurance] ?? s.assurance}`}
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
                      Sign Out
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

/** The account's state, owner and lifecycle dates, with the state
 * changes an administrator can make. Owners see it read-only. */
function AccountPanel({
  a,
  users,
  busy,
  onRename,
  onOwner,
  onChange,
  onEmergency,
}: {
  a: Access;
  users: AuthUser[];
  busy: boolean;
  onRename: () => void;
  onOwner: (ownerId: string) => void;
  onChange: (c: StateChange) => void;
  onEmergency: (on: boolean) => void;
}) {
  const admin = a.scope === "admin";
  const candidates = users.filter(
    (u) => u.status === "active" && u.id !== a.id,
  );
  return (
    <Panel
      title="Account"
      action={
        admin && a.status !== "deleted" ? (
          <div className="button-row">
            <button type="button" disabled={busy} onClick={onRename}>
              Change Username
            </button>
            {a.status === "active" ? (
              <>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => onChange("suspended")}
                >
                  Suspend
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => onChange("disabled")}
                >
                  Disable
                </button>
              </>
            ) : (
              <button
                type="button"
                disabled={busy}
                onClick={() => onChange("active")}
              >
                {a.status === "pending" ? "Approve" : "Reactivate"}
              </button>
            )}
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => onChange("delete")}
            >
              Delete
            </button>
          </div>
        ) : undefined
      }
    >
      <Facts
        items={[
          [
            "State",
            <>
              <Status tone={statusTone[a.status] ?? "unknown"}>
                {statusWords(a)}
              </Status>
              {a.statusReason && (
                <small className="muted session-method">{a.statusReason}</small>
              )}
            </>,
          ],
          ["Email", a.email || "Not set"],
          ["Created", <Ago key="c" at={a.createdAt} />],
          ["Last active", a.lastSeen ? <Ago at={a.lastSeen} /> : "Never"],
          ["Expires", a.expiresAt ? <Ago at={a.expiresAt} /> : "Never"],
          [
            "Emergency access",
            admin && a.role === "admin" && a.status === "active" ? (
              <label className="check identity-inline-check">
                <input
                  type="checkbox"
                  checked={a.emergency}
                  disabled={busy}
                  onChange={(e) => onEmergency(e.target.checked)}
                />
                {a.emergency
                  ? "Yes: provider enforcement never blocks it"
                  : "No"}
              </label>
            ) : a.emergency ? (
              "Yes"
            ) : undefined,
          ],
          [
            "Owner",
            admin && a.status !== "deleted" ? (
              <select
                aria-label="Owner"
                value={a.ownerId}
                disabled={busy}
                onChange={(e) => onOwner(e.target.value)}
              >
                <option value="">Nobody</option>
                {candidates.map((u) => (
                  <option key={u.id} value={u.id}>
                    {u.username}
                  </option>
                ))}
              </select>
            ) : (
              a.owner || "Nobody"
            ),
          ],
        ]}
      />
      {a.reviews.length > 0 && (
        <ul className="identity-list identity-note" aria-label="Access reviews">
          {a.reviews.map((r) => (
            <li key={r.reviewId}>
              <strong>{r.review}</strong>{" "}
              <small className="muted">
                {r.decision
                  ? `${r.decision} by ${r.decidedBy}${r.note ? ` · ${r.note}` : ""}${r.appliedAt ? " · applied" : ""}`
                  : "not decided yet"}
              </small>
            </li>
          ))}
        </ul>
      )}
      {!admin && (
        <HelpTip doc="auth" className="muted identity-note">
          You are this account&apos;s owner: you can see its access and review
          it, and an administrator makes changes.
        </HelpTip>
      )}
    </Panel>
  );
}
