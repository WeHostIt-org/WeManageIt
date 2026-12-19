import { Button } from "../../components/Button";
import { useEffect, useState, type FormEvent } from "react";
import { FlaskConical, PlugZap, Plus, RotateCcw } from "lucide-react";
import { ConnectionForm, SyncDirectory } from "./IdentityConnection";
import { AccessGuide } from "./IdentityAccessGuide";
import { api, message } from "../../lib/api";
import { currentEdition, serves, useEdition } from "../../lib/edition";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Breadcrumbs,
  Facts,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import {
  isDirectory,
  kindNames,
  lines,
  providerState,
  provisioningWords,
  reportsClaims,
  type Account,
  type IdentityProvider,
  type ProviderPolicy,
  type ProviderTest,
  type RenamePlan,
  type WorkspaceRef,
} from "./identityTypes";
import { HelpTip } from "../../components/HelpTip";

type Check = { name: string; ok: boolean; detail: string };
type MigrationItem = {
  userId: string;
  subject: string;
  username: string;
  status: string;
  ready: boolean;
};
type Migration = {
  id: string;
  targetId: string;
  target: string;
  items: MigrationItem[];
  createdBy: string;
  createdAt: string;
  rolledBackAt: string | null;
  rolledBackBy: string;
};

const icons = [
  ["", "Default for the type"],
  ["key", "Key"],
  ["building", "Building"],
  ["cloud", "Cloud"],
  ["shield", "Shield"],
  ["users", "People"],
  ["globe", "Globe"],
  ["github", "GitHub"],
  ["google", "Google"],
];
const roles = ["viewer", "operator", "admin"];

/** The provider table: what each provider is, whether it works, and how
 * it admits people. */
export function ProviderList({
  providers,
  onOpen,
  onAdd,
}: {
  providers: IdentityProvider[];
  onOpen: (id: string) => void;
  onAdd: () => void;
}) {
  const add = (
    <button type="button" className="primary" onClick={onAdd}>
      <Plus size={16} aria-hidden="true" />
      Add Identity Provider
    </button>
  );
  if (providers.length === 0)
    return (
      <Panel title="Identity Providers" action={add}>
        <p className="muted">No providers yet.</p>
      </Panel>
    );
  return (
    <Panel
      title="Identity Providers"
      meta={`${providers.filter((p) => p.enabled).length} of ${providers.length} enabled`}
      action={add}
      flush
    >
      <div className="table-scroll">
        <table>
          <caption className="sr-only">Identity providers</caption>
          <thead>
            <tr>
              <th scope="col">Provider</th>
              <th scope="col">Protocol</th>
              <th scope="col">State</th>
              <th scope="col">Provisioning</th>
              <th scope="col">
                <span className="sr-only">Configure</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {[...providers]
              .sort(
                (a, b) =>
                  Number(b.policy.default) - Number(a.policy.default) ||
                  a.policy.order - b.policy.order ||
                  a.name.localeCompare(b.name),
              )
              .map((p) => {
                const s = providerState(p);
                return (
                  <tr key={p.id}>
                    <th scope="row">
                      {p.name}
                      {p.policy.default && (
                        <span className="kind-tag">Default</span>
                      )}
                      <small className="muted session-method">{p.issuer}</small>
                    </th>
                    <td>{kindNames[p.kind] ?? p.kind}</td>
                    <td>
                      <Status tone={s.tone}>{s.words}</Status>
                      {(p.warnings?.length ?? 0) > 0 && (
                        <small className="muted session-method">
                          {p.warnings!.length} to review
                        </small>
                      )}
                    </td>
                    <td>{provisioningWords(p)}</td>
                    <td>
                      <button type="button" onClick={() => onOpen(p.id)}>
                        Configure
                        <span className="sr-only"> {p.name}</span>
                      </button>
                    </td>
                  </tr>
                );
              })}
          </tbody>
        </table>
      </div>
    </Panel>
  );
}

/** A provider's page: health and diagnostics, sign-in policy, credentials
 * and migration. Connection settings stay in Security. */
