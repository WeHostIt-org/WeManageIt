// A small Markdown renderer for the assistant's replies. It builds React
// elements only, never HTML from text, so a reply cannot inject markup.
// Links to outside hosts are shown plainly with their address and never
// followed by themselves, images are never loaded (their text and address
// are shown instead), and only in-app links (#Page) are clickable as links
// without a visible address.
import type { ReactNode } from "react";

export type Inline =
  | { t: "text"; v: string }
  | { t: "code"; v: string }
  | { t: "strong"; c: Inline[] }
  | { t: "em"; c: Inline[] }
  | { t: "link"; text: string; href: string; kind: LinkKind }
  | { t: "image"; alt: string; href: string };

export type Block =
  | { t: "p"; c: Inline[] }
  | { t: "h"; level: number; c: Inline[] }
  | { t: "code"; lang: string; v: string }
  | { t: "list"; ordered: boolean; items: Inline[][] }
  | { t: "quote"; c: Inline[] };

/** in-app: #Page links; outside: http(s) to any host; refused: anything else
 * (javascript:, data:, protocol-relative and the like), shown as text. */
export type LinkKind = "in-app" | "outside" | "refused";

export function linkKind(href: string): LinkKind {
  const h = href.trim();
  if (/^#[A-Za-z0-9%&/_.~=?-]*$/.test(h)) return "in-app";
  if (/^https?:\/\/[^\s/]+/i.test(h)) return "outside";
  return "refused";
}

// Inline parsing: code spans, images, links, bold and italics. The scan is
// linear: each step consumes at least one character.
export function parseInline(src: string, depth = 0): Inline[] {
  const out: Inline[] = [];
  let text = "";
  const flush = () => {
    if (text) out.push({ t: "text", v: text });
    text = "";
  };
  let i = 0;
  while (i < src.length) {
    const ch = src[i];
    if (ch === "`") {
      const end = src.indexOf("`", i + 1);
      if (end > i) {
        flush();
        out.push({ t: "code", v: src.slice(i + 1, end) });
        i = end + 1;
        continue;
      }
    }
    if (ch === "!" && src[i + 1] === "[") {
      const m = linkAt(src, i + 1);
      if (m) {
        flush();
        out.push({ t: "image", alt: m.text, href: m.href });
        i = m.end;
        continue;
      }
    }
    if (ch === "[") {
      const m = linkAt(src, i);
      if (m) {
        flush();
        out.push({
          t: "link",
          text: m.text,
          href: m.href,
          kind: linkKind(m.href),
        });
        i = m.end;
        continue;
      }
    }
    if ((ch === "*" || ch === "_") && depth < 3) {
      const double = src[i + 1] === ch;
      const mark = double ? ch + ch : ch;
      const end = src.indexOf(mark, i + mark.length);
      // Not a lone star in arithmetic or a snake_case name.
      const before = i > 0 ? src[i - 1] : " ";
      if (
        end > i + mark.length &&
        !/\s/.test(src[i + mark.length]) &&
        !(ch === "_" && /\w/.test(before))
      ) {
        flush();
        const inner = parseInline(src.slice(i + mark.length, end), depth + 1);
        out.push(double ? { t: "strong", c: inner } : { t: "em", c: inner });
        i = end + mark.length;
        continue;
      }
    }
    text += ch;
    i++;
  }
  flush();
  return out;
}

function linkAt(src: string, open: number) {
  const close = src.indexOf("]", open + 1);
  if (close < 0 || src[close + 1] !== "(") return null;
  const end = src.indexOf(")", close + 2);
  if (end < 0) return null;
  const href = src.slice(close + 2, end).trim();
  if (/\s/.test(href) || href.length > 2000) return null;
  return { text: src.slice(open + 1, close), href, end: end + 1 };
}

export function parseBlocks(src: string): Block[] {
  const lines = src.replace(/\r\n?/g, "\n").split("\n");
  const out: Block[] = [];
  let para: string[] = [];
  const flushPara = () => {
    if (para.length) out.push({ t: "p", c: parseInline(para.join(" ")) });
    para = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const fence = /^\s*(```|~~~)\s*([\w+-]*)\s*$/.exec(line);
    if (fence) {
      flushPara();
      const body: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith(fence[1])) {
        body.push(lines[i]);
        i++;
      }
      out.push({ t: "code", lang: fence[2], v: body.join("\n") });
      continue;
    }
    if (!line.trim()) {
      flushPara();
      continue;
    }
    const h = /^(#{1,6})\s+(.*)$/.exec(line);
    if (h) {
      flushPara();
      out.push({ t: "h", level: h[1].length, c: parseInline(h[2]) });
      continue;
    }
    const q = /^>\s?(.*)$/.exec(line);
    if (q) {
      flushPara();
      out.push({ t: "quote", c: parseInline(q[1]) });
      continue;
    }
    const li = /^\s*([-*+]|\d{1,3}[.)])\s+(.*)$/.exec(line);
    if (li) {
      flushPara();
      const ordered = /\d/.test(li[1]);
      const last = out[out.length - 1];
      const item = parseInline(li[2]);
      if (last && last.t === "list" && last.ordered === ordered)
        last.items.push(item);
      else out.push({ t: "list", ordered, items: [item] });
      continue;
    }
    para.push(line.trim());
  }
  flushPara();
  return out;
}

function inline(c: Inline[], key = ""): ReactNode[] {
  return c.map((n, i) => {
    const k = key + i;
    switch (n.t) {
      case "text":
        return n.v;
      case "code":
        return <code key={k}>{n.v}</code>;
      case "strong":
        return <strong key={k}>{inline(n.c, k + "-")}</strong>;
      case "em":
        return <em key={k}>{inline(n.c, k + "-")}</em>;
      case "image":
        // Never loaded: a remote image could carry data out in its address.
        return (
          <span key={k} className="ai-md-image">
            Image not loaded: {n.alt || "no description"}
            {n.href && <span className="ai-md-url"> ({n.href})</span>}
          </span>
        );
      case "link":
        if (n.kind === "in-app")
          return (
            <a key={k} href={n.href}>
              {n.text}
            </a>
          );
        if (n.kind === "outside")
          // Shown plainly: the address in full, opened only by the person,
          // without a referrer.
          return (
            <span key={k} className="ai-md-link">
              {n.text && n.text !== n.href && <>{n.text} </>}
              <a
                href={n.href}
                target="_blank"
                rel="noopener noreferrer nofollow"
                referrerPolicy="no-referrer"
                className="ai-md-url"
              >
                {n.href}
              </a>
            </span>
          );
        return (
          <span key={k}>
            {n.text} <span className="ai-md-url">({n.href})</span>
          </span>
        );
    }
  });
}

export function Markdown({ text }: { text: string }) {
  return (
    <div className="ai-md">
      {parseBlocks(text).map((b, i) => {
        switch (b.t) {
          case "p":
            return <p key={i}>{inline(b.c)}</p>;
          case "h":
            // Reply headings sit below the panel's own: shown as strong text.
            return (
              <p key={i} className="ai-md-heading">
                <strong>{inline(b.c)}</strong>
              </p>
            );
          case "code":
            return (
              <pre key={i} tabIndex={0} aria-label="Code">
                <code>{b.v}</code>
              </pre>
            );
          case "quote":
            return <blockquote key={i}>{inline(b.c)}</blockquote>;
          case "list": {
            const items = b.items.map((it, j) => <li key={j}>{inline(it)}</li>);
            return b.ordered ? (
              <ol key={i}>{items}</ol>
            ) : (
              <ul key={i}>{items}</ul>
            );
          }
        }
      })}
    </div>
  );
}
