// GlobalSearch is the command palette (docs/design/search.md §8.1). The
// header keeps a search box as the click target; Ctrl/Cmd+K, or / when
// not typing, opens a centred dialog with a combobox over grouped results.
//
// Pages, settings and doc headings match on the client from the static
// index; everything else comes from GET /api/search, debounced, with the
// previous request aborted. Prefixes pick a mode: > commands, # pages and
// settings, ? docs, @ people. ↑/↓ move, Enter opens, Ctrl+Enter opens the
// search page with the query, Tab shows the active result's actions.
import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import { ArrowLeft, Info, Pin, Search, Star, X } from "lucide-react";
import {
  fromLegacy,
  isLegacy,
  logsQuery,
  matchCommands,
  matchStatic,
  modeLabels,
  paletteKey,
  parseMode,
  score,
  serverRequest,
  step,
  type Command,
  type Destination,
  type Hit,
  type LegacyResults,
  type SavedSearchList,
  type SearchCommands,
  type SearchResults,
  type Span,
  type StaticIndex,
} from "../../lib/search";
import {
  areaTitle,
  pageTitle,
  titleCase,
  type Page,
  type WorkspaceArea,
} from "../../lib/workspaces";
import { hostOf, target } from "../start/types";
import { api, message } from "../../lib/api";
import { AIHelperButton } from "../ai/assistant/AIHelp";
import { shownVisits } from "../../lib/recent";
import { settingsCategories } from "../../lib/settings-catalog";
import { searchGet, remember } from "../search/client";
import {
  ConfirmCommand,
  Marked,
  TypeIcon,
  contextLine,
  runCommand,
} from "../search/parts";
import "../search/search.css";
import { searchEverythingEvent } from "../../lib/searchEverything";
import { detailQuery, shown } from "../../lib/search-detail";
import { useSearchDetail } from "../../lib/search-detail-sync";
import {
  DetailPicker,
  HitBody,
  describedBy,
  rowStyle,
  useSearchTypes,
} from "../search/detail";
import {
  offeredPages,
  pageOfLabel,
  pageSection,
  useSectionView,
} from "../../lib/sections";
import {
  entryArea,
  entryHref,
  entryTitle,
  pageOfKey,
  paletteFavourites,
  useQuickAccess,
  type QuickAccessEntry,
} from "../../lib/quickaccess";

export type { Destination };

/** A command of the app itself, found by its title and keywords. */
export type LocalCommand = {
  title: string;
  keywords: string[];
  run: () => void;
};

// The static index is generated at build time and loaded on first use.
let staticIndex: Promise<StaticIndex> | null = null;
const loadStatic = () =>
  (staticIndex ??= import("../../generated/search-static.json").then(
    (m) => m.default as unknown as StaticIndex,
  ));

type Option = {
  key: string;
  label: string;
  sub?: string;
  icon?: string;
  spans?: Span[];
  hit?: Hit;
  // fav marks a Quick Access entry: a filled star, or a pin for a view.
  fav?: QuickAccessEntry["kind"];
  choose: () => void;
};
// count is the number of a type's results, with more when there are
// more than shown.
// WorkHit is an issue the Work quick lookup found.
type WorkHit = {
  id: string;
  key: string;
  summary: string;
  typeName: string;
  statusName: string;
};
// TileHit is a tile of the person's Start pages (docs/START-PAGE.md).
type TileHit = {
  pageId: string;
  page: string;
  title: string;
  url: string;
  note: string;
};
type Group = {
  label: string;
  options: Option[];
  count?: number;
  more?: boolean;
};

