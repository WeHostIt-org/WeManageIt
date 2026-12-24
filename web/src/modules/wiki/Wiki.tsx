import {
  useDeferredValue,
  useEffect,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from "react";
import {
  ArrowLeft,
  ArrowRight,
  ChevronRight,
  Clock3,
  FileText,
  ListTree,
  Search,
  X,
} from "lucide-react";
import { type Page } from "../../lib/workspaces";
import {
  lastWikiPage,
  rememberWikiPage,
  wikiHash,
  wikiSection,
  wikiSectionHash,
  type WikiRoute,
} from "../../lib/wiki";
import {
  docBySlug,
  docForPage,
  docs,
  plain,
  readable,
  sectionBySlug,
  sectionOf,
  sections,
  type Doc,
  type Section,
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
    b = parse(readable(doc.markdown), slugger());
    // The page header shows the title; the body starts after it, and after a
    // rule that set it off from a banner (readable).
    const h1 = b.findIndex((x) => x.t === "heading" && x.level === 1);
    if (h1 >= 0) b = [...b.slice(0, h1), ...b.slice(h1 + 1)];
    if (b[0]?.t === "hr") b = b.slice(1);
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
const pages = (n: number) => `${n} ${n === 1 ? "page" : "pages"}`;

// Wiki is the built-in documentation. Its home is a library: search, two
// shortcuts and a card for each section. A section or a page opens in the
// reader: the sections beside it with the open one's pages, and the page
// with its outline.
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
  const inSection = route.slug === wikiSection;
  const doc = inSection ? undefined : docBySlug.get(route.slug);
  const section = inSection
    ? sectionBySlug.get(route.anchor)
    : doc && sectionOf(doc);
  const missing = section ? "" : inSection ? route.anchor : route.slug;
  const here = wikiHash(route.slug, route.anchor);
  const [query, setQuery] = useState(""),
    // The words a chosen result is marked with, on that result's page only.
    [marked, setMarked] = useState({ hash: "", terms: [] as string[] });
  const searchBox = useRef<HTMLInputElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const searching = !!query.trim();

  // A page starts at its top, or at the heading its link names, and so does
  // the page a search is left for. Focus follows, for keyboards and screen
  // readers, unless the search box is being typed in.
  const chosen = useRef(false);
  useEffect(() => {
    if (searching) {
      window.scrollTo(0, 0);
      return;
    }
    const typing =
      !chosen.current && document.activeElement === searchBox.current;
    chosen.current = false;
    const target =
      doc && route.anchor
        ? document.getElementById("wiki-" + route.anchor)
        : null;
    if (target) {
      target.tabIndex = -1;
      target.scrollIntoView({ block: "start" });
    } else window.scrollTo(0, 0);
    if (!typing) (target ?? title.current)?.focus({ preventScroll: true });
  }, [route.slug, route.anchor, searching]);

  // "/" searches the Wiki from anywhere on it.
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement;
      if (
        e.key === "/" &&
        !e.ctrlKey &&
        !e.metaKey &&
        !e.altKey &&
        !t.closest("input, textarea, select, [contenteditable], dialog")
      ) {
        e.preventDefault();
        searchBox.current?.focus();
      }
    };
    document.addEventListener("keydown", key);
    return () => document.removeEventListener("keydown", key);
  }, []);

  const baseTitle = useRef(document.title);
  const name = doc?.label ?? section?.title;
  useEffect(() => {
    document.title = (name ? name + " · " : "") + "Wiki · " + baseTitle.current;
  }, [name]);
  useEffect(() => () => void (document.title = baseTitle.current), []);

  useEffect(() => {
    if (doc) rememberWikiPage(doc.slug);
  }, [doc]);

  const choose = (hash: string, terms: string[]) => {
    chosen.current = true;
    setMarked({ hash, terms });
    setQuery("");
  };
  // Enter opens the best match, the first in the list.
  const openBest = () => {
    const best = search(query)[0];
    if (!best) return;
    const hash = wikiHash(best.doc.slug, best.anchor);
    choose(hash, termsOf(query));
    location.hash = hash;
  };
  const box = (
    <SearchBox
      input={searchBox}
      query={query}
      onQuery={setQuery}
      onEnter={openBest}
    />
  );
  const results = searching && (
    <Results query={query} home={!section} onChoose={choose} />
  );
  const close = (
    <button type="button" className="wiki-close" onClick={onClose}>
      <X size={17} aria-hidden="true" />
      Close Wiki
    </button>
  );

  return (
    <div className="wiki">
      {section ? (
        <div className="wiki-reader">
          <aside className="wiki-side" aria-label="Wiki">
            {box}
            <Contents section={section} doc={doc} here={here} />
            <Tree section={section} doc={doc} />
          </aside>
          <div className="wiki-main">
            <div className="wiki-bar">
              <nav className="crumbs" aria-label="Breadcrumb">
                <ol>
                  <li>
                    <a className="wiki-link" href={wikiHash()}>
                      Wiki
                    </a>
                  </li>
                  <li>
                    {doc ? (
                      <a
                        className="wiki-link"
                        href={wikiSectionHash(section.slug)}
                      >
                        {section.title}
                      </a>
                    ) : (
                      <span aria-current="page">{section.title}</span>
                    )}
                  </li>
                  {doc && (
                    <li>
                      <span aria-current="page">{doc.label}</span>
                    </li>
                  )}
                </ol>
              </nav>
              {close}
            </div>
            {results ||
              (doc ? (
                <Article
                  key={doc.slug}
                  doc={doc}
                  terms={marked.hash === here ? marked.terms : []}
                  titleRef={title}
                />
              ) : (
                <SectionPage section={section} titleRef={title} />
              ))}
          </div>
        </div>
      ) : (
        <div className="wiki-home">
          <div className="wiki-bar">{close}</div>
          <header className="wiki-hero">
            <h1 ref={title} tabIndex={-1}>
              How Can We Help?
            </h1>
            <p>
              {pages(docs.length)} in {sections.length} sections, matching the
              version you run.
            </p>
            {box}
          </header>
          {results || <Library missing={missing} context={context} />}
        </div>
      )}
    </div>
  );
}

