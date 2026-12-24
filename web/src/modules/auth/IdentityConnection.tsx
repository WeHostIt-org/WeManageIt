import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  Building2,
  Copy,
  GitBranch,
  Globe,
  KeyRound,
  Network,
  RefreshCw,
  ShieldCheck,
  type LucideIcon,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { Ago, Breadcrumbs, Panel, Status } from "../../components/workspace";
import { isDirectory, kindNames, type IdentityProvider } from "./identityTypes";
import { HelpTip } from "../../components/HelpTip";
import { SettingScope } from "../../components/SettingsSection";

export type SignupMode = "none" | "direct" | "sso" | "both";
export type SignInSettings = {
  publicURL: string;
  signupMode: SignupMode;
  /** Direct sign-up; kept for older clients. */
  registration: boolean;
  approval: boolean;
  /** Reverse proxies whose X-Forwarded-For is believed. */
  trustedProxies?: string[];
  /** Read-only: the TRUSTED_PROXIES environment variable's entries. */
  environmentProxies?: string[];
  /** Read-only: this request came through a proxy Core does not trust. */
  proxyWarning?: string;
};

const signupModes: [SignupMode, string, string][] = [
  [
    "sso",
    "Through identity providers only",
    "Each provider decides whether it allows self-signup.",
  ],
  [
    "direct",
    "Direct sign-up only",
    "The sign-in page offers a form to create an account with a password.",
  ],
  ["both", "Both", "The form, and providers that allow self-signup."],
  [
    "none",
    "Invitations only",
    "Nobody can create an account without an invitation.",
  ],
];

type Directory = {
  bindDN: string;
  baseDN: string;
  userAttribute: string;
  idAttribute: string;
  filter: string;
  provision: boolean;
  syncMinutes: number;
  groups?: string;
  nestedGroups?: boolean;
};

type Draft = {
  id: string;
  name: string;
  kind: string;
  issuer: string;
  clientId: string;
  enabled: boolean;
  hasSecret: boolean;
  hasCA: boolean;
  directory: Directory;
};

const emptyDirectory: Directory = {
  bindDN: "",
  baseDN: "",
  userAttribute: "uid",
  idAttribute: "entryUUID",
  filter: "(objectClass=person)",
  provision: false,
  syncMinutes: 0,
};

type Template = {
  name: string;
  kind: string;
  issuer: string;
  blurb: string;
  icon: LucideIcon;
  directory?: Partial<Directory>;
};

// Templates fill defaults; tenants, realms and credentials still come from
// the provider.
const templates: Record<string, Template> = {
  oidc: {
    name: "OpenID Connect",
    kind: "oidc",
    issuer: "",
    blurb: "Any standard OIDC provider",
    icon: KeyRound,
  },
  entra: {
    name: "Microsoft Entra ID",
    kind: "oidc",
    issuer: "https://login.microsoftonline.com/TENANT-ID/v2.0",
    blurb: "Work and school accounts",
    icon: Building2,
  },
  google: {
    name: "Google",
    kind: "google",
    issuer: "https://accounts.google.com",
    blurb: "Google Workspace and accounts",
    icon: Globe,
  },
  keycloak: {
    name: "Keycloak",
    kind: "oidc",
    issuer: "https://identity.example.org/realms/workspace",
    blurb: "A Keycloak realm",
    icon: ShieldCheck,
  },
  authentik: {
    name: "Authentik",
    kind: "oidc",
    issuer: "https://identity.example.org/application/o/wemanageit/",
    blurb: "An Authentik application",
    icon: ShieldCheck,
  },
  okta: {
    name: "Okta",
    kind: "oidc",
    issuer: "https://TENANT.okta.com/oauth2/default",
    blurb: "An Okta authorization server",
    icon: ShieldCheck,
  },
  github: {
    name: "GitHub",
    kind: "github",
    issuer: "https://github.com",
    blurb: "GitHub accounts; reports no groups",
    icon: GitBranch,
  },
  saml: {
    name: "SAML 2.0",
    kind: "saml",
    issuer: "",
    blurb: "Shibboleth, ADFS and other SAML identity providers",
    directory: { idAttribute: "", userAttribute: "", filter: "" },
    icon: ShieldCheck,
  },
  ldap: {
    name: "LDAP",
    kind: "ldap",
    issuer: "ldaps://directory.example.org:636",
    blurb: "A directory over LDAPS",
    icon: Network,
  },
  ad: {
    name: "Active Directory",
    kind: "ad",
    issuer: "ldaps://dc.example.org:636",
    blurb: "Domain controllers over LDAPS",
    icon: Network,
    directory: {
      userAttribute: "sAMAccountName",
      idAttribute: "objectGUID",
      filter: "(&(objectCategory=person)(objectClass=user))",
    },
  },
};

