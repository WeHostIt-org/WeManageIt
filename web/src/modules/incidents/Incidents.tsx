import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useState, type FormEvent } from "react";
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
  duration,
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

function IncidentRows({ list }: { list: Incident[] }) {
  return (
    <TableWrap>
      <table className="inc-table">
        <caption className="sr-only">Incidents</caption>
        <thead>
          <tr>
            <th scope="col">Incident</th>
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
          <p>
            No incident rule is on, so alerts do not open incidents yet. The
            built-in rule opens a SEV2 incident for every critical alert. It
            pages nobody until you give it an escalation policy, and Alerters
            keep notifying as before.
          </p>
          <button type="button" className="primary" onClick={turnOn}>
            Turn On
          </button>
        </Panel>
      )}
      {report && (
        <MetricStrip
          label="Last 30 days"
          items={[
            { label: "Incidents", value: report.total.count },
            {
              label: "MTTA",
              value: duration(report.total.mtta),
              detail: "median " + duration(report.total.medianTta),
            },
            {
              label: "MTTR",
              value: duration(report.total.mttr),
              detail: "median " + duration(report.total.medianTtr),
            },
            {
              label: "Acknowledged within 5 min",
              value: Math.round(report.total.ackWithin5Minutes * 100) + "%",
            },
          ]}
        />
      )}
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
                        <small>
                          {" "}
                          until {new Date(s.onCall.until).toLocaleString()}
                        </small>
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

// IncidentList lists incidents with filters, and opens one by hand.
export function IncidentList({ role }: { role: Role }) {
  const [state, setState] = useState("open");
  const [severity, setSeverity] = useState("");
  const [q, setQ] = useState("");
  const [mine, setMine] = useState(false);
  const [page, setPage] = useState<IncidentPage | null>(null);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const operator = allows(role, "operator");
  const load = useCallback(() => {
    const params = new URLSearchParams({ state, limit: "100" });
    if (severity) params.set("severity", severity);
    if (q) params.set("q", q);
    if (mine) params.set("mine", "true");
    api<IncidentPage>("/incidents?" + params)
      .then((p) => {
        setPage(p);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [state, severity, q, mine]);
  useEffect(() => {
    load();
  }, [load]);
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
      {page && page.items.length === 0 ? (
        <Empty
          title="No Incidents"
          action={
            state !== "open" || severity || q || mine ? (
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
          Incidents open from alerts by your incident rules, from inbound
          integrations, or by hand.
        </Empty>
      ) : (
        <Panel title="Incidents" flush>
          {page ? (
            <IncidentRows list={page.items} />
          ) : (
            <LoadingPlaceholder label="Loading…" inset />
          )}
        </Panel>
      )}
      {creating && (
        <DeclareIncident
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

function DeclareIncident({
  onClose,
  onSaved,
}: {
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
        await api<Incident>("/incidents", "POST", { title, summary, severity }),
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
