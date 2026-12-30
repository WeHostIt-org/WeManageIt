// Security Cases (docs/CASES.md), Security analytics phase SA3: one
// investigation's evidence, notes, tasks and files on a timeline, with its
// targets, sharing, merging, Incident link and exports. Bans go through
// the CrowdSec and Fail2ban dialogs and their own checks. The list reads
// again every 30 seconds while visible and not paused.
import { SuggestInput } from "../../components/Combobox";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { ArrowLeft, Download, Pause, Play, Plus, Upload } from "lucide-react";
import {
  api,
  message,
  REQUEST_ID_HEADER,
  type Environment,
  type User,
} from "../../lib/api";
import { useLive } from "../../lib/live";
import { serves, useEdition } from "../../lib/edition";
import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { useLiveRead } from "../firewall/live";
import {
  severities,
  severityLabel,
  severityTone,
  sourceLabel,
  sources,
  type Detection,
  type Severity,
  type Source,
} from "../detections/model";
import { ActionDialog } from "../crowdsec/CrowdSec";
import { BanDialog } from "../fail2ban/Fail2ban";
import type { ServerFail2ban } from "../fail2ban/model";
import {
  addresses,
  caseHash,
  caseMetrics,
  caseRef,
  closureLabel,
  closures,
  fileSize,
  hoursText,
  incidentSeverity,
  indicatorTypes,
  isOpen,
  itemFacts,
  kindLabel,
  linkOK,
  maxUploadBytes,
  parseHash,
  statusLabel,
  statusTone,
  statuses,
  targetText,
  type Case,
  type CaseItem,
  type CasePerson,
  type CaseSettings,
  type CaseStatus,
  type Closure,
  type EvidenceRecord,
  type EvidenceResult,
} from "./model";
import { RespondPanel } from "./Respond";
import "./cases.css";
import { SettingScope } from "../../components/SettingsSection";
import { titleCase } from "../../lib/workspaces";

function SeverityText({ s }: { s: Severity }) {
  return <Status tone={severityTone(s)}>{severityLabel(s)}</Status>;
}

function StatusText({ s }: { s: CaseStatus }) {
  return <Status tone={statusTone(s)}>{statusLabel(s)}</Status>;
}

function Target({ c }: { c: Case }) {
  const t = targetText(c);
  if (t) return <Status tone="bad">{t}</Status>;
  if (!isOpen(c)) return <span className="muted">-</span>;
  const next = !c.respondedAt ? c.respondBy : c.resolveBy;
  return next ? (
    <Ago at={next} prefix={!c.respondedAt ? "Respond " : "Resolve "} />
  ) : (
    <span className="muted">None</span>
  );
}

