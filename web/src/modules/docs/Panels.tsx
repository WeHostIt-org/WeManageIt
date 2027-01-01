import { useEffect, useMemo, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { confirmAction } from "../../components/ConfirmDialog";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago } from "../../components/workspace";
import { WorkspacesField } from "../../components/WorkspaceScope";
import {
  accessLabels,
  childrenOf,
  slugify,
  spaceIcons,
  visibilityHints,
  visibilityLabels,
  type DocsSettings,
  type Page,
  type Principals,
  type Rule,
  type Rules,
  type Space,
  type Template,
  type TreeNode,
  type Version,
  type Visibility,
} from "./model";
import { diffLines, diffStats, hunks } from "./diff";
import { canEdit, SpaceIcon } from "./ui";

// --- History ----------------------------------------------------------------

const kindWords: Record<string, string> = {
  create: "Created",
  edit: "Edited",
  restore: "Restored",
  move: "Moved",
};

/** History lists a page's versions, compares one with the page or the
 * version before it, and restores it as a new version. */
export function History({
  page,
  onRestored,
  onClose,
}: {
  page: Page;
  onRestored: (p: Page) => void;
  onClose: () => void;
}) {
  const [versions, setVersions] = useState<Version[] | null>(null);
  const [chosen, setChosen] = useState<number>(0);
  const [against, setAgainst] = useState<"current" | "previous">("previous");
  const [texts, setTexts] = useState<Record<number, string>>({});
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Version[]>(`/docs/pages/${page.id}/versions`)
      .then((v) => {
        setVersions(v);
        setChosen(v[0]?.revision ?? 0);
      })
      .catch((e) => setError(message(e)));
  }, [page.id, page.revision]);
  const previous = useMemo(() => {
    const i = versions?.findIndex((v) => v.revision === chosen) ?? -1;
    return i >= 0 ? versions?.[i + 1]?.revision : undefined;
  }, [versions, chosen]);
  const other = against === "current" ? page.revision : previous;
  useEffect(() => {
    for (const r of [chosen, other])
      if (r && texts[r] === undefined)
        api<Version>(`/docs/pages/${page.id}/versions/${r}`)
          .then((v) => setTexts((t) => ({ ...t, [r]: v.body ?? "" })))
          .catch((e) => setError(message(e)));
  }, [chosen, other, page.id, texts]);
  const oldText = other === undefined ? "" : texts[other];
  const newText = texts[chosen];
  const lines = useMemo(() => {
    if (newText === undefined || oldText === undefined) return null;
    // Older first: what changed from the other version to the chosen one,
    // or from the chosen one to the current page.
    return against === "current"
      ? diffLines(newText, oldText)
      : diffLines(oldText, newText);
  }, [oldText, newText, against]);
  async function restore(v: Version) {
    const ok = await confirmAction({
      title: `Restore Version ${v.revision}?`,
      body: "Its title and text become a new version of the page. Every version in between is kept.",
      confirmLabel: "Restore Version",
    });
    if (!ok) return;
    setBusy(true);
    try {
      onRestored(
        await api<Page>(
          `/docs/pages/${page.id}/versions/${v.revision}/restore`,
          "POST",
          { baseRevision: page.revision },
        ),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const v = versions?.find((x) => x.revision === chosen);
  const stats = lines ? diffStats(lines) : null;
  return (
    <Modal title={`History of “${page.title}”`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {!versions ? (
        <LoadingPlaceholder label="Loading versions" />
      ) : (
        <div className="docs-history">
          <ol className="docs-versions" aria-label="Versions">
            {versions.map((x) => (
              <li key={x.revision}>
                <button
                  type="button"
                  aria-pressed={x.revision === chosen}
                  className={x.revision === chosen ? "selected" : undefined}
                  onClick={() => setChosen(x.revision)}
                >
                  <strong>
                    Version {x.revision}
                    {x.revision === page.revision ? " (Current)" : ""}
                  </strong>
                  <span>
                    {kindWords[x.kind] ?? x.kind} by {x.authorName || "Unknown"}
                  </span>
                  <span>
                    <Ago at={x.createdAt} />
                  </span>
                  {x.note && <span className="docs-note">{x.note}</span>}
                </button>
              </li>
            ))}
          </ol>
          <div className="docs-compare">
            <div className="docs-compare-head">
              <Field label="Compare With">
                <select
                  value={against}
                  onChange={(e) =>
                    setAgainst(e.target.value as "current" | "previous")
                  }
                >
                  <option value="previous">The Version Before</option>
                  <option value="current">The Current Page</option>
                </select>
              </Field>
              {v && v.revision !== page.revision && canEdit(page.access) && (
                <Button busy={busy} onClick={() => void restore(v)}>
                  Restore This Version
                </Button>
              )}
            </div>
            {stats && (
              <p className="docs-muted">
                {stats.added} {stats.added === 1 ? "line" : "lines"} added,{" "}
                {stats.removed} removed
                {v && v.title !== page.title && against === "current"
                  ? `. Title then: “${v.title}”`
                  : ""}
              </p>
            )}
            {!lines ? (
              <LoadingPlaceholder label="Loading the comparison" />
            ) : (
              <DiffView lines={lines} />
            )}
          </div>
        </div>
      )}
    </Modal>
  );
}

/** DiffView shows changed lines with a few lines around them; added and
 * removed lines carry a + or − sign and words for screen readers, so the
 * colour is never the only cue. */
export function DiffView({ lines }: { lines: ReturnType<typeof diffLines> }) {
  const parts = hunks(lines);
  if (!parts.length) return <p className="docs-muted">No differences.</p>;
  return (
    <div className="docs-diff" tabIndex={0} role="region" aria-label="Changes">
      {parts.map((h, i) => (
        <div key={i}>
          {h.skipped > 0 && (
            <p className="docs-diff-skip">
              {h.skipped} unchanged {h.skipped === 1 ? "line" : "lines"}
            </p>
          )}
          <pre>
            {h.lines.map((l, j) => (
              <span key={j} className={"docs-diff-line " + l.kind}>
                <span className="docs-diff-sign" aria-hidden="true">
                  {l.kind === "add" ? "+" : l.kind === "del" ? "−" : " "}
                </span>
                <span className="sr-only">
                  {l.kind === "add"
                    ? "Added: "
                    : l.kind === "del"
                      ? "Removed: "
                      : ""}
                </span>
                {l.text || " "}
                {"\n"}
              </span>
            ))}
          </pre>
        </div>
      ))}
    </div>
  );
}

// --- Rights -----------------------------------------------------------------

type Target = { kind: "space"; space: string } | { kind: "page"; id: string };

const kindLabels: Record<Rule["principalKind"], string> = {
  everyone: "Everyone",
  group: "Group",
  user: "Person",
};

/** RightsDialog edits who may view, edit or administer a space or a page
 * tree, with Applies To, inheritance shown, and explicit deny. */
export function RightsDialog({
  target,
  title,
  onClose,
}: {
  target: Target;
  title: string;
  onClose: () => void;
}) {
  const path =
    target.kind === "space"
      ? `/docs/spaces/${encodeURIComponent(target.space)}/permissions`
      : `/docs/pages/${target.id}/permissions`;
  const [rules, setRules] = useState<Rules | null>(null);
  const [rows, setRows] = useState<Rule[]>([]);
  const [people, setPeople] = useState<Principals>({ groups: [], people: [] });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Rules>(path)
      .then((r) => {
        setRules(r);
        setRows(r.rules);
      })
      .catch((e) => setError(message(e)));
    api<Principals>("/docs/principals")
      .then(setPeople)
      .catch(() => undefined);
  }, [path]);
  const set = (i: number, patch: Partial<Rule>) =>
    setRows((rs) => rs.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  async function save() {
    setBusy(true);
    setError("");
    try {
      const next = await api<Rules>(path, "PUT", {
        rules: rows.map((r) => ({
          principalKind: r.principalKind,
          principalId: r.principalKind === "everyone" ? "" : r.principalId,
          access: r.access,
        })),
        fingerprint: rules?.fingerprint ?? "",
      });
      setRules(next);
      setRows(next.rules);
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const options = (kind: Rule["principalKind"]) =>
    kind === "group" ? people.groups : kind === "user" ? people.people : [];
  return (
    <Modal title={`Rights for “${title}”`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {!rules ? (
        <LoadingPlaceholder label="Loading rights" />
      ) : (
        <>
          <p className="docs-muted">
            {target.kind === "space"
              ? `This space is ${visibilityLabels[rules.visibility].toLowerCase()}. `
              : "Rules here apply to this page and every page under it. "}
            {rules.ownerName ? `${rules.ownerName} owns the space. ` : ""}
            The owner and administrators always have Admin. Deny wins over every
            other rule, except for space admins.
          </p>
          {rules.inherited.length > 0 && (
            <>
              <h3 className="docs-subhead">Inherited</h3>
              <TableWrap label="Inherited rules">
                <table className="docs-table">
                  <thead>
                    <tr>
                      <th scope="col">Applies To</th>
                      <th scope="col">Access</th>
                      <th scope="col">From</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rules.inherited.map((r, i) => (
                      <tr key={i}>
                        <td>
                          {r.principalKind === "everyone"
                            ? "Everyone"
                            : `${kindLabels[r.principalKind]}: ${r.principalName || r.principalId}`}
                        </td>
                        <td>{accessLabels[r.access]}</td>
                        <td>{r.fromPath || r.from || "The Space"}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </>
          )}
          <h3 className="docs-subhead">
            {target.kind === "space" ? "Rules" : "Rules on This Page"}
          </h3>
          {rows.length === 0 ? (
            <p className="docs-muted">
              No rules here.{" "}
              {target.kind === "space" && rules.visibility === "restricted"
                ? "Only the owner and administrators can open the space."
                : ""}
            </p>
          ) : (
            <ul className="docs-rules">
              {rows.map((r, i) => (
                <li key={i} className="docs-rule">
                  <Field label="Applies To">
                    <select
                      value={r.principalKind}
                      onChange={(e) =>
                        set(i, {
                          principalKind: e.target
                            .value as Rule["principalKind"],
                          principalId: "",
                        })
                      }
                    >
                      <option value="everyone">Everyone</option>
                      <option value="group">Group</option>
                      <option value="user">Person</option>
                    </select>
                  </Field>
                  {r.principalKind !== "everyone" && (
                    <Field label={kindLabels[r.principalKind]}>
                      <select
                        value={r.principalId}
                        onChange={(e) =>
                          set(i, { principalId: e.target.value })
                        }
                      >
                        <option value="">Choose…</option>
                        {r.principalId &&
                          !options(r.principalKind).some(
                            (o) => o.id === r.principalId,
                          ) && (
                            <option value={r.principalId}>
                              {r.principalName || r.principalId}
                            </option>
                          )}
                        {options(r.principalKind).map((o) => (
                          <option key={o.id} value={o.id}>
                            {o.name}
                          </option>
                        ))}
                      </select>
                    </Field>
                  )}
                  <Field label="Access">
                    <select
                      value={r.access}
                      onChange={(e) =>
                        set(i, { access: e.target.value as Rule["access"] })
                      }
                    >
                      <option value="view">View</option>
                      <option value="edit">Edit</option>
                      <option value="admin">Admin</option>
                      <option value="deny">Deny</option>
                    </select>
                  </Field>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Remove rule ${i + 1}`}
                    onClick={() =>
                      setRows((rs) => rs.filter((_, j) => j !== i))
                    }
                  >
                    <Trash2 size={16} aria-hidden="true" />
                  </button>
                </li>
              ))}
            </ul>
          )}
          <button
            type="button"
            onClick={() =>
              setRows((rs) => [
                ...rs,
                { principalKind: "group", principalId: "", access: "view" },
              ])
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Rule
          </button>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <Button className="primary" busy={busy} onClick={() => void save()}>
              Save Rights
            </Button>
          </div>
        </>
      )}
    </Modal>
  );
}

// --- Spaces -----------------------------------------------------------------

const iconLabels: Record<string, string> = {
  book: "Book",
  "book-open": "Open Book",
  notebook: "Notebook",
  library: "Library",
  "file-text": "Document",
  folder: "Folder",
  server: "Server",
  shield: "Shield",
  wrench: "Wrench",
  "life-buoy": "Life Buoy",
  users: "People",
  "graduation-cap": "Learning",
  rocket: "Rocket",
  lightbulb: "Light Bulb",
  globe: "Globe",
  database: "Database",
  cloud: "Cloud",
  code: "Code",
  "clipboard-list": "Checklist",
  map: "Map",
};

/** SpaceForm creates a space, or changes one. */
export function SpaceForm({
  space,
  settings,
  workspace,
  tree,
  canChangeOwner,
  onSaved,
  onTrashed,
  onClose,
}: {
  space?: Space;
  settings: DocsSettings;
  /** The id of the workspace a new space is made in. */
  workspace?: string;
  tree?: TreeNode[];
  canChangeOwner?: boolean;
  onSaved: (s: Space) => void;
  onTrashed?: () => void;
  onClose: () => void;
}) {
  const [name, setName] = useState(space?.name ?? "");
  const [key, setKey] = useState(space?.key ?? "");
  const [keyTouched, setKeyTouched] = useState(!!space);
  const [description, setDescription] = useState(space?.description ?? "");
  const [icon, setIcon] = useState(space?.icon ?? "book");
  const [visibility, setVisibility] = useState<Visibility>(
    space?.visibility ?? settings.defaultVisibility,
  );
  const [workspaces, setWorkspaces] = useState(
    space ? (space.workspaces ?? []) : workspace ? [workspace] : [],
  );
  const [ownerId, setOwnerId] = useState(space?.ownerId ?? "");
  const [homePageId, setHomePageId] = useState(space?.homePageId ?? "");
  const [people, setPeople] = useState<Principals["people"]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!space || !canChangeOwner) return;
    api<Principals>("/docs/principals")
      .then((p) => setPeople(p.people))
      .catch(() => undefined);
  }, [space, canChangeOwner]);
  async function save() {
    if (!name.trim()) return setError("Give the space a name.");
    setBusy(true);
    setError("");
    try {
      const body = {
        name: name.trim(),
        key: key.trim(),
        description: description.trim(),
        icon,
        visibility,
        ...(settings.tenant ? {} : { workspaces }),
        ownerId: space ? ownerId : "",
        homePageId: space ? homePageId : "",
        version: space?.version ?? 0,
      };
      onSaved(
        space
          ? await api<Space>(
              `/docs/spaces/${encodeURIComponent(space.key)}`,
              "PUT",
              body,
            )
          : await api<Space>("/docs/spaces", "POST", body),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function trash() {
    if (!space) return;
    const ok = await confirmAction({
      title: `Move “${space.name}” to the Trash?`,
      body: "The space and all its pages leave the list. Nothing is deleted: the owner or an administrator can restore it from the Docs trash.",
      confirmLabel: "Move to Trash",
      danger: true,
    });
    if (!ok) return;
    try {
      await api(`/docs/spaces/${encodeURIComponent(space.key)}`, "DELETE", {
        version: space.version,
      });
      onTrashed?.();
    } catch (e) {
      setError(message(e));
    }
  }
  const ordered = useMemo(() => flatten(tree ?? []), [tree]);
  return (
    <Modal title={space ? "Space Settings" : "New Space"} onClose={onClose}>
      <ErrorBox error={error} />
      <Field label="Name" required>
        <input
          value={name}
          maxLength={80}
          onChange={(e) => {
            setName(e.target.value);
            if (!keyTouched) setKey(slugify(e.target.value, 40));
          }}
        />
      </Field>
      <Field
        label="Key"
        hint={
          space
            ? "The key is part of every page address in the space and does not change."
            : "Part of every page address in the space: lowercase letters, digits and dashes."
        }
      >
        <input
          value={key}
          maxLength={40}
          readOnly={!!space}
          onChange={(e) => {
            setKeyTouched(true);
            setKey(e.target.value.toLowerCase());
          }}
        />
      </Field>
      <Field label="Description">
        <textarea
          value={description}
          maxLength={500}
          rows={3}
          onChange={(e) => setDescription(e.target.value)}
        />
      </Field>
      <fieldset className="docs-fieldset">
        <legend>Icon</legend>
        <div className="docs-icons" role="radiogroup" aria-label="Icon">
          {spaceIcons.map((i) => (
            <button
              key={i}
              type="button"
              role="radio"
              aria-checked={icon === i}
              aria-label={iconLabels[i] ?? i}
              title={iconLabels[i] ?? i}
              className={icon === i ? "selected" : undefined}
              onClick={() => setIcon(i)}
            >
              <SpaceIcon icon={i} size={18} />
            </button>
          ))}
        </div>
      </fieldset>
      <fieldset className="docs-fieldset">
        <legend>Visibility</legend>
        {(["restricted", "internal", "public"] as Visibility[]).map((v) => (
          <label key={v} className="docs-radio">
            <input
              type="radio"
              name="docs-visibility"
              checked={visibility === v}
              onChange={() => setVisibility(v)}
            />
            <span>
              <strong>{visibilityLabels[v]}</strong>
              <span className="docs-muted">{visibilityHints[v]}</span>
            </span>
          </label>
        ))}
      </fieldset>
      {!settings.tenant && (
        <WorkspacesField
          page="Spaces"
          value={workspaces}
          onChange={setWorkspaces}
        >
          The space shows in these workspaces' Docs tabs too, for people who may
          read it.
        </WorkspacesField>
      )}
      {space && canChangeOwner && (
        <Field label="Owner">
          <select value={ownerId} onChange={(e) => setOwnerId(e.target.value)}>
            {!people.some((p) => p.id === ownerId) && (
              <option value={ownerId}>
                {space.ownerName || "Current Owner"}
              </option>
            )}
            {people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {space && (
        <Field
          label="Home Page"
          hint="Opens first when someone opens the space."
        >
          <select
            value={homePageId}
            onChange={(e) => setHomePageId(e.target.value)}
          >
            <option value="">None (Show the Space Overview)</option>
            {ordered.map(({ node, depth }) => (
              <option key={node.id} value={node.id}>
                {" ".repeat(depth) + node.title}
              </option>
            ))}
          </select>
        </Field>
      )}
      <div className="form-actions">
        {space && onTrashed && (
          <button type="button" className="danger" onClick={() => void trash()}>
            Move to Trash
          </button>
        )}
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" busy={busy} onClick={() => void save()}>
          {space ? "Save Space" : "Create Space"}
        </Button>
      </div>
    </Modal>
  );
}

/** flatten lists a tree in reading order with each page's depth. */
export function flatten(tree: TreeNode[]) {
  const kids = childrenOf(tree);
  const out: { node: TreeNode; depth: number }[] = [];
  const walk = (parent: string, depth: number) => {
    for (const n of kids.get(parent) ?? []) {
      out.push({ node: n, depth });
      walk(n.id, depth + 1);
    }
  };
  walk("", 0);
  return out;
}

// --- Pages ------------------------------------------------------------------

/** NewPage creates a page at the top of a space or under a page. */
export function NewPage({
  space,
  tree,
  parentId,
  onCreated,
  onClose,
}: {
  space: Space;
  tree: TreeNode[];
  parentId: string;
  onCreated: (p: Page) => void;
  onClose: () => void;
}) {
  const [title, setTitle] = useState("");
  const [parent, setParent] = useState(parentId);
  const [template, setTemplate] = useState("");
  const [templates, setTemplates] = useState<Template[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const places = flatten(tree).filter(({ node }) => canEdit(node.access));
  useEffect(() => {
    api<Template[]>("/docs/templates")
      .then(setTemplates)
      .catch(() => setTemplates([]));
  }, []);
  async function create() {
    if (!title.trim()) return setError("Give the page a title.");
    setBusy(true);
    setError("");
    try {
      onCreated(
        await api<Page>("/docs/pages", "POST", {
          spaceId: space.id,
          parentId: parent,
          title: title.trim(),
          body: "",
          template,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="New Page" onClose={onClose}>
      <ErrorBox error={error} />
      <Field label="Title" required>
        <input
          value={title}
          maxLength={200}
          onChange={(e) => setTitle(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && void create()}
        />
      </Field>
      <Field label="Place">
        <select value={parent} onChange={(e) => setParent(e.target.value)}>
          {canEdit(space.access) && (
            <option value="">Top of {space.name}</option>
          )}
          {places.map(({ node, depth }) => (
            <option key={node.id} value={node.id}>
              {" ".repeat(depth + 1)}Under {node.title}
            </option>
          ))}
        </select>
      </Field>
      <Field
        label="Template"
        hint={
          templates.find((x) => x.key === template)?.description ??
          "Start from an empty page, or from a template you then fill in."
        }
      >
        <select value={template} onChange={(e) => setTemplate(e.target.value)}>
          <option value="">Empty Page</option>
          {templates.map((x) => (
            <option key={x.key} value={x.key}>
              {x.title}
            </option>
          ))}
        </select>
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" busy={busy} onClick={() => void create()}>
          Create Page
        </Button>
      </div>
    </Modal>
  );
}

/** MovePage moves a page under another page, or to the top, at a place
 * among its new siblings: the keyboard way to do what dragging does. */
export function MovePage({
  page,
  space,
  tree,
  onMoved,
  onClose,
}: {
  page: Page;
  space: Space;
  tree: TreeNode[];
  onMoved: () => void;
  onClose: () => void;
}) {
  const [parent, setParent] = useState(page.parentId ?? "");
  const kids = childrenOf(tree);
  const siblings = (kids.get(parent) ?? []).filter((n) => n.id !== page.id);
  const [position, setPosition] = useState(siblings.length);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // Never under itself or a page below it.
  const below = useMemo(() => {
    const out = new Set<string>([page.id]);
    const walk = (id: string) =>
      (kids.get(id) ?? []).forEach((n) => {
        out.add(n.id);
        walk(n.id);
      });
    walk(page.id);
    return out;
  }, [kids, page.id]);
  useEffect(() => setPosition(siblings.length), [parent]); // eslint-disable-line react-hooks/exhaustive-deps
  async function move() {
    setBusy(true);
    setError("");
    try {
      await api(`/docs/pages/${page.id}/move`, "POST", {
        parentId: parent,
        position,
      });
      onMoved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`Move “${page.title}”`} onClose={onClose}>
      <ErrorBox error={error} />
      <Field label="Under">
        <select value={parent} onChange={(e) => setParent(e.target.value)}>
          <option value="">Top of {space.name}</option>
          {flatten(tree)
            .filter(({ node }) => !below.has(node.id) && canEdit(node.access))
            .map(({ node, depth }) => (
              <option key={node.id} value={node.id}>
                {" ".repeat(depth + 1) + node.title}
              </option>
            ))}
        </select>
      </Field>
      <Field label="Place">
        <select
          value={position}
          onChange={(e) => setPosition(Number(e.target.value))}
        >
          {siblings.map((s, i) => (
            <option key={s.id} value={i}>
              Before {s.title}
            </option>
          ))}
          <option value={siblings.length}>At the End</option>
        </select>
      </Field>
      <p className="docs-muted">
        Moving a page under another changes the rights it inherits from the
        pages above it. Such a move needs Admin on the page and on the new
        place, and never gives you more access than you have now. Pages nest at
        most 20 deep.
      </p>
      <p className="help-text">
        The page's old address keeps working and leads here.
      </p>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button className="primary" busy={busy} onClick={() => void move()}>
          Move Page
        </Button>
      </div>
    </Modal>
  );
}

export function NoPages({
  canCreate,
  onCreate,
}: {
  canCreate: boolean;
  onCreate: () => void;
}) {
  return (
    <Empty
      title="No Pages Yet"
      action={
        canCreate ? (
          <button type="button" className="primary" onClick={onCreate}>
            <Plus size={16} aria-hidden="true" /> New Page
          </button>
        ) : undefined
      }
    >
      {canCreate
        ? "Write the first page of this space."
        : "Nothing has been written here yet, or nothing is shared with you."}
    </Empty>
  );
}
