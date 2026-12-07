import { useCallback, useEffect, useRef, useState } from "react";
import {
  Archive,
  ArchiveRestore,
  Bell,
  BellOff,
  Check,
  Clock,
  Mail,
} from "lucide-react";
import { api } from "../lib/api";
import { useLive } from "../lib/live";
import {
  emptyText,
  itemLevel,
  itemTitle,
  itemTone,
  itemWhen,
  mutedNow,
  type InboxItem,
  type InboxTab,
} from "../modules/notify/myModel";
import { tabKeys } from "./workspace";

type Inbox = { unread: number; items: InboxItem[] };

const tabs: { id: InboxTab; label: string }[] = [
  { id: "all", label: "All" },
  { id: "unread", label: "Unread" },
  { id: "archived", label: "Archived" },
];

// NotificationInbox is a person's inbox under the bell
// (docs/NOTIFICATIONS.md#the-inbox-and-my-notifications): alerts and the
// events routes send them, with tabs, item actions and live updates.
export default function NotificationInbox({
  refreshSeconds,
  canEvents,
  onAlerts,
  onSettings,
  onEvents,
}: {
  refreshSeconds: number;
  canEvents: boolean;
  onAlerts: () => void;
  onSettings: () => void;
  onEvents: () => void;
}) {
  const panel = useRef<HTMLDetailsElement>(null);
  const [tab, setTab] = useState<InboxTab>("all"),
    [inbox, setInbox] = useState<Inbox | null>(null),
    [muted, setMuted] = useState(false),
    [shown, setShown] = useState<number | null>(null);
  const load = useCallback(
    () =>
      api<Inbox>(`/notifications?tab=${tab}&limit=20`)
        .then(setInbox)
        .catch(() => setInbox(null)),
    [tab],
  );
  const loadMute = useCallback(
    () =>
      api<{ mutedUntil: string | null }>("/me/notify/preferences")
        .then((p) => setMuted(mutedNow(p)))
        .catch(() => setMuted(false)),
    [],
  );
  useEffect(() => void load(), [load]);
  useEffect(() => void loadMute(), [loadMute]);
  useLive(["api:/notifications"], load, {
    poll: Math.max(5, refreshSeconds) * 1000,
  });
  useLive(["api:/me/notify"], loadMute);
  useEffect(() => {
    const dismiss = (e: PointerEvent) => {
      if (panel.current && !panel.current.contains(e.target as Node))
        panel.current.open = false;
    };
    // Escape closes the inbox and returns focus to its button.
    const escape = (e: KeyboardEvent) => {
      if (e.key === "Escape" && panel.current?.open) {
        panel.current.open = false;
        panel.current.querySelector("summary")?.focus();
      }
    };
    document.addEventListener("pointerdown", dismiss);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      document.removeEventListener("keydown", escape);
    };
  }, []);
  const close = () => {
    if (panel.current) panel.current.open = false;
  };
  async function act(i: InboxItem, action: string) {
    await api(`/notifications/${i.id}/${action}`, "POST").catch(() => {});
    void load();
  }
  async function open(i: InboxItem) {
    if (!i.readAt)
      await api(`/notifications/${i.id}/read`, "POST").catch(() => {});
    if (i.alertId) {
      close();
      onAlerts();
    } else if (i.link && canEvents) {
      close();
      location.hash = i.link;
    } else setShown(shown === i.id ? null : i.id);
    void load();
  }
  async function readAll() {
    await api("/notifications/read", "POST").catch(() => {});
    void load();
  }
  const unread = inbox?.unread ?? 0;
  const BellIcon = muted ? BellOff : Bell;
  return (
    <details className="account-menu notification-inbox" ref={panel}>
      <summary
        className="notification-button"
        aria-label={
          inbox === null
            ? "Notifications"
            : `Notifications: ${unread} unread${muted ? ", muted" : ""}`
        }
        title={muted ? "Notifications (muted)" : "Notifications"}
      >
        <BellIcon size={21} />
        {unread > 0 && (
          <span className="notification-count">
            {unread > 99 ? "99+" : unread}
          </span>
        )}
      </summary>
      <div
        className="account-popover inbox-popover"
        role="dialog"
        aria-label="Notifications"
      >
        <div className="inbox-heading">
          <strong>Notifications</strong>
          <button disabled={unread === 0} onClick={() => void readAll()}>
            Mark All Read
          </button>
        </div>
        <div className="tab-list inbox-tabs" role="tablist" aria-label="Inbox">
          {tabs.map((t) => (
            <button
              key={t.id}
              type="button"
              role="tab"
              aria-selected={tab === t.id}
              tabIndex={tab === t.id ? 0 : -1}
              onKeyDown={tabKeys}
              className={tab === t.id ? "active" : ""}
              onClick={() => setTab(t.id)}
            >
              {t.label}
              {t.id === "unread" && unread > 0 && (
                <span className="tab-badge">{unread}</span>
              )}
            </button>
          ))}
        </div>
        {inbox && inbox.items.length === 0 && (
          <p className="muted small inbox-empty">{emptyText[tab]}</p>
        )}
        <ul aria-label="Notification list">
          {inbox?.items.map((i) => (
            <li key={i.id} className={i.readAt ? "" : "unread"}>
              <button className="inbox-open" onClick={() => void open(i)}>
                <span
                  className={"inbox-level " + itemTone(i)}
                  aria-hidden="true"
                />
                <span>
                  <strong>{itemTitle(i)}</strong>
                  <small>
                    {/* The level in words, so the dot is not colour alone. */}
                    {itemLevel(i) && itemLevel(i) + " · "}
                    {(i.context || i.environment) &&
                      (i.context || i.environment) + " · "}
                    {tab === "archived" && i.archivedAt
                      ? "archived " + itemWhen(i.archivedAt)
                      : itemWhen(i.createdAt)}
                  </small>
                  {shown === i.id && i.message && (
                    <span className="inbox-message">{i.message}</span>
                  )}
                </span>
              </button>
              <span className="inbox-actions">
                {tab === "archived" ? (
                  <button
                    type="button"
                    className="icon-button"
                    aria-label="Unarchive"
                    title="Unarchive"
                    onClick={() => void act(i, "unarchive")}
                  >
                    <ArchiveRestore size={15} />
                  </button>
                ) : (
                  <>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={i.readAt ? "Mark Unread" : "Mark Read"}
                      title={i.readAt ? "Mark Unread" : "Mark Read"}
                      onClick={() => void act(i, i.readAt ? "unread" : "read")}
                    >
                      {i.readAt ? <Mail size={15} /> : <Check size={15} />}
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label="Snooze 1 Hour"
                      title="Snooze 1 Hour"
                      onClick={() => void act(i, "snooze")}
                    >
                      <Clock size={15} />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label="Archive"
                      title="Archive"
                      onClick={() => void act(i, "archive")}
                    >
                      <Archive size={15} />
                    </button>
                  </>
                )}
              </span>
            </li>
          ))}
        </ul>
        <div className="inbox-heading">
          <button
            onClick={() => {
              close();
              onSettings();
            }}
          >
            Notification Settings
          </button>
          <button
            onClick={() => {
              close();
              if (canEvents) onEvents();
              else onAlerts();
            }}
          >
            {canEvents ? "Open Events" : "All Alerts"}
          </button>
        </div>
      </div>
    </details>
  );
}
