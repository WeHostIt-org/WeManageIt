// A line diff for comparing dashboard versions (longest common
// subsequence, trimmed to the changed middle).
export type DiffLine = {
  kind: "same" | "add" | "del";
  text: string;
  a?: number;
  b?: number;
};

export function lineDiff(
  left: string,
  right: string,
  maxLines = 4000,
): DiffLine[] {
  const a = left.split("\n"),
    b = right.split("\n");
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
  const ma = a.slice(start, endA),
    mb = b.slice(start, endB);
  if (
    ma.length * mb.length > maxLines * maxLines ||
    ma.length > 65000 ||
    mb.length > 65000
  ) {
    ma.forEach((t, i) => out.push({ kind: "del", text: t, a: start + i + 1 }));
    mb.forEach((t, i) => out.push({ kind: "add", text: t, b: start + i + 1 }));
  } else {
    const n = ma.length,
      m = mb.length;
    const dp = new Uint16Array((n + 1) * (m + 1));
    for (let i = n - 1; i >= 0; i--)
      for (let j = m - 1; j >= 0; j--)
        dp[i * (m + 1) + j] =
          ma[i] === mb[j]
            ? dp[(i + 1) * (m + 1) + j + 1] + 1
            : Math.max(dp[(i + 1) * (m + 1) + j], dp[i * (m + 1) + j + 1]);
    let i = 0,
      j = 0;
    while (i < n && j < m) {
      if (ma[i] === mb[j]) {
        out.push({
          kind: "same",
          text: ma[i],
          a: start + i + 1,
          b: start + j + 1,
        });
        i++;
        j++;
      } else if (dp[(i + 1) * (m + 1) + j] >= dp[i * (m + 1) + j + 1]) {
        out.push({ kind: "del", text: ma[i], a: start + i + 1 });
        i++;
      } else {
        out.push({ kind: "add", text: mb[j], b: start + j + 1 });
        j++;
      }
    }
    for (; i < n; i++) out.push({ kind: "del", text: ma[i], a: start + i + 1 });
    for (; j < m; j++) out.push({ kind: "add", text: mb[j], b: start + j + 1 });
  }
  for (let k = 0; endA + k < a.length; k++)
    out.push({
      kind: "same",
      text: a[endA + k],
      a: endA + k + 1,
      b: endB + k + 1,
    });
  return out;
}

// hunks keeps the changed lines with some context around them.
export function hunks(
  lines: DiffLine[],
  context = 3,
): (DiffLine | { kind: "gap"; count: number })[] {
  const keep = new Array(lines.length).fill(false);
  lines.forEach((l, i) => {
    if (l.kind !== "same")
      for (
        let k = Math.max(0, i - context);
        k <= Math.min(lines.length - 1, i + context);
        k++
      )
        keep[k] = true;
  });
  const out: (DiffLine | { kind: "gap"; count: number })[] = [];
  let gap = 0;
  lines.forEach((l, i) => {
    if (keep[i]) {
      if (gap) out.push({ kind: "gap", count: gap });
      gap = 0;
      out.push(l);
    } else gap++;
  });
  if (gap) out.push({ kind: "gap", count: gap });
  return out;
}
