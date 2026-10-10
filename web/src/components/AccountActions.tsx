import { useEffect, useRef, useState } from "react";
import {
  Bell,
  Plus,
  UserRound,
  LogOut,
  ShieldCheck,
  Sun,
  Moon,
} from "lucide-react";
import { api, type Summary, type User } from "../lib/api";
import { appearance, saveAppearance, useTheme } from "../lib/theme";

export default function AccountActions({
  user,
  refreshSeconds,
  onAdd,
  onSecurity,
  onReading,
  onAlerts,
  onLogout,
}: {
  user: User;
  refreshSeconds: number;
  onAdd?: () => void;
  onSecurity: () => void;
  onReading: () => void;
  onAlerts: () => void;
  onLogout: () => void;
}) {
  const menu = useRef<HTMLDetailsElement>(null);
  const [alerts, setAlerts] = useState<number | null>(null);
  const { theme } = useTheme();
  useEffect(() => {
    let active = true;
    const update = () =>
      api<Summary>("/summary")
        .then((s) => {
          if (active) setAlerts(s.alerts.open);
        })
        .catch(() => {
          if (active) setAlerts(null);
        });
    void update();
    const timer = setInterval(update, Math.max(5, refreshSeconds) * 1000);
    return () => {
      active = false;
      clearInterval(timer);
    };
  }, [refreshSeconds]);
  useEffect(() => {
    const dismiss = (e: PointerEvent) => {
      if (menu.current && !menu.current.contains(e.target as Node))
        menu.current.open = false;
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key === "Escape" && menu.current?.open) {
        menu.current.open = false;
        menu.current.querySelector("summary")?.focus();
      }
    };
    document.addEventListener("pointerdown", dismiss);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      document.removeEventListener("keydown", escape);
    };
  }, []);
  const close = (action: () => void) => {
    if (menu.current) menu.current.open = false;
    action();
  };
  return (
    <div className="header-actions">
      <button
        className="icon-button notification-button"
        aria-label={
          alerts === null
            ? "Notifications: view alerts"
            : `Notifications: ${alerts} active alerts`
        }
        title="Alerts"
        onClick={onAlerts}
      >
        <Bell size={21} />
        {alerts !== null && alerts > 0 && (
          <span className="notification-count">
            {alerts > 99 ? "99+" : alerts}
          </span>
        )}
      </button>
      {user.role === "admin" && onAdd && (
        <button className="primary header-add" onClick={onAdd}>
          <Plus size={18} />
          <span>Add environment</span>
        </button>
      )}
      <details className="account-menu" ref={menu}>
        <summary aria-label={`Account: ${user.username}`} title="Your account">
          <UserRound size={21} />
        </summary>
        <div className="account-popover">
          <div className="account-identity">
            <strong>{user.username}</strong>
            <small>{user.role}</small>
          </div>
          <button onClick={() => close(onSecurity)}>
            <ShieldCheck size={17} />
            Account &amp; security
          </button>
          <button
            onClick={() =>
              saveAppearance({
                ...appearance(),
                theme: theme === "dark" ? "light" : "dark",
              })
            }
          >
            {theme === "dark" ? <Sun size={17} /> : <Moon size={17} />}
            {theme === "dark" ? "Use light theme" : "Use dark theme"}
          </button>
          <button onClick={() => close(onReading)}>
            <Sun size={17} /> Appearance &amp; reading
          </button>
          <button onClick={() => close(onLogout)}>
            <LogOut size={17} />
            Sign out
          </button>
        </div>
      </details>
    </div>
  );
}
