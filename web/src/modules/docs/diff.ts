// Line diffs for page versions and a three-way merge for edits that
// crossed: both run in the browser over Markdown, which is plain text.

export type DiffLine = {
  kind: "same" | "add" | "del";
  text: string;
  // Line numbers in the old and new text (1-based), when the line is there.
  a?: number;
  b?: number;
};

const splitLines = (s: string) => (s === "" ? [] : s.split(/\r?\n/));

// Longer texts than this compare by blocks of changed lines only, so a huge
// page never stalls the browser (the LCS table is n by m).
const limit = 4_000_000;

/** diffLines is the shortest edit between two texts, line by line. */
export function diffLines(oldText: string, newText: string): DiffLine[] {
  const a = splitLines(oldText);
  const b = splitLines(newText);
  // Trim the common start and end, which is most of a page.
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length,
    endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--;
    endB--;
  }
  const out: DiffLine[] = [];
  for (let i = 0; i < start; i++)
    out.push({ kind: "same", text: a[i], a: i + 1, b: i + 1 });
  const midA = a.slice(start, endA);
  const midB = b.slice(start, endB);
  const n = midA.length,
    m = midB.length;
  if (n * m > limit) {
    midA.forEach((t, i) =>
      out.push({ kind: "del", text: t, a: start + i + 1 }),
    );
    midB.forEach((t, i) =>
      out.push({ kind: "add", text: t, b: start + i + 1 }),
    );
  } else {
    // lcs[i][j]: the longest common run of midA[i:] and midB[j:].
    const lcs = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
    for (let i = n - 1; i >= 0; i--)
      for (let j = m - 1; j >= 0; j--)
        lcs[i][j] =
          midA[i] === midB[j]
            ? lcs[i + 1][j + 1] + 1
            : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
    let i = 0,
      j = 0;
    while (i < n || j < m) {
      if (i < n && j < m && midA[i] === midB[j]) {
        out.push({
          kind: "same",
          text: midA[i],
          a: start + i + 1,
          b: start + j + 1,
        });
        i++;
        j++;
      } else if (i < n && (j === m || lcs[i + 1][j] >= lcs[i][j + 1])) {
        // Removals before additions, as diff tools show them.
        out.push({ kind: "del", text: midA[i], a: start + i + 1 });
        i++;
      } else {
        out.push({ kind: "add", text: midB[j], b: start + j + 1 });
        j++;
      }
    }
  }
  for (let i = endA, j = endB; i < a.length; i++, j++)
    out.push({ kind: "same", text: a[i], a: i + 1, b: j + 1 });
  return out;
}

/** diffStats counts added and removed lines. */
export function diffStats(lines: DiffLine[]) {
  let added = 0,
    removed = 0;
  for (const l of lines)
    if (l.kind === "add") added++;
    else if (l.kind === "del") removed++;
  return { added, removed };
}

export type Hunk = { lines: DiffLine[]; skipped: number };

/** hunks keeps the changed lines with context lines around them; skipped
 * counts the unchanged lines left out before each hunk. */
export function hunks(lines: DiffLine[], context = 3): Hunk[] {
  const keep = new Array(lines.length).fill(false);
  lines.forEach((l, i) => {
    if (l.kind === "same") return;
    for (
      let k = Math.max(0, i - context);
      k <= Math.min(lines.length - 1, i + context);
      k++
    )
      keep[k] = true;
  });
  const out: Hunk[] = [];
  let skipped = 0;
  let cur: Hunk | null = null;
  lines.forEach((l, i) => {
    if (!keep[i]) {
      cur = null;
      skipped++;
      return;
    }
    if (!cur) {
      cur = { lines: [], skipped };
      out.push(cur);
      skipped = 0;
    }
    cur.lines.push(l);
  });
  return out;
}

// --- Three-way merge -------------------------------------------------------

type Change = { start: number; end: number; lines: string[] };

