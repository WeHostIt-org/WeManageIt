// Search This Tenant (Ctrl+K) and Quick Access in the tenant view
// (docs/TENANTS.md, "Search and Quick Access"). Pages match here; servers,
// containers, Docs pages and the rest come from GET /api/tenant/search,
// which answers only what this person's pages would show them.
import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import {
  ArrowDown,
  ArrowUp,
  Search,
  SlidersHorizontal,
  Star,
  X,
  type LucideIcon,
} from "lucide-react";
import { createPortal } from "react-dom";
import { api, apiRead, message } from "../../lib/api";
import { Modal } from "../../components/ui";
import { useSearchKeys } from "../resources/searchKeys";
import "../search/search.css";
import type { TenantPage } from "./nav";

type Hit = { id: string; name: string; detail: string; link: string };
type Results = {
  groups: { page: string; label: string; hits: Hit[]; more: boolean }[];
  unanswered: string[];
};
type Option = {
  key: string;
  label: string;
  detail?: string;
  page: string;
  choose: () => void;
};
type Group = { label: string; more?: boolean; options: Option[] };

/** matchPages are the pages every word of the search is in, those that
 * start with it first. */
export function matchPages(pages: TenantPage[], q: string): TenantPage[] {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return [];
  const first = (p: TenantPage) =>
    p.label.toLowerCase().startsWith(words[0]) ? 0 : 1;
  return pages
    .filter((p) => words.every((w) => p.label.toLowerCase().includes(w)))
    .sort((a, b) => first(a) - first(b));
}

