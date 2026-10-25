import { useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowLeft,
  ArrowRight,
  BookOpen,
  ChevronDown,
  FileText,
  ListTree,
  Search,
  X,
} from "lucide-react";
import { pageTitle, type Page } from "../../lib/workspaces";
import { wikiHash, type WikiRoute } from "../../lib/wiki";
import {
  docBySlug,
  docForPage,
  docs,
  plain,
  sections,
  type Doc,
} from "./catalog";
import {
  Markdown,
  outline,
  parse,
  slugger,
  textOf,
  type Block,
} from "./markdown";
import "./wiki.css";

const parsed = new Map<string, Block[]>();
function blocksOf(doc: Doc) {
  let b = parsed.get(doc.slug);
  if (!b) {
    b = parse(doc.markdown, slugger());
    // The page header shows the title; the body starts after it.
    const h1 = b.findIndex((x) => x.t === "heading" && x.level === 1);
    if (h1 >= 0) b = [...b.slice(0, h1), ...b.slice(h1 + 1)];
    parsed.set(doc.slug, b);
  }
  return b;
}

type Hit = {
  doc: Doc;
  heading: string;
  anchor: string;
  text: string;
  score: number;
};
type Part = { doc: Doc; heading: string; anchor: string; text: string };

let searchIndex: Part[] | null = null;
// index splits every page at its headings, so a result leads to the
// section that matched.
function index() {
  if (searchIndex) return searchIndex;
  searchIndex = [];
  for (const doc of docs) {
    let part: Part = { doc, heading: "", anchor: "", text: "" };
    for (const b of blocksOf(doc)) {
      if (b.t === "heading") {
        searchIndex.push(part);
        part = { doc, heading: plain(b.text), anchor: b.id, text: "" };
      } else part.text += " " + textOf(b);
    }
    searchIndex.push(part);
  }
  searchIndex = searchIndex.filter((p) => p.heading || p.text.trim());
  return searchIndex;
}

const termsOf = (q: string) => [
  ...new Set(
    q
      .toLowerCase()
      .split(/\s+/)
      .filter((t) => t.length > 1 || /\d/.test(t)),
  ),
];

function search(q: string): Hit[] {
  const terms = termsOf(q);
  if (!terms.length) return [];
  const hits: Hit[] = [];
  for (const p of index()) {
    const title = (p.doc.title + " " + p.doc.label).toLowerCase();
    const heading = p.heading.toLowerCase();
    const body = p.text.toLowerCase();
    let score = 0;
    for (const t of terms) {
      const inTitle = title.includes(t),
        inHeading = heading.includes(t);
      const count = body.split(t).length - 1;
      if (!inTitle && !inHeading && !count) {
        score = 0;
        break;
      }
      score += (inTitle ? 6 : 0) + (inHeading ? 4 : 0) + Math.min(count, 4);
    }
    if (score) hits.push({ ...p, score: score + (p.anchor ? 0 : 1) });
  }
  return hits.sort((a, b) => b.score - a.score).slice(0, 40);
}

function snippet(text: string, terms: string[]) {
  const t = text.replace(/\s+/g, " ").trim();
  const lower = t.toLowerCase();
  const at = Math.min(
    ...terms.map((x) => lower.indexOf(x)).filter((x) => x >= 0),
    Infinity,
  );
  if (!Number.isFinite(at))
    return t.slice(0, 180) + (t.length > 180 ? "…" : "");
  const start = Math.max(0, t.lastIndexOf(" ", Math.max(0, at - 70)));
  const s = t.slice(start, start + 200).trim();
  return (start > 0 ? "…" : "") + s + (start + 200 < t.length ? "…" : "");
}

function Marked({ text, terms }: { text: string; terms: string[] }) {
  if (!terms.length) return <>{text}</>;
  const re = new RegExp(
    `(${terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})`,
    "gi",
  );
  return (
    <>{text.split(re).map((p, n) => (n % 2 ? <mark key={n}>{p}</mark> : p))}</>
  );
}

const minutes = (md: string) =>
  Math.max(1, Math.round(md.split(/\s+/).length / 220));

