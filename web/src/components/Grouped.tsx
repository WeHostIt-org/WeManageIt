// The parts of a list that groups its repeats: the switch that turns
// grouping off, and a group's expander.
import { ChevronRight } from "lucide-react";
import type { ReactNode } from "react";
import "./grouped.css";

/** GroupSwitch turns grouping on or off (lib/grouping.ts remembers it). */
export function GroupSwitch({
  on,
  onChange,
  label = "Group Repeats",
}: {
  on: boolean;
  onChange: (on: boolean) => void;
  label?: string;
}) {
  return (
    <label className="check group-switch">
      <input
        type="checkbox"
        checked={on}
        onChange={(e) => onChange(e.target.checked)}
      />
      {label}
    </label>
  );
}

/** GroupToggle opens and closes a group. Its name says what the group is
 * and how many it holds. */
export function GroupToggle({
  open,
  onToggle,
  count,
  children,
}: {
  open: boolean;
  onToggle: () => void;
  /** count is in words, such as "6 alerts". */
  count: string;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      className="group-toggle"
      aria-expanded={open}
      onClick={onToggle}
    >
      <ChevronRight size={16} aria-hidden="true" />
      <span>
        <strong>{children}</strong> <span className="group-count">{count}</span>
      </span>
    </button>
  );
}

/** many is a count with its noun: "1 alert", "1,204 alerts". */
export function many(n: number, one: string, more = one + "s") {
  return `${n.toLocaleString()} ${n === 1 ? one : more}`;
}

/** toggled is a set of open groups with key opened or closed. */
export function toggled(open: Set<string>, key: string) {
  const next = new Set(open);
  if (!next.delete(key)) next.add(key);
  return next;
}
