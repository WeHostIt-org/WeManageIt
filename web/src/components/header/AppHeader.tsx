// AppHeader is the new header (docs/WORKSPACE-SWITCHER.md): the wordmark,
// where you are, one search box, what runs, what needs you, help and your
// account. The workspace button and the search box open the workspace
// switcher (switcher/WorkspaceDialog.tsx). The classic header is App's
// header.topbar; App draws one or the other (switcherOf).
//
// As the bar narrows (header.css, by its own width, so large text counts),
// items leave it in steps. What leaves for good is in the account menu.
import {
  lazy,
  Suspense,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type Ref,
} from "react";
import {
  ArrowUpCircle,
  BookOpen,
  ChevronDown,
  ChevronRight,
  CalendarClock,
  CircleHelp,
  Compass,
  FileQuestion,
  FileWarning,
  FolderOpen,
  Footprints,
  Hand,
  History,
  Keyboard,
  ListChecks,
  Maximize2,
  LogOut,
  Menu,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  PersonStanding,
  Plus,
  Search,
  ShieldCheck,
  Sparkles,
  Star,
  Sun,
  UserRound,
  type LucideIcon,
} from "lucide-react";
import type { User } from "../../lib/api";
import { saveSwitcher } from "../../lib/sections";
import { appearance, saveAppearance, useTheme } from "../../lib/theme";
import { wikiHash } from "../../lib/wiki";
import {
  areaTitle,
  pageHash,
  pageTitle,
  titleCase,
  type Page,
  type WorkspaceArea,
} from "../../lib/workspaces";
import { ExecutionsButton } from "../../modules/jobs/RunningExecutions";
import { useSteps } from "../../modules/onboarding/Checklist";
import { progressOf } from "../../modules/onboarding/items";
import {
  changeOnboarding,
  openWhatsNew,
  startTour,
  useOnboarding,
} from "../../modules/onboarding/model";
import {
  minutesText,
  type Tour as PageTour,
} from "../../modules/onboarding/tours";
import { useSearchKeys } from "../../modules/resources/searchKeys";
import type { SearchProps } from "../../modules/resources/useSearch";
import {
  acknowledgeFailed,
  acknowledgeLabel,
  composeTitle,
  useUpdateNotice,
} from "../../modules/settings/Versions";
import { AccessibilityPanel, useAppearance } from "../AccessibilityPanel";
import ErrorBoundary from "../ErrorBoundary";
import NotificationInbox from "../NotificationInbox";
import { Brand } from "../ui";
import WorkspaceSwitcher, { areaIcons } from "../WorkspaceSwitcher";
import type { PluginArea } from "../switcher/areas";
import type { Facts } from "../switcher/signals";
import { HeaderMenu } from "./HeaderMenu";
import { initials } from "./initials";
import { needCount, NeedsList, useNeeds } from "./needs";
import "./header.css";

const loadDialog = () => import("../switcher/WorkspaceDialog");
const WorkspaceDialog = lazy(loadDialog);
const Shortcuts = lazy(() => import("./Shortcuts"));

export type Crumb = { label: string; onClick?: () => void };

export type AppHeaderProps = {
  user: User;
  // Where they are signed in: the tenant, else the instance's name.
  place: string;
  area: WorkspaceArea;
  // The workspaces this person can open.
  available: WorkspaceArea[];
  // The areas plugins bring.
  own: PluginArea[];
  onArea: (a: WorkspaceArea) => void;
  // areaMenu puts the classic workspace menu in place of the switcher's
  // button.
  areaMenu: boolean;
  // The page, or the way to a detail page.
  crumbs: Crumb[];
  // The page whose documentation Help offers.
  helpPage: Page;
  // The pages getting started may name, and the open page's own tour.
  shown: (page: Page) => boolean;
  pageTour?: PageTour;
  facts: Facts;
  search: SearchProps;
  refreshSeconds: number;
  onPage: (p: Page) => void;
  onSettings: (category: string, card?: string) => void;
  onAdd?: () => void;
  // create is the workspace's own Create button, beside the search.
  create?: ReactNode;
  onLogout: () => void;
  // fileShare shows the File Share page's link, for people with a grant.
  fileShare: boolean;
  quickAccess: ReactNode;
  tenant?: ReactNode;
  collapsed: boolean;
  onCollapse: () => void;
  mobile: boolean;
  onMobile: () => void;
  menuButton: Ref<HTMLButtonElement>;
  inert: boolean;
};