function SearchBox({
  input,
  query,
  onQuery,
  onEnter,
}: {
  input: RefObject<HTMLInputElement | null>;
  query: string;
  onQuery: (q: string) => void;
  onEnter: () => void;
}) {
  return (
    <div className="wiki-search" role="search">
      <Search size={18} aria-hidden="true" />
      <input
        ref={input}
        type="search"
        value={query}
        placeholder="Search the Wiki"
        aria-label="Search the Wiki"
        aria-keyshortcuts="/"
        onChange={(e) => onQuery(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") onQuery("");
          if (e.key === "Enter") onEnter();
        }}
      />
      {!query && (
        <kbd aria-hidden="true" title="Press / to search">
          /
        </kbd>
      )}
    </div>
  );
}

function Results({
  query,
  home,
  onChoose,
}: {
  query: string;
  home: boolean;
  onChoose: (hash: string, terms: string[]) => void;
}) {
  // Typing stays quick while the list catches up.
  const q = useDeferredValue(query);
  const terms = useMemo(() => termsOf(q), [q]);
  const results = useMemo(() => search(q), [q]);
  const H = home ? "h2" : "h1";
  return (
    <section className="wiki-results" aria-labelledby="wiki-results-title">
      <H id="wiki-results-title">Results For “{q.trim()}”</H>
      <p className="wiki-meta" role="status">
        {!terms.length
          ? "Type at least two letters."
          : results.length === 0
            ? "No page mentions every word you typed. Try fewer or different words."
            : results.length === 40
              ? "The 40 best matches"
              : `${results.length} ${results.length === 1 ? "match" : "matches"}`}
      </p>
      <ol>
        {results.map((h) => {
          const hash = wikiHash(h.doc.slug, h.anchor);
          return (
            <li key={hash}>
              <a
                className="wiki-link"
                href={hash}
                onClick={() => onChoose(hash, terms)}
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
          );
        })}
      </ol>
    </section>
  );
}