export function ProviderDetail({
  id,
  providers,
  workspaces,
  publicURL,
  onBack,
  onChanged,
}: {
  id: string;
  providers: IdentityProvider[];
  workspaces: WorkspaceRef[];
  publicURL: string;
  onBack: () => void;
  onChanged: () => Promise<void>;
}) {
  const p = providers.find((x) => x.id === id);
  const [tab, setTab] = useState("overview");
  if (!p)
    return (
      <>
        <Breadcrumbs
          items={[
            { label: "Security & Access" },
            { label: "Identity & Access", onClick: onBack },
            { label: "Provider" },
          ]}
        />
        <p>This provider no longer exists.</p>
      </>
    );
  const s = providerState(p);
  return (
    <>
      <Breadcrumbs
        items={[
          { label: "Security & Access" },
          { label: "Identity & Access", onClick: onBack },
          { label: p.name },
        ]}
      />
      <header className="resource-head">
        <div className="resource-head-row">
          <div className="resource-identity">
            <div className="resource-title">
              <h1>{p.name}</h1>
              <span className="kind-tag">{kindNames[p.kind] ?? p.kind}</span>
            </div>
            <p className="resource-meta">
              <Status tone={s.tone}>{s.words}</Status> · {provisioningWords(p)}{" "}
              · version {p.version}
            </p>
          </div>
        </div>
      </header>
      <Tabs
        label={p.name}
        active={tab}
        onChange={setTab}
        tabs={[
          {
            id: "overview",
            label: "Health & Diagnostics",
            badge: p.warnings?.length ? p.warnings.length : undefined,
          },
          { id: "connection", label: "Connection" },
          { id: "access", label: `Who Can Use ${currentEdition().product}` },
          { id: "policy", label: "Sign-In Policy" },
          {
            id: "credentials",
            label: "Credentials",
            badge: p.staged ? "Staged" : undefined,
          },
          { id: "migration", label: "Migration" },
        ]}
      >
        {tab === "overview" && <Overview p={p} onChanged={onChanged} />}
        {tab === "connection" && (
          <div className="identity-detail">
            <SyncDirectory p={p} onDone={onChanged} />
            <ConnectionForm
              key={p.id + ":" + p.version}
              provider={p}
              publicURL={publicURL}
              onSaved={onChanged}
            />
          </div>
        )}
        {tab === "access" && (
          <AccessGuide p={p} workspaces={workspaces} onChanged={onChanged} />
        )}
        {tab === "policy" && (
          <div className="identity-detail">
            <PolicyForm p={p} workspaces={workspaces} onChanged={onChanged} />
            {!isDirectory(p.kind) && <RenamePanel p={p} />}
          </div>
        )}
        {tab === "credentials" && <Credentials p={p} onChanged={onChanged} />}
        {tab === "migration" && <MigrationPanel p={p} providers={providers} />}
      </Tabs>
    </>
  );
}

