// NavMap is the sidebar's map: every workspace this person can open, each a
// group that opens to its pages, with a box that filters them all. It stands
// under the current workspace's own pages on every page of the app. Tab
// walks it; in the box, Down goes to the first page found, Enter opens it
// and Escape clears the box. Its heading folds it away, remembered in this
// browser.
import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { ChevronRight, type LucideIcon } from "lucide-react";
import {
  filterMap,
  keepMapHidden,
  keepOpenGroups,
  mapHidden,
  openGroups,
  type MapGroup,
  type MapPage,
} from "../lib/navmap";
import "./nav-map.css";

export type NavMapPage = MapPage & {
  icon: LucideIcon;
  current: boolean;
  open: () => void;
};
export type NavMapGroup = MapGroup<NavMapPage> & {
  icon: LucideIcon;
  // here: its pages are listed above the map already, so the map lists them
  // only while filtering.
  here: boolean;
};

export default function NavMap({ groups }: { groups: NavMapGroup[] }) {
  const [filter, setFilter] = useState(""),
    [open, setOpen] = useState(openGroups),
    [hidden, setHidden] = useState(mapHidden);
  const host = useRef<HTMLElement>(null);
  const filtering = filter.trim() !== "";
  const shown = useMemo(
    () =>
      filterMap<NavMapPage, NavMapGroup>(groups, filter).filter(
        (g) => filtering || !g.here,
      ),
    [groups, filter, filtering],
  );
  const found = shown.reduce((n, g) => n + g.pages.length, 0);
  // Filtering shortens the list, which would leave the box at the sidebar's
  // foot and what it found below the window: the box goes to the top.
  useLayoutEffect(() => {
    const map = host.current?.parentElement;
    if (!filtering || !map) return;
    let box = map.parentElement;
    while (box && !/auto|scroll/.test(getComputedStyle(box).overflowY))
      box = box.parentElement;
    if (box && box !== document.documentElement && box !== document.body)
      box.scrollTop +=
        map.getBoundingClientRect().top - box.getBoundingClientRect().top;
  }, [filtering, filter]);
  if (!groups.length) return null;
  function toggle(key: string, on: boolean) {
    // Groups a filter opened close again with it.
    if (filtering || open.includes(key) === on) return;
    const next = on ? [...open, key] : open.filter((k) => k !== key);
    setOpen(next);
    keepOpenGroups(next);
  }
  return (
    <div className={"nav-map" + (filtering ? " nav-map-filtering" : "")}>
      <button
        type="button"
        className="nav-map-heading"
        id="nav-map-label"
        aria-expanded={!hidden}
        title={hidden ? "Show All Workspaces" : "Hide All Workspaces"}
        onClick={() => {
          setHidden(!hidden);
          keepMapHidden(!hidden);
          setFilter("");
        }}
      >
        <span>All Workspaces</span>
        <ChevronRight
          className="nav-map-chevron"
          size={16}
          aria-hidden="true"
        />
      </button>
      {!hidden && (
        <>
          <input
            type="search"
            className="nav-map-filter"
            aria-label="Filter Pages"
            placeholder="Filter pages"
            autoComplete="off"
            spellCheck={false}
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape" && filter) {
                // The first Escape clears the box; the next closes the drawer.
                e.preventDefault();
                e.stopPropagation();
                setFilter("");
              } else if (e.key === "Enter" && filtering && found) {
                e.preventDefault();
                shown[0].pages[0].open();
                setFilter("");
              } else if (e.key === "ArrowDown") {
                const first = host.current?.querySelector<HTMLElement>(
                  filtering ? "button" : "summary",
                );
                if (!first) return;
                e.preventDefault();
                first.focus();
              }
            }}
          />
          <span className="sr-only" role="status">
            {filtering &&
              (found
                ? `${found} ${found === 1 ? "page" : "pages"} found`
                : "No pages found")}
          </span>
          <nav ref={host} aria-labelledby="nav-map-label">
            {shown.map((g) => {
              const Icon = g.icon;
              return (
                <details
                  key={g.key}
                  open={filtering || open.includes(g.key)}
                  onToggle={(e) => toggle(g.key, e.currentTarget.open)}
                >
                  <summary>
                    <Icon size={19} aria-hidden="true" />
                    <span className="nav-map-title">{g.title}</span>
                    <ChevronRight
                      className="nav-map-chevron"
                      size={16}
                      aria-hidden="true"
                    />
                  </summary>
                  {(filtering || open.includes(g.key)) &&
                    g.pages.map((p) => {
                      const PageIcon = p.icon;
                      return (
                        <button
                          key={p.key}
                          type="button"
                          aria-current={p.current ? "page" : undefined}
                          className={p.current ? "active" : ""}
                          onClick={() => {
                            p.open();
                            setFilter("");
                          }}
                        >
                          <PageIcon size={17} aria-hidden="true" />
                          <span>{p.title}</span>
                        </button>
                      );
                    })}
                </details>
              );
            })}
            {!shown.length && filtering && (
              <p className="nav-map-none">No page has that name.</p>
            )}
          </nav>
        </>
      )}
    </div>
  );
}
