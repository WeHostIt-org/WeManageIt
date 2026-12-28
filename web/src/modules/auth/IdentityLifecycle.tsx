import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { ClipboardCheck, UserMinus } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status, type Tone } from "../../components/workspace";
import type { IdentityProvider, WorkspaceRef } from "./identityTypes";
import { HelpTip } from "../../components/HelpTip";

export type AuthUser = {
  id: string;
  username: string;
  role: string;
  roleSource: string;
  // kind is person, service, guest or share (a Share User).
  kind?: string;
  status: string;
  statusReason: string;
  email: string;
  owner: string;
  ownerId: string;
  lastSeen: string | null;
  expiresAt: string | null;
  offboarded: string | null;
  mfa: boolean;
  emergency: boolean;
};

export const statusTone: Record<string, Tone> = {
  active: "good",
  pending: "warn",
  suspended: "warn",
  disabled: "neutral",
  deleted: "neutral",
};

export function statusWords(u: { status: string; offboarded: string | null }) {
  if (u.status === "disabled" && u.offboarded) return "offboarded";
  return u.status;
}

const filters: [string, string][] = [
  ["current", "Active and pending"],
  ["all", "All accounts"],
  ["suspended", "Suspended"],
  ["disabled", "Disabled and offboarded"],
  ["deleted", "Deleted"],
];

/** Every account, with its state, owner and last activity; select several
 * to offboard them together. */
