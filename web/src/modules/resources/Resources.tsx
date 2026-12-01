import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  ArrowDown,
  ArrowUp,
  ChevronLeft,
  ChevronRight,
  ExternalLink,
  Pencil,
  Plus,
  Search,
  Trash2,
} from "lucide-react";
import {
  api,
  message,
  type Resource,
  type ResourceDetails,
  type ResourceKind,
  type ResourcePage,
} from "../../lib/api";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";

export const kindLabels: Record<ResourceKind, string> = {
  environment: "Environment",
  stack: "Compose Stack",
  repository: "Git repository",
  checkout: "Checkout",
  build: "Image build",
  builder: "Builder",
  sync: "Resource sync",
  automation: "GitOps automation",
  procedure: "Procedure",
  action: "Action",
  flow: "Flow",
  schedule: "Schedule",
  registry: "Registry",
  webhook: "Git webhook",
};

// Pager moves through server-side pages.
export function Pager({
  offset,
  limit,
  total,
  label,
  onChange,
}: {
  offset: number;
  limit: number;
  total: number;
  label: string;
  onChange: (offset: number) => void;
}) {
  if (total <= limit && offset === 0) return null;
  return (
    <nav className="pager" aria-label={label + " pages"}>
      <span>
        {total === 0 ? 0 : offset + 1}–{Math.min(total, offset + limit)} of{" "}
        {total}
      </span>
      <button
        className="icon-button"
        aria-label="Previous page"
        disabled={offset === 0}
        onClick={() => onChange(Math.max(0, offset - limit))}
      >
        <ChevronLeft size={17} />
      </button>
      <button
        className="icon-button"
        aria-label="Next page"
        disabled={offset + limit >= total}
        onClick={() => onChange(offset + limit)}
      >
        <ChevronRight size={17} />
      </button>
    </nav>
  );
}

// SortHeader is a column header that sorts on the server.
export function SortHeader<T extends string>({
  label,
  field,
  sort,
  onSort,
}: {
  label: string;
  field: T;
  sort: { field: T; desc: boolean };
  onSort: (sort: { field: T; desc: boolean }) => void;
}) {
  const active = sort.field === field;
  return (
    <th aria-sort={active ? (sort.desc ? "descending" : "ascending") : "none"}>
      <button
        className="sort-header"
        onClick={() => onSort({ field, desc: active ? !sort.desc : false })}
      >
        {label}
        {active &&
          (sort.desc ? <ArrowDown size={13} /> : <ArrowUp size={13} />)}
      </button>
    </th>
  );
}

// Details shows a resource's description, tags and quick links. Pages that
// already show the description or tags hide them here.
// actions, when given, share one button row with Add or Edit Details,
// below the description and chips (a Stack's Open … Page).
export function Details({
  resource: full,
  onEdit,
  hide = [],
  actions,
}: {
  resource?: ResourceDetails;
  onEdit?: () => void;
  hide?: ("description" | "tags")[];
  actions?: ReactNode;
}) {
  if (!full && !actions) return null;
  const resource = full && {
    ...full,
    description: hide.includes("description") ? "" : full.description,
    tags: hide.includes("tags") ? [] : full.tags,
  };
  const empty =
    !resource ||
    (!resource.description && !resource.tags.length && !resource.links.length);
  if (empty && !onEdit && !actions) return null;
  const edit = onEdit && resource && (
    <button type="button" onClick={onEdit}>
      <Pencil size={16} aria-hidden="true" />
      {empty ? "Add Details" : "Edit Details"}
    </button>
  );
  const chips =
    resource && (resource.tags.length > 0 || resource.links.length > 0);
  return (
    <div className="resource-details">
      {resource?.description && <p>{resource.description}</p>}
      {(chips || (edit && !actions)) && (
        <div className="resource-chips">
          {resource?.tags.map((t) => (
            <span className="tag" key={t}>
              {t}
            </span>
          ))}
          {resource?.links.map((l) => (
            <a
              key={l.url}
              href={l.url}
              target="_blank"
              rel="noopener noreferrer"
              className="quick-link"
            >
              {l.title}
              <ExternalLink size={12} />
            </a>
          ))}
          {!actions && edit}
        </div>
      )}
      {actions && (
        <div className="button-row">
          {actions}
          {edit}
        </div>
      )}
    </div>
  );
}

