import { Fragment, useEffect, useState, type ReactNode } from "react";
import { Check, Copy, ExternalLink, FileCode2, Link2 } from "lucide-react";
import { plain, resolveLink, type Doc } from "./catalog";
import { wikiHash } from "../../lib/wiki";
import { useTheme } from "../docs/useTheme";
import { Diagram as DiagramPicture } from "../../components/DiagramViewer";

// A Markdown reader for the documentation: CommonMark blocks and inlines
// plus GitHub tables, task items, strikethrough and bare links. It builds
// React elements, never HTML strings, so text in a document can only ever
// be text.

export type Block =
  | { t: "heading"; level: number; text: string; id: string }
  | { t: "para"; text: string }
  | { t: "code"; lang: string; code: string }
  | {
      t: "list";
      ordered: boolean;
      start: number;
      loose: boolean;
      items: Block[][];
    }
  | { t: "quote"; blocks: Block[] }
  | {
      t: "table";
      align: ("left" | "center" | "right" | "")[];
      head: string[];
      rows: string[][];
    }
  | { t: "hr" };

// headingId is GitHub's anchor for a heading, so links written for the
// repository (DOC.md#some-heading) land on the same heading here.
export function slugger() {
  const seen = new Map<string, number>();
  return (text: string) => {
    const base = plain(text)
      .toLowerCase()
      .trim()
      .replace(/[^\p{L}\p{N}\s_-]/gu, "")
      .replace(/\s/g, "-");
    const n = seen.get(base) ?? 0;
    seen.set(base, n + 1);
    return n ? `${base}-${n}` : base;
  };
}

const blank = (l: string) => !l.trim();
const indentOf = (l: string) => l.match(/^ */)![0].length;
const fenceRe = /^( {0,3})(`{3,}|~{3,})\s*([^\s`]*)/;
const headingRe = /^ {0,3}(#{1,6})(?:\s+(.*?))?(?:\s+#+)?\s*$/;
const hrRe = /^ {0,3}(?:(?:\*\s*){3,}|(?:-\s*){3,}|(?:_\s*){3,})$/;
const quoteRe = /^ {0,3}> ?/;
const itemRe = /^( {0,3})([-*+]|\d{1,9}[.)])( {1,4}|$)(.*)$/;
const delimiterRe = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;

function listItem(l: string) {
  const m = l.match(itemRe);
  if (!m) return null;
  const ordered = /\d/.test(m[2]);
  const rest = m[4];
  return {
    indent: m[1].length,
    ordered,
    start: ordered ? parseInt(m[2], 10) : 1,
    // Content starts after the marker and its spaces; an empty item's
    // continuation is indented one past the marker.
    content: m[1].length + m[2].length + (rest ? m[3].length : 1),
    rest,
  };
}

function cells(row: string) {
  let s = row.trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);
  const out: string[] = [];
  let cur = "",
    code = false;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === "\\" && s[i + 1] === "|") {
      cur += "|";
      i++;
    } else if (c === "`") {
      code = !code;
      cur += c;
    } else if (c === "|" && !code) {
      out.push(cur.trim());
      cur = "";
    } else cur += c;
  }
  out.push(cur.trim());
  return out;
}

const tableAt = (lines: string[], i: number) =>
  lines[i].includes("|") &&
  i + 1 < lines.length &&
  lines[i + 1].includes("-") &&
  delimiterRe.test(lines[i + 1]);

// maxNesting is how deep quotes and lists nest; deeper markers are text,
// so a page of a thousand ">" costs no more than any other.
export const maxNesting = 32;

function startsBlock(lines: string[], i: number, depth = 0) {
  const l = lines[i];
  const nests = depth < maxNesting;
  return (
    fenceRe.test(l) ||
    headingRe.test(l) ||
    hrRe.test(l) ||
    (nests && quoteRe.test(l)) ||
    (nests && !!listItem(l)) ||
    tableAt(lines, i)
  );
}

const linesOf = (source: string) =>
  source
    .replace(/\r\n?/g, "\n")
    .split("\n")
    .map((l) => l.replace(/^\t+/, (t) => "    ".repeat(t.length)));

export function parse(source: string, id = slugger()): Block[] {
  return blocks(linesOf(source), id);
}

/** blockRanges is where each top-level block of a source starts and ends,
 * as [first line, line after the last], so an editor can keep a block's
 * exact text. */
