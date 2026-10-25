import { useEffect, useState, type FormEvent } from "react";
import { History, Plus, Trash2, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  reportsClaims,
  type Account,
  type ClaimInfo,
  type Condition,
  type Evaluation,
  type IdentityProvider,
  type Mapping,
  type WorkspaceRef,
} from "./identityTypes";

type Decision = {
  role: string;
  source: string;
  changed: boolean;
  reason: string;
  added: string[] | null;
  removed: string[] | null;
};
type Affected = {
  userId: string;
  username: string;
  groups: string[];
  before: string;
  decision: Decision;
};
type Simulation = {
  subject: Evaluation;
  affected: Affected[];
  unread: number;
  incomplete: number;
  missing: string[];
  subjectClaims: ClaimInfo[] | null;
};
type Version = {
  id: number;
  reason: string;
  actor: string;
  createdAt: string;
  rules: Mapping[] | null;
};

const instanceRoles = ["viewer", "operator", "admin"];
const workspaceRoles = ["viewer", "operator", "developer", "admin"];
const ops: [string, string][] = [
  ["equals", "equals one of"],
  ["contains", "list contains one of"],
  ["present", "is present"],
];
const blankRule = {
  effect: "allow" as "allow" | "deny",
  group: "",
  target: "instance",
  role: "operator",
  allowAdmin: false,
  note: "",
  conditions: [] as { claim: string; op: string; values: string }[],
};

// grantWords says what a rule does, in words.
export function grantWords(r: Mapping) {
  if (r.effect === "deny") return "Deny all access from this provider";
  if (r.target.startsWith("group:")) return "Member of " + r.targetName;
  return `${r.targetName === "Instance role" ? "Instance" : r.targetName} ${r.role}`;
}

function conditionWords(c: Condition) {
  if (c.op === "present") return `${c.claim} is present`;
  return `${c.claim} ${c.op === "contains" ? "contains" : "="} ${c.values.join(" or ")}`;
}

