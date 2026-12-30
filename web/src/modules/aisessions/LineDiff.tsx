import { useMemo, useState } from "react";
import { lineDiff, type Line } from "../flows/builder/diff";

const CONTEXT = 3;

// The lines both ends share are left out of the comparison, so a small
// change in a long file is still shown line by line.
function compare(before: string, after: string): Line[] {
  const a = before === "" ? [] : before.split("\n"),
    b = after === "" ? [] : after.split("\n");
  let top = 0,
    end = 0;
  const most = Math.min(a.length, b.length);
  while (top < most && a[top] === b[top]) top++;
  while (end < most - top && a[a.length - 1 - end] === b[b.length - 1 - end])
    end++;
  const same = (l: string[]) =>
    l.map((text) => ({ kind: "same" as const, text }));
  const left = a.slice(top, a.length - end),
    right = b.slice(top, b.length - end);
  const middle: Line[] =
    left.length && right.length
      ? lineDiff(left.join("\n"), right.join("\n"))
      : [
          ...left.map((text) => ({ kind: "del" as const, text })),
          ...right.map((text) => ({ kind: "add" as const, text })),
        ];
  // Of lines that changed together, the old ones come first.
  for (let i = 0; i < middle.length; i++) {
    let j = i;
    while (j < middle.length && middle[j].kind !== "same") j++;
    if (j === i) continue;
    const run = middle.slice(i, j);
    middle.splice(
      i,
      j - i,
      ...run.filter((l) => l.kind === "del"),
      ...run.filter((l) => l.kind === "add"),
    );
    i = j;
  }
  return [
    ...same(a.slice(0, top)),
    ...middle,
    ...same(a.slice(a.length - end)),
  ];
}

// LineDiff shows what changed in one file: the changed lines with a few
// around them. The rest folds away until asked for.
export function LineDiff({
  before,
  after,
  label,
}: {
  before: string;
  after: string;
  label: string;
}) {
  const [all, setAll] = useState(false);
  const lines = useMemo(() => compare(before, after), [before, after]);
  const near = useMemo(() => {
    const keep = new Set<number>();
    lines.forEach((l, i) => {
      if (l.kind === "same") return;
      for (let j = i - CONTEXT; j <= i + CONTEXT; j++) keep.add(j);
    });
    return keep;
  }, [lines]);
  const folded = lines.filter((_, i) => !near.has(i)).length;
  const rows: { kind: string; text: string }[] = [];
  lines.forEach((l, i) => {
    if (all || near.has(i)) rows.push(l);
    else if (i === 0 || near.has(i - 1)) rows.push({ kind: "gap", text: "⋯" });
  });
  return (
    <div className="ais-diff">
      <pre tabIndex={0} aria-label={label}>
        {rows.map((l, i) => (
          <span key={i} className={l.kind}>
            {l.kind === "gap" ? (
              l.text
            ) : (
              <>
                <i>{l.kind === "add" ? "+" : l.kind === "del" ? "-" : " "}</i>
                {l.text}
              </>
            )}
          </span>
        ))}
      </pre>
      {folded > 0 && (
        <button
          type="button"
          className="text-button"
          onClick={() => setAll(!all)}
        >
          {all ? "Show Only Changes" : "Show the Whole File"}
        </button>
      )}
    </div>
  );
}