export function blockRanges(source: string): [number, number][] {
  const ranges: [number, number][] = [];
  blocks(linesOf(source), slugger(), 0, ranges);
  return ranges;
}

function blocks(
  lines: string[],
  id: (text: string) => string,
  depth = 0,
  ranges?: [number, number][],
): Block[] {
  const out: Block[] = [];
  const nests = depth < maxNesting;
  let i = 0;
  let from = 0;
  // Each block found is recorded when the next round starts (or at the
  // end): every branch below pushes one block and continues.
  const mark = () => {
    if (ranges && out.length > ranges.length) ranges.push([from, i]);
  };
  while (i < lines.length) {
    mark();
    const l = lines[i];
    if (blank(l)) {
      i++;
      continue;
    }
    from = i;
    const fence = l.match(fenceRe);
    if (fence) {
      const [, pad, mark] = fence;
      const close = new RegExp(
        `^ {0,3}${mark[0] === "`" ? "`" : "~"}{${mark.length},}\\s*$`,
      );
      const code: string[] = [];
      i++;
      while (i < lines.length && !close.test(lines[i])) {
        const c = lines[i];
        code.push(c.slice(Math.min(pad.length, indentOf(c))));
        i++;
      }
      i++;
      out.push({
        t: "code",
        lang: fence[3].toLowerCase(),
        code: code.join("\n"),
      });
      continue;
    }
    const heading = l.match(headingRe);
    if (heading) {
      const text = heading[2] ?? "";
      out.push({ t: "heading", level: heading[1].length, text, id: id(text) });
      i++;
      continue;
    }
    if (hrRe.test(l)) {
      out.push({ t: "hr" });
      i++;
      continue;
    }
    if (nests && quoteRe.test(l)) {
      const inner: string[] = [];
      while (i < lines.length && !blank(lines[i])) {
        if (quoteRe.test(lines[i])) inner.push(lines[i].replace(quoteRe, ""));
        else if (startsBlock(lines, i, depth)) break;
        else inner.push(lines[i]);
        i++;
      }
      out.push({ t: "quote", blocks: blocks(inner, id, depth + 1) });
      continue;
    }
    if (tableAt(lines, i)) {
      const head = cells(l);
      const align = cells(lines[i + 1]).map((c) =>
        c.startsWith(":") && c.endsWith(":")
          ? "center"
          : c.endsWith(":")
            ? "right"
            : c.startsWith(":")
              ? "left"
              : "",
      );
      const rows: string[][] = [];
      i += 2;
      while (i < lines.length && !blank(lines[i]) && lines[i].includes("|")) {
        const row = cells(lines[i]);
        rows.push(head.map((_, n) => row[n] ?? ""));
        i++;
      }
      out.push({ t: "table", align, head, rows });
      continue;
    }
    const first = nests ? listItem(l) : null;
    if (first) {
      const items: Block[][] = [];
      let loose = false;
      while (i < lines.length) {
        const m = listItem(lines[i]);
        if (!m || m.ordered !== first.ordered) break;
        const body = [m.rest];
        i++;
        while (i < lines.length) {
          const c = lines[i];
          if (blank(c)) {
            let j = i;
            while (j < lines.length && blank(lines[j])) j++;
            if (j < lines.length && indentOf(lines[j]) >= m.content) {
              for (; i < j; i++) body.push("");
              continue;
            }
            break;
          }
          if (indentOf(c) >= m.content) {
            body.push(c.slice(m.content));
            i++;
            continue;
          }
          if (startsBlock(lines, i, depth) || blank(body[body.length - 1]))
            break;
          body.push(c.trim());
          i++;
        }
        const inner = body.join("\n").replace(/\n+$/, "");
        if (/\S\n\n+\S/.test(inner) && !/^```/m.test(inner)) loose = true;
        items.push(blocks(inner.split("\n"), id, depth + 1));
        if (i < lines.length && blank(lines[i])) {
          let j = i;
          while (j < lines.length && blank(lines[j])) j++;
          const next = j < lines.length ? listItem(lines[j]) : null;
          if (
            next &&
            next.ordered === first.ordered &&
            next.indent < m.content
          ) {
            loose = true;
            i = j;
            continue;
          }
          break;
        }
      }
      out.push({
        t: "list",
        ordered: first.ordered,
        start: first.start,
        loose,
        items,
      });
      continue;
    }
    const para: string[] = [];
    while (i < lines.length && !blank(lines[i])) {
      if (para.length && startsBlock(lines, i, depth)) break;
      para.push(lines[i].replace(/^ +/, ""));
      i++;
    }
    out.push({ t: "para", text: para.join("\n") });
  }
  mark();
  return out;
}

// --- Inlines ---------------------------------------------------------------

const entities: Record<string, string> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  "#39": "'",
  nbsp: " ",
  mdash: "—",
  ndash: "–",
  hellip: "…",
  rarr: "→",
  larr: "←",
  times: "×",
};
const punct = /[!"#$%&'()*+,\-./:;<=>?@[\\\]^_`{|}~]/;
const word = /[\p{L}\p{N}]/u;

// Pairs are where each "[" and "(" of a string closes, found in one pass
// with a stack, so reading many links (or many "[" that never close)
// costs time in proportion to the text, not its square. Brackets skip
// escaped characters and code spans as linkAt always did; a "[" that pass
// stepped over (inside a code span it saw) is scanned on its own.
type Pairs = { bracket: Map<number, number>; paren: Map<number, number> };

function pairsOf(s: string): Pairs {
  const bracket = new Map<number, number>();
  const paren = new Map<number, number>();
  const open: number[] = [];
  for (let j = 0; j < s.length; j++) {
    const c = s[j];
    if (c === "\\") j++;
    else if (c === "`") {
      const end = s.indexOf("`", j + 1);
      if (end > 0) j = end;
    } else if (c === "[") {
      open.push(j);
      bracket.set(j, -1);
    } else if (c === "]" && open.length) bracket.set(open.pop()!, j);
  }
  const parens: number[] = [];
  for (let k = 0; k < s.length; k++) {
    const c = s[k];
    if (c === "\\") k++;
    else if (c === "(") {
      parens.push(k);
      paren.set(k, -1);
    } else if (c === ")" && parens.length) paren.set(parens.pop()!, k);
  }
  return { bracket, paren };
}

// linkAt reads [text](href "title") starting at s[i] === "[".
function linkAt(s: string, i: number, pairs: Pairs) {
  let j = pairs.bracket.get(i);
  if (j === undefined) {
    let depth = 0;
    for (j = i; j < s.length; j++) {
      const c = s[j];
      if (c === "\\") j++;
      else if (c === "`") {
        const end = s.indexOf("`", j + 1);
        if (end > 0) j = end;
      } else if (c === "[") depth++;
      else if (c === "]" && --depth === 0) break;
    }
  }
  if (j < 0 || j >= s.length || s[j + 1] !== "(") return null;
  // The "(" right after "]" is never escaped, so its pair is the scan's.
  const k = pairs.paren.get(j + 1) ?? -1;
  if (k < 0) return null;
  const target = s.slice(j + 2, k).trim();
  const href = target.match(/^<([^>]*)>|^(\S*)/)!;
  return { text: s.slice(i + 1, j), href: href[1] ?? href[2], end: k + 1 };
}

// Runs are the runs of one emphasis character in a string; closers are,
// for one delimiter size, the runs that may close it, so finding where an
// emphasis ends is a binary search rather than a scan to the end.
type Runs = { start: number[]; len: number[] };

function runsOf(s: string, c: string): Runs {
  const out: Runs = { start: [], len: [] };
  for (let p = 0; p < s.length; p++) {
    if (s[p] !== c) continue;
    let q = p;
    while (q < s.length && s[q] === c) q++;
    out.start.push(p);
    out.len.push(q - p);
    p = q - 1;
  }
  return out;
}

// link, when given, draws links and images instead of the Wiki's own
// Anchor (the Docs workspace resolves them against its spaces); image
// says the Markdown was an image (![alt](src)), text is its raw label.
// diagrams draws Mermaid code blocks as pictures.
export type Ctx = {
  doc: Doc;
  terms?: string[];
  diagrams?: boolean;
  link?: (
    href: string,
    children: ReactNode,
    image: boolean,
    text: string,
  ) => ReactNode;
};

function linked(
  href: string,
  ctx: Ctx,
  children: ReactNode,
  image = false,
  text = "",
): ReactNode {
  if (ctx.link) return ctx.link(href, children, image, text);
  return (
    <Anchor href={href} ctx={ctx}>
      {children}
    </Anchor>
  );
}

function Anchor({
  href,
  ctx,
  children,
}: {
  href: string;
  ctx: Ctx;
  children: ReactNode;
}) {
  const to = resolveLink(href, ctx.doc);
  if (to.kind === "external")
    return (
      <a
        className="wiki-external"
        href={to.href}
        target="_blank"
        rel="noreferrer"
      >
        {children}
        <ExternalLink size={13} aria-label="(opens in a new tab)" />
      </a>
    );
  if (to.kind === "app") return <a href={to.hash}>{children}</a>;
  if (to.kind === "wiki")
    return <a href={wikiHash(to.slug, to.anchor)}>{children}</a>;
  return (
    <span
      className="wiki-file"
      title={`${to.path}, a file in the WeManageIt repository`}
    >
      <FileCode2 size={14} aria-hidden="true" />
      {children}
    </span>
  );
}

function highlightText(
  text: string,
  terms: string[] | undefined,
  key: string,
): ReactNode {
  if (!terms?.length) return text;
  const re = new RegExp(
    `(${terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})`,
    "gi",
  );
  const parts = text.split(re);
  if (parts.length === 1) return text;
  return parts.map((p, n) => (n % 2 ? <mark key={key + n}>{p}</mark> : p));
}

// maxInline is how deep emphasis and links nest; deeper is text.
const maxInline = 32;

export function inline(s: string, ctx: Ctx, key = "i", depth = 0): ReactNode[] {
  if (depth > maxInline) return [s];
  const out: ReactNode[] = [];
  let buf = "",
    n = 0;
  let pairs: Pairs | undefined;
  const runs: Record<string, Runs> = {};
  const closers: Record<string, number[]> = {};
  // A code span run that found no closing run from a position finds none
  // from any later one either.
  const noCloser = new Map<number, number>();
  // closerAfter is where an emphasis of size opened at i closes, as the
  // scan it replaces found it: the first run after i, at least size long,
  // not after a space, for "_" not before a word character, and not "**"
  // for a single "*".
  const closerAfter = (c: string, size: number, i: number) => {
    const r = (runs[c] ??= runsOf(s, c));
    let list = closers[c + size];
    if (!list) {
      list = [];
      for (let x = 0; x < r.start.length; x++) {
        const at = r.start[x],
          len = r.len[x];
        if (
          at > 0 &&
          !/\s/.test(s[at - 1]) &&
          !(c === "_" && word.test(s[at + len] ?? " ")) &&
          (len === size || (len > size && !(size === 1 && len === 2)))
        )
          list.push(x);
      }
      closers[c + size] = list;
    }
    let lo = 0,
      hi = list.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (r.start[list[mid]] > i) hi = mid;
      else lo = mid + 1;
    }
    if (lo === list.length) return -1;
    const x = list[lo];
    return r.start[x] + r.len[x] - size;
  };
  const flush = () => {
    if (buf)
      out.push(
        <Fragment key={key + n++}>
          {highlightText(buf, ctx.terms, key + n)}
        </Fragment>,
      );
    buf = "";
  };
  const push = (node: ReactNode) => {
    flush();
    out.push(<Fragment key={key + n++}>{node}</Fragment>);
  };
  for (let i = 0; i < s.length;) {
    const c = s[i];
    const rest = s.slice(i);
    if (c === "\\" && s[i + 1] === "\n") {
      push(<br />);
      i += 2;
      continue;
    }
    if (c === "\\" && punct.test(s[i + 1] ?? "")) {
      buf += s[i + 1];
      i += 2;
      continue;
    }
    if (c === "\n") {
      if (buf.endsWith("  ")) {
        buf = buf.trimEnd();
        push(<br />);
      } else buf += " ";
      i++;
      continue;
    }
    if (c === "`") {
      const run = rest.match(/^`+/)![0];
      const failed = noCloser.get(run.length);
      let end =
        failed !== undefined && failed <= i
          ? -1
          : s.indexOf(run, i + run.length);
      // The closing run must be exactly as long as the opening one.
      while (end >= 0 && s[end + run.length] === "`")
        end = s.indexOf(run, end + run.length + 1);
      if (end < 0 && (failed === undefined || i < failed))
        noCloser.set(run.length, i);
      if (end >= 0) {
        let code = s.slice(i + run.length, end).replace(/\n/g, " ");
        if (/^ .*\S.* $/.test(code)) code = code.slice(1, -1);
        push(<code>{highlightText(code, ctx.terms, key + "c" + n)}</code>);
        i = end + run.length;
        continue;
      }
      buf += run;
      i += run.length;
      continue;
    }
    if (c === "[" || (c === "!" && s[i + 1] === "[")) {
      const image = c === "!";
      const link = linkAt(s, image ? i + 1 : i, (pairs ??= pairsOf(s)));
      if (link) {
        const body = image
          ? link.text
          : inline(link.text, ctx, key + "l" + n, depth + 1);
        push(linked(link.href, ctx, body, image, link.text));
        i = link.end;
        continue;
      }
    }
    const auto = rest.match(/^<((?:https?:\/\/|mailto:)[^>\s]+)>/);
    if (auto) {
      push(linked(auto[1], ctx, auto[1].replace(/^mailto:/, "")));
      i += auto[0].length;
      continue;
    }
    const bare =
      (c === "h" || c === "w") && !word.test(s[i - 1] ?? "")
        ? rest.match(/^(?:https?:\/\/|www\.)[^\s<]*[^\s<.,:;"')\]*_]/)
        : null;
    if (bare) {
      const href = bare[0].startsWith("www.") ? "https://" + bare[0] : bare[0];
      push(linked(href, ctx, bare[0]));
      i += bare[0].length;
      continue;
    }
    if (c === "&") {
      const ent = rest.match(/^&([a-z]+|#\d+);/);
      if (ent && (entities[ent[1]] || ent[1].startsWith("#"))) {
        // An out-of-range number (&#99999999;) reads as the replacement
        // character rather than throwing.
        const cp = parseInt(ent[1].slice(1), 10);
        buf +=
          entities[ent[1]] ??
          (cp > 0 && cp <= 0x10ffff ? String.fromCodePoint(cp) : "�");
        i += ent[0].length;
        continue;
      }
    }
    if (c === "*" || c === "_" || (c === "~" && s[i + 1] === "~")) {
      const run = rest.match(
        c === "*" ? /^\*+/ : c === "_" ? /^_+/ : /^~~/,
      )![0];
      const before = s[i - 1] ?? " ";
      const after = s[i + run.length] ?? " ";
      // An underscore inside a word (WMI_TEST_RESTIC) is never emphasis.
      const opens = !/\s/.test(after) && !(c === "_" && word.test(before));
      const size = c === "~" ? 2 : Math.min(run.length, 3);
      if (opens) {
        // A longer closing run closes with its last characters, as in
        // **name: *value*** or **Config.***; a lone ** inside *…* opens
        // a strong of its own.
        const found = closerAfter(c, size, i);
        if (found >= 0) {
          const inner = inline(
            s.slice(i + size, found),
            ctx,
            key + "e" + n,
            depth + 1,
          );
          push(
            c === "~" ? (
              <del>{inner}</del>
            ) : size === 3 ? (
              <strong>
                <em>{inner}</em>
              </strong>
            ) : size === 2 ? (
              <strong>{inner}</strong>
            ) : (
              <em>{inner}</em>
            ),
          );
          i = found + size;
          continue;
        }
      }
      buf += run;
      i += run.length;
      continue;
    }
    buf += c;
    i++;
  }
  flush();
  return out;
}

// --- Code ------------------------------------------------------------------

const hashComments =
  /^(sh|bash|shell|zsh|console|powershell|ps1|dockerfile|nginx|ini|toml|yaml|yml|python|py|conf|env|text|)$/;
const keywords: Record<string, string[]> = {
  js: "const let var function return if else for while of in async await import from export default new class extends throw try catch finally typeof true false null undefined".split(
    " ",
  ),
  python:
    "def return if elif else for while in import from as None True False class with try except finally raise lambda and or not pass yield async await".split(
      " ",
    ),
  sh: "if then else elif fi for in do done case esac while function export local return".split(
    " ",
  ),
};
const family = (lang: string) =>
  /^(js|javascript|ts|typescript|tsx|jsx|json|jsonc)$/.test(lang)
    ? "js"
    : /^(py|python)$/.test(lang)
      ? "python"
      : /^(sh|bash|shell|zsh|console)$/.test(lang)
        ? "sh"
        : lang;

// highlight colours code by a few token kinds. It is a reading aid, not a
// parser: comments, strings, keys, numbers and keywords.
export function highlight(code: string, lang: string): ReactNode[] {
  const f = family(lang);
  const parts: string[] = [];
  if (f === "js")
    parts.push("(?<comment>\\/\\/[^\\n]*|\\/\\*[\\s\\S]*?\\*\\/)");
  else if (hashComments.test(lang))
    parts.push("(?<comment>(?:^|(?<=\\s))#[^\\n]*)");
  if (/^(yaml|yml)$/.test(lang))
    parts.push("(?<key>^[ \\t]*(?:- )?[\\w.\\-/\"']+(?=:(?:\\s|$)))");
  if (/^(toml|ini|conf|env)$/.test(lang))
    parts.push("(?<key>^[ \\t]*\\[[^\\]\\n]+\\]|^[ \\t]*[\\w.\\-]+(?=\\s*=))");
  if (/^(json|jsonc)$/.test(lang))
    parts.push('(?<key>"(?:[^"\\\\\\n]|\\\\.)*"(?=\\s*:))');
  parts.push(
    f === "js"
      ? "(?<string>\"(?:[^\"\\\\\\n]|\\\\.)*\"|'(?:[^'\\\\\\n]|\\\\.)*'|`(?:[^`\\\\]|\\\\.)*`)"
      : "(?<string>\"(?:[^\"\\\\\\n]|\\\\.)*\"|'[^'\\n]*')",
  );
  parts.push("(?<number>\\b\\d+(?:\\.\\d+)?\\b)");
  const kw = keywords[f];
  if (kw) parts.push(`(?<keyword>\\b(?:${kw.join("|")})\\b)`);
  if (f === "sh") parts.push("(?<variable>\\$\\{?[A-Za-z_][A-Za-z0-9_]*\\}?)");
  const re = new RegExp(parts.join("|"), "gm");
  const out: ReactNode[] = [];
  let last = 0,
    n = 0;
  for (const m of code.matchAll(re)) {
    const kind = Object.entries(m.groups ?? {}).find(
      ([, v]) => v !== undefined,
    )?.[0];
    if (!kind || !m[0]) continue;
    if (m.index! > last) out.push(code.slice(last, m.index));
    out.push(
      <span key={n++} className={"tok-" + kind}>
        {m[0]}
      </span>,
    );
    last = m.index! + m[0].length;
  }
  out.push(code.slice(last));
  return out;
}

const langNames: Record<string, string> = {
  sh: "Shell",
  bash: "Shell",
  shell: "Shell",
  powershell: "PowerShell",
  ts: "TypeScript",
  typescript: "TypeScript",
  js: "JavaScript",
  javascript: "JavaScript",
  json: "JSON",
  yaml: "YAML",
  yml: "YAML",
  toml: "TOML",
  ini: "INI",
  python: "Python",
  py: "Python",
  dockerfile: "Dockerfile",
  mermaid: "Mermaid",
  nginx: "nginx",
  text: "Text",
};

function CodeBlock({ code, lang }: { code: string; lang: string }) {
  const [copied, setCopied] = useState<"" | "done" | "failed">("");
  async function copy() {
    try {
      await navigator.clipboard.writeText(code);
      setCopied("done");
    } catch {
      setCopied("failed");
    }
    setTimeout(() => setCopied(""), 1800);
  }
  return (
    <figure className="wiki-code">
      <figcaption>
        <span>{langNames[lang] ?? (lang || "Code")}</span>
        <button type="button" className="wiki-copy" onClick={() => void copy()}>
          {copied === "done" ? <Check size={15} /> : <Copy size={15} />}
          <span aria-live="polite">
            {copied === "done"
              ? "Copied"
              : copied === "failed"
                ? "Copy Failed"
                : "Copy"}
          </span>
        </button>
      </figcaption>
      <pre tabIndex={0}>
        <code>{highlight(code, lang)}</code>
      </pre>
    </figure>
  );
}

// Diagram draws a Mermaid block, with its source as the fallback while it
// loads and when it cannot be drawn.
function Diagram({ code }: { code: string }) {
  const [src, setSrc] = useState("");
  const theme = useTheme();
  useEffect(() => {
    let live = true;
    import("../docs/mermaid")
      .then((m) => m.renderMermaid(code))
      .then((url) => live && setSrc(url))
      .catch(() => undefined);
    return () => {
      live = false;
    };
  }, [code, theme]);
  if (!src) return <CodeBlock code={code} lang="mermaid" />;
  return (
    <figure className="wiki-diagram">
      <DiagramPicture src={src} alt="Diagram; its source is below" />
      <details>
        <summary>Diagram Source</summary>
        <CodeBlock code={code} lang="mermaid" />
      </details>
    </figure>
  );
}

// --- Blocks ----------------------------------------------------------------

export function Markdown({ blocks, ctx }: { blocks: Block[]; ctx: Ctx }) {
  return <>{blocks.map((b, n) => render(b, ctx, "b" + n, false))}</>;
}

function render(b: Block, ctx: Ctx, key: string, tight: boolean): ReactNode {
  switch (b.t) {
    case "heading": {
      const H = `h${b.level}` as "h2";
      return (
        <H key={key} id={"wiki-" + b.id} className="wiki-heading">
          {inline(b.text, ctx, key)}
          {b.level > 1 && (
            <a
              className="wiki-anchor"
              href={wikiHash(ctx.doc.slug, b.id)}
              aria-label={`Link to ${plain(b.text)}`}
            >
              <Link2 size={16} aria-hidden="true" />
            </a>
          )}
        </H>
      );
    }
    case "para":
      return tight ? (
        <Fragment key={key}>{inline(b.text, ctx, key)}</Fragment>
      ) : (
        <p key={key}>{inline(b.text, ctx, key)}</p>
      );
    case "code":
      return ctx.diagrams && b.lang === "mermaid" ? (
        <Diagram key={key} code={b.code} />
      ) : (
        <CodeBlock key={key} code={b.code} lang={b.lang} />
      );
    case "hr":
      return <hr key={key} />;
    case "quote":
      return (
        <blockquote key={key}>
          {b.blocks.map((c, n) => render(c, ctx, key + "q" + n, false))}
        </blockquote>
      );
    case "table":
      return (
        <div
          key={key}
          className="wiki-table"
          tabIndex={0}
          role="region"
          aria-label="Table"
        >
          <table>
            {/* A table written without headings (| | |) has no empty bar. */}
            {b.head.some((h) => h) && (
              <thead>
                <tr>
                  {b.head.map((h, n) => (
                    <th
                      key={n}
                      scope="col"
                      style={{ textAlign: b.align[n] || undefined }}
                    >
                      {inline(h, ctx, key + "h" + n)}
                    </th>
                  ))}
                </tr>
              </thead>
            )}
            <tbody>
              {b.rows.map((r, y) => (
                <tr key={y}>
                  {r.map((c, x) => (
                    <td key={x} style={{ textAlign: b.align[x] || undefined }}>
                      {inline(c, ctx, key + "c" + y + "-" + x)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      );
    case "list": {
      const L = b.ordered ? "ol" : "ul";
      return (
        <L
          key={key}
          start={b.ordered && b.start !== 1 ? b.start : undefined}
          className={b.loose ? "loose" : undefined}
        >
          {b.items.map((item, n) => {
            const first = item[0];
            const task =
              first?.t === "para" ? first.text.match(/^\[([ xX])\]\s+/) : null;
            const content = task
              ? [
                  {
                    ...first,
                    text: (first as { text: string }).text.slice(
                      task[0].length,
                    ),
                  },
                  ...item.slice(1),
                ]
              : item;
            return (
              <li key={n} className={task ? "wiki-task" : undefined}>
                {task && (
                  <input
                    type="checkbox"
                    checked={task[1] !== " "}
                    readOnly
                    disabled
                    aria-label={task[1] !== " " ? "Done" : "Not done"}
                  />
                )}
                {content.map((c, m) =>
                  render(c as Block, ctx, key + "l" + n + "-" + m, !b.loose),
                )}
              </li>
            );
          })}
        </L>
      );
    }
  }
}

// outline is a document's table of contents: its second and third level
// headings.
export function outline(blocks: Block[]) {
  const out: { level: number; text: string; id: string }[] = [];
  const walk = (bs: Block[]) => {
    for (const b of bs) {
      if (b.t === "heading" && (b.level === 2 || b.level === 3))
        out.push({ level: b.level, text: plain(b.text), id: b.id });
      else if (b.t === "quote") walk(b.blocks);
    }
  };
  walk(blocks);
  return out;
}

// text is a block's readable text, for search.
export function textOf(b: Block): string {
  switch (b.t) {
    case "heading":
    case "para":
      return plain(b.text).replace(/\n/g, " ");
    case "code":
      return b.code;
    case "quote":
      return b.blocks.map(textOf).join(" ");
    case "list":
      return b.items.map((i) => i.map(textOf).join(" ")).join(" ");
    case "table":
      return [b.head, ...b.rows].map((r) => r.map(plain).join(" ")).join(" ");
    case "hr":
      return "";
  }
}
