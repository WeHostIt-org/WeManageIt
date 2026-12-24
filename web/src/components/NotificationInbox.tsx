import {
  Fragment,
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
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
  badgeText,
  bellName,
  emptyText,
  inboxPath,
  itemLevel,
  itemTitle,
  itemTone,
  itemWhen,
  levelLabels,
  mutedNow,
  readPath,
  typeName,
  unreadText,
  type Inbox,
  type InboxFilters,
  type InboxItem,
  type InboxTab,
  type Level,
} from "../modules/notify/myModel";
import { tabKeys } from "./workspace";

const tabs: { id: InboxTab; label: string }[] = [
  { id: "all", label: "All" },
  { id: "unread", label: "Unread" },
  { id: "archived", label: "Archived" },
];

// A list grows by a page at a time, up to what one read returns.
const pageSize = 20,
  mostShown = 200;
const noFilters: InboxFilters = { level: "", type: "" };

// The Unread tab keeps what needs attention apart from the rest; the other
// tabs are one list.
type Section = "attention" | "rest" | "all";
const sectionsOf = (tab: InboxTab): Section[] =>
  tab === "unread" ? ["attention", "rest"] : ["all"];
const attentionOf = (s: Section) =>
  s === "all" ? undefined : s === "attention";
const sectionTitles = {
  attention: "Needs Attention",
  rest: "Everything Else",
};

