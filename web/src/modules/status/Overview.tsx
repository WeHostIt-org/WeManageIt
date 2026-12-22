import { useEffect, useState } from "react";
import { Empty, ErrorBox } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
} from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import { monitorHash, percent, type Overview } from "./model";
import { poll } from "../../lib/poll";
import { currentEdition } from "../../lib/edition";
import { formatDate } from "../../lib/datetime";

// verdict says in words how the monitors stand, worst first. It speaks of
// monitors only: the rest of the instance has its own health.
export function verdict(o: Overview) {
  const c = o.counts;
  if ((c.total ?? 0) === 0) return null;
  if (c.down)
    return {
      tone: "bad" as const,
      text: `${c.down} ${c.down === 1 ? "monitor is" : "monitors are"} down`,
    };
  if (c.pending)
    return {
      tone: "warn" as const,
      text: `${c.pending} ${c.pending === 1 ? "monitor is" : "monitors are"} failing and retrying`,
    };
  if (o.attention.some((a) => a.kind === "certificate"))
    return {
      tone: "warn" as const,
      text: "Everything answers; certificates need renewing soon",
    };
  if (c.unknown)
    return {
      tone: "unknown" as const,
      text: `Everything checked is up; ${c.unknown} not checked yet`,
    };
  const total = c.total ?? 0,
    up = c.up ?? 0;
  return {
    tone: "good" as const,
    text:
      up < total
        ? `${up} of ${total} monitors ${up === 1 ? "is" : "are"} up; the rest are paused or in maintenance`
        : total === 1
          ? "1 monitor is up"
          : `All ${total} monitors are up`,
  };
}

export default function StatusOverview({
  role,
  onMonitors,
  onNew,
  onMaintenance,
}: {
  role: Role;
  onMonitors: () => void;
  onNew: () => void;
  onMaintenance: () => void;
}) {
  const [o, setO] = useState<Overview | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const load = () =>
      api<Overview>("/uptime/overview")
        .then((x) => {
          setO(x);
          setError("");
        })
        .catch((e) => setError(message(e)));
    load();
    return poll(load, 20000);
  }, []);
  const open = (id: string) => {
    history.pushState(null, "", monitorHash(id));
    dispatchEvent(new PopStateEvent("popstate"));
  };
  if (!o)
    return (
      <div className="workspace-page st-page">
        <ResourceHeader title="Status Overview" meta="Loading…" />
        <ErrorBox error={error} />
      </div>
    );
  const v = verdict(o);
  const c = o.counts;
  return (
    <div className="workspace-page st-page">
      <ResourceHeader
        title="Status Overview"
        meta={
          o.scheduler
            ? `${o.checks.toLocaleString()} checks since Core started`
            : "The check scheduler is starting"
        }
        actions={
          allows(role, "admin") && (
            <button type="button" className="primary" onClick={onNew}>
              New Monitor
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {!v ? (
        <Empty
          title="Nothing Is Monitored Yet"
          action={
            allows(role, "admin") && (
              <button type="button" className="primary" onClick={onNew}>
                New Monitor
              </button>
            )
          }
        >
          Monitors check websites, APIs, ports, databases and what{" "}
          {currentEdition().product} already runs.
        </Empty>
      ) : (
        <>
          <p className="st-verdict">
            <Status tone={v.tone}>{v.text}</Status>
          </p>
          <MetricStrip
            label="Monitors"
            items={[
              {
                label: "Up",
                value: c.up ?? 0,
                detail: `of ${c.total} monitors`,
              },
              { label: "Down", value: c.down ?? 0 },
              {
                label: "Pending",
                value: c.pending ?? 0,
                detail: "failing, retrying",
              },
              { label: "Maintenance", value: c.maintenance ?? 0 },
              { label: "Paused", value: c.paused ?? 0 },
              {
                label: "Uptime 24 h",
                value: percent(o.uptime24h),
                detail: "across active monitors",
              },
            ]}
          />
          {o.overran > 0 && (
            <p className="st-note" role="note">
              <Status tone="warn">
                {o.overran.toLocaleString()} checks were skipped because the
                previous check of the same monitor was still running
              </Status>
              <span>
                Raise the timeout margin or the concurrency in Status settings.
              </span>
            </p>
          )}
          <div className="workspace-columns">
            <Panel
              title="Needs Attention"
              flush
              meta={o.attention.length ? String(o.attention.length) : undefined}
              action={
                <button type="button" onClick={onMonitors}>
                  All Monitors
                </button>
              }
            >
              {o.attention.length === 0 ? (
                <p className="st-quiet st-pad">Nothing needs attention.</p>
              ) : (
                <ul className="attention-list">
                  {o.attention.map((a) => (
                    <li key={a.kind + a.monitorId}>
                      <span />
                      <div>
                        <strong>{a.name}</strong>
                        <span>{a.message || "No message"}</span>
                        <small>
                          {a.kind === "certificate" ? (
                            <Status tone="warn">Certificate expiring</Status>
                          ) : (
                            <Status tone={a.status === "down" ? "bad" : "warn"}>
                              {a.status === "down" ? "Down" : "Pending"}
                            </Status>
                          )}
                          {a.since && a.kind === "status" && (
                            <Ago at={a.since} prefix="since " />
                          )}
                          {a.since && a.kind === "certificate" && (
                            <span>expires {formatDate(a.since)}</span>
                          )}
                        </small>
                      </div>
                      <button type="button" onClick={() => open(a.monitorId)}>
                        Open
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
            <Panel
              title="Maintenance"
              flush
              action={
                <button type="button" onClick={onMaintenance}>
                  All Windows
                </button>
              }
            >
              {o.maintenance.length === 0 ? (
                <p className="st-quiet st-pad">
                  No maintenance now or in the next 7 days.
                </p>
              ) : (
                <ul className="st-windows">
                  {o.maintenance.map((w) => (
                    <li key={w.id}>
                      <strong>{w.title}</strong>
                      <span>
                        {w.on ? (
                          <Status tone="neutral">On now</Status>
                        ) : (
                          w.from && <Ago at={w.from} prefix="starts " />
                        )}
                        {w.on && w.to && (
                          <>
                            {" · "}
                            <Ago at={w.to} prefix="ends " />
                          </>
                        )}
                      </span>
                      <small>{w.monitorIds.length} monitors</small>
                    </li>
                  ))}
                </ul>
              )}
            </Panel>
          </div>
        </>
      )}
    </div>
  );
}