export function TenantSearch({
  name,
  pages,
  quick,
  icons,
  onOpen,
}: {
  name: string;
  pages: TenantPage[];
  quick: string[];
  icons: Record<string, LucideIcon>;
  onOpen: (page: string, link?: string) => void;
}) {
  const id = useId();
  const dialog = useRef<HTMLDialogElement>(null),
    trigger = useRef<HTMLButtonElement>(null),
    input = useRef<HTMLInputElement>(null),
    list = useRef<HTMLDivElement>(null);
  const [query, setQuery] = useState(""),
    [found, setFound] = useState<{ q: string; results: Results } | null>(null),
    [error, setError] = useState(""),
    [active, setActive] = useState(0);
  const q = query.trim();
  const close = () => dialog.current?.close();
  const show = () => {
    if (!dialog.current?.open) dialog.current?.showModal();
    requestAnimationFrame(() => input.current?.select());
  };
  useSearchKeys((handed, toggle) => {
    if (handed !== undefined) setQuery(handed);
    if (toggle && dialog.current?.open) close();
    else show();
  });
  useEffect(() => {
    setActive(0);
    setError("");
    if (q.length < 2) {
      setFound(null);
      return;
    }
    const stop = new AbortController();
    const timer = setTimeout(() => {
      apiRead<Results>(
        "/tenant/search?q=" + encodeURIComponent(q.slice(0, 100)),
        stop.signal,
      )
        .then((r) => setFound({ q, results: r.data }))
        .catch((e) => {
          if (!stop.signal.aborted) setError(message(e));
        });
    }, 200);
    return () => {
      clearTimeout(timer);
      stop.abort();
    };
  }, [q]);
  const groups = useMemo<Group[]>(() => {
    const go = (page: string, link?: string) => () => {
      close();
      setQuery("");
      onOpen(page, link);
    };
    const pageOption = (p: TenantPage): Option => ({
      key: "page-" + p.id,
      label: p.label,
      page: p.id,
      choose: go(p.id),
    });
    if (q === "")
      return [
        {
          label: "Quick Access",
          options: quick.flatMap((k) =>
            pages.filter((p) => p.id === k).map(pageOption),
          ),
        },
        {
          label: "Pages",
          options: pages.filter((p) => !quick.includes(p.id)).map(pageOption),
        },
      ].filter((g) => g.options.length > 0);
    return [
      { label: "Pages", options: matchPages(pages, q).map(pageOption) },
      ...(found?.results.groups ?? []).map((g) => ({
        label: g.label,
        more: g.more,
        options: g.hits.map((h) => ({
          key: g.label + h.id,
          label: h.name,
          detail: h.detail,
          page: g.page,
          choose: go(g.page, h.link),
        })),
      })),
    ].filter((g) => g.options.length > 0);
    // onOpen is new on every render of the shell and always does the same.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q, found, pages, quick]);
  const options = groups.flatMap((g) => g.options);
  const at = Math.min(active, Math.max(options.length - 1, 0));
  const waiting = q.length >= 2 && found?.q !== q && !error;
  useEffect(() => {
    list.current
      ?.querySelector('[aria-selected="true"]')
      ?.scrollIntoView({ block: "nearest" });
  }, [at]);
  function onKey(e: KeyboardEvent) {
    const last = options.length - 1;
    if (e.key === "ArrowDown") setActive(at >= last ? 0 : at + 1);
    else if (e.key === "ArrowUp") setActive(at <= 0 ? last : at - 1);
    else if (e.key === "Enter") options[at]?.choose();
    else return;
    e.preventDefault();
  }
  const unanswered = found?.q === q ? found.results.unanswered : [];
  const status = error
    ? error
    : waiting
      ? "Searching"
      : options.length === 0
        ? q.length === 1
          ? "Type one more letter to search everything"
          : "Nothing matches"
        : unanswered.length > 0
          ? "Not everything could be searched: " + unanswered.join(", ")
          : `${options.length} ${options.length === 1 ? "result" : "results"}`;
  let n = 0;
  return (
    <div className="global-search tenancy-search">
      <button
        ref={trigger}
        type="button"
        className="global-search-trigger"
        aria-label="Search This Tenant"
        aria-haspopup="dialog"
        aria-keyshortcuts="Control+K /"
        title="Search This Tenant (Ctrl+K)"
        onClick={show}
      >
        <Search size={16} aria-hidden="true" />
        <span>Search This Tenant</span>
        <kbd aria-hidden="true">Ctrl K</kbd>
      </button>
      <dialog
        ref={dialog}
        className="palette"
        aria-label={"Search " + name}
        onClose={() => trigger.current?.focus()}
        onMouseDown={(e) => {
          // A click on the backdrop closes it.
          if (e.target === dialog.current) close();
        }}
      >
        <div className="palette-box">
          <div className="palette-bar">
            <Search size={18} aria-hidden="true" />
            <input
              ref={input}
              role="combobox"
              aria-label={"Search " + name}
              aria-expanded={options.length > 0}
              aria-controls={id}
              aria-activedescendant={options[at] ? `${id}-${at}` : undefined}
              aria-autocomplete="list"
              placeholder={"Search " + name}
              autoComplete="off"
              spellCheck={false}
              maxLength={100}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={onKey}
            />
            <button
              type="button"
              className="icon-button"
              aria-label="Close search"
              onClick={close}
            >
              <X size={18} />
            </button>
          </div>
          <div
            className="palette-results"
            role="listbox"
            id={id}
            ref={list}
            aria-label="Search results"
          >
            {groups.map((g, gi) => (
              <div role="group" key={g.label} aria-labelledby={`${id}-g${gi}`}>
                <div
                  className="search-group"
                  id={`${id}-g${gi}`}
                  role="presentation"
                >
                  {g.label}
                  {g.more && <small> (first {g.options.length})</small>}
                </div>
                {g.options.map((o) => {
                  const i = n++;
                  const Icon = icons[o.page] ?? Search;
                  return (
                    <div
                      key={o.key}
                      id={`${id}-${i}`}
                      role="option"
                      aria-selected={i === at}
                      className={"search-option" + (i === at ? " active" : "")}
                      onMouseDown={(e) => {
                        e.preventDefault();
                        o.choose();
                      }}
                      onMouseMove={() => i !== at && setActive(i)}
                    >
                      <span className="search-option-icon">
                        <Icon size={16} aria-hidden="true" />
                      </span>
                      <span className="search-option-text">
                        <strong>{o.label}</strong>
                        {o.detail && <small>{o.detail}</small>}
                      </span>
                    </div>
                  );
                })}
              </div>
            ))}
          </div>
          <p className="search-status" role="status">
            {status}
          </p>
        </div>
      </dialog>
    </div>
  );
}

/** useTenantQuickAccess is the person's own favourite pages in this tenant,
 * in their order. */
export function useTenantQuickAccess(onError: (text: string) => void) {
  const [pages, setPages] = useState<string[]>([]);
  useEffect(() => {
    api<{ pages: string[] }>("/tenant/quick-access")
      .then((r) => setPages(r.pages))
      // Without it the tenant's pages still work; nothing to say.
      .catch(() => {});
  }, []);
  const save = async (next: string[]) => {
    const before = pages;
    setPages(next);
    try {
      setPages(
        (
          await api<{ pages: string[] }>("/tenant/quick-access", "PUT", {
            pages: next,
          })
        ).pages,
      );
    } catch (e) {
      setPages(before);
      onError(message(e));
    }
  };
  return { pages, save };
}

/** QuickStar adds the open page to Quick Access or takes it away. */
export function QuickStar({
  page,
  quick,
  onChange,
}: {
  page: TenantPage;
  quick: string[];
  onChange: (next: string[]) => void;
}) {
  const on = quick.includes(page.id);
  return (
    <button
      type="button"
      className="icon-button tenancy-star"
      aria-pressed={on}
      aria-label={`Quick Access: ${page.label}`}
      title={on ? "Remove from Quick Access" : "Add to Quick Access"}
      onClick={() =>
        onChange(on ? quick.filter((p) => p !== page.id) : [...quick, page.id])
      }
    >
      <Star size={20} aria-hidden="true" fill={on ? "currentColor" : "none"} />
    </button>
  );
}

/** ArrangeQuick changes the order of Quick Access. */
export function ArrangeQuick({
  pages,
  quick,
  onChange,
}: {
  pages: TenantPage[];
  quick: string[];
  onChange: (next: string[]) => void;
}) {
  const [open, setOpen] = useState(false);
  const move = (i: number, by: number) => {
    const next = [...quick];
    [next[i], next[i + by]] = [next[i + by], next[i]];
    onChange(next);
  };
  return (
    <>
      <button
        type="button"
        className="icon-button tenancy-arrange"
        aria-label="Arrange Quick Access"
        title="Arrange Quick Access"
        onClick={() => setOpen(true)}
      >
        <SlidersHorizontal size={16} aria-hidden="true" />
      </button>
      {open &&
        createPortal(
          <Modal title="Arrange Quick Access" onClose={() => setOpen(false)}>
            <ol className="tenancy-quick">
              {quick.map((id, i) => {
                const label = pages.find((p) => p.id === id)?.label ?? id;
                return (
                  <li key={id}>
                    <span>{label}</span>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={"Move Up: " + label}
                      disabled={i === 0}
                      onClick={() => move(i, -1)}
                    >
                      <ArrowUp size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={"Move Down: " + label}
                      disabled={i === quick.length - 1}
                      onClick={() => move(i, 1)}
                    >
                      <ArrowDown size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={"Remove: " + label}
                      onClick={() => {
                        if (quick.length === 1) setOpen(false);
                        onChange(quick.filter((p) => p !== id));
                      }}
                    >
                      <X size={16} aria-hidden="true" />
                    </button>
                  </li>
                );
              })}
            </ol>
          </Modal>,
          // Outside the sidebar, whose buttons are drawn as its pages.
          document.body,
        )}
    </>
  );
}
