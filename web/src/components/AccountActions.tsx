import { useEffect, useRef, type ReactNode } from "react";
import {
  BookOpen,
  Plus,
  UserRound,
  LogOut,
  ShieldCheck,
  Sun,
  FolderOpen,
  Moon,
} from "lucide-react";
import { type User } from "../lib/api";
import NotificationInbox from "./NotificationInbox";
import { ExecutionsButton } from "../modules/jobs/RunningExecutions";
import { AccessibilityButton } from "./AccessibilityPanel";
import HeaderMore from "./HeaderMore";
import { appearance, saveAppearance, useTheme } from "../lib/theme";
import { wikiHash } from "../lib/wiki";

export default function AccountActions({
  user,
  refreshSeconds,
  onAdd,
  onSecurity,
  onReading,
  onAlerts,
  onSettings,
  onEvents,
  onExecutions,
  onLogout,
  fileShare = false,
  wikiOpen,
  quickAccess,
  help,
  tenant,
}: {
  // help is the Help menu (modules/onboarding/HelpMenu).
  help?: ReactNode;
  // quickAccess is the Quick Access button and menu (QuickAccessMenu).
  quickAccess?: ReactNode;
  // tenant is the tenant switcher again, for the More menu of the
  // narrowest top bars (headerFit.ts).
  tenant?: ReactNode;
  user: User;
  refreshSeconds: number;
  onAdd?: () => void;
  onSecurity: () => void;
  onReading: () => void;
  onAlerts: () => void;
  onSettings: () => void;
  onEvents: () => void;
  onExecutions: () => void;
  onLogout: () => void;
  // fileShare shows the File Share page link, for people with a grant.
  fileShare?: boolean;
  wikiOpen: boolean;
}) {
  const menu = useRef<HTMLDetailsElement>(null);
  const { theme } = useTheme();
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
      {quickAccess}
      {help}
      <AccessibilityButton onMore={onReading} />
      <a
        className="wiki-button"
        href={wikiHash()}
        aria-label="Wiki"
        title="Wiki: the documentation"
        aria-current={wikiOpen ? "page" : undefined}
      >
        <BookOpen size={20} />
      </a>
      <ExecutionsButton onAll={onExecutions} />
      <NotificationInbox
        refreshSeconds={refreshSeconds}
        canEvents={user.role !== "viewer"}
        onAlerts={onAlerts}
        onSettings={onSettings}
        onEvents={onEvents}
      />
      {user.role === "admin" && onAdd && (
        <button className="header-add" onClick={onAdd} title="Add Environment">
          <Plus size={18} aria-hidden="true" />
          <span>Add Environment</span>
        </button>
      )}
      <HeaderMore
        onAdd={user.role === "admin" ? onAdd : undefined}
        tenant={tenant}
      />
      <details className="account-menu" ref={menu} data-tour="account">
        <summary aria-label={`Account: ${user.username}`} title="Your account">
          <UserRound size={21} />
        </summary>
        <div className="account-popover">
          <div className="account-identity">
            <strong>{user.displayName || user.username}</strong>
            <small>
              {user.displayName ? user.username + " · " : ""}
              {user.role}
            </small>
          </div>
          <button onClick={() => close(onSecurity)}>
            <ShieldCheck size={17} />
            Account &amp; Security
          </button>
          {fileShare && (
            <button onClick={() => location.assign("/files/")}>
              <FolderOpen size={17} />
              File Share
            </button>
          )}
          <button
            onClick={() =>
              saveAppearance({
                ...appearance(),
                theme: theme === "dark" ? "light" : "dark",
              })
            }
          >
            {theme === "dark" ? <Sun size={17} /> : <Moon size={17} />}
            {theme === "dark" ? "Use Light Theme" : "Use Dark Theme"}
          </button>
          <button onClick={() => close(onReading)}>
            <Sun size={17} /> Appearance &amp; Reading
          </button>
          <button onClick={() => close(onLogout)}>
            <LogOut size={17} />
            Sign Out
          </button>
        </div>
      </details>
    </div>
  );
}