/** useHeaderBottom keeps --app-header-bottom, where the header ends in the
 * window. The header scrolls away with the page; the sidebar, which does
 * not, takes the room it leaves. */
function useHeaderBottom(header: HTMLElement | null) {
  useLayoutEffect(() => {
    if (!header) return;
    const root = document.documentElement;
    const measure = () =>
      root.style.setProperty(
        "--app-header-bottom",
        Math.max(0, header.getBoundingClientRect().bottom) + "px",
      );
    measure();
    const size = new ResizeObserver(measure);
    size.observe(header);
    addEventListener("scroll", measure, { passive: true });
    return () => {
      size.disconnect();
      removeEventListener("scroll", measure);
      root.style.removeProperty("--app-header-bottom");
    };
  }, [header]);
}

export default function AppHeader(props: AppHeaderProps) {
  const { user, area, search } = props;
  const admin = user.role === "admin";
  const [header, setHeader] = useState<HTMLElement | null>(null);
  useHeaderBottom(header);
  // The switcher is fetched when first opened, then stays: it keeps the
  // outcome of a command chosen in it. n counts openings; query is a search
  // handed over by another box.
  const [opened, setOpened] = useState<{ n: number; query?: string }>({ n: 0 }),
    [open, setOpen] = useState(false),
    [shortcuts, setShortcuts] = useState(false);
  function show(query?: string) {
    setOpened((o) => ({ n: o.n + 1, query }));
    setOpen(true);
  }
  useSearchKeys((query, toggle) => {
    if (open && toggle) setOpen(false);
    else show(query);
  });
  const needs = useNeeds(search.pages, props.refreshSeconds);
  const here = props.own.find((a) => a.here);
  const Icon = here?.Icon ?? areaIcons[area];
  const title = here?.title ?? areaTitle(area);
  const name = `Workspace area: ${title}`;
  const mac = /Mac|iPhone|iPad/.test(navigator.platform);
  return (
    <header className="app-header" ref={setHeader} inert={props.inert}>
      <div className="head-row">
        <button
          ref={props.menuButton}
          type="button"
          className="head-button head-phone"
          data-tour="menu"
          aria-label="Open navigation"
          aria-expanded={props.mobile}
          aria-controls="app-navigation"
          onClick={props.onMobile}
        >
          <Menu size={20} aria-hidden="true" />
        </button>
        <button
          type="button"
          className="head-button head-collapse"
          aria-label={props.collapsed ? "Expand Sidebar" : "Collapse Sidebar"}
          title={props.collapsed ? "Expand Sidebar" : "Collapse Sidebar"}
          aria-expanded={!props.collapsed}
          aria-controls="app-navigation"
          onClick={props.onCollapse}
        >
          {props.collapsed ? (
            <PanelLeftOpen size={20} aria-hidden="true" />
          ) : (
            <PanelLeftClose size={20} aria-hidden="true" />
          )}
        </button>
        <div className="head-brand">
          <Brand home compact />
        </div>
        {props.areaMenu ? (
          <WorkspaceSwitcher
            area={area}
            available={props.available}
            own={props.own}
            onChange={props.onArea}
          />
        ) : (
          <button
            type="button"
            className="head-area"
            data-tour="workspaces"
            aria-label={name}
            title={name}
            aria-haspopup="dialog"
            aria-expanded={open}
            onPointerEnter={() => void loadDialog().catch(() => {})}
            onClick={() => show()}
          >
            <Icon size={18} aria-hidden="true" />
            <span>{title}</span>
            <Maximize2 size={16} aria-hidden="true" />
          </button>
        )}
        {props.crumbs.length > 0 && (
          <nav className="head-crumbs" aria-label="You Are Here">
            <ol>
              {props.crumbs.map((c, i) => (
                <li key={i}>
                  <ChevronRight size={14} aria-hidden="true" />
                  {c.onClick ? (
                    <button type="button" onClick={c.onClick}>
                      {c.label}
                    </button>
                  ) : (
                    <span aria-current="page">{c.label}</span>
                  )}
                </li>
              ))}
            </ol>
          </nav>
        )}
        <div className="head-find">
          <button
            type="button"
            data-tour="search"
            aria-label="Search or Jump To"
            title="Search or Jump To"
            aria-haspopup="dialog"
            aria-keyshortcuts="Control+K Meta+K /"
            onClick={() => show()}
          >
            <Search size={18} aria-hidden="true" />
            <span>Search or Jump To</span>
            <kbd aria-hidden="true">{mac ? "⌘ K" : "Ctrl K"}</kbd>
          </button>
          {props.create}
        </div>
        <div className="head-actions">
          {props.tenant && <div className="head-tenant">{props.tenant}</div>}
          {admin && props.onAdd && (
            <button
              type="button"
              className="head-button head-add"
              title="Add Environment"
              onClick={props.onAdd}
            >
              <Plus size={18} aria-hidden="true" />
              <span>Add Environment</span>
            </button>
          )}
          <div className="head-quick">{props.quickAccess}</div>
          <ExecutionsButton
            title="Running Now"
            onAll={() => props.onPage("Executions")}
          />
          <div className="head-bell">
            <NotificationInbox
              refreshSeconds={props.refreshSeconds}
              canEvents={user.role !== "viewer"}
              onAlerts={() => props.onPage("Alerts")}
              onSettings={() => props.onPage("My notifications")}
              onEvents={() => props.onPage("Notification events")}
              needs={{
                count: needCount(needs),
                more: needs.moreIncidents,
                list: (close) => (
                  <NeedsList
                    needs={needs}
                    user={user}
                    notifications={false}
                    onLeave={close}
                    onPage={props.onPage}
                  />
                ),
              }}
            />
          </div>
          {admin ? (
            <AdminHelp {...props} onShortcuts={() => setShortcuts(true)} />
          ) : (
            <HelpMenu {...props} onShortcuts={() => setShortcuts(true)} />
          )}
          <AccountMenu {...props} onShortcuts={() => setShortcuts(true)} />
        </div>
      </div>
      {opened.n > 0 && (
        <div className="head-dialogs">
          <ErrorBoundary label="Workspace switcher" resetKey={"" + opened.n}>
            <Suspense fallback={null}>
              <WorkspaceDialog
                area={area}
                available={props.available}
                own={props.own}
                onArea={props.onArea}
                user={user}
                place={props.place}
                facts={props.facts}
                search={search}
                needs={needs}
                onPage={props.onPage}
                onAccount={() => props.onSettings("account")}
                onAccessibility={() => props.onSettings("account", "reading")}
                onLogout={props.onLogout}
                open={open}
                opened={opened}
                onClose={() => setOpen(false)}
              />
            </Suspense>
          </ErrorBoundary>
        </div>
      )}
      <Suspense fallback={null}>
        {shortcuts && <Shortcuts onClose={() => setShortcuts(false)} />}
      </Suspense>
    </header>
  );
}

