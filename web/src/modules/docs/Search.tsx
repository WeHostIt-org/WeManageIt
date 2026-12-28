import { useEffect, useId, useState } from "react";
import { Clock, Search as SearchIcon, Tag, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, Field, SectionTitle } from "../../components/ui";
import { Ago } from "../../components/workspace";
import {
  cleanTag,
  docsHash,
  snippetParts,
  type Page,
  type RecentSearch,
  type SearchResult,
  type Space,
  type TagCount,
} from "./model";
import "./docs.css";

/** Snippet draws search text with the matched words marked (bold and
 * underlined by the mark style, so not by colour alone). */
export function Snippet({ text }: { text: string }) {
  return (
    <span className="docs-snippet">
      {snippetParts(text).map((p, i) =>
        p.match ? <mark key={i}>{p.text}</mark> : <span key={i}>{p.text}</span>,
      )}
    </span>
  );
}

export function ResultList({ results }: { results: SearchResult[] }) {
  return (
    <ul className="docs-results">
      {results.map((r) => (
        <li key={r.pageId}>
          <a href={docsHash(r.spaceKey, r.path)}>
            <strong>{r.title}</strong>
            <span className="docs-result-where">
              {r.spaceName} / {r.path}
            </span>
            {r.snippet && <Snippet text={r.snippet} />}
            {(r.tags ?? []).length > 0 && (
              <span className="docs-result-tags">
                <Tag size={12} aria-hidden="true" />
                <span className="sr-only">Tags:</span>{" "}
                {(r.tags ?? []).join(", ")}
              </span>
            )}
          </a>
        </li>
      ))}
    </ul>
  );
}

type KnowledgeHit = {
  source: string;
  ref: string;
  title: string;
  text: string;
};

/** byMeaning finds Docs pages by meaning in the Knowledge store. Each hit
 * was opened again as the person on the server; opening the page here
 * gives its space and path, and a page that cannot be opened is left out. */
async function byMeaning(term: string, space: string): Promise<SearchResult[]> {
  const hits = await api<KnowledgeHit[]>(
    "/ai/knowledge/search?" +
      new URLSearchParams({ q: term, sources: "docs", limit: "20" }),
  );
  const pages = await Promise.all(
    hits.map((h) =>
      api<Page>("/docs/pages/" + encodeURIComponent(h.ref))
        .then((p) => ({ h, p }))
        .catch(() => null),
    ),
  );
  return pages
    .filter((x): x is { h: KnowledgeHit; p: Page } => !!x)
    .filter(({ p }) => !space || p.spaceKey === space)
    .map(({ h, p }) => ({
      pageId: p.id,
      spaceId: p.spaceId,
      spaceKey: p.spaceKey,
      spaceName: p.spaceName,
      title: p.title,
      path: p.path,
      tags: null,
      snippet: h.text,
    }));
}

/** DocsSearchPage searches every space the person may read, by words,
 * space and tags, and keeps their recent searches. */