// Tree lists the sections with the open one's pages under it. Choosing
// another section opens it in its place.
function Tree({ section, doc }: { section: Section; doc?: Doc }) {
  const nav = useRef<HTMLElement>(null);
  // The open page is in view in a list longer than the window, without
  // moving the page itself.
  useEffect(() => {
    const list = nav.current;
    const at = list?.querySelector<HTMLElement>("[aria-current]");
    if (!list || !at) return;
    const box = list.getBoundingClientRect(),
      row = at.getBoundingClientRect();
    if (row.top < box.top || row.bottom > box.bottom)
      list.scrollTop += row.top - box.top - box.height / 3;
  }, [section, doc]);
  return (
    <nav className="wiki-tree" aria-label="Wiki sections" ref={nav}>
      <ul>
        {sections.map((s) => {
          const open = s === section;
          return (
            <li key={s.slug}>
              <a
                className="wiki-link wiki-tree-section"
                href={wikiSectionHash(s.slug)}
                aria-expanded={open}
                aria-current={open && !doc ? "page" : undefined}
              >
                <ChevronRight size={15} aria-hidden="true" />
                <span>{s.title}</span>
                <small>
                  {s.docs.length}
                  <span className="sr-only">
                    {s.docs.length === 1 ? " page" : " pages"}
                  </span>
                </small>
              </a>
              {open && (
                <ul>
                  {s.docs.map((d) => (
                    <li key={d.slug}>
                      <a
                        className="wiki-link"
                        href={wikiHash(d.slug)}
                        aria-current={d === doc ? "page" : undefined}
                      >
                        {d.label}
                      </a>
                    </li>
                  ))}
                </ul>
              )}
            </li>
          );
        })}
      </ul>
    </nav>
  );
}

// Contents opens the tree in a drawer where there is no room beside the
// page. The dialog keeps focus inside, closes on Escape and gives focus
// back.
function Contents({
  section,
  doc,
  here,
}: {
  section: Section;
  doc?: Doc;
  here: string;
}) {
  const [open, setOpen] = useState(false);
  const drawer = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    if (open) drawer.current?.showModal();
  }, [open]);
  useEffect(() => setOpen(false), [here]);
  return (
    <>
      <button
        type="button"
        className="wiki-contents"
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(true)}
      >
        <ListTree size={17} aria-hidden="true" />
        Contents
      </button>
      {open && (
        <dialog
          ref={drawer}
          className="wiki-drawer"
          aria-label="Wiki contents"
          onClose={() => setOpen(false)}
          onClick={(e) => {
            // The backdrop, or the page that is already open.
            const t = e.target as HTMLElement;
            if (t === e.currentTarget || t.closest("[aria-current]"))
              drawer.current?.close();
          }}
        >
          <div className="wiki-drawer-body">
            <div className="wiki-drawer-head">
              <h2>Contents</h2>
              <button
                type="button"
                className="icon-button"
                aria-label="Close contents"
                onClick={() => drawer.current?.close()}
              >
                <X size={20} aria-hidden="true" />
              </button>
            </div>
            <Tree section={section} doc={doc} />
          </div>
        </dialog>
      )}
    </>
  );
}

function Shortcut({
  doc,
  label,
  recent,
}: {
  doc: Doc;
  label: string;
  recent?: boolean;
}) {
  const Icon = recent ? Clock3 : FileText;
  return (
    <a
      className={"wiki-link wiki-shortcut" + (recent ? " recent" : "")}
      href={wikiHash(doc.slug)}
    >
      <Icon size={20} aria-hidden="true" />
      <span>
        <small>{label}</small>
        <strong>{doc.label}</strong>
      </span>
      <ArrowRight size={18} aria-hidden="true" />
    </a>
  );
}

