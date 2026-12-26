// The Quick Access button in the global header and its menu
// (docs/QUICK-ACCESS.md): the person's favourite pages grouped by
// workspace, a search, their recently opened pages, and per entry open,
// rename, remove and reorder (drag, or the Move Up and Move Down buttons).
// The menu is a dialog: focus starts in the search, Tab stays inside,
// Escape closes it and returns focus to the button.
import {
  useEffect,
  useId,
  useRef,
  useState,
  type DragEvent,
  type FormEvent,
} from "react";
import {
  ArrowDown,
  ArrowUp,
  Clock,
  GripVertical,
  Pencil,
  Pin,
  Star,
  X,
} from "lucide-react";
import { message } from "../lib/api";
import { focusTrigger } from "./headerFit";
import {
  entryHref,
  entryTitle,
  groupEntries,
  isView,
  pageOfKey,
  placeAt,
  removeEntry,
  renameEntry,
  reorder,
  saveOrder,
  useQuickAccess,
  type QuickAccessEntry,
  type QuickAccessGroup,
  type QuickAccessList,
} from "../lib/quickaccess";
import { shownVisits, type Visit } from "../lib/recent";
import {
  offeredPages,
  useSectionView,
  type SectionView,
} from "../lib/sections";
import { pageTitle } from "../lib/workspaces";
import { keepTabWithin } from "./ConfirmDialog";

/** EntryMark marks a pinned view with a pin icon and, for screen readers,
 * the words "Pinned View", so its kind never rests on the icon alone. */
function EntryMark({ entry }: { entry: QuickAccessEntry }) {
  if (!isView(entry)) return null;
  return (
    <>
      <Pin className="qa-pin" size={14} aria-hidden="true" />
      <span className="sr-only">Pinned View: </span>
    </>
  );
}

