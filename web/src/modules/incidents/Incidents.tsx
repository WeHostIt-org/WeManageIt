import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { AlertOctagon, Plus, RefreshCw } from "lucide-react";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
} from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import {
  metric,
  incidentHash,
  severityWord,
  stateTone,
  stateWord,
  type Incident,
  type IncidentPage,
  type Report,
  type Rule,
  type Schedule,
} from "./model";
import { poll } from "../../lib/poll";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import {
  NoneInWorkspace,
  WorkspaceNames,
  WorkspaceScope,
  useWorkspace,
} from "../../components/WorkspaceScope";
import { areaIds, type WorkspaceArea } from "../../lib/workspaces";

// SeverityTag names a severity in words, never by colour alone.
export function SeverityTag({ severity }: { severity: number }) {
  return (
    <span className={"kind-tag inc-sev inc-sev-" + severity}>
      {severityWord[severity] ?? "SEV" + severity}
    </span>
  );
}

export function StateText({ incident }: { incident: Incident }) {
  return (
    <Status tone={stateTone[incident.state]}>
      {stateWord[incident.state]}
      {incident.suppressed && incident.state !== "resolved"
        ? " · not paged (" + incident.suppressed + ")"
        : ""}
    </Status>
  );
}

export function IncidentRows({
  list,
  everywhere,
}: {
  list: Incident[];
  /** Incidents of every workspace show, so each names its own. */
  everywhere?: boolean;
}) {
  return (
    <TableWrap>
      <table className="inc-table">
        <caption className="sr-only">Incidents</caption>
        <thead>
          <tr>
            <th scope="col">Incident</th>
            {everywhere && <th scope="col">Workspace</th>}
            <th scope="col">Severity</th>
            <th scope="col">State</th>
            <th scope="col">Commander</th>
            <th scope="col">Opened</th>
            <th scope="col">Signals</th>
          </tr>
        </thead>
        <tbody>
          {list.map((i) => (
            <tr key={i.id}>
              <td>
                <a className="row-link" href={incidentHash(i.number)}>
                  INC-{i.number}: {i.title}
                </a>
              </td>
              {everywhere && <WorkspaceNames ids={i.workspaces} />}
              <td>
                <SeverityTag severity={i.severity} />
              </td>
              <td>
                <StateText incident={i} />
              </td>
              <td>{i.commander || "—"}</td>
              <td>
                <Ago at={i.triggeredAt} />
              </td>
              <td>{i.signalCount}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

/** IncidentMetrics are the overview's figures, with their period and what
 * each comes from. */
export function IncidentMetrics({ report }: { report: Report }) {
  const t = report.total;
  const from = (n: number, what: string, median: number) =>
    n
      ? `median ${metric(median, n)}, from ${n} ${what}`
      : `None ${what} in the period`;
  return (
    <>
      <MetricStrip
        label="Last 30 days"
        items={[
          {
            label: "Incidents",
            value: t.count,
            detail: "opened in the last 30 days",
          },
          {
            label: "Mean Time to Acknowledge",
            value: metric(t.mtta, t.acknowledged),
            detail: from(t.acknowledged, "acknowledged", t.medianTta),
          },
          {
            label: "Mean Time to Resolve",
            value: metric(t.mttr, t.resolved),
            detail: from(t.resolved, "resolved", t.medianTtr),
          },
          {
            label: "Acknowledged Within 5 Minutes",
            value: t.acknowledged
              ? Math.round(t.ackWithin5Minutes * 100) + "%"
              : "No Data",
            detail: "of those acknowledged",
          },
        ]}
      />
      <p className="help-text">
        {formatDate(report.from)} to {formatDate(report.to)}, over the incidents
        you can see. <a href="#Incident%20reports">Incident Reports</a>
      </p>
    </>
  );
}

// IncidentsOverview is the area's first page: what is open, who is on
// call, and how fast incidents were taken and fixed.
export function IncidentsOverview({ role }: { role: Role }) {
  const [open, setOpen] = useState<Incident[] | null>(null);
  const [schedules, setSchedules] = useState<Schedule[]>([]);
  const [report, setReport] = useState<Report | null>(null);
  const [rules, setRules] = useState<Rule[] | null>(null);
  const [error, setError] = useState("");
  const admin = allows(role, "admin");
  const load = useCallback(() => {
    api<IncidentPage>("/incidents?state=open&limit=100")
      .then((p) => {
        setOpen(p.items);
        setError("");
      })
      .catch((e) => setError(message(e)));
    api<Schedule[]>("/oncall/schedules")
      .then(setSchedules)
      .catch(() => {});
    api<Report>("/incidents/reports")
      .then(setReport)
      .catch(() => {});
    if (admin)
      api<Rule[]>("/incident-rules")
        .then(setRules)
        .catch(() => {});
  }, [admin]);
  useEffect(() => {
    load();
    return poll(load, 30000);
  }, [load]);
  const builtin = rules?.find((r) => r.builtin === "critical-alerts");
  const noRules = rules !== null && !rules.some((r) => r.enabled);
  async function turnOn() {
    if (!builtin) return;
    try {
      await api("/incident-rules/" + builtin.id, "PUT", {
        ...builtin,
        enabled: true,
      });
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  const sev1 = open?.filter((i) => i.severity === 1).length ?? 0;
  const verdict = !open
    ? "Loading…"
    : open.length === 0
      ? "No open incidents"
      : `${open.length} open${sev1 ? `, ${sev1} SEV1` : ""}`;
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader title="Incidents Overview" meta={verdict} />
      <ErrorBox error={error} />
      {admin && noRules && builtin && (
        <Panel title="Turn Incidents On">
          <p>No incident rule is on, so alerts do not open incidents yet.</p>
          <HelpTip doc="incidents">
            The built-in rule opens a SEV2 incident for every critical alert. It
            pages nobody until you give it an escalation policy.
          </HelpTip>
          <button type="button" className="primary" onClick={turnOn}>
            Turn On
          </button>
        </Panel>
      )}
      {report && <IncidentMetrics report={report} />}
      <Panel
        title="Open Incidents"
        meta={open ? String(open.length) : ""}
        flush
      >
        {!open ? (
          <LoadingPlaceholder label="Loading…" inset />
        ) : open.length === 0 ? (
          <p className="inc-pad">
            <Status tone="good">No open incidents</Status>
          </p>
        ) : (
          <IncidentRows list={open} />
        )}
      </Panel>
      <Panel title="On Call Now" flush>
        {schedules.length === 0 ? (
          <p className="inc-pad">No schedules yet. Add one under On-call.</p>
        ) : (
          <ul className="inc-oncall">
            {schedules.map((s) => (
              <li key={s.id}>
                <a href={"#On-call?schedule=" + s.id}>{s.name}</a>
                {s.team && <small> · {s.team}</small>}
                <span>
                  {s.onCall ? (
                    <>
                      {s.onCall.name}
                      {s.onCall.until && (
                        <small> until {formatDateTime(s.onCall.until)}</small>
                      )}
                    </>
                  ) : (
                    <Status tone="bad">Nobody on call</Status>
                  )}
                </span>
              </li>
            ))}
          </ul>
        )}
      </Panel>
    </div>
  );
}

// IncidentList lists incidents with filters, and opens one by hand. area is
// the workspace whose own tab this is; its incidents come first.
export function IncidentList({
  role,
  area,
}: {
  role: Role;
  area?: WorkspaceArea;
}) {
  const scope = useWorkspace(area, /^#Incidents(\?|$)/);
  const [state, setState] = useState("open");
  const [severity, setSeverity] = useState("");
  const [q, setQ] = useState("");
  const [mine, setMine] = useState(false);
  const [page, setPage] = useState<IncidentPage | null>(null);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const operator = allows(role, "operator");
  // Only the answer to what is asked now shows.
  const asked = useRef("");
  const load = useCallback(() => {
    const params = new URLSearchParams({ state, limit: "100" });
    if (severity) params.set("severity", severity);
    if (q) params.set("q", q);
    if (mine) params.set("mine", "true");
    if (scope.id) params.set("workspace", scope.id);
    const path = "/incidents?" + params;
    asked.current = path;
    api<IncidentPage>(path)
      .then((p) => {
        if (asked.current !== path) return;
        setPage(p);
        setError("");
      })
      .catch((e) => asked.current === path && setError(message(e)));
  }, [state, severity, q, mine, scope.id]);
  useEffect(() => {
    load();
  }, [load]);
  const narrowed = state !== "open" || !!severity || !!q || mine;
  const newButton = operator && (
    <button type="button" className="primary" onClick={() => setCreating(true)}>
      <Plus size={16} aria-hidden="true" /> Declare Incident
    </button>
  );
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader
        title="Incidents"
        meta={page ? `${page.items.length} shown` : "Loading…"}
        actions={
          <>
            <button type="button" onClick={load}>
              <RefreshCw size={16} aria-hidden="true" /> Refresh
            </button>
            {newButton}
          </>
        }
      />
      <ErrorBox error={error} />
      {scope.own && (
        <WorkspaceScope
          area={scope.own}
          all={scope.all}
          onChange={scope.show}
        />
      )}
      <div className="inc-filters" role="search">
        <label>
          State{" "}
          <select value={state} onChange={(e) => setState(e.target.value)}>
            <option value="open">Open</option>
            <option value="resolved">Resolved</option>
            <option value="all">All</option>
          </select>
        </label>
        <label>
          Severity{" "}
          <select
            value={severity}
            onChange={(e) => setSeverity(e.target.value)}
          >
            <option value="">Any</option>
            {[1, 2, 3, 4].map((s) => (
              <option key={s} value={s}>
                SEV{s}
              </option>
            ))}
          </select>
        </label>
        <label>
          Search{" "}
          <input
            type="search"
            value={q}
            placeholder="Title or INC-number"
            onChange={(e) => setQ(e.target.value)}
          />
        </label>
        <label className="inc-check">
          <input
            type="checkbox"
            checked={mine}
            onChange={(e) => setMine(e.target.checked)}
          />{" "}
          Mine
        </label>
      </div>
      {page && page.items.length === 0 && scope.id && !narrowed ? (
        <NoneInWorkspace of="Open Incidents" view={scope}>
          No open incident was declared here or names something of this
          workspace.
        </NoneInWorkspace>
      ) : page && page.items.length === 0 ? (
        <Empty
          title="No Incidents"
          action={
            narrowed ? (
              <button
                type="button"
                onClick={() => {
                  setState("open");
                  setSeverity("");
                  setQ("");
                  setMine(false);
                }}
              >
                Clear Filters
              </button>
            ) : operator ? (
              <button type="button" onClick={() => setCreating(true)}>
                Declare Incident
              </button>
            ) : undefined
          }
        >
          No incidents to show.
        </Empty>
      ) : (
        <Panel title="Incidents" flush>
          {page ? (
            <IncidentRows list={page.items} everywhere={scope.all} />
          ) : (
            <LoadingPlaceholder label="Loading…" inset />
          )}
        </Panel>
      )}
      {creating && (
        <DeclareIncident
          workspace={area && areaIds[area]}
          onClose={() => setCreating(false)}
          onSaved={(i) => {
            setCreating(false);
            location.hash = incidentHash(i.number);
          }}
        />
      )}
    </div>
  );
}

export function DeclareIncident({
  workspace,
  onClose,
  onSaved,
}: {
  /** The id of the workspace it is declared in, which keeps listing it. */
  workspace?: string;
  onClose: () => void;
  onSaved: (i: Incident) => void;
}) {
  const [title, setTitle] = useState("");
  const [summary, setSummary] = useState("");
  const [severity, setSeverity] = useState(3);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      onSaved(
        await api<Incident>("/incidents", "POST", {
          title,
          summary,
          severity,
          workspace,
        }),
      );
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title="Declare Incident" onClose={onClose}>
      <form onSubmit={save} className="inc-form">
        <ErrorBox error={error} />
        <Field label="Title">
          <input
            required
            maxLength={200}
            value={title}
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <Field label="Severity">
          <select
            value={severity}
            onChange={(e) => setSeverity(Number(e.target.value))}
          >
            {[1, 2, 3, 4].map((s) => (
              <option key={s} value={s}>
                {severityWord[s]}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Summary (Markdown)">
          <textarea
            rows={4}
            value={summary}
            onChange={(e) => setSummary(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            <AlertOctagon size={16} aria-hidden="true" /> Declare
          </button>
        </div>
      </form>
    </Modal>
  );
}