type MenuProps = AppHeaderProps & {
  onShortcuts: () => void;
};

function Item({
  icon: Icon,
  label,
  sub,
  onClick,
  pressed,
}: {
  icon: LucideIcon;
  label: string;
  sub?: string;
  onClick: () => void;
  pressed?: boolean;
}) {
  return (
    <button type="button" aria-pressed={pressed} onClick={onClick}>
      <Icon size={18} aria-hidden="true" />
      <span>
        {label}
        {sub && <small>{sub}</small>}
      </span>
    </button>
  );
}

// pageHelp opens the documentation of a page. Its catalogue comes with the
// Wiki, which is about to open anyway.
async function pageHelp(page: Page) {
  const slug = await import("../../modules/wiki/catalog").then(
    (m) => m.docForPage(page)?.slug,
    () => undefined,
  );
  location.hash = wikiHash(slug);
}

// HelpItems lists getting started (docs/ONBOARDING.md) when Core keeps it for
// this person, then the reference. The app's tour plays either way.
function HelpItems({
  helpPage,
  shown,
  pageTour,
  onShortcuts,
  close,
}: Pick<MenuProps, "helpPage" | "shown" | "pageTour" | "onShortcuts"> & {
  close: () => void;
}) {
  const [look, choose] = useAppearance();
  const started = useOnboarding();
  const { finished, total } = progressOf(useSteps(shown));
  return (
    <>
      {started && (
        <>
          <Item
            icon={Sparkles}
            label="What's New"
            sub={started.news ? "New" : undefined}
            onClick={() => {
              close();
              openWhatsNew();
            }}
          />
          <Item
            icon={Hand}
            label="Welcome Page"
            onClick={() => {
              close();
              location.hash = pageHash("Welcome");
            }}
          />
          {total > 0 && (
            <Item
              icon={ListChecks}
              label="Setup Checklist"
              sub={`${finished} of ${total} done`}
              onClick={() => {
                close();
                if (started.checklist.dismissed)
                  void changeOnboarding({ checklistDismissed: false }).catch(
                    () => {},
                  );
                location.hash = pageHash("Welcome");
              }}
            />
          )}
        </>
      )}
      <a className="menu-link" href={wikiHash()} onClick={close}>
        <BookOpen size={18} aria-hidden="true" />
        <span>Docs and Wiki</span>
      </a>
      <Item
        icon={Star}
        label="Quick Access"
        sub="Your favourite pages"
        onClick={() => {
          close();
          // It opens its own panel from its button in the header.
          document
            .querySelector<HTMLElement>(".app-header .qa-button")
            ?.click();
        }}
      />
      <Item
        icon={FileQuestion}
        label="Help for This Page"
        onClick={() => {
          close();
          void pageHelp(helpPage);
        }}
      />
      <Item
        icon={CircleHelp}
        label="Show Explanations"
        sub={look.help ? "On: beside the items on every page" : "Off"}
        pressed={look.help}
        onClick={() => choose({ help: !look.help })}
      />
      <Item
        icon={Compass}
        label="Take the Tour"
        onClick={() => {
          close();
          startTour();
        }}
      />
      {started && pageTour && (
        <Item
          icon={Footprints}
          label="Tour of This Page"
          sub={`${pageTour.place ?? pageTitle(pageTour.page!)} · ${minutesText(pageTour)}`}
          onClick={() => {
            close();
            startTour(pageTour.id);
          }}
        />
      )}
      <Item
        icon={Keyboard}
        label="Keyboard Shortcuts"
        onClick={() => {
          close();
          onShortcuts();
        }}
      />
    </>
  );
}