export default function QuickAccessMenu({ userId }: { userId: string }) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const panelId = useId();
  const list = useQuickAccess();
  const view = useSectionView();
  const close = (refocus = true) => {
    setOpen(false);
    // The button may be in the More menu on a narrow screen.
    if (refocus) focusTrigger(button.current);
  };
  useEffect(() => {
    if (!open) return;
    const outside = (e: PointerEvent) => {
      const target = e.target as Node;
      if (!panel.current?.contains(target) && !button.current?.contains(target))
        setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [open]);
  const groups = groupEntries(list, view, offeredPages());
  return (
    <div className="qa-anchor">
      <button
        ref={button}
        type="button"
        className="header-toggle qa-button"
        data-tour="quick-access"
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-controls={open ? panelId : undefined}
        title="Quick Access: your favourite pages"
        onClick={() => setOpen(!open)}
      >
        <Star size={20} aria-hidden="true" />
        <span>Quick Access</span>
      </button>
      {open && (
        <QuickAccessPanel
          id={panelId}
          panelRef={panel}
          list={list}
          groups={groups}
          recent={shownVisits(userId).slice(0, list.recent)}
          view={view}
          onClose={close}
        />
      )}
    </div>
  );
}

type PanelProps = {
  id: string;
  panelRef: React.RefObject<HTMLDivElement | null>;
  list: QuickAccessList;
  groups: QuickAccessGroup[];
  recent: Visit[];
  view: SectionView;
  onClose: (refocus?: boolean) => void;
};

/** QuickAccessPanel is the menu's content. */
export function QuickAccessPanel({
  id,
  panelRef,
  list,
  groups: all,
  recent,
  view,
  onClose,
}: PanelProps) {
  const titleId = useId();
  const search = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState(""),
    [renaming, setRenaming] = useState<string | null>(null),
    [draft, setDraft] = useState(""),
    [said, setSaid] = useState(""),
    [dragging, setDragging] = useState<string | null>(null),
    [refocus, setRefocus] = useState<{ id: string; action: string } | null>(
      null,
    );
  const groups = query ? groupEntries(list, view, offeredPages(), query) : all;
  const q = query.trim().toLowerCase();
  const visits = recent.filter(
    (v) => !q || (v.title + " " + (v.kind ?? "")).toLowerCase().includes(q),
  );
  const total = all.reduce((n, g) => n + g.entries.length, 0);
  // Focus starts in the search, or on Close when there is nothing to search.
  const focusStart = () =>
    (
      search.current ?? panelRef.current?.querySelector<HTMLElement>("button")
    )?.focus();
  useEffect(focusStart, []);
  // After a move or a rename, focus returns to the control the person used
  // on the same entry, wherever the entry now is.
  useEffect(() => {
    if (!refocus) return;
    const row = panelRef.current?.querySelector<HTMLElement>(
      `[data-qa-id="${CSS.escape(refocus.id)}"]`,
    );
    row
      ?.querySelector<HTMLElement>(`[data-action="${refocus.action}"]`)
      ?.focus();
    setRefocus(null);
  }, [refocus, list]);
  function keys(e: React.KeyboardEvent<HTMLDivElement>) {
    if (e.key === "Escape") {
      e.stopPropagation();
      if (renaming) {
        const id = renaming;
        setRenaming(null);
        setRefocus({ id, action: "rename" });
      } else onClose();
      return;
    }
    keepTabWithin(e.currentTarget, e);
  }
  async function run(work: () => Promise<void>, done: string) {
    try {
      await work();
      setSaid(done);
    } catch (err) {
      setSaid(message(err));
    }
  }
  function move(e: QuickAccessEntry, by: -1 | 1) {
    const items = reorder(list, e.id, by);
    if (!items) return;
    const at = items.find((x) => x.id === e.id)!.position;
    const of = items.filter(
      (x) => x.pageKey.split("/")[0] === e.pageKey.split("/")[0],
    ).length;
    setRefocus({ id: e.id, action: by < 0 ? "up" : "down" });
    void run(
      () => saveOrder(items),
      `Moved ${entryTitle(e)} to position ${at + 1} of ${of}`,
    );
  }
  function drop(ev: DragEvent, target: QuickAccessEntry, index: number) {
    ev.preventDefault();
    const id = dragging ?? ev.dataTransfer.getData("text/plain");
    setDragging(null);
    const moved = list.items.find((x) => x.id === id);
    if (
      !moved ||
      moved.id === target.id ||
      moved.pageKey.split("/")[0] !== target.pageKey.split("/")[0]
    )
      return;
    void run(
      () => saveOrder(placeAt(list, moved.id, index)),
      `Moved ${entryTitle(moved)} to position ${index + 1}`,
    );
  }
  function rename(ev: FormEvent, e: QuickAccessEntry) {
    ev.preventDefault();
    setRenaming(null);
    setRefocus({ id: e.id, action: "rename" });
    void run(
      () => renameEntry(e.id, draft),
      draft.trim() ? `Renamed to ${draft.trim()}` : "Name reset",
    );
  }
  function remove(e: QuickAccessEntry) {
    // Focus moves to the search, since the row goes away.
    focusStart();
    void run(
      () => removeEntry(e.id),
      `Removed ${entryTitle(e)} from Quick Access`,
    );
  }
  return (
    <div
      ref={panelRef}
      id={id}
      className="qa-panel"
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      onKeyDown={keys}
    >
      <header className="qa-head">
        <h2 id={titleId}>Quick Access</h2>
        <span className="qa-count">
          {list.items.length} of {list.limit}
        </span>
        <button
          type="button"
          className="icon-button qa-close"
          aria-label="Close Quick Access"
          title="Close"
          onClick={() => onClose()}
        >
          <X size={18} aria-hidden="true" />
        </button>
      </header>
      {(total > 0 || recent.length > 0) && (
        <input
          ref={search}
          type="search"
          className="qa-search"
          aria-label="Search Quick Access"
          placeholder="Search Favourites and Recent"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      )}
      <div className="qa-body">
        {total === 0 ? (
          <div className="qa-empty">
            <Star size={24} aria-hidden="true" />
            <p>
              <strong>No Favourites Yet</strong>
            </p>
            <p>Select the star beside a page, Stack, container or Server.</p>
          </div>
        ) : groups.length === 0 ? (
          <p className="qa-none">No favourites match “{query.trim()}”.</p>
        ) : (
          groups.map((g) => (
            <section
              key={g.title}
              className="qa-group"
              aria-label={g.title + " Favourites"}
            >
              <h3>{g.title}</h3>
              <ul>
                {g.entries.map(({ entry: e, available }, index) => {
                  const title = entryTitle(e);
                  const page = pageOfKey(e.pageKey);
                  const href = available ? entryHref(e) : undefined;
                  const first = index === 0,
                    last = index === g.entries.length - 1;
                  const canMove = !query;
                  return (
                    <li
                      key={e.id}
                      data-qa-id={e.id}
                      className={
                        "qa-entry" +
                        (dragging === e.id ? " dragging" : "") +
                        (available ? "" : " unavailable")
                      }
                      draggable={canMove && renaming !== e.id}
                      onDragStart={(ev) => {
                        ev.dataTransfer.setData("text/plain", e.id);
                        ev.dataTransfer.effectAllowed = "move";
                        setDragging(e.id);
                      }}
                      onDragEnd={() => setDragging(null)}
                      onDragOver={(ev) => {
                        if (dragging) ev.preventDefault();
                      }}
                      onDrop={(ev) => drop(ev, e, index)}
                    >
                      {canMove && (
                        <GripVertical
                          className="qa-grip"
                          size={16}
                          aria-hidden="true"
                        />
                      )}
                      {renaming === e.id ? (
                        <form
                          className="qa-rename"
                          onSubmit={(ev) => rename(ev, e)}
                        >
                          <input
                            autoFocus
                            aria-label={`Name for ${page ? pageTitle(page) : title}`}
                            value={draft}
                            maxLength={80}
                            placeholder={page ? pageTitle(page) : ""}
                            onChange={(ev) => setDraft(ev.target.value)}
                          />
                          <button type="submit" className="primary">
                            Save
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setRenaming(null);
                              setRefocus({ id: e.id, action: "rename" });
                            }}
                          >
                            Cancel
                          </button>
                        </form>
                      ) : href ? (
                        <a
                          className="qa-open"
                          href={href}
                          onClick={() => onClose(false)}
                        >
                          <span className="qa-title">
                            <EntryMark entry={e} />
                            {title}
                          </span>
                          {e.label && page && <small>{pageTitle(page)}</small>}
                        </a>
                      ) : (
                        <span className="qa-open">
                          <span className="qa-title">
                            <EntryMark entry={e} />
                            {title}
                          </span>
                          <small className="qa-unavailable">Unavailable</small>
                        </span>
                      )}
                      {renaming !== e.id && (
                        <span className="qa-actions">
                          <button
                            type="button"
                            className="icon-button"
                            data-action="rename"
                            aria-label={`Rename ${title}`}
                            title="Rename"
                            onClick={() => {
                              setDraft(e.label ?? "");
                              setRenaming(e.id);
                            }}
                          >
                            <Pencil size={15} aria-hidden="true" />
                          </button>
                          {canMove && (
                            <>
                              <button
                                type="button"
                                className="icon-button"
                                data-action="up"
                                aria-label={`Move ${title} Up`}
                                title="Move Up"
                                aria-disabled={first || undefined}
                                onClick={() => !first && move(e, -1)}
                              >
                                <ArrowUp size={15} aria-hidden="true" />
                              </button>
                              <button
                                type="button"
                                className="icon-button"
                                data-action="down"
                                aria-label={`Move ${title} Down`}
                                title="Move Down"
                                aria-disabled={last || undefined}
                                onClick={() => !last && move(e, 1)}
                              >
                                <ArrowDown size={15} aria-hidden="true" />
                              </button>
                            </>
                          )}
                          <button
                            type="button"
                            className="icon-button"
                            data-action="remove"
                            aria-label={`Remove ${title} from Quick Access`}
                            title="Remove"
                            onClick={() => remove(e)}
                          >
                            <X size={15} aria-hidden="true" />
                          </button>
                        </span>
                      )}
                    </li>
                  );
                })}
              </ul>
            </section>
          ))
        )}
        {visits.length > 0 && (
          <section className="qa-group qa-recent" aria-label="Recent">
            <h3>
              <Clock size={15} aria-hidden="true" />
              Recent
            </h3>
            <ul>
              {visits.map((v) => (
                <li key={v.hash} className="qa-entry">
                  <a
                    className="qa-open"
                    href={"#" + v.hash}
                    onClick={() => onClose(false)}
                  >
                    <span className="qa-title">{v.title}</span>
                    <small>
                      {v.context ? v.kind + " · " + v.context : v.kind}
                    </small>
                  </a>
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
      <p className="sr-only" role="status" aria-live="polite">
        {said}
      </p>
    </div>
  );
}
