import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { Empty, ErrorBox, TableWrap } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../components/workspace";
import "./notify.css";
import { poll } from "../../lib/poll";
import SetupChecklist, { NothingFound } from "../../components/SetupChecklist";
import { notifySteps } from "../../lib/setupsteps";
import type { Route } from "./routesModel";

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
  dedupKey: string;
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
    [setup, setSetup] = useState<Parameters<typeof notifySteps>[0] | null>(
      null,
    ),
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
    const stopTimer = poll(load, 15000);
    return () => {
      live = false;
      stopTimer();
    };
  }, [admin]);
  // The setup changes on other pages, so it is read when this one opens.
  useEffect(() => {
    if (!admin) return;
    let live = true;
    void Promise.all([
      api<{ enabled: boolean }[]>("/alerters").catch(() => null),
      api<Route[]>("/notify/routes").catch(() => null),
    ]).then(([channels, routes]) => {
      if (!live) return;
      const on = routes?.filter((r) => r.enabled) ?? null;
      setSetup({
        channels: channels && channels.filter((c) => c.enabled).length,
        routes: on && on.length,
        sending:
          on &&
          on.filter((r) =>
            r.steps.some(
              (s) =>
                s.kind === "send" &&
                (s.channels ?? []).length + (s.audiences ?? []).length > 0,
            ),
          ).length,
        sent: on && on.some((r) => r.sent7d > 0),
      });
    });
    return () => {
      live = false;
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
      {setup && (
        <SetupChecklist
          id="notifications"
          title="Notifications Setup"
          hideWhenDone
          steps={notifySteps(setup)}
        />
      )}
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
              <LoadingPlaceholder label="Loading…" inset />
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
            <LoadingPlaceholder label="Loading…" inset />
          ) : overview.recent.length === 0 ? (
            <div className="notify-pad">
              <NothingFound
                title="No Events Yet"
                go={"#" + encodeURIComponent("Event types")}
                goLabel="See What Can Happen"
              >
                Sources report on their own. Nothing has happened yet.
              </NothingFound>
            </div>
          ) : (
            <TableWrap>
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
            </TableWrap>
          )}
        </Panel>
      </div>
    </div>
  );
}

// Pages of the workspace that later releases fill in, with what each holds.
const upcoming = {
  "Event types":
    "The kinds of event each source sends, with their fields and default severity.",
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
        This part of Notifications is still being built.
      </Empty>
    </div>
  );
}