function draftFrom(key: string): Draft {
  const t = templates[key];
  return {
    id: "",
    name: t.name,
    kind: t.kind,
    issuer: t.issuer,
    clientId: "",
    enabled: false,
    hasSecret: false,
    hasCA: false,
    directory: { ...emptyDirectory, ...(t.directory ?? {}) },
  };
}

/** Where the provider sends people back, and passkeys' origin. */
export function SignInSettingsPanel({
  settings,
  providers,
  onSaved,
}: {
  settings: SignInSettings | null;
  providers: IdentityProvider[];
  onSaved: () => Promise<void>;
}) {
  const [form, setForm] = useState<SignInSettings | null>(settings),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  useEffect(() => setForm(settings), [settings]);
  if (!form) return null;
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/authentication/settings", "PUT", form);
      await onSaved();
      setNotice("Sign-in settings saved.");
      setError("");
    } catch (err) {
      setError(message(err));
      setNotice("");
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel
      title="Sign-In Settings"
      meta={
        form.publicURL ? (
          <Status tone="good">Public address set</Status>
        ) : (
          <Status tone="warn">No public address</Status>
        )
      }
    >
      <SettingScope scope="instance" value={form} saved={settings} />
      <form className="identity-form-grid" onSubmit={save}>
        <ErrorBox error={error} />
        {notice && (
          <p className="success identity-wide" role="status">
            {notice}
          </p>
        )}
        <Field
          helpDoc="auth"
          label="Public workspace URL"
          hint="The exact HTTPS origin people use, for provider callbacks and passkeys. HTTP localhost is allowed for development."
        >
          <input
            value={form.publicURL}
            placeholder="https://manage.example.org"
            onChange={(e) => setForm({ ...form, publicURL: e.target.value })}
          />
        </Field>
        <fieldset className="identity-checks identity-wide">
          <legend>Who can create an account without an invitation</legend>
          {signupModes.map(([mode, label, hint]) => (
            <label key={mode} className="check identity-choice">
              <input
                type="radio"
                name="signupMode"
                value={mode}
                checked={form.signupMode === mode}
                onChange={() => setForm({ ...form, signupMode: mode })}
              />
              <span>
                {label}
                <HelpTip as="small" doc="auth" className="muted">
                  {hint}
                </HelpTip>
              </span>
            </label>
          ))}
        </fieldset>
        {form.proxyWarning && (
          <p className="error identity-wide" role="alert">
            {form.proxyWarning}
          </p>
        )}
        <Field
          label="Trusted proxies"
          keepHint
          hint={
            "One per line: addresses or CIDRs, private, or cloudflare." +
            (form.environmentProxies?.length
              ? " TRUSTED_PROXIES also trusts: " +
                form.environmentProxies.join(", ") +
                "."
              : "")
          }
        >
          <textarea
            rows={3}
            spellCheck={false}
            placeholder={"172.18.0.0/16\ncloudflare"}
            value={(form.trustedProxies ?? []).join("\n")}
            onChange={(e) =>
              setForm({
                ...form,
                trustedProxies: e.target.value.split(/[\n,]/),
              })
            }
          />
        </Field>
        <fieldset className="identity-checks identity-wide">
          <legend>Approval</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={form.approval}
              onChange={(e) => setForm({ ...form, approval: e.target.checked })}
            />
            Require administrator approval for new accounts
          </label>
        </fieldset>
        {providers.some((p) => p.signup && !isDirectory(p.kind)) && (
          <div className="identity-wide">
            <h3 className="identity-subhead">With the Saved Settings</h3>
            <ul className="plain-list">
              <li>
                {settings?.registration
                  ? "The sign-in page offers direct sign-up."
                  : "The sign-in page offers no direct sign-up."}
              </li>
              {providers
                .filter((p) => p.signup && !isDirectory(p.kind))
                .map((p) => (
                  <li key={p.id}>
                    <strong>{p.name}:</strong> {p.signup!.reason}.
                  </li>
                ))}
            </ul>
          </div>
        )}
        <HelpTip doc="auth" className="muted identity-wide">
          New accounts start as viewers. Invitations work in every mode.
        </HelpTip>
        <div className="form-actions identity-wide">
          <button disabled={busy}>Save Sign-In Settings</button>
        </div>
      </form>
    </Panel>
  );
}

