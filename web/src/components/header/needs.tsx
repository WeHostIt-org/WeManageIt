// What waits for the person, for the header's bell and the workspace
// switcher's Needs You: the approvals they may answer, the open incidents
// they may read and the unread notifications that need attention. Each is
// asked only when they can open its page, and one that cannot be read is
// left out and said so.
import { useCallback, useEffect, useRef, useState } from "react";
import { Bell, ShieldCheck, Siren } from "lucide-react";
import { api, type User } from "../../lib/api";
import { inBackground } from "../../lib/loading";
import { useLive } from "../../lib/live";
import type { Page } from "../../lib/workspaces";
import { incidentHash } from "../../modules/incidents/model";
import {
  inboxPath,
  itemLevel,
  itemTitle,
  itemTone,
  type Inbox,
  type InboxItem,
} from "../../modules/notify/myModel";
import { PanelRow } from "../PanelRow";
import { toneIcons } from "../workspace";

// What is read of an approval and of an incident.
export type Waiting = {
  id: string;
  title: string;
  sourceName: string;
  canRespond: boolean;
  createdAt: string;
};
export type OpenIncident = {
  id: string;
  number: number;
  title: string;
  triggeredAt: string;
};

export type NeedsYou = {
  waiting: Waiting[] | null;
  incidents: OpenIncident[] | null;
  // moreIncidents: there are more open than were read.
  moreIncidents: boolean;
  inbox: Inbox | null;
  failed: boolean;
  reload: () => Promise<void>;
};

/** needCount is the bell's number: approvals and open incidents. */
export const needCount = (n: Pick<NeedsYou, "waiting" | "incidents">) =>
  (n.waiting?.length ?? 0) + (n.incidents?.length ?? 0);

/** useNeeds keeps what waits for the person, live. */
export function useNeeds(
  pages: readonly string[],
  refreshSeconds: number,
): NeedsYou {
  const approvals = pages.includes("Approvals"),
    incidents = pages.includes("Incidents");
  const [state, setState] = useState<Omit<NeedsYou, "reload">>({
    waiting: null,
    incidents: null,
    moreIncidents: false,
    inbox: null,
    failed: false,
  });
  const turn = useRef(0);
  const reload = useCallback(async () => {
    const mine = ++turn.current;
    const [a, i, n] = await inBackground(() =>
      Promise.allSettled([
        approvals ? api<Waiting[]>("/approvals") : Promise.resolve([]),
        incidents
          ? api<{ items: OpenIncident[]; next: number }>(
              "/incidents?state=open&limit=100",
            )
          : Promise.resolve({ items: [], next: 0 }),
        api<Inbox>(inboxPath("unread", { level: "", type: "" }, 5, true)),
      ]),
    );
    if (mine !== turn.current) return;
    setState((old) => ({
      waiting:
        a.status === "fulfilled"
          ? (a.value ?? []).filter((x) => x.canRespond)
          : old.waiting,
      incidents:
        i.status === "fulfilled" ? (i.value.items ?? []) : old.incidents,
      moreIncidents:
        i.status === "fulfilled" ? i.value.next > 0 : old.moreIncidents,
      inbox: n.status === "fulfilled" ? n.value : old.inbox,
      failed: [a, i, n].some((x) => x.status === "rejected"),
    }));
  }, [approvals, incidents]);
  useEffect(() => void reload(), [reload]);
  useLive(["api:/approvals", "api:/incidents", "api:/notifications"], reload, {
    poll: Math.max(5, refreshSeconds) * 1000,
  });
  return { ...state, reload };
}

/** NeedsList draws it. onLeave is called before anything opens, for the
 * panel around it to close. notifications false leaves those out, where
 * the inbox itself follows. */
export function NeedsList({
  needs,
  user,
  onLeave,
  onPage,
  notifications = true,
}: {
  needs: NeedsYou;
  user: User;
  onLeave: () => void;
  onPage: (p: Page) => void;
  notifications?: boolean;
}) {
  const { waiting, incidents, inbox, failed } = needs;
  if (!waiting && !incidents && !inbox)
    return (
      <p className="muted small">
        {failed ? "Could not load what needs you." : "Loading…"}
      </p>
    );
  const items = notifications ? (inbox?.items ?? []) : [],
    moreItems = notifications ? (inbox?.attention ?? 0) - items.length : 0;
  const shown = (incidents ?? []).slice(0, 5);
  const canOpen = (i: InboxItem) =>
    !!i.alertId || (!!i.link && user.role !== "viewer");
  function openItem(i: InboxItem) {
    void api(`/notifications/${i.id}/read`, "POST")
      .catch(() => {})
      .then(needs.reload);
    onLeave();
    if (i.alertId) onPage("Alerts");
    else location.hash = i.link;
  }
  return (
    <>
      {failed && (
        <p className="muted small">Some of this could not be loaded.</p>
      )}
      <ul className="need-list">
        {!!waiting?.length && (
          <li>
            <button
              type="button"
              onClick={() => {
                onLeave();
                onPage("Approvals");
              }}
            >
              <PanelRow
                icon={<ShieldCheck size={18} aria-hidden="true" />}
                title={
                  waiting.length === 1
                    ? "1 Approval Waiting"
                    : `${waiting.length} Approvals Waiting`
                }
                meta={
                  waiting
                    .slice(0, 2)
                    .map((w) => w.title || w.sourceName)
                    .join(", ") +
                  (waiting.length > 2 ? ` and ${waiting.length - 2} more` : "")
                }
                // How long the first of them has waited.
                at={waiting.map((w) => w.createdAt).sort()[0]}
              />
            </button>
          </li>
        )}
        {shown.map((i) => (
          <li key={i.id}>
            <a
              className="menu-link"
              href={incidentHash(i.number)}
              onClick={onLeave}
            >
              <PanelRow
                icon={<Siren size={18} aria-hidden="true" />}
                title={i.title}
                meta="Open incident"
                at={i.triggeredAt}
              />
            </a>
          </li>
        ))}
        {(needs.moreIncidents || (incidents?.length ?? 0) > shown.length) && (
          <li>
            <button
              type="button"
              onClick={() => {
                onLeave();
                onPage("Incidents");
              }}
            >
              <PanelRow
                icon={<Siren size={18} aria-hidden="true" />}
                title={
                  <span className="need-total">
                    All Open Incidents
                    <span className="tab-badge">
                      {(incidents?.length ?? 0).toLocaleString()}
                      {needs.moreIncidents && "+"}
                    </span>
                  </span>
                }
              />
            </button>
          </li>
        )}
        {items.map((i) => {
          const tone = itemTone(i),
            Icon = tone === "info" ? Bell : toneIcons[tone];
          const text = (
            <PanelRow
              icon={<Icon size={18} className={tone} aria-hidden="true" />}
              title={itemTitle(i)}
              meta={[itemLevel(i), i.environment].filter(Boolean).join(" · ")}
              at={i.createdAt}
            />
          );
          return (
            <li key={"n" + i.id}>
              {canOpen(i) ? (
                <button type="button" onClick={() => openItem(i)}>
                  {text}
                </button>
              ) : (
                <div>{text}</div>
              )}
            </li>
          );
        })}
      </ul>
      {moreItems > 0 && (
        <p className="muted small">
          {moreItems.toLocaleString()} more under the bell.
        </p>
      )}
      {!failed && !needCount(needs) && !items.length && (
        <p className="muted small">Nothing needs you right now.</p>
      )}
    </>
  );
}
