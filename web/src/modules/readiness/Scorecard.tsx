// One service's scorecard (#readiness/<id>): its score and level, what is
// missing with how to fix it, every check, its scores over time and its
// exemptions.
import { useState, type FormEvent, type ReactNode } from "react";
import { ShieldOff } from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { fromLocalInput } from "../dashboard/time";
import { assetHash } from "../inventory/types";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { ListState, ReadStatus } from "../../components/ListState";
import { confirmAction } from "../../components/ConfirmDialog";
import RowMenu from "../../components/RowMenu";
import ScoreBasis, { plural } from "../../components/ScoreBasis";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
} from "../../components/workspace";
import {
  changeWords,
  groups,
  missing,
  nextWords,
  states,
  teamWords,
  tierLabel,
  viewHref,
  type Exemption,
  type Point,
  type Result,
  type ServiceView,
} from "./model";

const crumbs = (name: string) => [
  { label: "Infrastructure" },
  { label: "Readiness", onClick: () => (location.hash = viewHref("overview")) },
  { label: name },
];

/** endExemption asks, then ends it; false when the person said no. */
export async function endExemption(e: Exemption, service: string) {
  if (
    !(await confirmAction({
      title: "End This Exemption?",
      body: `${e.checkName || e.check} counts against ${service} again at once.`,
      confirmLabel: "End Exemption",
    }))
  )
    return false;
  await api(`/readiness/exemptions/${e.id}`, "DELETE");
  return true;
}

export function Scorecard({ id }: { id: string }) {
  const read = useList<ServiceView>(
    `/readiness/services/${encodeURIComponent(id)}`,
  );
  const [exempting, setExempting] = useState<Result | null>(null);
  const [error, setError] = useState("");
  const s = read.data;
  const end = (e: Exemption) =>
    endExemption(e, s?.name ?? "the service")
      .then((done) => {
        setError("");
        if (done) void read.retry();
      })
      .catch((x) => setError(message(x)));
  if (!s)
    return (
      <>
        <ResourceHeader crumbs={crumbs("Service")} title="Scorecard" />
        <ReadStatus read={read} />
        <ListState
          read={read}
          status={false}
          loading="Loading the scorecard…"
          empty={null}
        >
          {null}
        </ListState>
      </>
    );
  return (
    <>
      <ResourceHeader
        crumbs={crumbs(s.name)}
        title={s.name}
        kind="Service"
        meta={
          <>
            {teamWords(s)}, {tierLabel(s.tier)}
            {s.collectedAt && (
              <>
                , evaluated <Ago at={s.collectedAt} />
              </>
            )}
          </>
        }
        actions={
          <a className="button" href={assetHash(s.id)}>
            Open in Inventory
          </a>
        }
      />
      <ReadStatus read={read} />
      <ErrorBox error={error} />
      <ServiceCard
        service={s}
        onExempt={s.manage ? setExempting : undefined}
        onEnd={s.manage ? (e) => void end(e) : undefined}
      />
      {exempting && (
        <ExemptDialog
          service={s}
          check={exempting}
          onClose={() => setExempting(null)}
          onSaved={() => {
            setExempting(null);
            void read.retry();
          }}
        />
      )}
    </>
  );
}

