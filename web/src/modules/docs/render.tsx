import {
  Fragment,
  useContext,
  useEffect,
  useState,
  type ReactNode,
} from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { ExternalLink, Info, Lightbulb, Link2, Paperclip } from "lucide-react";
import { AlertTriangle, OctagonAlert, ShieldAlert } from "lucide-react";
import {
  highlight,
  inline,
  parse,
  slugger,
  type Block,
  type Ctx,
} from "../wiki/markdown";
import type { Doc } from "../wiki/catalog";
import {
  docsHash,
  isAttachment,
  linkTarget,
  liveBlockOf,
  liveRefsOf,
} from "./model";
import { LiveBlock, LiveProvider } from "./Live";
import { InTenant } from "../../lib/in-tenant";
import { Diagram, Picture } from "../../components/DiagramViewer";
import { useTheme } from "./useTheme";

// The Docs workspace's Markdown view. Pages are written by people, so the
// text is untrusted: it is parsed into React elements and never set as
// HTML, links are limited to http, https, mailto and pages of the space,
// and only images stored with a page are loaded. Mermaid diagrams render
// to a picture (an <img>), where nothing in them can run.

// The wiki reader keys some things on its own document; Docs pages have
// none, so they share this empty one.
const noDoc: Doc = {
  slug: "",
  file: "",
  path: "",
  label: "",
  title: "",
  summary: "",
  section: "",
  markdown: "",
  pages: [],
};

export type View = {
  // The page's space key and path, to resolve relative links.
  space: string;
  path: string;
  // onNavigate opens a page link inside the app (the hash it goes to).
  onNavigate?: (hash: string) => void;
  // images says which image addresses load beside those stored with a page
  // (a workspace's own attachments); the rest are never fetched.
  images?: (src: string) => boolean;
  // visual marks the copy shown in the Visual editor: links and images
  // keep their Markdown address, code blocks stay whole and uneditable.
  visual?: boolean;
  // page is the saved page shown, whose live blocks may run items; none
  // in previews.
  page?: string;
};

function docsCtx(view: View): Ctx {
  const loads = (src: string) => isAttachment(src) || !!view.images?.(src);
  return {
    doc: noDoc,
    link(href, children, image, text) {
      if (view.visual)
        return image ? (
          <img
            className="docs-image"
            src={loads(href) ? href : undefined}
            data-src={href}
            alt={text}
          />
        ) : (
          // The address is kept, never followed, in the editor.
          <a data-href={href}>{children}</a>
        );
      if (image) {
        if (loads(href))
          return <Picture className="docs-image" src={href} alt={text} />;
        // Never fetched: shown as a link the reader may choose to open.
        const t = linkTarget(href, view.path);
        if (t.kind !== "external") return <span>{text || href}</span>;
        return (
          <a href={t.href} target="_blank" rel="noopener noreferrer nofollow">
            {text || "Image"} <ExternalLink size={13} aria-hidden="true" />
            <span className="sr-only">(external image, opens in new tab)</span>
          </a>
        );
      }
      const t = linkTarget(href, view.path);
      switch (t.kind) {
        case "external":
          return (
            <a
              href={t.href}
              target="_blank"
              rel="noopener noreferrer nofollow"
              className="docs-external"
            >
              {children}
              <ExternalLink size={13} aria-hidden="true" />
              <span className="sr-only">(opens in new tab)</span>
            </a>
          );
        case "heading":
          return (
            <a href={docsHash(view.space, view.path, t.heading)}>{children}</a>
          );
        case "page":
          return (
            <a href={docsHash(view.space, t.path, t.heading)}>{children}</a>
          );
        case "app":
          return <a href={t.hash}>{children}</a>;
        case "file":
          return (
            <a href={t.href} download className="docs-file-link">
              <Paperclip size={13} aria-hidden="true" />
              {children}
              <span className="sr-only">(file download)</span>
            </a>
          );
        default:
          return <span className="docs-blocked-link">{children}</span>;
      }
    },
  };
}

const callouts = {
  NOTE: { label: "Note", Icon: Info },
  TIP: { label: "Tip", Icon: Lightbulb },
  IMPORTANT: { label: "Important", Icon: ShieldAlert },
  WARNING: { label: "Warning", Icon: AlertTriangle },
  CAUTION: { label: "Caution", Icon: OctagonAlert },
} as const;

type CalloutKind = keyof typeof callouts;

/** calloutOf reads a GitHub alert: a quote whose first line is [!NOTE]. */
export function calloutOf(
  b: Block,
): { kind: CalloutKind; blocks: Block[] } | null {
  if (b.t !== "quote" || b.blocks[0]?.t !== "para") return null;
  const first = b.blocks[0];
  const m = first.text.match(/^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*/i);
  if (!m) return null;
  const rest = first.text.slice(m[0].length);
  return {
    kind: m[1].toUpperCase() as CalloutKind,
    blocks: rest.trim()
      ? [{ t: "para", text: rest }, ...b.blocks.slice(1)]
      : b.blocks.slice(1),
  };
}

function Code({ code, lang }: { code: string; lang: string }) {
  if (lang.toLowerCase() === "mermaid") return <Mermaid source={code} />;
  // Only a block liveBlocksOf finds on the page is live; any other is code.
  const ref = liveBlockOf(lang, code);
  if (ref)
    return (
      <LiveBlock
        liveRef={ref}
        fallback={<CodeFigure code={code} lang={lang} />}
      />
    );
  return <CodeFigure code={code} lang={lang} />;
}

