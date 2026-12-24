// One SLO: its error budget over the window, burn rates and projection, what
// was left out and why, and when the budget was spent.
import { useState, type FormEvent } from "react";
import { api, message } from "../../../lib/api";
import { formatDate, formatDateTime, formatTime } from "../../../lib/datetime";
import { currentEdition, serves } from "../../../lib/edition";
import { useList } from "../../../lib/liststate";
import { fromLocalInput } from "../../dashboard/time";
import { assetHash } from "../../inventory/types";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import { ListState, ReadStatus } from "../../../components/ListState";
import { confirmAction } from "../../../components/ConfirmDialog";
import ActionGroup from "../../../components/ActionGroup";
import type { RowAction } from "../../../components/RowMenu";
import {
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  type Metric,
} from "../../../components/workspace";
import { useLoad } from "./common";
import {
  burnWindows,
  duration,
  leftWords,
  share,
  sloHref,
  sourceWords,
  stateOf,
  states,
  windowWords,
  type Breach,
  type Exclusion,
  type SLO,
  type Standing,
} from "./slo";
import "./slo.css";

export function SLODetail({
  slo,
  actions,
  onChanged,
}: {
  slo: SLO;
  actions: RowAction[];
  onChanged: () => void;
}) {
  const st = slo.standing;
  const [tone, word] = states[stateOf(slo)];
  return (
    <>
      <ResourceHeader
        crumbs={[
          { label: "Observe" },
          { label: "SLOs", onClick: () => (location.hash = sloHref()) },
          { label: slo.name },
        ]}
        title={slo.name}
        kind="SLO"
        meta={
          <>
            <Status tone={slo.hidden ? "unknown" : tone}>
              {slo.hidden ? "Not Visible to You" : word}
            </Status>{" "}
            {slo.description}
          </>
        }
        actions={
          actions.length > 0 && (
            <ActionGroup target={slo.name} main={actions} variant="header" />
          )
        }
      />
      {slo.collectError && (
        <p role="status">
          <Status tone="warn">{slo.collectError}</Status>
        </p>
      )}
      {slo.hidden ? (
        <HiddenResult slo={slo} />
      ) : st ? (
        <Budget slo={slo} st={st} />
      ) : (
        <p className="muted" role="status">
          Its events are being counted. The first result shows within a few
          minutes.
        </p>
      )}
      <Panel title="About This SLO">
        <Facts
          items={[
            ["Good Events", sourceWords(slo)],
            ["Target", share(slo.target)],
            [
              "Window",
              windowWords(slo) + (slo.timeZone ? `, ${slo.timeZone}` : ""),
            ],
            [
              "Service",
              slo.serviceId ? (
                <a href={assetHash(slo.serviceId)}>
                  {slo.serviceName || "Open"}
                </a>
              ) : undefined,
            ],
            ["Owner", slo.owner || undefined],
            ["Tier", slo.tier ? String(slo.tier) : undefined],
            [
              "Runbook",
              slo.runbookUrl ? (
                <a href={slo.runbookUrl} rel="noreferrer">
                  {slo.runbookUrl}
                </a>
              ) : undefined,
            ],
            [
              "Alerts",
              [
                slo.alerting.fastBurn && "Fast burn",
                slo.alerting.slowBurn && "Slow burn",
              ]
                .filter(Boolean)
                .join(" and ") || "Off",
            ],
            ["On Status Pages", slo.public ? "Allowed" : "Not allowed"],
          ]}
        />
      </Panel>
      <Exclusions
        slo={slo}
        canWrite={actions.length > 0}
        onChanged={onChanged}
      />
      <Breaches slo={slo.id} />
    </>
  );
}

const burnWords = (v: number | null | undefined) =>
  v === null || v === undefined ? "Unknown" : `${v.toFixed(2)}×`;

export function Budget({ slo, st }: { slo: SLO; st: Standing }) {
  const items: Metric[] = [
    {
      label: "Error Budget Left",
      value: share(st.budgetRemaining, 1),
      detail: leftWords(st),
      level:
        st.state === "exhausted"
          ? "critical"
          : st.state === "low"
            ? "warning"
            : undefined,
      note: states[st.state][1],
    },
    {
      label: "Achieved",
      value: share(st.achieved),
      detail: `Target ${share(slo.target)}`,
    },
    {
      label: "Burn Rate, 1 h",
      value: burnWords(st.burnRates["1h"]),
      detail: "1× spends the budget exactly over the window",
    },
    {
      label: "Budget Spent By",
      value: st.exhaustsAt
        ? formatDate(st.exhaustsAt)
        : st.state === "exhausted"
          ? "Already spent"
          : st.state === "unknown"
            ? "Unknown"
            : "Not at this rate",
      detail: st.exhaustsAt
        ? `At ${formatTime(st.exhaustsAt)}, at the rate of the last day`
        : "At the rate of the last day",
    },
  ];
  return (
    <>
      <MetricStrip label="Error budget" items={items} />
      <Panel
        title="Budget Over the Window"
        meta={`Counted ${formatDateTime(st.at)}`}
      >
        <BudgetChart st={st} />
        <p className="ox-detail">
          {Math.floor(st.good).toLocaleString()} good of{" "}
          {Math.floor(st.total).toLocaleString()} {st.unit} since{" "}
          {formatDateTime(st.from)}
          {st.end ? `, until ${formatDateTime(st.end)}` : ""}.
          {st.excluded > 0 &&
            ` ${Math.floor(st.excluded).toLocaleString()} left out.`}{" "}
          The whole budget is {duration(st.budgetMinutes)}.
        </p>
        <Facts
          items={burnWindows.map((w) => [
            `Burn Rate, ${w}`,
            burnWords(st.burnRates[w]),
          ])}
        />
      </Panel>
    </>
  );
}

