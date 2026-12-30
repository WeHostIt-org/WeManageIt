// A tenant's Sign-In page (docs/TENANTS.md, "Sign-In"): the ways its people
// sign in, its own identity provider, the roles that provider's groups give
// and the email domains it proved. Only Tenant Owners change them.
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { Link2, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  StateIcon,
  TableWrap,
} from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import { CopyValue } from "./brand";
import { Dialog, RoleOptions, useOwnRoles } from "./roles";
import { PanelTitle } from "./title";
import {
  roleLabel,
  type EmailDomain,
  type SignInSettings,
  type TenancyMe,
  type TenantProvider,
} from "./types";

const kindLabel = { oidc: "OpenID Connect", saml: "SAML 2.0" };
const groupRoles = ["admin", "operator", "billing", "viewer"];

type Change = (path: string, method: string, body?: unknown) => Promise<void>;

export function SignInPanel({ readOnly }: { readOnly: boolean }) {
  const [s, setS] = useState<SignInSettings | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<SignInSettings>("/tenant/sign-in")
      .then(setS)
      .catch((e) => setError(message(e)));
    // A test sign-in came back here; its result is on the page.
    const q = new URLSearchParams(location.search);
    if (q.get("tenant") === "sign-in") {
      q.delete("tenant");
      const rest = q.toString();
      history.replaceState(null, "", location.pathname + (rest && "?" + rest));
    }
  }, []);
  // Every change answers with the whole page's settings.
  const change: Change = async (path, method, body) => {
    setNotice("");
    setS(await api<SignInSettings>("/tenant/sign-in" + path, method, body));
    setError("");
  };
  async function act(run: () => Promise<void>, done = "") {
    setBusy(true);
    try {
      await run();
      setNotice(done);
    } catch (e) {
      setNotice("");
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!s)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <p aria-busy="true">Loading…</p>
    );
  const locked = readOnly || !s.canEdit;
  const shared = { s, locked, busy, act, change };
  return (
    <>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <section className="panel tenancy-panel" aria-labelledby="sign-in-title">
        <PanelTitle id="sign-in-title">Sign-In</PanelTitle>
        {s.available ? (
          <>
            <h2>Sign-In Address</h2>
            <p className="muted">Give this address to your people.</p>
            <CopyValue label="Sign-in address" value={s.address} />
          </>
        ) : (
          <p className="muted">
            Your provider has not set this installation&apos;s public address
            yet. Ask them to, under Authentication, before you add an identity
            provider.
          </p>
        )}
        {!s.canEdit && (
          <p className="muted">
            Only a Tenant Owner can change how people sign in.
          </p>
        )}
      </section>
      <Ways {...shared} />
      <Provider {...shared} />
      <Groups {...shared} />
      <Domains {...shared} />
    </>
  );
}

type Shared = {
  s: SignInSettings;
  locked: boolean;
  busy: boolean;
  act: (run: () => Promise<void>, done?: string) => Promise<void>;
  change: Change;
};

/** The provider as its form sends it; secrets left out stay as stored. */
const asInput = (p: TenantProvider) => ({
  name: p.name,
  kind: p.kind,
  issuer: p.kind === "oidc" ? p.issuer : "",
  clientId: p.kind === "oidc" ? p.clientId : "",
  enabled: p.enabled,
  groupsClaim: p.groupsClaim,
  joinRole: p.joinRole,
  domainsOnly: p.domainsOnly,
  trustMfa: p.trustMfa,
  version: p.version,
});

