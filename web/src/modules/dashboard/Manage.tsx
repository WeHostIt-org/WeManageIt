import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import {
  FolderClosed,
  FolderOpen,
  FolderPlus,
  Import as ImportIcon,
  Search,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { currentEdition, pageServed } from "../../lib/edition";
import {
  Ago,
  Breadcrumbs,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { Field, Modal } from "../../components/ui";
import RowMenu from "../../components/RowMenu";
import {
  createDashboard,
  createFolder,
  dashboardHash,
  deleteFolder,
  deleteLibraryPanel,
  loadDashboard,
  loadDashboards,
  loadFolderPermissions,
  loadFolders,
  loadLibraryConnections,
  loadLibraryPanels,
  loadPreferences,
  loadTemplates,
  saveDashboard,
  saveFolder,
  saveFolderPermissions,
  savePreferences,
  type DashboardSummary,
  type Folder,
  type FolderPermission,
  type LibraryPanel,
  type PreferencesView,
  type Template,
} from "./model";
import { PermissionTable, folderPath } from "./DashboardSettings";
import { registryId } from "./panels";
import { panelTypes } from "../observe/panels/registry";
import { HelpTip } from "../../components/HelpTip";
import { Playlists } from "./Playlists";
import { DefaultHomes } from "./Home";
import "../observe/editor/observe-editor.css";

// Manage lists a person's dashboards and the folders they may see:
// create (blank, from a template, as a copy or by importing Grafana JSON),
// rename, reorder, move between folders, delete; folders with their
// permissions; library panels and where they are used; the default
// dashboard and the page the app opens after sign-in.
export default function Manage({ admin }: { admin: boolean }) {
  const [list, setList] = useState<DashboardSummary[] | null>(null),
    [folders, setFolders] = useState<Folder[]>([]),
    [prefs, setPrefs] = useState<PreferencesView | null>(null),
    [templates, setTemplates] = useState<Template[]>([]),
    [error, setError] = useState(""),
    [note, setNote] = useState(""),
    [tab, setTab] = useState("dashboards"),
    [folder, setFolder] = useState<string>(""),
    [q, setQ] = useState(""),
    [creating, setCreating] = useState(false),
    [renaming, setRenaming] = useState<DashboardSummary | null>(null),
    [deleting, setDeleting] = useState<DashboardSummary | null>(null),
    [moving, setMoving] = useState<DashboardSummary | null>(null),
    [folderForm, setFolderForm] = useState<{
      folder?: Folder;
      parentId: string;
    } | null>(null),
    [folderDelete, setFolderDelete] = useState<Folder | null>(null),
    [folderPerms, setFolderPerms] = useState<Folder | null>(null);
  const load = () =>
    Promise.all([
      loadDashboards().then(setList),
      loadPreferences().then(setPrefs),
      loadFolders()
        .then(setFolders)
        .catch(() => setFolders([])),
    ]).catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    loadTemplates()
      .then(setTemplates)
      .catch(() => setTemplates([]));
  }, []);
  const run = (p: Promise<unknown>, done: string) =>
    p
      .then(() => {
        setNote(done);
        setError("");
        return load();
      })
      .catch((e) => setError(message(e)));
  const own = (list ?? []).filter((d) => d.owner === "user" && !d.folderId);
  const reorder = (from: number, to: number) => {
    if (to < 0 || to >= own.length) return;
    const next = [...own];
    const [d] = next.splice(from, 1);
    next.splice(to, 0, d);
    void run(
      api("/dashboards/order", "PUT", { ids: next.map((x) => x.id) }),
      `${d.name} moved`,
    );
  };

  const current = folders.find((f) => f.id === folder);
  const crumbs = useMemo(() => {
    const out: Folder[] = [];
    for (
      let c = current;
      c && out.length < 10;
      c = folders.find((f) => f.id === c!.parentId)
    )
      out.unshift(c);
    return out;
  }, [current, folders]);
  const searching = q.trim().length > 0;
  const words = q.trim().toLowerCase();
  const shown = (list ?? []).filter((d) =>
    searching
      ? (d.name + " " + d.description + " " + (d.tags ?? []).join(" "))
          .toLowerCase()
          .includes(words) ||
        (d.tags ?? []).some((t) => t.toLowerCase() === words)
      : folder === "__none"
        ? !d.folderId
        : (d.folderId ?? "") === (folder === "" ? "" : folder),
  );
  const subfolders = searching
    ? folders.filter((f) => f.title.toLowerCase().includes(words))
    : folder === "__none"
      ? []
      : folders.filter(
          (f) => (f.parentId ?? "") === (folder === "" ? "" : folder),
        );

  const tree = (parent: string, depth: number): ReactNode => {
    const kids = folders.filter((f) => (f.parentId ?? "") === parent);
    if (!kids.length) return null;
    return (
      <ul className={depth ? "dg-tree-sub" : "dg-tree"}>
        {kids.map((f) => (
          <li key={f.id}>
            <button
              type="button"
              aria-current={folder === f.id ? "page" : undefined}
              onClick={() => setFolder(f.id)}
            >
              {folder === f.id ? (
                <FolderOpen size={15} aria-hidden="true" />
              ) : (
                <FolderClosed size={15} aria-hidden="true" />
              )}{" "}
              {f.title}
              <small>{f.dashboards}</small>
            </button>
            {tree(f.id, depth + 1)}
          </li>
        ))}
      </ul>
    );
  };

  const dashboardActions = (d: DashboardSummary) => {
    const i = own.findIndex((x) => x.id === d.id);
    const canChange =
      !d.provisionedFrom &&
      (d.access === "admin" || d.access === "edit" || d.access === undefined);
    return [
      {
        label: "Open",
        onSelect: () => (location.hash = dashboardHash(d.slug)),
      },
      {
        label: "Make default",
        disabled: prefs?.defaultDashboardId === d.id || !prefs?.ownHome,
        onSelect: () =>
          void run(
            savePreferences({
              startPage: prefs?.startPage ?? "overview",
              defaultDashboardId: d.id,
            }),
            `${d.name} is your default dashboard`,
          ),
      },
      { label: "Rename", onSelect: () => setRenaming(d), disabled: !canChange },
      {
        label: "Move to folder…",
        onSelect: () => setMoving(d),
        disabled: !canChange,
      },
      {
        label: "Duplicate",
        onSelect: () =>
          void run(createDashboard({ from: d.id }), `${d.name} copied`),
      },
      ...(i >= 0
        ? [
            {
              label: "Move up",
              disabled: i === 0,
              onSelect: () => reorder(i, i - 1),
            },
            {
              label: "Move down",
              disabled: i === own.length - 1,
              onSelect: () => reorder(i, i + 1),
            },
          ]
        : []),
      {
        label: "Delete",
        danger: true,
        disabled:
          !!d.provisionedFrom ||
          (d.access !== undefined && d.access !== "admin"),
        onSelect: () => setDeleting(d),
      },
    ];
  };

  return (
    <div className="workspace-page">
      <ResourceHeader
        title="Manage Dashboards"
        meta={
          list
            ? `${list.length} ${list.length === 1 ? "dashboard" : "dashboards"} you can open`
            : "Loading"
        }
        actions={
          <>
            <a className="button" href="#dashboard/import">
              <ImportIcon size={16} aria-hidden="true" /> Import
            </a>
            <button
              type="button"
              onClick={() =>
                setFolderForm({
                  parentId: folder && folder !== "__none" ? folder : "",
                })
              }
            >
              <FolderPlus size={16} aria-hidden="true" /> New Folder
            </button>
            <button
              type="button"
              className="primary"
              onClick={() => setCreating(true)}
            >
              New Dashboard
            </button>
          </>
        }
      />
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <p className="sr-only" aria-live="polite">
        {note}
      </p>
      <Tabs
        label="Manage"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "dashboards", label: "Dashboards" },
          { id: "library", label: "Library Panels" },
          { id: "playlists", label: "Playlists" },
          ...(admin && pageServed(currentEdition(), "Overview")
            ? [{ id: "home", label: "Default for Everyone" }]
            : []),
        ]}
      >
        {tab === "dashboards" && (
          <div className="dg-manage">
            <nav className="dg-folders" aria-label="Folders">
              <ul className="dg-tree">
                <li>
                  <button
                    type="button"
                    aria-current={folder === "" ? "page" : undefined}
                    onClick={() => setFolder("")}
                  >
                    <FolderOpen size={15} aria-hidden="true" /> Top Level
                  </button>
                </li>
              </ul>
              {tree("", 0)}
            </nav>
            <div className="dg-manage-main">
              <div className="dg-manage-bar">
                {!searching && (
                  <Breadcrumbs
                    items={[
                      { label: "Dashboards", onClick: () => setFolder("") },
                      ...crumbs.map((c) => ({
                        label: c.title,
                        onClick: () => setFolder(c.id),
                      })),
                    ]}
                  />
                )}
                <label className="dg-search">
                  <Search size={15} aria-hidden="true" />
                  <span className="sr-only">
                    Search dashboards by name or tag
                  </span>
                  <input
                    type="search"
                    placeholder="Search names and tags"
                    value={q}
                    onChange={(e) => setQ(e.target.value)}
                  />
                </label>
                {current && !searching && (
                  <RowMenu
                    label={`Folder ${current.title}`}
                    actions={[
                      {
                        label: "Rename or Move Folder",
                        onSelect: () =>
                          setFolderForm({
                            folder: current,
                            parentId: current.parentId ?? "",
                          }),
                        disabled:
                          current.access !== "admin" ||
                          !!current.provisionedFrom,
                      },
                      {
                        label: "Permissions",
                        onSelect: () => setFolderPerms(current),
                        disabled: current.access !== "admin",
                      },
                      {
                        label: "New Folder Inside",
                        onSelect: () => setFolderForm({ parentId: current.id }),
                        disabled: current.access === "view",
                      },
                      {
                        label: "Delete Folder",
                        danger: true,
                        onSelect: () => setFolderDelete(current),
                        disabled:
                          current.access !== "admin" ||
                          !!current.provisionedFrom,
                      },
                    ]}
                  />
                )}
              </div>
              {current && !searching && (
                <p className="dg-note">
                  Your access: {current.access || "view"}
                  {current.provisionedFrom
                    ? ` · Provisioned from ${current.provisionedFrom}`
                    : ""}
                </p>
              )}
              <Panel
                title={
                  searching
                    ? `Results for “${q.trim()}”`
                    : current
                      ? current.title
                      : "Top Level"
                }
                meta={
                  !searching && !current
                    ? "Your own dashboards; only you can see them"
                    : undefined
                }
                flush
              >
                {!list ? (
                  <LoadingPlaceholder label="Loading…" inset />
                ) : shown.length === 0 && subfolders.length === 0 ? (
                  <p className="panel-note">
                    {searching ? "Nothing matches." : "This folder is empty."}
                  </p>
                ) : (
                  <div
                    className="table-scroll"
                    tabIndex={0}
                    aria-label="Dashboards and folders"
                  >
                    <table>
                      <thead>
                        <tr>
                          <th scope="col">Name</th>
                          <th scope="col">Tags</th>
                          <th scope="col">Widgets</th>
                          <th scope="col">Changed</th>
                          <th scope="col">
                            <span className="sr-only">Actions</span>
                          </th>
                        </tr>
                      </thead>
                      <tbody>
                        {subfolders.map((f) => (
                          <tr key={"f" + f.id}>
                            <th scope="row">
                              <button
                                type="button"
                                className="row-link text-button"
                                onClick={() => {
                                  setFolder(f.id);
                                  setQ("");
                                }}
                              >
                                <FolderClosed size={15} aria-hidden="true" />{" "}
                                {searching
                                  ? folderPath(folders, f.id)
                                  : f.title}
                              </button>
                              <small className="row-detail">
                                Folder · {f.dashboards} dashboards
                              </small>
                            </th>
                            <td />
                            <td />
                            <td>
                              <Ago at={f.updatedAt} />
                            </td>
                            <td />
                          </tr>
                        ))}
                        {shown.map((d) => (
                          <tr key={d.id}>
                            <th scope="row">
                              <a
                                className="row-link"
                                href={dashboardHash(d.slug || d.id)}
                              >
                                {d.name}
                              </a>
                              {prefs?.defaultDashboardId === d.id && (
                                <small className="row-detail">
                                  <Status tone="neutral">Default</Status>
                                </small>
                              )}
                              {searching && d.folderId && (
                                <small className="row-detail">
                                  In {folderPath(folders, d.folderId)}
                                </small>
                              )}
                              {d.description && (
                                <small className="row-detail">
                                  {d.description}
                                </small>
                              )}
                              {d.provisionedFrom && (
                                <small className="row-detail">
                                  Provisioned from {d.provisionedFrom}
                                </small>
                              )}
                            </th>
                            <td>
                              {(d.tags ?? []).map((t) => (
                                <button
                                  key={t}
                                  type="button"
                                  className="dg-tag"
                                  onClick={() => setQ(t)}
                                  aria-label={`Show dashboards tagged ${t}`}
                                >
                                  {t}
                                </button>
                              ))}
                            </td>
                            <td>{d.widgets}</td>
                            <td>
                              <Ago at={d.updatedAt} />
                            </td>
                            <td>
                              <RowMenu
                                label={d.name}
                                actions={dashboardActions(d)}
                              />
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </Panel>
            </div>
          </div>
        )}
        {tab === "library" && <Library folders={folders} />}
        {tab === "playlists" && <Playlists />}
        {tab === "home" && (
          <DefaultHomes dashboards={list ?? []} onSaved={() => void load()} />
        )}
      </Tabs>
      {/* A standalone app has no Overview: it always opens on its own home. */}
      {prefs && pageServed(currentEdition(), "Overview") && (
        <Panel title="After You Sign In">
          <fieldset className="dg-choices">
            <legend>Open this page first</legend>
            {!prefs.ownHome && (
              <small>
                An administrator chose the home page for everyone:{" "}
                {prefs.home?.name}.
              </small>
            )}
            {(["overview", "dashboard", "start"] as const).map((p) => (
              <label key={p}>
                <input
                  type="radio"
                  name="start-page"
                  checked={prefs.startPage === p}
                  disabled={!prefs.ownHome}
                  onChange={() => {
                    setPrefs({ ...prefs, startPage: p });
                    void run(
                      savePreferences({ ...prefs, startPage: p }),
                      p === "dashboard"
                        ? "WeManageIt now opens your default dashboard"
                        : p === "start"
                          ? "WeManageIt now opens the Start page"
                          : "WeManageIt now opens the Overview",
                    );
                  }}
                />
                {p === "overview"
                  ? "Overview"
                  : p === "start"
                    ? "Start page"
                    : "My default dashboard (or the first one)"}
              </label>
            ))}
          </fieldset>
        </Panel>
      )}
      {creating && (
        <CreateDialog
          templates={templates}
          folders={folders}
          folderId={folder && folder !== "__none" ? folder : ""}
          onClose={() => setCreating(false)}
          onCreated={(slug) => {
            setCreating(false);
            location.hash = dashboardHash(slug);
          }}
        />
      )}
      {renaming && (
        <RenameDialog
          dashboard={renaming}
          onClose={() => setRenaming(null)}
          onSaved={() => {
            setRenaming(null);
            void load();
          }}
        />
      )}
      {moving && (
        <MoveDialog
          dashboard={moving}
          folders={folders.filter(
            (f) => f.access === "edit" || f.access === "admin",
          )}
          allFolders={folders}
          onClose={() => setMoving(null)}
          onSaved={(where) => {
            setMoving(null);
            setNote(`${moving.name} moved to ${where}`);
            void load();
          }}
        />
      )}
      {folderForm && (
        <FolderDialog
          folder={folderForm.folder}
          parentId={folderForm.parentId}
          folders={folders}
          onClose={() => setFolderForm(null)}
          onSaved={(f) => {
            setFolderForm(null);
            setFolder(f.id);
            setNote(`Folder ${f.title} saved`);
            void load();
          }}
        />
      )}
      {folderDelete && (
        <Modal
          title={`Delete the Folder ${folderDelete.title}?`}
          onClose={() => setFolderDelete(null)}
        >
          <p>
            Only an empty folder can be deleted: move or delete its dashboards,
            folders and library panels first. Its permissions are deleted with
            it.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setFolderDelete(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="danger"
              onClick={() => {
                const f = folderDelete;
                setFolderDelete(null);
                setFolder(f.parentId ?? "");
                void run(deleteFolder(f.id), `Folder ${f.title} deleted`);
              }}
            >
              Delete Folder
            </button>
          </div>
        </Modal>
      )}
      {folderPerms && (
        <FolderPermissionsDialog
          folder={folderPerms}
          onClose={() => setFolderPerms(null)}
        />
      )}
      {deleting && (
        <Modal
          title={`Delete ${deleting.name}?`}
          onClose={() => setDeleting(null)}
        >
          <p>
            The dashboard and its widget settings, notes and bookmarks are
            deleted. The data the widgets showed is not affected.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setDeleting(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="danger"
              onClick={() => {
                const d = deleting;
                setDeleting(null);
                void run(
                  api("/dashboards/" + d.id, "DELETE"),
                  `${d.name} deleted`,
                );
              }}
            >
              Delete Dashboard
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

function FolderDialog({
  folder,
  parentId,
  folders,
  onClose,
  onSaved,
}: {
  folder?: Folder;
  parentId: string;
  folders: Folder[];
  onClose: () => void;
  onSaved: (f: Folder) => void;
}) {
  const [title, setTitle] = useState(folder?.title ?? ""),
    [parent, setParent] = useState(parentId),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  // A folder cannot move inside itself or its own folders.
  const below = (id: string): boolean => {
    for (
      let c = folders.find((f) => f.id === id);
      c;
      c = folders.find((f) => f.id === c!.parentId)
    )
      if (c.id === folder?.id) return true;
    return false;
  };
  const choices = folders.filter(
    (f) => (f.access === "edit" || f.access === "admin") && !below(f.id),
  );
  return (
    <Modal
      title={folder ? `Rename or Move ${folder.title}` : "New Folder"}
      onClose={onClose}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setBusy(true);
          (folder
            ? saveFolder({ ...folder, title: title.trim(), parentId: parent })
            : createFolder(title.trim(), parent)
          )
            .then(onSaved)
            .catch((err) => setError(message(err)))
            .finally(() => setBusy(false));
        }}
      >
        <Field label="Name">
          <input
            value={title}
            maxLength={80}
            required
            autoFocus
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <Field label="Inside" hint="Permissions of the folders above apply too">
          <select value={parent} onChange={(e) => setParent(e.target.value)}>
            <option value="">Top level</option>
            {choices.map((f) => (
              <option key={f.id} value={f.id}>
                {folderPath(folders, f.id)}
              </option>
            ))}
          </select>
        </Field>
        {error && <p className="inline-error">{error}</p>}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {folder ? "Save Folder" : "Create Folder"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function MoveDialog({
  dashboard,
  folders,
  allFolders,
  onClose,
  onSaved,
}: {
  dashboard: DashboardSummary;
  folders: Folder[];
  allFolders: Folder[];
  onClose: () => void;
  onSaved: (where: string) => void;
}) {
  const [to, setTo] = useState(dashboard.folderId ?? ""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <Modal title={`Move ${dashboard.name}`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setBusy(true);
          loadDashboard(dashboard.id)
            .then((d) =>
              saveDashboard(
                { ...d, folderId: to },
                to ? "Moved to a folder" : "Moved out of its folder",
              ),
            )
            .then(() =>
              onSaved(to ? folderPath(allFolders, to) : "the top level"),
            )
            .catch((err) => setError(message(err)))
            .finally(() => setBusy(false));
        }}
      >
        <Field
          helpDoc="dashboard"
          label="Folder"
          hint="The folder's permissions decide who else may open it"
        >
          <select value={to} onChange={(e) => setTo(e.target.value)}>
            <option value="">No folder (only you and admins)</option>
            {folders.map((f) => (
              <option key={f.id} value={f.id}>
                {folderPath(allFolders, f.id)}
              </option>
            ))}
          </select>
        </Field>
        {error && <p className="inline-error">{error}</p>}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            Move
          </button>
        </div>
      </form>
    </Modal>
  );
}

function FolderPermissionsDialog({
  folder,
  onClose,
}: {
  folder: Folder;
  onClose: () => void;
}) {
  const [perms, setPerms] = useState<FolderPermission[] | null>(null);
  const [users, setUsers] = useState<{ id: string; name: string }[]>([]);
  const [groups, setGroups] = useState<{ id: string; name: string }[]>([]);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  useEffect(() => {
    loadFolderPermissions(folder.id)
      .then((p) => setPerms(p.permissions))
      .catch((e) => setError(message(e)));
    api<{ id: string; username: string; displayName?: string }[]>("/users")
      .then((u) =>
        setUsers(
          u.map((x) => ({ id: x.id, name: x.displayName || x.username })),
        ),
      )
      .catch(() => setUsers([]));
    api<{ id: string; name: string }[]>("/iam/groups")
      .then((g) => setGroups(g.map((x) => ({ id: x.id, name: x.name }))))
      .catch(() => setGroups([]));
  }, [folder.id]);
  return (
    <Modal title={`Who May Use ${folder.title}`} onClose={onClose} wide>
      <HelpTip doc="dashboard" className="dg-note">
        Permissions apply to the dashboards and library panels in this folder
        and in the folders inside it. Sharing is for signed-in people only.
      </HelpTip>
      {error && <p className="inline-error">{error}</p>}
      <p role="status" className="dg-note">
        {note}
      </p>
      {perms && (
        <PermissionTable
          value={perms}
          users={users}
          groups={groups}
          provisioned={!!folder.provisionedFrom}
          onSave={(next) =>
            saveFolderPermissions(folder.id, next)
              .then((r) => {
                setPerms(r.permissions);
                setNote("Permissions saved.");
                setError("");
              })
              .catch((e) => setError(message(e)))
          }
        />
      )}
    </Modal>
  );
}

function Library({ folders }: { folders: Folder[] }) {
  const [list, setList] = useState<LibraryPanel[] | null>(null);
  const [usage, setUsage] = useState<
    Record<
      string,
      { count: number; dashboards: DashboardSummary[] } | { error: string }
    >
  >({});
  const [error, setError] = useState("");
  const [q, setQ] = useState("");
  const [deleting, setDeleting] = useState<LibraryPanel | null>(null);
  const load = () =>
    loadLibraryPanels()
      .then(setList)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, []);
  useEffect(() => {
    for (const p of list ?? [])
      if (!usage[p.uid])
        loadLibraryConnections(p.uid)
          .then((c) => setUsage((u) => ({ ...u, [p.uid]: c })))
          .catch((e) =>
            setUsage((u) => ({ ...u, [p.uid]: { error: message(e) } })),
          );
    // usage is filled once per panel.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [list]);
  const shown = (list ?? []).filter(
    (p) =>
      !q || (p.name + " " + p.type).toLowerCase().includes(q.toLowerCase()),
  );
  return (
    <div>
      <HelpTip doc="dashboard" className="dg-note">
        A library panel is kept once and shown on many dashboards; editing it
        changes it everywhere. Save a panel as a library panel from the panel
        editor.
      </HelpTip>
      {error && <p className="inline-error">{error}</p>}
      <label className="dg-search">
        <Search size={15} aria-hidden="true" />
        <span className="sr-only">Search library panels</span>
        <input
          type="search"
          placeholder="Search library panels"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
      </label>
      {!list ? (
        <LoadingPlaceholder label="Loading…" inset />
      ) : !shown.length ? (
        <p className="dg-note">
          {list.length
            ? "Nothing matches."
            : "There are no library panels yet."}
        </p>
      ) : (
        <div className="table-scroll" tabIndex={0} aria-label="Library panels">
          <table>
            <thead>
              <tr>
                <th scope="col">Library Panel</th>
                <th scope="col">Type</th>
                <th scope="col">Folder</th>
                <th scope="col">Used On</th>
                <th scope="col">Changed</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {shown.map((p) => {
                const u = usage[p.uid];
                return (
                  <tr key={p.uid}>
                    <th scope="row">{p.name}</th>
                    <td>{panelTypes[registryId(p.type)]?.name ?? p.type}</td>
                    <td>
                      {p.folderId
                        ? folderPath(folders, p.folderId) || "A folder"
                        : "None (only you)"}
                    </td>
                    <td>
                      {!u ? (
                        "…"
                      ) : "error" in u ? (
                        "Unknown"
                      ) : u.count === 0 ? (
                        "No dashboards"
                      ) : (
                        <details>
                          <summary>
                            {u.count}{" "}
                            {u.count === 1 ? "Dashboard" : "Dashboards"}
                          </summary>
                          <ul>
                            {u.dashboards.map((d) => (
                              <li key={d.id}>
                                <a href={dashboardHash(d.slug || d.id)}>
                                  {d.name}
                                </a>
                              </li>
                            ))}
                            {u.count > u.dashboards.length && (
                              <li>
                                {u.count - u.dashboards.length} you may not open
                              </li>
                            )}
                          </ul>
                        </details>
                      )}
                    </td>
                    <td>
                      <Ago at={p.updatedAt} />
                    </td>
                    <td>
                      <RowMenu
                        label={p.name}
                        actions={[
                          {
                            label: "Delete",
                            danger: true,
                            disabled:
                              !u ||
                              "error" in u ||
                              u.count > 0 ||
                              p.access === "view",
                            reason:
                              u && !("error" in u) && u.count > 0
                                ? "It is used on dashboards"
                                : undefined,
                            onSelect: () => setDeleting(p),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {deleting && (
        <Modal
          title={`Delete the Library Panel ${deleting.name}?`}
          onClose={() => setDeleting(null)}
        >
          <p>It is not used on any dashboard. Deleting it cannot be undone.</p>
          <div className="form-actions">
            <button type="button" onClick={() => setDeleting(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="danger"
              onClick={() => {
                const p = deleting;
                setDeleting(null);
                deleteLibraryPanel(p.uid)
                  .then(load)
                  .catch((e) => setError(message(e)));
              }}
            >
              Delete Library Panel
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}

function CreateDialog({
  templates,
  folders,
  folderId,
  onClose,
  onCreated,
}: {
  templates: Template[];
  folders: Folder[];
  folderId: string;
  onClose: () => void;
  onCreated: (slug: string) => void;
}) {
  const [name, setName] = useState(""),
    [template, setTemplate] = useState("blank"),
    [columns, setColumns] = useState<12 | 24>(12),
    [folder, setFolder] = useState(folderId),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const usable = folders.filter(
    (f) => f.access === "edit" || f.access === "admin",
  );
  return (
    <Modal title="New Dashboard" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setBusy(true);
          createDashboard({
            name: name.trim() || undefined,
            template,
            ...(template === "blank" && columns === 24 ? { columns } : {}),
            ...(folder ? { folderId: folder } : {}),
          })
            .then((d) => onCreated(d.slug))
            .catch((err) => setError(message(err)))
            .finally(() => setBusy(false));
        }}
      >
        <Field label="Name" hint="Empty uses the template's name">
          <input
            value={name}
            maxLength={60}
            autoFocus
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <fieldset className="dg-choices">
          <legend>Start from</legend>
          {templates.map((t) => (
            <label key={t.key}>
              <input
                type="radio"
                name="template"
                checked={template === t.key}
                onChange={() => setTemplate(t.key)}
              />
              <span>
                <strong>{t.name}</strong> · {t.description}
              </span>
            </label>
          ))}
        </fieldset>
        {template === "blank" && (
          <fieldset className="dg-choices">
            <legend>Grid width on wide screens</legend>
            <label>
              <input
                type="radio"
                name="columns"
                checked={columns === 12}
                onChange={() => setColumns(12)}
              />{" "}
              12 columns
            </label>
            <label>
              <input
                type="radio"
                name="columns"
                checked={columns === 24}
                onChange={() => setColumns(24)}
              />{" "}
              24 columns, like Grafana, for observability panels
            </label>
          </fieldset>
        )}
        {usable.length > 0 && (
          <Field label="Folder">
            <select value={folder} onChange={(e) => setFolder(e.target.value)}>
              <option value="">No folder (only you)</option>
              {usable.map((f) => (
                <option key={f.id} value={f.id}>
                  {folderPath(folders, f.id)}
                </option>
              ))}
            </select>
          </Field>
        )}
        {error && <p className="inline-error">{error}</p>}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Creating…" : "Create Dashboard"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function RenameDialog({
  dashboard,
  onClose,
  onSaved,
}: {
  dashboard: DashboardSummary;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(dashboard.name),
    [description, setDescription] = useState(dashboard.description),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <Modal title={`Rename ${dashboard.name}`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setBusy(true);
          loadDashboard(dashboard.id)
            .then((d) => saveDashboard({ ...d, name, description }))
            .then(onSaved)
            .catch((err) => setError(message(err)))
            .finally(() => setBusy(false));
        }}
      >
        <Field label="Name">
          <input
            value={name}
            maxLength={60}
            required
            autoFocus
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Description">
          <input
            value={description}
            maxLength={240}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        {error && <p className="inline-error">{error}</p>}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}
