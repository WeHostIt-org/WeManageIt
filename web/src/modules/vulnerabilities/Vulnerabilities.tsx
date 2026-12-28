import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { ScanSearch, ShieldAlert } from "lucide-react";
import { api, apiRead, message, type Environment } from "../../lib/api";
import { useLive } from "../../lib/live";
import { useList, useRead, type Read } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { cvss } from "./score";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";
import { ReportsTab } from "./Reports";
import { FindingFixes, fixStates } from "./Fixes";
import { AdvisoryData, Artifacts } from "./Inventory";
import {
  CoverageTab,
  ExceptionForm,
  Exceptions,
  GateTab,
  Plans,
  PolicyTab,
} from "./Governance";
import {
  PriorityBadge,
  Resources,
  bucketTone,
  buckets,
  date,
  day,
  kinds,
  severities,
  severityTone,
  workflows,
  type Finding,
  type FindingDetail,
  type Overview,
  type Person,
} from "./shared";
import { tabKeys } from "../../components/workspace";
import { AIHelperButton } from "../ai/assistant/AIHelp";

function FindingDialog({
  id,
  role,
  people,
  data,
  environments,
  onClose,
  onChanged,
  onJob,
}: {
  id: string;
  role: string;
  people: Person[];
  data: Overview;
  environments: Environment[];
  onClose: () => void;
  onChanged: () => void;
  onJob: (id: string) => void;
}) {
  const [f, setF] = useState<FindingDetail | null>(null),
    [note, setNote] = useState(""),
    [state, setState] = useState(""),
    [owner, setOwner] = useState(""),
    [due, setDue] = useState(""),
    [workNote, setWorkNote] = useState(""),
    [asking, setAsking] = useState(false),
    [drafted, setDrafted] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const admin = role === "admin";
  const operator = role === "admin" || role === "operator";
  async function load() {
    try {
      const detail = await api<FindingDetail>(
        `/vulnerabilities/findings/${id}`,
      );
      setF(detail);
      setState(detail.workflow);
      setOwner(detail.owner.id);
      setDue(detail.dueAt ? detail.dueAt.slice(0, 10) : "");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [id]);
  // Scans, fix checks and other people change the finding while it is
  // open; the workflow fields are kept while edited.
  const live = useLive([`api:/vulnerabilities/findings`], load, {
    dirty: () =>
      !!f &&
      (state !== f.workflow ||
        owner !== f.owner.id ||
        due !== (f.dueAt ? f.dueAt.slice(0, 10) : "") ||
        workNote !== "" ||
        note !== ""),
  });
  async function save(body: unknown) {
    setBusy(true);
    try {
      await api(`/vulnerabilities/findings/${id}/workflow`, "PUT", body);
      setWorkNote("");
      await load();
      onChanged();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function dispute(disputed: boolean) {
    setBusy(true);
    try {
      await api(`/vulnerabilities/findings/${id}/dispute`, "PUT", {
        disputed,
        note,
      });
      setNote("");
      await load();
      onChanged();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function submit(e: FormEvent) {
    e.preventDefault();
    if (!f) return;
    const body: Record<string, unknown> = {
      state,
      ownerId: owner,
      note: workNote,
    };
    const current = f.dueAt ? f.dueAt.slice(0, 10) : "";
    if (due && due !== current)
      body.dueAt = new Date(due + "T23:59:00").toISOString();
    void save(body);
  }
  return (
    <Modal title={f ? f.advisory : "Finding"} onClose={onClose} wide>
      <ErrorBox error={error} />
      <LiveNotice stale={live.stale} onReload={live.reload} />
      {f && (
        <div className="finding-detail">
          <p>
            <PriorityBadge f={f} />{" "}
            <Badge tone={severityTone[f.severity]}>{f.severity}</Badge>{" "}
            {f.score > 0 && <span className="muted">{cvss(f.score)}</span>}{" "}
            {f.resolvedAt && <Badge tone="good">Resolved</Badge>}{" "}
            {f.disputed && <Badge>Disputed</Badge>}{" "}
            {f.overdue && <Badge tone="bad">Overdue</Badge>}
            {f.ingress === "unauthenticated" && (
              <Badge tone="bad">Public, no authentication</Badge>
            )}
            {f.ingress === "authenticated" && <Badge tone="warn">Public</Badge>}
          </p>
          {f.title && <p>{f.title}</p>}
          {f.aliases.length > 0 && (
            <p className="muted">
              Also known as <span className="mono">{f.aliases.join(", ")}</span>
            </p>
          )}
          {f.uncertain && (
            <div className="notice" role="note">
              <strong>Uncertain:</strong> {f.uncertain}.
            </div>
          )}
          {f.disputed && (
            <div className="notice" role="note">
              <strong>Disputed:</strong> {f.disputeNote}
            </div>
          )}
          {f.exception && (
            <div className="notice" role="note">
              <strong>
                {f.exception.kind === "accept" ? "Risk accepted" : "Suppressed"}
              </strong>{" "}
              by {f.exception.approvedBy} until {day(f.exception.expiresAt)}:{" "}
              {f.exception.justification}
            </div>
          )}
          <h4>
            Priority {f.bucket}{" "}
            <span className="muted">({f.priority} of 100)</span>
          </h4>
          <table className="rationale" aria-label="Priority rationale">
            <tbody>
              {f.rationale.map((r, i) => (
                <tr key={i}>
                  <th>{r.factor}</th>
                  <td>
                    {r.detail}
                    <small className="muted">
                      {r.source}
                      {r.asOf && ` · ${day(r.asOf)}`}
                    </small>
                  </td>
                  <td className="mono">
                    {r.points > 0 ? "+" : ""}
                    {r.points}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <dl className="finding-facts">
            <dt>Package</dt>
            <dd>
              <span className="mono">
                {f.package} {f.installed}
              </span>
              {f.purl && <small className="mono muted">{f.purl}</small>}
            </dd>
            <dt>Fixed in</dt>
            <dd>
              {f.fixed ? (
                <span className="mono">{f.fixed}</span>
              ) : (
                <span className="muted">
                  No fixed version ({f.status.replaceAll("_", " ")})
                </span>
              )}
            </dd>
          </dl>
          <FindingFixes
            id={f.id}
            advisory={f.advisory}
            operator={operator}
            onJob={onJob}
          />
          <dl className="finding-facts">
            <dt>Advisory source</dt>
            <dd>
              {f.sourceUrl ? (
                <a href={f.sourceUrl} target="_blank" rel="noreferrer">
                  {f.source}
                </a>
              ) : (
                f.source || "—"
              )}
              {f.url && (
                <>
                  {" · "}
                  <a href={f.url} target="_blank" rel="noreferrer">
                    Advisory
                  </a>
                </>
              )}
            </dd>
            <dt>In</dt>
            <dd>
              {kinds[f.artifact.kind as keyof typeof kinds]} {f.artifact.name}
              {f.artifact.platform &&
                f.artifact.platform !== "host" &&
                ` (${f.artifact.platform})`}
              {f.artifact.os && ` · ${f.artifact.os}`}
              <Resources items={f.resources} />
            </dd>
            <dt>Seen</dt>
            <dd>
              First {date(f.firstSeen)} · last {date(f.lastSeen)}
            </dd>
            <dt>Workflow</dt>
            <dd>
              {workflows[f.workflow]}
              {f.owner.username && ` · ${f.owner.username}`} · due{" "}
              {day(f.dueAt)}
              {f.workflowNote && (
                <small className="muted">{f.workflowNote}</small>
              )}
            </dd>
          </dl>
          {operator && (
            <form
              className="workflow-form"
              onSubmit={submit}
              aria-label="Workflow"
            >
              <div className="form-grid">
                <Field label="State">
                  <select
                    value={state}
                    onChange={(e) => setState(e.target.value)}
                  >
                    {Object.entries(workflows)
                      .filter(
                        ([s]) =>
                          (s !== "accepted" && s !== "mitigated") ||
                          f.workflow === s,
                      )
                      .map(([s, label]) => (
                        <option
                          key={s}
                          value={s}
                          disabled={s === "verified" && !f.resolvedAt}
                        >
                          {label}
                          {s === "verified" && !f.resolvedAt
                            ? " (after a scan no longer reports it)"
                            : ""}
                        </option>
                      ))}
                  </select>
                </Field>
                <Field label="Owner">
                  <select
                    value={owner}
                    onChange={(e) => setOwner(e.target.value)}
                  >
                    <option value="">Nobody</option>
                    {people.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.username}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field label="Due">
                  <input
                    type="date"
                    value={due}
                    onChange={(e) => setDue(e.target.value)}
                  />
                </Field>
              </div>
              <Field label="Note" hint="Recorded in the history.">
                <input
                  value={workNote}
                  onChange={(e) => setWorkNote(e.target.value)}
                />
              </Field>
              <div className="form-actions">
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void save({ resetDue: true })}
                >
                  Due Date From Policy
                </button>
                {!f.exception && (
                  <button type="button" onClick={() => setAsking(true)}>
                    Ask for an Exception
                  </button>
                )}
                {data.policy.ai.enabled && (
                  <button
                    type="button"
                    onClick={() =>
                      void api("/vulnerabilities/drafts", "POST", {
                        kind: "triage",
                        subject: f.id,
                      })
                        .then(() =>
                          setDrafted(
                            "Triage draft requested; it appears under Reports for review.",
                          ),
                        )
                        .catch((e) => setError(message(e)))
                    }
                  >
                    Draft a Triage
                  </button>
                )}
                <button className="primary" disabled={busy}>
                  Save Workflow
                </button>
              </div>
            </form>
          )}
          {drafted && (
            <div className="success" role="status">
              {drafted}
            </div>
          )}
          {asking && (
            <ExceptionForm
              preset={{
                kind: "accept",
                advisory: f.advisory,
                package: f.package,
                scope: "artifact",
                scopeId: f.artifact.id,
              }}
              environments={environments}
              artifacts={data.artifacts}
              onCancel={() => setAsking(false)}
              onDone={() => {
                setAsking(false);
                onChanged();
                setError("");
                void load();
              }}
            />
          )}
          <h4>Evidence</h4>
          <ul className="plain-list" aria-label="Evidence">
            {Object.entries(f.evidence).map(([scanner, e]) => (
              <li key={scanner}>
                <strong>
                  {scanner} {e.version}
                </strong>{" "}
                <small className="muted">
                  {e.adapter} · advisory database of {date(e.db?.updatedAt)} ·
                  reported {e.status.replaceAll("_", " ")}
                  {e.fixed && `, fixed in ${e.fixed}`} · {e.source} ·{" "}
                  {date(e.seenAt)}
                </small>
              </li>
            ))}
          </ul>
          <h4>History</h4>
          <ol className="plain-list" aria-label="History">
            {f.events.map((e, i) => (
              <li key={i}>
                <Badge>{e.kind}</Badge> <small>{date(e.at)}</small>{" "}
                <small className="muted">
                  {e.detail}
                  {e.actor && ` · ${e.actor}`}
                </small>
              </li>
            ))}
          </ol>
          {admin && (
            <div className="form-actions dispute">
              {f.disputed ? (
                <button disabled={busy} onClick={() => void dispute(false)}>
                  Withdraw Dispute
                </button>
              ) : (
                <>
                  <input
                    aria-label="Dispute note"
                    placeholder="Why this does not apply"
                    value={note}
                    onChange={(e) => setNote(e.target.value)}
                  />
                  <button
                    disabled={busy || !note.trim()}
                    onClick={() => void dispute(true)}
                  >
                    Dispute
                  </button>
                </>
              )}
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}

type FindingPage = { items: Finding[]; total: number };
const findingColumns = [
  "Priority",
  "Advisory",
  "Package",
  "Affected",
  "Workflow",
];

/** FindingResults is the results pane: placeholder rows until the first
 * answer, then the findings, which stay while a new filter is read. */
export function FindingResults({
  read,
  empty,
  children,
}: {
  read: Read<FindingPage>;
  empty: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div aria-busy={read.loading}>
      <ListState
        read={read}
        loading={
          <LoadingPlaceholder
            label="Loading findings…"
            headers={findingColumns}
            rows={6}
          />
        }
        empty={empty}
      >
        {children}
      </ListState>
    </div>
  );
}

export type FindingFocus = {
  environment?: string;
  query?: string;
  // images keeps findings in exactly these image references.
  images?: string[];
  label: string;
};

function Findings({
  role,
  data,
  environments,
  version,
  onChanged,
  focus,
  onClearFocus,
  onJob,
}: {
  role: string;
  data: Overview;
  environments: Environment[];
  version: number;
  onChanged: () => void;
  onJob: (id: string) => void;
  // focus opens the same findings filtered to one resource.
  focus?: FindingFocus;
  onClearFocus?: () => void;
}) {
  const [state, setState] = useState("open"),
    [priority, setPriority] = useState(""),
    [severity, setSeverity] = useState(""),
    [environment, setEnvironment] = useState(focus?.environment ?? ""),
    [owner, setOwner] = useState(""),
    [workflow, setWorkflow] = useState(""),
    [fixable, setFixable] = useState(false),
    [fix, setFix] = useState(""),
    [kev, setKev] = useState(false),
    [ingress, setIngress] = useState(""),
    [query, setQuery] = useState(focus?.query ?? ""),
    [open, setOpen] = useState("");
  const pathOf = (offset: number) => {
    const params = new URLSearchParams({ state, offset: String(offset) });
    if (priority) params.set("priority", priority);
    if (severity) params.set("severity", severity);
    if (environment) params.set("environment", environment);
    if (owner) params.set("owner", owner);
    if (workflow) params.set("workflow", workflow);
    if (fixable) params.set("fixable", "true");
    if (fix) params.set("fix", fix);
    if (kev) params.set("kev", "true");
    if (ingress) params.set("ingress", ingress);
    if (query.trim()) params.set("q", query.trim());
    for (const image of focus?.images ?? []) params.append("image", image);
    return "/vulnerabilities/findings?" + params;
  };
  // The findings of these filters; an answer for the ones before is dropped.
  const read = useRead<FindingPage>(
    pathOf(0),
    async (signal) => (await apiRead<FindingPage>(pathOf(0), signal)).data,
    { version, delay: 200 },
  );
  const items = read.data?.items ?? [],
    total = read.data?.total ?? 0;
  const showMore = () =>
    read.more(async (signal, had) => {
      const so = had?.items ?? [];
      const next = await apiRead<FindingPage>(pathOf(so.length), signal);
      return { ...next.data, items: [...so, ...next.data.items] };
    });
  return (
    <>
      <div className="toolbar findings-toolbar">
        <select
          aria-label="Findings to show"
          value={state}
          onChange={(e) => setState(e.target.value)}
        >
          <option value="open">Open</option>
          <option value="overdue">Overdue</option>
          <option value="uncertain">Uncertain</option>
          <option value="accepted">Risk accepted</option>
          <option value="suppressed">Suppressed</option>
          <option value="disputed">Disputed</option>
          <option value="resolved">Resolved</option>
          <option value="all">All</option>
        </select>
        <select
          aria-label="Priority"
          value={priority}
          onChange={(e) => setPriority(e.target.value)}
        >
          <option value="">Any priority</option>
          {buckets.map((b) => (
            <option key={b} value={b}>
              {b}
            </option>
          ))}
        </select>
        <select
          aria-label="Severity"
          value={severity}
          onChange={(e) => setSeverity(e.target.value)}
        >
          <option value="">Any severity</option>
          {severities.map((s) => (
            <option key={s} value={s}>
              {s[0] + s.slice(1).toLowerCase()}
            </option>
          ))}
        </select>
        <select
          aria-label="Server"
          value={environment}
          onChange={(e) => setEnvironment(e.target.value)}
        >
          <option value="">Every Server</option>
          {environments
            .filter((e) => e.kind === "docker")
            .map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
        </select>
        <select
          aria-label="Owner"
          value={owner}
          onChange={(e) => setOwner(e.target.value)}
        >
          <option value="">Any owner</option>
          <option value="me">Mine</option>
          <option value="none">Unassigned</option>
          {data.people.map((p) => (
            <option key={p.id} value={p.id}>
              {p.username}
            </option>
          ))}
        </select>
        <select
          aria-label="Workflow"
          value={workflow}
          onChange={(e) => setWorkflow(e.target.value)}
        >
          <option value="">Any workflow</option>
          {Object.entries(workflows).map(([s, label]) => (
            <option key={s} value={s}>
              {label}
            </option>
          ))}
        </select>
        <select
          aria-label="Ingress"
          value={ingress}
          onChange={(e) => setIngress(e.target.value)}
        >
          <option value="">Any ingress</option>
          <option value="public">Public through ingress</option>
          <option value="unauthenticated">Public without authentication</option>
          <option value="private">Private access only</option>
        </select>
        <input
          aria-label="Search findings"
          placeholder="CVE, package, image or digest"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <select
          aria-label="Fix state"
          value={fix}
          onChange={(e) => setFix(e.target.value)}
        >
          <option value="">Any fix state</option>
          {Object.entries(fixStates).map(([s, [label]]) => (
            <option key={s} value={s}>
              {label}
            </option>
          ))}
        </select>
        <label className="check">
          <input
            type="checkbox"
            checked={fixable}
            onChange={(e) => setFixable(e.target.checked)}
          />
          Fix available
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={kev}
            onChange={(e) => setKev(e.target.checked)}
          />
          Known exploited
        </label>
      </div>
      <FindingResults
        read={read}
        empty={
          <Empty
            title="No Findings"
            action={
              priority ||
              severity ||
              environment ||
              owner ||
              workflow ||
              fixable ||
              fix ||
              kev ||
              ingress ||
              query.trim() ? (
                <button
                  type="button"
                  onClick={() => {
                    setPriority("");
                    setSeverity("");
                    setEnvironment("");
                    setOwner("");
                    setWorkflow("");
                    setFixable(false);
                    setFix("");
                    setKev(false);
                    setIngress("");
                    setQuery("");
                  }}
                >
                  Clear Filters
                </button>
              ) : undefined
            }
          >
            {state === "open"
              ? "Nothing open matches."
              : "Nothing matches these filters."}
          </Empty>
        }
      >
        <TableWrap>
          <table aria-label="Findings">
            <thead>
              <tr>
                {findingColumns.map((c) => (
                  <th key={c}>{c}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {items.map((f) => (
                <tr key={f.id}>
                  <td>
                    <PriorityBadge f={f} />
                    <small
                      title={f.rationale
                        .map((r) => `${r.factor}: ${r.detail}`)
                        .join("\n")}
                    >
                      {f.priority} ·{" "}
                      <span className={"sev " + severityTone[f.severity]}>
                        {f.severity.toLowerCase()}
                      </span>
                      {f.epss != null &&
                        ` · EPSS ${(f.epss * 100).toFixed(0)}%`}
                    </small>
                  </td>
                  <td>
                    <button
                      className="link-button mono"
                      aria-label={`Details of ${f.advisory} in ${f.package} on ${f.artifact.name}`}
                      onClick={() => setOpen(f.id)}
                    >
                      {f.advisory}
                    </button>
                    {f.aliases.length > 0 && (
                      <small className="mono">{f.aliases.join(", ")}</small>
                    )}
                    {f.title && <small>{f.title}</small>}
                  </td>
                  <td>
                    <span className="mono">{f.package}</span>
                    <small className="mono">
                      {f.installed} →{" "}
                      {f.fixed || (
                        <span className="muted">
                          no fix ({f.status.replaceAll("_", " ")})
                        </span>
                      )}
                    </small>
                    {f.fixState &&
                      f.fixState !== "unchecked" &&
                      !f.resolvedAt && (
                        <small
                          className={"fix-line " + fixStates[f.fixState]?.[1]}
                        >
                          {fixStates[f.fixState]?.[0]}
                        </small>
                      )}
                  </td>
                  <td>
                    <strong>{f.artifact.name}</strong>
                    <Resources items={f.resources} />
                  </td>
                  <td>
                    {f.resolvedAt ? (
                      <Badge tone="good">Resolved</Badge>
                    ) : f.exception ? (
                      <Badge>
                        {f.exception.kind === "accept"
                          ? "Risk accepted"
                          : "Suppressed"}
                      </Badge>
                    ) : f.disputed ? (
                      <Badge>Disputed</Badge>
                    ) : (
                      <Badge tone={f.workflow === "new" ? "warn" : "neutral"}>
                        {workflows[f.workflow]}
                      </Badge>
                    )}
                    {f.overdue && <Badge tone="bad">Overdue</Badge>}
                    {f.ingress === "unauthenticated" && (
                      <Badge tone="bad">Public, no authentication</Badge>
                    )}
                    {f.ingress === "authenticated" && (
                      <Badge tone="warn">Public</Badge>
                    )}
                    {f.uncertain && (
                      <span title={f.uncertain}>
                        <Badge tone="warn">Uncertain</Badge>
                      </span>
                    )}
                    <small>
                      {f.owner.username || "Unassigned"} · due {day(f.dueAt)}
                    </small>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        <div className="toolbar">
          <span className="muted">
            Showing {items.length.toLocaleString()} of {total.toLocaleString()}
          </span>
          {items.length < total && (
            <button onClick={() => void showMore()}>Show More</button>
          )}
        </div>
      </FindingResults>
      {open && (
        <FindingDialog
          id={open}
          role={role}
          people={data.people}
          data={data}
          environments={environments}
          onClose={() => setOpen("")}
          onChanged={() => {
            void read.reload();
            onChanged();
          }}
          onJob={onJob}
        />
      )}
    </>
  );
}

type Tab =
  | "reports"
  | "findings"
  | "exceptions"
  | "plans"
  | "coverage"
  | "sboms"
  | "gate"
  | "policy"
  | "database";

// Vulnerabilities shows known vulnerabilities in the images servers run and
// in their packages, prioritized, with the workflow, exceptions, gates and
// plans to deal with them.
export default function Vulnerabilities({
  role,
  username,
  environments,
  focus,
  onClearFocus,
}: {
  role: string;
  username: string;
  environments: Environment[];
  focus?: FindingFocus;
  onClearFocus?: () => void;
}) {
  const admin = role === "admin";
  // The counts follow scans, fix checks, plans and runs as they happen,
  // through the page cache. The findings list keeps its place; it reloads
  // when an execution closes.
  const read = useList<Overview>("/vulnerabilities", { maxAge: 300_000 });
  const data = read.data;
  const [tab, setTab] = useState<Tab>("findings"),
    [job, setJob] = useState(""),
    [scanning, setScanning] = useState(false),
    [target, setTarget] = useState(""),
    [host, setHost] = useState(false),
    [version, setVersion] = useState(0),
    [error, setError] = useState("");
  const servers = environments.filter((e) => e.kind === "docker");
  async function load() {
    setError("");
    setVersion((v) => v + 1);
    await read.reload();
  }
  async function scan(e: FormEvent) {
    e.preventDefault();
    try {
      const j = await api<Job>("/vulnerabilities/scan", "POST", {
        environmentId: target || servers[0]?.id,
        host,
      });
      setScanning(false);
      setJob(j.id);
    } catch (err) {
      setError(message(err));
    }
  }
  const d = data?.database;
  const unsupported =
    data?.artifacts.filter((a) => a.coverage === "unsupported").length ?? 0;
  const unscanned = data?.coverage.filter((c) => !c.scannedAt).length ?? 0;
  return (
    <>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
      <SectionTitle
        helpDoc="vulnerabilities"
        eyebrow="KNOW YOUR EXPOSURE"
        title="Vulnerabilities"
        description="Known vulnerabilities in your Servers' images and packages, prioritized by exploitation, exposure and criticality."
        action={
          <>
            <AIHelperButton
              helper="vuln_prioritise"
              node="security-access/vulnerabilities"
            />
            {admin && (
              <button
                className="primary"
                data-tour="vulnerabilities-scan"
                disabled={!servers.length}
                onClick={() => setScanning(true)}
              >
                <ScanSearch size={17} />
                Scan a Server
              </button>
            )}
          </>
        }
      />
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading={
          <LoadingPlaceholder
            label="Loading vulnerabilities…"
            kind="overview"
          />
        }
        empty={null}
      />
      {d && !d.installed && (
        <div className="error" role="alert">
          No scanner: {d.error}
        </div>
      )}
      {d?.installed && !d.db && (
        <div className="error" role="alert">
          No advisory data yet: scans cannot match SBOMs until the database is
          downloaded or uploaded. Results are not "no findings".
        </div>
      )}
      {d?.db && d.stale && (
        <div className="notice" role="note">
          The advisory database is from {date(d.db.updatedAt)}, older than{" "}
          {data?.settings.maxAgeHours} hours: recent advisories are missing.
        </div>
      )}
      {data && !data.intel.kevVersion && (
        <div className="notice" role="note">
          No exploitation data yet: priorities use severity, exposure and
          criticality only until KEV and EPSS are loaded.
        </div>
      )}
      {unsupported > 0 && (
        <div className="notice" role="note">
          {unsupported} SBOM{unsupported === 1 ? " was" : "s were"} not checked:
          the scanner does not support what they contain. See SBOMs.
        </div>
      )}
      {unscanned > 0 && (
        <div className="notice" role="note">
          {unscanned} Server{unscanned === 1 ? " has" : "s have"} never been
          scanned. See Coverage.
        </div>
      )}
      {data && (
        <>
          <section
            className="update-summary"
            aria-label="Open findings"
            data-tour="vulnerabilities-summary"
          >
            {buckets.map((b) => (
              <div key={b}>
                <span>
                  <Badge tone={bucketTone[b]}>{b}</Badge>
                </span>
                <strong>{data.buckets[b] ?? 0}</strong>
                <small>open</small>
              </div>
            ))}
            <div>
              <span>Exploited</span>
              <strong>{data.exploited}</strong>
              <small>known exploited, open</small>
            </div>
            <div>
              <span>Overdue</span>
              <strong>{data.overdue}</strong>
              <small>
                {data.uncertain} uncertain · {data.accepted} accepted
              </small>
            </div>
          </section>
          <div
            className="host-tabs"
            role="tablist"
            aria-label="Vulnerability sections"
            data-tour="vulnerabilities-tabs"
          >
            {(
              [
                ["findings", "Findings"],
                [
                  "exceptions",
                  `Exceptions${data.pendingExceptions ? ` (${data.pendingExceptions} pending)` : ""}`,
                ],
                ["plans", "Remediation"],
                ["coverage", "Coverage"],
                ["reports", "Reports"],
                ["sboms", `SBOMs (${data.artifacts.length})`],
                ["gate", "Gate"],
                ["policy", "Policy"],
                ["database", "Advisory Data"],
              ] as [Tab, string][]
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                role="tab"
                aria-selected={tab === id}
                tabIndex={tab === id ? 0 : -1}
                onKeyDown={tabKeys}
                className={tab === id ? "active" : ""}
                onClick={() => setTab(id)}
              >
                {label}
              </button>
            ))}
          </div>
          {tab === "findings" && (
            <>
              {focus && (
                <p className="notice" role="status">
                  Showing findings for {focus.label} only: the same findings as
                  everywhere else, filtered.{" "}
                  <button
                    type="button"
                    className="text-button"
                    onClick={onClearFocus}
                  >
                    Show All Findings
                  </button>
                </p>
              )}
              <Findings
                key={focus ? focus.label : "all"}
                role={role}
                data={data}
                environments={environments}
                version={version}
                onChanged={() => void load()}
                focus={focus}
                onClearFocus={onClearFocus}
                onJob={setJob}
              />
            </>
          )}
          {tab === "exceptions" && (
            <Exceptions
              data={data}
              role={role}
              username={username}
              environments={environments}
              onChanged={() => void load()}
            />
          )}
          {tab === "plans" && (
            <Plans
              data={data}
              role={role}
              environments={environments}
              onJob={setJob}
            />
          )}
          {tab === "coverage" && <CoverageTab data={data} />}
          {tab === "reports" && (
            <ReportsTab data={data} role={role} onJob={setJob} />
          )}
          {tab === "sboms" && (
            <Artifacts
              data={data}
              admin={admin}
              onJob={setJob}
              onChanged={() => void load()}
            />
          )}
          {tab === "gate" && <GateTab data={data} />}
          {tab === "policy" && (
            <PolicyTab
              data={data}
              admin={admin}
              environments={environments}
              onJob={setJob}
              onChanged={() => void load()}
            />
          )}
          {tab === "database" && (
            <AdvisoryData
              data={data}
              admin={admin}
              onJob={setJob}
              onChanged={() => void load()}
            />
          )}
        </>
      )}
      {scanning && (
        <Modal title="Scan a Server" onClose={() => setScanning(false)}>
          <form onSubmit={scan}>
            <Field
              helpDoc="vulnerabilities"
              label="Server"
              hint="Images are exported once per image ID to make their SBOM; later scans reuse it."
            >
              <select
                value={target || servers[0]?.id}
                onChange={(e) => setTarget(e.target.value)}
              >
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={host}
                onChange={(e) => setHost(e.target.checked)}
              />
              Require the Server's own packages (needs its agent with
              -host-root; agent Servers include them when they can)
            </label>
            <div className="form-actions">
              <button type="button" onClick={() => setScanning(false)}>
                Cancel
              </button>
              <button className="primary">
                <ShieldAlert size={16} />
                Scan
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  );
}
