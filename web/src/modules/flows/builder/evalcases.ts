import type { Graph, NodeSpec } from "./graph";

// Helpers of the Evaluations tab that need no browser.

// parseCases reads cases from JSON (a list of {name, input, expected}) or
// CSV, whose name column names the case, expected (or expected.field)
// columns give the expected output and the others the input.
export function parseCases(
  text: string,
): { name: string; input: Record<string, unknown>; expected?: unknown }[] {
  const t = text.trim();
  if (t.startsWith("[") || t.startsWith("{")) {
    const v = JSON.parse(t);
    const list = Array.isArray(v) ? v : v.cases;
    if (!Array.isArray(list)) throw new Error("Give a list of cases");
    return list.map((c: Record<string, unknown>, i: number) => ({
      name: String(c.name ?? `Case ${i + 1}`),
      input: (c.input as Record<string, unknown>) ?? {},
      expected: c.expected,
    }));
  }
  const rows = csvRows(t);
  if (rows.length < 2)
    throw new Error("Give a header row and at least one case");
  const [head, ...body] = rows;
  const cell = (s: string): unknown => {
    try {
      return JSON.parse(s);
    } catch {
      return s;
    }
  };
  return body
    .filter((r) => r.some((c) => c !== ""))
    .map((r, i) => {
      const input: Record<string, unknown> = {};
      let expected: unknown;
      let name = `Case ${i + 1}`;
      head.forEach((h, j) => {
        const v = r[j] ?? "";
        if (h === "name") name = v || name;
        else if (h === "expected") expected = cell(v);
        else if (h.startsWith("expected.")) {
          expected = {
            ...((expected as Record<string, unknown>) ?? {}),
            [h.slice(9)]: cell(v),
          };
        } else input[h] = cell(v);
      });
      return { name, input, expected };
    });
}
function csvRows(text: string): string[][] {
  const rows: string[][] = [];
  let row: string[] = [],
    cell = "",
    quoted = false;
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (quoted) {
      if (ch === '"' && text[i + 1] === '"') ((cell += '"'), i++);
      else if (ch === '"') quoted = false;
      else cell += ch;
    } else if (ch === '"') quoted = true;
    else if (ch === ",") (row.push(cell.trim()), (cell = ""));
    else if (ch === "\n" || ch === "\r") {
      if (ch === "\r" && text[i + 1] === "\n") i++;
      row.push(cell.trim());
      rows.push(row);
      ((row = []), (cell = ""));
    } else cell += ch;
  }
  row.push(cell.trim());
  rows.push(row);
  return rows;
}

// skipsByDefault mirrors the server's rule (changesThings and evalPasses):
// what an evaluation does not run unless allowed.
export function skipsByDefault(
  n: Graph["nodes"][number],
  specs: Record<string, NodeSpec>,
): boolean {
  const op = String(n.parameters?.operation ?? "");
  switch (n.type) {
    case "wmi.inventory":
    case "wmi.observe.query":
    case "wmi.change.check":
    case "wmi.slo":
    case "wmi.readiness":
      return false;
    case "wmi.stack":
      return op !== "status";
    case "core.subflow":
    case "ai.coder":
    case "core.approval":
    case "core.wait":
      return true;
    case "core.http": {
      const m = String(n.parameters?.method ?? "GET").toUpperCase();
      return !["GET", "HEAD", "OPTIONS"].includes(m);
    }
  }
  if (n.type.startsWith("wmi.")) return true;
  const spec = specs[n.type];
  if (spec?.plugin) {
    const o = spec.operations?.find((x) => x.id === op) ?? spec.operations?.[0];
    return !!o && o.action !== "read";
  }
  return false;
}