function CodeFigure({ code, lang }: { code: string; lang: string }) {
  return (
    <figure className="wiki-code docs-code">
      <figcaption>
        <span>{lang || "Code"}</span>
      </figcaption>
      <pre tabIndex={0}>
        <code>{highlight(code, lang)}</code>
      </pre>
    </figure>
  );
}

// Mermaid source to a picture. The library is loaded only when a page has
// a diagram; it runs with its strict security level (no HTML labels, no
// click handlers), and its SVG is shown as an image, which cannot run
// script or load anything.
export function Mermaid({ source }: { source: string }) {
  const [state, setState] = useState<
    { kind: "loading" } | { kind: "ok"; src: string } | { kind: "bad" }
  >({ kind: "loading" });
  const theme = useTheme();
  useEffect(() => {
    let live = true;
    setState({ kind: "loading" });
    import("./mermaid")
      .then((m) => m.renderMermaid(source))
      .then((src) => live && setState({ kind: "ok", src }))
      .catch(() => live && setState({ kind: "bad" }));
    return () => {
      live = false;
    };
  }, [source, theme]);
  if (state.kind === "ok")
    return (
      <figure className="docs-diagram">
        <Diagram src={state.src} alt="Diagram" />
        <details>
          <summary>Diagram Source</summary>
          <pre tabIndex={0}>
            <code>{source}</code>
          </pre>
        </details>
      </figure>
    );
  return (
    <figure className="docs-diagram">
      <figcaption className="help-text">
        {state.kind === "loading"
          ? "Drawing the diagram…"
          : "This diagram could not be drawn. Its source is shown instead."}
      </figcaption>
      <pre tabIndex={0}>
        <code>{source}</code>
      </pre>
    </figure>
  );
}

function render(
  b: Block,
  ctx: Ctx,
  view: View,
  key: string,
  tight: boolean,
): ReactNode {
  const kids = (bs: Block[], k: string, t = false) =>
    bs.map((c, n) => render(c, ctx, view, k + n, t));
  switch (b.t) {
    case "heading": {
      const H = `h${Math.min(6, b.level + 1)}` as "h2";
      return (
        <H key={key} id={"docs-h-" + b.id} className="docs-heading">
          {inline(b.text, ctx, key)}
          {!view.visual && (
            <a
              className="wiki-anchor"
              href={docsHash(view.space, view.path, b.id)}
              aria-label="Link to this heading"
            >
              <Link2 size={15} aria-hidden="true" />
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
      return view.visual ? (
        <pre
          key={key}
          className="docs-visual-code"
          contentEditable={false}
          data-lang={b.lang}
          data-code={b.code}
          aria-label={b.lang ? `${b.lang} code block` : "Code block"}
        >
          <code>{b.code}</code>
        </pre>
      ) : (
        <Code key={key} code={b.code} lang={b.lang} />
      );
    case "hr":
      return <hr key={key} />;
    case "quote": {
      const c = calloutOf(b);
      if (c) {
        const { label, Icon } = callouts[c.kind];
        return (
          <aside
            key={key}
            className={"docs-callout " + c.kind.toLowerCase()}
            aria-label={label}
            data-callout={c.kind}
          >
            <p className="docs-callout-title">
              <Icon size={16} aria-hidden="true" />
              {label}
            </p>
            {kids(c.blocks, key + "c")}
          </aside>
        );
      }
      return <blockquote key={key}>{kids(b.blocks, key + "q")}</blockquote>;
    }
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
            const content: Block[] =
              task && first?.t === "para"
                ? [
                    { t: "para", text: first.text.slice(task[0].length) },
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
                {kids(content, key + "l" + n + "-", !b.loose)}
              </li>
            );
          })}
        </L>
      );
    }
  }
}

/** DocsMarkdown shows a page's Markdown. */
export function DocsMarkdown({ source, view }: { source: string; view: View }) {
  const blocks = parse(source, slugger());
  const ctx = docsCtx(view);
  const inTenant = useContext(InTenant);
  return (
    <LiveProvider refs={inTenant ? [] : liveRefsOf(source)} page={view.page}>
      <div
        className="wiki-prose docs-prose"
        onClick={(e) => {
          // Page links stay in the app without a full reload.
          const a = (e.target as HTMLElement).closest("a");
          const href = a?.getAttribute("href");
          if (!href?.startsWith("#docs/") || !view.onNavigate) return;
          if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
          e.preventDefault();
          view.onNavigate(href);
        }}
      >
        {blocks.map((b, n) => render(b, ctx, view, "b" + n, false))}
      </div>
    </LiveProvider>
  );
}

/** DocsBlocks draws a source's blocks without the prose wrapper, for the
 * Visual editor, which wraps each top-level block on its own. */
export function DocsBlocks({ source, view }: { source: string; view: View }) {
  const ctx = docsCtx(view);
  return (
    <>
      {parse(source, slugger()).map((b, n) =>
        render(b, ctx, view, "b" + n, false),
      )}
    </>
  );
}

/** visualMarkup is one block of the Visual editor as HTML, built by the
 * safe renderer (React escapes every text). */
export function visualMarkup(source: string, view: View) {
  return renderToStaticMarkup(
    <DocsBlocks source={source} view={{ ...view, visual: true }} />,
  );
}

/** headingsOf lists a page's headings for its outline. */
export function headingsOf(source: string) {
  const out: { level: number; text: string; id: string }[] = [];
  for (const b of parse(source, slugger()))
    if (b.t === "heading" && b.level <= 3)
      out.push({
        level: b.level,
        text: b.text.replace(/[*_`[\]]/g, ""),
        id: b.id,
      });
  return out;
}
