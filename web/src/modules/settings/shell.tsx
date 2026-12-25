// The parts of Settings around its cards: the registry of cards holding
// unsaved input, the hook each card uses for that and for live updates,
// the category bar with its filter, the Elsewhere card and the prompt
// before discarding changes.
import {
  createContext,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import { ExternalLink, Link2, Search } from "lucide-react";
import { Modal } from "../../components/ui";
import { TabStrip } from "../../components/workspace";
import { useLive } from "../../lib/live";
import {
  findSettings,
  settingsCategories,
  type SettingsCategory,
  type SettingsElsewhere,
  type SettingsMatch,
  type SettingsViewer,
} from "../../lib/settings-catalog";
import { pageHash, type Page } from "../../lib/workspaces";

/** DirtyCards collects which cards hold unsaved input, by card id. Outside
 * Settings nothing listens. */
export const DirtyCards = createContext<(card: string, dirty: boolean) => void>(
  () => {},
);

/** cardTitle is a card's title from the catalog, for the discard prompt. */
export const cardTitle = (id: string) =>
  settingsCategories.flatMap((c) => c.cards).find((c) => c.id === id)?.title ??
  id;

/** useSettingsCard registers a card's unsaved input with Settings and
 * follows what it shows: a change elsewhere reloads a card without
 * unsaved input, and marks one with it stale, to offer Reload. keepsInput
 * is for cards whose reload leaves their inputs alone. */
export function useSettingsCard(
  card: string,
  keys: string[],
  reload: () => unknown,
  dirty: boolean,
  keepsInput = false,
) {
  const report = useContext(DirtyCards);
  useEffect(() => {
    report(card, dirty);
  }, [card, dirty, report]);
  useEffect(() => () => report(card, false), [card, report]);
  const latest = useRef(dirty);
  latest.current = dirty && !keepsInput;
  // A change that arrived while the card was clean reloads it a moment
  // later; input typed in that moment is kept and marks the card stale.
  const [missed, setMissed] = useState(false),
    forced = useRef(false);
  const live = useLive(
    keys,
    () => {
      if (latest.current && !forced.current) return setMissed(true);
      return reload();
    },
    { dirty: () => latest.current },
  );
  return {
    stale: live.stale || missed,
    /** reload refetches now, replacing unsaved input, and clears stale. */
    reload: async () => {
      forced.current = true;
      setMissed(false);
      try {
        await live.reload();
      } finally {
        forced.current = false;
      }
    },
  };
}

/** DiscardPrompt asks before unsaved changes are dropped. */
export function DiscardPrompt({
  names,
  onStay,
  onDiscard,
}: {
  names: string[];
  onStay: () => void;
  onDiscard: () => void;
}) {
  const list =
    names.length === 1
      ? names[0] + " has"
      : names.slice(0, -1).join(", ") + " and " + names.at(-1) + " have";
  return (
    <Modal title="Discard Unsaved Changes?" onClose={onStay}>
      <p>{list} changes that aren&rsquo;t saved.</p>
      <div className="button-row settings-discard">
        <button type="button" onClick={onDiscard}>
          Discard Changes
        </button>
        <button type="button" className="primary" autoFocus onClick={onStay}>
          Stay
        </button>
      </div>
    </Modal>
  );
}

/** SettingsBar is the row across the top of Settings: a tab per category
 * (a select on phones) and the filter. */
export function SettingsBar({
  categories,
  active,
  dirty,
  viewer,
  onCategory,
  onMatch,
}: {
  categories: SettingsCategory[];
  active: string;
  /** dirty marks the active category's tab while it holds unsaved input. */
  dirty: boolean;
  viewer: SettingsViewer;
  onCategory: (slug: string) => void;
  onMatch: (m: SettingsMatch) => void;
}) {
  const list = useRef<HTMLDivElement>(null);
  const selectId = useId();
  function move(e: KeyboardEvent, index: number) {
    const n = categories.length;
    const next =
      e.key === "ArrowRight"
        ? (index + 1) % n
        : e.key === "ArrowLeft"
          ? (index - 1 + n) % n
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? n - 1
              : -1;
    if (next < 0) return;
    e.preventDefault();
    onCategory(categories[next].slug);
    list.current
      ?.querySelectorAll<HTMLButtonElement>('[role="tab"]')
      [next]?.focus();
  }
  return (
    <div className="settings-bar">
      <div className="settings-tabs">
        <TabStrip active={active}>
          <div
            className="tab-list"
            role="tablist"
            aria-label="Settings categories"
            ref={list}
          >
            {categories.map((c, i) => (
              <button
                key={c.slug}
                type="button"
                role="tab"
                id={"settings-tab-" + c.slug}
                aria-selected={c.slug === active}
                aria-controls="settings-panel"
                tabIndex={c.slug === active ? 0 : -1}
                onClick={() => onCategory(c.slug)}
                onKeyDown={(e) => move(e, i)}
              >
                {c.title}
                {dirty && c.slug === active && (
                  <span className="settings-unsaved" title="Unsaved changes">
                    <span className="sr-only">, unsaved changes</span>
                  </span>
                )}
              </button>
            ))}
          </div>
        </TabStrip>
      </div>
      <div className="settings-select field">
        <label htmlFor={selectId}>Category</label>
        <select
          id={selectId}
          value={active}
          onChange={(e) => onCategory(e.target.value)}
        >
          {categories.map((c) => (
            <option key={c.slug} value={c.slug}>
              {c.title}
              {dirty && c.slug === active ? " (unsaved changes)" : ""}
            </option>
          ))}
        </select>
      </div>
      <SettingsFilter viewer={viewer} onMatch={onMatch} />
    </div>
  );
}

const matchKey = (m: SettingsMatch) =>
  m.kind === "card"
    ? m.category + "/" + m.card
    : "away/" + m.page + "/" + m.title;

/** SettingsFilter finds a setting by its card's title or a field's label,
 * across every category, and settings on other pages. (/ stays the
 * command palette's, which finds settings too.) */
export function SettingsFilter({
  viewer,
  onMatch,
}: {
  viewer: SettingsViewer;
  onMatch: (m: SettingsMatch) => void;
}) {
  const [q, setQ] = useState(""),
    [open, setOpen] = useState(false),
    [hi, setHi] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const listId = useId();
  const matches = findSettings(q, viewer).slice(0, 12);
  function choose(m: SettingsMatch) {
    setQ("");
    setOpen(false);
    input.current?.blur();
    onMatch(m);
  }
  function key(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setOpen(true);
      setHi((h) => Math.min(h + 1, matches.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setHi((h) => Math.max(h - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (matches[hi]) choose(matches[hi]);
    } else if (e.key === "Escape") {
      if (q) setQ("");
      else input.current?.blur();
      setOpen(false);
    }
  }
  const cards = matches.filter((m) => m.kind === "card");
  const away = matches.filter((m) => m.kind === "elsewhere");
  const groups = [
    ...settingsCategories
      .map((c) => ({
        title: c.title,
        items: cards.filter((m) => m.kind === "card" && m.category === c.slug),
      }))
      .filter((g) => g.items.length),
    ...(away.length ? [{ title: "On Other Pages", items: away }] : []),
  ];
  const shown = open && q.trim() !== "";
  return (
    <div className="settings-filter">
      <Search size={16} aria-hidden="true" />
      <input
        ref={input}
        type="search"
        value={q}
        placeholder="Find a setting"
        aria-label="Find a setting"
        role="combobox"
        aria-expanded={shown}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={
          shown && matches[hi]
            ? listId + "-" + matches.indexOf(matches[hi])
            : undefined
        }
        onChange={(e) => {
          setQ(e.target.value);
          setHi(0);
          setOpen(true);
        }}
        onFocus={() => setOpen(true)}
        onBlur={() =>
          setTimeout(() => {
            // Unless focus came back meanwhile: the list is in use again.
            if (document.activeElement !== input.current) setOpen(false);
          }, 150)
        }
        onKeyDown={key}
      />
      {shown && (
        <div className="settings-results" id={listId} role="listbox">
          {matches.length === 0 && (
            <p className="muted">No settings match &ldquo;{q.trim()}&rdquo;.</p>
          )}
          {groups.map((g) => (
            <div key={g.title} role="group" aria-label={g.title}>
              <h4>{g.title}</h4>
              {g.items.map((m) => {
                const i = matches.indexOf(m);
                return (
                  <div
                    key={matchKey(m)}
                    id={listId + "-" + i}
                    role="option"
                    aria-selected={i === hi}
                    className={i === hi ? "active" : ""}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      choose(m);
                    }}
                    onMouseEnter={() => setHi(i)}
                  >
                    <span>{m.title}</span>
                    <small>
                      {m.kind === "card" ? (m.field ?? "") : m.description}
                    </small>
                  </div>
                );
              })}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

/** elsewhereHash is the link to a setting on another page. */
export const elsewhereHash = (e: { page: string; query?: string }) =>
  pageHash(e.page as Page) + (e.query ? "?" + e.query : "");

/** Elsewhere lists a category's settings that live on other pages. */
export function Elsewhere({
  items,
  onOpen,
}: {
  items: SettingsElsewhere[];
  onOpen: (hash: string) => void;
}) {
  return (
    <section className="panel settings-elsewhere" aria-label="Elsewhere">
      <h3>
        <Link2 size={20} />
        Elsewhere
      </h3>

      <ul>
        {items.map((e) => (
          <li key={e.title}>
            <a
              href={elsewhereHash(e)}
              onClick={(ev) => {
                if (ev.metaKey || ev.ctrlKey || ev.shiftKey) return;
                ev.preventDefault();
                onOpen(elsewhereHash(e));
              }}
            >
              {e.title}
              <ExternalLink size={14} aria-hidden="true" />
            </a>
            <span>{e.description}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