function Overview({
  p,
  onChanged,
}: {
  p: IdentityProvider;
  onChanged: () => Promise<void>;
}) {
  const [checks, setChecks] = useState<Check[] | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [directoryTest, setDirectoryTest] = useState(false);
  const h = p.health;
  async function check() {
    setBusy(true);
    try {
      setChecks(
        await api<Check[]>(`/authentication/providers/${p.id}/check`, "POST"),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function test(staged = false) {
    if (isDirectory(p.kind)) return setDirectoryTest(true);
    setBusy(true);
    try {
      const r = await api<{ url: string }>(
        `/authentication/providers/${p.id}/test`,
        "POST",
        { staged },
      );
      location.assign(r.url);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <div className="identity-detail">
      <ErrorBox error={error} />
      {(p.warnings?.length ?? 0) > 0 && (
        <Panel title="Needs Attention" meta={`${p.warnings!.length}`}>
          <ul className="identity-list">
            {p.warnings!.map((w) => (
              <li key={w}>
                <Status tone="warn">{w}</Status>
              </li>
            ))}
          </ul>
        </Panel>
      )}
      <div className="identity-columns">
        <Panel
          title="Health"
          action={
            <div className="button-row">
              <Button
                busyLabel="Checking…"
                type="button"
                disabled={busy}
                onClick={() => check()}
              >
                <PlugZap size={16} aria-hidden="true" />
                Check Connection
              </Button>
              <Button
                busyLabel="Testing…"
                type="button"
                disabled={busy}
                onClick={() => test()}
              >
                <FlaskConical size={16} aria-hidden="true" />
                Test Sign-In
              </Button>
            </div>
          }
        >
          <Facts
            items={[
              ["Enabled", p.enabled ? "Yes" : "No: only test sign-ins work"],
              [
                "Last successful sign-in",
                h.lastSuccess ? <Ago at={h.lastSuccess} /> : "None recorded",
              ],
              [
                "Last failure",
                h.lastFailure ? (
                  <>
                    <Ago at={h.lastFailure} /> · {h.lastError}
                  </>
                ) : (
                  "None recorded"
                ),
              ],
              isDirectory(p.kind)
                ? [
                    "Directory sync",
                    p.syncError ? (
                      <Status tone="bad">{p.syncError}</Status>
                    ) : p.lastSync ? (
                      <Ago at={p.lastSync} />
                    ) : (
                      "Never"
                    ),
                  ]
                : ["Issuer", p.issuer],
              [
                "Groups from",
                p.directory.groups ? (
                  <code>{p.directory.groups}</code>
                ) : (
                  "Not read"
                ),
              ],
              [
                "Group evidence stays valid",
                `${p.policy.entitlementHours || 168} hours`,
              ],
            ]}
          />
          <HelpTip doc="auth" className="muted identity-note">
            Test sign-ins work before the provider is enabled and never create
            an account or a session.
          </HelpTip>
          {checks && (
            <ul className="identity-list" aria-label="Connection checks">
              {checks.map((c) => (
                <li key={c.name}>
                  <Status tone={c.ok ? "good" : "bad"}>{c.name}</Status>
                  <small className="muted"> · {c.detail}</small>
                </li>
              ))}
            </ul>
          )}
        </Panel>
        <TestResult test={h.test} p={p} />
      </div>
      {directoryTest && (
        <DirectoryTest
          p={p}
          onClose={() => setDirectoryTest(false)}
          onDone={onChanged}
        />
      )}
    </div>
  );
}

function TestResult({
  test,
  p,
}: {
  test: ProviderTest | null;
  p: IdentityProvider;
}) {
  if (!test)
    return (
      <Panel title="Last Test">
        <p className="muted">Not tested yet.</p>
      </Panel>
    );
  const ev = test.mapping;
  return (
    <Panel
      title="Last Test"
      meta={
        <>
          {test.by || "An administrator"}, <Ago at={test.at} />
        </>
      }
    >
      <Facts
        items={[
          [
            "Outcome",
            test.ok ? (
              <Status tone="good">
                Signed in{test.staged ? " with staged credentials" : ""}
              </Status>
            ) : (
              <Status tone="bad">{test.error}</Status>
            ),
          ],
          ["Subject", test.subject || undefined],
          [
            "Tenant",
            p.policy.tenantClaim ? (
              <Status tone={test.tenantAllowed ? "good" : "bad"}>
                {test.tenant || "Missing"}
                {test.tenantAllowed ? " · allowed" : " · not allowed"}
              </Status>
            ) : undefined,
          ],
          [
            "Groups",
            !p.directory.groups
              ? undefined
              : test.groupsComplete
                ? `${test.groups?.length ?? 0} reported`
                : "Incomplete: access would be left unchanged",
          ],
          [
            "New account name",
            !test.account
              ? undefined
              : test.account.username
                ? `${test.account.username}, from ${test.account.usernameClaim}${
                    test.usernameTaken ? " · taken, so a suffix is added" : ""
                  }`
                : "No usable claim: a generated name is used",
          ],
          [
            "New account email",
            !test.account
              ? undefined
              : test.account.email
                ? `${test.account.email}, from ${test.account.emailClaim}`
                : test.account.emailUnverified
                  ? `Not used: ${test.account.emailClaim} is marked unverified`
                  : "None reported",
          ],
          [
            "Mappings would grant",
            !ev
              ? undefined
              : ev.denied
                ? "Nothing: a deny rule matches"
                : [
                    ev.role ? `instance ${ev.role}` : "",
                    ...Object.values(ev.workspaces ?? {}).map(
                      (r) => `workspace ${r}`,
                    ),
                  ]
                    .filter(Boolean)
                    .join(", ") || "Nothing",
          ],
        ]}
      />
      {(test.groups?.length ?? 0) > 0 && (
        <ul className="chip-list" aria-label="Groups reported">
          {test.groups!.map((g) => (
            <li key={g}>
              <code>{g}</code>
            </li>
          ))}
        </ul>
      )}
      {(test.claims?.length ?? 0) > 0 && (
        <details>
          <summary>{test.claims!.length} Claims, Redacted</summary>
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Claims</caption>
              <thead>
                <tr>
                  <th scope="col">Claim</th>
                  <th scope="col">Type</th>
                  <th scope="col">Value</th>
                </tr>
              </thead>
              <tbody>
                {test.claims!.map((c) => (
                  <tr key={c.name}>
                    <th scope="row">
                      <code>{c.name}</code>
                    </th>
                    <td>{c.type}</td>
                    <td className="identity-claim">{c.value}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </details>
      )}
    </Panel>
  );
}

function DirectoryTest({
  p,
  onClose,
  onDone,
}: {
  p: IdentityProvider;
  onClose: () => void;
  onDone: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      await api(`/authentication/providers/${p.id}/test`, "POST", {
        staged: f.get("staged") === "on",
        username: f.get("username"),
        password: f.get("password"),
      });
      await onDone();
      onClose();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Test Sign-In to ${p.name}`} onClose={onClose}>
      <form className="form-stack" onSubmit={submit}>
        <ErrorBox error={error} />
        <HelpTip doc="auth">
          Checks a directory account&apos;s password and reads its groups. No
          account or session is created.
        </HelpTip>
        <Field label="Directory username">
          <input name="username" autoComplete="off" required />
        </Field>
        <Field label="Password">
          <input name="password" type="password" autoComplete="off" required />
        </Field>
        {p.staged && (
          <label className="check">
            <input type="checkbox" name="staged" />
            Use the staged credentials
          </label>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Test Sign-In
          </button>
        </div>
      </form>
    </Modal>
  );
}

function PolicyForm({
  p,
  workspaces,
  onChanged,
}: {
  p: IdentityProvider;
  workspaces: WorkspaceRef[];
  onChanged: () => Promise<void>;
}) {
  const edition = useEdition();
  const [policy, setPolicy] = useState<ProviderPolicy>(p.policy),
    [mfaValues, setMfaValues] = useState((p.policy.mfaValues ?? []).join("\n")),
    [phrValues, setPhrValues] = useState(
      (p.policy.phishingResistantValues ?? []).join("\n"),
    ),
    [domains, setDomains] = useState((p.policy.domains ?? []).join("\n")),
    [tenants, setTenants] = useState((p.policy.tenants ?? []).join("\n")),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  useEffect(() => setPolicy(p.policy), [p.policy]);
  const set = (patch: Partial<ProviderPolicy>) =>
    setPolicy((x) => ({ ...x, ...patch }));
  const toggle = (list: string[] | null, v: string, on: boolean) =>
    on ? [...(list ?? []), v] : (list ?? []).filter((x) => x !== v);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/authentication/providers/${p.id}`, "PUT", {
        ...p,
        policy: {
          ...policy,
          domains: lines(domains),
          tenants: lines(tenants),
          mfaValues: lines(mfaValues),
          phishingResistantValues: lines(phrValues),
        },
      });
      await onChanged();
      setNotice("Sign-in policy saved.");
      setError("");
    } catch (err) {
      setError(message(err));
      setNotice("");
    } finally {
      setBusy(false);
    }
  }
  const sso = reportsClaims(p.kind);
  // "" is the setting from before sign-up modes: it follows direct sign-up.
  const signupOn =
    policy.provisioning === "jit" ||
    (policy.provisioning === "" && !!p.signup?.open);
  return (
    <form className="identity-detail" onSubmit={save}>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <Panel title="Sign-In Button">
        <div className="identity-form-grid">
          <Field label="Icon">
            <select
              value={policy.icon}
              onChange={(e) => set({ icon: e.target.value })}
            >
              {icons.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Order" hint="Lower numbers come first.">
            <input
              type="number"
              min={0}
              max={999}
              value={policy.order}
              onChange={(e) => set({ order: Number(e.target.value) })}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={policy.default}
              onChange={(e) => set({ default: e.target.checked })}
            />
            Offer this provider first
          </label>
          <Field
            label="Email domains"
            hint="One per line. Never proof of identity."
          >
            <textarea
              rows={3}
              value={domains}
              onChange={(e) => setDomains(e.target.value)}
            />
          </Field>
        </div>
      </Panel>
      <Panel title="Who It Admits">
        <div className="identity-form-grid">
          {!isDirectory(p.kind) ? (
            <fieldset className="identity-checks">
              <legend>New accounts</legend>
              <label className="check">
                <input
                  type="checkbox"
                  checked={signupOn}
                  onChange={(e) =>
                    set({ provisioning: e.target.checked ? "jit" : "invite" })
                  }
                />
                Allow self-signup through {p.name}
              </label>
              {!signupOn && (
                <Field label="Without self-signup">
                  <select
                    value={policy.provisioning === "off" ? "off" : "invite"}
                    onChange={(e) =>
                      set({
                        provisioning: e.target
                          .value as ProviderPolicy["provisioning"],
                      })
                    }
                  >
                    <option value="invite">Only with an invitation</option>
                    <option value="off">Never: existing accounts only</option>
                  </select>
                </Field>
              )}
            </fieldset>
          ) : (
            <HelpTip doc="auth" className="muted">
              Directory accounts are provisioned by the directory&apos;s own
              setting under Security.
            </HelpTip>
          )}
          {!isDirectory(p.kind) && (
            <Field label="Approval for new accounts">
              <select
                value={policy.approval}
                onChange={(e) =>
                  set({
                    approval: e.target.value as ProviderPolicy["approval"],
                  })
                }
              >
                <option value="">Follow the approval setting</option>
                <option value="required">Always wait for approval</option>
                <option value="none">Activate immediately</option>
              </select>
            </Field>
          )}
          {sso && (
            <>
              <Field
                helpDoc="auth"
                label="Tenant claim"
                hint="Such as tid (Entra ID) or hd (Google). Leave empty to accept every tenant."
              >
                <input
                  value={policy.tenantClaim}
                  onChange={(e) => set({ tenantClaim: e.target.value })}
                />
              </Field>
              <Field label="Allowed tenants" hint="One per line.">
                <textarea
                  rows={2}
                  value={tenants}
                  onChange={(e) => setTenants(e.target.value)}
                />
              </Field>
            </>
          )}
        </div>
        {p.signup && !isDirectory(p.kind) && (
          <p className="identity-note">
            <Status tone={p.signup.open ? "good" : "neutral"}>
              Now: {p.signup.reason}
            </Status>
          </p>
        )}
        <HelpTip doc="auth" className="muted identity-note">
          The sign-up mode under Sign-in settings decides whether any provider
          may add accounts. New accounts start as viewers.
        </HelpTip>
      </Panel>
      {sso && (
        <Panel title="Account Names">
          <HelpTip doc="auth" className="muted identity-note">
            New accounts are named from {p.name}&apos;s claims. Names and email
            addresses never link to an existing account: only the exact subject
            does.
          </HelpTip>
          <div className="identity-form-grid">
            <Field
              helpDoc="auth"
              label="Username claim"
              hint="Leave empty to try preferred_username, then the email address (its local part first), name and nickname."
            >
              <input
                value={policy.usernameClaim ?? ""}
                placeholder="preferred_username"
                spellCheck={false}
                autoComplete="off"
                onChange={(e) => set({ usernameClaim: e.target.value })}
              />
            </Field>
            <Field
              helpDoc="auth"
              label="Email claim"
              hint="Not used when the provider marks the address unverified, or when another account already uses it."
            >
              <input
                value={policy.emailClaim ?? ""}
                placeholder="email"
                spellCheck={false}
                autoComplete="off"
                onChange={(e) => set({ emailClaim: e.target.value })}
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={!!policy.syncProfile}
                onChange={(e) => set({ syncProfile: e.target.checked })}
              />
              Update display name and email from {p.name} at each sign-in
            </label>
          </div>
          <HelpTip doc="auth" className="muted identity-note">
            Usernames never change at sign-in.
          </HelpTip>
        </Panel>
      )}
      <Panel title="Required For">
        <p className="muted identity-note">
          People listed here must sign in with {p.name}: passwords and other
          linked providers are refused. Emergency accounts are exempt.
        </p>
        <fieldset className="identity-checks">
          <legend>Roles</legend>
          {roles.map((r) => (
            <label key={r} className="check">
              <input
                type="checkbox"
                checked={(policy.enforceRoles ?? []).includes(r)}
                onChange={(e) =>
                  set({
                    enforceRoles: toggle(
                      policy.enforceRoles,
                      r,
                      e.target.checked,
                    ),
                  })
                }
              />
              {r}
            </label>
          ))}
        </fieldset>
        {workspaces.length > 0 && (
          <fieldset className="identity-checks">
            <legend>Members of these workspaces</legend>
            {workspaces.map((w) => (
              <label key={w.id} className="check">
                <input
                  type="checkbox"
                  checked={(policy.enforceWorkspaces ?? []).includes(w.id)}
                  onChange={(e) =>
                    set({
                      enforceWorkspaces: toggle(
                        policy.enforceWorkspaces,
                        w.id,
                        e.target.checked,
                      ),
                    })
                  }
                />
                {w.name}
              </label>
            ))}
          </fieldset>
        )}
      </Panel>
      <Panel title="What Mappings May Grant">
        <div className="identity-form-grid">
          <Field
            helpDoc="auth"
            label="Ceiling"
            hint="Rules can never grant more than this, whatever they say."
          >
            <select
              value={policy.maxRole}
              onChange={(e) => set({ maxRole: e.target.value })}
            >
              <option value="">Administrator (rules must confirm it)</option>
              <option value="operator">Operator</option>
              <option value="viewer">Viewer</option>
            </select>
          </Field>
          <Field
            helpDoc="auth"
            label="Group evidence stays valid for (hours)"
            hint="Provider-granted access is withdrawn when the provider has not confirmed it for this long. 0 means 168 (a week)."
          >
            <input
              type="number"
              min={0}
              max={2160}
              value={policy.entitlementHours}
              onChange={(e) =>
                set({ entitlementHours: Number(e.target.value) })
              }
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={policy.requireMapping}
              onChange={(e) => set({ requireMapping: e.target.checked })}
            />
            Refuse sign-in when no rule grants access
          </label>
          <Field
            helpDoc="auth"
            label="Credential expiry"
            hint="When the client secret or bind password expires, if the provider says. A warning appears 30 days before."
          >
            <input
              type="date"
              value={policy.secretExpires}
              onChange={(e) => set({ secretExpires: e.target.value })}
            />
          </Field>
        </div>
      </Panel>
      <Panel title="Sign-In Strength and Logout">
        {sso && (
          <>
            <label className="check">
              <input
                type="checkbox"
                checked={policy.trustMfa}
                onChange={(e) => set({ trustMfa: e.target.checked })}
              />
              Trust {p.name}&apos;s own second factor, when its claims say it
              was used
            </label>
            {policy.trustMfa && (
              <div className="identity-form-grid">
                <Field
                  helpDoc="auth"
                  label="acr or amr values meaning a second factor"
                  hint="One per line, such as mfa or otp."
                >
                  <textarea
                    rows={2}
                    value={mfaValues}
                    onChange={(e) => setMfaValues(e.target.value)}
                  />
                </Field>
                <Field
                  label="Values meaning a phishing-resistant factor"
                  hint="Such as hwk or phr."
                >
                  <textarea
                    rows={2}
                    value={phrValues}
                    onChange={(e) => setPhrValues(e.target.value)}
                  />
                </Field>
                <Field
                  label="Only when signed in at the provider within (minutes)"
                  hint="Checks auth_time; 0 does not check."
                >
                  <input
                    type="number"
                    min={0}
                    max={1440}
                    value={policy.maxAuthAgeMinutes}
                    onChange={(e) =>
                      set({ maxAuthAgeMinutes: Number(e.target.value) })
                    }
                  />
                </Field>
              </div>
            )}
            <HelpTip doc="auth" className="muted identity-note">
              Without trust, or when the claims are missing, a sign-in through{" "}
              {p.name} counts as one factor. Logouts at {p.name} end{" "}
              {currentEdition().product}
              sessions when it sends back-channel logouts to{" "}
              <code>/auth/backchannel/{p.id}</code>.
            </HelpTip>
          </>
        )}
        <Field
          helpDoc="auth"
          label="Sign in again after (hours)"
          hint="Caps sessions from this provider, for providers that cannot send logouts. 0 uses the session policy."
        >
          <input
            type="number"
            min={0}
            max={720}
            value={policy.reauthHours}
            onChange={(e) => set({ reauthHours: Number(e.target.value) })}
          />
        </Field>
        {/* Guests use apps only, which a standalone app does not run. */}
        {p.kind !== "ldap" && p.kind !== "ad" && serves(edition, "apps") && (
          <label className="check">
            <input
              type="checkbox"
              checked={!!policy.guests}
              onChange={(e) => set({ guests: e.target.checked })}
            />{" "}
            Guests: new sign-ins become guest accounts that use only the apps
            admitting {p.name}'s guests (people already linked or invited keep
            their accounts)
          </label>
        )}
        {/* Customers reach only the Work service desk's support portal. */}
        {p.kind !== "ldap" && p.kind !== "ad" && serves(edition, "work") && (
          <label className="check">
            <input
              type="checkbox"
              checked={!!policy.customers}
              onChange={(e) => set({ customers: e.target.checked })}
            />{" "}
            Customers: new sign-ins become customer accounts that reach only the
            support portal and their own requests
          </label>
        )}
        {policy.customers && (
          <p className="help-text">
            New customers come only as far as the instance&apos;s sign-up mode
            and this provider&apos;s provisioning allow, and wait for an
            administrator&apos;s approval unless approval is set to Activate
            Immediately.
          </p>
        )}
        {policy.customers && policy.approval === "none" && (
          <p className="warn" role="note">
            Anyone who can sign in with {p.name} becomes a customer at once and
            can raise requests and upload files on the desks open to every
            customer.
          </p>
        )}
      </Panel>
      <div className="form-actions">
        <button className="primary" disabled={busy}>
          Save Sign-In Policy
        </button>
      </div>
    </form>
  );
}

/** Renames accounts that still carry a generated name (oidc-…, github-…)
 * from the claims of their last sign-in, after a preview. */
function RenamePanel({ p }: { p: IdentityProvider }) {
  const [plan, setPlan] = useState<RenamePlan | null>(null),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    setPlan(null);
    setNotice("");
  }, [p.id]);
  async function run(apply: boolean) {
    setBusy(true);
    setNotice("");
    try {
      const result = await api<RenamePlan>(
        `/authentication/providers/${p.id}/renames`,
        apply ? "POST" : "GET",
      );
      setPlan(apply ? null : result);
      if (apply)
        setNotice(
          result.renames.length === 1
            ? "Renamed 1 account. The old name is kept in the audit log."
            : `Renamed ${result.renames.length} accounts. The old names are kept in the audit log.`,
        );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const count = plan?.renames.length ?? 0;
  return (
    <Panel title="Rename From Last Sign-In" className="identity-renames">
      <HelpTip doc="auth" className="muted identity-note">
        Accounts {p.name} created before names came from claims are called{" "}
        <code>{p.kind}-</code> followed by 16 characters. Usernames set any
        other way are never changed.
      </HelpTip>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {plan && count === 0 && plan.skipped.length === 0 && (
        <p className="muted">
          No accounts from {p.name} carry a generated name.
        </p>
      )}
      {plan && count > 0 && (
        <div className="table-scroll">
          <table>
            <caption className="sr-only">Planned renames</caption>
            <thead>
              <tr>
                <th scope="col">Current name</th>
                <th scope="col">New name</th>
                <th scope="col">From claim</th>
              </tr>
            </thead>
            <tbody>
              {plan.renames.map((r) => (
                <tr key={r.userId}>
                  <th scope="row">
                    <code>{r.from}</code>
                  </th>
                  <td>{r.to}</td>
                  <td>
                    <code>{r.claim}</code>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {plan && plan.skipped.length > 0 && (
        <details>
          <summary>{plan.skipped.length} cannot be renamed yet</summary>
          <ul className="plain-list identity-skipped">
            {plan.skipped.map((r) => (
              <li key={r.userId}>
                <code>{r.from}</code>: {r.reason}
              </li>
            ))}
          </ul>
        </details>
      )}
      <div className="button-row">
        <button type="button" disabled={busy} onClick={() => void run(false)}>
          {plan ? "Preview Again" : "Preview Renames"}
        </button>
        {count > 0 && (
          <button
            type="button"
            className="primary"
            disabled={busy}
            onClick={() => void run(true)}
          >
            {count === 1 ? "Rename 1 Account" : `Rename ${count} Accounts`}
          </button>
        )}
      </div>
    </Panel>
  );
}

function Credentials({
  p,
  onChanged,
}: {
  p: IdentityProvider;
  onChanged: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [confirm, setConfirm] = useState<"promote" | "rollback" | null>(null);
  const directory = isDirectory(p.kind);
  const t = p.health.test;
  const stagedPassed = !!(p.staged && t?.ok && t.staged);
  async function act(
    path: string,
    method: string,
    body: unknown,
    done: string,
  ) {
    setBusy(true);
    try {
      await api(
        `/authentication/providers/${p.id}/rotation${path}`,
        method,
        body,
      );
      await onChanged();
      setNotice(done);
      setError("");
    } catch (e) {
      setError(message(e));
      setNotice("");
    } finally {
      setBusy(false);
      setConfirm(null);
    }
  }
  async function stage(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const form = e.currentTarget;
    await act(
      "",
      "PUT",
      {
        clientSecret: f.get("clientSecret") ?? "",
        bindPassword: f.get("bindPassword") ?? "",
        ca: f.get("ca") ?? "",
      },
      "Staged. Test a sign-in with the staged credentials, then promote them.",
    );
    form.reset();
  }
  async function testStaged() {
    if (directory) {
      setNotice(
        "Use Test sign-in on Health & diagnostics and tick Use the staged credentials.",
      );
      return;
    }
    setBusy(true);
    try {
      const r = await api<{ url: string }>(
        `/authentication/providers/${p.id}/test`,
        "POST",
        { staged: true },
      );
      location.assign(r.url);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <div className="identity-detail">
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <Panel title="Rotation">
        <ol className="identity-steps">
          <li>
            <Status tone={p.staged ? "good" : "neutral"}>
              {p.staged ? "New credentials staged" : "Nothing staged"}
            </Status>
            <HelpTip as="small" doc="auth" className="muted">
              The live credentials stay in use until promotion.
            </HelpTip>
          </li>
          <li>
            <Status
              tone={stagedPassed ? "good" : p.staged ? "warn" : "neutral"}
            >
              {stagedPassed
                ? "Test with staged credentials passed"
                : p.staged
                  ? "Not tested with the staged credentials"
                  : "Test"}
            </Status>
          </li>
          <li>
            <Status tone={p.rollback ? "good" : "neutral"}>
              {p.rollback
                ? "Previous credentials kept for rollback"
                : "Promote"}
            </Status>
          </li>
        </ol>
        <div className="button-row">
          {p.staged && (
            <>
              <Button
                busyLabel="Testing…"
                type="button"
                disabled={busy}
                onClick={() => testStaged()}
              >
                <FlaskConical size={16} aria-hidden="true" />
                Test Staged Credentials
              </Button>
              <button
                type="button"
                className="primary"
                disabled={busy || !stagedPassed}
                onClick={() => setConfirm("promote")}
              >
                Promote
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() =>
                  void act(
                    "",
                    "DELETE",
                    undefined,
                    "Staged credentials discarded.",
                  )
                }
              >
                Discard
              </button>
            </>
          )}
          {p.rollback && (
            <button
              type="button"
              disabled={busy}
              onClick={() => setConfirm("rollback")}
            >
              <RotateCcw size={16} aria-hidden="true" />
              Restore Previous
            </button>
          )}
        </div>
      </Panel>
      <Panel title="Stage New Credentials">
        <form className="identity-form-grid" onSubmit={stage}>
          {directory ? (
            <Field label="New search-account password">
              <input name="bindPassword" type="password" autoComplete="off" />
            </Field>
          ) : (
            <Field label="New client secret">
              <input name="clientSecret" type="password" autoComplete="off" />
            </Field>
          )}
          <Field
            label="New CA certificate (PEM)"
            hint="Only when the provider's certificate authority changes."
          >
            <textarea name="ca" rows={3} spellCheck={false} />
          </Field>
          <div className="form-actions">
            <button disabled={busy}>Stage</button>
          </div>
        </form>
      </Panel>
      {confirm && (
        <Modal
          title={
            confirm === "promote"
              ? `Use the Staged Credentials for ${p.name}?`
              : `Restore the Previous Credentials for ${p.name}?`
          }
          onClose={() => setConfirm(null)}
        >
          <p>
            Sign-ins already in progress must start again. The credentials being
            replaced are kept, so this can be undone.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(null)}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                void (confirm === "promote"
                  ? act(
                      "/promote",
                      "POST",
                      undefined,
                      "Promoted. The previous credentials are kept for rollback.",
                    )
                  : act(
                      "/rollback",
                      "POST",
                      undefined,
                      "Previous credentials restored.",
                    ))
              }
            >
              {confirm === "promote" ? "Promote" : "Restore Previous"}
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

function MigrationPanel({
  p,
  providers,
}: {
  p: IdentityProvider;
  providers: IdentityProvider[];
}) {
  const others = providers.filter((x) => x.id !== p.id);
  const [target, setTarget] = useState(others[0]?.id ?? ""),
    [transfer, setTransfer] = useState(true),
    [text, setText] = useState(""),
    [users, setUsers] = useState<Account[]>([]),
    [preview, setPreview] = useState<{
      ready: boolean;
      items: MigrationItem[];
    } | null>(null),
    [history, setHistory] = useState<Migration[]>([]),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [rollback, setRollback] = useState<Migration | null>(null);
  async function load() {
    try {
      const [u, h] = await Promise.all([
        api<Account[]>("/authentication/users"),
        api<Migration[]>(`/authentication/providers/${p.id}/migrations`),
      ]);
      setUsers(u);
      setHistory(h);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [p.id]);
  function plan() {
    const byName = new Map(users.map((u) => [u.username, u.id]));
    return {
      targetId: target,
      transferRoles: transfer,
      items: text
        .split("\n")
        .map((l) => l.trim())
        .filter(Boolean)
        .map((l) => {
          const [name, ...rest] = l.split(/\s+/);
          return { userId: byName.get(name) ?? name, subject: rest.join(" ") };
        }),
    };
  }
  async function run(apply: boolean) {
    setBusy(true);
    setNotice("");
    try {
      if (apply) {
        await api(
          `/authentication/providers/${p.id}/migrations`,
          "POST",
          plan(),
        );
        setNotice(
          "Migrated. The source identities stay until you remove them.",
        );
        setPreview(null);
        setText("");
        await load();
      } else {
        setPreview(
          await api(
            `/authentication/providers/${p.id}/migrations/preview`,
            "POST",
            plan(),
          ),
        );
      }
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (others.length === 0)
    return (
      <Panel title="Migrate to Another Provider">
        <p className="muted">Add the provider you are moving to first.</p>
      </Panel>
    );
  return (
    <div className="identity-detail">
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <Panel title="Migrate to Another Provider">
        <HelpTip doc="auth" className="muted identity-note">
          Each person needs the exact subject the new provider reports for them.
          Emails and names are never matched.
        </HelpTip>
        <div className="identity-form-grid">
          <Field label="Target provider">
            <select
              value={target}
              onChange={(e) => {
                setTarget(e.target.value);
                setPreview(null);
              }}
            >
              {others.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
            </select>
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={transfer}
              onChange={(e) => setTransfer(e.target.checked)}
            />
            Move roles and workspace grants {p.name} gave them
          </label>
          <Field
            helpDoc="auth"
            label="People"
            hint="One per line: username, a space, then their subject at the target."
          >
            <textarea
              rows={5}
              spellCheck={false}
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                setPreview(null);
              }}
            />
          </Field>
        </div>
        <div className="button-row">
          <Button
            busyLabel="Previewing…"
            type="button"
            disabled={busy || !text.trim()}
            onClick={() => run(false)}
          >
            Preview
          </Button>
          <button
            type="button"
            className="primary"
            disabled={busy || !preview?.ready}
            onClick={() => void run(true)}
          >
            Migrate {preview?.items.length ?? 0}
          </button>
        </div>
        {preview && (
          <ul className="identity-list identity-result" aria-label="Preview">
            {preview.items.map((i, n) => (
              <li key={n}>
                <Status tone={i.ready ? "good" : "bad"}>
                  {i.username || i.userId}
                </Status>{" "}
                → <code>{i.subject || "no subject"}</code>
                <small className="muted"> · {i.status}</small>
              </li>
            ))}
          </ul>
        )}
      </Panel>
      <Panel title="Migration History" meta={`${history.length}`}>
        {history.length === 0 ? (
          <p className="muted">No migrations.</p>
        ) : (
          <ul className="identity-list">
            {history.map((h) => (
              <li key={h.id}>
                <strong>
                  {h.items.length} to {h.target}
                </strong>{" "}
                <small className="muted">
                  {h.createdBy}, <Ago at={h.createdAt} />
                  {h.rolledBackAt && ` · rolled back by ${h.rolledBackBy}`}
                </small>{" "}
                {!h.rolledBackAt && (
                  <button type="button" onClick={() => setRollback(h)}>
                    Roll Back
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
      </Panel>
      {rollback && (
        <Modal
          title={`Roll Back the Move of ${rollback.items.length} to ${rollback.target}?`}
          onClose={() => setRollback(null)}
        >
          <p>
            The identities this migration added are removed, and role ownership
            it moved goes back to {p.name}.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setRollback(null)}>
              Cancel
            </button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                void (async () => {
                  setBusy(true);
                  try {
                    await api(
                      `/authentication/migrations/${rollback.id}/rollback`,
                      "POST",
                    );
                    setNotice("Migration rolled back.");
                    await load();
                  } catch (e) {
                    setError(message(e));
                  } finally {
                    setBusy(false);
                    setRollback(null);
                  }
                })()
              }
            >
              Roll Back
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}
