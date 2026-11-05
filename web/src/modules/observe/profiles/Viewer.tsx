// ProfileViewer is the one profile view the Profiles page, Explore and the
// Flame Graph panel share: search, zoom with a breadcrumb back, the flame
// graph and the Top Table. It reports when the person is looking closely
// (hovering, zoomed or with a function chosen) so live refreshes wait.
import { useEffect, useMemo, useState } from "react";
import { Search } from "lucide-react";
import FlameGraph, { useWidth } from "./FlameGraph";
import TopTable from "./TopTable";
import {
  findPath,
  formatProfileValue,
  layout,
  matching,
  pathOf,
  shareText,
  viewOf,
  type FlameData,
} from "./flame";

export type ViewerMode = "both" | "flame" | "table";

export default function ProfileViewer({
  data,
  title,
  height = 520,
  mode: initialMode = "both",
  search,
  onSearch,
  onPause,
}: {
  data: FlameData;
  title: string;
  height?: number;
  mode?: ViewerMode;
  // A controlled search (the Profiles page keeps it in the address).
  search?: string;
  onSearch?: (q: string) => void;
  onPause?: (paused: boolean) => void;
}) {
  const [wrap, width] = useWidth<HTMLDivElement>();
  const l = useMemo(() => layout(data), [data]);
  const [zoom, setZoom] = useState<string[]>([]);
  const [own, setOwn] = useState("");
  const q = search ?? own;
  const setQ = onSearch ?? setOwn;
  const [chosen, setChosen] = useState<string | null>(null);
  const [hover, setHover] = useState(false);
  const [mode, setMode] = useState<ViewerMode>(initialMode);
  // Zoom is a path of labels, so it holds across new data of one stack.
  const focus = findPath(l, zoom);
  const view = useMemo(() => viewOf(l, focus), [l, focus]);
  const found = useMemo(
    () =>
      chosen ? matching(l, chosen, true) : q.trim() ? matching(l, q) : null,
    [l, chosen, q],
  );
  const paused = hover || focus >= 0 || chosen !== null;
  useEffect(() => {
    onPause?.(paused);
  }, [paused, onPause]);
  useEffect(() => () => onPause?.(false), [onPause]);
  const choose = (label: string | null) => {
    setChosen(label);
    if (!label) return;
    // One call site: zoom straight to it; several: mark them all.
    const hits = matching(l, label, true).hits;
    if (hits.size === 1) setZoom(pathOf(l, [...hits][0]));
  };
  const crumbs = focus >= 0 ? pathOf(l, focus) : [];
  const side = width >= 1000 && mode === "both";
  const empty = !l.boxes.length || (l.total <= 0 && l.totalRight <= 0);
  if (empty)
    return (
      <p className="muted ox-pad" role="status">
        No profile samples for this selection.
      </p>
    );
  return (
    <div className="ox-profile" ref={wrap}>
      <div className="ox-profile-tools">
        <label className="ox-profile-search">
          <span className="sr-only">Search Functions</span>
          <Search size={15} aria-hidden="true" />
          <input
            type="search"
            value={q}
            placeholder="Search functions"
            onChange={(e) => {
              setChosen(null);
              setQ(e.target.value);
            }}
          />
        </label>
        {found && (
          <span className="muted ox-small" role="status">
            {found.hits.size} {found.hits.size === 1 ? "match" : "matches"},{" "}
            {formatProfileValue(found.total, l.unit)} (
            {shareText(found.total, l.total)})
          </span>
        )}
        {chosen && (
          <button type="button" onClick={() => setChosen(null)}>
            Clear Chosen Function
          </button>
        )}
        <div
          className="button-row ox-profile-mode"
          role="group"
          aria-label="Show"
        >
          <button
            type="button"
            aria-pressed={mode === "both"}
            onClick={() => setMode("both")}
          >
            Both
          </button>
          <button
            type="button"
            aria-pressed={mode === "flame"}
            onClick={() => setMode("flame")}
          >
            Flame Graph
          </button>
          <button
            type="button"
            aria-pressed={mode === "table"}
            onClick={() => setMode("table")}
          >
            Top Table
          </button>
        </div>
      </div>
      {mode !== "table" && (
        <nav className="ox-flame-crumbs" aria-label="Zoom">
          <ol>
            <li>
              <button
                type="button"
                className="text-button"
                aria-current={focus < 0 ? "true" : undefined}
                onClick={() => setZoom([])}
              >
                All
              </button>
            </li>
            {crumbs.slice(1).map((c, i) => (
              <li key={i}>
                <button
                  type="button"
                  className="text-button"
                  aria-current={i === crumbs.length - 2 ? "true" : undefined}
                  title={c}
                  onClick={() => setZoom(crumbs.slice(0, i + 2))}
                >
                  {c.length > 48 ? "…" + c.slice(-47) : c}
                </button>
              </li>
            ))}
          </ol>
          {focus >= 0 && (
            <button type="button" onClick={() => setZoom([])}>
              Reset Zoom
            </button>
          )}
          {l.diff && (
            <span className="ox-flame-key muted ox-small">
              <span className="ox-key-swatch worse" aria-hidden="true" /> More
              in Comparison
              <span className="ox-key-swatch better" aria-hidden="true" /> Less
              in Comparison
            </span>
          )}
        </nav>
      )}
      <div className={"ox-profile-body" + (side ? " side" : "")}>
        {mode !== "flame" && (
          <TopTable
            layout={l}
            selected={chosen}
            onSelect={choose}
            maxHeight={
              side || mode === "table" ? height : Math.min(320, height)
            }
          />
        )}
        {mode !== "table" && (
          <FlameGraph
            layout={l}
            view={view}
            hits={found?.hits ?? null}
            marked={null}
            onZoom={(i) => setZoom(i < 0 ? [] : pathOf(l, i))}
            onHover={setHover}
            maxHeight={height}
            label={`${title}: flame graph of ${l.boxes.length} stack frames`}
          />
        )}
      </div>
    </div>
  );
}
