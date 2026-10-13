import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Link2, RefreshCw, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status, type Tone } from "../../components/workspace";
import type { Account, IdentityProvider } from "./identityTypes";

type Connection = { id: string; name: string; orgId: string };
type Binding = {
  id: string;
  name: string;
  providerId: string;
  provider: string;
  group: string;
  pangolinRoleId: number;
  pangolinRole: string;
  mode: "aligned" | "import" | "managed";
  wmiRole: string;
  allowAdminRole: boolean;
  createdBy: string;
  createdAt: string;
  version: number;
};
type Item = {
  bindingId: string;
  binding: string;
  mode: string;
  action: string;
  userId: string;
  username: string;
  pangolinUserId: string;
  pangolinUser: string;
  roleId: number;
  role: string;
  wmiRole: string;
  reason: string;
  before: string[] | null;
  blocked: string;
};
type Person = {
  userId: string;
  username: string;
  pangolinUserId: string;
  pangolinUser: string;
  idpId: string;
  idpName: string;
  via: string;
  roles: string[] | null;
  wmiRole: string;
  status: string;
};
type Reach = {
  roleId: number;
  role: string;
  admin: boolean;
  resources: string[] | null;
  unrestricted: string[] | null;
};
type Plan = {
  id: string;
  edition: string;
  multiRole: string;
  changes: Item[];
  drift: Item[];
  blocked: Item[];
  people: Person[];
  unlinked: Person[];
  reach: Reach[];
  notes: string[];
  generatedAt: string;
};
type Evidence = Item & {
  state: string;
  attempts: number;
  error: string;
  after: string[] | null;
  revocationSeconds?: number;
};
type Run = {
  id: string;
  planId: string;
  actor: string;
  state: string;
  items: Evidence[];
  summary: string;
  startedAt: string;
  finishedAt: string | null;
};
type State = {
  idpLinks: {
    pangolinIdpId: string;
    providerId: string;
    provider: string;
    verifiedBy: string;
    verifiedAt: string;
  }[];
  userLinks: {
    userId: string;
    username: string;
    pangolinUserId: string;
    approvedBy: string;
    approvedAt: string;
  }[];
  bindings: Binding[];
  multiRole: string;
  runs: Run[];
};

const actionWords: Record<string, string> = {
  "add-role": "Give Pangolin role",
  "remove-role": "Remove Pangolin role",
  "remove-membership": "Remove from organization",
  grant: "Grant WeManageIt role",
  revoke: "Return WeManageIt role",
  drift: "Differs",
  collision: "Collision",
  binding: "Binding",
};
const modeWords: Record<string, string> = {
  aligned: "Report drift only",
  import: "Pangolin decides (import)",
  managed: "WeManageIt assigns (managed)",
};
const runTone: Record<string, Tone> = {
  succeeded: "good",
  partial: "warn",
  failed: "bad",
  running: "unknown",
  queued: "unknown",
};

