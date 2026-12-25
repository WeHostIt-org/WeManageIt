import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { Check, Copy, RefreshCw, X } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  SectionTitle,
} from "../../components/ui";
import SchemaForm, {
  defaults,
  missing,
  type InputSchema,
  type Values,
} from "../actions/SchemaForm";
import { Markdown } from "../actions/ResultView";
import { ApprovalTeleport } from "../teleport/ApprovalTeleport";
import { poll } from "../../lib/poll";
import { serves, useEdition } from "../../lib/edition";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { AIHelperButton } from "../ai/assistant/AIHelp";
import { SettingScope } from "../../components/SettingsSection";

const kindLabels: Record<string, string> = {
  workflow: "Workflow",
  flow: "Flow",
  remediation: "Remediation plan",
  teleport: "Teleport access request",
};

export type Approval = {
  id: string;
  workspaceId: string;
  kind: "workflow" | "flow" | "remediation" | "teleport";
  runId: string;
  key: string;
  sourceId: string;
  sourceName: string;
  title: string;
  description: string;
  form?: InputSchema;
  requireAuth: boolean;
  disallowSelf: boolean;
  groups: string[];
  startedBy: string;
  state: string;
  response?: Values;
  message?: string;
  responder?: string;
  createdAt: string;
  expiresAt: string;
  resolvedAt?: string;
  canRespond: boolean;
  why?: string;
  // soleAdmin: the caller asked for this and is the only administrator, so
  // they may approve it themselves, with a reason and a recent sign-in.
  soleAdmin?: boolean;
  urls?: { page: string; resume: string; cancel: string };
};

export const approvalTone = (state: string) =>
  state === "approved"
    ? "good"
    : state === "waiting"
      ? "warn"
      : state === "rejected" || state === "expired" || state === "cancelled"
        ? "bad"
        : "neutral";

// rules describes who may respond.
function rules(a: Pick<Approval, "requireAuth" | "disallowSelf" | "groups">) {
  const out: string[] = [];
  if (a.groups.length) out.push("members of " + a.groups.join(", "));
  else if (a.requireAuth) out.push("signed-in workspace members");
  else out.push("anyone with the link");
  if (a.disallowSelf) out.push("not whoever started the run");
  return out.join(" · ");
}

// REASON is how long a written reason is (approvals/sole.go).
const REASON = { least: 10, most: 1000 };
const enough = (s: string) => [...s.trim()].length >= REASON.least;

