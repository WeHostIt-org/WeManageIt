import { useEffect, useId, useRef, useState } from "react";
import { Search } from "lucide-react";
import { api, type SearchResult } from "../../lib/api";
import { kindLabels } from "./Resources";

export type Destination =
  { kind: "page"; page: string } | { kind: "result"; result: SearchResult };

const groupLabel = (r: SearchResult) =>
  r.kind === "service"
    ? "Stack service"
    : r.kind === "container"
      ? "Container"
      : r.kind === "website"
        ? "Website"
        : kindLabels[r.kind];

// GlobalSearch searches pages, resources, websites, stack services and
// containers.
// Press / or Ctrl+K to focus it.
export default function GlobalSearch({
  pages,
  onOpen,
}: {
  pages: string[];
  onOpen: (d: Destination) => void;
}) {
  const [query, setQuery] = useState(""),
    [results, setResults] = useState<SearchResult[]>([]),
    [notes, setNotes] = useState(""),
    [open, setOpen] = useState(false),
    [active, setActive] = useState(0),
    [loading, setLoading] = useState(false);
  const input = useRef<HTMLInputElement>(null),
    id = useId();
  useEffect(() => {
    const focus = (e: KeyboardEvent) => {
      const typing =
        e.target instanceof HTMLElement &&
        (e.target.isContentEditable ||
          ["INPUT", "TEXTAREA", "SELECT"].includes(e.target.tagName));
      if (
        (e.key === "k" && (e.ctrlKey || e.metaKey)) ||
        (e.key === "/" && !typing)
      ) {
        e.preventDefault();
        input.current?.focus();
        input.current?.select();
      }
    };
    window.addEventListener("keydown", focus);
    return () => window.removeEventListener("keydown", focus);
  }, []);
  const term = query.trim();
  useEffect(() => {
    setActive(0);
    if (term.length < 2) {
      setResults([]);
      setNotes("");
      return;
    }
    let current = true;
    setLoading(true);
    const timer = setTimeout(async () => {
      try {
        const found = await api<{
          results: SearchResult[];
          truncated: boolean;
          unreachable: string[];
        }>("/search?q=" + encodeURIComponent(term));
        if (!current) return;
        setResults(found.results);
        setNotes(
          [
            found.truncated ? "Showing the first 20 of each kind." : "",
            found.unreachable.length
              ? `Containers on ${found.unreachable.join(", ")} could not be searched.`
              : "",
          ]
            .filter(Boolean)
            .join(" "),
        );
      } catch (e) {
        if (current) {
          setResults([]);
          setNotes(e instanceof Error ? e.message : "Search failed");
        }
      } finally {
        if (current) setLoading(false);
      }
    }, 200);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [term]);
  const matchingPages = term
    ? pages.filter((p) => p.toLowerCase().includes(term.toLowerCase()))
    : [];
  const options: Destination[] = [
    ...matchingPages.map((page) => ({ kind: "page" as const, page })),
    ...results.map((result) => ({ kind: "result" as const, result })),
  ];
  function choose(d: Destination) {
    onOpen(d);
    setOpen(false);
    setQuery("");
    input.current?.blur();
  }
  const optionId = (i: number) => `${id}-option-${i}`;
  // Options keep their overall index for keyboard selection.
  const groups: [string, { option: Destination; index: number }[]][] = [];
  options.forEach((option, index) => {
    const label = option.kind === "page" ? "Page" : groupLabel(option.result);
    if (groups.at(-1)?.[0] !== label) groups.push([label, []]);
    groups.at(-1)![1].push({ option, index });
  });
  return (
    <div className="global-search">
      <Search size={16} />
      <input
        ref={input}
        role="combobox"
        aria-label="Search the workspace"
        aria-expanded={open && term.length > 0}
        aria-controls={id}
        aria-activedescendant={
          open && options[active] ? optionId(active) : undefined
        }
        aria-autocomplete="list"
        placeholder="Search…"
        value={query}
        onChange={(e) => {
          setQuery(e.target.value);
          setOpen(true);
        }}
        onFocus={() => setOpen(true)}
        // Options take clicks on mousedown without moving focus, so blur closes.
        onBlur={() => setOpen(false)}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown") {
            e.preventDefault();
            setActive((a) => Math.min(options.length - 1, a + 1));
          } else if (e.key === "ArrowUp") {
            e.preventDefault();
            setActive((a) => Math.max(0, a - 1));
          } else if (e.key === "Enter" && options[active]) {
            e.preventDefault();
            choose(options[active]);
          } else if (e.key === "Escape") {
            setOpen(false);
            input.current?.blur();
          }
        }}
      />
      <kbd>/</kbd>
      {open && term.length > 0 && (
        <div className="search-results">
          <div role="listbox" id={id} aria-label="Search results">
            {groups.map(([label, entries]) => (
              <div
                role="group"
                key={label}
                aria-labelledby={id + "-" + label.replace(/W/g, "")}
              >
                <div
                  className="search-group"
                  id={id + "-" + label.replace(/W/g, "")}
                  role="presentation"
                >
                  {label}
                </div>
                {entries.map(({ option: o, index: i }) => (
                  <div
                    key={
                      o.kind === "page"
                        ? "page" + o.page
                        : o.result.kind + o.result.id
                    }
                    id={optionId(i)}
                    role="option"
                    aria-selected={i === active}
                    className={
                      i === active ? "search-option active" : "search-option"
                    }
                    onMouseDown={(e) => {
                      e.preventDefault();
                      choose(o);
                    }}
                    onMouseEnter={() => setActive(i)}
                  >
                    {o.kind === "page" ? (
                      <strong>{o.page}</strong>
                    ) : (
                      <>
                        <strong>{o.result.name}</strong>
                        <small>
                          {[o.result.context, o.result.detail]
                            .filter(Boolean)
                            .join(" · ")}
                        </small>
                      </>
                    )}
                  </div>
                ))}
              </div>
            ))}
          </div>
          <p className="search-status" role="status">
            {term.length < 2
              ? options.length
                ? ""
                : "Type at least 2 characters."
              : loading
                ? "Searching…"
                : options.length
                  ? notes
                  : notes || "No matches."}
          </p>
        </div>
      )}
    </div>
  );
}
