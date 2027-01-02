// WorkspaceDialog is the workspace switcher's window: nearly the whole
// screen, with the page blurred around it. Nothing typed, it shows where the
// person was, their pinned workspaces and every workspace they can open, in
// groups; typing searches everything (useSearch.tsx, the palette's own
// search). Beside them: what needs the person, what is running, and where to
// learn more. It lists only what the person may see: App gives it the
// workspaces and pages after rights, Sections and the edition.
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import {
  BookOpen,
  BookText,
  LogOut,
  Moon,
  Pin,
  Settings,
  Sun,
  PersonStanding,
  UserRound,
  X,
  type LucideIcon,
} from "lucide-react";
import type { User } from "../../lib/api";
import { shownVisits } from "../../lib/recent";
import { setPinnedAreas, useSectionView } from "../../lib/sections";
import { appearance, saveAppearance, useTheme } from "../../lib/theme";
import { wikiHash } from "../../lib/wiki";
import {
  areaIds,
  areaTitle,
  titleCase,
  type Page,
  type WorkspaceArea,
} from "../../lib/workspaces";
import { RunningList, useExecutions } from "../../modules/jobs/RunningList";
import {
  SearchHints,
  useSearch,
  type SearchProps,
} from "../../modules/resources/useSearch";
import { NeedsList, type NeedsYou } from "../header/needs";
import { initials } from "../header/initials";
import { AccessibilityPanel } from "../AccessibilityPanel";
import { PanelRow } from "../PanelRow";
import { Status } from "../workspace";
import { areaIcons } from "../WorkspaceSwitcher";
import {
  areaLines,
  columnsFor,
  matchAreas,
  nextStop,
  shownGroups,
  togglePin,
  type PluginArea,
} from "./areas";
import { factSignals, useSignals, type Facts, type Signal } from "./signals";
import "./switcher.css";

export type WorkspaceDialogProps = {
  area: WorkspaceArea;
  // The workspaces this person can open.
  available: WorkspaceArea[];
  // The areas plugins bring.
  own: PluginArea[];
  onArea: (a: WorkspaceArea) => void;
  user: User;
  // Where they are signed in: the tenant, else the instance's name.
  place: string;
  facts: Facts;
  search: SearchProps;
  needs: NeedsYou;
  onPage: (p: Page) => void;
  onAccount: () => void;
  // The full account settings, at Appearance & Reading.
  onAccessibility: () => void;
  onLogout: () => void;
  open: boolean;
  // opened says which opening this is, and the search handed over with it.
  opened: { n: number; query?: string };
  onClose: () => void;
};