// NotificationInbox is a person's inbox under the bell
// (docs/NOTIFICATIONS.md#the-inbox-and-my-notifications): alerts and the
// events routes send them, with tabs, item actions and live updates.
export default function NotificationInbox({
  refreshSeconds,
  canEvents,
  onAlerts,
  onSettings,
  onEvents,
  needs,
}: {
  refreshSeconds: number;
  canEvents: boolean;
  onAlerts: () => void;
  onSettings: () => void;
  onEvents: () => void;
  // needs is Needs You, in the new header: its list comes first in the
  // panel, and the button counts it instead of the unread notifications,
  // which it marks with a dot.
  needs?: {
    count: number;
    more: boolean;
    list: (close: () => void) => ReactNode;
  };
}) {
  const panel = useRef<HTMLDetailsElement>(null);
  const [tab, setTab] = useState<InboxTab>("all"),
    [filters, setFilters] = useState(noFilters),
    [limits, setLimits] = useState<Partial<Record<Section, number>>>({}),
    [lists, setLists] = useState<Partial<Record<Section, Inbox>> | null>(null),
    [failed, setFailed] = useState(false),
    [muted, setMuted] = useState(false),
    [shown, setShown] = useState<number | null>(null);
  // An answer to an earlier tab or filter is dropped.
  const turn = useRef(0);
  const load = useCallback(async () => {
    const mine = ++turn.current;
    try {
      const read = await Promise.all(
        sectionsOf(tab).map(async (s) => [
          s,
          await api<Inbox>(
            inboxPath(tab, filters, limits[s] ?? pageSize, attentionOf(s)),
          ),
        ]),
      );
      if (mine !== turn.current) return;
      setLists(Object.fromEntries(read));
      setFailed(false);
    } catch {
      if (mine !== turn.current) return;
      setLists(null);
      setFailed(true);
    }
  }, [tab, filters, limits]);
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
  async function markRead(attention?: boolean) {
    await api(readPath(filters, attention), "POST").catch(() => {});
    void load();
  }
  function show(next: InboxTab, f: InboxFilters) {
    setTab(next);
    setFilters(f);
    setLimits({});
  }
  // Every list's counts are the whole inbox's.
  const inbox = lists && (lists.all ?? lists.attention ?? null);
  const unread = inbox?.unread ?? 0;
  const filtered = !!(filters.level || filters.type);
  const sections = sectionsOf(tab).flatMap((s) => {
    const list = lists?.[s];
    return list ? [{ id: s, list }] : [];
  });
  const BellIcon = muted ? BellOff : Bell;
  return (
    <details
      className="account-menu notification-inbox"
      ref={panel}
      data-tour="notifications"
    >
      <summary
        className="notification-button"
        aria-label={
          needs
            ? `Needs You: ${needs.count || "nothing"}${needs.more ? " or more" : ""}. ${bellName(inbox, muted)}`
            : bellName(inbox, muted)
        }
        title={
          (needs ? "Needs You And " : "") +
          (muted ? "Notifications (muted)" : "Notifications")
        }
      >
        <BellIcon size={21} />
        {needs ? (
          needs.count > 0 ? (
            <span className="notification-count need-count">
              {badgeText(needs.count)}
            </span>
          ) : (
            unread > 0 && <span className="need-dot" aria-hidden="true" />
          )
        ) : (
          unread > 0 && (
            <span className="notification-count">{badgeText(unread)}</span>
          )
        )}
      </summary>
      <div
        className="account-popover inbox-popover"
        role="dialog"
        aria-label={needs ? "Needs You And Notifications" : "Notifications"}
      >
        {needs && (
          <section className="inbox-needs">
            <h3>Needs You</h3>
            {needs.list(close)}
          </section>
        )}
        <div className="inbox-heading">
          <span>
            <strong>Notifications</strong>
            {inbox && <small className="muted">{unreadText(inbox)}</small>}
          </span>
          <button disabled={unread === 0} onClick={() => void markRead()}>
            {filtered ? "Mark Matching Read" : "Mark All Read"}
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
              onClick={() => show(t.id, filters)}
            >
              {t.label}
              {t.id === "unread" && unread > 0 && (
                <span className="tab-badge">{unread.toLocaleString()}</span>
              )}
            </button>
          ))}
        </div>
        <div className="inbox-filters">
          <select
            aria-label="Severity"
            value={filters.level}
            onChange={(e) =>
              show(tab, { ...filters, level: e.target.value as Level | "" })
            }
          >
            <option value="">All Severities</option>
            {(["critical", "warning", "info"] as const).map((l) => (
              <option key={l} value={l}>
                {levelLabels[l]}
                {inbox && ` (${inbox.levels[l].toLocaleString()} unread)`}
              </option>
            ))}
          </select>
          <select
            aria-label="Type"
            value={filters.type}
            onChange={(e) => show(tab, { ...filters, type: e.target.value })}
          >
            <option value="">All Types</option>
            {inbox?.types.map((x) => (
              <option key={x.type} value={x.type}>
                {typeName(x.type)} ({x.unread.toLocaleString()} unread)
              </option>
            ))}
            {filters.type &&
              !inbox?.types.some((x) => x.type === filters.type) && (
                <option value={filters.type}>{typeName(filters.type)}</option>
              )}
          </select>
        </div>
        {failed && (
          <p className="small inbox-empty" role="alert">
            Notifications could not be read.{" "}
            <button className="text-button" onClick={() => void load()}>
              Retry
            </button>
          </p>
        )}
        {inbox && sections.every((s) => s.list.items.length === 0) && (
          <p className="muted small inbox-empty">
            {filtered ? "Nothing matches these filters." : emptyText[tab]}
          </p>
        )}
        {sections.map(({ id, list }) => {
          if (list.items.length === 0) return null;
          const label = id === "all" ? "Notification list" : sectionTitles[id];
          const limit = limits[id] ?? pageSize;
          return (
            <Fragment key={id}>
              {id !== "all" && (
                <div className="inbox-section">
                  <h3>
                    {label}
                    {/* The filters' own counts are not known. */}
                    {!filtered &&
                      ` (${(id === "attention" ? list.attention : list.unread - list.attention).toLocaleString()})`}
                  </h3>
                  {id === "rest" && (
                    <button
                      className="text-button"
                      aria-label="Mark everything else read"
                      onClick={() => void markRead(false)}
                    >
                      Mark Read
                    </button>
                  )}
                </div>
              )}
              <ul aria-label={label}>
                {list.items.map((i) => (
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
                            onClick={() =>
                              void act(i, i.readAt ? "unread" : "read")
                            }
                          >
                            {i.readAt ? (
                              <Mail size={15} />
                            ) : (
                              <Check size={15} />
                            )}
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
              {list.nextBefore > 0 &&
                (limit < mostShown ? (
                  <button
                    className="inbox-more"
                    onClick={() =>
                      setLimits({
                        ...limits,
                        [id]: Math.min(mostShown, limit + pageSize * 2),
                      })
                    }
                  >
                    Load More
                  </button>
                ) : (
                  <p className="muted small inbox-empty">
                    The newest {mostShown} are shown. Filter to find older ones.
                  </p>
                ))}
            </Fragment>
          );
        })}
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