function Ways({ s, locked, busy, act, change }: Shared) {
  const p = s.provider;
  async function platform(on: boolean) {
    if (
      !on &&
      !(await confirmAction({
        title: "Turn Platform Sign-In Off?",
        body:
          `From their next click, everyone but Tenant Owners must sign in with ${p?.name}. People who have not connected their account yet can still open Your Account to do so.` +
          (s.others
            ? ` ${s.others.toLocaleString()} ${s.others === 1 ? "member is" : "members are"} in other tenants too: they cannot connect, and lose access to this one.`
            : ""),
        confirmLabel: "Turn Off",
        danger: true,
      }))
    )
      return;
    await act(
      () => change("/required", "PUT", { required: !on }),
      on ? "Platform sign-in is on." : "Platform sign-in is off.",
    );
  }
  async function own(on: boolean) {
    if (
      !on &&
      !(await confirmAction({
        title: `Turn “${p!.name}” Off?`,
        body: "People who signed in with it are signed out now. Those without a password here cannot sign in until it is on again.",
        confirmLabel: "Turn Off",
        danger: true,
      }))
    )
      return;
    await act(
      () => change("/provider", "PUT", { ...asInput(p!), enabled: on }),
      on ? `${p!.name} is on.` : `${p!.name} is off.`,
    );
  }
  return (
    <section className="panel tenancy-panel" aria-labelledby="ways-title">
      <h2 id="ways-title">Ways to Sign In</h2>
      <fieldset disabled={locked || busy} aria-labelledby="ways-title">
        <label className="check">
          <input
            type="checkbox"
            checked={!s.required}
            // Off only while the other way is on.
            disabled={!s.required && !p?.enabled}
            onChange={(e) => void platform(e.target.checked)}
          />{" "}
          Platform Sign-In
        </label>
        <p className="muted">
          The platform&apos;s own accounts and its shared identity providers.
          Tenant Owners can always use it, so nobody is locked out.
        </p>
        <label className="check">
          <input
            type="checkbox"
            checked={!!p?.enabled}
            disabled={!p || s.required}
            onChange={(e) => void own(e.target.checked)}
          />{" "}
          Your Own Identity Provider
        </label>
        <p className="muted">
          {p
            ? s.required
              ? "Members sign in with the account they have at your organization. Turn platform sign-in on first to turn this off."
              : "Members sign in with the account they have at your organization."
            : "Add your identity provider below to turn this on."}
        </p>
      </fieldset>
    </section>
  );
}

