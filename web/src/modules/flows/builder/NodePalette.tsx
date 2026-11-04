import { forwardRef, useMemo, useState } from "react";
import { Search } from "lucide-react";
import { groupLabels, groupOrder, type NodeSpec } from "./graph";
import { NodeIcon } from "./icons";

export const DRAG_TYPE = "application/x-wmi-node-type";

// NodePalette lists the node types to add, grouped and searchable. Items
// drag onto the canvas, or a click (Enter on the search) adds one.
const NodePalette = forwardRef<
  HTMLInputElement,
  {
    specs: NodeSpec[];
    onPick: (spec: NodeSpec) => void;
    // heading replaces the search hint, for example when connecting.
    heading?: string;
    onClose?: () => void;
  }
>(function NodePalette({ specs, onPick, heading, onClose }, ref) {
  const [query, setQuery] = useState("");
  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    const hits = specs.filter(
      (s) =>
        !q ||
        s.title.toLowerCase().includes(q) ||
        s.type.toLowerCase().includes(q) ||
        s.description.toLowerCase().includes(q) ||
        (groupLabels[s.group] ?? s.group).toLowerCase().includes(q),
    );
    const out = new Map<string, NodeSpec[]>();
    for (const s of [...hits].sort(
      (a, b) =>
        groupOrder(a.group) - groupOrder(b.group) ||
        a.title.localeCompare(b.title),
    ))
      (out.get(s.group) ?? out.set(s.group, []).get(s.group)!).push(s);
    return [...out.entries()];
  }, [specs, query]);
  const first = groups[0]?.[1][0];
  return (
    <div className="bn-palette-inner">
      <label className="bn-search">
        <Search size={15} aria-hidden="true" />
        <input
          ref={ref}
          type="search"
          value={query}
          placeholder="Search nodes"
          aria-label="Search nodes"
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && first) {
              e.preventDefault();
              onPick(first);
              setQuery("");
            }
            if (e.key === "Escape") {
              if (query) setQuery("");
              else onClose?.();
            }
          }}
        />
        <kbd aria-hidden="true">/</kbd>
      </label>
      {heading && <p className="bn-palette-heading">{heading}</p>}
      <div className="bn-palette-list" aria-label="Node types">
        {groups.length === 0 && (
          <p className="muted small">No node matches “{query}”.</p>
        )}
        {groups.map(([group, list]) => (
          <section key={group} aria-label={groupLabels[group] ?? group}>
            <h4>{groupLabels[group] ?? group}</h4>
            <ul>
              {list.map((s) => (
                <li key={s.type}>
                  <button
                    type="button"
                    className={
                      "bn-palette-item" + (s === first && query ? " first" : "")
                    }
                    draggable
                    title={s.description}
                    onDragStart={(e) => {
                      e.dataTransfer.setData(DRAG_TYPE, s.type);
                      e.dataTransfer.effectAllowed = "copy";
                    }}
                    onClick={() => {
                      onPick(s);
                      setQuery("");
                    }}
                  >
                    <NodeIcon type={s.type} group={s.group} />
                    <span>
                      <strong>{s.title}</strong>
                      <small>{s.description}</small>
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </div>
  );
});

export default NodePalette;
