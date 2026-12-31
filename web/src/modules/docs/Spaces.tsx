import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type DragEvent,
  type ReactNode,
} from "react";
import {
  BookMarked,
  ChevronDown,
  ChevronRight,
  Download,
  FileText,
  GitBranch,
  Globe,
  GripVertical,
  History as HistoryIcon,
  Pencil,
  Plus,
  Search,
  Settings2,
  ShieldCheck,
  Unlink,
  HeartPulse,
  Upload,
} from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { leave } from "../../lib/leave-guard";
import { confirmAction } from "../../components/ConfirmDialog";
import { LoadingPlaceholder } from "../../components/Skeleton";
import RowMenu, { type RowAction } from "../../components/RowMenu";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { Ago, Breadcrumbs } from "../../components/workspace";
import {
  ancestors,
  childrenOf,
  docsHash,
  dropFor,
  routeFromHash,
  type DocsSettings,
  type Page,
  type SearchResult,
  type Space,
  type TreeNode,
} from "./model";
import { DocsMarkdown, headingsOf } from "./render";
import {
  AliasesDialog,
  BrokenLinksDialog,
  PageExtras,
  PageFacts,
  PropertiesDialog,
} from "./Linking";
import { AssetsDialog, PageAssets, RunbookDialog } from "./Live";
import { ExportDialog, GitSyncDialog, ImportDialog } from "./Imports";
import { PublicSiteDialog } from "./PublicSite";
import { HealthDialog } from "./Health";
import { ResultList } from "./Search";
import { Editor } from "./Editor";
import {
  History,
  MovePage,
  NewPage,
  NoPages,
  RightsDialog,
  SpaceForm,
} from "./Panels";
import {
  AccessTag,
  canEdit,
  docsSettings,
  errorOf,
  SpaceIcon,
  VisibilityTag,
} from "./ui";
import {
  NoneInWorkspace,
  WorkspaceScope,
  useWorkspace,
} from "../../components/WorkspaceScope";
import {
  areaById,
  areaIds,
  areaTitle,
  copyHash,
  type WorkspaceArea,
} from "../../lib/workspaces";
import { routeEvent } from "../../lib/workroute";
import "./docs.css";

/** Spaces is the Docs workspace's browse page: every space the person may
 * read, and a space's page tree with the page open beside it. */
export default function Spaces({
  user,
  area,
}: {
  user: User;
  /** The workspace whose own tab this is; its spaces come first. */
  area?: WorkspaceArea;
}) {
  const list = area ? copyHash(area, "Spaces") : "#docs/";
  const [route, setRoute] = useState(() => routeFromHash(location.hash));
  const [settings, setSettings] = useState<DocsSettings | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const on = () => setRoute(routeFromHash(location.hash));
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    window.addEventListener(routeEvent, on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
      window.removeEventListener(routeEvent, on);
    };
  }, []);
  useEffect(() => {
    docsSettings()
      .then(setSettings)
      .catch((e) => setError(message(e)));
  }, []);
  const go = useCallback((hash: string, replace = false) => {
    leave(() => {
      if (replace) history.replaceState(null, "", hash);
      else history.pushState(null, "", hash);
      setRoute(routeFromHash(hash));
    });
  }, []);
  if (error) return <ErrorBox error={error} />;
  if (!settings) return <LoadingPlaceholder label="Loading Docs" kind="card" />;
  if (route.kind === "spaces")
    return <SpaceList settings={settings} go={go} area={area} />;
  return (
    <SpaceView
      key={route.space}
      spaceKey={route.space}
      path={route.path}
      heading={route.heading}
      settings={settings}
      user={user}
      list={list}
      go={go}
    />
  );
}

// --- The list of spaces -------------------------------------------------------