export function ServiceCard({
  service: s,
  onExempt,
  onEnd,
}: {
  service: ServiceView;
  onExempt?: (c: Result) => void;
  onEnd?: (e: Exemption) => void;
}) {
  const todo = missing(s);
  const name = (key: string) =>
    s.checks.find((c) => c.key === key)?.name ?? "a check";
  return (
    <>
      {s.shortfalls.map((x) => (
        <p key={x.ruleId} role="status">
          <Status tone="bad">
            Below {x.level}, which the rule “{x.rule}” asks for.
            {x.blocks && " Its deployments are blocked."}
          </Status>
        </p>
      ))}
      {!s.collectedAt && (
        <p role="status">
          This service has not been evaluated yet. Its checks are unknown until
          the next evaluation.
        </p>
      )}
      <MetricStrip
        label="Readiness"
        items={[
          {
            label: "Score",
            value: `${s.score} of 100`,
            detail: changeWords(s.change),
          },
          {
            label: "Level",
            value: s.level?.name ?? "None",
            detail: nextWords(s, name),
          },
          {
            label: "Checks Met",
            value: `${s.met} of ${s.met + s.missing}`,
            detail: s.exempt ? `${s.exempt} exempt` : "None exempt",
          },
        ]}
      />
      <ScoreBasis
        basis={{
          source: "The inventory, and what WeManageIt knows of this service",
          counted: `${plural(s.met + s.missing, "check")} that apply, ${s.met} met`,
          leftOut: s.exempt
            ? `${plural(s.exempt, "exempt check")}, and checks that do not apply`
            : "Checks that do not apply",
          period: s.collectedAt
            ? `The evaluation of ${formatDateTime(s.collectedAt)}`
            : "Not evaluated yet",
          how: "The weight of the checks that are met out of the weight of those that apply. A check that is unknown counts as not met.",
        }}
      />
      <Panel title="What Is Missing" meta={String(todo.length)}>
        {todo.length ? (
          <ol className="rd-todo">
            {todo.map((c) => (
              <li key={c.key}>
                <strong>{c.name}</strong>
                <span className="rd-detail">
                  {c.detail || states[c.state][1]}
                </span>
                {c.fix && <span>{c.fix}</span>}
                <Fix check={c} />
              </li>
            ))}
          </ol>
        ) : (
          <p className="muted">Every check that applies is met.</p>
        )}
      </Panel>
      <Panel title="All Checks" flush>
        <CheckTable checks={s.checks} onExempt={onExempt} />
      </Panel>
      <Panel title="Score Over Time">
        <Trend points={s.trend} label={`The score of ${s.name}`} />
      </Panel>
      <Panel title="Exemptions" meta={String(s.exemptions.length)} flush>
        {s.exemptions.length ? (
          <ExemptionTable list={s.exemptions} onEnd={onEnd} />
        ) : (
          <Empty title="No Exemptions">
            An exemption leaves a check out of this service’s score until a day
            you set.
          </Empty>
        )}
      </Panel>
    </>
  );
}

function Fix({ check: c }: { check: Result }) {
  if (!c.link) return null;
  const out = !c.link.startsWith("#");
  return (
    <a href={c.link} {...(out ? { target: "_blank", rel: "noreferrer" } : {})}>
      Fix It<span className="sr-only">: {c.name}</span>
      {out && <span className="sr-only"> (opens a new tab)</span>}
    </a>
  );
}

export function CheckTable({
  checks,
  onExempt,
}: {
  checks: Result[];
  onExempt?: (c: Result) => void;
}) {
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Readiness checks"
    >
      <table className="rd-table">
        <thead>
          <tr>
            <th scope="col">Check</th>
            <th scope="col">State</th>
            <th scope="col">Why</th>
            <th scope="col" className="num">
              Weight
            </th>
            {onExempt && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        {groups(checks).map(([group, list]) => (
          <tbody key={group}>
            <tr className="rd-group">
              <th scope="rowgroup" colSpan={onExempt ? 5 : 4}>
                {group}
              </th>
            </tr>
            {list.map((c) => {
              const [tone, word] = states[c.state];
              const open = c.state === "fail" || c.state === "unknown";
              return (
                <tr key={c.key}>
                  <th scope="row">{c.name}</th>
                  <td>
                    <Status tone={tone}>{word}</Status>
                  </td>
                  <td>
                    {c.exemption
                      ? `${c.exemption.reason} (until ${formatDate(c.exemption.expiresAt)})`
                      : c.detail || "—"}
                  </td>
                  <td className="num">{c.weight}</td>
                  {onExempt && (
                    <td>
                      {open && (
                        <RowMenu
                          label={c.name}
                          actions={[
                            {
                              label: "Exempt This Service",
                              icon: ShieldOff,
                              onSelect: () => onExempt(c),
                            },
                          ]}
                        />
                      )}
                    </td>
                  )}
                </tr>
              );
            })}
          </tbody>
        ))}
      </table>
    </div>
  );
}