// DetailsEditor edits a resource's description, tags and quick links.
export function DetailsEditor({
  resource,
  onClose,
  onSaved,
}: {
  resource: Resource;
  onClose: () => void;
  onSaved: (details: ResourceDetails) => void;
}) {
  // Procedures and Actions keep their own description, edited with them.
  const own = resource.kind === "procedure" || resource.kind === "action";
  const [description, setDescription] = useState(
      own ? "" : resource.description,
    ),
    [tags, setTags] = useState(resource.tags.join(", ")),
    [links, setLinks] = useState(
      resource.links.length ? resource.links : [{ title: "", url: "" }],
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const saved = await api<ResourceDetails>(
        `/resources/${resource.kind}/${resource.id}`,
        "PUT",
        {
          description,
          tags: tags
            .split(",")
            .map((t) => t.trim())
            .filter(Boolean),
          links: links.filter((l) => l.url.trim()),
        },
      );
      onSaved(saved);
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Details · ${resource.name}`} onClose={onClose}>
      <form onSubmit={save} className="details-form">
        <ErrorBox error={error} />
        {own ? (
          <p className="muted small">
            The description is edited with the {kindLabels[resource.kind]}.
          </p>
        ) : (
          <Field label="Description" hint="Up to 500 characters.">
            <textarea
              rows={3}
              maxLength={500}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
        )}
        <Field
          label="Tags"
          hint={
            resource.kind === "environment"
              ? "Comma separated, up to 20. These are the environment's tags, also used by Servers and Procedures."
              : "Comma separated, up to 20."
          }
        >
          <input value={tags} onChange={(e) => setTags(e.target.value)} />
        </Field>
        <fieldset className="link-rows">
          <legend>Quick links</legend>
          {links.map((l, i) => (
            <div className="link-row" key={i}>
              <input
                aria-label={`Link ${i + 1} title`}
                placeholder="Runbook"
                maxLength={60}
                value={l.title}
                onChange={(e) =>
                  setLinks(
                    links.map((x, j) =>
                      j === i ? { ...x, title: e.target.value } : x,
                    ),
                  )
                }
              />
              <input
                aria-label={`Link ${i + 1} address`}
                placeholder="https://"
                type="url"
                value={l.url}
                onChange={(e) =>
                  setLinks(
                    links.map((x, j) =>
                      j === i ? { ...x, url: e.target.value } : x,
                    ),
                  )
                }
              />
              <button
                type="button"
                className="icon-button"
                aria-label={`Remove link ${i + 1}`}
                onClick={() => setLinks(links.filter((_, j) => j !== i))}
              >
                <Trash2 size={16} />
              </button>
            </div>
          ))}
          {links.length < 10 && (
            <button
              type="button"
              onClick={() => setLinks([...links, { title: "", url: "" }])}
            >
              <Plus size={15} />
              Add Link
            </button>
          )}
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Details
          </button>
        </div>
      </form>
    </Modal>
  );
}

// useResourceDetails loads the details of every resource of a kind, keyed by
// ID, for pages that show them beside their own lists. They reload when key
// changes (such as the page's list of IDs) and are skipped while it is empty.
export function useResourceDetails(
  kind: ResourceKind,
  key: string | boolean = true,
) {
  const [details, setDetails] = useState<Record<string, Resource>>({});
  async function reload() {
    try {
      const all: Resource[] = [];
      for (let offset = 0; ; offset += 500) {
        const page = await api<ResourcePage>(
          `/resources?kind=${kind}&limit=500&offset=${offset}`,
        );
        all.push(...page.items);
        if (offset + 500 >= page.total) break;
      }
      setDetails(Object.fromEntries(all.map((r) => [r.id, r])));
    } catch {
      setDetails({});
    }
  }
  useEffect(() => {
    if (key) void reload();
  }, [kind, key]);
  return { details, reload };
}

type Sort = { field: "name" | "kind" | "context"; desc: boolean };
const limit = 25;

// Resources is the workspace catalog: every resource with its details,
// filtered, sorted and paged by the server.
export default function Resources({
  admin,
  onOpen,
}: {
  admin: boolean;
  onOpen: (r: Resource) => void;
}) {
  const [page, setPage] = useState<ResourcePage | null>(null),
    [query, setQuery] = useState(""),
    [kind, setKind] = useState(""),
    [tag, setTag] = useState(""),
    [sort, setSort] = useState<Sort>({ field: "name", desc: false }),
    [offset, setOffset] = useState(0),
    [editing, setEditing] = useState<Resource | null>(null),
    [error, setError] = useState("");
  async function load() {
    const params = new URLSearchParams({
      q: query.trim(),
      kind,
      tag,
      sort: sort.field,
      order: sort.desc ? "desc" : "asc",
      limit: String(limit),
      offset: String(offset),
    });
    try {
      setPage(await api<ResourcePage>("/resources?" + params));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    const timer = setTimeout(load, query ? 250 : 0);
    return () => clearTimeout(timer);
  }, [query, kind, tag, sort, offset]);
  const filter = (f: () => void) => {
    f();
    setOffset(0);
  };
  const kinds = page
    ? (Object.keys(kindLabels) as ResourceKind[]).filter(
        (k) => page.kinds[k] || k === kind,
      )
    : [];
  return (
    <>
      <SectionTitle
        eyebrow="ORGANIZATION"
        title="Resources"
        description="Everything in this workspace, with the tags, descriptions and links your team relies on."
      />
      <div className="toolbar">
        <div className="search">
          <Search size={17} />
          <input
            aria-label="Filter resources"
            placeholder="Name, description, tag or link…"
            value={query}
            onChange={(e) => filter(() => setQuery(e.target.value))}
          />
        </div>
        <select
          aria-label="Resource kind"
          value={kind}
          onChange={(e) => filter(() => setKind(e.target.value))}
        >
          <option value="">All kinds</option>
          {kinds.map((k) => (
            <option key={k} value={k}>
              {kindLabels[k]} ({page?.kinds[k] ?? 0})
            </option>
          ))}
        </select>
        <select
          aria-label="Tag"
          value={tag}
          onChange={(e) => filter(() => setTag(e.target.value))}
        >
          <option value="">All tags</option>
          {page?.tags.map((t) => (
            <option key={t} value={t}>
              {t}
            </option>
          ))}
        </select>
      </div>
      <ErrorBox error={error} />
      {page && page.total === 0 ? (
        <Empty
          title="Nothing Matches"
          action={
            query || kind || tag ? (
              <button
                type="button"
                onClick={() =>
                  filter(() => {
                    setQuery("");
                    setKind("");
                    setTag("");
                  })
                }
              >
                Clear Filters
              </button>
            ) : undefined
          }
        >
          {query || kind || tag
            ? "Try another search, kind or tag."
            : "Resources appear here as you connect environments and add Stacks, repositories, Procedures and more."}
        </Empty>
      ) : (
        <TableWrap>
          <table aria-label="Resources">
            <thead>
              <tr>
                <SortHeader
                  label="NAME"
                  field="name"
                  sort={sort}
                  onSort={(s) => filter(() => setSort(s))}
                />
                <SortHeader
                  label="KIND"
                  field="kind"
                  sort={sort}
                  onSort={(s) => filter(() => setSort(s))}
                />
                <SortHeader
                  label="WHERE"
                  field="context"
                  sort={sort}
                  onSort={(s) => filter(() => setSort(s))}
                />
                <th>DETAILS</th>
              </tr>
            </thead>
            <tbody>
              {page?.items.map((r) => (
                <tr key={r.kind + r.id}>
                  <td>
                    <button className="link-cell" onClick={() => onOpen(r)}>
                      <strong>{r.name || "Untitled"}</strong>
                    </button>
                  </td>
                  <td>{kindLabels[r.kind]}</td>
                  <td className="context-cell">{r.context || "—"}</td>
                  <td>
                    <Details
                      resource={r}
                      onEdit={admin ? () => setEditing(r) : undefined}
                    />
                    {!admin &&
                      !r.description &&
                      !r.tags.length &&
                      !r.links.length &&
                      "—"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {page && (
        <Pager
          offset={offset}
          limit={limit}
          total={page.total}
          label="Resources"
          onChange={setOffset}
        />
      )}
      {editing && (
        <DetailsEditor
          resource={editing}
          onClose={() => setEditing(null)}
          onSaved={() => void load()}
        />
      )}
    </>
  );
}
