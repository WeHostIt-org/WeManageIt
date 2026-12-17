// The Visual mode of the Docs editor edits the rendered page directly
// (contentEditable) and turns it back into Markdown, which stays the page's
// only source. Only the structure Markdown can hold survives: headings,
// paragraphs, emphasis, code, links, images, lists and task items, quotes,
// callouts, tables, code blocks and rules. Anything else becomes its text.

const esc = (s: string) => s.replace(/([\\`*_[\]<>]|^#|^\d+\.)/g, "\\$1");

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
      return `[${inner()}](${href.replace(/[()\s]/g, encodeURIComponent)})`;
    }
    case "IMG": {
      const src = node.dataset.src ?? node.getAttribute("src") ?? "";
      return `![${(node.getAttribute("alt") ?? "").replace(/[[\]]/g, "")}](${src})`;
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
      const lines = [
        "| " + head.join(" | ") + " |",
        "| " + head.map(() => "---").join(" | ") + " |",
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