export default function DocsSearchPage() {
  const wordsId = useId();
  const [q, setQ] = useState("");
  const [space, setSpace] = useState("");
  const [tags, setTags] = useState<string[]>([]);
  const [typedTag, setTypedTag] = useState("");
  const [spaces, setSpaces] = useState<Space[]>([]);
  const [spaceTags, setSpaceTags] = useState<TagCount[]>([]);
  const [recent, setRecent] = useState<RecentSearch[]>([]);
  const [results, setResults] = useState<SearchResult[] | null>(null);
  const [error, setError] = useState("");
  const [searched, setSearched] = useState("");
  // Search by meaning uses the Knowledge store when an administrator has
  // turned it on; it finds pages without their exact words (WMI-1960).
  const [meaning, setMeaning] = useState(false);
  const [meaningOn, setMeaningOn] = useState(false);

  useEffect(() => {
    api<Space[]>("/docs/spaces")
      .then(setSpaces)
      .catch((e) => setError(message(e)));
    void loadRecent();
    api<{ knowledge?: boolean }>("/ai/assistant")
      .then((x) => setMeaningOn(Boolean(x.knowledge)))
      .catch(() => setMeaningOn(false));
  }, []);

  // A tag on a page links here as #Docs%20search?tags=<tag>&space=<id>.
  useEffect(() => {
    function fromHash() {
      const query = location.hash.split("?")[1];
      if (!query) return;
      const p = new URLSearchParams(query);
      const linked = (p.get("tags") ?? "")
        .split(",")
        .map(cleanTag)
        .filter(Boolean)
        .slice(0, 20);
      setQ(p.get("q") ?? "");
      setSpace(p.get("space") ?? "");
      setTags(linked);
    }
    fromHash();
    window.addEventListener("hashchange", fromHash);
    return () => window.removeEventListener("hashchange", fromHash);
  }, []);

  useEffect(() => {
    if (!space) return setSpaceTags([]);
    api<TagCount[]>(`/docs/spaces/${encodeURIComponent(space)}/tags`)
      .then(setSpaceTags)
      .catch(() => setSpaceTags([]));
  }, [space]);

  async function loadRecent() {
    try {
      setRecent(await api<RecentSearch[]>("/docs/recent-searches"));
    } catch {
      setRecent([]);
    }
  }

  async function run(
    query = q,
    inSpace = space,
    withTags = tags,
    record = false,
  ) {
    const term = query.trim();
    if (term.length < 2 && withTags.length === 0) {
      setResults(null);
      setSearched("");
      return;
    }
    const params = new URLSearchParams();
    if (term) params.set("q", term);
    if (inSpace) params.set("space", inSpace);
    if (withTags.length) params.set("tags", withTags.join(","));
    if (record && term) params.set("record", "1");
    try {
      if (meaning && meaningOn && term.length >= 2) {
        setResults(await byMeaning(term, inSpace));
        setSearched(term);
        setError("");
        return;
      }
      setResults(await api<SearchResult[]>("/docs/search?" + params));
      setSearched(term);
      setError("");
      if (record) void loadRecent();
    } catch (e) {
      setError(message(e));
    }
  }

  // Searching as the person types, without keeping each half-typed word.
  // Search by meaning runs only when the person presses Search: each one
  // counts against their hourly limit.
  useEffect(() => {
    if (meaning && meaningOn) return;
    const t = setTimeout(() => void run(), 300);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q, space, tags, meaning]);

  function addTag(raw: string) {
    const t = cleanTag(raw);
    if (t && !tags.includes(t) && tags.length < 20) setTags([...tags, t]);
    setTypedTag("");
  }

  async function clearRecent() {
    try {
      await api("/docs/recent-searches", "DELETE");
      setRecent([]);
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <div className="docs-page docs-search-page">
      <SectionTitle
        helpDoc="docs-workspace"
        eyebrow="DOCS"
        title="Docs Search"
        description="Find pages by their words, tags and space. Only pages you may read are searched."
      />
      <ErrorBox error={error} />
      <form
        className="docs-search-form"
        role="search"
        onSubmit={(e) => {
          e.preventDefault();
          void run(q, space, tags, true);
        }}
      >
        <div className="field">
          <label htmlFor={wordsId}>Search Words</label>
          <div className="docs-search-box">
            <SearchIcon size={16} aria-hidden="true" />
            <input
              id={wordsId}
              type="search"
              value={q}
              maxLength={200}
              placeholder="Words, “a phrase”, or -word to leave out"
              onChange={(e) => setQ(e.target.value)}
            />
          </div>
        </div>
        <Field label="Space">
          <select value={space} onChange={(e) => setSpace(e.target.value)}>
            <option value="">All Spaces</option>
            {spaces.map((s) => (
              <option key={s.id} value={s.key}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Tags">
          <div className="docs-tag-input">
            <input
              value={typedTag}
              maxLength={40}
              list="docs-search-tags"
              placeholder="Pages with every tag added"
              onChange={(e) => setTypedTag(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === ",") {
                  e.preventDefault();
                  addTag(typedTag);
                }
              }}
            />
            <button type="button" onClick={() => addTag(typedTag)}>
              Add Tag
            </button>
            <datalist id="docs-search-tags">
              {spaceTags.map((t) => (
                <option key={t.tag} value={t.tag} />
              ))}
            </datalist>
          </div>
        </Field>
        {meaningOn && (
          <label className="docs-meaning">
            <input
              type="checkbox"
              checked={meaning}
              onChange={(e) => setMeaning(e.target.checked)}
            />
            Search by Meaning
          </label>
        )}
        <button type="submit" className="primary">
          Search
        </button>
      </form>
      {tags.length > 0 && (
        <ul className="docs-tags" aria-label="Tag filters">
          {tags.map((t) => (
            <li key={t}>
              <span className="docs-tag">
                <Tag size={12} aria-hidden="true" />
                {t}
                <button
                  type="button"
                  className="docs-tag-remove"
                  aria-label={`Remove tag filter ${t}`}
                  onClick={() => setTags(tags.filter((x) => x !== t))}
                >
                  <X size={12} aria-hidden="true" />
                </button>
              </span>
            </li>
          ))}
        </ul>
      )}
      <div aria-live="polite">
        {results &&
          (results.length === 0 ? (
            <p className="docs-muted">
              No pages you can read match
              {searched ? ` “${searched}”` : " these tags"}.
            </p>
          ) : (
            <>
              <p className="docs-muted">
                {results.length === 50
                  ? "The 50 best matches"
                  : results.length === 1
                    ? "1 page"
                    : `${results.length} pages`}
              </p>
              <ResultList results={results} />
            </>
          ))}
      </div>
      {!results && (
        <section className="docs-recent" aria-labelledby="docs-recent-title">
          <div className="docs-recent-head">
            <h2 id="docs-recent-title">Recent Searches</h2>
            {recent.length > 0 && (
              <button type="button" onClick={() => void clearRecent()}>
                Clear Recent Searches
              </button>
            )}
          </div>
          {recent.length === 0 ? (
            <Empty title="No Recent Searches">
              Press Enter or choose Search to keep a search here. Only you see
              your recent searches.
            </Empty>
          ) : (
            <ul className="docs-recent-list">
              {recent.map((r) => (
                <li key={r.query + r.space + (r.tags ?? []).join()}>
                  <button
                    type="button"
                    onClick={() => {
                      setQ(r.query);
                      setSpace(r.space);
                      setTags(r.tags ?? []);
                    }}
                  >
                    <Clock size={14} aria-hidden="true" />
                    {r.query}
                    {r.space && (
                      <span className="docs-muted"> in {r.space}</span>
                    )}
                    {(r.tags ?? []).length > 0 && (
                      <span className="docs-muted">
                        {" "}
                        tagged {(r.tags ?? []).join(", ")}
                      </span>
                    )}
                  </button>
                  <span className="docs-muted">
                    <Ago at={r.searchedAt} />
                  </span>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}
    </div>
  );
}