function Section({
  title,
  children,
  meta,
}: {
  title: string;
  children: ReactNode;
  meta?: ReactNode;
}) {
  return (
    <Panel title={title} meta={meta}>
      <div className="identity-form-grid">{children}</div>
    </Panel>
  );
}

/** Connection settings for a new or existing provider: what it is, how
 * WeManageIt reaches it, where groups come from and which CA it trusts. */
export function ConnectionForm({
  provider,
  publicURL,
  onSaved,
  onCancel,
}: {
  provider?: IdentityProvider;
  publicURL: string;
  onSaved: (p: IdentityProvider) => Promise<void> | void;
  onCancel?: () => void;
}) {
  const [template, setTemplate] = useState("oidc"),
    [draft, setDraft] = useState<Draft>(() =>
      provider
        ? {
            id: provider.id,
            name: provider.name,
            kind: provider.kind,
            issuer: provider.issuer,
            clientId: provider.clientId,
            enabled: provider.enabled,
            hasSecret: provider.hasSecret,
            hasCA: provider.hasCA,
            directory: {
              ...emptyDirectory,
              ...(provider.directory as Partial<Directory>),
            },
          }
        : draftFrom("oidc"),
    ),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const directory = isDirectory(draft.kind);
  const dir = (patch: Partial<Directory>) =>
    setDraft({ ...draft, directory: { ...draft.directory, ...patch } });
  const callback =
    draft.id && publicURL ? publicURL + "/auth/callback/" + draft.id : "";
  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      const saved = await api<IdentityProvider>(
        "/authentication/providers" + (draft.id ? "/" + draft.id : ""),
        draft.id ? "PUT" : "POST",
        {
          ...(provider ?? {}),
          ...draft,
          clientSecret: f.get("clientSecret") || "",
          samlMetadataUrl: f.get("samlMetadataUrl") || "",
          samlMetadata: f.get("samlMetadata") || "",
          bindPassword: f.get("bindPassword") || "",
          ca: f.get("ca") || "",
          clearCA: f.get("clearCA") === "on",
        },
      );
      setError("");
      setNotice("Connection saved.");
      await onSaved(saved);
    } catch (err) {
      setError(message(err));
      setNotice("");
    } finally {
      setBusy(false);
    }
  }
  return (
    <form className="identity-detail" onSubmit={save}>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {!draft.id && (
        <Panel title="Provider Type">
          <div
            className="template-grid"
            role="radiogroup"
            aria-label="Provider template"
          >
            {Object.entries(templates).map(([key, t]) => {
              const Icon = t.icon;
              return (
                <label
                  key={key}
                  className={
                    "template-card" + (template === key ? " selected" : "")
                  }
                >
                  <input
                    type="radio"
                    name="template"
                    value={key}
                    checked={template === key}
                    onChange={() => {
                      setTemplate(key);
                      setDraft(draftFrom(key));
                    }}
                  />
                  <Icon size={20} aria-hidden="true" />
                  <span>
                    <strong>{t.name}</strong>
                    <small>{t.blurb}</small>
                  </span>
                </label>
              );
            })}
          </div>
        </Panel>
      )}
      <Section title="Provider">
        <Field
          label="Provider display name"
          hint="Shown on the sign-in button."
        >
          <input
            value={draft.name}
            required
            maxLength={80}
            onChange={(e) => setDraft({ ...draft, name: e.target.value })}
          />
        </Field>
        <Field
          helpDoc="auth"
          label={
            directory
              ? "Directory LDAPS address"
              : draft.kind === "saml"
                ? "Identity provider entity ID"
                : "Issuer address"
          }
          hint={
            draft.id
              ? "Fixed once saved: it is part of every identity's namespace. Add another provider to change it."
              : draft.kind === "saml"
                ? "Leave empty to take it from the metadata."
                : "The provider's exact issuer. Replace example hostnames and tenant IDs."
          }
        >
          <input
            value={draft.issuer}
            required={draft.kind !== "saml"}
            disabled={
              !!draft.id || draft.kind === "github" || draft.kind === "google"
            }
            onChange={(e) => setDraft({ ...draft, issuer: e.target.value })}
          />
        </Field>
      </Section>
      {draft.kind === "saml" ? (
        <Section title="SAML">
          <Field
            helpDoc="auth"
            label="Identity provider metadata URL"
            hint="Fetched again daily, so a new signing certificate is picked up. Or paste the metadata below."
          >
            <input name="samlMetadataUrl" type="url" />
          </Field>
          <Field
            helpDoc="auth"
            label="Identity provider metadata (XML)"
            hint={
              draft.id
                ? "Leave both empty to keep the current metadata."
                : undefined
            }
          >
            <textarea name="samlMetadata" rows={4} spellCheck={false} />
          </Field>
          <Field
            helpDoc="auth"
            label="Subject attribute (optional)"
            hint="An attribute to use as the stable subject instead of the NameID. Fixed once saved."
          >
            <input
              value={draft.directory.idAttribute}
              disabled={!!draft.id}
              onChange={(e) => dir({ idAttribute: e.target.value.trim() })}
            />
          </Field>
          <div className="identity-wide callback-field">
            <span className="callback-label">Service provider metadata</span>
            {draft.id && publicURL ? (
              <span className="callback-value">
                <code>
                  {publicURL + "/auth/saml/" + draft.id + "/metadata"}
                </code>
                <button
                  type="button"
                  className="icon-button"
                  aria-label="Copy the service provider metadata URL"
                  onClick={() =>
                    void navigator.clipboard?.writeText(
                      publicURL + "/auth/saml/" + draft.id + "/metadata",
                    )
                  }
                >
                  <Copy size={16} aria-hidden="true" />
                </button>
              </span>
            ) : (
              <span className="muted">
                {publicURL
                  ? "Shown after saving. Give it (or its entity ID and ACS URL) to the identity provider."
                  : "Set the public workspace URL first; the service provider's identity is built from it."}
              </span>
            )}
          </div>
        </Section>
      ) : directory ? (
        <Section
          title="Directory Search"
          meta={
            provider &&
            (provider.syncError ? (
              <Status tone="bad">Sync failing</Status>
            ) : provider.lastSync ? (
              <Ago at={provider.lastSync} prefix="synced " />
            ) : undefined)
          }
        >
          <Field label="Search bind DN">
            <input
              value={draft.directory.bindDN}
              required
              onChange={(e) => dir({ bindDN: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="auth"
            label="Search bind password"
            hint={
              draft.hasSecret
                ? "Leave blank to keep the saved password; rotate it under Credentials."
                : undefined
            }
          >
            <input
              name="bindPassword"
              type="password"
              autoComplete="new-password"
              required={!draft.hasSecret}
            />
          </Field>
          <Field label="Search base DN">
            <input
              value={draft.directory.baseDN}
              required
              onChange={(e) => dir({ baseDN: e.target.value })}
            />
          </Field>
          <Field
            label="Directory user filter"
            keepHint
            hint="Accounts outside it are disabled at the next full sync."
          >
            <input
              value={draft.directory.filter}
              required
              onChange={(e) => dir({ filter: e.target.value })}
            />
          </Field>
          <Field label="Directory username attribute">
            <input
              value={draft.directory.userAttribute}
              required
              onChange={(e) => dir({ userAttribute: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="auth"
            label="Immutable ID attribute"
            hint="entryUUID for LDAP, objectGUID for Active Directory. Fixed once saved."
          >
            <input
              value={draft.directory.idAttribute}
              required
              disabled={!!draft.id}
              onChange={(e) => dir({ idAttribute: e.target.value })}
            />
          </Field>
          <Field
            label="Automatic synchronization (minutes)"
            hint="0 turns it off; otherwise 15–1440."
          >
            <input
              type="number"
              min={0}
              max={1440}
              value={draft.directory.syncMinutes}
              onChange={(e) => dir({ syncMinutes: Number(e.target.value) })}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={draft.directory.provision}
              onChange={(e) => dir({ provision: e.target.checked })}
            />
            Provision directory users as viewers
          </label>
        </Section>
      ) : (
        <Section title="Client">
          <Field
            helpDoc="auth"
            label="OAuth client ID"
            hint={draft.id ? "Fixed once saved." : undefined}
          >
            <input
              value={draft.clientId}
              required
              disabled={!!draft.id}
              onChange={(e) => setDraft({ ...draft, clientId: e.target.value })}
            />
          </Field>
          <Field
            helpDoc="auth"
            label="OAuth client secret"
            hint={
              draft.hasSecret
                ? "Leave blank to keep the saved secret; rotate it under Credentials."
                : undefined
            }
          >
            <input
              name="clientSecret"
              type="password"
              autoComplete="new-password"
              required={!draft.hasSecret}
            />
          </Field>
          <div className="identity-wide callback-field">
            <span className="callback-label">Callback URL</span>
            {callback ? (
              <span className="callback-value">
                <code>{callback}</code>
                <button
                  type="button"
                  className="icon-button"
                  aria-label="Copy the callback URL"
                  onClick={() => void navigator.clipboard?.writeText(callback)}
                >
                  <Copy size={16} aria-hidden="true" />
                </button>
              </span>
            ) : (
              <span className="muted">
                {publicURL
                  ? "Shown after saving. Register it with the provider."
                  : "Set the public workspace URL first; the callback is built from it."}
              </span>
            )}
          </div>
        </Section>
      )}
      {draft.kind !== "github" && (
        <Section title="Groups">
          <Field
            helpDoc="auth"
            label={
              directory
                ? "Group attribute (optional)"
                : draft.kind === "saml"
                  ? "Groups attribute (optional)"
                  : "Groups claim (optional)"
            }
            hint={
              directory
                ? "The attribute listing a person's groups, such as memberOf. Role mappings match its values exactly."
                : draft.kind === "saml"
                  ? "The attribute listing a person's groups. Role mappings match its values exactly; prefer stable group IDs."
                  : "The ID token claim listing a person's groups, such as groups. Role mappings match its values exactly; prefer stable group IDs."
            }
          >
            <input
              value={draft.directory.groups ?? ""}
              maxLength={256}
              onChange={(e) => dir({ groups: e.target.value.trim() })}
            />
          </Field>
          {draft.kind === "ad" && draft.directory.groups && (
            <label className="check">
              <input
                type="checkbox"
                checked={!!draft.directory.nestedGroups}
                onChange={(e) => dir({ nestedGroups: e.target.checked })}
              />
              Include nested groups (a failed lookup leaves access unchanged)
            </label>
          )}
        </Section>
      )}
      <Section title="Trust">
        <Field
          helpDoc="auth"
          label="Private CA certificate (optional)"
          hint={
            draft.hasCA
              ? "A private CA is saved. Leave blank to keep it."
              : "PEM certificate for a private provider. Certificate checks stay on."
          }
        >
          <textarea name="ca" rows={3} spellCheck={false} />
        </Field>
        {draft.hasCA && (
          <label className="check">
            <input name="clearCA" type="checkbox" />
            Remove saved private CA
          </label>
        )}
      </Section>
      <div className="connection-actions">
        <label className="check">
          <input
            type="checkbox"
            checked={draft.enabled}
            onChange={(e) => setDraft({ ...draft, enabled: e.target.checked })}
          />
          {draft.enabled
            ? "Enabled: shown on the sign-in page"
            : "Enable this identity provider"}
        </label>
        <div className="form-actions">
          {onCancel && (
            <button type="button" disabled={busy} onClick={onCancel}>
              Cancel
            </button>
          )}
          <button className="primary" disabled={busy}>
            Save Identity Provider
          </button>
        </div>
      </div>
      {!draft.id && (
        <HelpTip doc="auth" className="muted">
          Tip: leave it disabled, save, then use Test sign-in on the
          provider&apos;s page before enabling it.
        </HelpTip>
      )}
    </form>
  );
}

/** A new provider, as its own page. */
export function NewProvider({
  publicURL,
  onBack,
  onCreated,
}: {
  publicURL: string;
  onBack: () => void;
  onCreated: (id: string) => Promise<void>;
}) {
  return (
    <>
      <Breadcrumbs
        items={[
          { label: "Security & Access" },
          { label: "Identity & Access", onClick: onBack },
          { label: "Add Provider" },
        ]}
      />
      <header className="resource-head">
        <div className="resource-head-row">
          <div className="resource-identity">
            <div className="resource-title">
              <h1>Add an Identity Provider</h1>
            </div>
          </div>
        </div>
      </header>
      <ConnectionForm
        publicURL={publicURL}
        onSaved={(p) => onCreated(p.id)}
        onCancel={onBack}
      />
    </>
  );
}

/** Synchronizes a directory now. */
export function SyncDirectory({
  p,
  onDone,
}: {
  p: IdentityProvider;
  onDone: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false),
    [result, setResult] = useState(""),
    [error, setError] = useState("");
  if (!isDirectory(p.kind)) return null;
  return (
    <div className="button-row">
      <button
        type="button"
        disabled={busy || !p.enabled}
        title={p.enabled ? undefined : "Enable the provider to synchronize"}
        onClick={() =>
          void (async () => {
            setBusy(true);
            try {
              const r = await api<{ accounts: number }>(
                `/authentication/providers/${p.id}/sync`,
                "POST",
                {},
              );
              setResult(
                `Synchronized: ${r.accounts} directory accounts scanned.`,
              );
              setError("");
              await onDone();
            } catch (e) {
              setError(message(e));
            } finally {
              setBusy(false);
            }
          })()
        }
      >
        <RefreshCw size={16} aria-hidden="true" />
        Sync Directory
      </button>
      {result && <span role="status">{result}</span>}
      {error && <Status tone="bad">{error}</Status>}
    </div>
  );
}

export { kindNames };