// Respond is an approval's prompt: its description, its form, and the
// buttons to approve or reject, for people who may respond.
export function Respond({
  approval,
  onDone,
}: {
  approval: Approval;
  onDone?: (a: Approval) => void;
}) {
  const [values, setValues] = useState<Values>(() => defaults(approval.form)),
    [note, setNote] = useState(""),
    [reason, setReason] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  // Teleport access requests only where the edition runs Teleport.
  const edition = useEdition();
  async function answer(approve: boolean) {
    setBusy(true);
    setError("");
    try {
      const out = approve
        ? await api<Approval>(`/approvals/${approval.id}/approve`, "POST", {
            payload: values,
            ...(approval.soleAdmin ? { reason: reason.trim() } : {}),
          })
        : await api<Approval>(`/approvals/${approval.id}/reject`, "POST", {
            message: note,
          });
      onDone?.(out);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const gaps = missing(approval.form, values);
  // Not a form element: prompts sit inside other forms (the Flow editor).
  return (
    <div
      className="approval-respond"
      role="form"
      aria-label={"Respond to " + approval.title}
    >
      {approval.description && (
        <div
          className="approval-description"
          tabIndex={0}
          role="region"
          aria-label="What this approves"
        >
          <Markdown source={approval.description} />
        </div>
      )}
      <p className="muted">
        {approval.sourceName} · started by {approval.startedBy || "a Schedule"}{" "}
        · expires {formatDateTime(approval.expiresAt)} · {rules(approval)}
      </p>
      {approval.kind === "teleport" && serves(edition, "teleport") && (
        <ApprovalTeleport approvalId={approval.id} state={approval.state} />
      )}
      <ErrorBox error={error} />
      {approval.state !== "waiting" ? (
        <p>
          <Badge tone={approvalTone(approval.state)}>{approval.state}</Badge>
          {approval.responder ? ` by ${approval.responder}` : ""}
          {approval.message ? `: ${approval.message}` : ""}
        </p>
      ) : !approval.canRespond ? (
        <p className="muted">{approval.why}</p>
      ) : (
        <>
          {approval.form && (
            <SchemaForm
              schema={approval.form}
              value={values}
              onChange={setValues}
            />
          )}
          {approval.soleAdmin && (
            <>
              <p className="notice">
                You asked for this, and there is no other administrator to
                approve it. You may approve it yourself: say why, and confirm
                it&apos;s you when asked. The reason is recorded in the audit
                log and a notice is sent.
              </p>
              <Field
                label="Reason"
                hint={`Needed to approve, ${REASON.least} to ${REASON.most} characters.`}
              >
                <textarea
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                  maxLength={REASON.most}
                  rows={2}
                  required
                />
              </Field>
            </>
          )}
          <Field label="Message" hint="Shown with a rejection.">
            <input
              value={note}
              onChange={(e) => setNote(e.target.value)}
              maxLength={2000}
            />
          </Field>
          <div className="form-actions">
            <Button
              busyLabel="Approving…"
              type="button"
              disabled={
                busy ||
                gaps.length > 0 ||
                (approval.soleAdmin && !enough(reason))
              }
              onClick={() => answer(true)}
            >
              <Check size={16} /> Approve
            </Button>
            <Button
              busyLabel="Rejecting…"
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => answer(false)}
            >
              <X size={16} /> Reject
            </Button>
          </div>
        </>
      )}
    </div>
  );
}

// Prompt loads an approval by ID and shows its prompt, for run views.
export function Prompt({
  id,
  onDone,
  heading = true,
}: {
  id: string;
  onDone?: (a: Approval) => void;
  // heading is false where the title already shows.
  heading?: boolean;
}) {
  const [approval, setApproval] = useState<Approval | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<Approval>("/approvals/" + id)
      .then(setApproval)
      .catch((e) => setError(message(e)));
  }, [id]);
  if (error) return <ErrorBox error={error} />;
  if (!approval)
    return <LoadingPlaceholder label="Loading the approval…" kind="detail" />;
  return (
    <section className="approval-prompt" aria-label="Approval">
      {heading && <h4>{approval.title}</h4>}
      <Respond
        approval={approval}
        onDone={(a) => {
          setApproval({ ...a, canRespond: false });
          onDone?.(a);
        }}
      />
      {approval.urls && approval.state === "waiting" && (
        <Links urls={approval.urls} />
      )}
    </section>
  );
}

// Links shows an approval's links with copy buttons.
function Links({ urls }: { urls: NonNullable<Approval["urls"]> }) {
  return (
    <details className="approval-links">
      <summary>Links for People and Other Systems</summary>
      {(
        [
          ["Approval page", urls.page],
          ["Resume (POST a JSON response)", urls.resume],
          ["Cancel (POST)", urls.cancel],
        ] as const
      ).map(([label, url]) => (
        <div key={label} className="copy-row">
          <span>{label}</span>
          <code>{url}</code>
          <button
            type="button"
            className="icon-button"
            aria-label={"Copy " + label}
            onClick={() => void navigator.clipboard?.writeText(url)}
          >
            <Copy size={15} />
          </button>
        </div>
      ))}
    </details>
  );
}

type SoleSettings = {
  soleAdministrator: boolean;
  changeDays: number;
  alerterId: string;
};

type ApprovalSettings = SoleSettings & {
  channels: { id: string; name: string; kind: string; tested: boolean }[];
  otherAdministrators: boolean;
  emergencyAccounts: string[];
  recentChange?: { username: string; change: string; until: string };
  pending?: {
    approvalId: string;
    wanted: SoleSettings;
    requestedBy: string;
    expiresAt: string;
    noApprover: boolean;
  };
  version: number;
  updatedBy: string;
  updatedAt: string;
};