function CasesTable({
  list,
  onOpen,
}: {
  list: Case[];
  onOpen: (c: Case) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="Security Cases">
        <thead>
          <tr>
            <th>Case</th>
            <th>Title</th>
            <th>Severity</th>
            <th>Status</th>
            <th>Assignee</th>
            <th>Servers</th>
            <th>Target</th>
            <th>Updated</th>
          </tr>
        </thead>
        <tbody>
          {list.map((c) => (
            <tr key={c.id}>
              <td>
                <button
                  type="button"
                  className="link-button row-link case-ref"
                  onClick={() => onOpen(c)}
                >
                  {caseRef(c.number)}
                </button>
              </td>
              <td>{c.title}</td>
              <td>
                <SeverityText s={c.severity} />
              </td>
              <td>
                <StatusText s={c.status} />
                {c.closure && (
                  <div className="muted">{closureLabel(c.closure)}</div>
                )}
              </td>
              <td>{c.assigneeName || <span className="muted">Nobody</span>}</td>
              <td>
                {c.servers.length ? (
                  c.servers.map((s) => s.name).join(", ")
                ) : (
                  <span className="muted">No Server</span>
                )}
              </td>
              <td>
                <Target c={c} />
              </td>
              <td>
                <Ago at={c.updatedAt} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function ListTab({
  user,
  canWork,
  version,
  onOpen,
  onNew,
}: {
  user: User;
  canWork: boolean;
  version: number;
  onOpen: (c: Case) => void;
  onNew: () => void;
}) {
  const [list, setList] = useState<Case[] | null>(null),
    [error, setError] = useState(""),
    [status, setStatus] = useState("open"),
    [severity, setSeverity] = useState(""),
    [assignee, setAssignee] = useState(""),
    [q, setQ] = useState(""),
    [paused, setPaused] = useState(false);
  const load = useCallback(async () => {
    const p = new URLSearchParams({ status, limit: "200" });
    if (severity) p.set("severity", severity);
    if (assignee) p.set("assignee", assignee);
    if (q.trim()) p.set("q", q.trim());
    try {
      setList(await api<Case[]>("/cases?" + p.toString()));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [status, severity, assignee, q]);
  useEffect(() => {
    void load();
  }, [load, version]);
  useLive(["api:/cases"], load);
  useLiveRead(load, 30, paused);
  const m = caseMetrics(list ?? [], user.id);
  const filtered = status !== "open" || severity || assignee || q.trim();
  return (
    <>
      <div className="toolbar" role="group" aria-label="Live updates">
        <span aria-live="polite">
          <Status tone={paused ? "neutral" : "good"}>
            {paused ? "Paused" : "Updates every 30 seconds"}
          </Status>
        </span>
        <button
          type="button"
          onClick={() => setPaused((p) => !p)}
          aria-pressed={paused}
        >
          {paused ? (
            <>
              <Play size={16} aria-hidden="true" /> Resume
            </>
          ) : (
            <>
              <Pause size={16} aria-hidden="true" /> Pause
            </>
          )}
        </button>
        {canWork && (
          <button type="button" className="primary" onClick={onNew}>
            <Plus size={16} aria-hidden="true" /> New Case
          </button>
        )}
        <HelpTip as="span" doc="cases">
          You see Cases of the Servers you can read, and those assigned or
          shared to you.
        </HelpTip>
      </div>
      {list && status === "open" && (
        <MetricStrip
          label="Open Cases"
          items={[
            { label: "Open", value: m.open },
            { label: "Overdue", value: m.overdue },
            { label: "Unassigned", value: m.unassigned },
            { label: "Assigned to You", value: m.mine },
          ]}
        />
      )}
      <div className="toolbar" role="group" aria-label="Filter Cases">
        <label className="inline-field">
          Status{" "}
          <select value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="open">Open</option>
            <option value="all">All</option>
            {statuses.map((s) => (
              <option key={s} value={s}>
                {statusLabel(s)}
              </option>
            ))}
          </select>
        </label>
        <label className="inline-field">
          Severity{" "}
          <select
            value={severity}
            onChange={(e) => setSeverity(e.target.value)}
          >
            <option value="">All</option>
            {severities.map((s) => (
              <option key={s} value={s}>
                {severityLabel(s)}
              </option>
            ))}
          </select>
        </label>
        <label className="inline-field">
          Assignee{" "}
          <select
            value={assignee}
            onChange={(e) => setAssignee(e.target.value)}
          >
            <option value="">Anyone</option>
            <option value="me">Me</option>
            <option value="none">Nobody</option>
          </select>
        </label>
        <label className="inline-field">
          Search{" "}
          <input
            type="search"
            value={q}
            placeholder="Title or CASE-12"
            onChange={(e) => setQ(e.target.value)}
          />
        </label>
      </div>
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading Cases…" />
      ) : list.length === 0 ? (
        <Empty
          title="No Cases"
          action={
            canWork && !filtered ? (
              <button type="button" onClick={onNew}>
                New Case
              </button>
            ) : undefined
          }
        >
          {filtered
            ? "No Case matches these filters."
            : "Open a Case from a detection hit, an alert or here to investigate it."}
        </Empty>
      ) : (
        <Panel title="Cases" flush>
          <CasesTable list={list} onOpen={onOpen} />
        </Panel>
      )}
    </>
  );
}

function NewCaseDialog({
  from,
  people,
  onClose,
  onOpened,
}: {
  from?: { kind: "detection" | "alert"; id: number };
  people: CasePerson[];
  onClose: () => void;
  onOpened: (c: Case) => void;
}) {
  const [title, setTitle] = useState(""),
    [summary, setSummary] = useState(""),
    [severity, setSeverity] = useState<Severity>("medium"),
    [assignee, setAssignee] = useState(""),
    [indicator, setIndicator] = useState({ type: "ip", value: "" }),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    if (from?.kind !== "detection") return;
    api<Detection>(`/detections/hits/${from.id}`)
      .then((d) => {
        setTitle((t) => t || d.ruleName + (d.server ? " on " + d.server : ""));
        setSeverity(d.severity);
      })
      .catch(() => undefined);
  }, [from]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const c = await api<Case>("/cases", "POST", {
        title: title.trim(),
        summary,
        severity,
        assigneeId: assignee,
        tags: [],
        detection: from?.kind === "detection" ? from.id : undefined,
        alert: from?.kind === "alert" ? from.id : undefined,
        indicators: indicator.value.trim()
          ? [{ type: indicator.type, value: indicator.value.trim() }]
          : [],
      });
      onOpened(c);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="New Case" onClose={onClose}>
      <form onSubmit={(e) => void submit(e)}>
        <ErrorBox error={error} stay />
        {from && (
          <p className="help-text">
            The {from.kind === "detection" ? "detection hit" : "alert"} is added
            as the first evidence.
          </p>
        )}
        <Field label="Title" required>
          <input
            value={title}
            maxLength={200}
            required
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <Field label="Summary">
          <textarea
            rows={3}
            maxLength={5000}
            value={summary}
            onChange={(e) => setSummary(e.target.value)}
          />
        </Field>
        <div className="form-grid">
          <Field label="Severity">
            <select
              value={severity}
              onChange={(e) => setSeverity(e.target.value as Severity)}
            >
              {severities.map((s) => (
                <option key={s} value={s}>
                  {severityLabel(s)}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Assignee">
            <select
              value={assignee}
              onChange={(e) => setAssignee(e.target.value)}
            >
              <option value="">Nobody</option>
              {people.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <div className="form-grid">
          <Field label="Indicator Type">
            <select
              value={indicator.type}
              onChange={(e) =>
                setIndicator({ ...indicator, type: e.target.value })
              }
            >
              {indicatorTypes
                .filter(([v]) => v !== "server")
                .map(([v, l]) => (
                  <option key={v} value={v}>
                    {l}
                  </option>
                ))}
            </select>
          </Field>
          <Field label="Indicator" hint="Optional, such as 203.0.113.5.">
            <input
              value={indicator.value}
              maxLength={300}
              onChange={(e) =>
                setIndicator({ ...indicator, value: e.target.value })
              }
            />
          </Field>
        </div>
        <div className="form-actions">
          <button
            type="submit"
            className="primary"
            disabled={busy || !title.trim()}
          >
            Open Case
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** AddToCaseDialog adds a hit or an alert to an open Case of the reader's
 * choice. */
function AddToCaseDialog({
  from,
  onClose,
  onAdded,
}: {
  from: { kind: "detection" | "alert"; id: number };
  onClose: () => void;
  onAdded: (c: Case) => void;
}) {
  const [list, setList] = useState<Case[] | null>(null),
    [chosen, setChosen] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    api<Case[]>("/cases?status=open&limit=200")
      .then((l) => {
        const mine = l.filter((c) => c.can.includes("edit"));
        setList(mine);
        setChosen(mine[0]?.id ?? "");
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function add() {
    setBusy(true);
    try {
      onAdded(
        await api<Case>(`/cases/${chosen}/items`, "POST", {
          kind: from.kind,
          ref: String(from.id),
        }),
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Add to Case" onClose={onClose}>
      <ErrorBox error={error} stay />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading Cases…" />
      ) : list.length === 0 ? (
        <p className="panel-text">No open Case you may change.</p>
      ) : (
        <Field label="Case">
          <select value={chosen} onChange={(e) => setChosen(e.target.value)}>
            {list.map((c) => (
              <option key={c.id} value={c.id}>
                {caseRef(c.number)}: {c.title}
              </option>
            ))}
          </select>
        </Field>
      )}
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={busy || !chosen}
          onClick={() => void add()}
        >
          Add to Case
        </button>
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
    </Modal>
  );
}

function EditDialog({
  c,
  people,
  onClose,
  onSaved,
}: {
  c: Case;
  people: CasePerson[];
  onClose: () => void;
  onSaved: (c: Case | null) => void;
}) {
  const [f, setF] = useState({
    title: c.title,
    summary: c.summary,
    severity: c.severity,
    status: c.status,
    assigneeId: c.assigneeId,
    tags: c.tags.join(", "),
    closure: c.closure || ("" as "" | Closure),
    lessons: c.lessons,
  });
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const closing = f.status === "closed";
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const out = await api<Case | undefined>(`/cases/${c.id}`, "PATCH", {
        version: c.version,
        title: f.title.trim(),
        summary: f.summary,
        severity: f.severity,
        status: f.status,
        assigneeId: f.assigneeId,
        tags: f.tags
          .split(",")
          .map((t) => t.trim())
          .filter(Boolean),
        closure: closing ? f.closure : undefined,
        lessons: f.lessons,
      });
      onSaved(out && "id" in out ? out : null);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const assignable = people.some((p) => p.id === c.assigneeId)
    ? people
    : c.assigneeId
      ? [{ id: c.assigneeId, name: c.assigneeName }, ...people]
      : people;
  return (
    <Modal title={"Change " + caseRef(c.number)} onClose={onClose} wide>
      <form onSubmit={(e) => void submit(e)}>
        <ErrorBox error={error} stay />
        <Field label="Title" required>
          <input
            value={f.title}
            maxLength={200}
            required
            onChange={(e) => setF({ ...f, title: e.target.value })}
          />
        </Field>
        <Field label="Summary">
          <textarea
            rows={3}
            maxLength={5000}
            value={f.summary}
            onChange={(e) => setF({ ...f, summary: e.target.value })}
          />
        </Field>
        <div className="form-grid">
          <Field label="Severity">
            <select
              value={f.severity}
              onChange={(e) =>
                setF({ ...f, severity: e.target.value as Severity })
              }
            >
              {severities.map((s) => (
                <option key={s} value={s}>
                  {severityLabel(s)}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Status">
            <select
              value={f.status}
              onChange={(e) =>
                setF({ ...f, status: e.target.value as CaseStatus })
              }
            >
              {statuses.map((s) => (
                <option key={s} value={s}>
                  {statusLabel(s)}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Assignee">
            <select
              value={f.assigneeId}
              onChange={(e) => setF({ ...f, assigneeId: e.target.value })}
            >
              <option value="">Nobody</option>
              {assignable.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <Field label="Tags" hint="Separated by commas, such as attack.t1110.">
          <input
            value={f.tags}
            onChange={(e) => setF({ ...f, tags: e.target.value })}
          />
        </Field>
        {closing && (
          <Field label="Closure" required>
            <select
              value={f.closure}
              required
              onChange={(e) =>
                setF({ ...f, closure: e.target.value as Closure })
              }
            >
              <option value="">Choose…</option>
              {closures.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Lessons Learned">
          <textarea
            rows={3}
            maxLength={10000}
            value={f.lessons}
            onChange={(e) => setF({ ...f, lessons: e.target.value })}
          />
        </Field>
        <div className="form-actions">
          <button
            type="submit"
            className="primary"
            disabled={busy || !f.title.trim() || (closing && !f.closure)}
          >
            Save Case
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

type AddKind =
  "note" | "task" | "indicator" | "link" | "records" | "detection" | "alert";

const addKinds: [AddKind, string][] = [
  ["note", "Note"],
  ["task", "Task"],
  ["indicator", "Indicator"],
  ["link", "Link"],
  ["records", "Search Records"],
  ["detection", "Detection Hit"],
  ["alert", "Alert"],
];

function RecordSearch({ c, onAdded }: { c: Case; onAdded: (c: Case) => void }) {
  const [source, setSource] = useState<Source>("events"),
    [server, setServer] = useState(""),
    [hours, setHours] = useState(24),
    [where, setWhere] = useState(""),
    [servers, setServers] = useState<Environment[]>([]),
    [result, setResult] = useState<EvidenceResult | null>(null),
    [busy, setBusy] = useState(false),
    [added, setAdded] = useState<string[]>([]),
    [error, setError] = useState("");
  useEffect(() => {
    api<Environment[]>("/environments")
      .then(setServers)
      .catch(() => setServers([]));
  }, []);
  async function search(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      setResult(
        await api<EvidenceResult>("/cases/evidence/search", "POST", {
          source,
          server,
          hours,
          where,
          limit: 50,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function add(r: EvidenceRecord) {
    try {
      const out = await api<Case>(`/cases/${c.id}/items`, "POST", {
        kind: "record",
        source,
        key: r.key,
        at: r.at,
      });
      setAdded((a) => [...a, r.key]);
      onAdded(out);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <form onSubmit={(e) => void search(e)}>
        <div className="form-grid">
          <Field label="Source">
            <select
              value={source}
              onChange={(e) => setSource(e.target.value as Source)}
            >
              {sources.map((s) => (
                <option key={s} value={s}>
                  {sourceLabel(s)}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Server">
            <select value={server} onChange={(e) => setServer(e.target.value)}>
              <option value="">All You Can Read</option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Hours Back">
            <input
              type="number"
              min={1}
              max={168}
              value={hours}
              onChange={(e) => setHours(Number(e.target.value) || 24)}
            />
          </Field>
        </div>
        <Field
          label="Condition"
          hint='Optional, in the detection rules&apos; language, such as srcIp = "203.0.113.5".'
        >
          <input
            value={where}
            maxLength={4000}
            onChange={(e) => setWhere(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="submit" disabled={busy}>
            Search
          </button>
        </div>
      </form>
      <ErrorBox error={error} stay />
      {result &&
        (result.records.length === 0 ? (
          <p className="panel-text">No record matches.</p>
        ) : (
          <div className="table-scroll">
            <table aria-label="Records found">
              <thead>
                <tr>
                  <th>At</th>
                  <th>Server</th>
                  <th>Record</th>
                  <th>
                    <span className="sr-only">Add</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {result.records.map((r) => (
                  <tr key={r.key}>
                    <td>
                      <Ago at={r.at} />
                    </td>
                    <td>{r.server || "-"}</td>
                    <td>
                      <code>{r.title}</code>
                    </td>
                    <td>
                      {added.includes(r.key) ? (
                        <Status tone="good">Added</Status>
                      ) : (
                        <button type="button" onClick={() => void add(r)}>
                          Add
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ))}
      {result?.more && (
        <p className="help-text">
          More records match: narrow the search to see older ones.
        </p>
      )}
    </>
  );
}

function AddDialog({
  c,
  onClose,
  onAdded,
}: {
  c: Case;
  onClose: () => void;
  onAdded: (c: Case) => void;
}) {
  const closed = !isOpen(c);
  const [kind, setKind] = useState<AddKind>("note"),
    [f, setF] = useState({
      title: "",
      body: "",
      url: "",
      type: "ip",
      value: "",
      ref: "",
    }),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    const body =
      kind === "note"
        ? { kind, body: f.body }
        : kind === "task"
          ? { kind, title: f.title.trim() }
          : kind === "link"
            ? { kind, title: f.title.trim(), url: f.url.trim() }
            : kind === "indicator"
              ? { kind, type: f.type, value: f.value.trim() }
              : { kind, ref: f.ref.trim() };
    try {
      onAdded(await api<Case>(`/cases/${c.id}/items`, "POST", body));
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const valid =
    kind === "note"
      ? f.body.trim() !== ""
      : kind === "task"
        ? f.title.trim() !== ""
        : kind === "link"
          ? f.title.trim() !== "" && linkOK(f.url)
          : kind === "indicator"
            ? f.value.trim() !== ""
            : /^\d+$/.test(f.ref.trim());
  return (
    <Modal title="Add Evidence" onClose={onClose} wide>
      {closed ? (
        <p className="help-text">A closed Case takes notes only.</p>
      ) : (
        <Field label="Add">
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as AddKind)}
          >
            {addKinds.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        </Field>
      )}
      {kind === "records" && !closed ? (
        <RecordSearch c={c} onAdded={onAdded} />
      ) : (
        <form onSubmit={(e) => void submit(e)}>
          <ErrorBox error={error} stay />
          {kind === "note" && (
            <Field label="Note" hint="Passwords and tokens in it are masked.">
              <textarea
                rows={5}
                maxLength={20000}
                value={f.body}
                onChange={(e) => setF({ ...f, body: e.target.value })}
              />
            </Field>
          )}
          {(kind === "task" || kind === "link") && (
            <Field label="Title" required>
              <input
                value={f.title}
                maxLength={200}
                onChange={(e) => setF({ ...f, title: e.target.value })}
              />
            </Field>
          )}
          {kind === "link" && (
            <Field
              label="Address"
              hint="An https address or an in-app page, such as #incident/4."
              error={
                f.url && !linkOK(f.url)
                  ? "Use https or an in-app page."
                  : undefined
              }
            >
              <input
                value={f.url}
                maxLength={2000}
                onChange={(e) => setF({ ...f, url: e.target.value })}
              />
            </Field>
          )}
          {kind === "indicator" && (
            <div className="form-grid">
              <Field label="Type">
                <select
                  value={f.type}
                  onChange={(e) => setF({ ...f, type: e.target.value })}
                >
                  {indicatorTypes.map(([v, l]) => (
                    <option key={v} value={v}>
                      {l}
                    </option>
                  ))}
                </select>
              </Field>
              <Field
                label="Value"
                hint={
                  f.type === "server"
                    ? "The Server's ID. It ties the Case to the Server."
                    : undefined
                }
              >
                <input
                  value={f.value}
                  maxLength={300}
                  onChange={(e) => setF({ ...f, value: e.target.value })}
                />
              </Field>
            </div>
          )}
          {(kind === "detection" || kind === "alert") && (
            <Field
              label={kind === "detection" ? "Hit Number" : "Alert Number"}
              hint="Its copy keeps the record as it is now."
            >
              <input
                inputMode="numeric"
                value={f.ref}
                onChange={(e) => setF({ ...f, ref: e.target.value })}
              />
            </Field>
          )}
          <div className="form-actions">
            <button type="submit" className="primary" disabled={busy || !valid}>
              Add to Case
            </button>
            <button type="button" onClick={onClose}>
              Cancel
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

function UploadDialog({
  c,
  onClose,
  onAdded,
}: {
  c: Case;
  onClose: () => void;
  onAdded: (c: Case) => void;
}) {
  const [file, setFile] = useState<File | null>(null),
    [note, setNote] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const tooBig = !!file && file.size > maxUploadBytes;
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!file) return;
    setBusy(true);
    setError("");
    const form = new FormData();
    form.append("file", file);
    if (note.trim()) form.append("note", note.trim());
    try {
      // Multipart, so not through api(), which sends JSON or raw bytes.
      const r = await fetch(`/api/cases/${c.id}/uploads`, {
        method: "POST",
        credentials: "same-origin",
        headers: { "X-WMI-Request": "1" },
        body: form,
      });
      const data = await r.json().catch(() => ({}));
      if (!r.ok) {
        const id = r.headers.get(REQUEST_ID_HEADER);
        throw new Error(
          (data.error || `Upload failed (HTTP ${r.status})`) +
            (id ? ` (request ${id})` : ""),
        );
      }
      onAdded(data as Case);
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Upload File" onClose={onClose}>
      <form onSubmit={(e) => void submit(e)}>
        <ErrorBox error={error} stay />
        <Field
          label="File"
          hint="Up to 10 MB: PDF, images, packet captures, archives or text such as logs."
          error={tooBig ? "The file is larger than 10 MB." : undefined}
        >
          <input
            type="file"
            accept=".pdf,.png,.jpg,.jpeg,.gif,.pcap,.pcapng,.cap,.zip,.gz,.tgz,.txt,.log,.csv,.json,.xml,.yaml,.yml,.md,.eml"
            onChange={(e) => setFile(e.target.files?.[0] ?? null)}
          />
        </Field>
        <Field label="Note">
          <input
            value={note}
            maxLength={2000}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <p className="help-text">
          Files are only ever downloaded, never opened in the browser.
        </p>
        <div className="form-actions">
          <button
            type="submit"
            className="primary"
            disabled={busy || !file || tooBig}
          >
            <Upload size={16} aria-hidden="true" /> Upload
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ShareDialog({
  c,
  people,
  onClose,
  onSaved,
}: {
  c: Case;
  people: CasePerson[];
  onClose: () => void;
  onSaved: (c: Case) => void;
}) {
  const [chosen, setChosen] = useState<string[]>(c.sharedWith.map((p) => p.id)),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function save() {
    setBusy(true);
    try {
      onSaved(
        await api<Case>(`/cases/${c.id}/sharing`, "PUT", { users: chosen }),
      );
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Share Case" onClose={onClose}>
      <ErrorBox error={error} stay />
      <p className="notice" role="note">
        People you share with see the whole Case, evidence included, even of
        Servers they may not read.
      </p>
      <fieldset className="case-check-list">
        <legend>People</legend>
        {people.map((p) => (
          <label key={p.id} className="check">
            <input
              type="checkbox"
              checked={chosen.includes(p.id)}
              onChange={(e) =>
                setChosen(
                  e.target.checked
                    ? [...chosen, p.id]
                    : chosen.filter((x) => x !== p.id),
                )
              }
            />{" "}
            {p.name}
          </label>
        ))}
      </fieldset>
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={busy || chosen.length > 50}
          onClick={() => void save()}
        >
          Save Sharing
        </button>
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
    </Modal>
  );
}

function MergeDialog({
  c,
  onClose,
  onMerged,
}: {
  c: Case;
  onClose: () => void;
  onMerged: (c: Case) => void;
}) {
  const [list, setList] = useState<Case[] | null>(null),
    [into, setInto] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    api<Case[]>("/cases?status=open&limit=200")
      .then((l) => {
        const others = l.filter((x) => x.id !== c.id && x.can.includes("edit"));
        setList(others);
        setInto(others[0] ? String(others[0].number) : "");
      })
      .catch((e) => setError(message(e)));
  }, [c.id]);
  async function merge() {
    setBusy(true);
    try {
      onMerged(await api<Case>(`/cases/${c.id}/merge`, "POST", { into }));
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Merge " + caseRef(c.number)} onClose={onClose}>
      <ErrorBox error={error} stay />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading Cases…" />
      ) : list.length === 0 ? (
        <p className="panel-text">No other open Case you may change.</p>
      ) : (
        <>
          <Field label="Merge Into">
            <select value={into} onChange={(e) => setInto(e.target.value)}>
              {list.map((x) => (
                <option key={x.id} value={String(x.number)}>
                  {caseRef(x.number)}: {x.title}
                </option>
              ))}
            </select>
          </Field>
          <p className="help-text">
            Evidence, notes, tasks and files move there, and this Case closes as
            a duplicate.
          </p>
        </>
      )}
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={busy || !into}
          onClick={() => void merge()}
        >
          Merge
        </button>
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
    </Modal>
  );
}

function IncidentDialog({
  c,
  onClose,
  onSaved,
}: {
  c: Case;
  onClose: () => void;
  onSaved: (c: Case) => void;
}) {
  const [ref, setRef] = useState(c.incident ? "INC-" + c.incident.number : ""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function link(incident: string) {
    setBusy(true);
    setError("");
    try {
      onSaved(await api<Case>(`/cases/${c.id}/incident`, "PUT", { incident }));
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  async function create() {
    setBusy(true);
    setError("");
    try {
      const inc = await api<{ id: string; number: number }>(
        "/incidents",
        "POST",
        {
          title: c.title,
          summary: `Opened from ${caseRef(c.number)}.`,
          severity: incidentSeverity(c.severity),
          resources: c.servers.map((s) => ({ kind: "server", id: s.id })),
        },
      );
      await link(String(inc.number));
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Link Incident" onClose={onClose}>
      <ErrorBox error={error} stay />
      <p className="help-text">
        An Incident pages on-call and updates status pages; the Case keeps the
        evidence.
      </p>
      <Field label="Incident" hint="Its number, such as INC-7. Empty unlinks.">
        <input value={ref} onChange={(e) => setRef(e.target.value)} />
      </Field>
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={busy || (!ref.trim() && !c.incident)}
          onClick={() => void link(ref.trim())}
        >
          {ref.trim() ? "Link Incident" : "Unlink Incident"}
        </button>
        {!c.incident && (
          <button type="button" disabled={busy} onClick={() => void create()}>
            Create Incident
          </button>
        )}
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
    </Modal>
  );
}

/** BanChooser picks the tool, Server and address, then hands over to the
 * CrowdSec or Fail2ban dialog, whose request the Case then records. */
function BanChooser({
  c,
  onClose,
  onRecorded,
}: {
  c: Case;
  onClose: () => void;
  onRecorded: (c: Case) => void;
}) {
  const edition = useEdition();
  const tools = (
    [
      ["crowdsec", "CrowdSec"],
      ["fail2ban", "Fail2ban"],
    ] as const
  ).filter(([t]) => serves(edition, t));
  const known = addresses(c);
  const [tool, setTool] = useState<"crowdsec" | "fail2ban">(
      tools[0]?.[0] ?? "crowdsec",
    ),
    [server, setServer] = useState(c.servers[0]?.id ?? ""),
    [address, setAddress] = useState(known[0] ?? ""),
    [open, setOpen] = useState(false),
    [error, setError] = useState(""),
    // jails are the Fail2ban jails the chosen Server runs; null while they
    // are read.
    [jails, setJails] = useState<string[] | null>(null),
    [jailError, setJailError] = useState("");
  useEffect(() => {
    if (tool !== "fail2ban" || !server) return;
    let live = true;
    setJails(null);
    setJailError("");
    api<ServerFail2ban>(`/environments/${server}/fail2ban`)
      .then((d) => {
        if (live) setJails(d.state === "ok" ? d.jails.map((j) => j.name) : []);
      })
      .catch((e: unknown) => {
        if (!live) return;
        setJails([]);
        setJailError(message(e));
      });
    return () => {
      live = false;
    };
  }, [tool, server]);
  const noJails = tool === "fail2ban" && jails !== null && jails.length === 0;
  async function record(id: string) {
    try {
      onRecorded(
        await api<Case>(`/cases/${c.id}/responses`, "POST", {
          tool,
          request: id,
        }),
      );
      onClose();
    } catch (e) {
      setOpen(false);
      setError(message(e));
    }
  }
  if (open && tool === "crowdsec")
    return (
      <ActionDialog
        op="ban"
        value={address}
        path={`/environments/${server}/crowdsec/ban`}
        onClose={() => setOpen(false)}
        onDone={(r) => void record(r.id)}
      />
    );
  if (open && tool === "fail2ban")
    return (
      <BanDialog
        environment={server}
        address={address}
        jails={jails ?? []}
        onClose={() => setOpen(false)}
        onDone={(r) => void record(r.id)}
      />
    );
  return (
    <Modal title="Ban Address" onClose={onClose}>
      <ErrorBox error={error} stay />
      <p className="help-text">
        The ban goes through {tools.map(([, l]) => l).join(" or ")} with its
        rights, protected addresses and approvals; the Case records the request.
      </p>
      {c.servers.length === 0 ? (
        <p className="panel-text">Tie a Server to the Case first.</p>
      ) : (
        <>
          <div className="form-grid">
            <Field label="Tool">
              <select
                value={tool}
                onChange={(e) =>
                  setTool(e.target.value as "crowdsec" | "fail2ban")
                }
              >
                {tools.map(([v, l]) => (
                  <option key={v} value={v}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Server">
              <select
                value={server}
                onChange={(e) => setServer(e.target.value)}
              >
                {c.servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <Field label="Address">
            <SuggestInput
              value={address}
              suggestions={known}
              onChange={(e) => setAddress(e.target.value)}
            />
          </Field>
          {noJails && (
            <p className="panel-note" role="status">
              {jailError
                ? `Could not read this Server's Fail2ban jails: ${jailError}`
                : "This Server runs no Fail2ban jails that WeManageIt has read, so there is nowhere to ban the address. Choose another Server or CrowdSec."}
            </p>
          )}
        </>
      )}
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={
            !server ||
            !address.trim() ||
            tools.length === 0 ||
            (tool === "fail2ban" && (jails === null || jails.length === 0))
          }
          onClick={() => setOpen(true)}
        >
          Continue
        </button>
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
    </Modal>
  );
}

function Samples({ samples }: { samples: Record<string, string>[] }) {
  const cols = Array.from(new Set(samples.flatMap((s) => Object.keys(s))))
    .filter((k) => k !== "at")
    .sort();
  return (
    <div className="table-scroll">
      <table aria-label="Sample records">
        <thead>
          <tr>
            <th>At</th>
            {cols.map((k) => (
              <th key={k}>{titleCase(k)}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {samples.map((s, i) => (
            <tr key={i}>
              <td>{s.at ? <Ago at={s.at} /> : "-"}</td>
              {cols.map((k) => (
                <td key={k}>
                  <code>{s[k] ?? ""}</code>
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function TimelineEntry({
  c,
  it,
  canEdit,
  onChanged,
}: {
  c: Case;
  it: CaseItem;
  canEdit: boolean;
  onChanged: (c: Case) => void;
}) {
  const [error, setError] = useState("");
  async function toggle(done: boolean) {
    try {
      onChanged(
        await api<Case>(`/cases/${c.id}/items/${it.id}/done`, "POST", { done }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  const facts = itemFacts(it.data);
  return (
    <li className={"case-entry case-" + it.kind}>
      <time dateTime={it.createdAt}>
        <Ago at={it.createdAt} />
      </time>
      <span className="kind-tag">{kindLabel(it.kind)}</span>
      <div className="case-entry-body">
        {it.kind === "task" ? (
          <label className="check">
            <input
              type="checkbox"
              checked={!!it.done}
              disabled={!canEdit}
              onChange={(e) => void toggle(e.target.checked)}
            />{" "}
            {it.title} {it.done && <span className="muted">(done)</span>}
          </label>
        ) : it.kind === "link" ? (
          <a
            href={it.data.url}
            {...(it.data.url?.startsWith("#")
              ? {}
              : { target: "_blank", rel: "noreferrer noopener" })}
          >
            {it.title}
          </a>
        ) : it.kind === "upload" ? (
          <a
            href={`/api/cases/${c.id}/uploads/${it.id}`}
            download={it.fileName}
          >
            <Download size={14} aria-hidden="true" /> {it.fileName}
          </a>
        ) : (
          <strong>{it.title}</strong>
        )}
        {it.kind === "upload" && (
          <span className="muted">
            {" "}
            {it.fileType}, {fileSize(it.fileSize ?? 0)}
          </span>
        )}
        {it.kind === "response" && it.state && (
          <>
            {" "}
            <Status
              tone={
                it.state === "done"
                  ? "good"
                  : it.state === "failed" || it.state === "rejected"
                    ? "bad"
                    : "neutral"
              }
            >
              {it.state.charAt(0).toUpperCase() + it.state.slice(1)}
            </Status>
          </>
        )}
        <small className="muted">
          {" "}
          · {it.createdBy}
          {it.server && ` · ${it.server}`}
          {it.observedAt && (
            <>
              {" "}
              · seen <Ago at={it.observedAt} />
            </>
          )}
        </small>
        {it.body && <p className="case-pre">{it.body}</p>}
        {facts.length > 0 && it.kind !== "link" && it.kind !== "upload" && (
          <dl className="facts">
            {facts.map(([k, v]) => (
              <div key={k}>
                <dt>{k}</dt>
                <dd>
                  <code>{v}</code>
                </dd>
              </div>
            ))}
          </dl>
        )}
        {it.samples && it.samples.length > 0 && (
          <details>
            <summary>Samples ({it.samples.length})</summary>
            <Samples samples={it.samples} />
          </details>
        )}
        {it.truncated && (
          <p className="help-text">
            Addresses show only their network: older than the full-address
            period.
          </p>
        )}
        <ErrorBox error={error} stay />
      </div>
    </li>
  );
}

type Dialog =
  "edit" | "add" | "upload" | "share" | "merge" | "incident" | "ban" | null;

function CaseView({
  user,
  number,
  people,
  onBack,
  onOpen,
}: {
  user: User;
  number: number;
  people: CasePerson[];
  onBack: () => void;
  onOpen: (n: number) => void;
}) {
  const edition = useEdition();
  const [c, setC] = useState<Case | null>(null),
    [error, setError] = useState(""),
    [dialog, setDialog] = useState<Dialog>(null),
    [notice, setNotice] = useState("");
  const load = useCallback(async () => {
    try {
      setC(await api<Case>(`/cases/${number}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [number]);
  useEffect(() => {
    void load();
  }, [load]);
  if (!c)
    return (
      <>
        <button type="button" onClick={onBack}>
          <ArrowLeft size={16} aria-hidden="true" /> All Cases
        </button>
        <ErrorBox error={error} />
        {!error && <LoadingPlaceholder label="Loading the Case…" />}
      </>
    );
  const canEdit = c.can.includes("edit");
  const open = isOpen(c);
  const incidents = serves(edition, "incidents");
  const banTools = serves(edition, "crowdsec") || serves(edition, "fail2ban");
  return (
    <>
      <div className="toolbar" role="group" aria-label="Case actions">
        <button type="button" onClick={onBack}>
          <ArrowLeft size={16} aria-hidden="true" /> All Cases
        </button>
        {canEdit && (
          <>
            <button
              type="button"
              className="primary"
              onClick={() => setDialog("edit")}
            >
              Change
            </button>
            <button type="button" onClick={() => setDialog("add")}>
              <Plus size={16} aria-hidden="true" />{" "}
              {open ? "Add Evidence" : "Add Note"}
            </button>
            {open && (
              <button type="button" onClick={() => setDialog("upload")}>
                <Upload size={16} aria-hidden="true" /> Upload File
              </button>
            )}
            <button type="button" onClick={() => setDialog("share")}>
              Share
            </button>
            {open && (
              <button type="button" onClick={() => setDialog("merge")}>
                Merge
              </button>
            )}
            {incidents && (
              <button type="button" onClick={() => setDialog("incident")}>
                {c.incident ? "Change Incident" : "Link Incident"}
              </button>
            )}
          </>
        )}
        <a
          className="button"
          href={`/api/cases/${c.id}/export?format=pdf`}
          download
        >
          <Download size={16} aria-hidden="true" /> Export PDF
        </a>
        <a
          className="button"
          href={`/api/cases/${c.id}/export?format=json`}
          download
        >
          Export JSON
        </a>
      </div>
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      <h2 className="case-title">
        {caseRef(c.number)}: {c.title}
      </h2>
      <div className="workspace-columns">
        <Panel title="Case">
          <dl className="facts">
            <div>
              <dt>Severity</dt>
              <dd>
                <SeverityText s={c.severity} />
              </dd>
            </div>
            <div>
              <dt>Status</dt>
              <dd>
                <StatusText s={c.status} />
                {c.closure && <> ({closureLabel(c.closure)})</>}
                {c.mergedInto && (
                  <>
                    {" "}
                    into{" "}
                    <button
                      type="button"
                      className="link-button"
                      onClick={() => onOpen(c.mergedInto!)}
                    >
                      {caseRef(c.mergedInto)}
                    </button>
                  </>
                )}
              </dd>
            </div>
            <div>
              <dt>Assignee</dt>
              <dd>{c.assigneeName || "Nobody"}</dd>
            </div>
            <div>
              <dt>Target</dt>
              <dd>
                <Target c={c} />
              </dd>
            </div>
            <div>
              <dt>Servers</dt>
              <dd>
                {c.servers.length
                  ? c.servers.map((s) => s.name).join(", ")
                  : "No Server (administrators, the assignee and people it is shared with)"}
              </dd>
            </div>
            {c.sharedWith.length > 0 && (
              <div>
                <dt>Shared With</dt>
                <dd>{c.sharedWith.map((p) => p.name).join(", ")}</dd>
              </div>
            )}
            {c.ruleName && (
              <div>
                <dt>Rule</dt>
                <dd>
                  <a href="#Detections?tab=rules">{c.ruleName}</a>
                </dd>
              </div>
            )}
            {(c.incident || c.incidentHidden) && (
              <div>
                <dt>Incident</dt>
                <dd>
                  {c.incident ? (
                    <a href={"#incident/" + c.incident.number}>
                      INC-{c.incident.number}: {c.incident.title}
                    </a>
                  ) : (
                    "Linked, not visible to you"
                  )}
                </dd>
              </div>
            )}
            {c.tags.length > 0 && (
              <div>
                <dt>Tags</dt>
                <dd>{c.tags.join(", ")}</dd>
              </div>
            )}
            <div>
              <dt>Opened</dt>
              <dd>
                <Ago at={c.createdAt} /> by {c.createdBy}
              </dd>
            </div>
          </dl>
        </Panel>
        <Panel title="Summary">
          {c.summary ? (
            <p className="case-pre">{c.summary}</p>
          ) : (
            <p className="panel-text">No summary yet.</p>
          )}
          {c.lessons && (
            <>
              <h3>Lessons Learned</h3>
              <p className="case-pre">{c.lessons}</p>
            </>
          )}
          <p className="muted">
            {c.evidence} evidence entries, {c.openTasks} of {c.tasks} tasks open
          </p>
        </Panel>
      </div>
      {c.can.includes("respond") && (
        <RespondPanel
          c={c}
          user={user}
          people={people}
          onBan={banTools ? () => setDialog("ban") : undefined}
          onRecorded={(out, text) => {
            setC(out);
            setNotice(text);
          }}
        />
      )}
      <Panel title="Timeline" meta="Oldest first">
        {c.items?.length ? (
          <ol className="case-timeline">
            {c.items.map((it) => (
              <TimelineEntry
                key={it.id}
                c={c}
                it={it}
                canEdit={canEdit}
                onChanged={setC}
              />
            ))}
          </ol>
        ) : (
          <p className="panel-text">Nothing on the timeline yet.</p>
        )}
      </Panel>
      {dialog === "edit" && (
        <EditDialog
          c={c}
          people={people}
          onClose={() => setDialog(null)}
          onSaved={(out) => {
            setDialog(null);
            if (out) setC(out);
            else onBack();
          }}
        />
      )}
      {dialog === "add" && (
        <AddDialog c={c} onClose={() => setDialog(null)} onAdded={setC} />
      )}
      {dialog === "upload" && (
        <UploadDialog c={c} onClose={() => setDialog(null)} onAdded={setC} />
      )}
      {dialog === "share" && (
        <ShareDialog
          c={c}
          people={people}
          onClose={() => setDialog(null)}
          onSaved={setC}
        />
      )}
      {dialog === "merge" && (
        <MergeDialog
          c={c}
          onClose={() => setDialog(null)}
          onMerged={(into) => {
            setDialog(null);
            setNotice(`Merged into ${caseRef(into.number)}.`);
            onOpen(into.number);
          }}
        />
      )}
      {dialog === "incident" && (
        <IncidentDialog c={c} onClose={() => setDialog(null)} onSaved={setC} />
      )}
      {dialog === "ban" && (
        <BanChooser
          c={c}
          onClose={() => setDialog(null)}
          onRecorded={(out) => {
            setC(out);
            setNotice("Ban requested; its state shows on the timeline.");
          }}
        />
      )}
    </>
  );
}

function SettingsTab() {
  const [s, setS] = useState<CaseSettings | null>(null),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<CaseSettings>("/cases/settings")
      .then(setS)
      .catch((e) => setError(message(e)));
  }, []);
  if (!s)
    return (
      <>
        <ErrorBox error={error} />
        {!error && <LoadingPlaceholder label="Loading settings…" />}
      </>
    );
  const num = (v: string) => Math.max(0, Math.round(Number(v) || 0));
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setSaved(false);
    try {
      setS(await api<CaseSettings>("/cases/settings", "PUT", s));
      setError("");
      setSaved(true);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form onSubmit={(e) => void save(e)}>
      <ErrorBox error={error} />
      {saved && (
        <p className="notice" role="status">
          Settings saved.
        </p>
      )}
      <SettingScope scope="instance" value={s} />
      <Panel title="Responses">
        <label className="check">
          <input
            type="checkbox"
            checked={s.responses}
            onChange={(e) => setS({ ...s, responses: e.target.checked })}
          />{" "}
          Offer Responses on Cases
        </label>
        <p className="help-text">
          Banning an address, isolating a Server, rotating a secret and closing
          an account keep their own rights, confirmations and approvals.
        </p>
      </Panel>
      <Panel title="Targets" flush>
        <div className="table-scroll">
          <table aria-label="Response and resolution targets">
            <thead>
              <tr>
                <th>Severity</th>
                <th>Respond Within (Hours)</th>
                <th>Resolve Within (Hours)</th>
              </tr>
            </thead>
            <tbody>
              {severities.map((sev) => {
                const t = s.sla[sev] ?? { respondHours: 0, resolveHours: 0 };
                const set = (k: "respondHours" | "resolveHours", v: string) =>
                  setS({
                    ...s,
                    sla: { ...s.sla, [sev]: { ...t, [k]: num(v) } },
                  });
                return (
                  <tr key={sev}>
                    <td>
                      <SeverityText s={sev} />
                    </td>
                    <td>
                      <input
                        type="number"
                        min={0}
                        max={8760}
                        aria-label={`${severityLabel(sev)}: respond within, hours`}
                        value={t.respondHours}
                        onChange={(e) => set("respondHours", e.target.value)}
                      />{" "}
                      <span className="muted">{hoursText(t.respondHours)}</span>
                    </td>
                    <td>
                      <input
                        type="number"
                        min={0}
                        max={8760}
                        aria-label={`${severityLabel(sev)}: resolve within, hours`}
                        value={t.resolveHours}
                        onChange={(e) => set("resolveHours", e.target.value)}
                      />{" "}
                      <span className="muted">{hoursText(t.resolveHours)}</span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </Panel>
      <Panel title="Retention">
        <Field
          label="Keep Closed Cases"
          hint="30 to 3,650 days, files included."
        >
          <input
            type="number"
            min={30}
            max={3650}
            value={s.keepClosedDays}
            onChange={(e) =>
              setS({ ...s, keepClosedDays: num(e.target.value) })
            }
          />
        </Field>
        <p className="help-text">
          Copied addresses are truncated like the firewall's events: see the
          firewall settings.
        </p>
      </Panel>
      <div className="form-actions">
        <button type="submit" className="primary" disabled={busy}>
          Save Settings
        </button>
      </div>
    </form>
  );
}

export default function CasesPage({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [route, setRoute] = useState(() => parseHash(location.hash));
  const [people, setPeople] = useState<CasePerson[]>([]),
    [version, setVersion] = useState(0),
    [creating, setCreating] = useState(false);
  useEffect(() => {
    const on = () => setRoute(parseHash(location.hash));
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  useEffect(() => {
    api<CasePerson[]>("/cases/people")
      .then(setPeople)
      .catch(() => setPeople([]));
  }, []);
  const canWork = admin || people.length > 0;
  const go = (hash: string) => {
    history.replaceState(null, "", hash);
    setRoute(parseHash(hash));
  };
  const from =
    route.from && route.id ? { kind: route.from, id: route.id } : undefined;
  const tab = route.tab === "settings" && admin ? "settings" : "cases";
  const tabs = [
    { id: "cases", label: "Cases" },
    ...(admin ? [{ id: "settings", label: "Settings" }] : []),
  ];
  return (
    <>
      <SectionTitle
        helpDoc="cases"
        eyebrow="SECURITY"
        title="Cases"
        description="Security investigations: the evidence, notes, tasks and files of each, its targets and how it ended."
      />
      <Tabs
        label="Cases"
        tabs={tabs}
        active={tab}
        onChange={(t) =>
          go(t === "settings" ? "#Cases?tab=settings" : "#Cases")
        }
      >
        {tab === "settings" ? (
          <SettingsTab />
        ) : route.number ? (
          <CaseView
            key={route.number}
            user={user}
            number={route.number}
            people={people}
            onBack={() => {
              go(caseHash());
              setVersion((v) => v + 1);
            }}
            onOpen={(n) => go(caseHash(n))}
          />
        ) : (
          <ListTab
            user={user}
            canWork={canWork}
            version={version}
            onOpen={(c) => go(caseHash(c.number))}
            onNew={() => setCreating(true)}
          />
        )}
      </Tabs>
      {(creating || (from && !route.add)) && (
        <NewCaseDialog
          from={creating ? undefined : from}
          people={people}
          onClose={() => {
            setCreating(false);
            if (from) go(caseHash());
          }}
          onOpened={(c) => {
            setCreating(false);
            go(caseHash(c.number));
          }}
        />
      )}
      {from && route.add && (
        <AddToCaseDialog
          from={from}
          onClose={() => go(caseHash())}
          onAdded={(c) => go(caseHash(c.number))}
        />
      )}
    </>
  );
}
