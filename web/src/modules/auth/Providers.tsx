import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
type Directory = {
  bindDN: string;
  baseDN: string;
  userAttribute: string;
  idAttribute: string;
  filter: string;
  provision: boolean;
  syncMinutes: number;
  // groups is the OIDC claim or directory attribute with a user's groups.
  groups?: string;
  nestedGroups?: boolean;
};
type Provider = {
  id: string;
  name: string;
  kind: string;
  issuer: string;
  clientId: string;
  enabled: boolean;
  hasSecret: boolean;
  hasCA: boolean;
  directory: Directory;
  lastSync?: string;
  syncError?: string;
};
type Settings = { publicURL: string; registration: boolean; approval: boolean };
type Account = { id: string; username: string; role: string; status: string };
const emptyDirectory: Directory = {
  bindDN: "",
  baseDN: "",
  userAttribute: "uid",
  idAttribute: "entryUUID",
  filter: "(objectClass=person)",
  provision: false,
  syncMinutes: 0,
};
const templates: Record<
  string,
  { name: string; kind: string; issuer: string }
> = {
  github: { name: "GitHub", kind: "github", issuer: "https://github.com" },
  google: {
    name: "Google",
    kind: "google",
    issuer: "https://accounts.google.com",
  },
  oidc: { name: "OpenID Connect", kind: "oidc", issuer: "" },
  keycloak: {
    name: "Keycloak",
    kind: "oidc",
    issuer: "https://identity.example.org/realms/workspace",
  },
  authentik: {
    name: "Authentik",
    kind: "oidc",
    issuer: "https://identity.example.org/application/o/wemanageit/",
  },
  entra: {
    name: "Microsoft Entra ID",
    kind: "oidc",
    issuer: "https://login.microsoftonline.com/TENANT-ID/v2.0",
  },
  okta: {
    name: "Okta",
    kind: "oidc",
    issuer: "https://TENANT.okta.com/oauth2/default",
  },
  ldap: {
    name: "LDAP",
    kind: "ldap",
    issuer: "ldaps://directory.example.org:636",
  },
  ad: {
    name: "Active Directory",
    kind: "ad",
    issuer: "ldaps://dc.example.org:636",
  },
  saml: { name: "SAML 2.0", kind: "saml", issuer: "" },
};
export default function Providers() {
  const [settings, setSettings] = useState<Settings>({
      publicURL: "",
      registration: false,
      approval: true,
    }),
    [providers, setProviders] = useState<Provider[]>([]),
    [accounts, setAccounts] = useState<Account[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [edit, setEdit] = useState<Provider | null>(null),
    [action, setAction] = useState<Account | null>(null);
  async function load() {
    try {
      const [s, p, u] = await Promise.all([
        api<Settings>("/authentication/settings"),
        api<Provider[]>("/authentication/providers"),
        api<Account[]>("/authentication/users"),
      ]);
      setSettings(s);
      setProviders(p);
      setAccounts(u);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await fn();
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function preset(key: string) {
    const t = templates[key];
    setEdit({
      id: "",
      ...t,
      clientId: "",
      enabled: false,
      hasSecret: false,
      hasCA: false,
      directory: {
        ...emptyDirectory,
        ...(key === "ad"
          ? {
              userAttribute: "sAMAccountName",
              idAttribute: "objectGUID",
              filter: "(&(objectCategory=person)(objectClass=user))",
            }
          : {}),
      },
    });
  }
  function saveProvider(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!edit) return;
    const f = new FormData(e.currentTarget);
    void run(async () => {
      await api(
        "/authentication/providers" + (edit.id ? "/" + edit.id : ""),
        edit.id ? "PUT" : "POST",
        {
          ...edit,
          clientSecret: f.get("clientSecret") || "",
          samlMetadataUrl: f.get("samlMetadataUrl") || "",
          samlMetadata: f.get("samlMetadata") || "",
          bindPassword: f.get("bindPassword") || "",
          ca: f.get("ca") || "",
          clearCA: f.get("clearCA") === "on",
        },
      );
      setEdit(null);
      setNotice("Identity provider saved.");
    });
  }
  const directory = edit?.kind === "ldap" || edit?.kind === "ad";
  return (
    <section className="authentication-admin">
      <div className="section-title">
        <div>
          <div className="eyebrow">WORKSPACE ADMINISTRATION</div>
          <h2>Authentication & SSO</h2>
          <p>
            Manage registration, trusted identity providers and account
            approval.
          </p>
        </div>
        <button
          className="primary"
          onClick={() => {
            setError("");
            preset("oidc");
          }}
        >
          Add identity provider
        </button>
      </div>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <div className="settings-grid">
        <section className="panel">
          <h3>Registration policy</h3>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => {
                await api("/authentication/settings", "PUT", settings);
                setNotice("Authentication policy saved.");
              });
            }}
          >
            <Field
              label="Public workspace URL"
              hint="Exact HTTPS origin for OAuth callbacks and passkeys. HTTP localhost is allowed for development."
            >
              <input
                value={settings.publicURL}
                onChange={(e) =>
                  setSettings({ ...settings, publicURL: e.target.value })
                }
                placeholder="https://manage.example.org"
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={settings.registration}
                onChange={(e) =>
                  setSettings({ ...settings, registration: e.target.checked })
                }
              />
              Allow self-registration (local and SSO)
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={settings.approval}
                onChange={(e) =>
                  setSettings({ ...settings, approval: e.target.checked })
                }
              />
              Require administrator approval for new accounts
            </label>
            <p className="muted small">
              New accounts start as viewers. Directory provisioning is enabled
              separately on each provider and follows this approval policy.
            </p>
            <button disabled={busy}>Save authentication policy</button>
          </form>
        </section>
        <section className="panel">
          <h3>Account approval & access</h3>
          <div className="security-list">
            {accounts.map((u) => (
              <div className="security-row" key={u.id}>
                <span>
                  <strong>{u.username}</strong>
                  <small>
                    {u.role} · {u.status}
                  </small>
                </span>
                <button disabled={busy} onClick={() => setAction(u)}>
                  {u.status === "active"
                    ? "Disable account"
                    : "Approve / enable"}
                </button>
              </div>
            ))}
          </div>
          <p className="muted small">
            Disabling an account revokes its sessions and API keys. Directory
            synchronization does not automatically re-enable disabled users.
          </p>
        </section>
      </div>
      <div className="card-grid">
        {providers.map((p) => (
          <article className="environment-card" key={p.id}>
            <div className="card-top">
              <h3>{p.name}</h3>
              <Badge tone={p.enabled ? "good" : "neutral"}>
                {p.enabled ? "Enabled" : "Disabled"}
              </Badge>
            </div>
            <p>{p.kind.toUpperCase()}</p>
            <p className="mono endpoint">{p.issuer}</p>
            {p.lastSync && (
              <p>Last sync: {new Date(p.lastSync).toLocaleString()}</p>
            )}
            {p.syncError && <p className="connection-error">{p.syncError}</p>}
            <div className="button-row">
              <button
                onClick={() => {
                  setError("");
                  setEdit(p);
                }}
              >
                Edit provider
              </button>
              {(p.kind === "ldap" || p.kind === "ad") && (
                <button
                  disabled={busy || !p.enabled}
                  onClick={() =>
                    run(async () => {
                      const result = await api<{ accounts: number }>(
                        "/authentication/providers/" + p.id + "/sync",
                        "POST",
                        {},
                      );
                      setNotice(
                        "Directory synchronized: " +
                          result.accounts +
                          " accounts scanned.",
                      );
                    })
                  }
                >
                  Sync directory
                </button>
              )}
            </div>
          </article>
        ))}
      </div>
      {edit && (
        <Modal
          title={edit.id ? "Edit identity provider" : "Add identity provider"}
          onClose={() => !busy && setEdit(null)}
          wide
        >
          <form onSubmit={saveProvider}>
            <ErrorBox error={error} />
            {!edit.id && (
              <Field label="Provider template">
                <select
                  defaultValue="oidc"
                  onChange={(e) => preset(e.target.value)}
                >
                  {Object.entries(templates).map(([key, t]) => (
                    <option key={key} value={key}>
                      {t.name}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            <Field label="Provider display name">
              <input
                value={edit.name}
                onChange={(e) => setEdit({ ...edit, name: e.target.value })}
                required
                maxLength={80}
              />
            </Field>
            <Field
              label={
                directory
                  ? "Directory LDAPS address"
                  : edit.kind === "saml"
                    ? "Identity provider entity ID"
                    : "Issuer address"
              }
              hint={
                edit.id
                  ? "Create another provider to change its identity namespace."
                  : edit.kind === "saml"
                    ? "Leave empty to take it from the metadata."
                    : "Use your provider’s exact issuer. Replace example hostnames and tenant IDs."
              }
            >
              <input
                value={edit.issuer}
                disabled={
                  !!edit.id || edit.kind === "github" || edit.kind === "google"
                }
                onChange={(e) => setEdit({ ...edit, issuer: e.target.value })}
                required={edit.kind !== "saml"}
              />
            </Field>
            {edit.kind === "saml" ? (
              <>
                <Field
                  label="Identity provider metadata URL"
                  hint="Fetched again daily, so a new signing certificate is picked up. Or paste the metadata below."
                >
                  <input name="samlMetadataUrl" type="url" />
                </Field>
                <Field
                  label="Identity provider metadata (XML)"
                  hint={
                    edit.id
                      ? "Leave both empty to keep the current metadata."
                      : undefined
                  }
                >
                  <textarea name="samlMetadata" rows={4} />
                </Field>
                <Field
                  label="Subject attribute (optional)"
                  hint="An attribute to use as the stable subject instead of the NameID"
                >
                  <input
                    value={(edit.directory.idAttribute as string) ?? ""}
                    disabled={!!edit.id}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        directory: {
                          ...edit.directory,
                          idAttribute: e.target.value.trim(),
                        },
                      })
                    }
                  />
                </Field>
                <Field
                  label="Service provider metadata"
                  hint="Save the provider, then give this URL (or its entity ID and ACS URL) to the identity provider."
                >
                  <input
                    readOnly
                    value={
                      edit.id && settings.publicURL
                        ? settings.publicURL +
                          "/auth/saml/" +
                          edit.id +
                          "/metadata"
                        : "Available after saving"
                    }
                  />
                </Field>
              </>
            ) : directory ? (
              <>
                <Field label="Search bind DN">
                  <input
                    value={edit.directory.bindDN}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        directory: {
                          ...edit.directory,
                          bindDN: e.target.value,
                        },
                      })
                    }
                    required
                  />
                </Field>
                <Field
                  label="Search bind password"
                  hint={
                    edit.hasSecret
                      ? "Leave blank to retain the encrypted password."
                      : undefined
                  }
                >
                  <input
                    name="bindPassword"
                    type="password"
                    autoComplete="new-password"
                    required={!edit.hasSecret}
                  />
                </Field>
                <Field label="Search base DN">
                  <input
                    value={edit.directory.baseDN}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        directory: {
                          ...edit.directory,
                          baseDN: e.target.value,
                        },
                      })
                    }
                    required
                  />
                </Field>
                <Field label="Directory username attribute">
                  <input
                    value={edit.directory.userAttribute}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        directory: {
                          ...edit.directory,
                          userAttribute: e.target.value,
                        },
                      })
                    }
                    required
                  />
                </Field>
                <Field
                  label="Immutable ID attribute"
                  hint="Use entryUUID for LDAP or objectGUID for Active Directory."
                >
                  <input
                    value={edit.directory.idAttribute}
                    disabled={!!edit.id}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        directory: {
                          ...edit.directory,
                          idAttribute: e.target.value,
                        },
                      })
                    }
                    required
                  />
                </Field>
                <Field
                  label="Directory user filter"
                  hint="Limit this to the people allowed in this workspace. Removed or disabled directory-managed users lose access after a successful full sync."
                >
                  <input
                    value={edit.directory.filter}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        directory: {
                          ...edit.directory,
                          filter: e.target.value,
                        },
                      })
                    }
                    required
                  />
                </Field>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={edit.directory.provision}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        directory: {
                          ...edit.directory,
                          provision: e.target.checked,
                        },
                      })
                    }
                  />
                  Provision directory users as viewers
                </label>
                <Field
                  label="Automatic synchronization (minutes)"
                  hint="0 disables automatic sync; otherwise use 15–1440 minutes."
                >
                  <input
                    type="number"
                    min={0}
                    max={1440}
                    value={edit.directory.syncMinutes}
                    onChange={(e) =>
                      setEdit({
                        ...edit,
                        directory: {
                          ...edit.directory,
                          syncMinutes: Number(e.target.value),
                        },
                      })
                    }
                  />
                </Field>
              </>
            ) : (
              <>
                <Field label="OAuth client ID">
                  <input
                    value={edit.clientId}
                    disabled={!!edit.id}
                    onChange={(e) =>
                      setEdit({ ...edit, clientId: e.target.value })
                    }
                    required
                  />
                </Field>
                <Field
                  label="OAuth client secret"
                  hint={
                    edit.hasSecret
                      ? "Leave blank to retain the encrypted secret."
                      : undefined
                  }
                >
                  <input
                    name="clientSecret"
                    type="password"
                    autoComplete="new-password"
                    required={!edit.hasSecret}
                  />
                </Field>
                <Field
                  label="Callback URL"
                  hint="Save the provider, then register this exact callback with your identity provider."
                >
                  <input
                    readOnly
                    value={
                      edit.id && settings.publicURL
                        ? settings.publicURL + "/auth/callback/" + edit.id
                        : "Available after saving"
                    }
                  />
                </Field>
              </>
            )}
            {edit.kind !== "github" && (
              <Field
                label={
                  edit.kind === "ldap" || edit.kind === "ad"
                    ? "Group attribute (optional)"
                    : "Groups claim (optional)"
                }
                hint={
                  edit.kind === "ldap" || edit.kind === "ad"
                    ? "The attribute listing a user's groups, such as memberOf. Role mappings in Identity & access match its values exactly."
                    : edit.kind === "saml"
                      ? "The attribute listing a user's groups. Role mappings in Identity & access match its values exactly; prefer stable group IDs."
                      : "The ID token claim listing a user's groups, such as groups. Role mappings in Identity & access match its values exactly; prefer stable group IDs."
                }
              >
                <input
                  value={edit.directory.groups ?? ""}
                  maxLength={256}
                  onChange={(e) =>
                    setEdit({
                      ...edit,
                      directory: {
                        ...edit.directory,
                        groups: e.target.value.trim(),
                      },
                    })
                  }
                />
              </Field>
            )}
            {edit.kind === "ad" && edit.directory.groups && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={!!edit.directory.nestedGroups}
                  onChange={(e) =>
                    setEdit({
                      ...edit,
                      directory: {
                        ...edit.directory,
                        nestedGroups: e.target.checked,
                      },
                    })
                  }
                />
                Include nested groups (membership through other groups counts; a
                failed lookup leaves access unchanged)
              </label>
            )}
            <Field
              label="Private CA certificate (optional)"
              hint={
                edit.hasCA
                  ? "A custom CA is saved. Leave blank to retain it."
                  : "PEM certificate for a private identity provider; HTTPS/LDAPS verification remains enabled."
              }
            >
              <textarea name="ca" rows={3} spellCheck={false} />
            </Field>
            {edit.hasCA && (
              <label className="check">
                <input name="clearCA" type="checkbox" />
                Remove saved private CA
              </label>
            )}
            <label className="check">
              <input
                type="checkbox"
                checked={edit.enabled}
                onChange={(e) =>
                  setEdit({ ...edit, enabled: e.target.checked })
                }
              />
              Enable this identity provider
            </label>
            <div className="form-actions">
              <button
                type="button"
                disabled={busy}
                onClick={() => setEdit(null)}
              >
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                Save identity provider
              </button>
            </div>
          </form>
        </Modal>
      )}
      {action && (
        <Modal
          title={
            action.status === "active"
              ? "Disable " + action.username + "?"
              : "Enable " + action.username + "?"
          }
          onClose={() => !busy && setAction(null)}
        >
          <ErrorBox error={error} />
          <p>
            {action.status === "active"
              ? "This revokes all sessions and API keys and prevents this account from signing in or running queued work."
              : "This grants the account access with its existing role. Confirm this person should have access."}
          </p>
          <div className="form-actions">
            <button disabled={busy} onClick={() => setAction(null)}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api("/authentication/users/" + action.id, "PUT", {
                    status: action.status === "active" ? "disabled" : "active",
                  });
                  setAction(null);
                })
              }
            >
              Confirm account change
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}