// changes lists the regions of base that other replaced: base lines
// [start, end) became lines.
function changes(base: string[], other: string[]): Change[] {
  const d = diffLines(base.join("\n"), other.join("\n"));
  const out: Change[] = [];
  let pos = 0;
  let cur: Change | null = null;
  for (const l of d) {
    if (l.kind === "same") {
      cur = null;
      pos++;
      continue;
    }
    if (!cur) {
      cur = { start: pos, end: pos, lines: [] };
      out.push(cur);
    }
    if (l.kind === "del") {
      cur.end++;
      pos++;
    } else cur.lines.push(l.text);
  }
  return out;
}

export type Merge =
  | { clean: true; text: string }
  | { clean: false; text: string; conflicts: number };

/** merge3 combines two edits of the same base. Changes to different lines
 * both apply; where both changed the same lines differently, the result
 * holds both versions between conflict markers for the person to choose,
 * so nothing is silently lost. */
export function merge3(
  base: string,
  mine: string,
  theirs: string,
  labels = { mine: "Your Changes", theirs: "Saved Version" },
): Merge {
  if (mine === theirs) return { clean: true, text: mine };
  if (mine === base) return { clean: true, text: theirs };
  if (theirs === base) return { clean: true, text: mine };
  const b = splitLines(base);
  const cm = changes(b, splitLines(mine));
  const ct = changes(b, splitLines(theirs));
  const out: string[] = [];
  let pos = 0,
    i = 0,
    j = 0,
    conflicts = 0;
  // A change joins the region [start, end) when it overlaps it or starts
  // at the same line (two inserts at one place conflict too).
  const joins = (c: Change, start: number, end: number) =>
    (c.start < end && start < c.end) || c.start === start;
  while (i < cm.length || j < ct.length) {
    const x = cm[i],
      y = ct[j];
    const mineSet: Change[] = [],
      theirSet: Change[] = [];
    if (x && (!y || x.start <= y.start)) mineSet.push(cm[i++]);
    else theirSet.push(ct[j++]);
    let start = (mineSet[0] ?? theirSet[0]).start,
      end = (mineSet[0] ?? theirSet[0]).end;
    for (;;) {
      const nx = cm[i],
        ny = ct[j];
      if (nx && joins(nx, start, end)) {
        mineSet.push(cm[i++]);
        end = Math.max(end, nx.end);
      } else if (ny && joins(ny, start, end)) {
        theirSet.push(ct[j++]);
        end = Math.max(end, ny.end);
      } else break;
    }
    out.push(...b.slice(pos, start));
    const apply = (set: Change[]) => {
      const r: string[] = [];
      let p = start;
      for (const c of set) {
        r.push(...b.slice(p, c.start), ...c.lines);
        p = c.end;
      }
      r.push(...b.slice(p, end));
      return r;
    };
    if (!theirSet.length) out.push(...apply(mineSet));
    else if (!mineSet.length) out.push(...apply(theirSet));
    else {
      const m = apply(mineSet),
        t = apply(theirSet);
      if (m.join("\n") === t.join("\n")) out.push(...m);
      else {
        conflicts++;
        out.push(
          `<<<<<<< ${labels.mine}`,
          ...m,
          "=======",
          ...t,
          `>>>>>>> ${labels.theirs}`,
        );
      }
    }
    pos = end;
  }
  out.push(...b.slice(pos));
  const text = out.join("\n");
  return conflicts ? { clean: false, text, conflicts } : { clean: true, text };
}

/** hasConflictMarkers says a text still holds an unresolved merge. */
export const hasConflictMarkers = (s: string) =>
  /^<{7} .*$[\s\S]*?^={7}$[\s\S]*?^>{7} .*$/m.test(s);

/** mergeDraft brings a draft made from an older revision up to date: the
 * version it began from is the common ancestor, so changes others saved
 * since are kept, and only lines both changed conflict. */
export function mergeDraft(ancestor: string, draft: string, current: string) {
  return merge3(ancestor, draft, current);
}
