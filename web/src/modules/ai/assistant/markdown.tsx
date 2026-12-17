// A small Markdown renderer for the assistant's replies. It builds React
// elements only, never HTML from text, so a reply cannot inject markup.
// Links to outside hosts are shown plainly, their host first (as punycode)
// and then their address, isolated from the text around them, and never
// followed by themselves. A link with masked values (placeholders, which
// Core never fills in inside links) or with invisible or direction
// characters is shown as text with a note, not as a link. Images are never
// loaded (their text and address are shown instead), and only in-app links
// (#Page) are clickable as links without a visible address.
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

/** hiddenChars finds invisible and direction characters: zero-width
 * spaces and joiners, direction marks, embeddings, overrides and isolates,
 * the byte order mark and the soft hyphen. */
const hiddenChars =
  /[\u00AD\u061C\u180E\u200B-\u200F\u202A-\u202E\u2060-\u2064\u2066-\u2069\uFEFF]/;
export const hasHiddenChars = (s: string) => hiddenChars.test(s);

/** showHidden writes each invisible or direction character as its code. */
export const showHidden = (s: string) =>
  s.replace(
    new RegExp(hiddenChars.source, "g"),
    (c) => `<U+${c.charCodeAt(0).toString(16).toUpperCase().padStart(4, "0")}>`,
  );

/** hasPlaceholder finds the assistant's placeholders, which Core leaves as
 * they are inside links. */
export const hasPlaceholder = (s: string) =>
  /host-\d+\.example\.invalid|person-\d+@example\.invalid|\bip-\d+\b|\[(secret|token|masked)-\d+\]|%5B(secret|token|masked)-\d+%5D/i.test(
    s,
  );

/** hostOf is a link's host as the browser reads it: punycode for
 * international names, so a look-alike name shows what it really is. */
export function hostOf(href: string): string {
  try {
    return new URL(href).hostname;
  } catch {
    return "";
  }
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
  // Spaces end an address; the byte order mark (which \s includes) does
  // not, so a link hiding one is still caught and shown as codes.
  if (/[^\S\uFEFF]/.test(href) || href.length > 2000) return null;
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
            Image not loaded: <bdi>{showHidden(n.alt) || "no description"}</bdi>
            {n.href && (
              <span className="ai-md-url">
                {" "}
                (<bdi>{showHidden(n.href)}</bdi>)
              </span>
            )}
          </span>
        );
      case "link":
        if (n.kind === "in-app")
          return (
            <a key={k} href={n.href}>
              {n.text}
            </a>
          );
        if (n.kind === "outside") return <OutsideLink key={k} {...n} />;
        return (
          <span key={k}>
            <bdi>{showHidden(n.text)}</bdi>{" "}
            <span className="ai-md-url">
              (<bdi>{showHidden(n.href)}</bdi>)
            </span>
          </span>
        );
    }
  });
}

/** OutsideLink shows a link to another site: its host first, then the
 * address, opened only by the person and without a referrer. With masked
 * values or hidden characters it is text with a note instead. */
function OutsideLink({ text, href }: { text: string; href: string }) {
  const host = hostOf(href);
  const label = text && text !== href ? text : "";
  const hidden = hasHiddenChars(href) || hasHiddenChars(text);
  const masked = hasPlaceholder(href);
  if (hidden || masked || !host)
    return (
      <span className="ai-md-link ai-md-link-held">
        {label && (
          <>
            <bdi>{showHidden(label)}</bdi>{" "}
          </>
        )}
        <span className="ai-md-url">
          <bdi>{showHidden(href)}</bdi>
        </span>{" "}
        <span className="ai-md-note">
          {hidden
            ? "Not a link: it has invisible or direction characters, shown as codes."
            : masked
              ? "Not a link: masked values in it were not filled in."
              : "Not a link: its address could not be read."}
        </span>
      </span>
    );
  return (
    <span className="ai-md-link">
      {label && (
        <>
          <bdi>{label}</bdi>{" "}
        </>
      )}
      <span className="ai-md-host">
        <bdi>{host}</bdi>
      </span>{" "}
      <a
        href={href}
        target="_blank"
        rel="noopener noreferrer nofollow"
        referrerPolicy="no-referrer"
        className="ai-md-url"
      >
        <bdi>{href}</bdi>
      </a>
    </span>
  );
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
