import { useEffect, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { Empty, ErrorBox } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../components/workspace";
import "./notify.css";

// The Notifications workspace (docs/NOTIFICATIONS.md): events from every
// source, routed to channels and subscribers. This file holds its Overview
// and the pages still to come.

export type NotifyEvent = {
  id: number;
  type: string;
  sourceId: string;
  source: string;
  alertId: number | null;
  severity: "info" | "warning" | "critical";
  action: "open" | "update" | "resolve" | "event";
  title: string;
  body: string;
  link: string;
  subject: { kind: string; id: string; name: string };
  fields: Record<string, string>;
  receivedAt: string;
};
type Overview = {
  events24h: number;
  bySeverity: Record<string, number>;
  sources: number;
  eventTypes: number;
  recent: NotifyEvent[];
};
type DeliveryCounts = {
  pending: number;
  failed: number;
  exhausted: number;
  deliveries: { alerter: string; alerterId: string; state: string }[];
};

// eventStatus shows an event's severity, or Resolved, as words with an icon.
export function eventStatus(e: NotifyEvent) {
  if (e.action === "resolve") return <Status tone="good">Resolved</Status>;
  const tone: Tone =
    e.severity === "critical"
      ? "bad"
      : e.severity === "warning"
        ? "warn"
        : "neutral";
  const word = e.severity[0].toUpperCase() + e.severity.slice(1);
  return <Status tone={tone}>{word}</Status>;
}

// failingChannels names the Channels with deliveries now retrying or given
// up, from an unsent delivery list.
export function failingChannels(list: DeliveryCounts["deliveries"]) {
  const out = new Map<string, string>();
  for (const d of list)
    if (d.state === "failed" || d.state === "exhausted")
      out.set(d.alerterId, d.alerter);
  return out;
}

export function NotificationsOverview({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [overview, setOverview] = useState<Overview | null>(null),
    [deliveries, setDeliveries] = useState<DeliveryCounts | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    async function load() {
      try {
        const o = await api<Overview>("/notify/overview");
        const d = admin
          ? await api<DeliveryCounts>("/alert-deliveries?state=unsent")
          : null;
        if (!live) return;
        setOverview(o);
        setDeliveries(d);
        setError("");
      } catch (e) {
        if (live) setError(message(e));
      }
    }
    void load();
    const timer = setInterval(load, 15000);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [admin]);
  const failing = deliveries ? failingChannels(deliveries.deliveries) : null;
  const unknown = "Unknown";
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        title="Notifications"
        meta={
          overview
            ? `Events from ${overview.sources} ${overview.sources === 1 ? "source" : "sources"}, of ${overview.eventTypes} event types.`
            : "Loading…"
        }
      />
      <ErrorBox error={error} />
      <MetricStrip
        label="Notifications at a glance"
        items={[
          {
            label: "Events, 24 h",
            value: overview?.events24h ?? unknown,
          },
          {
            label: "Critical",
            value: overview?.bySeverity.critical ?? (overview ? 0 : unknown),
          },
          {
            label: "Warning",
            value: overview?.bySeverity.warning ?? (overview ? 0 : unknown),
          },
          ...(admin
            ? [
                {
                  label: "Retrying",
                  value: deliveries?.failed ?? unknown,
                  detail: "deliveries",
                },
                {
                  label: "Given Up",
                  value: deliveries?.exhausted ?? unknown,
                  detail: "need a retry",
                },
              ]
            : []),
        ]}
      />
      <div className="notify-cols">
        {admin && (
          <Panel
            title="Needs Attention"
            meta={
              deliveries && failing
                ? String(failing.size + (deliveries.exhausted > 0 ? 1 : 0))
                : ""
            }
            flush
          >
            {!deliveries || !failing ? (
              <p className="notify-pad">Loading…</p>
            ) : failing.size === 0 && deliveries.exhausted === 0 ? (
              <p className="notify-pad">
                <Status tone="good">Every Channel is delivering</Status>
              </p>
            ) : (
              <ul className="notify-list">
                {deliveries.exhausted > 0 && (
                  <li>
                    <Status tone="bad">
                      {deliveries.exhausted}{" "}
                      {deliveries.exhausted === 1
                        ? "delivery given up"
                        : "deliveries given up"}
                    </Status>
                    <a className="button" href="#Deliveries">
                      Open Deliveries
                    </a>
                  </li>
                )}
                {[...failing].map(([id, name]) => (
                  <li key={id}>
                    <Status tone="warn">Channel {name} is failing</Status>
                    <a className="button" href="#Channels">
                      Open Channels
                    </a>
                  </li>
                ))}
              </ul>
            )}
          </Panel>
        )}
        <Panel title="Recent Events" flush>
          {!overview ? (
            <p className="notify-pad">Loading…</p>
          ) : overview.recent.length === 0 ? (
            <p className="notify-pad">
              No events yet. Alerts appear here as they open and resolve.
            </p>
          ) : (
            <div className="table-wrap">
              <table className="notify-table" aria-label="Recent events">
                <thead>
                  <tr>
                    <th>Time</th>
                    <th>Event</th>
                    <th>Source</th>
                  </tr>
                </thead>
                <tbody>
                  {overview.recent.map((e) => (
                    <tr key={e.id}>
                      <td className="muted">
                        <Ago at={e.receivedAt} />
                      </td>
                      <td>
                        {eventStatus(e)} {e.title}
                      </td>
                      <td>{e.source}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      </div>
    </div>
  );
}

// Pages of the workspace that later releases fill in, with what each holds.
const upcoming = {
  "Notification events":
    "Every event from every source, with its trace through routes and deliveries.",
  Sources:
    "Where events come from: GitLab, Authentik, the WeHostIt website, any webhook, and WeManageIt itself.",
  Routes:
    "Which events go where: match, filter, wait, digest and send, step by step.",
  "Event types":
    "The kinds of event each source sends, with their fields and default severity.",
  Templates:
    "How each event type reads in the inbox, email, chat, SMS and webhooks.",
  Subscribers:
    "People and outside contacts who receive notifications, with their audiences.",
  "Notification add-ons":
    "Plugins and Core add-ons that bring more sources and providers.",
  "Notification settings":
    "Retention, digest windows, inbound limits and the sender name.",
} as const;
export type UpcomingPage = keyof typeof upcoming;
export const upcomingPages = Object.keys(upcoming) as UpcomingPage[];

// Upcoming says what a page of the workspace will hold, until it does.
export function Upcoming({
  page,
  title,
}: {
  page: UpcomingPage;
  title: string;
}) {
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader title={title} meta={upcoming[page]} />
      <Empty title="Coming Soon">
        This part of Notifications is still being built. Alerts keep being
        delivered through Channels and their direct rules as before.
      </Empty>
    </div>
  );
}