function SpaceList({
  settings,
  area,
  go,
}: {
  settings: DocsSettings;
  area?: WorkspaceArea;
  go: (hash: string) => void;
}) {
  const scope = useWorkspace(area, /^#(Spaces(\?|$)|docs\/$)/);
  const [every, setSpaces] = useState<Space[] | null>(null);
  const inside = (id: string) =>
    (every ?? []).filter((s) => s.workspaces?.includes(id));
  const spaces = every && scope.id ? inside(scope.id) : every;
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [q, setQ] = useState("");
  useEffect(() => {
    api<Space[]>("/docs/spaces")
      .then(setSpaces)
      .catch((e) => setError(message(e)));
  }, []);
  return (
    <div className="docs-page">
      <SectionTitle
        helpDoc="docs-workspace"
        eyebrow={area ? areaTitle(area) : "DOCS"}
        title={area ? "Docs" : "Spaces"}
        description="Your team's own pages, grouped in spaces with their own rights. Write them in Markdown, keep every version, and restore anything from the trash."
        action={
          settings.canCreateSpaces ? (
            <button
              type="button"
              className="primary"
              onClick={() => setCreating(true)}
            >
              <Plus size={16} aria-hidden="true" /> New Space
            </button>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      {scope.own && (
        <WorkspaceScope
          area={scope.own}
          all={scope.all}
          counts={
            every
              ? [inside(areaIds[scope.own]).length, every.length]
              : undefined
          }
          onChange={scope.show}
        />
      )}
      {!settings.tenant && !area && (
        <aside className="docs-guide-card" aria-label="Built-in guide">
          <BookMarked size={20} aria-hidden="true" />
          <div>
            <strong>Looking for the WeManageIt Guide?</strong>
            <p>
              The product's own guide is built in and read-only. It lives in the
              Wiki, apart from the spaces you write here.
            </p>
          </div>
          <a className="button" href="#wiki">
            Open the Guide
          </a>
        </aside>
      )}
      <DocsSearch q={q} setQ={setQ} />
      {q.trim().length < 2 &&
        (!spaces ? (
          <LoadingPlaceholder label="Loading spaces" kind="card" />
        ) : spaces.length === 0 && !!every?.length ? (
          <NoneInWorkspace of="Spaces" view={scope}>
            A space shows here when its settings name this workspace, or when it
            was made here.
          </NoneInWorkspace>
        ) : spaces.length === 0 ? (
          <Empty
            title="No Spaces Yet"
            action={
              settings.canCreateSpaces ? (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setCreating(true)}
                >
                  <Plus size={16} aria-hidden="true" /> New Space
                </button>
              ) : undefined
            }
          >
            {settings.canCreateSpaces
              ? "Create a space for a team, a service or a customer's documentation. New spaces are private until you share them."
              : "No space is shared with you yet. Ask a space owner to give you access."}
          </Empty>
        ) : (
          <ul className="docs-space-grid">
            {spaces.map((s) => (
              <li key={s.id}>
                <a className="docs-space-card" href={docsHash(s.key)}>
                  <span className="docs-space-icon">
                    <SpaceIcon icon={s.icon} />
                  </span>
                  <span className="docs-space-name">{s.name}</span>
                  {s.description && (
                    <span className="docs-space-desc">{s.description}</span>
                  )}
                  <span className="docs-space-meta">
                    <VisibilityTag visibility={s.visibility} />
                    <span>
                      {s.pages} {s.pages === 1 ? "page" : "pages"}
                    </span>
                    <AccessTag access={s.access} />
                    {scope.all && !!s.workspaces?.length && (
                      <span>
                        {s.workspaces
                          .map((id) => areaTitle(areaById(id)))
                          .join(", ")}
                      </span>
                    )}
                  </span>
                </a>
              </li>
            ))}
          </ul>
        ))}
      {creating && (
        <SpaceForm
          settings={settings}
          workspace={area && areaIds[area]}
          onClose={() => setCreating(false)}
          onSaved={(s) => {
            setCreating(false);
            go(docsHash(s.key));
          }}
        />
      )}
    </div>
  );
}

function DocsSearch({
  q,
  setQ,
  space,
}: {
  q: string;
  setQ: (q: string) => void;
  space?: Space;
}) {
  const [results, setResults] = useState<SearchResult[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const term = q.trim();
    if (term.length < 2) return setResults(null);
    const t = setTimeout(() => {
      const params = new URLSearchParams({ q: term });
      if (space) params.set("space", space.id);
      api<SearchResult[]>("/docs/search?" + params)
        .then((r) => {
          setResults(r);
          setError("");
        })
        .catch((e) => setError(message(e)));
    }, 250);
    return () => clearTimeout(t);
  }, [q, space]);
  return (
    <div className="docs-search">
      <label className="docs-search-box">
        <Search size={16} aria-hidden="true" />
        <span className="sr-only">
          {space ? `Search ${space.name}` : "Search All Spaces"}
        </span>
        <input
          type="search"
          value={q}
          placeholder={space ? `Search ${space.name}` : "Search all spaces"}
          onChange={(e) => setQ(e.target.value)}
        />
      </label>
      <ErrorBox error={error} />
      {results && (
        <div aria-live="polite">
          {results.length === 0 ? (
            <p className="docs-muted">No pages match “{q.trim()}”.</p>
          ) : (
            <ResultList results={results} />
          )}
        </div>
      )}
    </div>
  );
}

/** download fetches an address as a file. */
function download(href: string) {
  const a = document.createElement("a");
  a.href = href;
  a.download = "";
  a.click();
}

// --- A space ----------------------------------------------------------------

type Dialog =
  | null
  | { kind: "space-settings" }
  | { kind: "space-rights" }
  | { kind: "new-page"; parentId: string }
  | { kind: "page-rights" }
  | { kind: "history" }
  | { kind: "move" }
  | { kind: "properties" }
  | { kind: "aliases" }
  | { kind: "links" }
  | { kind: "health" }
  | { kind: "assets" }
  | { kind: "runbook" }
  | { kind: "imports" }
  | { kind: "git" }
  | { kind: "site" }
  | { kind: "export" };

function SpaceView({
  spaceKey,
  path,
  heading,
  settings,
  user,
  list,
  go,
}: {
  spaceKey: string;
  path: string;
  heading: string;
  settings: DocsSettings;
  user: User;
  /** The address of the list it was opened from. */
  list: string;
  go: (hash: string, replace?: boolean) => void;
}) {
  const [space, setSpace] = useState<Space | null>(null);
  const [tree, setTree] = useState<TreeNode[] | null>(null);
  const [page, setPage] = useState<Page | null>(null);
  const [missing, setMissing] = useState("");
  const [error, setError] = useState("");
  const [editing, setEditing] = useState(false);
  const [dialog, setDialog] = useState<Dialog>(null);
  const [q, setQ] = useState("");
  const [treeOpen, setTreeOpen] = useState(false);
  // Counts closes of Linked Assets, so the page's list is read again.
  const [assetsSeen, setAssetsSeen] = useState(0);
  // A page just created opens ready to write.
  const openEditor = useRef("");

  const loadSpace = useCallback(async () => {
    try {
      const [s, t] = await Promise.all([
        api<Space>(`/docs/spaces/${encodeURIComponent(spaceKey)}`),
        api<TreeNode[]>(`/docs/spaces/${encodeURIComponent(spaceKey)}/tree`),
      ]);
      setSpace(s);
      setTree(t);
      setError("");
    } catch (e) {
      if (errorOf(e).status === 404)
        setMissing(
          "This space does not exist, is in the trash, or is not shared with you.",
        );
      else setError(message(e));
    }
  }, [spaceKey]);

  useEffect(() => {
    void loadSpace();
  }, [loadSpace]);

  // The page at the path, or the space's home page.
  useEffect(() => {
    if (!space) return;
    let live = true;
    setEditing(false);
    setMissing("");
    (async () => {
      try {
        let id = "";
        if (path) {
          const r = await api<{
            pageId: string;
            path: string;
            redirected: boolean;
          }>(
            `/docs/spaces/${encodeURIComponent(space.key)}/resolve?path=${encodeURIComponent(path)}`,
          );
          if (r.redirected) {
            // An old address: show the page at its current one.
            history.replaceState(
              null,
              "",
              docsHash(space.key, r.path, heading),
            );
          }
          id = r.pageId;
        } else if (space.homePageId) id = space.homePageId;
        if (!id) return live && setPage(null);
        const p = await api<Page>(`/docs/pages/${id}`);
        if (!live) return;
        setPage(p);
        if (openEditor.current === p.id && p.access !== "view") {
          openEditor.current = "";
          setEditing(true);
        }
      } catch (e) {
        if (!live) return;
        setPage(null);
        if (errorOf(e).status === 404)
          setMissing(
            "This page does not exist, was moved to the trash, or is not shared with you.",
          );
        else setError(message(e));
      }
    })();
    return () => {
      live = false;
    };
  }, [space, path, heading]);

  // A heading link scrolls to its heading once the page is drawn.
  useEffect(() => {
    if (!page || !heading || editing) return;
    requestAnimationFrame(() =>
      document
        .getElementById("docs-h-" + heading)
        ?.scrollIntoView({ block: "start" }),
    );
  }, [page, heading, editing]);

  async function refreshTree() {
    try {
      setTree(
        await api<TreeNode[]>(
          `/docs/spaces/${encodeURIComponent(spaceKey)}/tree`,
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }

  async function trashPage(p: Page) {
    const below = (childrenOf(tree ?? []).get(p.id) ?? []).length;
    const ok = await confirmAction({
      title: `Move “${p.title}” to the Trash?`,
      body: below
        ? "The page and every page under it go to the trash. Nothing is deleted: restore them from the Docs trash."
        : "Nothing is deleted: restore it from the Docs trash.",
      confirmLabel: "Move to Trash",
      danger: true,
    });
    if (!ok) return;
    try {
      await api(`/docs/pages/${p.id}`, "DELETE");
      await refreshTree();
      const parent = p.breadcrumbs.at(-1);
      go(docsHash(spaceKey, parent?.path ?? ""));
    } catch (e) {
      setError(message(e));
    }
  }

  async function shift(p: Page, by: -1 | 1) {
    const siblings = (childrenOf(tree ?? []).get(p.parentId ?? "") ?? []).map(
      (n) => n.id,
    );
    const at = siblings.indexOf(p.id);
    const to = at + by;
    if (at < 0 || to < 0 || to >= siblings.length) return;
    try {
      await api(`/docs/pages/${p.id}/move`, "POST", {
        parentId: p.parentId ?? "",
        position: to,
      });
      await refreshTree();
    } catch (e) {
      setError(message(e));
    }
  }

  async function drop(moving: string, target: string, where: Where) {
    if (!tree) return;
    const d = dropFor(tree, moving, target, where);
    if (!d) return;
    try {
      await api(`/docs/pages/${moving}/move`, "POST", d);
      await refreshTree();
      if (page?.id === moving) {
        const p = await api<Page>(`/docs/pages/${moving}`);
        setPage(p);
        history.replaceState(null, "", docsHash(spaceKey, p.path));
      }
    } catch (e) {
      setError(message(e));
    }
  }

  if (missing && !space)
    return (
      <div className="docs-page">
        <Empty
          title="Space Not Found"
          action={
            <a className="button" href={list}>
              All Spaces
            </a>
          }
        >
          {missing}
        </Empty>
      </div>
    );
  if (error && !space) return <ErrorBox error={error} />;
  if (!space || !tree)
    return <LoadingPlaceholder label="Loading the space" kind="list" />;

  const spaceAdmin = space.access === "admin";
  const canCreate =
    canEdit(space.access) || tree.some((n) => canEdit(n.access));
  const crumbs = [
    { label: list === "#docs/" ? "Spaces" : "Docs", onClick: () => go(list) },
    { label: space.name, onClick: () => go(docsHash(space.key)) },
    ...(page?.breadcrumbs ?? []).map((c) => ({
      label: c.title,
      onClick: () => go(docsHash(space.key, c.path)),
    })),
    ...(page ? [{ label: page.title }] : []),
  ];

  const pageActions: RowAction[] = page
    ? [
        ...(canEdit(page.access)
          ? [
              {
                label: "New Page Under This One",
                onSelect: () =>
                  setDialog({ kind: "new-page", parentId: page.id }),
              },
              { label: "Move Up", onSelect: () => void shift(page, -1) },
              { label: "Move Down", onSelect: () => void shift(page, 1) },
              {
                label: "Move To…",
                onSelect: () => setDialog({ kind: "move" }),
              },
            ]
          : []),
        ...(canEdit(page.access)
          ? [
              {
                label: "Page Properties",
                onSelect: () => setDialog({ kind: "properties" }),
              },
            ]
          : []),
        {
          label: "Page Aliases",
          onSelect: () => setDialog({ kind: "aliases" }),
        },
        ...(settings.tenant
          ? []
          : [
              {
                label: "Linked Assets",
                onSelect: () => setDialog({ kind: "assets" }),
              },
              {
                label: "Create Runbook From This Page",
                onSelect: () => setDialog({ kind: "runbook" }),
              },
            ]),
        ...(page.access === "admin"
          ? [
              {
                label: "Page Rights",
                onSelect: () => setDialog({ kind: "page-rights" }),
              },
            ]
          : []),
        ...(page.access === "admin" && space.visibility === "public"
          ? [
              {
                label: "Publish on Public Site",
                onSelect: () => setDialog({ kind: "site" }),
              },
            ]
          : []),
        {
          label: "Download Markdown",
          onSelect: () => download(`/api/docs/pages/${page.id}/export`),
        },
        {
          label: "Download HTML",
          onSelect: () =>
            download(`/api/docs/pages/${page.id}/export?format=html`),
        },
        {
          label: "Print or Save as PDF",
          onSelect: () =>
            window.open(
              `/api/docs/pages/${page.id}/export?format=print`,
              "_blank",
              "noopener",
            ),
        },
        ...(canEdit(page.access)
          ? [
              {
                label: "Move to Trash",
                danger: true,
                onSelect: () => void trashPage(page),
              },
            ]
          : []),
      ]
    : [];

  return (
    <div className="docs-page docs-space">
      <Breadcrumbs items={crumbs} />
      <ErrorBox error={error} />
      <div className="docs-layout">
        <nav
          className={"docs-sidebar" + (treeOpen ? " open" : "")}
          aria-label={`Pages of ${space.name}`}
        >
          <div className="docs-space-head">
            <span className="docs-space-icon">
              <SpaceIcon icon={space.icon} />
            </span>
            <div>
              <a className="docs-space-title" href={docsHash(space.key)}>
                {space.name}
              </a>
              <VisibilityTag visibility={space.visibility} />
            </div>
          </div>
          <div className="docs-space-tools">
            {canCreate && (
              <button
                type="button"
                onClick={() =>
                  setDialog({
                    kind: "new-page",
                    parentId: canEdit(space.access)
                      ? ""
                      : (tree.find((n) => canEdit(n.access))?.id ?? ""),
                  })
                }
              >
                <Plus size={16} aria-hidden="true" /> New Page
              </button>
            )}
            <button
              type="button"
              className="icon-button"
              aria-label="Export Space"
              title="Export Space"
              onClick={() => setDialog({ kind: "export" })}
            >
              <Download size={16} aria-hidden="true" />
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="Check Links"
              title="Check Links"
              onClick={() => setDialog({ kind: "links" })}
            >
              <Unlink size={16} aria-hidden="true" />
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="Page Health"
              title="Page Health"
              onClick={() => setDialog({ kind: "health" })}
            >
              <HeartPulse size={16} aria-hidden="true" />
            </button>
            {spaceAdmin && (
              <>
                <button
                  type="button"
                  className="icon-button"
                  aria-label="Space Settings"
                  title="Space Settings"
                  onClick={() => setDialog({ kind: "space-settings" })}
                >
                  <Settings2 size={16} aria-hidden="true" />
                </button>
                <button
                  type="button"
                  className="icon-button"
                  aria-label="Space Rights"
                  title="Space Rights"
                  onClick={() => setDialog({ kind: "space-rights" })}
                >
                  <ShieldCheck size={16} aria-hidden="true" />
                </button>
                {!settings.tenant && (
                  <>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label="Import Pages"
                      title="Import Pages"
                      onClick={() => setDialog({ kind: "imports" })}
                    >
                      <Upload size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label="Git Sync"
                      title="Git Sync"
                      onClick={() => setDialog({ kind: "git" })}
                    >
                      <GitBranch size={16} aria-hidden="true" />
                    </button>
                  </>
                )}
                {(!settings.tenant || settings.canManage) && (
                  <button
                    type="button"
                    className="icon-button"
                    aria-label="Public Site"
                    title="Public Site"
                    onClick={() => setDialog({ kind: "site" })}
                  >
                    <Globe size={16} aria-hidden="true" />
                  </button>
                )}
              </>
            )}
          </div>
          <button
            type="button"
            className="docs-tree-toggle"
            aria-expanded={treeOpen}
            onClick={() => setTreeOpen((o) => !o)}
          >
            {treeOpen ? (
              <ChevronDown size={16} aria-hidden="true" />
            ) : (
              <ChevronRight size={16} aria-hidden="true" />
            )}
            Pages ({tree.length})
          </button>
          <DocsSearch q={q} setQ={setQ} space={space} />
          <Tree
            nodes={tree}
            current={page?.id}
            spaceKey={space.key}
            onDrop={(m, t, w) => void drop(m, t, w)}
          />
        </nav>
        <section
          className="docs-main"
          aria-label={page ? page.title : space.name}
        >
          {missing ? (
            <Empty
              title="Page Not Found"
              action={
                <a className="button" href={docsHash(space.key)}>
                  Back to {space.name}
                </a>
              }
            >
              {missing}
            </Empty>
          ) : page && editing ? (
            <Editor
              page={page}
              settings={settings}
              onCancel={() => setEditing(false)}
              onSaved={(p) => {
                setPage(p);
                setEditing(false);
                void refreshTree();
                if (p.path !== page.path)
                  history.replaceState(null, "", docsHash(space.key, p.path));
              }}
            />
          ) : page ? (
            <PageView
              page={page}
              settings={settings}
              actions={pageActions}
              onEdit={() => setEditing(true)}
              onHistory={() => setDialog({ kind: "history" })}
              assetsSeen={assetsSeen}
              go={go}
            />
          ) : (
            <Overview
              space={space}
              tree={tree}
              canCreate={canCreate}
              onCreate={() => setDialog({ kind: "new-page", parentId: "" })}
            />
          )}
        </section>
      </div>
      {dialog?.kind === "space-settings" && (
        <SpaceForm
          space={space}
          settings={settings}
          tree={tree}
          canChangeOwner={settings.canManage || user.id === space.ownerId}
          onClose={() => setDialog(null)}
          onSaved={(s) => {
            setDialog(null);
            setSpace(s);
          }}
          onTrashed={
            settings.canManage || user.id === space.ownerId
              ? () => {
                  setDialog(null);
                  go(list);
                }
              : undefined
          }
        />
      )}
      {dialog?.kind === "imports" && (
        <ImportDialog
          space={space}
          onClose={() => {
            setDialog(null);
            void refreshTree();
          }}
          onImported={() => void refreshTree()}
        />
      )}
      {dialog?.kind === "export" && (
        <ExportDialog space={space} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "site" && (
        <PublicSiteDialog space={space} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "git" && (
        <GitSyncDialog
          space={space}
          isAdmin={settings.canManage}
          onClose={() => setDialog(null)}
          onSynced={() => void refreshTree()}
        />
      )}
      {dialog?.kind === "space-rights" && (
        <RightsDialog
          target={{ kind: "space", space: space.key }}
          title={space.name}
          onClose={() => {
            setDialog(null);
            void loadSpace();
          }}
        />
      )}
      {dialog?.kind === "page-rights" && page && (
        <RightsDialog
          target={{ kind: "page", id: page.id }}
          title={page.title}
          onClose={() => {
            setDialog(null);
            void refreshTree();
          }}
        />
      )}
      {dialog?.kind === "new-page" && (
        <NewPage
          space={space}
          tree={tree}
          parentId={dialog.parentId}
          onClose={() => setDialog(null)}
          onCreated={(p) => {
            setDialog(null);
            void refreshTree();
            openEditor.current = p.id;
            go(docsHash(space.key, p.path));
          }}
        />
      )}
      {dialog?.kind === "history" && page && (
        <History
          page={page}
          onClose={() => setDialog(null)}
          onRestored={(p) => {
            setDialog(null);
            setPage(p);
          }}
        />
      )}
      {dialog?.kind === "properties" && page && (
        <PropertiesDialog
          page={page}
          user={user}
          onClose={() => setDialog(null)}
          onSaved={(p) => {
            setDialog(null);
            setPage(p);
          }}
        />
      )}
      {dialog?.kind === "aliases" && page && (
        <AliasesDialog page={page} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "assets" && page && (
        <AssetsDialog
          page={page}
          canEdit={canEdit(page.access)}
          onClose={() => {
            setDialog(null);
            setAssetsSeen((n) => n + 1);
          }}
        />
      )}
      {dialog?.kind === "runbook" && page && (
        <RunbookDialog page={page} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "links" && (
        <BrokenLinksDialog space={space} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "health" && (
        <HealthDialog space={space} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "move" && page && (
        <MovePage
          page={page}
          space={space}
          tree={tree}
          onClose={() => setDialog(null)}
          onMoved={async () => {
            setDialog(null);
            await refreshTree();
            const p = await api<Page>(`/docs/pages/${page.id}`);
            go(docsHash(space.key, p.path), true);
          }}
        />
      )}
    </div>
  );
}

function Overview({
  space,
  tree,
  canCreate,
  onCreate,
}: {
  space: Space;
  tree: TreeNode[];
  canCreate: boolean;
  onCreate: () => void;
}) {
  const top = childrenOf(tree).get("") ?? [];
  return (
    <div className="docs-overview">
      <h1>{space.name}</h1>
      {space.description && <p>{space.description}</p>}
      <p className="docs-meta">
        Owned by {space.ownerName || "Unknown"} · Updated{" "}
        <Ago at={space.updatedAt} />
      </p>
      {top.length === 0 ? (
        <NoPages canCreate={canCreate} onCreate={onCreate} />
      ) : (
        <ul className="docs-top-pages">
          {top.map((n) => (
            <li key={n.id}>
              <a href={docsHash(space.key, n.path)}>
                <FileText size={16} aria-hidden="true" />
                {n.title}
              </a>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function PageView({
  page,
  settings,
  actions,
  onEdit,
  onHistory,
  assetsSeen,
  go,
}: {
  page: Page;
  settings: DocsSettings;
  actions: RowAction[];
  onEdit: () => void;
  onHistory: () => void;
  assetsSeen: number;
  go: (hash: string) => void;
}) {
  const outline = useMemo(() => headingsOf(page.body), [page.body]);
  return (
    <article className="docs-article">
      <header className="docs-article-head">
        <h1>{page.title}</h1>
        <div className="docs-actions">
          {canEdit(page.access) && (
            <button type="button" className="primary" onClick={onEdit}>
              <Pencil size={16} aria-hidden="true" /> Edit
            </button>
          )}
          <button type="button" onClick={onHistory}>
            <HistoryIcon size={16} aria-hidden="true" /> History
          </button>
          <a
            className="button icon-button"
            href={`/api/docs/pages/${page.id}/export`}
            download
            aria-label="Download Markdown"
            title="Download Markdown"
          >
            <Download size={16} aria-hidden="true" />
          </a>
          <RowMenu label={page.title} actions={actions} />
        </div>
      </header>
      <p className="docs-meta">
        Updated <Ago at={page.updatedAt} /> by {page.updatedByName || "Unknown"}{" "}
        · Version {page.revision}
        {page.hasDraft && canEdit(page.access) && " · You have a draft"}
      </p>
      <PageFacts page={page} />
      {!settings.tenant && <PageAssets page={page} version={assetsSeen} />}
      {settings.tocMinHeadings > 0 &&
        outline.length >= settings.tocMinHeadings && (
          <details className="docs-outline">
            <summary>On This Page</summary>
            <ul>
              {outline.map((h) => (
                <li key={h.id} className={"level-" + h.level}>
                  <a href={docsHash(page.spaceKey, page.path, h.id)}>
                    {h.text}
                  </a>
                </li>
              ))}
            </ul>
          </details>
        )}
      {page.body.trim() ? (
        <DocsMarkdown
          source={page.body}
          view={{
            space: page.spaceKey,
            path: page.path,
            onNavigate: go,
            page: page.id,
          }}
        />
      ) : (
        <p className="docs-muted">
          This page is empty.
          {canEdit(page.access) ? " Choose Edit to write it." : ""}
        </p>
      )}
      <PageExtras page={page} />
    </article>
  );
}

// --- The page tree ------------------------------------------------------------

type Where = "before" | "after" | "inside";

/** Tree is a space's pages as nested lists of links. Pages the person may
 * edit can be dragged before, after or into another page; Move To… on a
 * page does the same from the keyboard. */
function Tree({
  nodes,
  current,
  spaceKey,
  onDrop,
}: {
  nodes: TreeNode[];
  current?: string;
  spaceKey: string;
  onDrop: (moving: string, target: string, where: Where) => void;
}) {
  const kids = useMemo(() => childrenOf(nodes), [nodes]);
  const [closed, setClosed] = useState<Set<string>>(new Set());
  const [over, setOver] = useState<{ id: string; where: Where } | null>(null);
  const dragging = useRef("");
  // The current page's ancestors stay open.
  const open = useMemo(() => {
    return new Set(ancestors(nodes, current ?? ""));
  }, [nodes, current]);
  function whereOf(e: DragEvent<HTMLElement>): Where {
    const r = e.currentTarget.getBoundingClientRect();
    const y = (e.clientY - r.top) / r.height;
    return y < 0.25 ? "before" : y > 0.75 ? "after" : "inside";
  }
  const level = (parent: string, depth: number): ReactNode => {
    const list = kids.get(parent) ?? [];
    if (!list.length) return null;
    return (
      <ul className={depth ? "docs-tree-sub" : "docs-tree"}>
        {list.map((n) => {
          const has = (kids.get(n.id) ?? []).length > 0;
          const isClosed = closed.has(n.id) && !open.has(n.id);
          const movable = canEdit(n.access);
          return (
            <li key={n.id}>
              <div
                className={
                  "docs-tree-row" +
                  (n.id === current ? " current" : "") +
                  (over?.id === n.id ? " drop-" + over.where : "")
                }
                draggable={movable}
                onDragStart={(e) => {
                  dragging.current = n.id;
                  e.dataTransfer.effectAllowed = "move";
                  e.dataTransfer.setData("text/plain", n.title);
                }}
                onDragOver={(e) => {
                  if (!dragging.current || dragging.current === n.id) return;
                  e.preventDefault();
                  const where = whereOf(e);
                  if (over?.id !== n.id || over.where !== where)
                    setOver({ id: n.id, where });
                }}
                onDragLeave={() => setOver(null)}
                onDrop={(e) => {
                  e.preventDefault();
                  const moving = dragging.current;
                  dragging.current = "";
                  setOver(null);
                  if (moving && moving !== n.id)
                    onDrop(moving, n.id, whereOf(e));
                }}
                onDragEnd={() => {
                  dragging.current = "";
                  setOver(null);
                }}
              >
                {has ? (
                  <button
                    type="button"
                    className="docs-tree-twist"
                    aria-expanded={!isClosed}
                    aria-label={
                      (isClosed ? "Show" : "Hide") + " pages under " + n.title
                    }
                    onClick={() =>
                      setClosed((c) => {
                        const next = new Set(c);
                        if (next.has(n.id)) next.delete(n.id);
                        else next.add(n.id);
                        return next;
                      })
                    }
                  >
                    {isClosed ? (
                      <ChevronRight size={14} aria-hidden="true" />
                    ) : (
                      <ChevronDown size={14} aria-hidden="true" />
                    )}
                  </button>
                ) : (
                  <span className="docs-tree-twist" aria-hidden="true" />
                )}
                <a
                  href={docsHash(spaceKey, n.path)}
                  aria-current={n.id === current ? "page" : undefined}
                >
                  {n.title}
                </a>
                {movable && (
                  <GripVertical
                    className="docs-tree-grip"
                    size={14}
                    aria-hidden="true"
                  />
                )}
              </div>
              {has && !isClosed && level(n.id, depth + 1)}
            </li>
          );
        })}
      </ul>
    );
  };
  if (!nodes.length)
    return <p className="docs-muted docs-tree-empty">No pages yet.</p>;
  return <>{level("", 0)}</>;
}
