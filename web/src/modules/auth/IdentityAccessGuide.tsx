import { useEffect, useMemo, useState, type FormEvent } from "react";
import { FlaskConical, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import {
  isDirectory,
  reportsClaims,
  type Evaluation,
  type IdentityProvider,
  type Mapping,
  type WorkspaceRef,
} from "./identityTypes";
import { currentEdition } from "../../lib/edition";

type ClaimHints = {
  claim: string;
  values: { value: string; people: number }[];
  looksLikeIds: boolean;
};
type AccessHints = {
  groupsClaim: string;
  claims: ClaimHints[];
  recent: { userId: string; username: string; lastLogin: string | null }[];
  incomplete: number;
  unread: number;
  sampled: number;
};
type Team = { id: string; name: string; role: string; everyone: boolean };
type Simulation = {
  subject: Evaluation & { groups?: Record<string, boolean> };
};

const instanceRoles: [string, string][] = [
  ["viewer", "Viewer"],
  ["operator", "Operator"],
  ["admin", "Administrator"],
];
const workspaceRoles: [string, string][] = [
  ["viewer", "viewer"],
  ["operator", "operator"],
  ["developer", "developer"],
  ["admin", "admin"],
];

/** A rule the guided table can show: allow, matching one value of the
 * groups claim or of one other list claim. Others stay in Role mappings. */
function simpleRule(r: Mapping): { claim: string; value: string } | null {
  if (r.effect !== "allow") return null;
  const conds = r.conditions ?? [];
  if (r.group && conds.length === 0) return { claim: "", value: r.group };
  if (
    !r.group &&
    conds.length === 1 &&
    conds[0].op === "contains" &&
    conds[0].values?.length === 1
  )
    return { claim: conds[0].claim, value: conds[0].values[0] };
  return null;
}

function accessWords(r: Mapping, workspaces: WorkspaceRef[]) {
  if (r.target.startsWith("group:")) return "Member of " + r.targetName;
  if (r.target.startsWith("workspace:")) {
    const ws = workspaces.find((w) => "workspace:" + w.id === r.target);
    return `${ws?.name ?? r.targetName}: workspace ${r.role}`;
  }
  return instanceRoles.find(([v]) => v === r.role)?.[1] ?? r.role;
}

/** Which provider is this, for setup hints. */
function vendor(p: IdentityProvider) {
  const i = p.issuer.toLowerCase();
  if (i.includes("/application/o/")) return "authentik";
  if (i.includes("/realms/")) return "keycloak";
  if (i.includes("login.microsoftonline.com")) return "entra";
  if (i.includes("okta.com")) return "okta";
  return "";
}

function ClaimSetupHint({ p, claim }: { p: IdentityProvider; claim: string }) {
  const v = vendor(p);
  if (v === "authentik")
    return claim === "groups" ? (
      <p className="muted identity-note">
        Authentik sends <code>groups</code> with its default{" "}
        <strong>profile</strong> scope. If it is missing, check that the
        provider in Authentik includes that scope mapping.
      </p>
    ) : (
      <p className="muted identity-note">
        Authentik does not send <code>{claim}</code> by default. In Authentik,
        add a scope mapping under Customization → Property Mappings that returns
        it (for example <code>{`return {"${claim}": [...]}`}</code>), add the
        mapping to this provider&apos;s scopes, and request that scope under
        Connection.
      </p>
    );
  if (v === "keycloak")
    return (
      <p className="muted identity-note">
        In Keycloak, add a mapper to the client&apos;s dedicated scope: Group
        Membership for groups (turn off Full group path for plain names), or
        User Realm Role for roles, with the token claim name{" "}
        <code>{claim}</code>.
      </p>
    );
  if (v === "entra")
    return (
      <p className="muted identity-note">
        Entra ID sends group object IDs, not names, in <code>groups</code>, and
        app roles in <code>roles</code>. Emit only the groups assigned to the
        application to stay under the 200-group limit.
      </p>
    );
  return (
    <p className="muted identity-note">
      Ask the provider to include <code>{claim}</code> in the ID token, as a
      list of values.
    </p>
  );
}

/** "Who can use WeManageIt": a guided view of a provider's role mappings. */
export function AccessGuide({
  p,
  workspaces,
  onChanged,
}: {
  p: IdentityProvider;
  workspaces: WorkspaceRef[];
  onChanged: () => Promise<void>;
}) {
  const [hints, setHints] = useState<AccessHints | null>(null),
    [rules, setRules] = useState<Mapping[]>([]),
    [teams, setTeams] = useState<Team[]>([]),
    [admins, setAdmins] = useState(2),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  const claimsOK = reportsClaims(p.kind) || isDirectory(p.kind);
  async function load() {
    try {
      const [h, r] = await Promise.all([
        api<AccessHints>(`/authentication/providers/${p.id}/access-hints`),
        api<Mapping[]>("/authentication/mappings?provider=" + p.id),
      ]);
      setHints(h);
      setRules(r);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    // Instance groups and the number of administrators are optional context.
    void api<Team[]>("/iam/groups")
      .then((g) => setTeams(g.filter((x) => !x.everyone)))
      .catch(() => setTeams([]));
    void api<{ role: string; status: string }[]>("/authentication/users")
      .then((u) =>
        setAdmins(
          u.filter((x) => x.role === "admin" && x.status === "active").length,
        ),
      )
      .catch(() => setAdmins(2));
  }, [p.id, p.version]);
  async function act(f: () => Promise<void>, done: string) {
    setBusy(true);
    setNotice("");
    try {
      await f();
      await load();
      setNotice(done);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const saveProvider = (patch: Partial<IdentityProvider>, done: string) =>
    act(async () => {
      await api(`/authentication/providers/${p.id}`, "PUT", { ...p, ...patch });
      await onChanged();
    }, done);
  if (!claimsOK)
    return (
      <Panel title={`Who Can Use ${currentEdition().product}`}>
        <p className="muted">
          {p.name} does not report groups or roles, so access cannot follow
          them. Invite people, or set their role under Users.
        </p>
      </Panel>
    );
  const simple = rules
    .map((r) => ({ r, s: simpleRule(r) }))
    .filter((x) => x.s !== null);
  const advanced = rules.length - simple.length;
  return (
    <div className="identity-detail">
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {reportsClaims(p.kind) && (
        <SourcePanel
          p={p}
          hints={hints}
          busy={busy}
          onSave={(claim) =>
            saveProvider(
              { directory: { ...p.directory, groups: claim } },
              claim
                ? `Groups and roles are now read from ${claim}.`
                : "Groups and roles are no longer read.",
            )
          }
        />
      )}
      <Panel
        title={`Who Can Use ${currentEdition().product}`}
        meta={simple.length === 1 ? "1 rule" : `${simple.length} rules`}
      >
        <p className="muted identity-note">
          Each rule gives people {p.name} reports in a group or role access in
          {currentEdition().product}. Matching is exact and case-sensitive. When
          several rules match, the highest access wins.
        </p>
        <label className="check identity-require">
          <input
            type="checkbox"
            checked={p.policy.requireMapping}
            disabled={busy}
            onChange={(e) =>
              void saveProvider(
                {
                  policy: { ...p.policy, requireMapping: e.target.checked },
                },
                e.target.checked
                  ? "Only people matching a rule can now sign in through " +
                      p.name +
                      "."
                  : "Everyone " + p.name + " admits can sign in again.",
              )
            }
          />
          <span>
            Only people matching a rule can sign in
            <small className="muted">
              Others are refused at sign-in through {p.name}. Their password or
              another linked provider still works.
            </small>
          </span>
        </label>
        {simple.length > 0 ? (
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Access rules</caption>
              <thead>
                <tr>
                  <th scope="col">SSO group or role</th>
                  <th scope="col">{currentEdition().product} access</th>
                  <th scope="col">State</th>
                  <th scope="col">
                    <span className="sr-only">Remove</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {simple.map(({ r, s }) => (
                  <tr key={r.id}>
                    <th scope="row">
                      <code>{s!.value}</code>
                      {s!.claim && (
                        <small className="muted session-method">
                          in {s!.claim}
                        </small>
                      )}
                    </th>
                    <td>{accessWords(r, workspaces)}</td>
                    <td>
                      {r.status === "pending" ? (
                        <Status tone="warn">
                          Waiting for a second administrator
                        </Status>
                      ) : (
                        <Status tone="good">Active</Status>
                      )}
                    </td>
                    <td>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`Remove the rule for ${s!.value}`}
                        title="Remove rule"
                        disabled={busy}
                        onClick={() =>
                          void act(
                            () =>
                              api(`/authentication/mappings/${r.id}`, "DELETE"),
                            `Removed the rule for ${s!.value}.`,
                          )
                        }
                      >
                        <Trash2 size={16} />
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <p className="muted">
            No rules yet. Everyone {p.name} admits starts as a viewer, or with
            their invitation&apos;s access.
          </p>
        )}
        {advanced > 0 && (
          <p className="muted identity-note">
            {advanced === 1
              ? "1 more rule uses deny or several conditions;"
              : `${advanced} more rules use deny or several conditions;`}{" "}
            manage those under Role mappings.
          </p>
        )}
        <AddRule
          p={p}
          hints={hints}
          teams={teams}
          workspaces={workspaces}
          admins={admins}
          busy={busy}
          onAdd={(body, done) =>
            act(
              () =>
                api("/authentication/mappings", "POST", {
                  providerId: p.id,
                  effect: "allow",
                  ...body,
                }),
              done,
            )
          }
        />
      </Panel>
      <TryIt p={p} hints={hints} />
      {hints && (hints.incomplete > 0 || hints.unread > 0) && (
        <Panel title="Group Lists to Check">
          {hints.incomplete > 0 && (
            <p className="identity-note">
              <strong>
                {hints.incomplete === 1
                  ? "1 recent sign-in"
                  : `${hints.incomplete} recent sign-ins`}{" "}
                had an incomplete group list.
              </strong>{" "}
              {p.name} left the {hints.groupsClaim || "groups"} claim out, or
              sent a link instead of the list because there were too many
              groups. {currentEdition().product} then keeps those people&apos;s
              access as it was rather than guess. To fix it, make {p.name} send
              the claim at every sign-in, and limit it to the groups this
              application needs.
            </p>
          )}
          {hints.unread > 0 && (
            <p className="muted identity-note">
              {hints.unread === 1
                ? "1 person has"
                : `${hints.unread} people have`}{" "}
              not signed in since groups were read; rules apply at their next
              sign-in.
            </p>
          )}
        </Panel>
      )}
    </div>
  );
}

function SourcePanel({
  p,
  hints,
  busy,
  onSave,
}: {
  p: IdentityProvider;
  hints: AccessHints | null;
  busy: boolean;
  onSave: (claim: string) => void;
}) {
  const current = p.directory.groups ?? "";
  const preset = current === "groups" || current === "roles" ? current : "";
  const [choice, setChoice] = useState(current ? preset || "custom" : "groups"),
    [custom, setCustom] = useState(preset ? "" : current);
  useEffect(() => {
    setChoice(current ? preset || "custom" : "groups");
    setCustom(preset ? "" : current);
  }, [current]);
  const claim = choice === "custom" ? custom.trim() : choice;
  const seen = hints?.claims.find((c) => c.claim === claim);
  const others = (hints?.claims ?? []).filter(
    (c) => c.claim !== claim && c.values.length > 0,
  );
  function save(e: FormEvent) {
    e.preventDefault();
    onSave(claim);
  }
  return (
    <Panel
      title="Where Groups and Roles Come From"
      meta={
        current ? (
          <Status tone="good">Reading {current}</Status>
        ) : (
          <Status tone="warn">Not read</Status>
        )
      }
    >
      <form onSubmit={save}>
        <fieldset className="identity-checks">
          <legend>The claim that lists someone&apos;s groups or roles</legend>
          {[
            ["groups", "Groups (groups)"],
            ["roles", "Roles (roles)"],
            ["custom", "Another claim"],
          ].map(([v, l]) => (
            <label key={v} className="check">
              <input
                type="radio"
                name="source"
                value={v}
                checked={choice === v}
                onChange={() => setChoice(v)}
              />
              {l}
            </label>
          ))}
        </fieldset>
        {choice === "custom" && (
          <Field
            label="Claim name"
            hint="Exact name, with dots for nested fields."
          >
            <input
              value={custom}
              required
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => setCustom(e.target.value)}
            />
          </Field>
        )}
        {hints && claim && (
          <p className="identity-note">
            {seen ? (
              <Status tone="good">
                {seen.values.length === 1
                  ? "1 value"
                  : `${seen.values.length} values`}{" "}
                seen in recent sign-ins
              </Status>
            ) : hints.sampled > 0 ? (
              <Status tone="warn">
                None of the last {hints.sampled} sign-ins reported {claim}
              </Status>
            ) : (
              <span className="muted">
                No sign-ins yet: run Test sign-in to see what {p.name} sends.
              </span>
            )}
          </p>
        )}
        {claim && (!seen || hints?.sampled === 0) && (
          <ClaimSetupHint p={p} claim={claim} />
        )}
        {others.length > 0 && (
          <p className="muted identity-note">
            Recent sign-ins also reported{" "}
            {others.map((c, i) => (
              <span key={c.claim}>
                {i > 0 && ", "}
                <code>{c.claim}</code>
              </span>
            ))}
            . Rules can match those too.
          </p>
        )}
        <div className="form-actions">
          <button disabled={busy || claim === current || !claim}>
            Read Groups and Roles From {claim || "This Claim"}
          </button>
        </div>
      </form>
    </Panel>
  );
}

function AddRule({
  p,
  hints,
  teams,
  workspaces,
  admins,
  busy,
  onAdd,
}: {
  p: IdentityProvider;
  hints: AccessHints | null;
  teams: Team[];
  workspaces: WorkspaceRef[];
  admins: number;
  busy: boolean;
  onAdd: (body: Record<string, unknown>, done: string) => Promise<void>;
}) {
  const groupsClaim = p.directory.groups;
  const sources = useMemo(() => {
    const names = (hints?.claims ?? []).map((c) => c.claim);
    return [groupsClaim, ...names.filter((n) => n !== groupsClaim)].filter(
      Boolean,
    );
  }, [hints, groupsClaim]);
  const [source, setSource] = useState(groupsClaim),
    [value, setValue] = useState(""),
    [access, setAccess] = useState("instance:operator");
  useEffect(() => setSource(groupsClaim || sources[0] || ""), [groupsClaim]);
  const listId = `access-values-${p.id}`;
  const known = hints?.claims.find((c) => c.claim === source);
  const v = value.trim();
  const exact = known?.values.find((x) => x.value === v);
  const caseOnly = !exact
    ? known?.values.find((x) => x.value.toLowerCase() === v.toLowerCase())
    : undefined;
  const idShaped =
    /^[0-9a-f-]{24,}$/i.test(v) ||
    /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(v);
  const [kind, target, role] = access.split(":");
  const adminRule = kind === "instance" && target === "admin";
  if (!source)
    return (
      <p className="muted identity-note">
        Choose where groups and roles come from first.
      </p>
    );
  function submit(e: FormEvent) {
    e.preventDefault();
    const body: Record<string, unknown> =
      source === groupsClaim
        ? { group: v }
        : { conditions: [{ claim: source, op: "contains", values: [v] }] };
    if (kind === "instance") {
      body.target = "instance";
      body.role = target;
      body.allowAdmin = target === "admin";
    } else if (kind === "workspace") {
      body.target = "workspace:" + target;
      body.role = role;
    } else {
      body.target = "group:" + target;
      body.role = "viewer";
    }
    void onAdd(
      body,
      adminRule
        ? `Added. ${v} becomes administrator once a second administrator approves the rule under Role mappings.`
        : `Added the rule for ${v}.`,
    ).then(() => setValue(""));
  }
  return (
    <form className="identity-add-rule" onSubmit={submit}>
      <h3>Add a Rule</h3>
      <div className="identity-form-grid">
        <Field label="SSO group or role">
          <input
            value={value}
            required
            maxLength={512}
            list={listId}
            spellCheck={false}
            autoComplete="off"
            placeholder={known?.values[0]?.value ?? "wemanageit_admin"}
            onChange={(e) => setValue(e.target.value)}
          />
        </Field>
        <datalist id={listId}>
          {(known?.values ?? []).map((x) => (
            <option key={x.value} value={x.value}>
              {x.people === 1 ? "1 person" : `${x.people} people`}
            </option>
          ))}
        </datalist>
        {sources.length > 1 && (
          <Field label="Reported in">
            <select value={source} onChange={(e) => setSource(e.target.value)}>
              {sources.map((s) => (
                <option key={s} value={s}>
                  {s}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label={`${currentEdition().product} access`}>
          <select value={access} onChange={(e) => setAccess(e.target.value)}>
            <optgroup label="Instance role">
              {instanceRoles.map(([r, l]) => (
                <option key={r} value={"instance:" + r}>
                  {l}
                </option>
              ))}
            </optgroup>
            {workspaces.map((w) => (
              <optgroup key={w.id} label={"Workspace " + w.name}>
                {workspaceRoles.map(([r, l]) => (
                  <option key={r} value={`workspace:${w.id}:${r}`}>
                    {w.name}: {l}
                  </option>
                ))}
              </optgroup>
            ))}
            {teams.length > 0 && (
              <optgroup label="Instance group">
                {teams.map((t) => (
                  <option key={t.id} value={"group:" + t.id}>
                    Member of {t.name}
                    {t.role ? ` (${t.role})` : ""}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
        </Field>
      </div>
      <div className="identity-hints" aria-live="polite">
        {v && exact && (
          <p>
            <Status tone="good">
              Reported by{" "}
              {exact.people === 1 ? "1 person" : `${exact.people} people`} at
              recent sign-ins
            </Status>
          </p>
        )}
        {v && caseOnly && (
          <p>
            <Status tone="warn">
              Recent sign-ins report “{caseOnly.value}”, in different case.
            </Status>{" "}
            Matching is case-sensitive.{" "}
            <button
              type="button"
              className="text-button"
              onClick={() => setValue(caseOnly.value)}
            >
              Use “{caseOnly.value}”
            </button>
          </p>
        )}
        {v && known?.looksLikeIds && !idShaped && (
          <p>
            <Status tone="warn">
              {p.name} reports IDs here, such as{" "}
              <code>{known.values[0]?.value}</code>, not names.
            </Status>{" "}
            A display name never matches; use the ID.
          </p>
        )}
        {v &&
          !exact &&
          !caseOnly &&
          (hints?.sampled ?? 0) > 0 &&
          !(known?.looksLikeIds && !idShaped) && (
            <p className="muted">
              No recent sign-in reported “{v}” in {source}. Check the exact
              spelling, or try it below.
            </p>
          )}
        {adminRule && (
          <p>
            <Status tone="warn">Needs a second administrator to approve</Status>{" "}
            {admins > 1 ? (
              "Administrator rules wait until another administrator approves them under Role mappings."
            ) : (
              <>
                You are the only administrator, so no one can approve it. Map
                this group to Operator instead and keep your own administrator
                account: rules never lower a role set by hand.{" "}
                <button
                  type="button"
                  onClick={() => setAccess("instance:operator")}
                >
                  Map to Operator Instead
                </button>
              </>
            )}
          </p>
        )}
      </div>
      <div className="form-actions">
        <button className="primary" disabled={busy || !v}>
          <Plus size={16} />
          Add Rule
        </button>
      </div>
    </form>
  );
}

function TryIt({
  p,
  hints,
}: {
  p: IdentityProvider;
  hints: AccessHints | null;
}) {
  const [user, setUser] = useState(""),
    [values, setValues] = useState(""),
    [result, setResult] = useState<Simulation | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function run(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const list = values
        .split(/[\n,]/)
        .map((x) => x.trim())
        .filter(Boolean);
      setResult(
        await api<Simulation>("/authentication/mappings/simulate", "POST", {
          providerId: p.id,
          ...(user
            ? { userId: user }
            : {
                groups: list,
                claims: p.directory.groups
                  ? { [p.directory.groups]: list }
                  : {},
              }),
        }),
      );
      setError("");
    } catch (err) {
      setError(message(err));
      setResult(null);
    } finally {
      setBusy(false);
    }
  }
  const ev = result?.subject;
  const workspaces = Object.values(ev?.workspaces ?? {});
  const groups = Object.keys(ev?.groups ?? {});
  const nothing = ev && !ev.denied && !ev.role && workspaces.length === 0;
  return (
    <Panel title="Try It">
      <form className="identity-form-grid" onSubmit={run}>
        <Field label="A recent sign-in">
          <select value={user} onChange={(e) => setUser(e.target.value)}>
            <option value="">Enter groups or roles instead</option>
            {(hints?.recent ?? []).map((u) => (
              <option key={u.userId} value={u.userId}>
                {u.username}
              </option>
            ))}
          </select>
        </Field>
        {!user && (
          <Field
            label="Groups or roles"
            hint="One per line, exactly as reported."
          >
            <textarea
              rows={3}
              value={values}
              spellCheck={false}
              onChange={(e) => setValues(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions identity-wide">
          <button disabled={busy}>
            <FlaskConical size={16} />
            Try
          </button>
        </div>
      </form>
      <ErrorBox error={error} />
      {ev && (
        <div className="identity-try-result" role="status">
          {ev.denied ? (
            <Status tone="bad">Refused: a deny rule matches</Status>
          ) : nothing ? (
            p.policy.requireMapping ? (
              <Status tone="bad">Refused: no rule matches</Status>
            ) : (
              <Status tone="neutral">
                No rule matches: keeps viewer, or the role set by hand
              </Status>
            )
          ) : (
            <Status tone="good">
              {[
                ev.role &&
                  (instanceRoles.find(([r]) => r === ev.role)?.[1] ?? ev.role),
                ...Object.entries(ev.workspaces ?? {}).map(
                  ([, r]) => `workspace ${r}`,
                ),
                ...groups.map(() => "an instance group"),
              ]
                .filter(Boolean)
                .join(", ")}
            </Status>
          )}
          {ev.capped && (
            <p className="muted">Lowered to the provider&apos;s ceiling.</p>
          )}
          {(ev.matched ?? []).length > 0 && (
            <p className="muted">
              Matched{" "}
              {ev.matched.map((m, i) => (
                <span key={m.id}>
                  {i > 0 && ", "}
                  <code>
                    {m.group ||
                      m.conditions
                        ?.map((c) => c.values?.join(" or "))
                        .join(", ")}
                  </code>
                </span>
              ))}
              .
            </p>
          )}
          {(ev.problems ?? []).map((x) => (
            <p key={x} className="muted">
              {x}
            </p>
          ))}
          {ev.role && ev.role !== "admin" && (
            <p className="muted">
              A higher role set by hand stays: rules raise roles, never lower
              one set by hand.
            </p>
          )}
        </div>
      )}
    </Panel>
  );
}
