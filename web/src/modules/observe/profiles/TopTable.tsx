// TopTable lists the functions of a profile with their Self and Total,
// sortable; choosing one marks it in the flame graph. For a diff it shows
// each side's share and the change instead.
import { useMemo, useState } from "react";
import { ArrowDown, ArrowUp } from "lucide-react";
import { changeText } from "./FlameGraph";
import {
  formatProfileValue,
  shareChange,
  shareText,
  topFunctions,
  type Layout,
  type TopRow,
} from "./flame";

type Key = "label" | "self" | "total" | "baseline" | "comparison" | "change";

export default function TopTable({
  layout: l,
  selected,
  onSelect,
  limit = 100,
  maxHeight,
}: {
  layout: Layout;
  selected: string | null;
  onSelect: (label: string | null) => void;
  limit?: number;
  maxHeight?: number;
}) {
  const [sort, setSort] = useState<{ key: Key; desc: boolean }>({
    key: l.diff ? "change" : "self",
    desc: true,
  });
  const [all, setAll] = useState(false);
  const rows = useMemo(() => topFunctions(l), [l]);
  const value = (r: TopRow, k: Key): number | string => {
    switch (k) {
      case "label":
        return r.label;
      case "self":
        return r.self;
      case "total":
        return r.total;
      case "baseline":
        return l.total ? r.total / l.total : 0;
      case "comparison":
        return l.totalRight ? r.totalRight / l.totalRight : 0;
      case "change":
        return shareChange(
          {
            level: 0,
            label: r.label,
            total: r.total,
            self: 0,
            totalRight: r.totalRight,
          },
          l.total,
          l.totalRight,
        );
    }
  };
  const sorted = useMemo(() => {
    const out = [...rows];
    out.sort((a, b) => {
      const x = value(a, sort.key),
        y = value(b, sort.key);
      const c =
        typeof x === "string"
          ? x.localeCompare(String(y))
          : sort.key === "change"
            ? Math.abs(x) - Math.abs(y as number)
            : x - (y as number);
      return sort.desc ? -c : c;
    });
    return out;
    // value reads l and sort only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rows, sort, l]);
  const shown = all ? sorted : sorted.slice(0, limit);
  const v = (n: number) => formatProfileValue(n, l.unit);
  const head = (k: Key, text: string, num = true) => (
    <th
      scope="col"
      className={num ? "num" : undefined}
      aria-sort={
        sort.key === k ? (sort.desc ? "descending" : "ascending") : undefined
      }
    >
      <button
        type="button"
        className="obs-sort"
        onClick={() =>
          setSort((s) => ({
            key: k,
            desc: s.key === k ? !s.desc : k !== "label",
          }))
        }
      >
        {text}
        {sort.key === k &&
          (sort.desc ? (
            <ArrowDown size={13} aria-hidden="true" />
          ) : (
            <ArrowUp size={13} aria-hidden="true" />
          ))}
      </button>
    </th>
  );
  return (
    <div
      className="table-scroll ox-top-table"
      tabIndex={0}
      role="region"
      aria-label="Top Table"
      style={maxHeight ? { maxHeight } : undefined}
    >
      <table className="ox-table">
        <caption className="ox-caption">
          {rows.length} {rows.length === 1 ? "function" : "functions"}
          {l.diff ? ", by change in share" : ""}. Choose one to mark it in the
          flame graph.
        </caption>
        <thead>
          <tr>
            {head("label", "Function", false)}
            {l.diff ? (
              <>
                {head("baseline", "Baseline")}
                {head("comparison", "Comparison")}
                {head("change", "Change")}
              </>
            ) : (
              <>
                {head("self", "Self")}
                {head("total", "Total")}
              </>
            )}
          </tr>
        </thead>
        <tbody>
          {shown.map((r) => {
            const change = value(r, "change") as number;
            return (
              <tr
                key={r.label}
                className={selected === r.label ? "selected" : undefined}
              >
                <th scope="row">
                  <button
                    type="button"
                    className="text-button ox-fn"
                    aria-pressed={selected === r.label}
                    title={r.label}
                    onClick={() =>
                      onSelect(selected === r.label ? null : r.label)
                    }
                  >
                    {r.label}
                  </button>
                </th>
                {l.diff ? (
                  <>
                    <td className="num">{shareText(r.total, l.total)}</td>
                    <td className="num">
                      {shareText(r.totalRight, l.totalRight)}
                    </td>
                    <td
                      className={
                        "num " +
                        (Math.abs(change) < 0.001
                          ? ""
                          : change > 0
                            ? "ox-worse"
                            : "ox-better")
                      }
                    >
                      {changeText(change)}
                    </td>
                  </>
                ) : (
                  <>
                    <td className="num">
                      {v(r.self)}{" "}
                      <span className="ox-detail-inline">
                        {shareText(r.self, l.total)}
                      </span>
                    </td>
                    <td className="num">
                      {v(r.total)}{" "}
                      <span className="ox-detail-inline">
                        {shareText(r.total, l.total)}
                      </span>
                    </td>
                  </>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
      {sorted.length > shown.length && (
        <div className="button-row ox-pad">
          <button type="button" onClick={() => setAll(true)}>
            Show All {sorted.length} Functions
          </button>
        </div>
      )}
    </div>
  );
}