export function Mappings({
  providers,
  workspaces,
  currentUser,
  onChanged,
}: {
  providers: IdentityProvider[];
  workspaces: WorkspaceRef[];
  currentUser: string;
  onChanged: () => void;
}) {
  const ready = providers
    .filter((p) => p.kind !== "github")
    .sort(
      (a, b) =>
        Number(b.policy.default) - Number(a.policy.default) ||
        a.policy.order - b.policy.order ||
        a.name.localeCompare(b.name),
    );
  const [providerId, setProviderId] = useState(ready[0]?.id ?? ""),
    [rules, setRules] = useState<Mapping[]>([]),
    [form, setForm] = useState(blankRule),
    [groups, setGroups] = useState(""),
    [claims, setClaims] = useState(""),
    [subjectUser, setSubjectUser] = useState(""),
    [linked, setLinked] = useState<Account[]>([]),
    [sim, setSim] = useState<Simulation | null>(null),
    [applied, setApplied] = useState<Affected[] | null>(null),
    [removing, setRemoving] = useState<Mapping | null>(null),
    [restoring, setRestoring] = useState<Version | null>(null),
    [versions, setVersions] = useState<Version[] | null>(null),
    [busy, setBusy] = useState(false),
    [teams, setTeams] = useState<
      { id: string; name: string; role: string; everyone: boolean }[]
    >([]),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const provider = providers.find((p) => p.id === providerId);
  useEffect(() => {
    // Instance groups are optional targets.
    void api<{ id: string; name: string; role: string; everyone: boolean }[]>(
      "/iam/groups",
    )
      .then((g) => setTeams(g.filter((x) => !x.everyone)))
      .catch(() => setTeams([]));
  }, []);
  const claimsOK = provider ? reportsClaims(provider.kind) : false;
  async function load() {
    if (!providerId) return;
    try {
      const [r, users] = await Promise.all([
        api<Mapping[]>("/authentication/mappings?provider=" + providerId),
        api<Account[]>("/authentication/users"),
      ]);
      setRules(r);
      setLinked(users);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setSim(null);
    setApplied(null);
    setVersions(null);
    void load();
  }, [providerId]);
  async function act(work: () => Promise<void>) {
    setBusy(true);
    setNotice("");
    try {
      await work();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function parseClaims(): Record<string, unknown> | undefined {
    if (!claims.trim()) return undefined;
    const parsed = JSON.parse(claims);
    if (typeof parsed !== "object" || Array.isArray(parsed) || !parsed)
      throw new Error("Test claims must be a JSON object");
    return parsed;
  }
  const simulate = () =>
    act(async () => {
      setApplied(null);
      let body: Record<string, unknown> = { providerId };
      if (subjectUser) body.userId = subjectUser;
      else {
        try {
          body = {
            ...body,
            groups: groups
              .split("\n")
              .map((g) => g.trim())
              .filter(Boolean),
            claims: parseClaims(),
          };
        } catch (e) {
          throw new Error(
            e instanceof SyntaxError
              ? "Test claims are not valid JSON"
              : message(e),
          );
        }
      }
      setSim(
        await api<Simulation>(
          "/authentication/mappings/simulate",
          "POST",
          body,
        ),
      );
    });
  function add(e: FormEvent) {
    e.preventDefault();
    void act(async () => {
      const r = await api<{ status: string }>(
        "/authentication/mappings",
        "POST",
        {
          providerId,
          effect: form.effect,
          group: form.group,
          target: form.target,
          role: form.role,
          note: form.note,
          allowAdmin:
            form.target === "instance" &&
            form.role === "admin" &&
            form.allowAdmin,
          conditions: form.conditions.map((c) => ({
            claim: c.claim,
            op: c.op,
            values:
              c.op === "present"
                ? []
                : c.values
                    .split(",")
                    .map((v) => v.trim())
                    .filter(Boolean),
          })),
        },
      );
      setForm(blankRule);
      setSim(null);
      setVersions(null);
      setNotice(
        r.status === "pending"
          ? "Rule saved. It grants administrator, so it does nothing until another administrator approves it."
          : "Rule saved. It applies at each person's next sign-in or sync, or when you apply the rules.",
      );
      await load();
      onChanged();
    });
  }
  const loadVersions = () =>
    act(async () => {
      setVersions(
        await api<Version[]>(
          "/authentication/mappings/versions?provider=" + providerId,
        ),
      );
    });
  if (ready.length === 0)
    return (
      <Panel title="Role Mappings">
        <p className="muted">
          Add an OIDC, Google, LDAP or Active Directory provider in Security
          first. GitHub sign-in does not report groups.
        </p>
      </Panel>
    );
  const workspaceTarget = form.target.startsWith("workspace:");
  const groupTarget = teams.find((g) => "group:" + g.id === form.target);
  // Rules that make someone an administrator, directly or through a group.
  const grantsAdmin =
    form.effect === "allow" &&
    ((form.target === "instance" && form.role === "admin") ||
      groupTarget?.role === "admin");
  const pending = rules.filter((r) => r.status === "pending");
  return (
    <div className="identity-mappings">
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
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
          (OIDC) or group attribute (directory) in Security
          {claimsOK
            ? ", or write rules on other claims below"
            : ", then add rules here"}
          .
        </p>
      ) : (
        <p className="muted">
          Groups come from the <code>{provider.directory.groups}</code>{" "}
          {provider.kind === "ldap" || provider.kind === "ad"
            ? "attribute"
            : "claim"}
          . Rules match exact values, so use stable identifiers rather than
          display names. Deny rules win over every allow rule; each target gets
          the highest role its matching rules grant
          {provider.policy.maxRole
            ? `, never above ${provider.policy.maxRole}`
            : ""}
          . Rules change only what they granted and never lower a grant made by
          hand.
        </p>
      )}
      <Panel
        title="Rules"
        meta={
          pending.length
            ? `${rules.length} · ${pending.length} awaiting approval`
            : `${rules.length}`
        }
        action={
          <button type="button" onClick={() => void loadVersions()}>
            <History size={16} aria-hidden="true" />
            History
          </button>
        }
        flush
      >
        {rules.length === 0 ? (
          <p className="panel-note">
            No rules: {provider?.name} grants nothing.
          </p>
        ) : (
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Role mappings</caption>
              <thead>
                <tr>
                  <th scope="col">When</th>
                  <th scope="col">Grants</th>
                  <th scope="col">State</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rules.map((r) => (
                  <tr key={r.id}>
                    <th scope="row">
                      {r.group ? <code>{r.group}</code> : "Any group"}
                      {(r.conditions ?? []).map((c, i) => (
                        <small key={i} className="muted session-method">
                          and {conditionWords(c)}
                        </small>
                      ))}
                      {r.note && (
                        <small className="muted session-method">{r.note}</small>
                      )}
                    </th>
                    <td>
                      {r.effect === "deny" ? (
                        <Status tone="bad">{grantWords(r)}</Status>
                      ) : (
                        grantWords(r)
                      )}
                      {r.targetName === "Missing workspace" && (
                        <small className="session-method">
                          <Status tone="warn">The workspace was deleted</Status>
                        </small>
                      )}
                    </td>
                    <td>
                      {r.status === "pending" ? (
                        <Status tone="warn">Awaiting approval</Status>
                      ) : (
                        <Status tone="good">Active</Status>
                      )}
                      <small className="muted session-method">
                        {r.createdBy}, <Ago at={r.createdAt} />
                        {r.approvedBy && ` · approved by ${r.approvedBy}`}
                      </small>
                    </td>
                    <td>
                      <div className="button-row">
                        {r.status === "pending" &&
                          r.createdBy !== currentUser && (
                            <button
                              type="button"
                              disabled={busy}
                              onClick={() =>
                                void act(async () => {
                                  await api(
                                    `/authentication/mappings/${r.id}/approve`,
                                    "POST",
                                  );
                                  setNotice(
                                    `Approved: members of ${r.group} can now be granted administrator.`,
                                  );
                                  await load();
                                })
                              }
                            >
                              Approve
                            </button>
                          )}
                        <button
                          type="button"
                          disabled={busy}
                          aria-label={`Remove the rule for ${r.group || "claim conditions"}`}
                          onClick={() => setRemoving(r)}
                        >
                          <Trash2 size={16} aria-hidden="true" />
                          Remove
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {pending.some((r) => r.createdBy === currentUser) && (
          <p className="panel-note">
            Rules you wrote that grant administrator need another
            administrator&apos;s approval.
          </p>
        )}
      </Panel>
      {versions && (
        <Panel title="Rule History" meta={`${versions.length} versions`}>
          {versions.length === 0 ? (
            <p className="muted">No changes recorded yet.</p>
          ) : (
            <ul className="identity-list">
              {versions.map((v, i) => (
                <li key={v.id}>
                  <strong>{v.reason}</strong>{" "}
                  <small className="muted">
                    {v.actor}, <Ago at={v.createdAt} /> ·{" "}
                    {(v.rules ?? []).length} rules
                  </small>{" "}
                  {i > 0 && (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => setRestoring(v)}
                    >
                      Restore This Version
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Panel>
      )}
      <Panel title="Add a Rule">
        <form className="identity-form-grid" onSubmit={add}>
          <Field label="Effect">
            <select
              value={form.effect}
              onChange={(e) =>
                setForm({ ...form, effect: e.target.value as "allow" | "deny" })
              }
            >
              <option value="allow">Grant access</option>
              <option value="deny">Deny access</option>
            </select>
          </Field>
          <Field
            label="Group identifier"
            hint={
              claimsOK
                ? "The exact value reported, such as a group ID or DN. Optional with a claim condition."
                : "The exact value the provider reports, such as a group ID or DN."
            }
          >
            <input
              value={form.group}
              maxLength={512}
              required={!claimsOK || form.conditions.length === 0}
              onChange={(e) => setForm({ ...form, group: e.target.value })}
            />
          </Field>
          {form.effect === "allow" && (
            <>
              <Field label="Grants">
                <select
                  value={form.target}
                  onChange={(e) =>
                    setForm({
                      ...form,
                      target: e.target.value,
                      role:
                        e.target.value === "instance" ? "operator" : "viewer",
                      allowAdmin: false,
                    })
                  }
                >
                  <option value="instance">The instance role</option>
                  {workspaces.map((w) => (
                    <option key={w.id} value={"workspace:" + w.id}>
                      Workspace {w.name}
                    </option>
                  ))}
                  {teams.map((g) => (
                    <option key={g.id} value={"group:" + g.id}>
                      Membership of group {g.name}
                      {g.role ? ` (${g.role})` : ""}
                    </option>
                  ))}
                </select>
              </Field>
              {!groupTarget && (
                <Field label="Role">
                  <select
                    value={form.role}
                    onChange={(e) => setForm({ ...form, role: e.target.value })}
                  >
                    {(workspaceTarget ? workspaceRoles : instanceRoles).map(
                      (r) => (
                        <option key={r}>{r}</option>
                      ),
                    )}
                  </select>
                </Field>
              )}
            </>
          )}
          <Field label="Note (optional)">
            <input
              value={form.note}
              maxLength={500}
              onChange={(e) => setForm({ ...form, note: e.target.value })}
            />
          </Field>
          {claimsOK && (
            <fieldset className="identity-conditions">
              <legend>Also require claims (optional)</legend>
              {form.conditions.map((c, i) => (
                <div key={i} className="identity-condition">
                  <Field label="Claim" hint="Dots reach nested fields.">
                    <input
                      value={c.claim}
                      required
                      onChange={(e) => {
                        const next = [...form.conditions];
                        next[i] = { ...c, claim: e.target.value };
                        setForm({ ...form, conditions: next });
                      }}
                    />
                  </Field>
                  <Field label="Test">
                    <select
                      value={c.op}
                      onChange={(e) => {
                        const next = [...form.conditions];
                        next[i] = { ...c, op: e.target.value };
                        setForm({ ...form, conditions: next });
                      }}
                    >
                      {ops.map(([v, l]) => (
                        <option key={v} value={v}>
                          {l}
                        </option>
                      ))}
                    </select>
                  </Field>
                  {c.op !== "present" && (
                    <Field label="Values" hint="Separate with commas.">
                      <input
                        value={c.values}
                        required
                        onChange={(e) => {
                          const next = [...form.conditions];
                          next[i] = { ...c, values: e.target.value };
                          setForm({ ...form, conditions: next });
                        }}
                      />
                    </Field>
                  )}
                  <button
                    type="button"
                    aria-label={`Remove condition ${i + 1}`}
                    onClick={() =>
                      setForm({
                        ...form,
                        conditions: form.conditions.filter((_, j) => j !== i),
                      })
                    }
                  >
                    <X size={16} aria-hidden="true" />
                  </button>
                </div>
              ))}
              {form.conditions.length < 5 && (
                <button
                  type="button"
                  className="text-button"
                  onClick={() =>
                    setForm({
                      ...form,
                      conditions: [
                        ...form.conditions,
                        { claim: "", op: "equals", values: "" },
                      ],
                    })
                  }
                >
                  <Plus size={14} aria-hidden="true" />
                  Add a Claim Condition
                </button>
              )}
            </fieldset>
          )}
          {grantsAdmin && (
            <label className="check identity-admin identity-wide">
              <input
                type="checkbox"
                checked={form.allowAdmin}
                onChange={(e) =>
                  setForm({ ...form, allowAdmin: e.target.checked })
                }
              />
              Members become administrators, with full control of every server
              and secret. Another administrator must approve this rule.
            </label>
          )}
          <div className="form-actions identity-wide">
            <button disabled={busy || (grantsAdmin && !form.allowAdmin)}>
              <Plus size={16} aria-hidden="true" />
              Add Rule
            </button>
          </div>
        </form>
      </Panel>
      <Panel title="Test and Apply">
        <div className="identity-sim">
          <Field
            label="Test with"
            hint="A person's last sign-in uses what the provider really reported; their claims stay redacted."
          >
            <select
              value={subjectUser}
              onChange={(e) => setSubjectUser(e.target.value)}
            >
              <option value="">Groups and claims I enter</option>
              {linked.map((u) => (
                <option key={u.id} value={u.id}>
                  {u.username}&apos;s last sign-in
                </option>
              ))}
            </select>
          </Field>
          {!subjectUser && (
            <>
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
              {claimsOK && (
                <Field
                  label="Test claims (optional)"
                  hint='A JSON object, such as {"department": "sre"}.'
                >
                  <textarea
                    rows={3}
                    spellCheck={false}
                    value={claims}
                    onChange={(e) => setClaims(e.target.value)}
                  />
                </Field>
              )}
            </>
          )}
          <div className="button-row">
            <button
              type="button"
              disabled={busy}
              onClick={() => void simulate()}
            >
              Test the Rules
            </button>
          </div>
          {sim && <SimulationResult sim={sim} />}
          {sim && sim.affected.length > 0 && (
            <button
              type="button"
              className="primary identity-apply"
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
              Apply to {sim.affected.length}{" "}
              {sim.affected.length === 1 ? "Person" : "People"}
            </button>
          )}
          {applied && (
            <p className="success" role="status">
              {applied.length === 0
                ? "Nothing changed."
                : `Changed ${applied.map((x) => x.username).join(", ")}.`}
            </p>
          )}
        </div>
      </Panel>
      {removing && (
        <Modal
          title={`Remove the Rule for ${removing.group || "claim conditions"}?`}
          onClose={() => setRemoving(null)}
        >
          <p>
            Access this rule granted is removed at each person&apos;s next
            sign-in or directory sync, or when you apply the rules. Access
            granted by hand stays. The change is kept in the rule history.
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
                  await api(
                    "/authentication/mappings/" + removing.id,
                    "DELETE",
                  );
                  setRemoving(null);
                  setSim(null);
                  setVersions(null);
                  await load();
                })
              }
            >
              Remove Rule
            </button>
          </div>
        </Modal>
      )}
      {restoring && (
        <Modal title="Restore These Rules?" onClose={() => setRestoring(null)}>
          <p>
            {provider?.name}&apos;s rules are replaced with the{" "}
            {(restoring.rules ?? []).length} rules saved after “
            {restoring.reason}”. Rules that grant administrator need approval
            again. Nothing is applied until the next sign-in, sync or apply.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setRestoring(null)}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  const r = await api<{ rules: number; pending: number }>(
                    `/authentication/mappings/versions/${restoring.id}/restore`,
                    "POST",
                  );
                  setNotice(
                    `Restored ${r.rules} rules${r.pending ? `; ${r.pending} await approval` : ""}.`,
                  );
                  setRestoring(null);
                  setVersions(null);
                  await load();
                })
              }
            >
              Restore
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

function SimulationResult({ sim }: { sim: Simulation }) {
  const s = sim.subject;
  const grants = [
    s.role ? `instance ${s.role}` : "",
    ...Object.values(s.workspaces ?? {}).map((r) => `workspace ${r}`),
  ].filter(Boolean);
  return (
    <div className="identity-result" role="status">
      <p>
        {s.denied ? (
          <Status tone="bad">
            Denied by{" "}
            {s.matched.map((m) => m.group || "claim conditions").join(", ")}
          </Status>
        ) : grants.length ? (
          <Status tone="good">
            Grants {grants.join(", ")} through{" "}
            {s.matched.map((m) => m.group || "claim conditions").join(", ")}
            {s.capped ? " (capped at the ceiling)" : ""}
          </Status>
        ) : (
          <Status tone="neutral">No rule matches</Status>
        )}
      </p>
      {(s.problems ?? []).map((p) => (
        <p key={p}>
          <Status tone="warn">{p}</Status>
        </p>
      ))}
      {sim.missing.length > 0 && (
        <p>
          <Status tone="warn">
            {sim.missing.length} rule
            {sim.missing.length === 1 ? " targets a" : "s target"} deleted
            workspace: {sim.missing.join(", ")}
          </Status>
        </p>
      )}
      {(sim.subjectClaims?.length ?? 0) > 0 && (
        <details>
          <summary>Claims From That Sign-In, Redacted</summary>
          <ul className="identity-list">
            {sim.subjectClaims!.map((c) => (
              <li key={c.name}>
                <code>{c.name}</code>{" "}
                <small className="muted">
                  {c.type} · {c.value}
                </small>
              </li>
            ))}
          </ul>
        </details>
      )}
      <p>
        {sim.affected.length === 0
          ? "Applying the rules now changes no one's access."
          : `Applying the rules now changes ${sim.affected.length} ${sim.affected.length === 1 ? "person" : "people"}:`}
        {sim.unread > 0 &&
          ` ${sim.unread} linked ${sim.unread === 1 ? "person has" : "people have"} no recorded groups and will be evaluated at their next sign-in.`}
        {sim.incomplete > 0 &&
          ` ${sim.incomplete} last reported an incomplete group list, which is never treated as no groups.`}
      </p>
      {sim.affected.length > 0 && (
        <ul className="identity-list">
          {sim.affected.map((x) => (
            <li key={x.userId}>
              <strong>{x.username}</strong>{" "}
              {x.before !== x.decision.role &&
                `${x.before} → ${x.decision.role}`}
              {(x.decision.added ?? []).map((a) => (
                <small key={a} className="session-method">
                  + {a}
                </small>
              ))}
              {(x.decision.removed ?? []).map((a) => (
                <small key={a} className="session-method">
                  − {a}
                </small>
              ))}
              <small className="muted session-method">
                {x.decision.reason}
              </small>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
