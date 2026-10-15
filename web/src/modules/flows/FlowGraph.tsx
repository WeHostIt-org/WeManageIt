import { useRef, useState, type PointerEvent, type ReactNode } from "react";
import {
  ChevronDown,
  ChevronRight,
  Code2,
  ExternalLink,
  GitBranch,
  GitFork,
  Layers,
  ListOrdered,
  Puzzle,
  Plus,
  Repeat,
  StickyNote,
  Trash2,
  Workflow,
  Zap,
} from "lucide-react";
import { Markdown } from "../actions/ResultView";
import {
  children,
  runtimeOf,
  typeLabels,
  type Group,
  type Note,
  type OpenFlow,
  type Step,
  type StepRun,
} from "./model";

// A list is the root (owner null) or a child list of a step.
export type ListKey = { owner: string | null; child: number };

const icons = {
  rawscript: Code2,
  script: Zap,
  flow: Workflow,
  forloopflow: Repeat,
  whileloopflow: Repeat,
  branchone: GitBranch,
  branchall: GitFork,
  identity: ListOrdered,
  plugin: Puzzle,
};

// canonical turns a run record's path into its node's: loop iterations and
// parallel branches collapse onto the step.
export const canonical = (path: string) => path.replace(/\[\d+\]/g, "");

// A mocked step returned its pinned result without running: not a success.
const tone = (state?: string) =>
  state === "succeeded" || state === "cached"
    ? "good"
    : state === "mocked"
      ? "warn"
      : state === "failed" || state === "cancelled"
        ? "bad"
        : state === "running"
          ? "warn"
          : "neutral";

function detail(s: Step, runtimeLabel: (id: string) => string): string {
  const v = s.value;
  switch (v.type) {
    case "rawscript":
      return runtimeLabel(runtimeOf(v));
    case "script":
      return v.path ? `Action ${v.path}` : "Choose an Action";
    case "flow":
      return v.path ? `Flow ${v.path}` : "Choose a Flow";
    case "forloopflow":
      return (
        "for each in " +
        (v.iterator?.type === "javascript"
          ? v.iterator.expr
          : JSON.stringify(v.iterator?.value ?? []))
      );
    case "whileloopflow":
      return "until a stop condition";
    case "branchone":
      return `${(v.branches ?? []).length} conditions and a default`;
    case "branchall":
      return `${(v.branches ?? []).length} branches${v.parallel ? ", in parallel" : ""}`;
  }
  return s.suspend ? "Waits for an approval" : "the previous result";
}

function badges(s: Step): string[] {
  const out: string[] = [];
  if (s.retry?.constant?.attempts || s.retry?.exponential?.attempts)
    out.push("retry");
  if (s.timeout) out.push(`timeout ${s.timeout}s`);
  if (s.cache_ttl) out.push("cached");
  if (s.sleep) out.push("sleep");
  if (s.skip_if) out.push("skip if");
  if (s.stop_after_if) out.push("stop if");
  if (s.continue_on_error) out.push("continues on error");
  if (s.suspend) out.push("approval");
  if (s.mock?.enabled) out.push("mocked in tests");
  if (s.value.type === "forloopflow" && s.value.parallel) out.push("parallel");
  return out;
}

export type GraphProps = {
  flow: OpenFlow;
  // edit is false for run views and expanded subflows.
  edit: boolean;
  selected: string[];
  onSelect: (id: string, additive: boolean) => void;
  onInsert?: (list: ListKey, index: number) => void;
  // runs are a run's step records by canonical path.
  runs?: Record<string, StepRun[]>;
  runtimeLabel: (id: string) => string;
  // describe replaces a step's detail line, for graphs that are not flows.
  describe?: (step: Step) => string | undefined;
  onGroups?: (groups: Group[]) => void;
  onNotes?: (notes: Note[]) => void;
  // subflows are expanded subflow definitions by step ID.
  subflows?: Record<string, OpenFlow | "loading" | string>;
  onExpand?: (step: Step) => void;
  onOpenFlow?: (name: string) => void;
};

// FlowGraph draws a flow top-down: steps in order, loops and branches as
// boxes holding their own lists, groups around consecutive steps, and
// sticky notes on the canvas.
export default function FlowGraph(props: GraphProps) {
  const { flow, edit } = props;
  const canvas = useRef<HTMLDivElement>(null);
  const notes = flow.value.notes ?? [];
  // Notes float at their position on a wide canvas; the canvas is tall
  // enough to hold them.
  const height = Math.max(260, ...notes.map((n) => n.y + 180));
  return (
    <div
      className={
        "flow-canvas" +
        (edit ? " editing" : "") +
        ((flow.value.notes ?? []).length ? " has-notes" : "")
      }
      ref={canvas}
      role="region"
      aria-label={edit ? "Flow graph" : "Run graph"}
      style={{ minHeight: height }}
    >
      {notes.length > 0 && (
        <div className="flow-notes">
          {notes.map((n) => (
            <NoteCard
              key={n.id}
              note={n}
              edit={edit}
              canvas={canvas}
              onChange={(next) =>
                props.onNotes?.(notes.map((x) => (x.id === n.id ? next : x)))
              }
              onRemove={() =>
                props.onNotes?.(notes.filter((x) => x.id !== n.id))
              }
            />
          ))}
        </div>
      )}
      <div className="flow-body">
        <div className="flow-start" aria-hidden>
          Inputs
        </div>
        <StepList
          {...props}
          list={flow.value.modules}
          listKey={{ owner: null, child: 0 }}
          prefix=""
        />
        <div className="flow-end" aria-hidden>
          Result
        </div>
        {flow.value.failure_module && (
          <div className="flow-failure" aria-label="Failure handler">
            <span className="flow-lane-label">When a step fails</span>
            <StepNode
              {...props}
              step={flow.value.failure_module}
              path={flow.value.failure_module.id}
            />
          </div>
        )}
      </div>
    </div>
  );
}

