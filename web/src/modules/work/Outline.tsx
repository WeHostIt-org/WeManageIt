// The levels above a board's issues: the outline of a project's initiatives
// and epics beside its board, and the heading of the one whose board is open.
// The address names what the board shows with ?in=: initiatives, none (epics
// in no initiative) or the key of an initiative or epic; without it the board
// shows its issues.
import { useState } from "react";
import {
  ChevronDown,
  ChevronRight,
  Layers,
  Mountain,
  PanelRight,
  SquareKanban,
} from "lucide-react";
import { issueHash, type OutlineItem } from "./model";
import { dragLevel, levelIn, outlineTree, type OutlineNode } from "./board";
import { hashWith } from "./panel";
import { ProjectBadge } from "./ProjectBadge";
import { TypeMark } from "./marks";
import { useWorkHash } from "./store";

/** inHash is the address of the same page with another level's board. */
const inHash = (at: string) => hashWith(location.hash, { in: at });

/** BoardOutline lists the initiatives with their epics. Choosing one shows
 * its board; a card or an epic dropped on the one it should be in moves it
 * there. */
export function BoardOutline({
  items,
  projectKey,
  at,
  truncated,
  onParent,
}: {
  items: OutlineItem[];
  projectKey: string;
  /** at is what the board shows, as the address names it. */
  at: string;
  truncated: boolean;
  onParent: (key: string, parent: string) => void;
}) {
  useWorkHash();
  const { top, loose } = outlineTree(items);
  // Those folded, or opened when they start folded: a done initiative does.
  const [turned, setTurned] = useState<string[]>([]);
  // What a dragged card or epic is over.
  const [over, setOver] = useState("");
  const target = (id: string, level: number, parent: string) => ({
    className: "work-outline-row" + (over === id ? " is-over" : ""),
    onDragOver: (e: React.DragEvent) => {
      if (!levelIn(e.dataTransfer.types, level)) return;
      e.preventDefault();
      setOver(id);
    },
    onDragLeave: (e: React.DragEvent) =>
      !e.currentTarget.contains(e.relatedTarget as Node) && setOver(""),
    onDrop: (e: React.DragEvent) => {
      setOver("");
      if (!levelIn(e.dataTransfer.types, level)) return;
      e.preventDefault();
      const key = e.dataTransfer.getData("text/plain");
      const was = items.find((x) => x.key === key);
      const now = items.find((x) => x.key === parent)?.id ?? "";
      if (key && (!was || was.parentId !== now)) onParent(key, parent);
    },
  });
  const row = (n: OutlineNode) => {
    const { item: x, children } = n;
    const folded = turned.includes(x.id) !== (x.statusCategory === "done");
    const all = x.open + x.done;
    return (
      <li key={x.id}>
        <div {...target(x.id, x.level - 1, x.key)}>
          {children.length > 0 ? (
            <button
              type="button"
              className="work-outline-fold"
              aria-expanded={!folded}
              aria-label={`Epics of ${x.summary}`}
              onClick={() =>
                setTurned(
                  turned.includes(x.id)
                    ? turned.filter((t) => t !== x.id)
                    : [...turned, x.id],
                )
              }
            >
              {folded ? (
                <ChevronRight size={16} aria-hidden="true" />
              ) : (
                <ChevronDown size={16} aria-hidden="true" />
              )}
            </button>
          ) : (
            x.level > 1 && <span className="work-outline-fold" />
          )}
          <a
            href={inHash(x.key)}
            aria-current={at === x.key ? "page" : undefined}
            draggable={x.canEdit && x.level === 1}
            onDragStart={(e) => {
              e.dataTransfer.setData("text/plain", x.key);
              e.dataTransfer.setData(dragLevel(x.level), x.key);
              e.dataTransfer.effectAllowed = "move";
            }}
          >
            {x.projectKey === projectKey ? (
              <TypeMark icon={x.typeIcon} name={x.typeName} />
            ) : (
              <>
                <ProjectBadge projectKey={x.projectKey} />
                <span className="sr-only">In {x.projectKey}: </span>
              </>
            )}
            <span className="work-outline-name">{x.summary}</span>
            {all > 0 && (
              <small title={`${x.done} of ${all} done`}>
                <span aria-hidden="true">
                  {x.done}/{all}
                </span>
                <span className="sr-only">
                  , {x.done} of {all} done
                </span>
              </small>
            )}
          </a>
        </div>
        {children.length > 0 && !folded && <ul>{children.map(row)}</ul>}
      </li>
    );
  };
  return (
    <nav className="work-outline" aria-label="Initiatives and Epics">
      <ul>
        <li>
          <div className="work-outline-row">
            <a href={inHash("")} aria-current={at ? undefined : "page"}>
              <SquareKanban size={18} aria-hidden="true" />
              <span className="work-outline-name">All Issues</span>
            </a>
          </div>
        </li>
        <li>
          <div className="work-outline-row">
            <a
              href={inHash("initiatives")}
              aria-current={at === "initiatives" ? "page" : undefined}
            >
              <Mountain size={18} aria-hidden="true" />
              <span className="work-outline-name">All Initiatives</span>
            </a>
          </div>
        </li>
        {top.map(row)}
        {(loose.length > 0 || top.length > 0) && (
          <li>
            <div {...target("none", 1, "")}>
              <a
                href={inHash("none")}
                aria-current={at === "none" ? "page" : undefined}
              >
                <Layers size={18} aria-hidden="true" />
                <span className="work-outline-name">No Initiative</span>
              </a>
            </div>
            {loose.length > 0 && <ul>{loose.map(row)}</ul>}
          </li>
        )}
      </ul>
      {truncated && (
        <p className="help-text">
          These are the first 2,000 initiatives and epics.
        </p>
      )}
    </nav>
  );
}

/** ScopeHead names the initiative or epic whose board is open, with the way
 * up, its status and how much of it is done. */
export function ScopeHead({
  items,
  item: x,
  at,
  projectKey,
}: {
  items: OutlineItem[];
  item?: OutlineItem;
  at: string;
  projectKey: string;
}) {
  if (at === "initiatives") return <h3 className="work-scope">Initiatives</h3>;
  if (at === "none")
    return <h3 className="work-scope">Epics in No Initiative</h3>;
  if (!x) return null;
  const up = items.find((i) => i.id === x.parentId);
  const all = x.open + x.done;
  return (
    <div className="work-scope">
      <nav aria-label="Path">
        <a href={inHash("initiatives")}>Initiatives</a>
        <ChevronRight size={14} aria-hidden="true" />
        {up ? (
          <a href={inHash(up.key)}>{up.summary}</a>
        ) : (
          x.level === 1 && <a href={inHash("none")}>No Initiative</a>
        )}
        {(up || x.level === 1) && <ChevronRight size={14} aria-hidden="true" />}
      </nav>
      <h3>
        <TypeMark icon={x.typeIcon} name={x.typeName} />
        {x.summary}
        {x.projectKey !== projectKey && (
          <ProjectBadge projectKey={x.projectKey} />
        )}
      </h3>
      <span className={"badge work-status " + x.statusCategory}>
        {x.statusName}
      </span>
      {all > 0 && (
        <div className="work-lane-epic">
          <progress
            className="work-done-bar"
            aria-label={`${x.key} progress`}
            max={all}
            value={x.done}
          />
          <span className="work-muted">
            {x.done} of {all} done
          </span>
        </div>
      )}
      <a className="work-scope-open" href={issueHash(x.key)}>
        <PanelRight size={16} aria-hidden="true" />
        Details
      </a>
    </div>
  );
}
