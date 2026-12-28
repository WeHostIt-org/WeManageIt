import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { ArrowUpCircle, LogOut } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  Status,
  type Tone,
} from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { differs, SettingScope } from "../../components/SettingsSection";

export type SecurityPolicy = {
  sessionHours: number;
  idleMinutes: number;
  mfaRoles: string[];
  phishingResistantRoles: string[];
  passwordless: boolean;
  stepUpOperations: string[];
  twoPersonAdmin: boolean;
  maxElevationMinutes: number;
  historyDays: number;
};
type Summary = {
  administrators: number;
  adminsWithoutMfa: string[];
  adminsFromMappings: string[];
  activeWithoutMfa: number;
  mfaRequiredMissing: string[];
  dormantAdmins: string[];
  staleProviders: string[];
  unusedApiKeys: string[];
  emergencyAccounts: {
    username: string;
    verifiedAt: string | null;
    hasFactor: boolean;
  }[];
  localAdmins: number;
  activeElevations: number;
  pendingElevations: number;
  suspiciousSignIns: number;
  findings: string[];
};
type Change = {
  id: number;
  kind: string;
  target: string;
  before: unknown;
  after: unknown;
  actor: string;
  createdAt: string;
};

// The operations that need a step-up unless an administrator says
// otherwise: destructive restores and backup deletion.
const recommended = [
  "POST /api/backup-restores/{id}/run",
  "POST /api/backup-repositories/{id}/restore",
  "DELETE /api/backup-repositories/{id}",
  "DELETE /api/backups/{name}",
  "DELETE /api/backup-snapshots/{id}",
  "POST /api/proxmox/{id}/backups/restore",
  "POST /api/kubernetes-protection/{plan}/restore",
];
const roles = ["viewer", "operator", "admin"];

function changed(before: unknown, after: unknown) {
  if (
    !before ||
    !after ||
    typeof before !== "object" ||
    typeof after !== "object"
  )
    return "";
  const b = before as Record<string, unknown>,
    a = after as Record<string, unknown>;
  return Object.keys({ ...b, ...a })
    .filter((k) => JSON.stringify(b[k]) !== JSON.stringify(a[k]))
    .map(
      (k) =>
        `${k}: ${JSON.stringify(b[k] ?? null)} → ${JSON.stringify(a[k] ?? null)}`,
    )
    .join("; ");
}