export function UsersTable({
  users,
  providers,
  onOpen,
  onChanged,
}: {
  users: AuthUser[] | null;
  providers: IdentityProvider[];
  onOpen: (id: string) => void;
  onChanged: () => Promise<void>;
}) {
  const [filter, setFilter] = useState("current"),
    [query, setQuery] = useState(""),
    [selected, setSelected] = useState<string[]>([]),
    [offboarding, setOffboarding] = useState(false);
  const shown = useMemo(
    () =>
      (users ?? []).filter((u) => {
        const q = query.trim().toLowerCase();
        if (q && !(u.username + " " + u.email).toLowerCase().includes(q))
          return false;
        switch (filter) {
          case "current":
            return u.status === "active" || u.status === "pending";
          case "all":
            return true;
        }
        return u.status === filter;
      }),
    [users, filter, query],
  );
  const toggle = (id: string, on: boolean) =>
    setSelected((s) => (on ? [...s, id] : s.filter((x) => x !== id)));
  const pending = (users ?? []).filter((u) => u.status === "pending");
  return (
    <>
      {pending.length > 0 && (
        <PendingApprovals pending={pending} onChanged={onChanged} />
      )}
      <Panel
        title="Users"
        meta={users ? `${shown.length} of ${users.length} accounts` : ""}
        action={
          <button
            type="button"
            disabled={selected.length === 0}
            onClick={() => setOffboarding(true)}
          >
            <UserMinus size={16} aria-hidden="true" />
            Offboard{selected.length ? ` ${selected.length}` : ""}
          </button>
        }
        flush
      >
        <div className="identity-filters">
          <Field label="Show">
            <select value={filter} onChange={(e) => setFilter(e.target.value)}>
              {filters.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Find">
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Username or email"
            />
          </Field>
        </div>
        {!users ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : shown.length === 0 ? (
          <p className="panel-note">No accounts match.</p>
        ) : (
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Accounts</caption>
              <thead>
                <tr>
                  <th scope="col">
                    <span className="sr-only">Select</span>
                  </th>
                  <th scope="col">User</th>
                  <th scope="col">Role</th>
                  <th scope="col">Status</th>
                  <th scope="col">Last Active</th>
                  <th scope="col">Owner</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((u) => (
                  <tr key={u.id}>
                    <td>
                      {u.status !== "deleted" && (
                        <input
                          type="checkbox"
                          aria-label={`Select ${u.username}`}
                          checked={selected.includes(u.id)}
                          onChange={(e) => toggle(u.id, e.target.checked)}
                        />
                      )}
                    </td>
                    <th scope="row">
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => onOpen(u.id)}
                      >
                        {u.username}
                      </button>
                      {u.emergency && (
                        <span className="kind-tag">Emergency</span>
                      )}
                      {u.kind === "guest" && (
                        <span className="kind-tag">Guest</span>
                      )}
                      {u.kind === "share" && (
                        <span className="kind-tag">Share User</span>
                      )}
                      {u.kind === "service" && (
                        <span className="kind-tag">Service account</span>
                      )}
                      {u.email && (
                        <small className="muted session-method">
                          {u.email}
                        </small>
                      )}
                    </th>
                    <td>
                      {u.role}
                      {!u.mfa && u.status === "active" && (
                        <small className="muted session-method">
                          No second factor
                        </small>
                      )}
                    </td>
                    <td>
                      <Status tone={statusTone[u.status] ?? "unknown"}>
                        {statusWords(u)}
                      </Status>
                      {u.statusReason && (
                        <small className="muted session-method">
                          {u.statusReason}
                        </small>
                      )}
                      {u.expiresAt && u.status === "active" && (
                        <small className="muted session-method">
                          <Ago at={u.expiresAt} prefix="Expires " />
                        </small>
                      )}
                    </td>
                    <td>{u.lastSeen ? <Ago at={u.lastSeen} /> : "Never"}</td>
                    <td>{u.owner || "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {offboarding && (
        <Offboard
          ids={selected}
          users={users ?? []}
          providers={providers}
          onClose={() => setOffboarding(false)}
          onDone={async () => {
            setSelected([]);
            setOffboarding(false);
            await onChanged();
          }}
        />
      )}
    </>
  );
}

type Impact = {
  userId: string;
  username: string;
  role: string;
  sessions: number;
  apiKeys: number;
  challenges: number;
  terminals: number;
  jobs: number;
  workspaces: number;
  invitations: number;
  identities: number;
  elevations: number;
  owned: { table: string; label: string; count: number }[];
  blocked: string;
};

function impactLines(i: Impact, jobs: string) {
  const out: string[] = [];
  const add = (n: number, one: string, many = one + "s") =>
    n > 0 && out.push(`${n} ${n === 1 ? one : many}`);
  add(i.sessions, "session");
  add(i.apiKeys, "API key");
  add(i.challenges, "pending sign-in");
  add(i.terminals, "live terminal");
  add(i.workspaces, "workspace membership");
  add(i.invitations, "open invitation");
  add(i.elevations, "temporary elevation");
  const ends = out.length ? [`Ends ${out.join(", ")}`] : [];
  for (const o of i.owned) ends.push(`Transfers ${o.count} ${o.label}`);
  if (i.jobs > 0)
    ends.push(
      `${i.jobs} queued or running job${i.jobs === 1 ? "" : "s"} ${jobs === "cancel" ? "cancelled" : "left to finish"}`,
    );
  return ends;
}

/** Reviewed bulk offboarding: preview, then apply all or nothing. */
export function Offboard({
  ids,
  users,
  providers,
  onClose,
  onDone,
}: {
  ids: string[];
  users: AuthUser[];
  providers: IdentityProvider[];
  onClose: () => void;
  onDone: () => Promise<void>;
}) {
  const [transferTo, setTransferTo] = useState(""),
    [providerId, setProviderId] = useState(""),
    [jobs, setJobs] = useState("cancel"),
    [reason, setReason] = useState(""),
    [impacts, setImpacts] = useState<Impact[] | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const body = { userIds: ids, transferTo, providerId, jobs, reason };
  useEffect(() => {
    let live = true;
    void api<Impact[]>("/authentication/offboarding/preview", "POST", body)
      .then((x) => live && setImpacts(x))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [transferTo, providerId, jobs]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/authentication/offboarding", "POST", body);
      await onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const heirs = users.filter(
    (u) => u.status === "active" && !ids.includes(u.id),
  );
  const blocked = impacts?.some((i) => i.blocked);
  return (
    <Modal
      title={`Offboard ${ids.length} ${ids.length === 1 ? "account" : "accounts"}`}
      onClose={onClose}
      wide
    >
      <form className="form-stack" onSubmit={submit}>
        <ErrorBox error={error} />
        <div className="identity-form-grid">
          <Field label="Scope">
            <select
              value={providerId}
              onChange={(e) => setProviderId(e.target.value)}
            >
              <option value="">The whole account</option>
              {providers.map((p) => (
                <option key={p.id} value={p.id}>
                  Only the {p.name} sign-in
                </option>
              ))}
            </select>
          </Field>
          {!providerId && (
            <>
              <Field
                label="Transfer what they own to"
                hint="Schedules, repositories, automations and other configuration."
              >
                <select
                  value={transferTo}
                  onChange={(e) => setTransferTo(e.target.value)}
                >
                  <option value="">Nobody</option>
                  {heirs.map((u) => (
                    <option key={u.id} value={u.id}>
                      {u.username}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Their queued and running jobs">
                <select value={jobs} onChange={(e) => setJobs(e.target.value)}>
                  <option value="cancel">Cancel them</option>
                  <option value="keep">Let them finish</option>
                </select>
              </Field>
            </>
          )}
          <Field label="Reason" hint="Kept with the record.">
            <input
              required
              maxLength={300}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          </Field>
        </div>
        {!impacts ? (
          <p className="muted">Checking what changes…</p>
        ) : (
          <ul
            className="identity-list identity-result"
            aria-label="What changes"
          >
            {impacts.map((i) => (
              <li key={i.userId}>
                {i.blocked ? (
                  <Status tone="bad">
                    {i.username}: {i.blocked}
                  </Status>
                ) : (
                  <Status tone="warn">{i.username}</Status>
                )}
                {providerId ? (
                  <small className="muted session-method">
                    Removes this sign-in and what it granted, and ends their
                    sessions. The account stays.
                  </small>
                ) : (
                  impactLines(i, jobs).map((l) => (
                    <small key={l} className="muted session-method">
                      {l}
                    </small>
                  ))
                )}
              </li>
            ))}
          </ul>
        )}
        <p className="muted">
          {providerId
            ? "The provider cannot bring this sign-in back on its own: it would arrive as a new account."
            : "Accounts are disabled and marked offboarded. Their linked sign-ins stay attached, so no provider can recreate or reactivate them; bringing one back is a deliberate step."}
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="danger"
            disabled={busy || !impacts || blocked || !reason.trim()}
          >
            Offboard
          </button>
        </div>
      </form>
    </Modal>
  );
}

type Line = {
  id: string;
  username: string;
  role: string;
  status: string;
  lastSeen: string | null;
  expiresAt: string | null;
  owner: string;
  createdAt: string;
  reason: string;
};
type Report = {
  dormantDays: number;
  dormant: Line[];
  expiring: Line[];
  pending: Line[];
  unowned: Line[];
  suspended: Line[];
};

/** Accounts that need a decision: dormant, expiring, waiting, held or
 * without anyone accountable. */
export function LifecycleReport({ onOpen }: { onOpen: (id: string) => void }) {
  const [days, setDays] = useState(90),
    [report, setReport] = useState<Report | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    void api<Report>("/authentication/lifecycle?dormantDays=" + days)
      .then(setReport)
      .catch((e) => setError(message(e)));
  }, [days]);
  const section = (
    title: string,
    list: Line[],
    empty: string,
    detail: (l: Line) => React.ReactNode,
  ) => (
    <Panel title={title} meta={`${list.length}`}>
      {list.length === 0 ? (
        <p className="muted">{empty}</p>
      ) : (
        <ul className="identity-list">
          {list.map((l) => (
            <li key={l.id}>
              <button
                type="button"
                className="text-button"
                onClick={() => onOpen(l.id)}
              >
                {l.username}
              </button>{" "}
              <small className="muted">
                {l.role} · {detail(l)}
              </small>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
  return (
    <div className="identity-detail">
      <ErrorBox error={error} />
      <Field label="Dormant after (days)">
        <select value={days} onChange={(e) => setDays(Number(e.target.value))}>
          {[30, 60, 90, 180, 365].map((d) => (
            <option key={d} value={d}>
              {d}
            </option>
          ))}
        </select>
      </Field>
      {!report ? (
        <LoadingPlaceholder label="Loading…" />
      ) : (
        <div className="identity-columns">
          {section(
            `Dormant for ${report.dormantDays}+ days`,
            report.dormant,
            "Everyone active has been seen recently.",
            (l) =>
              l.lastSeen ? (
                <Ago at={l.lastSeen} prefix="last seen " />
              ) : (
                <>
                  never seen, created <Ago at={l.createdAt} />
                </>
              ),
          )}
          {section(
            "Expiring within 14 days",
            report.expiring,
            "No account expires soon.",
            (l) => (
              <Ago at={l.expiresAt!} prefix="expires " />
            ),
          )}
          {section(
            "Awaiting approval",
            report.pending,
            "Nobody is waiting.",
            (l) => (
              <Ago at={l.createdAt} prefix="asked " />
            ),
          )}
          {section(
            "Suspended",
            report.suspended,
            "No account is on hold.",
            (l) => l.reason || "no reason given",
          )}
          {section(
            "Nobody accountable",
            report.unowned,
            "Every non-administrator account has an owner.",
            (l) =>
              l.lastSeen ? (
                <Ago at={l.lastSeen} prefix="last seen " />
              ) : (
                "never seen"
              ),
          )}
        </div>
      )}
    </div>
  );
}

type ReviewItem = {
  reviewId: string;
  review: string;
  userId: string;
  username: string;
  reviewer: string;
  snapshot: {
    role?: string;
    roleSource?: string;
    lastSeen?: string | null;
    mfa?: boolean;
  };
  decision: "" | "retain" | "revoke";
  note: string;
  decidedBy: string;
  decidedAt: string | null;
  appliedAt: string | null;
  dueAt: string;
};
type Review = {
  id: string;
  name: string;
  createdBy: string;
  createdAt: string;
  dueAt: string;
  repeatDays: number;
  closedAt: string | null;
  closedBy: string;
  total: number;
  decided: number;
  revoked: number;
  items?: ReviewItem[];
};

/** Recurring access reviews: owners retain or revoke, closing applies. */
export function Reviews({
  providers,
  workspaces,
  me,
  onChanged,
}: {
  providers: IdentityProvider[];
  workspaces: WorkspaceRef[];
  me: string;
  onChanged: () => Promise<void>;
}) {
  const [list, setList] = useState<Review[] | null>(null),
    [open, setOpen] = useState(""),
    [form, setForm] = useState({
      name: "",
      role: "",
      workspace: "",
      providerId: "",
      dueDays: 14,
      repeatDays: 90,
    }),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<Review[]>("/authentication/reviews"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function start(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const r = await api<{ id: string; accounts: number }>(
        "/authentication/reviews",
        "POST",
        form,
      );
      setNotice(
        `Review started for ${r.accounts} accounts. Owners see their part under Settings, Your Account.`,
      );
      setForm({ ...form, name: "" });
      await load();
      setOpen(r.id);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  if (open)
    return (
      <ReviewDetail
        id={open}
        me={me}
        onBack={() => {
          setOpen("");
          void load();
        }}
        onChanged={onChanged}
      />
    );
  return (
    <div className="identity-detail">
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <Panel
        title="Reviews"
        meta={list ? `${list.filter((r) => !r.closedAt).length} open` : ""}
        flush
      >
        {!list ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : list.length === 0 ? (
          <p className="panel-note">No reviews yet.</p>
        ) : (
          <div className="table-scroll">
            <table>
              <caption className="sr-only">Access reviews</caption>
              <thead>
                <tr>
                  <th scope="col">Review</th>
                  <th scope="col">Progress</th>
                  <th scope="col">State</th>
                </tr>
              </thead>
              <tbody>
                {list.map((r) => (
                  <tr key={r.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => setOpen(r.id)}
                      >
                        {r.name}
                      </button>
                      <small className="muted session-method">
                        {r.createdBy}, <Ago at={r.createdAt} />
                        {r.repeatDays > 0 && ` · every ${r.repeatDays} days`}
                      </small>
                    </th>
                    <td>
                      {r.decided} of {r.total} decided
                      {r.revoked > 0 && (
                        <small className="muted session-method">
                          {r.revoked} to revoke
                        </small>
                      )}
                    </td>
                    <td>
                      {r.closedAt ? (
                        <Status tone="neutral">Closed by {r.closedBy}</Status>
                      ) : new Date(r.dueAt) < new Date() ? (
                        <Status tone="warn">Overdue</Status>
                      ) : (
                        <Status tone="good">
                          Open · <Ago at={r.dueAt} prefix="due " />
                        </Status>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="Start a Review">
        <form className="identity-form-grid" onSubmit={start}>
          <Field label="Name">
            <input
              required
              maxLength={120}
              value={form.name}
              onChange={(e) => setForm({ ...form, name: e.target.value })}
              placeholder="Quarterly operator review"
            />
          </Field>
          <Field label="Accounts with role">
            <select
              value={form.role}
              onChange={(e) => setForm({ ...form, role: e.target.value })}
            >
              <option value="">Any role</option>
              <option value="viewer">viewer</option>
              <option value="operator">operator</option>
              <option value="admin">admin</option>
            </select>
          </Field>
          {workspaces.length > 0 && (
            <Field label="Members of">
              <select
                value={form.workspace}
                onChange={(e) =>
                  setForm({ ...form, workspace: e.target.value })
                }
              >
                <option value="">Any workspace</option>
                {workspaces.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Signing in with">
            <select
              value={form.providerId}
              onChange={(e) => setForm({ ...form, providerId: e.target.value })}
            >
              <option value="">Any provider</option>
              {providers.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Due in (days)">
            <input
              type="number"
              min={1}
              max={90}
              value={form.dueDays}
              onChange={(e) =>
                setForm({ ...form, dueDays: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Repeat every (days)" hint="0 for a one-off review.">
            <input
              type="number"
              min={0}
              max={366}
              value={form.repeatDays}
              onChange={(e) =>
                setForm({ ...form, repeatDays: Number(e.target.value) })
              }
            />
          </Field>
          <HelpTip doc="auth" className="muted identity-wide">
            Each account is reviewed by its owner, or by you when it has none.
            Nobody reviews their own access.
          </HelpTip>
          <div className="form-actions identity-wide">
            <button className="primary" disabled={busy}>
              <ClipboardCheck size={16} aria-hidden="true" />
              Start Review
            </button>
          </div>
        </form>
      </Panel>
    </div>
  );
}

export function snapshotWords(s: ReviewItem["snapshot"]) {
  const parts = [s.role ?? "unknown role"];
  if (s.roleSource?.startsWith("provider:")) parts.push("from role mappings");
  else if (s.roleSource === "manual") parts.push("set by hand");
  parts.push(s.mfa ? "second factor set" : "no second factor");
  return parts.join(" · ");
}

export function DecisionButtons({
  item,
  onDecide,
  busy,
}: {
  item: { username: string; decision: string };
  onDecide: (d: "retain" | "revoke") => void;
  busy: boolean;
}) {
  return (
    <div className="button-row">
      <button
        type="button"
        disabled={busy}
        aria-pressed={item.decision === "retain"}
        onClick={() => onDecide("retain")}
      >
        Retain<span className="sr-only"> {item.username}</span>
      </button>
      <button
        type="button"
        disabled={busy}
        aria-pressed={item.decision === "revoke"}
        onClick={() => onDecide("revoke")}
      >
        Revoke<span className="sr-only"> {item.username}</span>
      </button>
    </div>
  );
}

function ReviewDetail({
  id,
  me,
  onBack,
  onChanged,
}: {
  id: string;
  me: string;
  onBack: () => void;
  onChanged: () => Promise<void>;
}) {
  const [r, setR] = useState<Review | null>(null),
    [closing, setClosing] = useState(false),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setR(await api<Review>("/authentication/reviews/" + id));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [id]);
  async function decide(user: string, decision: string) {
    setBusy(true);
    try {
      await api(`/authentication/reviews/${id}/items/${user}`, "PUT", {
        decision,
        note: "",
      });
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!r)
    return (
      <>
        <ErrorBox error={error} />
        <LoadingPlaceholder label="Loading…" />
      </>
    );
  const items = r.items ?? [];
  const undecided = items.filter((i) => !i.decision).length;
  return (
    <div className="identity-detail">
      <p>
        <button type="button" onClick={onBack}>
          All Reviews
        </button>
      </p>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <Panel
        title={r.name}
        meta={`${r.decided} of ${r.total} decided`}
        action={
          !r.closedAt && (
            <button
              type="button"
              className="primary"
              onClick={() => setClosing(true)}
            >
              Close and Apply
            </button>
          )
        }
        flush
      >
        <div className="table-scroll">
          <table>
            <caption className="sr-only">Accounts under review</caption>
            <thead>
              <tr>
                <th scope="col">Account</th>
                <th scope="col">At the Start</th>
                <th scope="col">Reviewer</th>
                <th scope="col">Decision</th>
              </tr>
            </thead>
            <tbody>
              {items.map((i) => (
                <tr key={i.userId}>
                  <th scope="row">{i.username}</th>
                  <td>
                    {snapshotWords(i.snapshot)}
                    <small className="muted session-method">
                      {i.snapshot.lastSeen ? (
                        <Ago at={i.snapshot.lastSeen} prefix="last seen " />
                      ) : (
                        "never seen"
                      )}
                    </small>
                  </td>
                  <td>{i.reviewer || "Unassigned"}</td>
                  <td>
                    {i.decision ? (
                      <Status tone={i.decision === "retain" ? "good" : "warn"}>
                        {i.decision === "retain"
                          ? "Retain"
                          : i.appliedAt
                            ? "Revoked"
                            : "Revoke"}
                      </Status>
                    ) : (
                      <Status tone="unknown">Not decided</Status>
                    )}
                    {i.decidedBy && (
                      <small className="muted session-method">
                        {i.decidedBy}
                        {i.note && ` · ${i.note}`}
                      </small>
                    )}
                    {!r.closedAt && i.username !== me && (
                      <DecisionButtons
                        item={i}
                        busy={busy}
                        onDecide={(d) => void decide(i.userId, d)}
                      />
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      {closing && (
        <Modal title={`Close “${r.name}”?`} onClose={() => setClosing(false)}>
          <p>
            {r.revoked} {r.revoked === 1 ? "account is" : "accounts are"}{" "}
            suspended now
            {undecided > 0 &&
              `; ${undecided} undecided ${undecided === 1 ? "account keeps" : "accounts keep"} their access`}
            .
            {r.repeatDays > 0 &&
              ` The next round starts and is due in ${r.repeatDays} days.`}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setClosing(false)}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                void (async () => {
                  setBusy(true);
                  try {
                    const x = await api<{ suspended: string[] | null }>(
                      `/authentication/reviews/${id}/close`,
                      "POST",
                    );
                    setNotice(
                      x.suspended?.length
                        ? `Closed. Suspended ${x.suspended.join(", ")}.`
                        : "Closed. Nobody was suspended.",
                    );
                    await load();
                    await onChanged();
                  } catch (e) {
                    setError(message(e));
                  } finally {
                    setBusy(false);
                    setClosing(false);
                  }
                })()
              }
            >
              Close and Apply
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

/** Review assignments and owned accounts, for anyone: delegated
 * administration under Account & security. */
export function MyReviews() {
  const [data, setData] = useState<{
      items: ReviewItem[];
      people: Line[];
    } | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      setData(await api("/me/reviews"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  if (!data || (data.items.length === 0 && data.people.length === 0))
    return null;
  return (
    <Panel
      title="Access Reviews and People You Own"
      meta={`${data.items.filter((i) => !i.decision).length} to decide`}
    >
      <ErrorBox error={error} />
      {data.items.length > 0 && (
        <ul className="identity-list">
          {data.items.map((i) => (
            <li key={i.reviewId + i.userId}>
              <strong>{i.username}</strong>{" "}
              <small className="muted">
                {i.review} · {snapshotWords(i.snapshot)} ·{" "}
                <Ago at={i.dueAt} prefix="due " />
              </small>
              <DecisionButtons
                item={i}
                busy={busy}
                onDecide={(d) =>
                  void (async () => {
                    setBusy(true);
                    try {
                      await api(
                        `/authentication/reviews/${i.reviewId}/items/${i.userId}`,
                        "PUT",
                        { decision: d, note: "" },
                      );
                      await load();
                    } catch (e) {
                      setError(message(e));
                    } finally {
                      setBusy(false);
                    }
                  })()
                }
              />
            </li>
          ))}
        </ul>
      )}
      {data.people.length > 0 && (
        <p className="muted identity-note">
          You are accountable for{" "}
          {data.people
            .map((p) => `${p.username} (${p.role}, ${p.status})`)
            .join(", ")}
          .
        </p>
      )}
    </Panel>
  );
}

/** Sign-ups waiting for an administrator: approve or decline each. */
function PendingApprovals({
  pending,
  onChanged,
}: {
  pending: AuthUser[];
  onChanged: () => Promise<void>;
}) {
  const [deciding, setDeciding] = useState<{
      user: AuthUser;
      approve: boolean;
    } | null>(null),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  return (
    <Panel title="Waiting for Approval" meta={`${pending.length}`}>
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <ul className="identity-list pending-list">
        {pending.map((u) => (
          <li key={u.id}>
            <span>
              <strong>{u.username}</strong>
              <small className="muted">
                {" "}
                {u.role}
                {u.email && ` · ${u.email}`}
              </small>
            </span>
            <span className="button-row">
              <button
                type="button"
                disabled={busy}
                onClick={() => setDeciding({ user: u, approve: true })}
              >
                Approve<span className="sr-only"> {u.username}</span>
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => setDeciding({ user: u, approve: false })}
              >
                Decline<span className="sr-only"> {u.username}</span>
              </button>
            </span>
          </li>
        ))}
      </ul>
      <HelpTip doc="auth" className="muted identity-note">
        New accounts start as viewers. Declining disables the account; it can be
        approved later from its page.
      </HelpTip>
      {deciding && (
        <Modal
          title={`${deciding.approve ? "Approve" : "Decline"} ${deciding.user.username}?`}
          onClose={() => setDeciding(null)}
        >
          <p>
            {deciding.approve
              ? `They can sign in with the ${deciding.user.role} role. Confirm this person should have access.`
              : "The account is disabled and cannot sign in."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setDeciding(null)}>
              Cancel
            </button>
            <button
              className={deciding.approve ? "primary" : "danger"}
              disabled={busy}
              onClick={() =>
                void (async () => {
                  setBusy(true);
                  try {
                    await api(
                      `/authentication/users/${deciding.user.id}`,
                      "PUT",
                      {
                        status: deciding.approve ? "active" : "disabled",
                        reason: deciding.approve ? "" : "Sign-up declined",
                      },
                    );
                    setNotice(
                      `${deciding.user.username} was ${deciding.approve ? "approved" : "declined"}.`,
                    );
                    setError("");
                    await onChanged();
                  } catch (e) {
                    setError(message(e));
                  } finally {
                    setBusy(false);
                    setDeciding(null);
                  }
                })()
              }
            >
              {deciding.approve ? "Approve" : "Decline"}
            </button>
          </div>
        </Modal>
      )}
    </Panel>
  );
}