// Wiki is the built-in documentation: an index of every page by workspace
// area, full-text search, and each page read with its outline beside it.
export default function Wiki({
  route,
  context,
  onClose,
}: {
  route: WikiRoute;
  // The application page the Wiki was opened from.
  context?: Page;
  onClose: () => void;
}) {
  const doc = route.slug ? docBySlug.get(route.slug) : undefined;
  const missing = !!route.slug && !doc;
  const [query, setQuery] = useState(""),
    [highlight, setHighlight] = useState<string[]>([]),
    [contents, setContents] = useState(false);
  const searchBox = useRef<HTMLInputElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const fromResult = useRef(false);
  const results = useMemo(() => search(query), [query]);
  const terms = useMemo(() => termsOf(query), [query]);
  const related = context ? docForPage(context) : undefined;

  // A new page starts at its top, or at the heading its link names.
  useEffect(() => {
    if (!fromResult.current) setHighlight([]);
    fromResult.current = false;
    setContents(false);
    const target =
      route.anchor && document.getElementById("wiki-" + route.anchor);
    if (target) target.scrollIntoView({ block: "start" });
    else {
      window.scrollTo(0, 0);
      title.current?.focus({ preventScroll: true });
    }
  }, [route.slug, route.anchor]);

  // Results start at the top of the page.
  const searching = !!query;
  useEffect(() => {
    if (searching) window.scrollTo(0, 0);
  }, [searching]);

  // "/" searches the Wiki from anywhere on it.
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement;
      if (
        e.key === "/" &&
        !e.ctrlKey &&
        !e.metaKey &&
        !t.closest("input, textarea, select, [contenteditable]")
      ) {
        e.preventDefault();
        searchBox.current?.focus();
      }
    };
    document.addEventListener("keydown", key);
    return () => document.removeEventListener("keydown", key);
  }, []);

  const baseTitle = useRef(document.title);
  useEffect(() => {
    document.title =
      (doc ? doc.label + " · " : "") + "Wiki · " + baseTitle.current;
  }, [doc?.slug]);
  useEffect(() => () => void (document.title = baseTitle.current), []);

  const at = doc ? docs.indexOf(doc) : -1;
  const prev = at > 0 ? docs[at - 1] : undefined,
    next = at >= 0 && at < docs.length - 1 ? docs[at + 1] : undefined;

  return (
    <div className="wiki">
      <aside className="wiki-index" aria-label="Wiki">
        <div className="wiki-index-head">
          <a className="wiki-brand" href={wikiHash()}>
            <BookOpen size={20} aria-hidden="true" />
            Wiki
          </a>
          <button
            type="button"
            className="wiki-contents-toggle"
            aria-expanded={contents}
            aria-controls="wiki-index-nav"
            onClick={() => setContents((o) => !o)}
          >
            <ListTree size={17} aria-hidden="true" />
            Contents
            <ChevronDown size={16} aria-hidden="true" />
          </button>
        </div>
        <div className="wiki-search" role="search">
          <Search size={17} aria-hidden="true" />
          <input
            ref={searchBox}
            type="search"
            value={query}
            placeholder="Search the Wiki"
            aria-label="Search the documentation"
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") setQuery("");
              if (e.key === "Enter" && results[0]) {
                fromResult.current = true;
                setHighlight(terms);
                setQuery("");
                location.hash = wikiHash(
                  results[0].doc.slug,
                  results[0].anchor,
                );
              }
            }}
          />
          {!query && (
            <kbd aria-hidden="true" title="Press / to search">
              /
            </kbd>
          )}
        </div>
        <nav
          id="wiki-index-nav"
          className={"wiki-nav" + (contents ? " open" : "")}
          aria-label="Wiki pages"
        >
          {sections.map((s) => (
            <section key={s.title}>
              <h2>{s.title}</h2>
              <ul>
                {s.docs.map((d) => (
                  <li key={d.slug}>
                    <a
                      href={wikiHash(d.slug)}
                      aria-current={d === doc ? "page" : undefined}
                    >
                      {d.label}
                    </a>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </nav>
      </aside>

      <div className="wiki-main">
        <div className="wiki-bar">
          <nav className="crumbs" aria-label="Breadcrumb">
            <ol>
              <li>
                {doc || query ? (
                  <a href={wikiHash()}>Wiki</a>
                ) : (
                  <span aria-current="page">Wiki</span>
                )}
              </li>
              {doc && !query && (
                <>
                  <li>{doc.section}</li>
                  <li aria-current="page">{doc.label}</li>
                </>
              )}
              {query && <li aria-current="page">Search</li>}
            </ol>
          </nav>
          <button type="button" className="wiki-close" onClick={onClose}>
            <X size={17} aria-hidden="true" />
            Close Wiki
          </button>
        </div>

        {query ? (
          <section
            className="wiki-results"
            aria-labelledby="wiki-results-title"
          >
            <h1 id="wiki-results-title">Results for “{query.trim()}”</h1>
            <p className="wiki-meta" role="status">
              {results.length === 0
                ? "No page mentions every word you typed. Try fewer or different words."
                : results.length === 40
                  ? "The 40 best matches"
                  : `${results.length} ${results.length === 1 ? "match" : "matches"}`}
            </p>
            <ol>
              {results.map((h) => (
                <li key={h.doc.slug + "/" + h.anchor}>
                  <a
                    href={wikiHash(h.doc.slug, h.anchor)}
                    onClick={() => {
                      fromResult.current = true;
                      setHighlight(terms);
                      setQuery("");
                    }}
                  >
                    <span className="wiki-result-where">
                      <strong>
                        <Marked text={h.doc.label} terms={terms} />
                      </strong>
                      {h.heading && (
                        <>
                          <span aria-hidden="true"> › </span>
                          <Marked text={h.heading} terms={terms} />
                        </>
                      )}
                    </span>
                    <span className="wiki-result-text">
                      <Marked text={snippet(h.text, terms)} terms={terms} />
                    </span>
                  </a>
                </li>
              ))}
            </ol>
          </section>
        ) : doc ? (
          <Article
            doc={doc}
            terms={highlight}
            titleRef={title}
            prev={prev}
            next={next}
          />
        ) : (
          <Home
            titleRef={title}
            missing={missing ? route.slug : ""}
            related={related}
            context={context}
          />
        )}
      </div>
    </div>
  );
}

function Home({
  titleRef,
  missing,
  related,
  context,
}: {
  titleRef: React.RefObject<HTMLHeadingElement | null>;
  missing: string;
  related?: Doc;
  context?: Page;
}) {
  return (
    <div className="wiki-home">
      <header className="wiki-home-head">
        <h1 ref={titleRef} tabIndex={-1}>
          Wiki
        </h1>
        <p>
          The documentation for this release of WeManageIt, read from the
          repository it was built from: {docs.length} pages in {sections.length}{" "}
          sections, searchable from the box beside.
        </p>
      </header>
      {missing && (
        <p className="wiki-notice" role="alert">
          There is no page called “{missing}” in this release’s Wiki. It may
          have been renamed; search for it instead.
        </p>
      )}
      {related && (
        <a className="wiki-related" href={wikiHash(related.slug)}>
          <FileText size={20} aria-hidden="true" />
          <span>
            <small>About the {context && pageTitle(context)} page</small>
            <strong>{related.label}</strong>
          </span>
          <ArrowRight size={18} aria-hidden="true" />
        </a>
      )}
      {sections.map((s) => (
        <section
          key={s.title}
          className="wiki-home-section"
          aria-labelledby={"wiki-s-" + s.title}
        >
          <h2 id={"wiki-s-" + s.title}>
            {s.title}
            <span>{s.docs.length}</span>
          </h2>
          <ul>
            {s.docs.map((d) => (
              <li key={d.slug}>
                <a href={wikiHash(d.slug)}>{d.label}</a>
                <p>{d.summary}</p>
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

function Article({
  doc,
  terms,
  titleRef,
  prev,
  next,
}: {
  doc: Doc;
  terms: string[];
  titleRef: React.RefObject<HTMLHeadingElement | null>;
  prev?: Doc;
  next?: Doc;
}) {
  const blocks = blocksOf(doc);
  const toc = useMemo(() => outline(blocks), [blocks]);
  const [current, setCurrent] = useState("");
  const body = useRef<HTMLDivElement>(null);

  // The outline follows the reader: the last heading above the upper third
  // of the window is the current section.
  useEffect(() => {
    setCurrent("");
    const heads = toc
      .map((t) => document.getElementById("wiki-" + t.id))
      .filter((h): h is HTMLElement => !!h);
    if (!heads.length) return;
    let frame = 0;
    const update = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        const line = window.innerHeight * 0.3;
        let id = "";
        for (const h of heads) {
          if (h.getBoundingClientRect().top <= line) id = h.id.slice(5);
          else break;
        }
        setCurrent(id);
      });
    };
    update();
    window.addEventListener("scroll", update, { passive: true });
    window.addEventListener("resize", update);
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("scroll", update);
      window.removeEventListener("resize", update);
    };
  }, [toc]);

  const outlineList = (
    <ol>
      {toc.map((t) => (
        <li key={t.id} className={t.level === 3 ? "sub" : undefined}>
          <a
            href={wikiHash(doc.slug, t.id)}
            aria-current={t.id === current ? "location" : undefined}
          >
            {t.text}
          </a>
        </li>
      ))}
    </ol>
  );

  return (
    <div className="wiki-reader">
      <article className="wiki-article" aria-labelledby="wiki-title">
        <header className="wiki-article-head">
          <h1 id="wiki-title" ref={titleRef} tabIndex={-1}>
            {doc.title}
          </h1>
          <p className="wiki-meta">
            <span>{doc.section}</span>
            <span>{minutes(doc.markdown)} min read</span>
            <span>
              <code>{doc.path}</code>
            </span>
          </p>
          {toc.length > 2 && (
            <details className="wiki-toc-inline">
              <summary>
                <ListTree size={17} aria-hidden="true" />
                On This Page
                <span>{toc.length}</span>
              </summary>
              {outlineList}
            </details>
          )}
        </header>
        <div className="wiki-prose" ref={body}>
          <Markdown blocks={blocks} ctx={{ doc, terms }} />
        </div>
        <footer className="wiki-article-foot">
          <nav aria-label="Previous and next pages">
            {prev ? (
              <a className="prev" href={wikiHash(prev.slug)}>
                <small>
                  <ArrowLeft size={15} aria-hidden="true" /> Previous
                </small>
                <strong>{prev.label}</strong>
              </a>
            ) : (
              <span />
            )}
            {next && (
              <a className="next" href={wikiHash(next.slug)}>
                <small>
                  Next <ArrowRight size={15} aria-hidden="true" />
                </small>
                <strong>{next.label}</strong>
              </a>
            )}
          </nav>
          <p>
            This page is <code>{doc.path}</code> as it was when this release was
            built. Change it there and it changes here.
          </p>
        </footer>
      </article>
      {toc.length > 0 && (
        <aside className="wiki-toc" aria-label="On this page">
          <h2>On This Page</h2>
          {outlineList}
        </aside>
      )}
    </div>
  );
}
