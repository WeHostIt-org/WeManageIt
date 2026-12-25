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