export default function GlobalSearch({
  pages,
  admin,
  userId,
  onOpen,
  remote = true,
  settingShown,
  local: localCommands,
}: {
  // The pages this person can open, for the static matches.
  pages: string[];
  admin: boolean;
  userId: string;
  onOpen: (d: Destination) => void;
  // remote is false where Core runs no search (a standalone app,
  // docs/EDITIONS.md): the palette then finds pages, settings and docs only.
  remote?: boolean;
  // settingShown says whether Settings shows a category, or a card in it,
  // to this person in this edition; without it every one is offered.
  settingShown?: (category: string, card?: string) => boolean;
  // Commands this app does by itself, such as starting a tour.
  local?: LocalCommand[];
}) {
  const [open, setOpen] = useState(false),
    [query, setQuery] = useState(""),
    [active, setActive] = useState(-1),
    [found, setFound] = useState<SearchResults | null>(null),
    [loading, setLoading] = useState(false),
    [error, setError] = useState(""),
    [index, setIndex] = useState<StaticIndex | null>(null),
    [commands, setCommands] = useState<Command[]>([]),
    [pinned, setPinned] = useState<{ name: string; query: string }[]>([]),
    // Tab on a result shows its actions in place of the results.
    [actionsOf, setActionsOf] = useState<Hit | null>(null),
    [actions, setActions] = useState<Command[] | null>(null),
    [confirm, setConfirm] = useState<Command | null>(null),
    [notice, setNotice] = useState(""),
    // Work issues by key or words (docs/WORK.md), when Work is offered.
    [work, setWork] = useState<WorkHit[]>([]),
    // Apps and links on the person's Start pages.
    [tiles, setTiles] = useState<TileHit[]>([]);
  const dialog = useRef<HTMLDialogElement>(null),
    input = useRef<HTMLInputElement>(null),
    trigger = useRef<HTMLButtonElement>(null),
    id = useId();
  const { mode, term } = parseMode(query);
  // How much each result shows (lib/search-detail.ts): Core is asked for
  // only that.
  const detail = useSearchDetail();
  const visible = useMemo(() => shown(detail), [detail]);
  const ask = detailQuery(detail);
  const types = useSearchTypes(open && remote);
  const quick = useQuickAccess();
  const sectionView = useSectionView();

  function show() {
    setOpen(true);
    if (!dialog.current?.open) dialog.current?.showModal();
    requestAnimationFrame(() => {
      input.current?.focus();
      input.current?.select();
    });
  }
  function close() {
    setOpen(false);
    setActionsOf(null);
    setActions(null);
    if (dialog.current?.open) dialog.current.close();
  }
  useEffect(() => {
    const keys = (e: KeyboardEvent) => {
      const typing =
        e.target instanceof HTMLElement &&
        (e.target.isContentEditable ||
          ["INPUT", "TEXTAREA", "SELECT"].includes(e.target.tagName));
      if (
        (e.key.toLowerCase() === "k" && (e.ctrlKey || e.metaKey)) ||
        // A page with a search of its own (the Wiki) has already taken "/".
        (e.key === "/" &&
          !e.defaultPrevented &&
          !typing &&
          !e.ctrlKey &&
          !e.metaKey &&
          !e.altKey)
      ) {
        e.preventDefault();
        show();
      }
    };
    // Other search boxes (the Builder's command bar) hand a query over.
    const handed = (e: Event) => {
      setQuery(String((e as CustomEvent).detail ?? ""));
      show();
    };
    window.addEventListener("keydown", keys);
    window.addEventListener(searchEverythingEvent, handed);
    return () => {
      window.removeEventListener("keydown", keys);
      window.removeEventListener(searchEverythingEvent, handed);
    };
  }, []);
  // Opening loads what the empty state and local matching need.
  useEffect(() => {
    if (!open) return;
    void loadStatic()
      .then(setIndex)
      .catch(() => setIndex({ pages: [], settings: [], docs: [] }));
    if (!remote) return;
    void searchGet<SearchCommands>("/search/commands")
      .then((c) =>
        setCommands(
          c.commands.filter(
            (x) => !x.page || pages.includes(x.page) || !pageOfLabel(x.page),
          ),
        ),
      )
      .catch(() => setCommands([]));
    void searchGet<SavedSearchList>("/search/saved")
      .then((s) => setPinned(s.items.filter((i) => i.pinned)))
      .catch(() => setPinned([]));
  }, [open]);
  // The server is asked 120 ms after typing stops; a newer query aborts
  // the request in flight.
  // The first result is active, so Enter opens the best match.
  useEffect(() => {
    setActive(0);
    setActionsOf(null);
    const path = open && remote ? serverRequest(mode, term, ask) : null;
    if (!path) {
      setFound(null);
      setLoading(false);
      setError("");
      return;
    }
    const ctl = new AbortController();
    setLoading(true);
    const timer = setTimeout(async () => {
      try {
        const r = await searchGet<SearchResults | LegacyResults>(
          path,
          ctl.signal,
        );
        // Core leaves out results of a type whose section the person hid
        // (docs/SECTIONS.md).
        setFound(isLegacy(r) ? fromLegacy(r) : r);
        setError("");
      } catch (e) {
        if (ctl.signal.aborted) return;
        setFound(null);
        setError(e instanceof Error ? message(e) : "Search failed");
      } finally {
        if (!ctl.signal.aborted) setLoading(false);
      }
    }, 120);
    return () => {
      clearTimeout(timer);
      ctl.abort();
    };
  }, [term, mode, open, remote, ask]);

  const workShown = remote && pages.includes("Issues");
  useEffect(() => {
    const text = term.trim();
    if (!open || !workShown || mode !== "all" || text.length < 2) {
      setWork([]);
      return;
    }
    let live = true;
    const timer = setTimeout(() => {
      void api<WorkHit[]>("/work/quick?q=" + encodeURIComponent(text))
        .then((w) => live && setWork(w))
        .catch(() => live && setWork([]));
    }, 120);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [term, mode, open, workShown]);
  const tilesShown = remote && pages.includes("Start");
  useEffect(() => {
    const text = term.trim();
    if (!open || !tilesShown || mode !== "all" || text.length < 2) {
      setTiles([]);
      return;
    }
    let live = true;
    const timer = setTimeout(() => {
      void api<TileHit[]>("/start/search?q=" + encodeURIComponent(text))
        .then((t) => live && setTiles(t))
        .catch(() => live && setTiles([]));
    }, 120);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [term, mode, open, tilesShown]);

  function openHit(h: Hit) {
    if (h.source !== "legacy") remember(h.type, h.id);
    close();
    onOpen({ kind: "hit", hit: h });
  }
  function searchPage(q = query.trim()) {
    close();
    onOpen({ kind: "search", query: parseMode(q).mode === "all" ? q : term });
  }
  // run does a command: navigation commands go somewhere; the others call
  // their endpoint, after asking when they change something.
  function run(c: Command, hit?: Hit) {
    close();
    const target =
      c.target ?? (hit && { type: hit.type, id: hit.id, name: hit.name });
    if (c.page) {
      if (c.page === "logs" && target)
        return onOpen({
          kind: "search",
          query: logsQuery(target, hit?.context),
        });
      if (c.page === "terminal" && target)
        return onOpen({
          kind: "terminal",
          serverId: target.id,
          name: target.name,
        });
      if (c.page === "run" && target)
        return onOpen({ kind: "run", type: target.type, id: target.id });
      if (c.page === "Search") return onOpen({ kind: "search", query: "" });
      return onOpen({
        kind: "page",
        page: c.page === "Audit" ? "Activity" : c.page,
      });
    }
    if (c.confirm !== "none") return setConfirm(c);
    void runCommand(c)
      .then(() => say(c.title + ": done."))
      .catch((e) =>
        say(e instanceof Error ? message(e) : "The command failed"),
      );
  }
  function say(text: string) {
    setNotice(text);
    setTimeout(() => setNotice(""), 6000);
  }
  async function showActions(h: Hit) {
    setActionsOf(h);
    setActions(null);
    setActive(0);
    try {
      const r = await searchGet<SearchCommands>(
        "/search/commands?type=" +
          encodeURIComponent(h.type) +
          "&id=" +
          encodeURIComponent(h.id),
      );
      setActions(r.commands.filter((c) => c.target));
    } catch {
      setActions([]);
    }
  }

  const groups = useMemo<Group[]>(() => {
    if (actionsOf) {
      const h = actionsOf;
      return [
        {
          label: "Actions for " + h.name,
          options: [
            {
              key: "open",
              label: "Open",
              icon: "page",
              choose: () => openHit(h),
            },
            {
              key: "copy",
              label: "Copy ID",
              sub: h.id,
              icon: "page",
              choose: () => {
                close();
                void navigator.clipboard
                  ?.writeText(h.id)
                  .then(() => say("ID copied."))
                  .catch(() => say("Copying is not allowed here."));
              },
            },
            ...(actions ?? []).map((c) => ({
              key: "cmd-" + c.id,
              label: c.title,
              sub:
                c.confirm === "step-up"
                  ? "Asks you to confirm it is you"
                  : undefined,
              icon: "command",
              choose: () => run(c, h),
            })),
          ],
        },
      ];
    }
    const out: Group[] = [];
    // The person's Quick Access comes first, each marked with a star (a pin
    // for a pinned view) and named as such: every one when nothing is
    // typed, the matching ones as they type.
    const favourites =
      mode === "all" || mode === "pages"
        ? paletteFavourites(quick, sectionView, offeredPages(), term)
        : [];
    if (favourites.length)
      out.push({
        label: "Favourites",
        options: favourites.map((e) => {
          const page = pageOfKey(e.pageKey),
            area = entryArea(e);
          return {
            key: "fav-" + e.id,
            label: entryTitle(e),
            sub: [
              e.kind === "view" ? "Pinned View" : "Favourite",
              e.label && page ? pageTitle(page) : "",
              area ? areaTitle(area) : "",
            ]
              .filter(Boolean)
              .join(" · "),
            fav: e.kind,
            choose: () => {
              close();
              const href = entryHref(e);
              if (href?.startsWith("#")) onOpen({ kind: "link", hash: href });
              else if (href) location.assign(href);
            },
          };
        }),
      });
    const own = (
      mode === "all" || mode === "commands" ? (localCommands ?? []) : []
    )
      .filter((c) =>
        term ? score(term, c.title, c.keywords) > 0 : mode === "commands",
      )
      .map((c) => ({
        key: "own-" + c.title,
        label: c.title,
        icon: "command",
        choose: () => {
          close();
          c.run();
        },
      }));
    if (!term) {
      if (mode === "commands")
        out.push({
          label: "Commands",
          options: [
            ...commands.map((c) => ({
              key: "cmd-" + c.id,
              label: c.title,
              icon: "command",
              choose: () => run(c),
            })),
            ...own,
          ],
        });
      if (mode === "all") {
        const recent = shownVisits(userId);
        if (recent.length)
          out.push({
            label: "Recent",
            options: recent.map((v) => ({
              key: "recent-" + v.hash,
              label: v.title,
              sub: [v.kind, v.context].filter(Boolean).join(" · "),
              icon: "page",
              choose: () => {
                close();
                onOpen({ kind: "link", hash: "#" + v.hash });
              },
            })),
          });
        if (pinned.length)
          out.push({
            label: "Saved Searches",
            options: pinned.map((s, i) => ({
              key: "saved-" + i,
              label: s.name,
              sub: s.query,
              icon: "doc",
              choose: () => searchPage(s.query),
            })),
          });
      }
      return out;
    }
    const local = (
      index ? matchStatic(index, term, mode, { admin, allowed: pages }) : []
    ).filter(
      (m) =>
        m.kind !== "setting" ||
        !settingShown ||
        settingShown(m.category ?? "", m.card),
    );
    // A starred page is already listed under Favourites.
    const starred = new Set(
      favourites.filter((e) => e.kind === "page").map((e) => e.pageKey),
    );
    const pageOptions: Option[] = local.flatMap((m): Option[] =>
      m.kind === "page" && starred.has(pageSection(m.page as Page))
        ? []
        : m.kind === "page"
          ? [
              {
                key: "page-" + m.page,
                label: pageTitle(m.page as Page),
                sub:
                  m.area === m.page
                    ? undefined
                    : areaTitle(m.area as WorkspaceArea),
                icon: "page",
                choose: () => {
                  close();
                  onOpen({ kind: "page", page: m.page });
                },
              },
            ]
          : m.kind === "setting"
            ? [
                {
                  key: "setting-" + (m.category ?? "") + (m.card ?? m.title),
                  label: titleCase(m.title),
                  sub: m.card
                    ? "Settings › " +
                      (settingsCategories.find((c) => c.slug === m.category)
                        ?.title ?? "")
                    : "Settings",
                  icon: "settings",
                  choose: () => {
                    close();
                    onOpen({
                      kind: "page",
                      page: "Settings",
                      category: m.category,
                      section: m.card,
                    });
                  },
                },
              ]
            : [],
    );
    if (pageOptions.length)
      out.push({ label: "Pages and Settings", options: pageOptions });
    for (const g of found?.groups ?? [])
      out.push({
        label: titleCase(g.label),
        count: g.hits.length,
        more: g.more,
        options: [
          ...g.hits.map((h) => ({
            key: g.type + "-" + h.id,
            label: h.name,
            sub: contextLine(h),
            icon: g.icon,
            spans: h.highlight,
            hit: h,
            choose: () => openHit(h),
          })),
          ...(g.more
            ? [
                {
                  key: "more-" + g.type,
                  label: "More " + g.label.toLowerCase() + " in Search",
                  icon: "doc",
                  choose: () => searchPage(`type:${g.type} ${term}`),
                },
              ]
            : []),
        ],
      });
    if (work.length)
      out.push({
        label: "Work",
        count: work.length,
        options: work.map((w) => ({
          key: "work-" + w.id,
          label: `${w.key} ${w.summary}`,
          sub: [w.typeName, w.statusName].filter(Boolean).join(" · "),
          icon: "doc",
          choose: () => {
            close();
            onOpen({
              kind: "link",
              hash: "#work/" + encodeURIComponent(w.key),
            });
          },
        })),
      });
    const links = tiles.flatMap((t) => {
      const to = target(t.url);
      return to ? [{ ...t, to }] : [];
    });
    if (links.length)
      out.push({
        label: "Start Page",
        count: links.length,
        options: links.map(({ to, ...t }) => ({
          key: "tile-" + t.url,
          label: t.title,
          sub: to.outside ? `${hostOf(t.url)}, opens in a new tab` : t.page,
          icon: "doc",
          choose: () => {
            close();
            if (to.outside)
              window.open(to.href, "_blank", "noopener,noreferrer");
            else onOpen({ kind: "link", hash: to.href });
          },
        })),
      });
    const cmds =
      mode === "commands"
        ? matchCommands(commands, term)
        : (found?.commands ?? []);
    if (cmds.length || own.length)
      out.push({
        label: "Commands",
        options: [
          ...own,
          ...cmds.map((c) => ({
            key: "cmd-" + c.id + (c.target?.id ?? ""),
            label: c.title,
            icon: "command",
            choose: () => run(c),
          })),
        ],
      });
    const docs = local.filter((m) => m.kind === "doc");
    if (docs.length)
      out.push({
        label: "Documentation",
        options: docs.map((m) => ({
          key: "doc-" + m.slug + "/" + m.anchor,
          label: m.title,
          sub: m.anchor ? m.doc : "Documentation",
          icon: "doc",
          choose: () => {
            close();
            onOpen({ kind: "doc", slug: m.slug, anchor: m.anchor });
          },
        })),
      });
    if (remote && (mode === "all" || mode === "people"))
      out.push({
        label: "Search Page",
        options: [
          {
            key: "search-page",
            label: `Search for “${term}”`,
            sub: "Open the search page (Ctrl+Enter)",
            icon: "doc",
            choose: () => searchPage(),
          },
        ],
      });
    return out;
  }, [
    actionsOf,
    actions,
    term,
    mode,
    index,
    found,
    commands,
    localCommands,
    pinned,
    admin,
    pages,
    userId,
    remote,
    settingShown,
    quick,
    sectionView,
    work,
    tiles,
  ]);
  const options = groups.flatMap((g) => g.options);
  const optionId = (i: number) => `${id}-option-${i}`;
  useEffect(() => {
    if (active >= 0)
      document
        .getElementById(optionId(active))
        ?.scrollIntoView({ block: "nearest" });
  }, [active]);

  function onKey(e: ReactKeyboardEvent<HTMLInputElement>) {
    const current = options[active];
    const act = paletteKey(e, !!actionsOf, !!current);
    if (!act) return;
    // Tab on a page, setting or doc moves on to the controls after the
    // box; only results have actions.
    if (act === "actions" && !current?.hit) return;
    e.preventDefault();
    if (act === "next") setActive((a) => step(a, options.length, 1));
    else if (act === "previous") setActive((a) => step(a, options.length, -1));
    else if (act === "open") current?.choose();
    else if (act === "search") searchPage();
    else if (act === "actions") {
      if (current?.hit) void showActions(current.hit);
    } else if (act === "back") {
      setActionsOf(null);
      setActions(null);
      setActive(0);
    } else close();
  }

  const status = actionsOf
    ? actions
      ? ""
      : "Loading actions…"
    : loading
      ? "Searching…"
      : error
        ? error
        : term && !options.length
          ? "No matches."
          : !term && !options.length
            ? mode === "all"
              ? "Type to search pages, resources, commands and docs. Start with > for commands, # for pages, ? for docs, @ for people."
              : `Type to search ${modeLabels[mode].toLowerCase()}.`
            : "";
  let n = 0;
  return (
    <div className="global-search">
      <button
        ref={trigger}
        type="button"
        className="global-search-trigger"
        data-tour="search"
        aria-haspopup="dialog"
        aria-keyshortcuts="Control+K /"
        onClick={show}
      >
        <Search size={16} aria-hidden="true" />
        <span>Search…</span>
        <kbd aria-hidden="true">/</kbd>
      </button>
      {notice && (
        <p className="palette-toast" role="status">
          {notice}
        </p>
      )}
      <dialog
        ref={dialog}
        className="palette"
        aria-label="Search"
        onCancel={(e) => {
          e.preventDefault();
          if (actionsOf) {
            setActionsOf(null);
            setActions(null);
          } else close();
        }}
        onClose={() => {
          setOpen(false);
          trigger.current?.focus();
        }}
        onMouseDown={(e) => {
          // A click on the backdrop (the dialog itself, outside its box) closes it.
          if (e.target === dialog.current) close();
        }}
      >
        <div className="palette-box">
          <div className="palette-bar">
            {actionsOf ? (
              <button
                type="button"
                className="icon-button"
                aria-label="Back to results"
                onClick={() => {
                  setActionsOf(null);
                  setActions(null);
                  input.current?.focus();
                }}
              >
                <ArrowLeft size={18} />
              </button>
            ) : (
              <Search size={18} aria-hidden="true" />
            )}
            <input
              ref={input}
              role="combobox"
              aria-label="Search the workspace"
              aria-expanded={options.length > 0}
              aria-controls={id}
              aria-activedescendant={
                options[active] ? optionId(active) : undefined
              }
              aria-autocomplete="list"
              aria-describedby={id + "-hints"}
              placeholder="Search, or type > for commands"
              autoComplete="off"
              spellCheck={false}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={onKey}
            />
            {mode !== "all" && (
              <span className="palette-mode">{modeLabels[mode]}</span>
            )}
            <button
              type="button"
              className="icon-button"
              aria-label="Close search"
              onClick={close}
            >
              <X size={18} />
            </button>
          </div>
          {remote && !actionsOf && (
            <div className="palette-tools">
              <DetailPicker types={types} compact />
            </div>
          )}
          {found?.rebuilding && !actionsOf && (
            <p className="palette-note">
              Index rebuilding: results may be incomplete
            </p>
          )}
          <div
            className="palette-results"
            role="listbox"
            id={id}
            aria-label={
              actionsOf ? "Actions for " + actionsOf.name : "Search results"
            }
          >
            {groups.map((g, gi) => (
              <div
                role="group"
                key={g.label + gi}
                aria-labelledby={`${id}-g${gi}`}
              >
                <div
                  className="search-group"
                  id={`${id}-g${gi}`}
                  role="presentation"
                >
                  {g.label}
                  {g.count !== undefined && (
                    <span className="search-group-count">
                      <span className="sr-only">, </span>
                      {g.count}
                      {g.more ? "+" : ""}
                      <span className="sr-only">
                        {g.more ? " shown, more in Search" : " shown"}
                      </span>
                    </span>
                  )}
                </div>
                {g.options.map((o) => {
                  const i = n++;
                  const hit = o.hit && o.hit.source !== "legacy" ? o.hit : null;
                  return (
                    <div
                      key={o.key}
                      id={optionId(i)}
                      role="option"
                      aria-selected={i === active}
                      aria-labelledby={
                        hit
                          ? optionId(i) +
                            "-label" +
                            (visible.has("type")
                              ? " " + optionId(i) + "-type"
                              : "")
                          : optionId(i) + "-label"
                      }
                      aria-describedby={
                        hit
                          ? describedBy(hit, visible, optionId(i))
                          : o.sub
                            ? optionId(i) + "-sub"
                            : undefined
                      }
                      style={hit ? rowStyle(visible) : undefined}
                      className={
                        (i === active
                          ? "search-option active"
                          : "search-option") + (hit ? " palette-hit" : "")
                      }
                      onMouseDown={(e) => {
                        e.preventDefault();
                        o.choose();
                      }}
                      onMouseMove={() => i !== active && setActive(i)}
                    >
                      <span
                        className={
                          "search-option-icon" + (o.fav ? " palette-fav" : "")
                        }
                      >
                        {o.fav === "view" ? (
                          <Pin size={16} aria-hidden="true" />
                        ) : o.fav ? (
                          <Star
                            size={16}
                            aria-hidden="true"
                            fill="currentColor"
                          />
                        ) : (
                          <TypeIcon icon={o.icon} />
                        )}
                      </span>
                      {hit ? (
                        <HitBody
                          hit={hit}
                          set={visible}
                          types={types}
                          idBase={optionId(i)}
                        />
                      ) : (
                        <span className="search-option-text">
                          <strong id={optionId(i) + "-label"}>
                            <Marked text={o.label} spans={o.spans} />
                          </strong>
                          {o.sub && (
                            <small id={optionId(i) + "-sub"}>{o.sub}</small>
                          )}
                        </span>
                      )}
                      {o.hit && i === active && (
                        <kbd className="search-option-tab" aria-hidden="true">
                          Tab
                        </kbd>
                      )}
                    </div>
                  );
                })}
              </div>
            ))}
          </div>
          <p className="search-status" role="status">
            {status}
          </p>
          {mode === "all" &&
            term.trim().length > 2 &&
            !/^[>#?@]/.test(term) && (
              <div className="ai-helpers">
                <AIHelperButton
                  helper="search_answer"
                  node="overview/search"
                  query={term.trim()}
                  label="Ask AI"
                />
              </div>
            )}
          <footer className="palette-hints" id={id + "-hints"}>
            <dl>
              <div>
                <dt>
                  <kbd aria-hidden="true">↑</kbd>
                  <kbd aria-hidden="true">↓</kbd>
                  <span className="sr-only">Up or down arrow</span>
                </dt>
                <dd>move</dd>
              </div>
              <div>
                <dt>
                  <kbd>Enter</kbd>
                </dt>
                <dd>open</dd>
              </div>
              <div>
                <dt>
                  <kbd>Ctrl</kbd>
                  <span aria-hidden="true">+</span>
                  <kbd>Enter</kbd>
                </dt>
                <dd>search page</dd>
              </div>
              <div>
                <dt>
                  <kbd>Tab</kbd>
                </dt>
                <dd>actions</dd>
              </div>
              <div>
                <dt>
                  <kbd>Esc</kbd>
                </dt>
                <dd>{actionsOf ? "back" : "close"}</dd>
              </div>
            </dl>
            <span
              className="palette-scope"
              title="Showing results you have access to"
            >
              <Info size={14} aria-hidden="true" />
              <span className="sr-only">
                Showing results you have access to
              </span>
            </span>
          </footer>
        </div>
      </dialog>
      {confirm && (
        <ConfirmCommand
          command={confirm}
          onClose={() => setConfirm(null)}
          onDone={(m) => {
            setConfirm(null);
            say(m);
          }}
        />
      )}
    </div>
  );
}