// Library is the home below its search: the shortcuts and the sections.
function Library({ missing, context }: { missing: string; context?: Page }) {
  const related = context && docForPage(context);
  const last = docBySlug.get(lastWikiPage());
  const recent = last === related ? undefined : last;
  return (
    <>
      {missing && (
        <p className="wiki-notice" role="alert">
          There is no page called “{missing}” in this release’s Wiki. It may
          have been renamed; search for it instead.
        </p>
      )}
      {(related || recent) && (
        <div className="wiki-shortcuts">
          {related && (
            <Shortcut doc={related} label="Help for the page you came from" />
          )}
          {recent && (
            <Shortcut doc={recent} label="Pick up where you left off" recent />
          )}
        </div>
      )}
      <section aria-labelledby="wiki-browse">
        <h2 id="wiki-browse">Browse By Section</h2>
        <ul className="wiki-cards">
          {sections.map((s) => (
            <li key={s.slug}>
              <a className="wiki-link" href={wikiSectionHash(s.slug)}>
                <span>
                  <strong>{s.title}</strong>
                  <small>{pages(s.docs.length)}</small>
                </span>
                {s.description && <p>{s.description}</p>}
              </a>
            </li>
          ))}
        </ul>
      </section>
    </>
  );
}

function SectionPage({
  section,
  titleRef,
}: {
  section: Section;
  titleRef: RefObject<HTMLHeadingElement | null>;
}) {
  return (
    <div className="wiki-section">
      <h1 ref={titleRef} tabIndex={-1}>
        {section.title}
      </h1>
      <p className="wiki-meta">{pages(section.docs.length)}</p>
      <ul>
        {section.docs.map((d) => (
          <li key={d.slug}>
            <a className="wiki-link" href={wikiHash(d.slug)}>
              <strong>{d.label}</strong>
              <span>{d.summary}</span>
            </a>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Article({
  doc,
  terms,
  titleRef,
}: {
  doc: Doc;
  terms: string[];
  titleRef: RefObject<HTMLHeadingElement | null>;
}) {
  const blocks = blocksOf(doc);
  const toc = useMemo(() => outline(blocks), [blocks]);
  const [current, setCurrent] = useState("");
  const at = docs.indexOf(doc);

  // The outline follows the reader: the last heading above the upper third
  // of the window is the current one.
  useEffect(() => {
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
            className="wiki-link"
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
    <div className="wiki-page">
      <article className="wiki-article" aria-labelledby="wiki-title">
        <header>
          <h1 id="wiki-title" ref={titleRef} tabIndex={-1}>
            {doc.label}
          </h1>
          <p className="wiki-meta">{minutes(doc.markdown)} minute read</p>
          {toc.length > 1 && (
            <details className="wiki-toc-inline">
              <summary>
                <ChevronRight size={16} aria-hidden="true" />
                On This Page
              </summary>
              <nav aria-label="On this page">{outlineList}</nav>
            </details>
          )}
        </header>
        <div className="wiki-prose">
          <Markdown blocks={blocks} ctx={{ doc, terms, diagrams: true }} />
        </div>
        <footer>
          <nav className="wiki-pager" aria-label="Previous and next pages">
            <Step to={docs[at - 1]} from={doc} />
            <Step to={docs[at + 1]} from={doc} next />
          </nav>
          <p>
            From <code>{doc.path}</code> in this release.
          </p>
        </footer>
      </article>
      {toc.length > 1 && (
        <nav className="wiki-toc" aria-label="On this page">
          <h2>On This Page</h2>
          {outlineList}
        </nav>
      )}
    </div>
  );
}

// Step is the page before or after, naming its section when that changes.
function Step({ to, from, next }: { to?: Doc; from: Doc; next?: boolean }) {
  if (!to) return null;
  return (
    <a
      className={"wiki-link " + (next ? "next" : "prev")}
      href={wikiHash(to.slug)}
    >
      <small>
        {!next && <ArrowLeft size={15} aria-hidden="true" />}
        {next ? "Next" : "Previous"}
        {to.section !== from.section && ": " + to.section}
        {next && <ArrowRight size={15} aria-hidden="true" />}
      </small>
      <strong>{to.label}</strong>
    </a>
  );
}
