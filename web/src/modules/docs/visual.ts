// The Visual mode of the Docs editor edits the rendered page directly
// (contentEditable), one top-level block at a time, and turns the blocks a
// person changed back into Markdown, which stays the page's only source.
// Blocks nobody touched keep their exact text. A block the converter below
// cannot carry over unchanged (it would read differently afterwards) is
// shown read-only, with Edit In Write.
//
// The converter keeps the structure Markdown can hold: headings,
// paragraphs, emphasis, code, links, images, lists and task items, quotes,
// callouts, tables, code blocks and rules. Anything else becomes its text.

const esc = (s: string) =>
  s
    .replace(/([\\`*_[\]<>~|]|^#)/g, "\\$1")
    .replace(/^(\d+)([.)])/, "$1\\$2")
    .replace(/^([-+=])/, "\\$1");

function inlineMd(node: Node): string {
  if (node.nodeType === Node.TEXT_NODE)
    return esc((node.textContent ?? "").replace(/ /g, " "));
  if (!(node instanceof HTMLElement)) return "";
  const inner = () => Array.from(node.childNodes).map(inlineMd).join("");
  const wrap = (mark: string) => {
    const s = inner();
    if (!s.trim()) return s;
    // Markers hug the words: spaces stay outside.
    const lead = s.match(/^\s*/)![0],
      trail = s.match(/\s*$/)![0];
    return lead + mark + s.trim() + mark + trail;
  };
  switch (node.tagName) {
    case "BR":
      return "  \n";
    case "STRONG":
    case "B":
      return wrap("**");
    case "EM":
    case "I":
      return wrap("_");
    case "DEL":
    case "S":
    case "STRIKE":
      return wrap("~~");
    case "CODE": {
      const t = node.textContent ?? "";
      const fence = t.includes("`") ? "`` " : "`";
      return fence + t + (fence === "`" ? "`" : " ``");
    }
    case "A": {
      const href = node.dataset.href ?? node.getAttribute("href") ?? "";
      const text = node.textContent ?? "";
      // A link showing its own address was an autolink, and stays one.
      if (
        /^(https?:\/\/|mailto:)[^\s<>]+$/.test(href) &&
        (text === href || "mailto:" + text === href)
      )
        return `<${href}>`;
      return `[${inner()}](${href.replace(/[()\s]/g, encodeURIComponent)})`;
    }
    case "IMG": {
      const src = node.dataset.src ?? node.getAttribute("src") ?? "";
      let alt = node.getAttribute("alt") ?? "";
      // Balanced brackets read back as they were; others are dropped.
      let depth = 0;
      for (const ch of alt) {
        depth += ch === "[" ? 1 : ch === "]" ? -1 : 0;
        if (depth < 0) break;
      }
      if (depth !== 0) alt = alt.replace(/[[\]]/g, "");
      return `![${alt}](${src})`;
    }
    case "INPUT":
      return "";
    case "svg":
    case "SVG":
      return "";
    default:
      if (node.classList.contains("sr-only")) return "";
      if (node.getAttribute("aria-hidden") === "true") return "";
      return inner();
  }
}

const blockTags = new Set([
  "P",
  "DIV",
  "H1",
  "H2",
  "H3",
  "H4",
  "H5",
  "H6",
  "UL",
  "OL",
  "BLOCKQUOTE",
  "ASIDE",
  "PRE",
  "TABLE",
  "HR",
  "FIGURE",
]);

function cellMd(el: Element) {
  return inlineMd(el).replace(/\|/g, "\\|").replace(/\n/g, " ").trim();
}

function listMd(el: HTMLElement, depth: number): string[] {
  const out: string[] = [];
  const ordered = el.tagName === "OL";
  let n = Number(el.getAttribute("start") || 1);
  for (const li of Array.from(el.children)) {
    if (li.tagName !== "LI") continue;
    const box = li.querySelector(":scope > input[type=checkbox]");
    const marker =
      (ordered ? `${n++}.` : "-") +
      " " +
      (box ? ((box as HTMLInputElement).checked ? "[x] " : "[ ] ") : "");
    const pad = "  ".repeat(depth);
    const text: string[] = [];
    const nested: string[] = [];
    for (const c of Array.from(li.childNodes)) {
      if (
        c instanceof HTMLElement &&
        (c.tagName === "UL" || c.tagName === "OL")
      )
        nested.push(...listMd(c, depth + 1));
      else if (c instanceof HTMLElement && c.tagName === "P")
        text.push(inlineMd(c));
      else text.push(inlineMd(c));
    }
    out.push(pad + marker + text.join("").trim());
    out.push(...nested);
  }
  return out;
}

function blockMd(el: Node): string {
  if (el.nodeType === Node.TEXT_NODE) {
    const t = (el.textContent ?? "").trim();
    return t ? esc(t) : "";
  }
  if (!(el instanceof HTMLElement)) return "";
  const tag = el.tagName;
  if (/^H[1-6]$/.test(tag)) {
    // The page title is the h1; a page's own headings start at h2 (#).
    const level = Math.max(1, Number(tag[1]) - 1);
    return "#".repeat(level) + " " + inlineMd(el).trim();
  }
  switch (tag) {
    case "P":
      return inlineMd(el).trim();
    case "HR":
      return "---";
    case "UL":
    case "OL":
      return listMd(el, 0).join("\n");
    case "PRE":
    case "FIGURE": {
      const lang = el.dataset.lang ?? "";
      const code =
        el.dataset.code ??
        el.querySelector("code")?.textContent ??
        el.textContent ??
        "";
      const fence = code.includes("```") ? "~~~" : "```";
      return `${fence}${lang}\n${code.replace(/\n$/, "")}\n${fence}`;
    }
    case "BLOCKQUOTE":
      return childrenMd(el)
        .split("\n")
        .map((l) => (l ? "> " + l : ">"))
        .join("\n");
    case "ASIDE": {
      const kind = el.dataset.callout ?? "NOTE";
      const body = Array.from(el.childNodes)
        .filter(
          (c) =>
            !(
              c instanceof HTMLElement &&
              c.classList.contains("docs-callout-title")
            ),
        )
        .map(blockMd)
        .filter(Boolean)
        .join("\n\n");
      return [`[!${kind}]`, ...body.split("\n")]
        .map((l) => (l ? "> " + l : ">"))
        .join("\n");
    }
    case "TABLE": {
      const rows = Array.from(el.querySelectorAll("tr"));
      if (!rows.length) return "";
      const head = Array.from(rows[0].children).map(cellMd);
      const align = Array.from(rows[0].children).map((c) => {
        const a = (c as HTMLElement).style.textAlign;
        return a === "center"
          ? ":---:"
          : a === "right"
            ? "---:"
            : a === "left"
              ? ":---"
              : "---";
      });
      const lines = [
        "| " + head.join(" | ") + " |",
        "| " + align.join(" | ") + " |",
      ];
      for (const r of rows.slice(1))
        lines.push(
          "| " + Array.from(r.children).map(cellMd).join(" | ") + " |",
        );
      return lines.join("\n");
    }
    case "DIV":
      // A table's scroll region, or a line the browser wrapped in a div.
      if (el.querySelector(":scope > table")) return childrenMd(el);
      if (Array.from(el.children).some((c) => blockTags.has(c.tagName)))
        return childrenMd(el);
      return inlineMd(el).trim();
    default:
      return inlineMd(el).trim();
  }
}

function childrenMd(el: HTMLElement): string {
  const parts: string[] = [];
  let run = "";
  for (const c of Array.from(el.childNodes)) {
    if (c instanceof HTMLElement && blockTags.has(c.tagName)) {
      if (run.trim()) parts.push(run.trim());
      run = "";
      const md = blockMd(c);
      if (md) parts.push(md);
    } else run += inlineMd(c);
  }
  if (run.trim()) parts.push(run.trim());
  return parts.join("\n\n");
}

/** markdownFromDom reads the Visual editor back as Markdown. */
export function markdownFromDom(root: HTMLElement): string {
  return (
    childrenMd(root)
      .replace(/\n{3,}/g, "\n\n")
      .trim() + "\n"
  );
}

// --- Blocks -----------------------------------------------------------------

/** A top-level block of the page as Visual mode shows it. */
export type VisualBlock = {
  // from and to are where the block's text is in the source.
  from: number;
  to: number;
  source: string;
  // html is the block's markup as the browser holds it when drawn: while
  // it is unchanged, the block reads back as its source.
  html: string;
  // fixed blocks cannot be converted back unchanged, so they are shown
  // read-only and always read back as their source.
  fixed: boolean;
};

export type VisualModel = { source: string; blocks: VisualBlock[] };

/** splitBlocks finds the source text of each top-level block. */
export function splitBlocks(
  source: string,
  ranges: [number, number][],
): { from: number; to: number }[] {
  // A lone carriage return counts as a line break for the reader but not
  // here: such a page is one block.
  if (/\r(?!\n)/.test(source))
    return source.trim() ? [{ from: 0, to: source.length }] : [];
  const lines = source.split("\n");
  const starts: number[] = [];
  let at = 0;
  for (const l of lines) {
    starts.push(at);
    at += l.length + 1;
  }
  const out: { from: number; to: number }[] = [];
  for (const [a, b] of ranges) {
    const last = Math.min(b, lines.length) - 1;
    if (last < a) continue;
    out.push({
      from: starts[a],
      to: starts[last] + lines[last].replace(/\r$/, "").length,
    });
  }
  return out;
}

const editLabel = "Edit In Write";

/** drawVisual fills root with the page's blocks, each in its own wrapper,
 * and works out which of them can be converted back. markup draws one
 * block's Markdown as HTML. */
export function drawVisual(
  root: HTMLElement,
  source: string,
  ranges: [number, number][],
  markup: (md: string) => string,
): VisualModel {
  const spans = splitBlocks(source, ranges);
  root.innerHTML = spans
    .map(
      (s, k) =>
        `<div class="docs-vblock" data-block="${k}">${markup(source.slice(s.from, s.to))}</div>`,
    )
    .join("");
  const probe = document.createElement("div");
  const blocks: VisualBlock[] = [];
  root.querySelectorAll<HTMLElement>(":scope > .docs-vblock").forEach((el) => {
    const k = Number(el.dataset.block);
    const span = spans[k];
    const html = el.innerHTML;
    probe.innerHTML = markup(markdownFromDom(el));
    // A code block alone is not editable here either (its text is kept
    // whole), so it offers Edit In Write too.
    const codeOnly =
      el.children.length === 1 && el.firstElementChild?.tagName === "PRE";
    const fixed = codeOnly || probe.innerHTML !== html;
    if (fixed) {
      el.contentEditable = "false";
      el.classList.add("docs-vblock-fixed");
      const button = document.createElement("button");
      button.type = "button";
      button.className = "docs-vblock-edit";
      button.dataset.editBlock = String(k);
      button.textContent = editLabel;
      el.appendChild(button);
    }
    blocks.push({
      ...span,
      source: source.slice(span.from, span.to),
      html,
      fixed,
    });
  });
  return { source, blocks };
}

/** readVisual reads the Visual editor back as Markdown: untouched and
 * read-only blocks as their exact source (with the space between them as
 * it was), changed blocks and new text through the converter. */
export function readVisual(root: HTMLElement, model: VisualModel): string {
  type Part = { md: string; k?: number };
  const parts: Part[] = [];
  let loose: Node[] = [];
  const convert = (nodes: Node[]) => {
    const holder = document.createElement("div");
    for (const n of nodes) holder.appendChild(n.cloneNode(true));
    holder.querySelectorAll(".docs-vblock-edit").forEach((b) => b.remove());
    return markdownFromDom(holder).trim();
  };
  const flush = () => {
    if (!loose.length) return;
    const md = convert(loose);
    if (md) parts.push({ md });
    loose = [];
  };
  for (const n of Array.from(root.childNodes)) {
    const k =
      n instanceof HTMLElement && n.dataset.block !== undefined
        ? Number(n.dataset.block)
        : NaN;
    const b = model.blocks[k];
    if (!b) {
      loose.push(n);
      continue;
    }
    flush();
    if (b.fixed || (n as HTMLElement).innerHTML === b.html)
      parts.push({ md: b.source, k });
    else {
      const md = convert(Array.from(n.childNodes));
      if (md) parts.push({ md });
    }
  }
  flush();
  if (!parts.length) return "";
  const { source, blocks } = model;
  let out = parts[0].k === 0 ? source.slice(0, blocks[0].from) : "";
  parts.forEach((p, x) => {
    if (x > 0) {
      const a = parts[x - 1].k;
      out +=
        a !== undefined && p.k === a + 1
          ? source.slice(blocks[a].to, blocks[p.k].from)
          : "\n\n";
    }
    out += p.md;
  });
  const last = parts[parts.length - 1].k;
  out += last === blocks.length - 1 ? source.slice(blocks[last].to) : "\n";
  return out;
}