function StepList(
  props: GraphProps & { list: Step[]; listKey: ListKey; prefix: string },
) {
  const { list, listKey, edit, prefix, flow } = props;
  const groups = flow.value.groups ?? [];
  const insert = (index: number, label: string) =>
    edit && props.onInsert ? (
      <button
        type="button"
        className="flow-insert"
        aria-label={label}
        title="Add a step"
        onClick={() => props.onInsert!(listKey, index)}
      >
        <Plus size={14} />
      </button>
    ) : (
      <span className="flow-link" aria-hidden />
    );
  // Consecutive steps of one group render inside it.
  const items: ReactNode[] = [];
  for (let i = 0; i < list.length;) {
    const s = list[i];
    const group = groups.find((g) => g.modules.includes(s.id));
    if (group) {
      let j = i;
      while (j < list.length && group.modules.includes(list[j].id)) j++;
      const members = list.slice(i, j);
      items.push(
        <GroupBox
          key={"g" + group.id}
          {...props}
          group={group}
          members={members}
          prefix={prefix}
        />,
      );
      items.push(
        <span key={"l" + j}>
          {insert(j, `Add a step after ${list[j - 1].id}`)}
        </span>,
      );
      i = j;
      continue;
    }
    items.push(
      <StepNode key={s.id} {...props} step={s} path={prefix + s.id} />,
    );
    items.push(
      <span key={"l" + (i + 1)}>
        {insert(i + 1, `Add a step after ${s.id}`)}
      </span>,
    );
    i++;
  }
  return (
    <div className="flow-list">
      {insert(
        0,
        list.length ? `Add a step before ${list[0].id}` : "Add the first step",
      )}
      {items}
      {list.length === 0 && !edit && (
        <span className="muted small">No steps</span>
      )}
    </div>
  );
}

function GroupBox(
  props: GraphProps & { group: Group; members: Step[]; prefix: string },
) {
  const { group, members, edit, prefix } = props;
  const toggle = () =>
    props.onGroups?.(
      (props.flow.value.groups ?? []).map((g) =>
        g.id === group.id ? { ...g, collapsed: !g.collapsed } : g,
      ),
    );
  return (
    <div
      className={"flow-group" + (group.collapsed ? " collapsed" : "")}
      role="group"
      aria-label={"Group " + group.summary}
    >
      <div className="flow-group-head">
        <button
          type="button"
          className="link-button"
          aria-expanded={!group.collapsed}
          onClick={toggle}
          disabled={!props.onGroups}
        >
          {group.collapsed ? (
            <ChevronRight size={14} />
          ) : (
            <ChevronDown size={14} />
          )}
          <Layers size={14} /> {group.summary}
        </button>
        <small className="muted">{members.length} steps</small>
        {edit && props.onGroups && (
          <button
            type="button"
            className="icon-button"
            aria-label={"Ungroup " + group.summary}
            title="Ungroup"
            onClick={() =>
              props.onGroups!(
                (props.flow.value.groups ?? []).filter(
                  (g) => g.id !== group.id,
                ),
              )
            }
          >
            <Trash2 size={14} />
          </button>
        )}
      </div>
      {!group.collapsed &&
        members.map((s, i) => (
          <div key={s.id} className="flow-group-item">
            {i > 0 && <span className="flow-link" aria-hidden />}
            <StepNode {...props} step={s} path={prefix + s.id} />
          </div>
        ))}
    </div>
  );
}