// SettingsPanel shows administrators whether the only administrator may
// approve their own requests, and changes it.
function SettingsPanel({ onAsked }: { onAsked: () => void }) {
  const [saved, setSaved] = useState<ApprovalSettings | null>(null),
    [on, setOn] = useState(false),
    [days, setDays] = useState(7),
    [alerter, setAlerter] = useState(""),
    [reason, setReason] = useState(""),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  function show(s: ApprovalSettings) {
    setSaved(s);
    setOn(s.soleAdministrator);
    setDays(s.changeDays);
    setAlerter(s.alerterId);
  }
  useEffect(() => {
    api<ApprovalSettings>("/approvals/settings")
      .then(show)
      .catch((e) => setError(message(e)));
  }, []);
  async function run(work: () => Promise<void>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await work();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const save = () =>
    run(async () => {
      if (!saved) return;
      const next = await api<ApprovalSettings>("/approvals/settings", "PUT", {
        soleAdministrator: on,
        changeDays: days,
        alerterId: alerter,
        reason: reason.trim(),
        version: saved.version,
      });
      setNotice(
        next.pending
          ? "Another administrator has to approve this change. It waits in the list."
          : "Approval settings saved.",
      );
      show(next);
      setReason("");
      onAsked();
    });
  // The test keeps what is typed: only which Alerters were tested changes.
  const test = () =>
    run(async () => {
      const next = await api<ApprovalSettings>(
        "/approvals/settings/test",
        "POST",
        { alerterId: alerter },
      );
      setSaved((s) => s && { ...s, channels: next.channels });
      setNotice("Test notice sent. Check that it arrived.");
    });
  const waits = !!saved?.pending && !saved.pending.noApprover;
  const changed =
    !!saved &&
    (on !== saved.soleAdministrator ||
      days !== saved.changeDays ||
      alerter !== saved.alerterId);
  const channel = saved?.channels.find((c) => c.id === alerter);
  const ready = !on || !!channel?.tested;
  return (
    <details className="panel">
      <summary>Approval Settings</summary>
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      {!saved ? (
        !error && <LoadingPlaceholder label="Loading the settings…" />
      ) : (
        <>
          <SettingScope scope="instance" changed={!!changed} />
          <label className="check">
            <input
              type="checkbox"
              checked={on}
              disabled={busy || waits}
              onChange={(e) => setOn(e.target.checked)}
            />
            The Only Administrator May Approve Their Own Requests
          </label>
          <p className="muted">
            For requests another administrator has to approve, when there is no
            other. Each time takes a recent sign-in and a written reason, and is
            audited and announced.{" "}
            {saved.otherAdministrators
              ? "There is another administrator now, so their approval is needed whatever this says."
              : "You are the only administrator now."}
            {saved.emergencyAccounts.length > 0 &&
              ` Emergency accounts do not count as another administrator: ${saved.emergencyAccounts.join(", ")}.`}
          </p>
          {saved.recentChange && (
            <p className="notice">
              {saved.recentChange.username} stopped being an administrator (
              {saved.recentChange.change}). The only administrator cannot
              approve their own requests until{" "}
              {formatDateTime(saved.recentChange.until)}.
            </p>
          )}
          {saved.pending && (
            <p className="muted">
              {saved.pending.requestedBy} asked to turn this{" "}
              {saved.pending.wanted.soleAdministrator ? "on" : "off"}.{" "}
              {saved.pending.noApprover
                ? "Nobody is left to approve that, so a new change replaces it."
                : `It waits for another administrator until ${formatDateTime(saved.pending.expiresAt)}.`}
            </p>
          )}
          <Field
            label="Days to Wait After an Administrator Is Removed"
            hint="1 to 90. Suspending, demoting or deleting the other administrator does not let the one left approve alone before then."
          >
            <input
              type="number"
              min={1}
              max={90}
              value={days}
              disabled={busy || waits}
              onChange={(e) => setDays(e.target.valueAsNumber || 0)}
            />
          </Field>
          <Field
            label="Tell People Through"
            hint={
              saved.channels.length
                ? "An Alerter outside this app. Every administrator is told in the app as well."
                : "Add an Alerter under Alerts first: the notice has to reach someone outside this app."
            }
          >
            <select
              value={alerter}
              disabled={busy || waits}
              onChange={(e) => setAlerter(e.target.value)}
            >
              <option value="">Choose an Alerter</option>
              {alerter && !channel && (
                <option value={alerter}>An Alerter that is gone or off</option>
              )}
              {saved.channels.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name} ({c.kind}){c.tested ? "" : ", not tested"}
                </option>
              ))}
            </select>
          </Field>
          {changed && (
            <Field
              label="Reason"
              hint={`${REASON.least} to ${REASON.most} characters.${
                saved.otherAdministrators
                  ? " Another administrator has to approve the change."
                  : ""
              }`}
            >
              <textarea
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                maxLength={REASON.most}
                rows={2}
                required
              />
            </Field>
          )}
          {on && !ready && (
            <p className="muted">
              Choose an Alerter and send it a test notice before this can be on.
            </p>
          )}
          <div className="form-actions">
            <Button
              busyLabel="Sending…"
              type="button"
              className="secondary"
              disabled={busy || !channel}
              onClick={test}
            >
              Send Test Notice
            </Button>
            <Button
              busyLabel="Saving…"
              type="button"
              disabled={
                busy ||
                waits ||
                !changed ||
                !ready ||
                days < 1 ||
                days > 90 ||
                !enough(reason)
              }
              onClick={save}
            >
              Save Settings
            </Button>
          </div>
        </>
      )}
    </details>
  );
}
// Approvals is the inbox: what runs wait for in the selected workspace.
export default function Approvals({
  workspace,
  admin,
}: {
  workspace?: string;
  admin?: boolean;
}) {
  const [list, setList] = useState<Approval[]>([]),
    [all, setAll] = useState(false),
    [open, setOpen] = useState(""),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [loading, setLoading] = useState(true);
  async function load() {
    setLoading(true);
    try {
      const q = new URLSearchParams();
      if (workspace) q.set("workspace", workspace);
      if (all) q.set("state", "all");
      setList(await api<Approval[]>("/approvals?" + q));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
    return poll(() => void load(), 10000);
  }, [workspace, all]);
  return (
    <>
      <SectionTitle
        helpDoc="approvals"
        eyebrow="AUTOMATION"
        title="Approvals"
        description="Durable workflows and Flows waiting for someone to approve, with their forms."
        action={
          <button
            className="icon-button"
            aria-label="Refresh approvals"
            onClick={() => void load()}
          >
            <RefreshCw size={18} className={loading ? "spin" : ""} />
          </button>
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="notice" role="status">
          {notice}
        </div>
      )}
      <div className="segmented" role="group" aria-label="Approvals shown">
        <button type="button" aria-pressed={!all} onClick={() => setAll(false)}>
          Waiting
        </button>
        <button type="button" aria-pressed={all} onClick={() => setAll(true)}>
          Recent
        </button>
      </div>
      {!loading && list.length === 0 ? (
        <Empty title={all ? "No Approvals Yet" : "Nothing Waits for You"}>
          <HelpTip as="span" doc="approvals">
            Workflows wait with approval() and Flows with approval steps.
          </HelpTip>
        </Empty>
      ) : (
        <div className="approval-list">
          {list.map((a) => (
            <article key={a.id} className="panel approval-card">
              <button
                type="button"
                className="approval-head"
                aria-expanded={open === a.id}
                onClick={() => setOpen(open === a.id ? "" : a.id)}
              >
                <div>
                  <strong>{a.title}</strong>
                  <small>
                    {kindLabels[a.kind] ?? a.kind} {a.sourceName} ·{" "}
                    {formatDateTime(a.createdAt)}
                  </small>
                </div>
                <Badge tone={approvalTone(a.state)}>{a.state}</Badge>
                {a.state === "waiting" &&
                  (a.canRespond ? (
                    <Badge tone="good">you can respond</Badge>
                  ) : (
                    <Badge>view only</Badge>
                  ))}
              </button>
              {open === a.id && a.state === "waiting" && (
                <div className="ai-helpers">
                  <AIHelperButton
                    helper="plan_risk"
                    node="automation/approvals"
                    item={{ kind: "approval", id: a.id, name: a.title }}
                  />
                </div>
              )}
              {open === a.id && (
                <Prompt
                  id={a.id}
                  heading={false}
                  onDone={(done) => {
                    setNotice(
                      `${done.title}: ${done.state}${done.responder ? " by " + done.responder : ""}`,
                    );
                    void load();
                  }}
                />
              )}
            </article>
          ))}
        </div>
      )}
      {admin && <SettingsPanel onAsked={() => void load()} />}
    </>
  );
}

