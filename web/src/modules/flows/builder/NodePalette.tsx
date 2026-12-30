import { forwardRef, useMemo, useState } from "react";
import { ChevronDown, ChevronRight, Search } from "lucide-react";
import {
  groupLabels,
  groupOrder,
  paletteEntries,
  type NodeSpec,
  type PaletteEntry,
} from "./graph";
import { loadFolded, saveFolded, toggled } from "./folded";
import { NodeIcon } from "./icons";
import { HelpTip } from "../../../components/HelpTip";

export const DRAG_TYPE = "application/x-wmi-node-type";
// DRAG_OPERATION carries the operation of a plugin node's entry.
export const DRAG_OPERATION = "application/x-wmi-node-operation";

// NodePalette lists the node types to add, grouped and searchable. Items
// drag onto the canvas, or a click (Enter on the search) adds one. Plugin
// nodes sit under their plugin's name; a search also lists each of their
// operations on its own, which adds the node with that operation chosen.
// Categories fold, and stay as the person left them; a search opens them
// all.
const NodePalette = forwardRef<
  HTMLInputElement,
  {
    specs: NodeSpec[];
    onPick: (spec: NodeSpec, parameters?: Record<string, unknown>) => void;
    // heading replaces the search hint, for example when connecting.
    heading?: string;
    onClose?: () => void;
  }
>(function NodePalette({ specs, onPick, heading, onClose }, ref) {
  const [query, setQuery] = useState("");
  const [folded, setFolded] = useState(loadFolded);
  const fold = (group: string) => {
    const next = toggled(folded, group);
    setFolded(next);
    saveFolded(next);
  };
  const groups = useMemo(() => {
    const hits = paletteEntries(specs, query);
    const sub = (e: PaletteEntry) =>
      e.spec.plugin ? e.spec.plugin.name + " " + (e.spec.subgroup ?? "") : "";
    const out = new Map<string, PaletteEntry[]>();
    for (const e of [...hits].sort(
      (a, b) =>
        groupOrder(a.spec.group) - groupOrder(b.spec.group) ||
        sub(a).localeCompare(sub(b)) ||
        a.spec.title.localeCompare(b.spec.title) ||
        (a.operation?.title ?? "").localeCompare(b.operation?.title ?? ""),
    ))
      (
        out.get(e.spec.group) ?? out.set(e.spec.group, []).get(e.spec.group)!
      ).push(e);
    return [...out.entries()];
  }, [specs, query]);
  const first = groups[0]?.[1][0];
  const pick = (e: PaletteEntry) => {
    onPick(e.spec, e.operation ? { operation: e.operation.id } : undefined);
    setQuery("");
  };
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
              pick(first);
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
            <h4>
              <button
                type="button"
                className="bn-palette-fold"
                aria-expanded={!!query || !folded.has(group)}
                disabled={!!query}
                onClick={() => fold(group)}
              >
                {!query && folded.has(group) ? (
                  <ChevronRight size={14} aria-hidden="true" />
                ) : (
                  <ChevronDown size={14} aria-hidden="true" />
                )}
                {groupLabels[group] ?? group}
                <span className="bn-palette-count">{list.length}</span>
              </button>
            </h4>
            <ul hidden={!query && folded.has(group)}>
              {list.map((e, i) => {
                const s = e.spec;
                const heading =
                  s.plugin &&
                  group === "plugin" &&
                  list[i - 1]?.spec.plugin?.id !== s.plugin.id
                    ? s.plugin.name
                    : "";
                return (
                  <li key={s.type + (e.operation ? "#" + e.operation.id : "")}>
                    {heading && <p className="bn-palette-sub">{heading}</p>}
                    <button
                      type="button"
                      className={
                        "bn-palette-item" +
                        (e === first && query ? " first" : "")
                      }
                      draggable
                      title={e.operation?.description || s.description}
                      onDragStart={(ev) => {
                        ev.dataTransfer.setData(DRAG_TYPE, s.type);
                        if (e.operation)
                          ev.dataTransfer.setData(
                            DRAG_OPERATION,
                            e.operation.id,
                          );
                        ev.dataTransfer.effectAllowed = "copy";
                      }}
                      onClick={() => pick(e)}
                    >
                      <NodeIcon type={s.type} group={s.group} icon={s.icon} />
                      <span>
                        <strong>
                          {e.operation
                            ? `${s.title}: ${e.operation.title}`
                            : s.title}
                        </strong>
                        <HelpTip as="small" doc="flows.builder">
                          {e.operation?.description || s.description}
                        </HelpTip>
                      </span>
                    </button>
                  </li>
                );
              })}
            </ul>
          </section>
        ))}
      </div>
    </div>
  );
});

export default NodePalette;