/** BudgetChart draws the budget left over the window, from all of it at the
 * top to none of it (or the worst overspend) at the bottom. */
export function BudgetChart({ st }: { st: Standing }) {
  const pts = st.history;
  if (pts.length < 2)
    return <p className="muted">Too little is measured to draw a line yet.</p>;
  const w = 600,
    h = 140;
  const t0 = Date.parse(pts[0].at),
    t1 = Date.parse(pts[pts.length - 1].at);
  const low = Math.min(0, ...pts.map((p) => p.remaining));
  const y = (v: number) => ((1 - v) / (1 - low)) * h;
  const x = (at: string) => ((Date.parse(at) - t0) / (t1 - t0 || 1)) * w;
  const line = pts
    .map(
      (p, i) =>
        `${i ? "L" : "M"}${x(p.at).toFixed(1)},${y(p.remaining).toFixed(1)}`,
    )
    .join("");
  const last = pts[pts.length - 1];
  return (
    <figure className={"slo-chart " + st.state}>
      <span className="slo-axis" aria-hidden="true">
        <span>100%</span>
        <span>{share(low, 0)}</span>
      </span>
      <svg
        viewBox={`0 0 ${w} ${h}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={`The error budget left went from ${share(pts[0].remaining, 1)} on ${formatDateTime(pts[0].at)} to ${share(last.remaining, 1)} on ${formatDateTime(last.at)}.`}
      >
        <line className="slo-zero" x1={0} x2={w} y1={y(0)} y2={y(0)} />
        <path className="slo-line" d={line} />
      </svg>
      <figcaption aria-hidden="true">
        <span>{formatDateTime(pts[0].at)}</span>
        <span>{formatDateTime(last.at)}</span>
      </figcaption>
    </figure>
  );
}

/** HiddenResult reads the result for someone who may read only part of the
 * metrics: Core measures again with what they may read. */
function HiddenResult({ slo }: { slo: SLO }) {
  const read = useLoad(
    () =>
      api<{ achieved: number | null; budgetRemaining: number | null }>(
        `/observe/slos/${slo.id}/report`,
      ),
    [slo.id, slo.version],
  );
  return (
    <>
      <p role="note">
        This SLO measures more than you may read. These numbers cover only what
        you may read, so they can differ from its result.
      </p>
      <ErrorBox error={read.error} />
      <MetricStrip
        label="Error budget from what you may read"
        items={[
          { label: "Achieved", value: share(read.data?.achieved) },
          {
            label: "Error Budget Left",
            value: share(read.data?.budgetRemaining, 1),
          },
        ]}
      />
    </>
  );
}

function Exclusions({
  slo,
  canWrite,
  onChanged,
}: {
  slo: SLO;
  canWrite: boolean;
  onChanged: () => void;
}) {
  const path = `/observe/slos/${slo.id}/exclusions`;
  const read = useList<Exclusion[]>(path);
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState("");
  const windows = slo.exclusions.maintenance.length;
  const done = () => {
    setAdding(false);
    void read.retry();
    onChanged();
  };
  async function remove(x: Exclusion) {
    if (
      !(await confirmAction({
        title: "Count This Time Again?",
        body: `${x.title}: its failures are held against the SLO again.`,
        confirmLabel: "Count Again",
      }))
    )
      return;
    try {
      await api(`${path}/${x.id}`, "DELETE");
      done();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Left Out"
      meta={
        windows
          ? `Also ${windows} maintenance ${windows === 1 ? "window" : "windows"}`
          : undefined
      }
      action={
        canWrite && (
          <button type="button" onClick={() => setAdding(true)}>
            Exclude Time
          </button>
        )
      }
      flush
    >
      <ErrorBox error={error} />
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading exclusions…"
        empty={
          <p className="ox-pad muted">
            Everything counts. Times that were not the service's fault can be
            left out, with a reason.
          </p>
        }
      >
        <ExclusionTable
          list={read.data ?? []}
          onRemove={canWrite ? (x) => void remove(x) : undefined}
        />
      </ListState>
      {adding && (
        <ExcludeDialog
          path={path}
          onClose={() => setAdding(false)}
          onSaved={done}
        />
      )}
    </Panel>
  );
}

export function ExclusionTable({
  list,
  onRemove,
}: {
  list: Exclusion[];
  onRemove?: (x: Exclusion) => void;
}) {
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Excluded times"
    >
      <table className="ox-table">
        <thead>
          <tr>
            <th scope="col">What</th>
            <th scope="col">From</th>
            <th scope="col">Until</th>
            <th scope="col">Reason</th>
            <th scope="col">By</th>
            {onRemove && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {list.map((x) => (
            <tr key={x.id}>
              <th scope="row">{x.title}</th>
              <td>{formatDateTime(x.startsAt)}</td>
              <td>{x.endsAt ? formatDateTime(x.endsAt) : "Until Resolved"}</td>
              <td>{x.reason}</td>
              <td>{x.createdBy || "—"}</td>
              {onRemove && (
                <td>
                  <button
                    type="button"
                    onClick={() => onRemove(x)}
                    aria-label={`Count ${x.title} again`}
                  >
                    Count Again
                  </button>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

type IncidentItem = { id: string; number?: number; title: string };

export function ExcludeDialog({
  path,
  onClose,
  onSaved,
}: {
  path: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const withIncidents = serves(currentEdition(), "incidents");
  const incidents = useList<{ items: IncidentItem[] }>(
    withIncidents ? "/incidents?state=all&limit=100" : null,
  );
  const [kind, setKind] = useState<"time" | "incident">("time");
  const [incident, setIncident] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(path, "POST", {
        reason,
        ...(kind === "incident"
          ? { incidentId: incident }
          : {
              startsAt: new Date(fromLocalInput(from)).toISOString(),
              endsAt: new Date(fromLocalInput(to)).toISOString(),
            }),
      });
      onSaved();
    } catch (x) {
      setError(message(x));
      setBusy(false);
    }
  }
  return (
    <Modal title="Exclude Time" onClose={onClose}>
      <form onSubmit={(e) => void save(e)}>
        <ErrorBox error={error} />
        {withIncidents && (
          <fieldset className="segmented">
            <legend>What to Leave Out</legend>
            {(
              [
                ["time", "A Time"],
                ["incident", "An Incident"],
              ] as const
            ).map(([id, label]) => (
              <label key={id}>
                <input
                  type="radio"
                  name="exclude"
                  checked={kind === id}
                  onChange={() => setKind(id)}
                />
                {label}
              </label>
            ))}
          </fieldset>
        )}
        {kind === "incident" ? (
          <Field
            label="Incident"
            hint="An open incident is left out until it is resolved."
            required
            error={incidents.error ? message(incidents.error) : undefined}
          >
            <select
              value={incident}
              required
              onChange={(e) => setIncident(e.target.value)}
            >
              <option value="">Choose an Incident</option>
              {(incidents.data?.items ?? []).map((i) => (
                <option key={i.id} value={i.id}>
                  {i.number ? `#${i.number} ` : ""}
                  {i.title}
                </option>
              ))}
            </select>
          </Field>
        ) : (
          <div className="form-grid">
            <Field label="From" required>
              <input
                type="datetime-local"
                required
                value={from}
                onChange={(e) => setFrom(e.target.value)}
              />
            </Field>
            <Field label="Until" required>
              <input
                type="datetime-local"
                required
                min={from}
                value={to}
                onChange={(e) => setTo(e.target.value)}
              />
            </Field>
          </div>
        )}
        <Field
          label="Reason"
          hint="Shown in reports and the audit trail."
          keepHint
          required
        >
          <input
            value={reason}
            required
            maxLength={500}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Exclude Time"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** Breaches lists when budgets were spent, of one SLO or all. It stays away
 * from the overview while there are none. */