type PublicApproval = {
  id: string;
  title: string;
  description: string;
  sourceName: string;
  form?: InputSchema;
  state: string;
  startedBy: string;
  expiresAt: string;
  signIn: boolean;
  responder?: string;
};

// ApprovalPage is the page an approval link opens, outside the app: it
// responds through the link, or, when the approval needs a signed-in
// member, through the signed-in session.
export function ApprovalPage() {
  const parts = location.pathname.split("/").slice(2);
  const token = new URLSearchParams(location.search).get("token") ?? "";
  const base =
    "/hooks/approvals/" +
    parts.map((p) => encodeURIComponent(decodeURIComponent(p))).join("/");
  const [info, setInfo] = useState<PublicApproval | null>(null),
    [signedIn, setSignedIn] = useState<Approval | null>(null),
    [values, setValues] = useState<Values>({}),
    [note, setNote] = useState(""),
    [done, setDone] = useState(""),
    [error, setError] = useState("");
  // The app this Core runs, as this browser last saw it.
  const { product } = useEdition();
  useEffect(() => {
    void (async () => {
      try {
        const res = await fetch(base + "?token=" + encodeURIComponent(token));
        const body = await res.json();
        if (!res.ok) throw new Error(body.error ?? "This link is not valid");
        setInfo(body);
        setValues(defaults(body.form));
        if (body.signIn) {
          try {
            setSignedIn(await api<Approval>("/approvals/" + body.id));
          } catch {
            setSignedIn(null);
          }
        }
      } catch (e) {
        setError(message(e));
      }
    })();
  }, []);
  async function answer(approve: boolean) {
    setError("");
    try {
      const res = await fetch(
        base +
          (approve ? "/resume" : "/cancel") +
          "?token=" +
          encodeURIComponent(token),
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(approve ? values : { message: note }),
        },
      );
      const body = await res.json();
      if (!res.ok) throw new Error(body.error);
      setDone(body.state);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <main className="approval-page">
      <div className="brand">
        <span>
          We<span className="brand-manage">Manage</span>
          <span className="brand-it">It</span>
        </span>
      </div>
      <ErrorBox error={error} />
      {!info ? (
        !error && <LoadingPlaceholder label="Loading…" />
      ) : (
        <section className="panel">
          <h1>{info.title}</h1>
          {done ? (
            <p>
              <Badge tone={approvalTone(done)}>{done}</Badge> Thank you; the run
              continues.
            </p>
          ) : info.signIn ? (
            signedIn ? (
              <Respond approval={signedIn} onDone={(a) => setDone(a.state)} />
            ) : (
              <p>
                Only signed-in workspace members may respond.{" "}
                <a href="/">Sign in to {product}</a>, then open this link again.
              </p>
            )
          ) : info.state !== "waiting" ? (
            <p>
              <Badge tone={approvalTone(info.state)}>{info.state}</Badge>
              {info.responder ? ` by ${info.responder}` : ""}
            </p>
          ) : (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void answer(true);
              }}
            >
              {info.description && (
                <div
                  className="approval-description"
                  tabIndex={0}
                  role="region"
                  aria-label="What this approves"
                >
                  <Markdown source={info.description} />
                </div>
              )}
              <p className="muted">
                {info.sourceName} · started by {info.startedBy} · expires{" "}
                {formatDateTime(info.expiresAt)}
              </p>
              {info.form && (
                <SchemaForm
                  schema={info.form}
                  value={values}
                  onChange={setValues}
                />
              )}
              <Field label="Message" hint="Shown with a rejection.">
                <input value={note} onChange={(e) => setNote(e.target.value)} />
              </Field>
              <div className="form-actions">
                <button
                  type="submit"
                  disabled={missing(info.form, values).length > 0}
                >
                  <Check size={16} /> Approve
                </button>
                <Button
                  busyLabel="Rejecting…"
                  type="button"
                  className="danger"
                  onClick={() => answer(false)}
                >
                  <X size={16} /> Reject
                </Button>
              </div>
            </form>
          )}
        </section>
      )}
    </main>
  );
}
