// A small allowlist HTML sanitizer for the text panel and anything else
// that shows HTML from a dashboard (design §2.1: text is sanitized). It is
// a string tokenizer, not a DOM walk, so it behaves the same in the worker,
// in Node tests and in the page.
//
// Kept: formatting, lists, tables, links (http, https, mailto, relative)
// and images (data:image/* or same-origin paths). Dropped with their
// content: script, style, iframe, object, embed, svg, math, template,
// form controls. Dropped: every on* handler, style, class and id
// attributes, and javascript:/vbscript:/data: links.

const ALLOWED = new Set([
  "a",
  "abbr",
  "article",
  "b",
  "blockquote",
  "br",
  "caption",
  "cite",
  "code",
  "col",
  "colgroup",
  "dd",
  "del",
  "details",
  "dfn",
  "div",
  "dl",
  "dt",
  "em",
  "figcaption",
  "figure",
  "footer",
  "h1",
  "h2",
  "h3",
  "h4",
  "h5",
  "h6",
  "header",
  "hr",
  "i",
  "img",
  "ins",
  "kbd",
  "li",
  "mark",
  "ol",
  "p",
  "pre",
  "q",
  "s",
  "samp",
  "section",
  "small",
  "span",
  "strong",
  "sub",
  "summary",
  "sup",
  "table",
  "tbody",
  "td",
  "tfoot",
  "th",
  "thead",
  "time",
  "tr",
  "u",
  "ul",
  "var",
  "wbr",
]);

// Elements removed together with everything inside them.
const DROP_CONTENT = new Set([
  "script",
  "style",
  "iframe",
  "frame",
  "frameset",
  "object",
  "embed",
  "applet",
  "noscript",
  "noembed",
  "noframes",
  "template",
  "svg",
  "math",
  "textarea",
  "select",
  "option",
  "title",
  "xmp",
  "plaintext",
  "head",
  "audio",
  "video",
  "canvas",
  "button",
  "form",
  "base",
  "link",
  "meta",
]);

// Raw text elements: their content is not markup, so it is skipped to the
// matching end tag without tokenizing.
const RAW_TEXT = new Set([
  "script",
  "style",
  "textarea",
  "title",
  "xmp",
  "noscript",
  "noembed",
  "noframes",
  "iframe",
  "plaintext",
]);

const VOID = new Set(["br", "hr", "img", "wbr", "col"]);

const GLOBAL_ATTRS = new Set(["title", "lang", "dir"]);
const TAG_ATTRS: Record<string, Set<string>> = {
  a: new Set(["href", "target", "rel"]),
  img: new Set(["src", "alt", "width", "height"]),
  td: new Set(["colspan", "rowspan", "align"]),
  th: new Set(["colspan", "rowspan", "align", "scope"]),
  col: new Set(["span"]),
  colgroup: new Set(["span"]),
  ol: new Set(["start", "reversed", "type"]),
  li: new Set(["value"]),
  time: new Set(["datetime"]),
  details: new Set(["open"]),
  abbr: new Set(["title"]),
  q: new Set(["cite"]),
  blockquote: new Set(["cite"]),
};

const NAMED: Record<string, string> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: " ",
  colon: ":",
  tab: "\t",
  newline: "\n",
};

export function decodeEntities(s: string): string {
  return s.replace(/&(#x[0-9a-f]+|#\d+|[a-z]+);?/gi, (m, e: string) => {
    if (e[0] === "#") {
      const code =
        e[1] === "x" || e[1] === "X"
          ? parseInt(e.slice(2), 16)
          : parseInt(e.slice(1), 10);
      if (!Number.isFinite(code) || code < 0 || code > 0x10ffff) return "�";
      try {
        return String.fromCodePoint(code);
      } catch {
        return "�";
      }
    }
    return NAMED[e.toLowerCase()] ?? m;
  });
}

export const escapeHtml = (s: string) =>
  s
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");