function HelpMenu({
  children,
  dot = false,
  ...props
}: MenuProps & {
  children?: (close: () => void) => ReactNode;
  // dot marks that What's New has something.
  dot?: boolean;
}) {
  return (
    <div className="head-help" data-tour="help">
      <HeaderMenu
        label={dot ? "Help, with an update to see" : "Help"}
        button={
          <>
            <CircleHelp size={20} aria-hidden="true" />
            {dot && <span className="head-dot" aria-hidden="true" />}
          </>
        }
      >
        {(close) => (
          <>
            {children?.(close)}
            <HelpItems {...props} close={close} />
          </>
        )}
      </HeaderMenu>
    </div>
  );
}

// ComposeNotice is the notice that the Compose file lacks the cache
// service: an icon that stays in the header until the file has it, or the
// administrator puts it away for a week.
function ComposeNotice({
  onOpen,
  onAcknowledge,
  failed,
}: {
  onOpen: () => void;
  onAcknowledge: () => void;
  failed: boolean;
}) {
  return (
    <HeaderMenu
      label={composeTitle}
      className="head-compose"
      button={
        <>
          <FileWarning size={20} aria-hidden="true" />
          <span className="head-dot" aria-hidden="true" />
        </>
      }
    >
      {(close) => (
        <>
          <div className="head-identity">
            <strong>{composeTitle}</strong>
            <small>
              Core needs Valkey, and your Compose file does not have it yet. Add
              it before the next docker compose up, or Core does not start.
            </small>
          </div>
          <Item
            icon={FileWarning}
            label="See What to Add"
            onClick={() => {
              close();
              onOpen();
            }}
          />
          <Item
            icon={CalendarClock}
            label={acknowledgeLabel}
            sub="For you, in every browser"
            onClick={onAcknowledge}
          />
          {failed && (
            <p className="error-text" role="alert">
              {acknowledgeFailed}
            </p>
          )}
        </>
      )}
    </HeaderMenu>
  );
}