export function Breaches({ slo }: { slo?: string }) {
  const read = useList<Breach[]>(
    "/observe/slo-breaches" + (slo ? "?sloId=" + encodeURIComponent(slo) : ""),
    { maxAge: 60_000 },
  );
  if (!slo && read.phase === "empty") return null;
  return (
    <Panel title="Breaches" flush>
      <ReadStatus read={read} />
      <ListState
        read={read}
        status={false}
        loading="Loading breaches…"
        empty={
          <p className="ox-pad muted">
            Its error budget has not been spent since counting began.
          </p>
        }
      >
        <BreachTable breaches={read.data ?? []} named={!slo} />
      </ListState>
    </Panel>
  );
}

export function BreachTable({
  breaches,
  named,
}: {
  breaches: Breach[];
  named: boolean;
}) {
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Breaches"
    >
      <table className="ox-table">
        <thead>
          <tr>
            {named && <th scope="col">SLO</th>}
            <th scope="col">Spent From</th>
            <th scope="col">Until</th>
            <th scope="col" className="num">
              Lowest Budget
            </th>
          </tr>
        </thead>
        <tbody>
          {breaches.map((b) => (
            <tr key={b.sloId + b.startedAt}>
              {named && (
                <th scope="row">
                  <a href={sloHref(b.sloId)}>{b.slo}</a>
                  {b.serviceName && (
                    <span className="ox-detail">{b.serviceName}</span>
                  )}
                </th>
              )}
              <td>{formatDateTime(b.startedAt)}</td>
              <td>
                {b.endedAt ? (
                  formatDateTime(b.endedAt)
                ) : (
                  <Status tone="bad">Still Going On</Status>
                )}
              </td>
              <td className="num">{share(b.worst, 1)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
