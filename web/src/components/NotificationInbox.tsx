import { useEffect, useRef, useState } from "react";
import { Bell } from "lucide-react";
import { api } from "../lib/api";
import { useAlertTypes } from "../modules/alerts/Alerts";

type Item = {
  id: number;
  alertId: number;
  event: "open" | "resolve";
  type: string;
  level: "info" | "warning" | "critical";
  title: string;
  message: string;
  environment: string;
  createdAt: string;
  readAt: string | null;
};
type Inbox = { unread: number; items: Item[] };
type Settings = { minLevel: string; types: string[] };

// NotificationInbox is a person's notifications of alerts: an unread count
// on the bell, the latest notifications, marking them read, and which
// alerts reach this inbox.
export default function NotificationInbox({
  refreshSeconds,
  onAlerts,
}: {
  refreshSeconds: number;
  onAlerts: () => void;
}) {
  const panel = useRef<HTMLDetailsElement>(null),
    alertTypes = useAlertTypes();
  const [inbox, setInbox] = useState<Inbox | null>(null),
    [settings, setSettings] = useState<Settings | null>(null),
    [editing, setEditing] = useState(false);
  const load = () =>
    api<Inbox>("/notifications?limit=20")
      .then(setInbox)
      .catch(() => setInbox(null));
  useEffect(() => {
    void load();
    const timer = setInterval(load, Math.max(5, refreshSeconds) * 1000);
    return () => clearInterval(timer);
  }, [refreshSeconds]);
  useEffect(() => {
    const dismiss = (e: PointerEvent) => {
      if (panel.current && !panel.current.contains(e.target as Node))
        panel.current.open = false;
    };
    document.addEventListener("pointerdown", dismiss);
    return () => document.removeEventListener("pointerdown", dismiss);
  }, []);
  async function open(i: Item) {
    if (!i.readAt)
      await api(`/notifications/${i.id}/read`, "POST").catch(() => {});
    if (panel.current) panel.current.open = false;
    void load();
    onAlerts();
  }
  async function readAll() {
    await api("/notifications/read", "POST").catch(() => {});
    void load();
  }
  async function editSettings() {
    setSettings(await api<Settings>("/notifications/settings"));
    setEditing(true);
  }
  async function saveSettings() {
    if (!settings) return;
    await api("/notifications/settings", "PUT", settings).catch(() => {});
    setEditing(false);
  }
  const unread = inbox?.unread ?? 0;
  return (
    <details className="account-menu notification-inbox" ref={panel}>
      <summary
        className="notification-button"
        aria-label={
          inbox === null ? "Notifications" : `Notifications: ${unread} unread`
        }
        title="Notifications"
      >
        <Bell size={21} />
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
            Mark all read
          </button>
        </div>
        {inbox && inbox.items.length === 0 && (
          <p className="muted small">Nothing yet.</p>
        )}
        <ul aria-label="Notification list">
          {inbox?.items.map((i) => (
            <li key={i.id} className={i.readAt ? "" : "unread"}>
              <button onClick={() => void open(i)}>
                <span className={"inbox-level " + i.level} />
                <span>
                  <strong>
                    {i.event === "resolve" ? "Resolved: " : ""}
                    {i.title}
                  </strong>
                  <small>
                    {i.environment && i.environment + " · "}
                    {new Date(i.createdAt).toLocaleString()}
                    {!i.readAt && " · unread"}
                  </small>
                </span>
              </button>
            </li>
          ))}
        </ul>
        {editing && settings ? (
          <fieldset aria-label="Notification settings">
            <label>
              Notify me of
              <select
                value={settings.minLevel}
                onChange={(e) =>
                  setSettings({ ...settings, minLevel: e.target.value })
                }
              >
                <option value="info">Everything (info and up)</option>
                <option value="warning">Warnings and critical</option>
                <option value="critical">Critical only</option>
              </select>
            </label>
            {alertTypes.map(([t, label]) => (
              <label className="check" key={t}>
                <input
                  type="checkbox"
                  checked={settings.types.includes(t)}
                  onChange={(e) =>
                    setSettings({
                      ...settings,
                      types: e.target.checked
                        ? [...settings.types, t]
                        : settings.types.filter((x) => x !== t),
                    })
                  }
                />
                {label}
              </label>
            ))}
            <small className="muted">No type ticked: every type.</small>
            <button onClick={() => void saveSettings()}>Save</button>
          </fieldset>
        ) : (
          <div className="inbox-heading">
            <button onClick={() => void editSettings()}>Settings</button>
            <button
              onClick={() => {
                if (panel.current) panel.current.open = false;
                onAlerts();
              }}
            >
              All alerts
            </button>
          </div>
        )}
      </div>
    </details>
  );
}
