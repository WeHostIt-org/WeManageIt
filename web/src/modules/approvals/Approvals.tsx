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
              disabled={busy || gaps.length > 0}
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

// Approvals is the inbox: what runs wait for in the selected workspace.
export default function Approvals({ workspace }: { workspace?: string }) {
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
