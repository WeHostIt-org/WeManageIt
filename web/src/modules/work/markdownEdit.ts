// What the issue text editor does to Markdown, apart from the page.

const imageRe =
  /^\/api\/work\/attachments\/[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\?inline=true$/;

/** issueView shows an issue's Markdown: beside Docs' own images it loads the
 * images attached to issues, which the server gives only to people who may
 * see them. Any other address is never fetched. */
export const issueView = {
  space: "",
  path: "",
  images: (src: string) => imageRe.test(src),
};

/** attachedImage is the Markdown of an image attached to an issue. */
export const attachedImage = (id: string, name: string) =>
  `![${name.replace(/[[\]\\]/g, "").replace(/\.[a-z0-9]+$/i, "")}](/api/work/attachments/${id}?inline=true)`;

/** docsLink is a stored link to a Docs page, or nothing when it is any other
 * address. */
export const docsLink = (link: string) =>
  link.startsWith("#docs/") ? link : undefined;

export type Selection = { text: string; from: number; to: number };

/** insertAt replaces the selection and puts the caret after the new text. */
export function insertAt(s: Selection, put: string): Selection {
  const at = s.from + put.length;
  return {
    text: s.text.slice(0, s.from) + put + s.text.slice(s.to),
    from: at,
    to: at,
  };
}

/** blockText leaves a blank line before a block. */
export function blockText(s: Selection, block: string) {
  const before = s.text.slice(0, s.from);
  const lead =
    before === "" || before.endsWith("\n\n")
      ? ""
      : before.endsWith("\n")
        ? "\n"
        : "\n\n";
  return lead + block + "\n";
}

/** wrapText puts a mark on both sides of the selection, or of a word to
 * write over. */
export function wrapText(s: Selection, mark: string, word: string): Selection {
  const inner = s.text.slice(s.from, s.to) || word;
  const from = s.from + mark.length;
  return {
    text: s.text.slice(0, s.from) + mark + inner + mark + s.text.slice(s.to),
    from,
    to: from + inner.length,
  };
}

/** prefixLines starts every selected line with a mark. */
export function prefixLines(
  s: Selection,
  prefix: (n: number) => string,
): Selection {
  const from = s.from === 0 ? 0 : s.text.lastIndexOf("\n", s.from - 1) + 1;
  let to = s.text.indexOf("\n", s.to);
  if (to < 0) to = s.text.length;
  const put = s.text
    .slice(from, to)
    .split("\n")
    .map((l, i) => prefix(i) + l)
    .join("\n");
  return {
    text: s.text.slice(0, from) + put + s.text.slice(to),
    from: from + put.length,
    to: from + put.length,
  };
}

/** linkText is a Markdown link. An address without a scheme gets https. */
export function linkText(text: string, href: string) {
  let to = href.trim();
  if (!to) return "";
  if (!/^([a-z][a-z0-9+.-]*:|[#/])/i.test(to)) to = "https://" + to;
  return `[${(text.trim() || href.trim()).replace(/[[\]]/g, "")}](${to.replace(/[()\s]/g, encodeURIComponent)})`;
}
