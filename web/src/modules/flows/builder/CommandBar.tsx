import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Search } from "lucide-react";

// The Builder's command bar (Ctrl K or ⌘ K while the Builder has focus):
// Flow actions, going to a node and adding one. It is not Global Search,
// which keeps Ctrl K everywhere else; its last row hands what you typed
// over to Global Search.

export type Command = {
  id: string;
  group: "Actions" | "Go to Node" | "Add Node";
  label: string;
  // hint is shown after the label: a node's type, why a node matches.
  hint?: string;
  keywords?: string;
  shortcut?: string;
  icon?: ReactNode;
  run: () => void;
};

const groups: Command["group"][] = ["Go to Node", "Actions", "Add Node"];

// matchCommands filters and orders commands for a query: every word must
// appear in the label, hint or keywords; labels that start with the query
// come first. With no query, Actions show first and nodes are left out.
export function matchCommands(query: string, all: Command[], limit = 8) {
  const q = query.trim().toLowerCase();
  if (!q) return all.filter((c) => c.group === "Actions");
  const words = q.split(/\s+/);
  const scored: { c: Command; score: number }[] = [];
  for (const c of all) {
    const label = c.label.toLowerCase();
    const text = [label, c.hint, c.keywords].join(" ").toLowerCase();
    if (!words.every((w) => text.includes(w))) continue;
    const score = label.startsWith(q)
      ? 0
      : label.split(/\W+/).some((w) => w.startsWith(words[0]))
        ? 1
        : label.includes(q)
          ? 2
          : 3;
    scored.push({ c, score });
  }
  scored.sort((a, b) => a.score - b.score);
  const out: Command[] = [];
  for (const g of groups) {
    const inGroup = scored.filter((s) => s.c.group === g).map((s) => s.c);
    out.push(...inGroup.slice(0, g === "Actions" ? limit : 6));
  }
  return out;
}

export function CommandBar({
  commands,
  onSearchEverything,
  onClose,
}: {
  commands: Command[];
  onSearchEverything?: (query: string) => void;
  onClose: () => void;
}) {
  const [query, setQuery] = useState("");
  const [at, setAt] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const list = useMemo(() => {
    const found = matchCommands(query, commands);
    if (onSearchEverything && query.trim())
      found.push({
        id: "global-search",
        group: "Actions",
        label: `Search Everything for "${query.trim()}"`,
        hint: "Global Search",
        icon: <Search size={15} />,
        run: () => onSearchEverything(query.trim()),
      });
    return found;
  }, [query, commands, onSearchEverything]);
  useEffect(() => input.current?.focus(), []);
  useEffect(() => setAt(0), [query]);
  const pick = (c: Command | undefined) => {
    if (!c) return;
    onClose();
    c.run();
  };
  let last = "";
  return (
    <div
      className="cb-backdrop"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        className="cb-bar"
        role="dialog"
        aria-modal="true"
        aria-label="Builder Commands"
        onKeyDown={(e) => {
          e.stopPropagation();
          if (e.key === "Escape") {
            e.preventDefault();
            onClose();
          } else if (e.key === "ArrowDown") {
            e.preventDefault();
            setAt((i) => Math.min(list.length - 1, i + 1));
          } else if (e.key === "ArrowUp") {
            e.preventDefault();
            setAt((i) => Math.max(0, i - 1));
          } else if (e.key === "Enter") {
            e.preventDefault();
            pick(list[at]);
          }
        }}
      >
        <div className="cb-query">
          <span className="cb-scope">Builder</span>
          <input
            ref={input}
            value={query}
            placeholder="Type a command or a node name…"
            aria-label="Command or node"
            role="combobox"
            aria-expanded="true"
            aria-controls="cb-list"
            aria-activedescendant={list[at] ? "cb-" + list[at].id : undefined}
            onChange={(e) => setQuery(e.target.value)}
          />
        </div>
        <div className="cb-list" id="cb-list" role="listbox">
          {!list.length && (
            <p className="cb-empty muted small">Nothing matches.</p>
          )}
          {list.map((c, i) => {
            const head = c.group !== last && c.id !== "global-search";
            last = c.group;
            return (
              <div key={c.id}>
                {head && <div className="cb-group">{c.group}</div>}
                <div
                  id={"cb-" + c.id}
                  role="option"
                  aria-selected={i === at}
                  className={"cb-item" + (i === at ? " active" : "")}
                  onMouseMove={() => setAt(i)}
                  onClick={() => pick(c)}
                >
                  <span className="cb-icon" aria-hidden="true">
                    {c.icon}
                  </span>
                  <span className="cb-label">{c.label}</span>
                  {c.hint && <span className="cb-hint">{c.hint}</span>}
                  {c.shortcut && (
                    <span className="cb-keys">
                      {c.shortcut.split(" ").map((k) => (
                        <kbd key={k}>{k}</kbd>
                      ))}
                    </span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
        <div className="cb-foot muted small">
          <span>
            <kbd>↑</kbd>
            <kbd>↓</kbd> Move
          </span>
          <span>
            <kbd>Enter</kbd> Run
          </span>
          <span>
            <kbd>Esc</kbd> Close
          </span>
        </div>
      </div>
    </div>
  );
}