// AdminHelp adds the version and update page, with the notice that the
// classic header shows on its own. It is What's New where Core has no news
// of its own (HelpItems).
function AdminHelp(props: MenuProps) {
  const started = useOnboarding();
  const { notice, compose } = useUpdateNotice(() =>
    props.onSettings("platform", "versions"),
  );
  return (
    <>
      {compose && (
        <ComposeNotice
          onOpen={compose.open}
          onAcknowledge={compose.acknowledge}
          failed={compose.failed}
        />
      )}
      <HelpMenu {...props} dot={!!notice}>
        {(close) => (
          <div className="head-news">
            <Item
              icon={notice ? ArrowUpCircle : Sparkles}
              label={started ? "Version and Updates" : "What's New"}
              sub={notice?.label ?? "Your version and its release notes"}
              onClick={() => {
                close();
                if (notice) notice.open();
                else props.onSettings("platform", "versions");
              }}
            />
            {notice?.dismiss && (
              <button
                type="button"
                className="head-dismiss"
                onClick={notice.dismiss}
              >
                Dismiss Update Notice
              </button>
            )}
          </div>
        )}
      </HelpMenu>
    </>
  );
}

function AccountMenu(props: MenuProps) {
  const { user } = props;
  const { theme } = useTheme();
  const dark = theme === "dark";
  const name = user.displayName || user.username;
  const [error, setError] = useState("");
  const started = useOnboarding();
  const host = useRef<HTMLDivElement>(null);
  const [reading, setReading] = useState(false);
  return (
    <div data-tour="account" ref={host}>
      <HeaderMenu
        label={`Account: ${name}`}
        className="head-account"
        button={
          <>
            <span className="head-avatar" aria-hidden="true">
              {initials(name)}
            </span>
            <ChevronDown size={16} aria-hidden="true" />
          </>
        }
      >
        {(close) => {
          const then = (f: () => void) => () => {
            close();
            f();
          };
          return (
            <>
              <div className="head-identity">
                <strong>{name}</strong>
                <small>
                  {[
                    user.displayName && user.username,
                    titleCase(user.role),
                    props.place,
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </small>
              </div>
              {/* What a narrow bar has no room for (header.css). */}
              <div className="head-narrow">
                {props.tenant}
                {user.role === "admin" && props.onAdd && (
                  <Item
                    icon={Plus}
                    label="Add Environment"
                    onClick={then(props.onAdd)}
                  />
                )}
                {user.role === "admin" && (
                  <Item
                    icon={Sparkles}
                    label={started ? "Version and Updates" : "What's New"}
                    onClick={then(() =>
                      props.onSettings("platform", "versions"),
                    )}
                  />
                )}
                <HelpItems {...props} close={close} />
                <hr />
              </div>
              <Item
                icon={UserRound}
                label="Account Settings"
                onClick={then(() => props.onSettings("account"))}
              />
              <Item
                icon={ShieldCheck}
                label="Sign-In and Security"
                onClick={then(() => props.onSettings("account", "sign-in"))}
              />
              <Item
                icon={PersonStanding}
                label="Accessibility"
                onClick={then(() => setReading(true))}
              />
              <Item
                icon={dark ? Sun : Moon}
                label={dark ? "Use Light Theme" : "Use Dark Theme"}
                onClick={() =>
                  saveAppearance({
                    ...appearance(),
                    theme: dark ? "light" : "dark",
                  })
                }
              />
              {props.fileShare && (
                <Item
                  icon={FolderOpen}
                  label="File Share"
                  onClick={() => location.assign("/files/")}
                />
              )}
              <hr />
              <Item
                icon={History}
                label="Use Classic Header"
                sub={error || "Brings back the old header and workspace menu"}
                onClick={() => {
                  setError("");
                  saveSwitcher("classic").catch(() =>
                    setError("Could not be saved. Try again."),
                  );
                }}
              />
              <hr />
              <Item
                icon={LogOut}
                label="Sign Out"
                onClick={then(props.onLogout)}
              />
            </>
          );
        }}
      </HeaderMenu>
      {reading && (
        <AccessibilityPanel
          floating
          anchor={host}
          onClose={(back) => {
            setReading(false);
            if (back) host.current?.querySelector("button")?.focus();
          }}
          onMore={() => props.onSettings("account", "reading")}
        />
      )}
    </div>
  );
}
