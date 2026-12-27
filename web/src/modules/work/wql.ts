// WQL editing helpers: Core counts query positions in UTF-8 bytes, the
// editor in UTF-16 code units.

const enc = new TextEncoder();

/** byteOffset is the UTF-8 byte offset of a string index. */
export function byteOffset(text: string, index: number) {
  return enc.encode(text.slice(0, index)).length;
}

/** charIndex is the string index of a UTF-8 byte offset. */
export function charIndex(text: string, bytes: number) {
  let n = 0;
  for (let i = 0; i < text.length; i++) {
    if (n >= bytes) return i;
    const c = text.codePointAt(i) ?? 0;
    n += c < 0x80 ? 1 : c < 0x800 ? 2 : c < 0x10000 ? 3 : 4;
    if (c >= 0x10000) i++;
  }
  return text.length;
}

/** applySuggestion puts value in place of the byte range from to to, with
 * a space after it, and says where the cursor goes. */
export function applySuggestion(
  text: string,
  from: number,
  to: number,
  value: string,
) {
  const a = charIndex(text, from),
    b = charIndex(text, to);
  const rest = text.slice(b);
  const glue = rest.startsWith(" ") ? "" : " ";
  return {
    text: text.slice(0, a) + value + glue + rest,
    cursor: a + value.length + 1,
  };
}

/** A basic query: the clauses the builder makes, joined with AND. */
export type BasicQuery = {
  project: string;
  status: string;
  assignee: string;
  priority: string;
  text: string;
};

/** quoteWQL writes a value as WQL reads it. */
export const quoteWQL = (s: string) =>
  /^[A-Za-z0-9_.-]+$/.test(s) ? s : `"${s.replace(/["\\]/g, "\\$&")}"`;

/** basicToWQL writes a basic query as WQL. */
export function basicToWQL(b: BasicQuery) {
  const parts: string[] = [];
  if (b.project) parts.push(`project = ${quoteWQL(b.project)}`);
  if (b.status) parts.push(`statusCategory = ${quoteWQL(b.status)}`);
  if (b.assignee === "me") parts.push("assignee = currentUser()");
  else if (b.assignee === "none") parts.push("assignee IS EMPTY");
  if (b.priority) parts.push(`priority = ${quoteWQL(b.priority)}`);
  if (b.text.trim()) parts.push(`text ~ ${quoteWQL(b.text.trim())}`);
  return parts.join(" AND ") + " ORDER BY updated DESC";
}

/** splitOrder parts a query from its ORDER BY; words in quotes do not count. */
export function splitOrder(wql: string): [string, string] {
  const bare = wql.replace(/"(?:\\.|[^"\\])*"?|'(?:\\.|[^'\\])*'?/g, (q) =>
    "_".repeat(q.length),
  );
  const at = bare.search(/\border\s+by\b/i);
  return at < 0
    ? [wql.trim(), ""]
    : [wql.slice(0, at).trim(), wql.slice(at).trim()];
}

/** inProject narrows a query to one project, in the query's own order. */
export function inProject(key: string, wql: string) {
  const [where, order] = splitOrder(wql);
  return [
    `project = ${quoteWQL(key)}` + (where ? ` AND (${where})` : ""),
    order,
  ]
    .filter(Boolean)
    .join(" ");
}

/** ListFilters are what a list's own controls narrow it by. */
export type ListFilters = {
  q: string;
  assignee: string;
  category: string;
  /** type is the issue type's name. */
  type: string;
};

const categoryNames: Record<string, string> = {
  todo: "To Do",
  in_progress: "In Progress",
  done: "Done",
};

/** listToWQL writes a list's filters as WQL. */
export function listToWQL(f: ListFilters) {
  const q = f.q.trim();
  const parts = [
    /^[a-z][a-z0-9]*-\d+$/i.test(q)
      ? `key = ${quoteWQL(q.toUpperCase())}`
      : q && `text ~ ${quoteWQL(q)}`,
    f.type && `type = ${quoteWQL(f.type)}`,
    f.category === "open"
      ? "statusCategory != Done"
      : categoryNames[f.category] &&
        `statusCategory = ${quoteWQL(categoryNames[f.category])}`,
    f.assignee === "me"
      ? "assignee = currentUser()"
      : f.assignee === "none"
        ? "assignee IS EMPTY"
        : f.assignee && `assignee = ${quoteWQL(f.assignee)}`,
  ];
  return parts.filter(Boolean).join(" AND ");
}

/** queryStart is where, in bytes, inProject put the query's own start. */
export function queryStart(key: string, wql: string) {
  const [where] = splitOrder(wql);
  const lead = `project = ${quoteWQL(key)}` + (where ? " AND (" : " ");
  return enc.encode(lead).length;
}