/** Findings, the security policy, emergency access and policy history. */
export function SecurityPolicyPanel() {
  const [summary, setSummary] = useState<Summary | null>(null),
    [policy, setPolicy] = useState<SecurityPolicy | null>(null),
    [stored, setStored] = useState<SecurityPolicy | null>(null),
    [ops, setOps] = useState(""),
    [history, setHistory] = useState<Change[]>([]),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      const [s, p, h] = await Promise.all([
        api<Summary>("/authentication/security-summary"),
        api<SecurityPolicy>("/authentication/policy"),
        api<Change[]>("/authentication/policy/history"),
      ]);
      setSummary(s);
      setPolicy(p);
      setStored(p);
      setOps(p.stepUpOperations.join("\n"));
      setHistory(h);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  const toggle = (list: string[], v: string, on: boolean) =>
    on ? [...list, v] : list.filter((x) => x !== v);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!policy) return;
    setBusy(true);
    try {
      await api("/authentication/policy", "PUT", {
        ...policy,
        stepUpOperations: ops
          .split("\n")
          .map((l) => l.trim())
          .filter(Boolean),
      });
      setNotice("Security policy saved.");
      await load();
    } catch (err) {
      setError(message(err));
      setNotice("");
    } finally {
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
      {summary && (
        <div className="identity-columns">
          <Panel title="Findings" meta={`${summary.findings.length}`}>
            {summary.findings.length === 0 ? (
              <Status tone="good">Nothing needs attention</Status>
            ) : (
              <ul className="identity-list">
                {summary.findings.map((f) => (
                  <li key={f}>
                    <Status tone="warn">{f}</Status>
                  </li>
                ))}
              </ul>
            )}
            <Facts
              items={[
                ["Administrators", String(summary.administrators)],
                ["Local administrators", String(summary.localAdmins)],
                [
                  "Active without a second factor",
                  String(summary.activeWithoutMfa),
                ],
                [
                  "Elevations active / waiting",
                  `${summary.activeElevations} / ${summary.pendingElevations}`,
                ],
                [
                  "Suspicious sign-ins, 7 days",
                  String(summary.suspiciousSignIns),
                ],
              ]}
            />
            {[
              [
                "Administrators without a second factor",
                summary.adminsWithoutMfa,
              ],
              ["Cannot meet the factor policy yet", summary.mfaRequiredMissing],
              [
                "Administrators granted by mappings",
                summary.adminsFromMappings,
              ],
              ["Failing providers", summary.staleProviders],
              ["Unused API keys", summary.unusedApiKeys],
            ]
              .filter(([, list]) => (list as string[]).length > 0)
              .map(([label, list]) => (
                <p key={label as string} className="muted identity-note">
                  <strong>{label as string}:</strong>{" "}
                  {(list as string[]).join(", ")}
                </p>
              ))}
          </Panel>
          <Panel
            title="Emergency Access"
            meta={`${summary.emergencyAccounts.length}`}
          >
            <HelpTip doc="auth" className="muted">
              Emergency accounts are administrators with a local password and a
              second factor that work during a provider outage. Mark one on a
              person&apos;s page, and confirm with its second factor at least
              every 90 days.
            </HelpTip>
            {summary.emergencyAccounts.length === 0 ? (
              <Status tone="warn">No emergency account</Status>
            ) : (
              <ul className="identity-list">
                {summary.emergencyAccounts.map((e) => (
                  <li key={e.username}>
                    <strong>{e.username}</strong>{" "}
                    {e.verifiedAt ? (
                      <small className="muted">
                        tested <Ago at={e.verifiedAt} />
                      </small>
                    ) : (
                      <Status tone="warn">never tested</Status>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </Panel>
        </div>
      )}
      {policy && (
        <form className="identity-detail" onSubmit={save}>
          <Panel title="Sessions">
            <SettingScope
              scope="instance"
              changed={differs(policy, stored, ["sessionHours", "idleMinutes"])}
            />
            <div className="identity-form-grid">
              <Field
                label="Sessions last (hours)"
                hint="1–720. Providers can set a shorter limit."
              >
                <input
                  type="number"
                  min={1}
                  max={720}
                  value={policy.sessionHours}
                  onChange={(e) =>
                    setPolicy({
                      ...policy,
                      sessionHours: Number(e.target.value),
                    })
                  }
                />
              </Field>
              <Field
                label="Sign out after inactivity (minutes)"
                hint="0 never; otherwise 5–1440."
              >
                <input
                  type="number"
                  min={0}
                  max={1440}
                  value={policy.idleMinutes}
                  onChange={(e) =>
                    setPolicy({
                      ...policy,
                      idleMinutes: Number(e.target.value),
                    })
                  }
                />
              </Field>
            </div>
          </Panel>
          <Panel title="Factors">
            <SettingScope
              scope="instance"
              changed={differs(policy, stored, [
                "mfaRoles",
                "phishingResistantRoles",
                "passwordless",
              ])}
            />
            <fieldset className="identity-checks">
              <legend>A second factor is required for</legend>
              {roles.map((r) => (
                <label key={r} className="check">
                  <input
                    type="checkbox"
                    checked={policy.mfaRoles.includes(r)}
                    onChange={(e) =>
                      setPolicy({
                        ...policy,
                        mfaRoles: toggle(policy.mfaRoles, r, e.target.checked),
                      })
                    }
                  />
                  {r}
                </label>
              ))}
            </fieldset>
            <fieldset className="identity-checks">
              <legend>A passkey (phishing-resistant) is required for</legend>
              {roles.map((r) => (
                <label key={r} className="check">
                  <input
                    type="checkbox"
                    checked={policy.phishingResistantRoles.includes(r)}
                    onChange={(e) =>
                      setPolicy({
                        ...policy,
                        phishingResistantRoles: toggle(
                          policy.phishingResistantRoles,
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
            <HelpTip doc="auth" className="muted identity-note">
              A session below its role&apos;s requirement can only manage its
              own security until the person confirms with the required factor. A
              provider&apos;s own MFA counts only when its sign-in policy trusts
              it.
            </HelpTip>
            <label className="check">
              <input
                type="checkbox"
                checked={policy.passwordless}
                onChange={(e) =>
                  setPolicy({ ...policy, passwordless: e.target.checked })
                }
              />
              Allow passwordless sign-in with passkeys registered for it
            </label>
          </Panel>
          <Panel
            title="Step-Up"
            action={
              <button
                type="button"
                onClick={() => setOps(recommended.join("\n"))}
              >
                Use Recommended
              </button>
            }
          >
            <SettingScope
              scope="instance"
              changed={!!stored && ops !== stored.stepUpOperations.join("\n")}
            />
            <Field
              label="Operations that need a fresh confirmation"
              keepHint
              hint="One per line, as METHOD and API path."
            >
              <textarea
                rows={6}
                spellCheck={false}
                value={ops}
                onChange={(e) => setOps(e.target.value)}
              />
            </Field>
          </Panel>
          <Panel title="Temporary Elevation and History">
            <SettingScope
              scope="instance"
              changed={differs(policy, stored, [
                "twoPersonAdmin",
                "maxElevationMinutes",
                "historyDays",
              ])}
            />
            <div className="identity-form-grid">
              <Field label="Longest elevation (minutes)" hint="15–480.">
                <input
                  type="number"
                  min={15}
                  max={480}
                  value={policy.maxElevationMinutes}
                  onChange={(e) =>
                    setPolicy({
                      ...policy,
                      maxElevationMinutes: Number(e.target.value),
                    })
                  }
                />
              </Field>
              <Field label="Keep policy history (days)" hint="30–3650.">
                <input
                  type="number"
                  min={30}
                  max={3650}
                  value={policy.historyDays}
                  onChange={(e) =>
                    setPolicy({
                      ...policy,
                      historyDays: Number(e.target.value),
                    })
                  }
                />
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={policy.twoPersonAdmin}
                  onChange={(e) =>
                    setPolicy({ ...policy, twoPersonAdmin: e.target.checked })
                  }
                />
                Administrator elevation needs two approvers
              </label>
            </div>
          </Panel>
          <div className="form-actions">
            <button className="primary" disabled={busy}>
              Save Security Policy
            </button>
          </div>
        </form>
      )}
      <Panel title="Policy History" meta={`${history.length}`} flush>
        {history.length === 0 ? (
          <p className="panel-note">No changes recorded yet.</p>
        ) : (
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Policy changes</caption>
              <thead>
                <tr>
                  <th scope="col">Change</th>
                  <th scope="col">What Changed</th>
                  <th scope="col">By</th>
                </tr>
              </thead>
              <tbody>
                {history.map((c) => (
                  <tr key={c.id}>
                    <th scope="row">
                      {c.kind}
                      <small className="muted session-method">
                        <Ago at={c.createdAt} />
                      </small>
                    </th>
                    <td className="identity-claim">
                      {changed(c.before, c.after) || "—"}
                    </td>
                    <td>{c.actor}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </div>
  );
}

type AdminSession = {
  id: string;
  createdAt: string;
  lastSeen: string;
  expiresAt: string;
  userAgent: string;
  address: string;
  method: string;
  current: boolean;
  assurance: string;
  userId: string;
  username: string;
};
const assuranceWords: Record<string, [string, Tone]> = {
  single: ["One factor", "neutral"],
  mfa: ["Second factor", "good"],
  "phishing-resistant": ["Passkey", "good"],
};

export function AssuranceText({ value }: { value: string }) {
  const [words, tone] = assuranceWords[value] ?? ["Unknown", "unknown" as Tone];
  return <Status tone={tone}>{words}</Status>;
}

/** Every signed-in session, with how it was proven. */
export function AllSessions({
  browser,
  onOpenUser,
}: {
  browser: (agent: string) => string;
  onOpenUser: (id: string) => void;
}) {
  const [list, setList] = useState<AdminSession[] | null>(null),
    [ending, setEnding] = useState<AdminSession | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<AdminSession[]>("/authentication/sessions"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  return (
    <>
      <ErrorBox error={error} />
      <Panel
        title="Signed-In Sessions"
        meta={list ? `${list.length}` : ""}
        flush
      >
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : (
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Sessions</caption>
              <thead>
                <tr>
                  <th scope="col">Person</th>
                  <th scope="col">Browser</th>
                  <th scope="col">Proven With</th>
                  <th scope="col">Last Active</th>
                  <th scope="col">
                    <span className="sr-only">End</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((s) => (
                  <tr key={s.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => onOpenUser(s.userId)}
                      >
                        {s.username}
                      </button>
                      {s.current && <span className="kind-tag">You</span>}
                    </th>
                    <td>
                      {browser(s.userAgent)}
                      <small className="muted session-method">
                        {s.address || "Unknown address"}
                      </small>
                    </td>
                    <td>
                      <AssuranceText value={s.assurance} />
                      <small className="muted session-method">{s.method}</small>
                    </td>
                    <td>
                      <Ago at={s.lastSeen} />
                      <small className="muted session-method">
                        <Ago at={s.expiresAt} prefix="ends " />
                      </small>
                    </td>
                    <td>
                      {!s.current && (
                        <button type="button" onClick={() => setEnding(s)}>
                          <LogOut size={16} aria-hidden="true" />
                          End
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {ending && (
        <Modal
          title={`End ${ending.username}'s Session?`}
          onClose={() => setEnding(null)}
        >
          <p>
            {browser(ending.userAgent)} at{" "}
            {ending.address || "an unknown address"} is signed out at its next
            request.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setEnding(null)}>
              Cancel
            </button>
            <button
              className="danger"
              onClick={() =>
                void (async () => {
                  try {
                    await api(
                      `/authentication/sessions/${ending.id}`,
                      "DELETE",
                    );
                    await load();
                  } catch (e) {
                    setError(message(e));
                  } finally {
                    setEnding(null);
                  }
                })()
              }
            >
              End Session
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

type Elevation = {
  id: string;
  userId: string;
  username: string;
  role: string;
  baseRole: string;
  justification: string;
  minutes: number;
  state: string;
  requiredApprovals: number;
  approvals: { by: string; at: string; note: string }[];
  requestedAt: string;
  activatedAt: string | null;
  expiresAt: string | null;
  endedAt: string | null;
  endedBy: string;
  note: string;
  usage?: { at: string; action: string; resource: string; outcome: string }[];
};
const elevationTone: Record<string, Tone> = {
  pending: "warn",
  approved: "good",
  active: "warn",
  denied: "neutral",
  expired: "neutral",
  revoked: "neutral",
  cancelled: "neutral",
};

function ElevationState({ e }: { e: Elevation }) {
  return (
    <>
      <Status tone={elevationTone[e.state] ?? "unknown"}>
        {e.state === "pending"
          ? `Waiting · ${e.approvals.length} of ${e.requiredApprovals} approvals`
          : e.state === "active" && e.expiresAt
            ? "Active"
            : e.state}
      </Status>
      {e.state === "active" && e.expiresAt && (
        <small className="muted session-method">
          <Ago at={e.expiresAt} prefix="ends " />
        </small>
      )}
      {e.approvals.length > 0 && (
        <small className="muted session-method">
          approved by {e.approvals.map((a) => a.by).join(", ")}
        </small>
      )}
    </>
  );
}

/** Privileged-access requests: approve, deny, revoke, and what was done. */
export function Elevations({ me }: { me: string }) {
  const [list, setList] = useState<Elevation[] | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<Elevation[]>("/authentication/elevations"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function act(path: string, method: string, body?: unknown) {
    setBusy(true);
    try {
      await api(path, method, body);
      await load();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="identity-detail">
      <ErrorBox error={error} />
      <HelpTip doc="auth" className="muted">
        People request a higher role for a limited time. Someone else approves
        it, and it ends on its own.
      </HelpTip>
      <Panel
        title="Requests"
        meta={
          list
            ? `${list.filter((e) => e.state === "pending").length} waiting`
            : ""
        }
        flush
      >
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : list.length === 0 ? (
          <p className="panel-note">No requests yet.</p>
        ) : (
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Elevation requests</caption>
              <thead>
                <tr>
                  <th scope="col">Request</th>
                  <th scope="col">Why</th>
                  <th scope="col">State</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((e) => (
                  <tr key={e.id}>
                    <th scope="row">
                      {e.username}: {e.baseRole} → {e.role}
                      <small className="muted session-method">
                        {e.minutes} minutes · <Ago at={e.requestedAt} />
                      </small>
                    </th>
                    <td>
                      {e.justification}
                      {(e.usage?.length ?? 0) > 0 && (
                        <details>
                          <summary>
                            {e.usage!.length} Actions While Elevated
                          </summary>
                          <ul className="identity-list">
                            {e.usage!.map((u, i) => (
                              <li key={i}>
                                <code>{u.action}</code>{" "}
                                <small className="muted">
                                  <Ago at={u.at} /> · {u.outcome}
                                </small>
                              </li>
                            ))}
                          </ul>
                        </details>
                      )}
                    </td>
                    <td>
                      <ElevationState e={e} />
                    </td>
                    <td>
                      <div className="button-row">
                        {e.state === "pending" &&
                          e.username !== me &&
                          !e.approvals.some((a) => a.by === me) && (
                            <>
                              <button
                                type="button"
                                disabled={busy}
                                onClick={() =>
                                  void act(
                                    `/authentication/elevations/${e.id}/decision`,
                                    "POST",
                                    { approve: true, note: "" },
                                  )
                                }
                              >
                                Approve
                              </button>
                              <button
                                type="button"
                                disabled={busy}
                                onClick={() =>
                                  void act(
                                    `/authentication/elevations/${e.id}/decision`,
                                    "POST",
                                    { approve: false, note: "" },
                                  )
                                }
                              >
                                Deny
                              </button>
                            </>
                          )}
                        {["pending", "approved", "active"].includes(
                          e.state,
                        ) && (
                          <button
                            type="button"
                            className="danger"
                            disabled={busy}
                            onClick={() =>
                              void act(`/me/elevations/${e.id}`, "DELETE")
                            }
                          >
                            Revoke
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </div>
  );
}

/** A person's own elevation: request, follow, start and end it. */
export function MyElevation({
  role,
  maxMinutes = 240,
}: {
  role: string;
  maxMinutes?: number;
}) {
  const [list, setList] = useState<Elevation[]>([]),
    [form, setForm] = useState({
      role: role === "viewer" ? "operator" : "admin",
      minutes: 60,
      justification: "",
    }),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<Elevation[]>("/me/elevations"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function act(work: () => Promise<string>) {
    setBusy(true);
    try {
      setNotice(await work());
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const open = list.find((e) =>
    ["pending", "approved", "active"].includes(e.state),
  );
  if (role === "admin" && !open) return null;
  return (
    <section className="panel" aria-labelledby="elevation-title">
      <h3 id="elevation-title">Temporary Access</h3>
      <HelpTip doc="auth">
        Ask for a higher role for a limited time. Someone else approves it, and
        it ends on its own.
      </HelpTip>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {open ? (
        <div className="identity-result">
          <p>
            <strong>
              {open.baseRole} → {open.role}
            </strong>{" "}
            for {open.minutes} minutes: {open.justification}
          </p>
          <ElevationState e={open} />
          <div className="button-row">
            {open.state === "approved" && (
              <button
                type="button"
                className="primary"
                disabled={busy}
                onClick={() =>
                  void act(async () => {
                    await api(`/me/elevations/${open.id}/activate`, "POST");
                    return `You are ${open.role} for ${open.minutes} minutes. Reload pages to see the new controls.`;
                  })
                }
              >
                <ArrowUpCircle size={16} aria-hidden="true" />
                Start Now
              </button>
            )}
            <button
              type="button"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  await api(`/me/elevations/${open.id}`, "DELETE");
                  return open.state === "active"
                    ? "Elevation ended."
                    : "Request cancelled.";
                })
              }
            >
              {open.state === "active" ? "End Now" : "Cancel Request"}
            </button>
          </div>
        </div>
      ) : (
        <form
          className="identity-form-grid"
          onSubmit={(e) => {
            e.preventDefault();
            void act(async () => {
              const r = await api<{ requiredApprovals: number }>(
                "/me/elevations",
                "POST",
                form,
              );
              setForm({ ...form, justification: "" });
              return `Requested. It needs ${r.requiredApprovals} approval${r.requiredApprovals === 1 ? "" : "s"}.`;
            });
          }}
        >
          <Field label="Role">
            <select
              value={form.role}
              onChange={(e) => setForm({ ...form, role: e.target.value })}
            >
              {role === "viewer" && <option value="operator">operator</option>}
              <option value="admin">admin</option>
            </select>
          </Field>
          <Field helpDoc="auth" label="For (minutes)" hint={`5–${maxMinutes}.`}>
            <input
              type="number"
              min={5}
              max={maxMinutes}
              value={form.minutes}
              onChange={(e) =>
                setForm({ ...form, minutes: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Why" hint="Approvers and the audit log see it.">
            <input
              required
              minLength={10}
              maxLength={1000}
              value={form.justification}
              onChange={(e) =>
                setForm({ ...form, justification: e.target.value })
              }
            />
          </Field>
          <div className="form-actions identity-wide">
            <button disabled={busy}>Request</button>
          </div>
        </form>
      )}
    </section>
  );
}