function ItemTable({ items, caption }: { items: Item[]; caption: string }) {
  return (
    <div className="table-scroll">
      <table>
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">Person</th>
            <th scope="col">Change</th>
            <th scope="col">Why</th>
          </tr>
        </thead>
        <tbody>
          {items.map((it, i) => (
            <tr key={i}>
              <th scope="row">
                {it.username || it.pangolinUser || it.binding}
                {it.pangolinUser && it.username && (
                  <small className="muted session-method">
                    Pangolin: {it.pangolinUser}
                  </small>
                )}
              </th>
              <td>
                {actionWords[it.action] ?? it.action}{" "}
                {it.action === "grant" || it.action === "revoke"
                  ? it.wmiRole
                  : it.role}
                <small className="muted session-method">{it.binding}</small>
              </td>
              <td>
                {it.blocked ? (
                  <Status tone="bad">{it.blocked}</Status>
                ) : (
                  it.reason
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Aligns WeManageIt identities with a Pangolin organization's roles:
 * who corresponds to whom, which group owns which role, and a reviewed
 * plan applied as a job. */
export function PangolinRoles({
  providers,
  users,
}: {
  providers: IdentityProvider[];
  users: Account[];
}) {
  const [connections, setConnections] = useState<Connection[] | null>(null),
    [conn, setConn] = useState(""),
    [state, setState] = useState<State | null>(null),
    [plan, setPlan] = useState<Plan | null>(null),
    [form, setForm] = useState({
      name: "",
      mode: "managed" as Binding["mode"],
      providerId: "",
      group: "",
      pangolinRoleId: 0,
      wmiRole: "viewer",
      allowAdminRole: false,
    }),
    [idp, setIdp] = useState({
      pangolinIdpId: "",
      providerId: "",
      attest: false,
    }),
    [linking, setLinking] = useState<Person | null>(null),
    [linkUser, setLinkUser] = useState(""),
    [confirm, setConfirm] = useState(false),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const oidc = providers.filter(
    (p) => p.kind === "oidc" || p.kind === "google",
  );
  useEffect(() => {
    void api<Connection[]>("/pangolin/connections")
      .then((c) => {
        setConnections(c);
        if (c[0]) setConn(c[0].id);
      })
      .catch((e) => setError(message(e)));
  }, []);
  const base = `/pangolin/connections/${conn}/identity`;
  async function load() {
    if (!conn) return;
    try {
      setState(await api<State>(base));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setPlan(null);
    void load();
  }, [conn]);
  async function act(work: () => Promise<string | void>) {
    setBusy(true);
    try {
      const done = await work();
      if (done) setNotice(done);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
      setNotice("");
    } finally {
      setBusy(false);
    }
  }
  const review = () =>
    act(async () => {
      setPlan(await api<Plan>(base + "/plan", "POST"));
    });
  const roles = plan?.reach ?? [];
  const idpChoices = useMemo(() => {
    const seen = new Map<string, string>();
    for (const p of [...(plan?.people ?? []), ...(plan?.unlinked ?? [])])
      if (p.idpId) seen.set(p.idpId, p.idpName || p.idpId);
    return [...seen];
  }, [plan]);
  if (connections && connections.length === 0)
    return (
      <Panel title="Pangolin roles">
        <p className="muted">
          Connect a Pangolin organization under Integrations first.
        </p>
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
      <p className="muted">
        Pangolin roles decide who can reach resources on the network; WeManageIt
        roles decide what people may do here. They are aligned, never merged: a
        Pangolin login or role never grants WeManageIt administration, and
        people correspond only through a verified provider or a link you
        approve.
      </p>
      <Field label="Pangolin organization">
        <select value={conn} onChange={(e) => setConn(e.target.value)}>
          {(connections ?? []).map((c) => (
            <option key={c.id} value={c.id}>
              {c.name} ({c.orgId})
            </option>
          ))}
        </select>
      </Field>
      {state && (
        <>
          <div className="identity-columns">
            <Panel title="Same provider" meta={`${state.idpLinks.length}`}>
              {state.idpLinks.length === 0 ? (
                <p className="muted">
                  No Pangolin identity provider is linked yet, so people
                  correspond only through approved links.
                </p>
              ) : (
                <ul className="identity-list">
                  {state.idpLinks.map((l) => (
                    <li key={l.pangolinIdpId}>
                      Pangolin IdP <code>{l.pangolinIdpId}</code> is{" "}
                      <strong>{l.provider}</strong>{" "}
                      <small className="muted">
                        verified by {l.verifiedBy}, <Ago at={l.verifiedAt} />
                      </small>{" "}
                      <button
                        type="button"
                        className="text-button"
                        disabled={busy}
                        onClick={() =>
                          void act(async () => {
                            await api(
                              `${base}/idp-links/${encodeURIComponent(l.pangolinIdpId)}`,
                              "DELETE",
                            );
                            return "Provider link removed.";
                          })
                        }
                      >
                        Remove
                      </button>
                    </li>
                  ))}
                </ul>
              )}
              <form
                className="identity-form-grid identity-note"
                onSubmit={(e: FormEvent) => {
                  e.preventDefault();
                  void act(async () => {
                    await api(base + "/idp-links", "PUT", idp);
                    setIdp({
                      pangolinIdpId: "",
                      providerId: "",
                      attest: false,
                    });
                    return "Provider linked. Review changes to see who now corresponds.";
                  });
                }}
              >
                <Field
                  label="Pangolin identity provider ID"
                  hint={
                    idpChoices.length
                      ? "Seen: " +
                        idpChoices.map(([id, n]) => `${n} (${id})`).join(", ")
                      : "Review changes to see the IDs in use."
                  }
                >
                  <input
                    required
                    value={idp.pangolinIdpId}
                    onChange={(e) =>
                      setIdp({ ...idp, pangolinIdpId: e.target.value })
                    }
                  />
                </Field>
                <Field label="Is WeManageIt provider">
                  <select
                    required
                    value={idp.providerId}
                    onChange={(e) =>
                      setIdp({ ...idp, providerId: e.target.value })
                    }
                  >
                    <option value="">Choose…</option>
                    {oidc.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </Field>
                <label className="check identity-wide">
                  <input
                    type="checkbox"
                    checked={idp.attest}
                    onChange={(e) =>
                      setIdp({ ...idp, attest: e.target.checked })
                    }
                  />
                  I checked that both use the same issuer and that Pangolin
                  takes usernames from the subject (sub) claim
                </label>
                <div className="form-actions identity-wide">
                  <button disabled={busy || !idp.attest}>
                    <Link2 size={16} aria-hidden="true" />
                    Link provider
                  </button>
                </div>
              </form>
            </Panel>
            <Panel title="Approved links" meta={`${state.userLinks.length}`}>
              {state.userLinks.length === 0 ? (
                <p className="muted">
                  None. Approve a link from the people list after reviewing
                  changes.
                </p>
              ) : (
                <ul className="identity-list">
                  {state.userLinks.map((l) => (
                    <li key={l.userId}>
                      <strong>{l.username}</strong> ↔{" "}
                      <code>{l.pangolinUserId}</code>{" "}
                      <small className="muted">
                        {l.approvedBy}, <Ago at={l.approvedAt} />
                      </small>{" "}
                      <button
                        type="button"
                        className="text-button"
                        disabled={busy}
                        onClick={() =>
                          void act(async () => {
                            await api(
                              `${base}/user-links/${l.userId}`,
                              "DELETE",
                            );
                            return "Link removed.";
                          })
                        }
                      >
                        Remove
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
          </div>
          <Panel title="Role bindings" meta={`${state.bindings.length}`} flush>
            {state.bindings.length === 0 ? (
              <p className="panel-note">No bindings yet.</p>
            ) : (
              <div className="table-scroll">
                <table>
                  <caption className="sr-only">Role bindings</caption>
                  <thead>
                    <tr>
                      <th scope="col">Binding</th>
                      <th scope="col">Who owns the grant</th>
                      <th scope="col">
                        <span className="sr-only">Remove</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {state.bindings.map((b) => (
                      <tr key={b.id}>
                        <th scope="row">
                          {b.name}
                          <small className="muted session-method">
                            {b.group ? (
                              <>
                                {b.provider} group <code>{b.group}</code> ↔{" "}
                              </>
                            ) : null}
                            Pangolin role {b.pangolinRole}
                            {b.mode === "import" &&
                              ` → WeManageIt ${b.wmiRole}`}
                          </small>
                        </th>
                        <td>{modeWords[b.mode]}</td>
                        <td>
                          <button
                            type="button"
                            disabled={busy}
                            aria-label={`Remove binding ${b.name}`}
                            onClick={() =>
                              void act(async () => {
                                await api(`${base}/bindings/${b.id}`, "DELETE");
                                return "Binding removed. Roles it assigned stay in Pangolin, no longer owned by WeManageIt.";
                              })
                            }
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
          <Panel title="Add a binding">
            {roles.length === 0 ? (
              <p className="muted">
                Review changes first, to load this organization&apos;s roles.
              </p>
            ) : (
              <form
                className="identity-form-grid"
                onSubmit={(e: FormEvent) => {
                  e.preventDefault();
                  void act(async () => {
                    await api(base + "/bindings", "POST", form);
                    setForm({ ...form, name: "", group: "" });
                    return "Binding saved. Review changes before anything is applied.";
                  });
                }}
              >
                <Field label="Name">
                  <input
                    required
                    maxLength={80}
                    value={form.name}
                    onChange={(e) => setForm({ ...form, name: e.target.value })}
                  />
                </Field>
                <Field label="Who owns the grant">
                  <select
                    value={form.mode}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        mode: e.target.value as Binding["mode"],
                      })
                    }
                  >
                    {Object.entries(modeWords).map(([v, l]) => (
                      <option key={v} value={v}>
                        {l}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field label="Pangolin role">
                  <select
                    required
                    value={form.pangolinRoleId || ""}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        pangolinRoleId: Number(e.target.value),
                        allowAdminRole: false,
                      })
                    }
                  >
                    <option value="">Choose…</option>
                    {roles.map((r) => (
                      <option key={r.roleId} value={r.roleId}>
                        {r.role}
                        {r.admin ? " (Pangolin administrator)" : ""}
                      </option>
                    ))}
                  </select>
                </Field>
                {form.mode !== "import" ? (
                  <>
                    <Field label="Provider">
                      <select
                        required
                        value={form.providerId}
                        onChange={(e) =>
                          setForm({ ...form, providerId: e.target.value })
                        }
                      >
                        <option value="">Choose…</option>
                        {providers
                          .filter((p) => p.directory.groups)
                          .map((p) => (
                            <option key={p.id} value={p.id}>
                              {p.name}
                            </option>
                          ))}
                      </select>
                    </Field>
                    <Field
                      label="Group identifier"
                      hint="The exact value the provider reports."
                    >
                      <input
                        required
                        maxLength={512}
                        value={form.group}
                        onChange={(e) =>
                          setForm({ ...form, group: e.target.value })
                        }
                      />
                    </Field>
                  </>
                ) : (
                  <Field
                    label="Grants in WeManageIt"
                    hint="Never administrator."
                  >
                    <select
                      value={form.wmiRole}
                      onChange={(e) =>
                        setForm({ ...form, wmiRole: e.target.value })
                      }
                    >
                      <option value="viewer">viewer</option>
                      <option value="operator">operator</option>
                    </select>
                  </Field>
                )}
                {form.mode === "managed" &&
                  roles.find((r) => r.roleId === form.pangolinRoleId)
                    ?.admin && (
                    <label className="check identity-admin identity-wide">
                      <input
                        type="checkbox"
                        checked={form.allowAdminRole}
                        onChange={(e) =>
                          setForm({ ...form, allowAdminRole: e.target.checked })
                        }
                      />
                      Members get Pangolin administration of this organization
                    </label>
                  )}
                <div className="form-actions identity-wide">
                  <button disabled={busy}>Add binding</button>
                </div>
              </form>
            )}
          </Panel>
          <Panel
            title="Review changes"
            meta={
              plan ? <Ago at={plan.generatedAt} prefix="read " /> : undefined
            }
            action={
              <button
                type="button"
                disabled={busy}
                onClick={() => void review()}
              >
                <RefreshCw size={16} aria-hidden="true" />
                {plan ? "Read again" : "Review changes"}
              </button>
            }
          >
            {!plan ? (
              <p className="muted">
                Reads Pangolin and WeManageIt and shows what the bindings would
                change. Nothing changes until you apply.
              </p>
            ) : (
              <div className="identity-detail">
                {plan.notes.map((n) => (
                  <p key={n} className="muted identity-note">
                    {n}
                  </p>
                ))}
                <h3 className="identity-subhead">
                  {plan.changes.length}{" "}
                  {plan.changes.length === 1 ? "change" : "changes"}
                </h3>
                {plan.changes.length > 0 && (
                  <ItemTable items={plan.changes} caption="Changes" />
                )}
                {plan.blocked.length > 0 && (
                  <>
                    <h3 className="identity-subhead">
                      {plan.blocked.length} cannot apply
                    </h3>
                    <ItemTable items={plan.blocked} caption="Blocked" />
                  </>
                )}
                {plan.drift.length > 0 && (
                  <>
                    <h3 className="identity-subhead">
                      {plan.drift.length} differ, left as they are
                    </h3>
                    <ItemTable items={plan.drift} caption="Drift" />
                  </>
                )}
                {plan.changes.length > 0 && (
                  <div className="button-row">
                    <button
                      type="button"
                      className="primary"
                      disabled={busy}
                      onClick={() => setConfirm(true)}
                    >
                      Apply {plan.changes.length}{" "}
                      {plan.changes.length === 1 ? "change" : "changes"}
                    </button>
                  </div>
                )}
              </div>
            )}
          </Panel>
          {plan && (
            <div className="identity-columns">
              <Panel
                title="People"
                meta={`${plan.people.length} correspond · ${plan.unlinked.length} not`}
              >
                <ul className="identity-list">
                  {plan.people.map((p) => (
                    <li key={p.pangolinUserId}>
                      <strong>{p.username}</strong> ↔ {p.pangolinUser}{" "}
                      <small className="muted">
                        {p.via} · WeManageIt {p.wmiRole} · Pangolin{" "}
                        {(p.roles ?? []).join(", ") || "no role"}
                      </small>
                    </li>
                  ))}
                  {plan.unlinked.map((p) => (
                    <li key={p.pangolinUserId}>
                      <Status tone="neutral">{p.pangolinUser}</Status>{" "}
                      <small className="muted">
                        {p.idpName || "local Pangolin account"} ·{" "}
                        {(p.roles ?? []).join(", ") || "no role"}
                      </small>{" "}
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => setLinking(p)}
                      >
                        Link to an account
                      </button>
                    </li>
                  ))}
                </ul>
              </Panel>
              <Panel title="Network reach by role">
                <ul className="identity-list">
                  {plan.reach.map((r) => (
                    <li key={r.roleId}>
                      <strong>{r.role}</strong>
                      {r.admin && (
                        <span className="kind-tag">Pangolin admin</span>
                      )}{" "}
                      <small className="muted">
                        {(r.resources ?? []).length
                          ? (r.resources ?? []).join(", ")
                          : "no resources recorded"}
                      </small>
                      {(r.unrestricted ?? []).length > 0 && (
                        <small className="session-method">
                          <Status tone="warn">
                            Raw TCP/UDP, not limited by roles:{" "}
                            {(r.unrestricted ?? []).join(", ")}
                          </Status>
                        </small>
                      )}
                    </li>
                  ))}
                </ul>
                <p className="muted identity-note">
                  From the last inventory sync. Reaching a resource is separate
                  from what someone may do in WeManageIt.
                </p>
              </Panel>
            </div>
          )}
          <Panel title="Runs" meta={`${state.runs.length}`}>
            {state.runs.length === 0 ? (
              <p className="muted">Nothing applied yet.</p>
            ) : (
              <ul className="identity-list">
                {state.runs.map((r) => (
                  <li key={r.id}>
                    <Status tone={runTone[r.state] ?? "unknown"}>
                      {r.state}
                    </Status>{" "}
                    <small className="muted">
                      {r.actor}, <Ago at={r.startedAt} /> · {r.summary}
                    </small>
                    {r.items.length > 0 && (
                      <details>
                        <summary>
                          {r.items.length} changes with evidence
                        </summary>
                        <ul className="identity-list">
                          {r.items.map((it, i) => (
                            <li key={i}>
                              <Status
                                tone={it.state === "applied" ? "good" : "bad"}
                              >
                                {actionWords[it.action] ?? it.action} {it.role}:{" "}
                                {it.username || it.pangolinUser}
                              </Status>{" "}
                              <small className="muted">
                                before {(it.before ?? []).join(", ") || "none"}{" "}
                                · after {(it.after ?? []).join(", ") || "none"}{" "}
                                · {it.attempts} attempt
                                {it.attempts === 1 ? "" : "s"}
                                {it.revocationSeconds !== undefined &&
                                  ` · access outlived WeManageIt by ${it.revocationSeconds} s`}
                                {it.error && ` · ${it.error}`}
                              </small>
                            </li>
                          ))}
                        </ul>
                      </details>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </Panel>
        </>
      )}
      {linking && (
        <Modal
          title={`Link ${linking.pangolinUser}`}
          onClose={() => setLinking(null)}
        >
          <p>
            Choose the WeManageIt account this Pangolin user belongs to. Approve
            only what you have confirmed; emails and names are never matched for
            you.
          </p>
          <Field label="WeManageIt account">
            <select
              value={linkUser}
              onChange={(e) => setLinkUser(e.target.value)}
            >
              <option value="">Choose…</option>
              {users
                .filter((u) => u.status !== "deleted")
                .map((u) => (
                  <option key={u.id} value={u.id}>
                    {u.username}
                  </option>
                ))}
            </select>
          </Field>
          <div className="form-actions">
            <button type="button" onClick={() => setLinking(null)}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy || !linkUser}
              onClick={() =>
                void act(async () => {
                  await api(base + "/user-links", "PUT", {
                    userId: linkUser,
                    pangolinUserId: linking.pangolinUserId,
                  });
                  setLinking(null);
                  setLinkUser("");
                  setPlan(null);
                  return "Link approved. Review changes again.";
                })
              }
            >
              Approve link
            </button>
          </div>
        </Modal>
      )}
      {confirm && plan && (
        <Modal
          title={`Apply ${plan.changes.length} changes?`}
          onClose={() => setConfirm(false)}
        >
          <p>
            A job applies exactly this plan, and stops if Pangolin or WeManageIt
            changed since you reviewed it. Pangolin sessions already open are
            not ended; they last until Pangolin&apos;s own expiry.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(false)}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  await api(base + "/reconcile", "POST", { planId: plan.id });
                  setConfirm(false);
                  setPlan(null);
                  return "Queued. The run below shows each change as it is applied.";
                })
              }
            >
              Apply
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}