function Provider({ s, locked, busy, act, change }: Shared) {
  const p = s.provider;
  const [adding, setAdding] = useState(false),
    [kind, setKind] = useState<"oidc" | "saml">("oidc");
  const shown = p?.kind ?? kind;
  function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const text = (name: string) => String(f.get(name) ?? "").trim();
    void act(
      async () => {
        await change("/provider", "PUT", {
          name: text("name"),
          kind: shown,
          issuer: text("issuer"),
          clientId: text("clientId"),
          clientSecret: String(f.get("clientSecret") ?? ""),
          ca: String(f.get("ca") ?? ""),
          metadata: text("metadata"),
          groupsClaim: text("groupsClaim"),
          joinRole: text("joinRole"),
          domainsOnly: f.get("domainsOnly") === "on",
          trustMfa: f.get("trustMfa") === "on",
          enabled: p?.enabled ?? false,
          version: p?.version ?? 0,
        });
        setAdding(false);
      },
      p
        ? "Saved. Test the sign-in again."
        : "Added. Test it, then turn it on under Ways to Sign In.",
    );
  }
  async function remove() {
    if (
      await confirmAction({
        title: `Remove “${p!.name}”?`,
        body: `${p!.people.toLocaleString()} ${p!.people === 1 ? "person signs" : "people sign"} in with it. They are signed out and lose the connection; their accounts and roles stay. Adding a provider again starts from nothing.`,
        confirmLabel: "Remove Provider",
        danger: true,
      })
    )
      await act(() => change("/provider", "DELETE"), "Removed.");
  }
  const test = () =>
    act(async () => {
      const r = await api<{ url: string }>("/tenant/sign-in/test", "POST", {});
      location.assign(r.url);
    });
  if (!p && !adding)
    return (
      <section className="panel tenancy-panel" aria-labelledby="provider-title">
        <h2 id="provider-title">Your Identity Provider</h2>
        <Empty
          title="No Identity Provider"
          action={
            !locked && (
              <button
                type="button"
                className="primary"
                disabled={!s.available}
                onClick={() => setAdding(true)}
              >
                <Plus size={16} aria-hidden="true" /> Add Identity Provider
              </button>
            )
          }
        >
          Connect the one your organization uses, over OpenID Connect or SAML
          2.0, such as Microsoft Entra ID, Okta, Google Workspace, authentik or
          Keycloak.
        </Empty>
      </section>
    );
  const redirect = p
    ? p.redirectUrl
    : shown === "saml"
      ? s.next?.acsUrl
      : s.next?.redirectUrl;
  const metadata = p
    ? p.metadataUrl
    : shown === "saml"
      ? s.next?.metadataUrl
      : "";
  return (
    <section className="panel tenancy-panel" aria-labelledby="provider-title">
      <div className="tenancy-panel-head">
        <h2 id="provider-title">Your Identity Provider</h2>
        {p && !locked && (
          <div className="tenancy-actions">
            <button type="button" disabled={busy} onClick={() => void test()}>
              Test Sign-In
            </button>
            <button type="button" disabled={busy} onClick={() => void remove()}>
              Remove
            </button>
          </div>
        )}
      </div>
      {p && <Health p={p} />}
      <form onSubmit={save} key={p?.version ?? "new"}>
        <fieldset disabled={locked || busy} className="tenancy-form-grid">
          <Field
            label="Kind"
            hint={p ? "Remove the provider to change it." : undefined}
            keepHint
          >
            <select
              name="kind"
              value={shown}
              disabled={!!p}
              onChange={(e) => setKind(e.target.value as "oidc" | "saml")}
            >
              {Object.entries(kindLabel).map(([id, label]) => (
                <option key={id} value={id}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Button text"
            hint="Shown after “Continue with” on your sign-in page."
            keepHint
          >
            <input
              name="name"
              required
              maxLength={60}
              autoComplete="off"
              placeholder="Example Organization"
              defaultValue={p?.name}
            />
          </Field>
          <div className="tenancy-wide">
            <h3>Register These at Your Provider</h3>
            <p className="muted">
              {shown === "saml"
                ? "The assertion consumer service (ACS) address, then the entity ID, which is also the metadata address once the provider is added."
                : "The redirect address, also called the callback address."}
            </p>
            {redirect && (
              <CopyValue
                label={shown === "saml" ? "ACS address" : "Redirect address"}
                value={redirect}
              />
            )}
            {metadata && <CopyValue label="Entity ID" value={metadata} />}
          </div>
          {shown === "oidc" ? (
            <>
              <Field
                label="Issuer address"
                hint={
                  p
                    ? "Remove the provider to change it."
                    : "Starts with https://, without /.well-known at the end."
                }
                keepHint
              >
                <input
                  name="issuer"
                  type="url"
                  required
                  readOnly={!!p}
                  maxLength={2000}
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="https://login.example.com"
                  defaultValue={p?.issuer}
                />
              </Field>
              <Field
                label="Client ID"
                hint={p ? "Remove the provider to change it." : undefined}
                keepHint
              >
                <input
                  name="clientId"
                  required
                  readOnly={!!p}
                  maxLength={500}
                  autoComplete="off"
                  spellCheck={false}
                  defaultValue={p?.clientId}
                />
              </Field>
              <Field
                label="Client secret"
                hint={p ? "Leave empty to keep the stored one." : undefined}
                keepHint
              >
                <input
                  name="clientSecret"
                  type="password"
                  required={!p}
                  autoComplete="new-password"
                />
              </Field>
            </>
          ) : (
            <div className="tenancy-wide">
              <Field
                label="Provider metadata"
                hint={
                  p
                    ? "Leave empty to keep what is stored."
                    : "Its https:// address, which keeps the certificates current, or the XML itself."
                }
                keepHint
              >
                <textarea
                  name="metadata"
                  rows={4}
                  required={!p}
                  spellCheck={false}
                  placeholder="https://login.example.com/metadata.xml"
                />
              </Field>
            </div>
          )}
          <Field
            label="New people join as"
            hint="A person whose groups give a role gets that one instead."
            keepHint
          >
            <select name="joinRole" defaultValue={p?.joinRole ?? "none"}>
              <option value="none">Nobody: Invitation Only</option>
              <option value="viewer">{roleLabel("viewer")}</option>
              <option value="operator">{roleLabel("operator")}</option>
            </select>
          </Field>
          <Field
            label="Groups claim (optional)"
            hint="Where the provider lists a person's groups, such as groups."
            keepHint
          >
            <input
              name="groupsClaim"
              maxLength={200}
              autoComplete="off"
              spellCheck={false}
              placeholder="groups"
              defaultValue={p?.groupsClaim}
            />
          </Field>
          <div className="tenancy-wide">
            <label className="check">
              <input
                type="checkbox"
                name="domainsOnly"
                defaultChecked={p?.domainsOnly ?? true}
              />{" "}
              Only People With a Verified Email Domain
            </label>
            <label className="check">
              <input
                type="checkbox"
                name="trustMfa"
                defaultChecked={p?.trustMfa}
              />{" "}
              Accept the Provider&apos;s Second Factor
            </label>
            <p className="muted">
              When the provider says it checked one, nobody is asked for another
              here.
            </p>
            <details>
              <summary>Private Certificate Authority</summary>
              <Field
                label="Certificate authority (PEM, optional)"
                hint={
                  p
                    ? "Leave empty to keep what is stored."
                    : "Only for a provider whose certificate a public authority did not sign."
                }
                keepHint
              >
                <textarea name="ca" rows={4} spellCheck={false} />
              </Field>
            </details>
          </div>
          {!locked && (
            <div className="form-actions tenancy-wide">
              {!p && (
                <button type="button" onClick={() => setAdding(false)}>
                  Cancel
                </button>
              )}
              <button className="primary">
                {p ? "Save Provider" : "Add Provider"}
              </button>
            </div>
          )}
        </fieldset>
      </form>
    </section>
  );
}

/** Health says how the last test and the last real sign-in went. */
function Health({ p }: { p: TenantProvider }) {
  const t = p.health.test;
  let line: { state: "good" | "warn" | "bad"; text: ReactNode };
  if (!t)
    line = {
      state: "warn",
      text: "Not tested yet. A test signs you in there and shows what would happen; it changes nothing.",
    };
  else if (t.version !== p.version)
    line = {
      state: "warn",
      text: "The settings changed since the last test. Test the sign-in again.",
    };
  else if (!t.ok)
    line = {
      state: "bad",
      text: (
        <>
          The test by {t.by} failed <Ago at={t.at} />
          {t.error ? ": " + t.error : ""}.
        </>
      ),
    };
  else
    line = {
      state: t.allowed ? "good" : "warn",
      text: (
        <>
          Tested <Ago at={t.at} /> by {t.by}, as {t.email || "no email address"}
          {t.groups.length
            ? `, in the groups ${t.groups.join(", ")}`
            : ", without groups"}
          .{" "}
          {t.allowed
            ? t.role
              ? `Someone new like this joins as ${roleLabel(t.role, t.roleName)}.`
              : "Someone new like this can join once invited."
            : "Someone new like this would be refused: check the verified domains, the groups and who may join."}
        </>
      ),
    };
  const failed =
    p.health.lastFailure &&
    (!p.health.lastSuccess || p.health.lastFailure > p.health.lastSuccess);
  return (
    <>
      <div className={"tenancy-banner state-surface state-" + line.state}>
        <StateIcon state={line.state} /> <span>{line.text}</span>
      </div>
      <p className="muted">
        {p.people.toLocaleString()}{" "}
        {p.people === 1 ? "person signs" : "people sign"} in with it.{" "}
        {p.health.lastSuccess && (
          <>
            Last sign-in <Ago at={p.health.lastSuccess} />.{" "}
          </>
        )}
        {failed && (
          <>
            The last attempt failed <Ago at={p.health.lastFailure!} />:{" "}
            {p.health.lastError}
          </>
        )}
      </p>
    </>
  );
}

function Groups({ s, locked, busy, act, change }: Shared) {
  const [edit, setEdit] = useState<{ group: string; role: string } | null>(
    null,
  );
  const own = useOwnRoles(!locked);
  async function remove(m: SignInSettings["mappings"][number]) {
    if (
      await confirmAction({
        title: `Remove the Mapping for “${m.group}”?`,
        body: "People who have their role from it get the role of their other groups, or of new people, at their next sign-in.",
        confirmLabel: "Remove Mapping",
        danger: true,
      })
    )
      await act(() => change("/mappings/" + m.id, "DELETE"));
  }
  return (
    <section className="panel tenancy-panel" aria-labelledby="groups-title">
      <div className="tenancy-panel-head">
        <h2 id="groups-title">Groups From the Provider</h2>
        {!locked && (
          <button
            type="button"
            disabled={busy}
            onClick={() => setEdit({ group: "", role: "viewer" })}
          >
            <Plus size={16} aria-hidden="true" /> Add Mapping
          </button>
        )}
      </div>
      <p className="muted">
        At each sign-in a person gets the highest role that matches. Groups
        never make or change a Tenant Owner.
      </p>
      {s.mappings.length === 0 ? (
        <Empty title="No Mappings">
          New people join with the role chosen above, and you change roles under
          Members.
        </Empty>
      ) : (
        <TableWrap label="Groups from the provider">
          <table>
            <thead>
              <tr>
                <th scope="col">Provider Group</th>
                <th scope="col">Gives</th>
                <th scope="col">Members</th>
                {!locked && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {s.mappings.map((m) => (
                <tr key={m.id}>
                  <td className="mono">{m.group}</td>
                  <td>{roleLabel(m.role, m.roleName)}</td>
                  <td>{m.members.toLocaleString()}</td>
                  {!locked && (
                    <td>
                      <div className="tenancy-actions">
                        <button
                          type="button"
                          disabled={busy}
                          aria-label={`Edit ${m.group}`}
                          onClick={() => setEdit(m)}
                        >
                          Edit
                        </button>
                        <button
                          type="button"
                          disabled={busy}
                          aria-label={`Remove ${m.group}`}
                          onClick={() => void remove(m)}
                        >
                          Remove
                        </button>
                      </div>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {edit && (
        <Dialog
          title={edit.group ? "Edit Mapping" : "Add Mapping"}
          submit="Save Mapping"
          onClose={() => setEdit(null)}
          onSubmit={async (f) => {
            await change("/mappings", "PUT", {
              group: f.get("group"),
              role: f.get("role"),
            });
            setEdit(null);
          }}
        >
          <Field
            label="Provider group"
            hint="Exactly as the provider sends it; some send an ID instead of a name. A test sign-in shows yours."
            keepHint
          >
            <input
              name="group"
              required
              maxLength={256}
              readOnly={!!edit.group}
              autoComplete="off"
              spellCheck={false}
              defaultValue={edit.group}
            />
          </Field>
          <Field label="Gives">
            <select name="role" defaultValue={edit.role}>
              <RoleOptions
                builtIn={groupRoles}
                own={own}
                now={{ role: edit.role }}
              />
            </select>
          </Field>
        </Dialog>
      )}
    </section>
  );
}

const domainState = (d: EmailDomain) =>
  d.verifiedAt
    ? d.failingSince
      ? { tone: "bad" as const, text: "Verified, Record Missing" }
      : { tone: "good" as const, text: "Verified" }
    : { tone: "warn" as const, text: "Waiting for the DNS Record" };

function Domains({ s, locked, busy, act, change }: Shared) {
  const [adding, setAdding] = useState(false),
    [shown, setShown] = useState("");
  const record = s.domains.find((d) => d.id === shown);
  async function remove(d: EmailDomain) {
    if (
      await confirmAction({
        title: `Remove “${d.domain}”?`,
        body: "Its addresses stop leading to your sign-in, and nobody new joins with one. Nobody is signed out.",
        confirmLabel: "Remove Domain",
        danger: true,
      })
    )
      await act(() => change("/domains/" + d.id, "DELETE"));
  }
  const check = (d: EmailDomain) =>
    act(() => change(`/domains/${d.id}/check`, "POST", {}));
  return (
    <section className="panel tenancy-panel" aria-labelledby="email-title">
      <div className="tenancy-panel-head">
        <h2 id="email-title">Email Domains</h2>
        {!locked && (
          <button type="button" disabled={busy} onClick={() => setAdding(true)}>
            <Plus size={16} aria-hidden="true" /> Add Domain
          </button>
        )}
      </div>
      <p className="muted">
        Someone who types an address from a verified domain on the main sign-in
        page is sent to your identity provider.
      </p>
      {s.domains.length === 0 ? (
        <Empty title="No Email Domains">
          Prove that you own your organization&apos;s domain with a DNS record.
        </Empty>
      ) : (
        <TableWrap label="Email domains">
          <table>
            <thead>
              <tr>
                <th scope="col">Domain</th>
                <th scope="col">State</th>
                <th scope="col">Checked</th>
                {!locked && <th scope="col">Actions</th>}
              </tr>
            </thead>
            <tbody>
              {s.domains.map((d) => (
                <tr key={d.id}>
                  <td className="mono">{d.domain}</td>
                  <td>
                    <Status tone={domainState(d).tone}>
                      {domainState(d).text}
                    </Status>
                    {d.checkError && (
                      <div className="muted">{d.checkError}</div>
                    )}
                  </td>
                  <td>{d.checkedAt ? <Ago at={d.checkedAt} /> : "Not Yet"}</td>
                  {!locked && (
                    <td>
                      <div className="tenancy-actions">
                        <button
                          type="button"
                          aria-label={`Show the record of ${d.domain}`}
                          onClick={() => setShown(d.id)}
                        >
                          Show Record
                        </button>
                        <button
                          type="button"
                          disabled={busy}
                          aria-label={`Check ${d.domain} now`}
                          onClick={() => void check(d)}
                        >
                          Check Now
                        </button>
                        <button
                          type="button"
                          disabled={busy}
                          aria-label={`Remove ${d.domain}`}
                          onClick={() => void remove(d)}
                        >
                          Remove
                        </button>
                      </div>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {adding && (
        <Dialog
          title="Add Email Domain"
          submit="Add Domain"
          onClose={() => setAdding(false)}
          onSubmit={async (f) => {
            await change("/domains", "POST", { domain: f.get("domain") });
            setAdding(false);
          }}
        >
          <Field
            label="Domain"
            hint="The part after the @ of your people's addresses."
            keepHint
          >
            <input
              name="domain"
              required
              maxLength={253}
              autoComplete="off"
              spellCheck={false}
              placeholder="example.com"
            />
          </Field>
        </Dialog>
      )}
      {record && (
        <Modal
          title={
            record.verifiedAt
              ? `Record of ${record.domain}`
              : `Verify ${record.domain}`
          }
          onClose={() => setShown("")}
        >
          <p>
            Add this TXT record at your DNS provider. It is checked every hour,
            and every day once it was found.
          </p>
          <strong>Name</strong>
          <CopyValue label="Record name" value={record.recordName} />
          <strong>Value</strong>
          <CopyValue label="Record value" value={record.recordValue} />
          <Status tone={domainState(record).tone}>
            {domainState(record).text}
          </Status>
          {record.checkError && <p className="muted">{record.checkError}</p>}
          <p className="muted">
            A domain belongs to one tenant only. If the record is gone for 7
            days, the domain stops leading here; nobody is signed out.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setShown("")}>
              Close
            </button>
            <button
              type="button"
              className="primary"
              disabled={busy}
              onClick={() => void check(record)}
            >
              Check Now
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}

/** ConnectPanel lets a member connect their account to the tenant's own
 * identity provider. */
export function ConnectPanel({ me }: { me: TenancyMe }) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const s = me.signIn;
  if (!s) return null;
  async function connect() {
    setBusy(true);
    try {
      const r = await api<{ url: string }>(
        "/tenancy/sign-in/connect",
        "POST",
        {},
      );
      location.assign(r.url);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <section className="panel tenancy-panel" aria-labelledby="connect-title">
      <div className="tenancy-panel-head">
        <h2 id="connect-title">{s.name}</h2>
        {s.connected && <Status tone="good">Connected</Status>}
      </div>
      <ErrorBox error={error} />
      <p className="muted">
        {s.connected
          ? `You can sign in to ${me.current?.name} with ${s.name}.${s.required ? " This tenant requires it: if you see none of its pages, sign out, then in again with it." : ""}`
          : s.canConnect
            ? `This tenant has its own identity provider. Connect your account to sign in with it${s.required ? ", which this tenant requires" : ""}. Your account then belongs to this tenant only.`
            : `This tenant has its own identity provider. You are in other tenants too, so your account cannot be connected to it${s.required ? ", and this tenant requires it: ask a Tenant Owner for a second account" : ""}.`}
      </p>
      {s.canConnect && (
        <div className="tenancy-actions">
          <button
            type="button"
            className={s.required ? "primary" : undefined}
            disabled={busy}
            onClick={() => void connect()}
          >
            <Link2 size={16} aria-hidden="true" /> Connect {s.name}
          </button>
        </div>
      )}
    </section>
  );
}
