// DW2 panels of a Docs page: its properties (owner, review-by date, tags),
// aliases, the pages that link to it, its files, and a space's broken-link
// check. Every list comes from the server already cut to what the reader
// may see.
import { useEffect, useState } from "react";
import {
  CalendarClock,
  Download,
  FileText,
  ImageIcon,
  Link2,
  Tag,
  UserRound,
} from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  cleanTag,
  docsHash,
  fileSize,
  tagSearchLink,
  type Alias,
  type Attachment,
  type BrokenLink,
  type LinkedPage,
  type Page,
  type Principals,
  type Space,
} from "./model";
import { canEdit } from "./ui";
import { PageComments } from "./Comments";

/** reviewState says whether a page's review-by date has passed, in words
 * (never colour alone). */
export function reviewState(reviewBy: string | undefined, today = new Date()) {
  if (!reviewBy) return "";
  const day = today.toISOString().slice(0, 10);
  if (reviewBy < day) return "overdue";
  return "due";
}

/** PageFacts shows a page's owner, review-by date and tags under its title;
 * each tag opens Docs Search for the pages of the space carrying it. */
export function PageFacts({ page }: { page: Page }) {
  const tags = page.tags ?? [];
  const state = reviewState(page.reviewBy);
  if (!page.ownerName && !page.reviewBy && !tags.length) return null;
  return (
    <div className="docs-facts">
      {page.ownerName && (
        <span className="docs-fact">
          <UserRound size={14} aria-hidden="true" /> Owner: {page.ownerName}
        </span>
      )}
      {page.reviewBy && (
        <span className={"docs-fact docs-review " + state}>
          <CalendarClock size={14} aria-hidden="true" />
          {state === "overdue" ? "Review Overdue: " : "Review By: "}
          {page.reviewBy}
        </span>
      )}
      {tags.length > 0 && (
        <ul className="docs-tags" aria-label="Tags">
          {tags.map((t) => (
            <li key={t}>
              <a
                className="docs-tag docs-tag-link"
                href={tagSearchLink(t, page.spaceId)}
                aria-label={`Find pages tagged ${t}`}
              >
                <Tag size={12} aria-hidden="true" />
                {t}
              </a>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** PageExtras lists the pages that link to a page and its files. */
export function PageExtras({ page }: { page: Page }) {
  const editable = canEdit(page.access);
  const [back, setBack] = useState<LinkedPage[] | null>(null);
  const [files, setFiles] = useState<Attachment[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    Promise.all([
      api<LinkedPage[]>(`/docs/pages/${page.id}/backlinks`),
      api<Attachment[]>(`/docs/pages/${page.id}/attachments`),
    ])
      .then(([b, f]) => {
        if (!live) return;
        setBack(b);
        setFiles(f);
      })
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [page.id, page.revision]);
  if (error) return <ErrorBox error={error} />;
  if (!back || !files) return null;
  return (
    <div className="docs-extras">
      <section aria-labelledby={`docs-linked-${page.id}`}>
        <h2 id={`docs-linked-${page.id}`}>Linked From</h2>
        {back.length === 0 ? (
          <p className="docs-muted">No pages you can read link here.</p>
        ) : (
          <ul className="docs-linked">
            {back.map((b) => (
              <li key={b.pageId}>
                <a href={docsHash(b.spaceKey, b.path)}>
                  <Link2 size={14} aria-hidden="true" />
                  {b.title}
                </a>
                {b.spaceKey !== page.spaceKey && (
                  <span className="docs-muted"> in {b.spaceName}</span>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>
      {files.length > 0 && (
        <section aria-labelledby={`docs-files-${page.id}`}>
          <h2 id={`docs-files-${page.id}`}>Attachments</h2>
          <ul className="docs-files">
            {files.map((f) => (
              <li key={f.id}>
                {f.downloadable ? (
                  <a href={f.url} download={f.kind === "file" ? "" : undefined}>
                    {f.kind === "image" ? (
                      <ImageIcon size={14} aria-hidden="true" />
                    ) : (
                      <FileText size={14} aria-hidden="true" />
                    )}
                    {f.name}
                  </a>
                ) : (
                  <span>
                    <FileText size={14} aria-hidden="true" /> {f.name}
                  </span>
                )}
                <span className="docs-muted">
                  {" "}
                  {fileSize(f.size)}
                  {f.width ? ` · ${f.width}×${f.height}` : ""}
                  {f.scan === "unscanned"
                    ? f.downloadable
                      ? " · Not scanned"
                      : " · Not scanned, so only its uploader and the page's administrators may download it"
                    : ""}
                  {f.scan === "found"
                    ? " · The malware scanner found something; not available"
                    : ""}
                  {f.scan === "clean" ? " · Scanned" : ""}
                </span>
                {f.optimised && f.downloadable && editable && (
                  <a
                    className="docs-original"
                    href={f.url + "?original=1"}
                    download
                    aria-label={`Download the original of ${f.name}`}
                    title="The original may hold where and when a photo was taken."
                  >
                    <Download size={14} aria-hidden="true" /> Original
                  </a>
                )}
              </li>
            ))}
          </ul>
          {editable && files.some((f) => f.optimised) && (
            <p className="help-text">
              Pages show images without their metadata. An original may still
              hold where and when a photo was taken; only people who may edit
              this page can download it.
            </p>
          )}
        </section>
      )}
      <PageComments page={page} />
    </div>
  );
}

/** PropertiesDialog changes a page's owner, review-by date and tags. */
export function PropertiesDialog({
  page,
  user,
  onClose,
  onSaved,
}: {
  page: Page;
  user: User;
  onClose: () => void;
  onSaved: (p: Page) => void;
}) {
  const [owner, setOwner] = useState(page.ownerId ?? "");
  const [reviewBy, setReviewBy] = useState(page.reviewBy ?? "");
  const [tags, setTags] = useState<string[]>(page.tags ?? []);
  const [typed, setTyped] = useState("");
  const [people, setPeople] = useState<{ id: string; name: string }[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    // Administrators may pick anyone; others pick themselves or no one.
    api<Principals>("/docs/principals")
      .then((p) => setPeople(p.people))
      .catch(() => setPeople([]));
  }, [page.id]);
  const choices = new Map<string, string>();
  choices.set(user.id, (user.displayName || user.username) + " (You)");
  if (page.ownerId && !choices.has(page.ownerId))
    choices.set(page.ownerId, page.ownerName || "Current Owner");
  for (const p of people) if (!choices.has(p.id)) choices.set(p.id, p.name);
  function addTag() {
    const t = cleanTag(typed);
    if (!t) return;
    if (tags.length >= 20) return setError("A page holds up to 20 tags.");
    if (!tags.includes(t)) setTags([...tags, t].sort());
    setTyped("");
  }
  async function save() {
    setBusy(true);
    setError("");
    try {
      onSaved(
        await api<Page>(`/docs/pages/${page.id}/properties`, "PUT", {
          tags,
          ownerId: owner,
          reviewBy,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Page Properties" onClose={onClose}>
      <ErrorBox error={error} />
      <Field label="Owner" hint="Who keeps this page up to date.">
        <select value={owner} onChange={(e) => setOwner(e.target.value)}>
          <option value="">No Owner</option>
          {[...choices].map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Review By" hint="The date someone should check the page.">
        <input
          type="date"
          value={reviewBy}
          min="2000-01-01"
          max="2100-12-31"
          onChange={(e) => setReviewBy(e.target.value)}
        />
      </Field>
      <Field
        label="Tags"
        hint="Lowercase words with hyphens, up to 20. Press Enter to add."
      >
        <div className="docs-tag-input">
          <input
            value={typed}
            maxLength={40}
            onChange={(e) => setTyped(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" || e.key === ",") {
                e.preventDefault();
                addTag();
              }
            }}
          />
          <button type="button" onClick={addTag}>
            Add Tag
          </button>
        </div>
      </Field>
      {tags.length > 0 && (
        <ul className="docs-tags" aria-label="Tags on this page">
          {tags.map((t) => (
            <li key={t}>
              <span className="docs-tag">
                {t}
                <button
                  type="button"
                  className="docs-tag-remove"
                  aria-label={`Remove tag ${t}`}
                  onClick={() => setTags(tags.filter((x) => x !== t))}
                >
                  ×
                </button>
              </span>
            </li>
          ))}
        </ul>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" busy={busy} onClick={() => void save()}>
          Save Properties
        </Button>
      </div>
    </Modal>
  );
}

/** AliasesDialog lists and changes the other addresses of a page. */
export function AliasesDialog({
  page,
  onClose,
}: {
  page: Page;
  onClose: () => void;
}) {
  const [aliases, setAliases] = useState<Alias[] | null>(null);
  const [path, setPath] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const editable = canEdit(page.access);
  async function load() {
    try {
      setAliases(await api<Alias[]>(`/docs/pages/${page.id}/aliases`));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [page.id]);
  async function add() {
    const p = path
      .trim()
      .toLowerCase()
      .replace(/^\/+|\/+$/g, "");
    if (!p) return setError("Type the address to add.");
    setBusy(true);
    setError("");
    try {
      await api(`/docs/pages/${page.id}/aliases`, "POST", { path: p });
      setPath("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove(p: string) {
    setError("");
    try {
      await api(
        `/docs/pages/${page.id}/aliases?path=${encodeURIComponent(p)}`,
        "DELETE",
      );
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={`Aliases of “${page.title}”`} onClose={onClose}>
      <p className="help-text">
        An alias is another address in this space that opens this page, for
        example a short name to share. Old addresses kept after a rename work
        the same way.
      </p>
      <ErrorBox error={error} />
      {aliases === null ? null : aliases.length === 0 ? (
        <p className="docs-muted">This page has no aliases.</p>
      ) : (
        <ul className="docs-aliases">
          {aliases.map((a) => (
            <li key={a.path + (a.of?.pageId ?? "")}>
              {a.of ? (
                <span>
                  <a href={docsHash(a.of.spaceKey, a.of.path)}>{a.of.title}</a>{" "}
                  holds an alias at this page's address, <code>{a.path}</code>.
                  People who cannot read this page reach {a.of.title} there.
                </span>
              ) : (
                <a href={docsHash(page.spaceKey, a.path)}>
                  <code>{a.path}</code>
                </a>
              )}
              {a.clash && (
                <span className="docs-muted">
                  {" "}
                  Also the address of{" "}
                  <a href={docsHash(a.clash.spaceKey, a.clash.path)}>
                    {a.clash.title}
                  </a>
                  ; people who may read that page reach it instead.
                </span>
              )}
              {editable && !a.of && (
                <button
                  type="button"
                  onClick={() => void remove(a.path)}
                  aria-label={`Remove alias ${a.path}`}
                >
                  Remove
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {editable && (
        <Field
          label="New Alias"
          hint="Lowercase words with hyphens, parts joined by /."
        >
          <div className="docs-tag-input">
            <input
              value={path}
              maxLength={300}
              onChange={(e) => setPath(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && void add()}
            />
            <Button busy={busy} onClick={() => void add()}>
              Add Alias
            </Button>
          </div>
        </Field>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}

/** BrokenLinksDialog lists the links of a space that lead nowhere. */
export function BrokenLinksDialog({
  space,
  onClose,
}: {
  space: Space;
  onClose: () => void;
}) {
  const [links, setLinks] = useState<BrokenLink[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api<BrokenLink[]>(`/docs/spaces/${encodeURIComponent(space.key)}/links`)
      .then(setLinks)
      .catch((e) => setError(message(e)));
  }, [space.key]);
  return (
    <Modal title={`Check Links in ${space.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {links === null ? (
        !error && <p className="docs-muted">Checking links…</p>
      ) : links.length === 0 ? (
        <p className="docs-muted">
          Every link between pages you can read leads to a page.
        </p>
      ) : (
        <>
          <p className="help-text">
            {links.length === 1 ? "1 link leads" : `${links.length} links lead`}{" "}
            to no page you can open. A page moved to the trash or hidden from
            you counts as missing.
          </p>
          <ul className="docs-broken">
            {links.map((l, i) => (
              <li key={l.pageId + i}>
                <a href={docsHash(l.spaceKey, l.path)} onClick={onClose}>
                  {l.title}
                </a>
                <span className="docs-muted"> links to </span>
                <code>{l.href}</code>
              </li>
            ))}
          </ul>
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