const escapeText = (s: string) => s.replace(/</g, "&lt;").replace(/>/g, "&gt;");

// The scheme of a URL after decoding entities and removing the control
// characters and whitespace browsers ignore.
function scheme(url: string): string | null {
  const clean = decodeEntities(url).replace(
    /[\u0000-\u0020\u007f-\u009f\u200b-\u200f\u2028\u2029\ufeff]/g,
    "",
  );
  const m = /^([a-z][a-z0-9+.\-]*):/i.exec(clean);
  return m ? m[1].toLowerCase() : null;
}

export function safeLinkUrl(url: string): boolean {
  const s = scheme(url);
  if (s === null) return !/^\s*\/\\/.test(url) && !/^[\s/\\]*[\\]/.test(url);
  return s === "http" || s === "https" || s === "mailto";
}

// Images: data: images (not SVG, which can carry script) or same-origin
// paths; never other hosts, so a dashboard cannot make the browser call
// out.
export function safeImageUrl(url: string): boolean {
  const clean = decodeEntities(url).trim();
  const s = scheme(clean);
  if (s === "data")
    return /^data:image\/(png|gif|jpe?g|webp|avif|bmp);base64,[a-z0-9+/=\s]+$/i.test(
      clean,
    );
  if (s !== null) return false;
  // Relative or root paths only; "//host" and "\\host" are other origins.
  return !/^[\s]*[/\\][/\\]/.test(clean);
}

type Attr = { name: string; value: string | null };