const exemptionStates = {
  active: ["neutral", "In Force"],
  expired: ["unknown", "Expired"],
  ended: ["unknown", "Ended"],
} as const;

export function ExemptionTable({
  list,
  service,
  onEnd,
}: {
  list: Exemption[];
  service?: (e: Exemption) => ReactNode;
  onEnd?: (e: Exemption) => void;
}) {
  return (
    <div
      className="table-scroll"
      tabIndex={0}
      role="region"
      aria-label="Exemptions"
    >
      <table className="rd-table">
        <thead>
          <tr>
            {service && <th scope="col">Service</th>}
            <th scope="col">Check</th>
            <th scope="col">State</th>
            <th scope="col">Reason</th>
            <th scope="col">Until</th>
            <th scope="col">Given By</th>
            {onEnd && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {list.map((e) => {
            const [tone, word] = exemptionStates[e.state];
            return (
              <tr key={e.id}>
                {service && <th scope="row">{service(e)}</th>}
                <td>{e.checkName || e.check}</td>
                <td>
                  <Status tone={tone}>{word}</Status>
                </td>
                <td>{e.reason}</td>
                <td>{formatDateTime(e.endedAt ?? e.expiresAt)}</td>
                <td>{e.createdBy}</td>
                {onEnd && (
                  <td>
                    {e.state === "active" && (
                      <button type="button" onClick={() => onEnd(e)}>
                        End
                        <span className="sr-only">
                          {" "}
                          the exemption from {e.checkName || e.check}
                        </span>
                      </button>
                    )}
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function ExemptDialog({
  service,
  check,
  onClose,
  onSaved,
}: {
  service: ServiceView;
  check: Result;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [reason, setReason] = useState("");
  const [until, setUntil] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const save = (e: FormEvent) => {
    e.preventDefault();
    const at = fromLocalInput(until);
    if (Number.isNaN(at)) return setError("Choose when the exemption ends");
    setBusy(true);
    setError("");
    api("/readiness/exemptions", "POST", {
      serviceId: service.id,
      check: check.key,
      reason,
      expiresAt: new Date(at).toISOString(),
    })
      .then(onSaved)
      .catch((x) => setError(message(x)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal title={`Exempt ${service.name}`} onClose={onClose}>
      <form onSubmit={save}>
        <p>
          “{check.name}” is left out of this service’s score until the time you
          set. Everyone who sees the service sees the reason.
        </p>
        <Field label="Reason" required>
          <textarea
            required
            maxLength={500}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <Field label="Until" required hint="Within a year" keepHint>
          <input
            type="datetime-local"
            required
            value={until}
            onChange={(e) => setUntil(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : "Exempt Service"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** Trend draws daily scores from 0 to 100. */
export function Trend({ points, label }: { points: Point[]; label: string }) {
  if (points.length < 2)
    return (
      <p className="muted">
        A line shows once there are scores of two days or more.
      </p>
    );
  const w = 600,
    h = 120;
  const first = points[0],
    last = points[points.length - 1];
  const t0 = Date.parse(first.day),
    span = Date.parse(last.day) - t0 || 1;
  const line = points
    .map((p, i) => {
      const x = ((Date.parse(p.day) - t0) / span) * w;
      const y = (1 - p.score / 100) * h;
      return `${i ? "L" : "M"}${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join("");
  return (
    <figure className="rd-trend">
      <span className="rd-axis" aria-hidden="true">
        <span>100</span>
        <span>0</span>
      </span>
      <svg
        viewBox={`0 0 ${w} ${h}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={`${label} went from ${first.score} on ${formatDate(first.day)} to ${last.score} on ${formatDate(last.day)}.`}
      >
        <path d={line} />
      </svg>
      <figcaption aria-hidden="true">
        <span>{formatDate(first.day)}</span>
        <span>{formatDate(last.day)}</span>
      </figcaption>
    </figure>
  );
}