export default function WorkspaceDialog(props: WorkspaceDialogProps) {
  const { available, own, onArea, user, place, open, opened, onClose, needs } =
    props;
  // In a plugin's own area, none of the others is where they are.
  const area = own.some((a) => a.here) ? undefined : props.area;
  const pages = props.search.pages;
  const dialog = useRef<HTMLDialogElement>(null),
    left = useRef<HTMLDivElement>(null);
  // Leaving first closes the window, so the page it opens is in front.
  const leave = (go: () => void) => {
    onClose();
    go();
  };
  const extra = useCallback(
    (mode: string, term: string) => {
      const found =
        mode === "all" || mode === "pages" ? matchAreas(term, available) : [];
      const words = term.toLowerCase().split(/\s+/).filter(Boolean),
        plugins =
          words.length && (mode === "all" || mode === "pages")
            ? own.filter((a) =>
                words.every((w) =>
                  (a.title + " " + a.line).toLowerCase().includes(w),
                ),
              )
            : [];
      return found.length || plugins.length
        ? [
            {
              label: "Workspaces",
              options: [
                ...found.map((a) => {
                  const Icon = areaIcons[a];
                  return {
                    key: "area-" + areaIds[a],
                    label: areaTitle(a),
                    sub: areaLines[a],
                    glyph: <Icon size={16} aria-hidden="true" />,
                    choose: () => leave(() => onArea(a)),
                  };
                }),
                ...plugins.map((a) => ({
                  key: "area-plugin-" + a.id,
                  label: a.title,
                  sub: a.line,
                  glyph: <a.Icon size={16} aria-hidden="true" />,
                  choose: () => leave(a.open),
                })),
              ],
            },
          ]
        : [];
    },
    // The rest are this render's own functions.
    [available.join("|"), own.map((a) => a.id + a.title).join("|")],
  );
  const search = useSearch({
    ...props.search,
    open,
    onClose,
    extra,
    placeholder: "Search workspaces, pages, servers and docs",
    listEmpty: false,
  });
  // Nothing typed: the workspaces, in place of results.
  const browsing = !search.query.trim() && !search.actionsOf;

  useLayoutEffect(() => {
    const d = dialog.current;
    if (!d) return;
    if (open && !d.open) d.showModal();
    // Closing gives the focus back to what had it before.
    else if (!open && d.open) d.close();
  }, [open]);
  useEffect(() => {
    if (!open) return;
    search.setQuery(opened.query ?? "");
    search.input.current?.focus();
  }, [open, opened.n]);

  const { on: watched, running } = useExecutions();
  const signals = {
    ...useSignals(
      open,
      user.id + "@" + place,
      user.role === "admin",
      available,
    ),
    ...factSignals({
      ...props.facts,
      running: watched ? running.length : undefined,
      waiting: needs.waiting?.length,
    }),
  };
  const view = useSectionView();
  const pinned = view.pinnedAreas ?? [];

  const stops = () => [
    ...(left.current?.querySelectorAll<HTMLElement>("[data-stop]") ?? []),
  ];
  function onKeyDown(e: KeyboardEvent) {
    const typing = e.target === search.input.current;
    if (e.key === "Escape") {
      // One step back at a time: a result's actions, the search, the window.
      e.preventDefault();
      e.stopPropagation();
      if (search.actionsOf) search.leaveActions();
      else if (search.query) {
        search.setQuery("");
        search.input.current?.focus();
      } else onClose();
      return;
    }
    if (!browsing || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    const list = stops(),
      from = typing ? -1 : list.indexOf(e.target as HTMLElement);
    if (from < 0 && !typing) return;
    const moves = typing
      ? ["ArrowDown", "ArrowUp"]
      : ["ArrowDown", "ArrowUp", "ArrowLeft", "ArrowRight", "Home", "End"];
    if (typing && e.key === "Enter") return e.stopPropagation();
    if (!moves.includes(e.key) || !list.length) return;
    e.preventDefault();
    e.stopPropagation();
    const to = nextStop(
      list.map((x) => x.getBoundingClientRect()),
      from,
      e.key,
    );
    (to < 0 ? search.input.current : list[to])?.focus();
  }

  const visits = open
    ? shownVisits(user.id)
        .filter((v) => "#" + v.hash !== location.hash)
        .slice(0, 5)
    : [];
  return (
    <>
      <dialog
        ref={dialog}
        className="area-dialog"
        aria-labelledby="area-dialog-title"
        onKeyDownCapture={onKeyDown}
        onCancel={(e) => {
          e.preventDefault();
          onClose();
        }}
        // The event comes after the window has closed; by then a key may have
        // opened it again.
        onClose={(e) => {
          if (!e.currentTarget.open) onClose();
        }}
        onMouseDown={(e) => {
          // The blurred page around the window closes it.
          if (e.target === dialog.current) onClose();
        }}
      >
        <div className="area-sheet">
          <header className="area-top">
            <h2 id="area-dialog-title">Where To?</h2>
            <div className="area-search">{search.bar}</div>
            <button
              type="button"
              className="icon-button"
              aria-label="Close"
              title="Close"
              onClick={onClose}
            >
              <X size={20} aria-hidden="true" />
            </button>
          </header>
          {/* The search's results stay in the page while hidden, for the
              box that names them. */}
          <div className="area-results" hidden={browsing}>
            {search.results}
          </div>
          <div className="area-body" hidden={!browsing}>
            <div className="area-main" ref={left}>
              {visits.length > 0 && (
                <section className="area-recent" aria-label="Jump Back In">
                  <h3>Jump Back In</h3>
                  {visits.map((v) => (
                    <a
                      key={v.hash}
                      data-stop
                      className="menu-link"
                      href={"#" + v.hash}
                      onClick={onClose}
                    >
                      {v.title} <small>{v.context || titleCase(v.kind)}</small>
                    </a>
                  ))}
                </section>
              )}
              <nav aria-label="Workspace areas">
                {shownGroups(available, pinned).map((g) => (
                  <section key={g.title} className="area-group">
                    <h3>
                      {g.title} <span>{g.about}</span>
                    </h3>
                    <div
                      className="area-tiles"
                      style={
                        {
                          "--of-2": columnsFor(g.areas.length, 2),
                          "--of-3": columnsFor(g.areas.length, 3),
                          "--of-4": columnsFor(g.areas.length, 4),
                        } as CSSProperties
                      }
                    >
                      {g.areas.map((a) => (
                        <Tile
                          key={a}
                          Icon={areaIcons[a]}
                          title={areaTitle(a)}
                          line={areaLines[a]}
                          here={a === area}
                          signal={signals[a]}
                          pinned={pinned.includes(areaIds[a])}
                          onOpen={() => leave(() => onArea(a))}
                          onPin={() => {
                            setPinnedAreas(togglePin(pinned, a));
                            // Unpinning in Pinned takes the button away.
                            if (g.title === "Pinned")
                              search.input.current?.focus();
                          }}
                        />
                      ))}
                    </div>
                  </section>
                ))}
                {own.length > 0 && (
                  <section className="area-group">
                    <h3>
                      Products <span>From your plugins</span>
                    </h3>
                    <div
                      className="area-tiles"
                      style={
                        {
                          "--of-2": columnsFor(own.length, 2),
                          "--of-3": columnsFor(own.length, 3),
                          "--of-4": columnsFor(own.length, 4),
                        } as CSSProperties
                      }
                    >
                      {own.map((a) => (
                        <Tile
                          key={a.id}
                          Icon={a.Icon}
                          title={a.title}
                          line={a.line}
                          here={a.here}
                          onOpen={() => leave(a.open)}
                        />
                      ))}
                    </div>
                  </section>
                )}
              </nav>
            </div>
            <aside className="area-side" aria-label="Right Now">
              <section>
                <h3>
                  Needs You
                  {pages.includes("Alerts") && (
                    <LinkButton
                      onClick={() => leave(() => props.onPage("Alerts"))}
                    >
                      All Alerts
                    </LinkButton>
                  )}
                </h3>
                <NeedsList
                  needs={needs}
                  user={user}
                  onLeave={onClose}
                  onPage={props.onPage}
                />
              </section>
              {watched && (
                <section className="area-running">
                  <RunningList
                    heading="h3"
                    title="Running Now"
                    onOpen={onClose}
                  />
                  {pages.includes("Executions") && (
                    <LinkButton
                      onClick={() => leave(() => props.onPage("Executions"))}
                    >
                      All Executions
                    </LinkButton>
                  )}
                </section>
              )}
              <section>
                <h3>Learn</h3>
                <ul className="need-list">
                  {available.includes("Docs") && (
                    <li>
                      <button
                        type="button"
                        onClick={() => leave(() => onArea("Docs"))}
                      >
                        <PanelRow
                          icon={<BookText size={18} aria-hidden="true" />}
                          title="Docs"
                          meta="Your team's pages"
                        />
                      </button>
                    </li>
                  )}
                  <li>
                    <a
                      className="menu-link"
                      href={wikiHash()}
                      onClick={onClose}
                    >
                      <PanelRow
                        icon={<BookOpen size={18} aria-hidden="true" />}
                        title="Wiki"
                        meta="How WeManageIt works"
                      />
                    </a>
                  </li>
                </ul>
              </section>
            </aside>
          </div>
          {browsing ? (
            <Foot {...props} leave={leave} id={search.id} />
          ) : (
            <SearchHints id={search.id} back={!!search.actionsOf} />
          )}
        </div>
      </dialog>
      {search.extras}
    </>
  );
}

function LinkButton({
  onClick,
  children,
}: {
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button type="button" className="area-link" onClick={onClick}>
      {children}
    </button>
  );
}

function Tile({
  Icon,
  title,
  line,
  here,
  signal,
  pinned = false,
  onOpen,
  onPin,
}: {
  Icon: LucideIcon;
  title: string;
  line: string;
  here: boolean;
  signal?: Signal;
  pinned?: boolean;
  onOpen: () => void;
  // Without it, the tile cannot be pinned.
  onPin?: () => void;
}) {
  const pin = `${pinned ? "Unpin" : "Pin"} ${title}`;
  return (
    <div className="area-cell">
      <button
        type="button"
        className="area-tile"
        data-stop
        aria-current={here ? "true" : undefined}
        onClick={onOpen}
      >
        <span className="area-glyph">
          <Icon size={20} aria-hidden="true" />
        </span>
        <span className="area-text">
          <strong>
            {title} {here && <em>You Are Here</em>}
          </strong>
          <small>{line}</small>
          {signal &&
            (signal.tone === "quiet" ? (
              <span className="area-signal">{signal.text}</span>
            ) : (
              <Status tone={signal.tone}>{signal.text}</Status>
            ))}
        </span>
      </button>
      {onPin && (
        <button
          type="button"
          className="area-pin"
          aria-pressed={pinned}
          aria-label={pin}
          title={pin}
          onClick={onPin}
        >
          <Pin size={16} aria-hidden="true" />
        </button>
      )}
    </div>
  );
}

function Foot({
  user,
  place,
  leave,
  onPage,
  onAccount,
  onAccessibility,
  onLogout,
  open,
  id,
}: WorkspaceDialogProps & { leave: (go: () => void) => void; id: string }) {
  const { theme } = useTheme();
  const name = user.displayName || user.username;
  const dark = theme === "dark";
  const button = useRef<HTMLButtonElement>(null);
  const [reading, setReading] = useState(false);
  // Closing the switcher closes the settings with it.
  useEffect(() => {
    if (!open) setReading(false);
  }, [open]);
  return (
    <>
      <footer className="area-foot">
        <button
          type="button"
          className="area-me"
          title="Account Settings"
          onClick={() => leave(onAccount)}
        >
          <span className="area-avatar" aria-hidden="true">
            {initials(name)}
          </span>
          <span>
            <strong>{name}</strong>
            <small>
              {[titleCase(user.role), place].filter(Boolean).join(" · ")}
            </small>
          </span>
        </button>
        <button type="button" onClick={() => leave(onAccount)}>
          <UserRound size={18} aria-hidden="true" />
          <span>Account</span>
        </button>
        <button
          ref={button}
          type="button"
          aria-haspopup="dialog"
          aria-expanded={reading}
          onClick={() => setReading(!reading)}
        >
          <PersonStanding size={18} aria-hidden="true" />
          <span>Accessibility</span>
        </button>
        <button
          type="button"
          onClick={() =>
            saveAppearance({ ...appearance(), theme: dark ? "light" : "dark" })
          }
        >
          {dark ? (
            <Sun size={18} aria-hidden="true" />
          ) : (
            <Moon size={18} aria-hidden="true" />
          )}
          <span>{dark ? "Use Light Theme" : "Use Dark Theme"}</span>
        </button>
        <button type="button" onClick={() => leave(() => onPage("Settings"))}>
          <Settings size={18} aria-hidden="true" />
          <span>Settings</span>
        </button>
        <p className="area-hints" id={id + "-hints"}>
          <span>
            <kbd>↑</kbd>
            <kbd>↓</kbd> Move
          </span>
          <span>
            <kbd>Enter</kbd> Open
          </span>
          <span>
            <kbd>Esc</kbd> Close
          </span>
        </p>
        <button type="button" onClick={() => leave(onLogout)}>
          <LogOut size={18} aria-hidden="true" />
          <span>Sign Out</span>
        </button>
      </footer>
      {reading && (
        <AccessibilityPanel
          floating
          toggles
          anchor={button}
          onClose={(back) => {
            setReading(false);
            if (back) button.current?.focus();
          }}
          onMore={() => leave(onAccessibility)}
        />
      )}
    </>
  );
}