function parseAttrs(src: string): Attr[] {
  const out: Attr[] = [];
  const re = /([^\s"'<>\/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+)))?/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(src)))
    out.push({ name: m[1].toLowerCase(), value: m[2] ?? m[3] ?? m[4] ?? null });
  return out;
}

function cleanAttrs(tag: string, attrs: Attr[]): string {
  const allowed = TAG_ATTRS[tag];
  let out = "";
  let blank = false;
  const seen = new Set<string>();
  for (const a of attrs) {
    if (seen.has(a.name)) continue;
    seen.add(a.name);
    if (a.name.startsWith("on")) continue;
    if (
      !GLOBAL_ATTRS.has(a.name) &&
      !allowed?.has(a.name) &&
      !a.name.startsWith("aria-")
    )
      continue;
    let value = a.value === null ? "" : decodeEntities(a.value);
    if (tag === "a" && a.name === "href" && !safeLinkUrl(value)) continue;
    if (tag === "img" && a.name === "src" && !safeImageUrl(value)) continue;
    if (a.name === "cite" && !safeLinkUrl(value)) continue;
    if (a.name === "target") {
      if (value !== "_blank") continue;
      blank = true;
    }
    if (a.name === "rel") continue; // set below
    if (
      (a.name === "width" ||
        a.name === "height" ||
        a.name === "colspan" ||
        a.name === "rowspan" ||
        a.name === "span" ||
        a.name === "start" ||
        a.name === "value") &&
      !/^\d{1,5}%?$/.test(value)
    )
      continue;
    value = value
      .replace(/&/g, "&amp;")
      .replace(/"/g, "&quot;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;");
    out += ` ${a.name}="${value}"`;
  }
  if (tag === "a")
    out += blank ? ' rel="noopener noreferrer"' : ' rel="noreferrer"';
  if (tag === "img" && !out.includes(" src=")) return "\u0000drop";
  return out;
}

// sanitizeHtml returns HTML with only allowlisted elements and attributes,
// with every open element closed.
export function sanitizeHtml(input: string): string {
  const html = String(input ?? "");
  let out = "";
  const open: string[] = [];
  let i = 0;
  const n = html.length;
  while (i < n) {
    const lt = html.indexOf("<", i);
    if (lt === -1) {
      out += escapeText(html.slice(i));
      break;
    }
    out += escapeText(html.slice(i, lt));
    i = lt;
    // Comments, doctype, CDATA and processing instructions are removed.
    if (html.startsWith("<!--", i)) {
      const end = html.indexOf("-->", i + 4);
      i = end === -1 ? n : end + 3;
      continue;
    }
    if (html[i + 1] === "!" || html[i + 1] === "?") {
      const end = html.indexOf(">", i);
      i = end === -1 ? n : end + 1;
      continue;
    }
    const m = /^<(\/?)([a-zA-Z][a-zA-Z0-9-]*)/.exec(html.slice(i, i + 64));
    if (!m) {
      out += "&lt;";
      i++;
      continue;
    }
    const closing = m[1] === "/";
    const tag = m[2].toLowerCase();
    // Find the end of the tag, respecting quoted attribute values.
    let j = i + m[0].length;
    let quote: string | null = null;
    for (; j < n; j++) {
      const c = html[j];
      if (quote) {
        if (c === quote) quote = null;
      } else if (c === '"' || c === "'") quote = c;
      else if (c === ">") break;
    }
    const attrSrc = html.slice(i + m[0].length, j);
    i = j >= n ? n : j + 1;
    if (closing) {
      const at = open.lastIndexOf(tag);
      if (at >= 0) {
        for (let k = open.length - 1; k >= at; k--) out += `</${open[k]}>`;
        open.length = at;
      }
      continue;
    }
    if (DROP_CONTENT.has(tag)) {
      if (/\/\s*$/.test(attrSrc) && !RAW_TEXT.has(tag)) continue;
      if (RAW_TEXT.has(tag)) {
        const close = new RegExp(`</${tag}[\\s/>]`, "i");
        const rest = html.slice(i);
        const mm = close.exec(rest);
        if (!mm) {
          i = n;
          continue;
        }
        const endGt = html.indexOf(">", i + mm.index);
        i = endGt === -1 ? n : endGt + 1;
        continue;
      }
      // Skip to the matching end tag, counting nesting.
      let depth = 1;
      const re = new RegExp(`<(/?)${tag}(?=[\\s/>])[^>]*>`, "gi");
      re.lastIndex = i;
      let mm: RegExpExecArray | null;
      while (depth > 0 && (mm = re.exec(html))) depth += mm[1] ? -1 : 1;
      i = depth > 0 ? n : re.lastIndex;
      continue;
    }
    if (!ALLOWED.has(tag)) continue; // unknown tags are removed, their text kept
    const attrs = cleanAttrs(tag, parseAttrs(attrSrc.replace(/\/\s*$/, "")));
    if (attrs === "\u0000drop") continue;
    if (VOID.has(tag)) {
      out += `<${tag}${attrs}>`;
      continue;
    }
    out += `<${tag}${attrs}>`;
    open.push(tag);
  }
  for (let k = open.length - 1; k >= 0; k--) out += `</${open[k]}>`;
  return out;
}

// ---- markdown -----------------------------------------------------------

function inline(src: string): string {
  // Code spans first, so their content is not formatted.
  const codes: string[] = [];
  let s = src.replace(/(`+)([\s\S]*?[^`])\1(?!`)/g, (_m, _t, code: string) => {
    codes.push(`<code>${escapeHtml(code.trim())}</code>`);
    return `\u0000${codes.length - 1}\u0000`;
  });
  // Inline HTML tags are kept for the sanitizer; other < and > are text.
  const tags: string[] = [];
  s = s.replace(/<\/?[a-zA-Z][^<>]*>/g, (t) => {
    if (/^<(https?:|mailto:)/i.test(t)) return t;
    tags.push(t);
    return `\u0001${tags.length - 1}\u0001`;
  });
  s = s.replace(
    /<((?:https?:|mailto:)[^\s<>]+)>/gi,
    (_m, u: string) => `\u0002${u}\u0002`,
  );
  s = s
    .replace(/&(?![a-z]+;|#\d+;|#x[0-9a-f]+;)/gi, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
  s = s
    .replace(
      /!\[([^\]]*)\]\(\s*([^)\s]+)(?:\s+"([^"]*)")?\s*\)/g,
      (_m, alt, url, title) =>
        `<img src="${escapeHtml(url)}" alt="${escapeHtml(alt)}"${title ? ` title="${escapeHtml(title)}"` : ""}>`,
    )
    .replace(
      /\[([^\]]+)\]\(\s*([^)\s]+)(?:\s+"([^"]*)")?\s*\)/g,
      (_m, text, url, title) =>
        `<a href="${escapeHtml(url)}"${title ? ` title="${escapeHtml(title)}"` : ""}>${text}</a>`,
    )
    .replace(
      /\u0002([^\u0002]+)\u0002/g,
      (_m, u) => `<a href="${escapeHtml(u)}">${u}</a>`,
    )
    .replace(/(\*\*|__)(?=\S)([\s\S]*?\S)\1/g, "<strong>$2</strong>")
    .replace(/(^|[^\w*])\*(?=\S)([^*]*?\S)\*(?!\*)/g, "$1<em>$2</em>")
    .replace(/(^|[^\w])_(?=\S)([^_]*?\S)_(?!\w)/g, "$1<em>$2</em>")
    .replace(/~~(?=\S)([\s\S]*?\S)~~/g, "<del>$1</del>")
    .replace(/ {2,}\n/g, "<br>\n");
  s = s.replace(/\u0001(\d+)\u0001/g, (_m, k) => tags[Number(k)]);
  return s.replace(/\u0000(\d+)\u0000/g, (_m, k) => codes[Number(k)]);
}

// markdownToHtml renders CommonMark's common blocks: headings, paragraphs,
// lists, block quotes, fenced and indented code, tables and rules. Raw
// HTML passes through to the sanitizer, which the caller must run.
export function markdownToHtml(md: string): string {
  const lines = String(md ?? "")
    .replace(/\r\n?/g, "\n")
    .split("\n");
  const out: string[] = [];
  let i = 0;
  const isBlank = (l: string) => /^\s*$/.test(l);
  const listRe = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/;
  while (i < lines.length) {
    const line = lines[i];
    if (isBlank(line)) {
      i++;
      continue;
    }
    const fence = /^\s*(```+|~~~+)\s*([\w+-]*)/.exec(line);
    if (fence) {
      const body: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith(fence[1]))
        body.push(lines[i++]);
      i++;
      out.push(
        `<pre><code${fence[2] ? ` class="language-${escapeHtml(fence[2])}"` : ""}>${escapeHtml(body.join("\n"))}</code></pre>`,
      );
      continue;
    }
    if (/^( {4}|\t)/.test(line)) {
      const body: string[] = [];
      while (
        i < lines.length &&
        (/^( {4}|\t)/.test(lines[i]) || isBlank(lines[i]))
      )
        body.push(lines[i++].replace(/^( {4}|\t)/, ""));
      out.push(
        `<pre><code>${escapeHtml(body.join("\n").replace(/\n+$/, ""))}</code></pre>`,
      );
      continue;
    }
    const h = /^(#{1,6})\s+(.*?)\s*#*\s*$/.exec(line);
    if (h) {
      out.push(`<h${h[1].length}>${inline(h[2])}</h${h[1].length}>`);
      i++;
      continue;
    }
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) {
      out.push("<hr>");
      i++;
      continue;
    }
    if (/^\s*>/.test(line)) {
      const body: string[] = [];
      while (i < lines.length && /^\s*>/.test(lines[i]))
        body.push(lines[i++].replace(/^\s*>\s?/, ""));
      out.push(`<blockquote>${markdownToHtml(body.join("\n"))}</blockquote>`);
      continue;
    }
    if (listRe.test(line)) {
      const ordered = /\d/.test(listRe.exec(line)![2]);
      const items: string[] = [];
      let cur: string[] = [];
      const indent = listRe.exec(line)![1].length;
      while (i < lines.length) {
        const m = listRe.exec(lines[i]);
        if (m && m[1].length <= indent + 1 && /\d/.test(m[2]) === ordered) {
          if (cur.length) items.push(cur.join("\n"));
          cur = [m[3]];
          i++;
        } else if (
          !isBlank(lines[i]) &&
          (/^\s+/.test(lines[i]) || !listRe.test(lines[i])) &&
          cur.length &&
          !/^#{1,6}\s/.test(lines[i])
        ) {
          cur.push(lines[i].replace(/^\s{1,4}/, ""));
          i++;
        } else if (
          isBlank(lines[i]) &&
          i + 1 < lines.length &&
          listRe.test(lines[i + 1])
        )
          i++;
        else break;
      }
      if (cur.length) items.push(cur.join("\n"));
      const tag = ordered ? "ol" : "ul";
      out.push(
        `<${tag}>${items
          .map((it) => {
            const [first, ...rest] = it.split("\n");
            const nested =
              rest.length && listRe.test(rest[0])
                ? markdownToHtml(rest.join("\n"))
                : rest.length
                  ? " " + inline(rest.join("\n"))
                  : "";
            return `<li>${inline(first)}${nested}</li>`;
          })
          .join("")}</${tag}>`,
      );
      continue;
    }
    // Tables: a header row, a separator row, then body rows.
    if (
      line.includes("|") &&
      i + 1 < lines.length &&
      /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/.test(lines[i + 1])
    ) {
      const cells = (l: string) =>
        l
          .trim()
          .replace(/^\|/, "")
          .replace(/\|$/, "")
          .split("|")
          .map((c) => c.trim());
      const head = cells(line);
      const align = cells(lines[i + 1]).map((c) =>
        c.startsWith(":") && c.endsWith(":")
          ? "center"
          : c.endsWith(":")
            ? "right"
            : "",
      );
      i += 2;
      const body: string[][] = [];
      while (i < lines.length && lines[i].includes("|") && !isBlank(lines[i]))
        body.push(cells(lines[i++]));
      const al = (k: number) => (align[k] ? ` align="${align[k]}"` : "");
      out.push(
        `<table><thead><tr>${head.map((c, k) => `<th${al(k)}>${inline(c)}</th>`).join("")}</tr></thead><tbody>${body
          .map(
            (r) =>
              `<tr>${head.map((_, k) => `<td${al(k)}>${inline(r[k] ?? "")}</td>`).join("")}</tr>`,
          )
          .join("")}</tbody></table>`,
      );
      continue;
    }
    // A raw HTML block.
    if (
      /^\s*<\/?[a-zA-Z][^>]*>\s*/.test(line) &&
      !/^\s*<(https?:|mailto:)/i.test(line)
    ) {
      const body: string[] = [];
      while (i < lines.length && !isBlank(lines[i])) body.push(lines[i++]);
      out.push(body.join("\n"));
      continue;
    }
    const para: string[] = [];
    while (
      i < lines.length &&
      !isBlank(lines[i]) &&
      !/^(#{1,6})\s/.test(lines[i]) &&
      !/^\s*(```|~~~)/.test(lines[i]) &&
      !/^\s*>/.test(lines[i]) &&
      !(para.length && listRe.test(lines[i]))
    )
      para.push(lines[i++]);
    // A setext heading underline.
    if (para.length > 1 && /^=+\s*$/.test(para[para.length - 1])) {
      out.push(`<h1>${inline(para.slice(0, -1).join("\n"))}</h1>`);
      continue;
    }
    if (para.length > 1 && /^-+\s*$/.test(para[para.length - 1])) {
      out.push(`<h2>${inline(para.slice(0, -1).join("\n"))}</h2>`);
      continue;
    }
    out.push(`<p>${inline(para.join("\n"))}</p>`);
  }
  return out.join("\n");
}

// renderMarkdown renders and sanitizes in one step.
export const renderMarkdown = (md: string) => sanitizeHtml(markdownToHtml(md));
