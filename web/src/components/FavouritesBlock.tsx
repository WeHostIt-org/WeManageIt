// The Favourites block at the top of a workspace's sidebar
// (docs/QUICK-ACCESS.md): that workspace's Quick Access entries, in the
// person's order, above the normal page list, which keeps every page in its
// place. It is not drawn when the workspace has none. In the collapsed rail
// each entry is an icon whose name is its tooltip and its accessible name;
// on a phone it sits at the top of the navigation drawer. An entry that no
// longer opens says "Unavailable" in words and offers Remove.
import { useRef, useState, type ComponentType } from "react";
import { Pin, Star, X } from "lucide-react";
import { message } from "../lib/api";
import {
  areaFavourites,
  entryHref,
  entryKind,
  entryTitle,
  openHref,
  pageOfKey,
  removeEntry,
  useQuickAccess,
  type QuickAccessEntry,
} from "../lib/quickaccess";
import { offeredPages, useSectionView } from "../lib/sections";
import { navTitle, type Page, type WorkspaceArea } from "../lib/workspaces";

type Icon = ComponentType<{ size?: number; "aria-hidden"?: boolean }>;

export default function FavouritesBlock({
  area,
  collapsed,
  iconOf,
  isCurrent,
}: {
  area: WorkspaceArea;
  collapsed: boolean;
  // iconOf is the page's sidebar icon, as the page list draws it.
  iconOf: (p: Page) => Icon | undefined;
  // isCurrent says whether the entry is the page or view open now.
  isCurrent: (e: QuickAccessEntry) => boolean;
}) {
  const list = useQuickAccess();
  const view = useSectionView();
  const block = useRef<HTMLDivElement>(null);
  const [said, setSaid] = useState("");
  const entries = areaFavourites(list, view, offeredPages(), area);
  if (entries.length === 0) return null;
  async function remove(e: QuickAccessEntry, index: number) {
    // The row goes away: focus moves to the next entry's link, or the
    // previous one, or the page list.
    const rows = block.current?.querySelectorAll<HTMLElement>(".qa-side-open");
    const next = rows?.[index + 1] ?? rows?.[index - 1];
    try {
      await removeEntry(e.id);
      setSaid(`Removed ${entryTitle(e)} from Quick Access`);
      (
        next ??
        document.querySelector<HTMLElement>(
          '.sidebar nav[aria-label="Main navigation"] button',
        )
      )?.focus();
    } catch (err) {
      setSaid(message(err));
    }
  }
  return (
    <div className="qa-side" ref={block}>
      <div className="nav-label qa-side-label" id="qa-side-label">
        <Star size={14} aria-hidden="true" fill="currentColor" />
        Favourites
      </div>
      <nav aria-labelledby="qa-side-label" className="qa-side-nav">
        {entries.map(({ entry: e, available }, index) => {
          const title = entryTitle(e);
          const page = pageOfKey(e.pageKey);
          const href = available ? entryHref(e) : undefined;
          const PageIcon = page ? iconOf(page) : undefined;
          const EntryIcon: Icon =
            e.kind === "view" ? Pin : (PageIcon ?? (Star as Icon));
          const kind = entryKind(e);
          const name = `${title}, ${kind}` + (href ? "" : ", Unavailable");
          const sub =
            e.kind === "page" && e.label && page ? navTitle(page) : undefined;
          return (
            <div
              key={e.id}
              className={"qa-side-entry" + (href ? "" : " unavailable")}
            >
              <button
                type="button"
                className={
                  "qa-side-open" + (href && isCurrent(e) ? " active" : "")
                }
                aria-current={href && isCurrent(e) ? "page" : undefined}
                aria-label={collapsed ? name : undefined}
                aria-disabled={href ? undefined : true}
                title={collapsed ? name : href ? undefined : "Unavailable"}
                onClick={() => href && openHref(href)}
              >
                <span className="qa-side-icon">
                  <EntryIcon size={19} aria-hidden />
                  {!href && (
                    <X className="qa-side-badge" size={11} aria-hidden />
                  )}
                </span>
                <span className="nav-text">
                  {e.kind === "view" && (
                    <span className="sr-only">Pinned View: </span>
                  )}
                  {title}
                  {sub && <small className="qa-side-sub">{sub}</small>}
                  {!href && <small className="qa-side-sub">Unavailable</small>}
                </span>
              </button>
              {!href && !collapsed && (
                <button
                  type="button"
                  className="icon-button qa-side-remove"
                  aria-label={`Remove ${title} from Quick Access`}
                  title="Remove"
                  onClick={() => void remove(e, index)}
                >
                  <X size={15} aria-hidden="true" />
                </button>
              )}
            </div>
          );
        })}
      </nav>
      <p className="sr-only" role="status" aria-live="polite">
        {said}
      </p>
    </div>
  );
}