function StepNode(props: GraphProps & { step: Step; path: string }) {
  const { step: s, path, selected, runs, runtimeLabel } = props;
  const Icon = icons[s.value.type] ?? Code2;
  const records = runs?.[canonical(path)] ?? [];
  const last = records[records.length - 1];
  const lanes = children(s);
  const sub = props.subflows?.[s.id];
  const isSelected = selected.includes(s.id);
  return (
    <div className="flow-step">
      <div
        className={
          "flow-node" +
          (isSelected ? " selected" : "") +
          (last ? " state-" + tone(last.state) : "")
        }
      >
        <button
          type="button"
          className="flow-node-main"
          aria-pressed={isSelected}
          aria-label={`Step ${s.id}: ${typeLabels[s.value.type]}${s.summary ? ", " + s.summary : ""}${last ? ", " + last.state : ""}`}
          onClick={(e) =>
            props.onSelect(s.id, e.ctrlKey || e.metaKey || e.shiftKey)
          }
        >
          <span className="flow-node-title">
            <Icon size={15} aria-hidden />
            <code>{s.id}</code>
            <strong>{s.summary || typeLabels[s.value.type]}</strong>
          </span>
          <small className="flow-node-detail">
            {props.describe?.(s) ?? detail(s, runtimeLabel)}
          </small>
          {badges(s).length > 0 && (
            <span className="flow-badges">
              {badges(s).map((b) => (
                <span key={b} className="flow-badge">
                  {b}
                </span>
              ))}
            </span>
          )}
          {last && (
            <span className={"flow-state " + tone(last.state)}>
              {last.state}
              {records.length > 1 ? ` ×${records.length}` : ""}
              {last.attempts && last.attempts > 1
                ? ` · ${last.attempts} attempts`
                : ""}
              {last.note ? ` · ${last.note}` : ""}
            </span>
          )}
        </button>
        {s.value.type === "flow" && s.value.path && props.onExpand && (
          <span className="flow-node-actions">
            <button
              type="button"
              className="link-button"
              aria-expanded={!!sub}
              onClick={() => props.onExpand!(s)}
            >
              {sub ? "Collapse" : "Expand"}
            </button>
            {props.onOpenFlow && (
              <button
                type="button"
                className="link-button"
                onClick={() => props.onOpenFlow!(s.value.path!)}
              >
                <ExternalLink size={13} /> Open
              </button>
            )}
          </span>
        )}
      </div>
      {sub && (
        <div className="flow-subflow" aria-label={"Subflow " + s.value.path}>
          {sub === "loading" ? (
            <span className="muted small">Loading…</span>
          ) : typeof sub === "string" ? (
            <span className="muted small">{sub}</span>
          ) : (
            <StepList
              {...props}
              flow={sub}
              edit={false}
              onInsert={undefined}
              onGroups={undefined}
              subflows={undefined}
              list={sub.value.modules}
              listKey={{ owner: null, child: 0 }}
              prefix={path + ">"}
            />
          )}
        </div>
      )}
      {lanes.length > 0 && (
        <div className={"flow-lanes" + (lanes.length > 1 ? " branches" : "")}>
          {lanes.map((lane, i) => (
            <div
              key={i}
              className="flow-lane"
              role="group"
              aria-label={`${s.id}: ${lane.label}`}
            >
              <span className="flow-lane-label">
                {lane.label}
                {s.value.type === "branchone" &&
                  i < (s.value.branches ?? []).length && (
                    <code> if {s.value.branches![i].expr}</code>
                  )}
              </span>
              <StepList
                {...props}
                list={lane.list}
                listKey={{ owner: s.id, child: i }}
                prefix={path + "/"}
              />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

// NoteCard is a sticky note: Markdown, dragged by its header.
function NoteCard({
  note,
  edit,
  canvas,
  onChange,
  onRemove,
}: {
  note: Note;
  edit: boolean;
  canvas: React.RefObject<HTMLDivElement | null>;
  onChange: (n: Note) => void;
  onRemove: () => void;
}) {
  const [editing, setEditing] = useState(false),
    [text, setText] = useState(note.text);
  const drag = useRef<{
    x: number;
    y: number;
    left: number;
    top: number;
  } | null>(null);
  const down = (e: PointerEvent<HTMLDivElement>) => {
    // Buttons in the header stay clickable; the rest of it drags.
    if (!edit || (e.target as HTMLElement).closest("button")) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    drag.current = { x: e.clientX, y: e.clientY, left: note.x, top: note.y };
  };
  const move = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (!d) return;
    const box = canvas.current?.getBoundingClientRect();
    const x = Math.max(
      0,
      Math.min((box?.width ?? 2000) - 80, d.left + e.clientX - d.x),
    );
    const y = Math.max(0, d.top + e.clientY - d.y);
    onChange({ ...note, x: Math.round(x), y: Math.round(y) });
  };
  return (
    <div
      className={"flow-note" + (note.color ? " " + note.color : "")}
      style={{ left: note.x, top: note.y, width: note.width || 220 }}
      role="note"
      aria-label="Sticky note"
    >
      <div
        className="flow-note-head"
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={() => (drag.current = null)}
      >
        <StickyNote size={13} aria-hidden />
        {edit && (
          <span className="flow-note-tools">
            <button
              type="button"
              className="link-button"
              onClick={() =>
                editing
                  ? (onChange({ ...note, text }), setEditing(false))
                  : (setText(note.text), setEditing(true))
              }
            >
              {editing ? "Done" : "Edit"}
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="Remove the note"
              onClick={onRemove}
            >
              <Trash2 size={13} />
            </button>
          </span>
        )}
      </div>
      {editing ? (
        <textarea
          aria-label="Note text"
          value={text}
          rows={5}
          onChange={(e) => setText(e.target.value)}
        />
      ) : (
        <div className="flow-note-body">
          <Markdown source={note.text || "*Empty note*"} />
        </div>
      )}
    </div>
  );
}
