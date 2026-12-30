import { useEffect, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import type { Layouts, Limits } from "../../components/grid/layout";
import { poll } from "../../lib/poll";

export type Widget = {
  id: string;
  type: string;
  title?: string;
  config?: Record<string, unknown>;
  style?: Record<string, unknown>;
};

export type Dashboard = {
  id: string;
  name: string;
  slug: string;
  description: string;
  owner: string;
  look: Record<string, unknown>;
  widgets: Widget[];
  layouts: Layouts;
  locked: boolean;
  compact: boolean;
  template: string;
  position: number;
  version: number;
  canEdit: boolean;
  updatedAt: string;
  // Observability additions (the dashboards module's version 2).
  uid?: string;
  ownerId?: string;
  folderId?: string;
  columns?: 12 | 24;
  time?: TimeSettings;
  variables?: Variable[];
  annotations?: AnnotationQuery[];
  links?: DashboardLink[];
  tags?: string[];
  provenance?: Record<string, unknown> | null;
  provisionedFrom?: string;
  keepColours?: boolean;
  access?: "view" | "edit" | "admin" | "";
};

// TimeSettings are a dashboard's time options, in Grafana's names.
export type TimeSettings = {
  from?: string;
  to?: string;
  timezone?: string;
  refresh?: string;
  hidePicker?: boolean;
  weekStart?: string;
  refreshIntervals?: string[];
  fiscalYearStartMonth?: number;
  nowDelay?: string;
  // The dashboard's own quick ranges, shown beside the time picker.
  quickRanges?: QuickRange[];
};

export type QuickRange = { display: string; from: string; to: string };

export type VariableOption = {
  text: string;
  value: string;
  selected?: boolean;
};

// Variable is a dashboard variable in Grafana's shape.
export type Variable = {
  type:
    | "query"
    | "custom"
    | "constant"
    | "textbox"
    | "interval"
    | "datasource"
    | "adhoc";
  name: string;
  label?: string;
  description?: string;
  // 0 shows label and value, 1 hides the label, 2 hides the variable.
  hide?: number;
  query?: unknown;
  definition?: string;
  datasource?: { uid?: string; type?: string } | string | null;
  current?: { text?: string | string[]; value?: string | string[] };
  options?: VariableOption[];
  multi?: boolean;
  includeAll?: boolean;
  allValue?: string | null;
  regex?: string;
  // 0 none, 1 alphabetical, 2 alphabetical desc, 3 numerical, 4 numerical desc
  sort?: number;
  // 1 on load, 2 on time range change.
  refresh?: number;
  auto?: boolean;
  auto_count?: number;
  auto_min?: string;
  // Ad hoc variables keep their filters here.
  filters?: AdHocFilter[];
};

export type AdHocFilter = { key: string; operator: string; value: string };

// AnnotationQuery is one of a dashboard's annotation sources.
export type AnnotationQuery = {
  name: string;
  enable?: boolean;
  hide?: boolean;
  iconColor?: string;
  datasource?: { uid?: string; type?: string } | null;
  builtIn?: number;
  expr?: string;
  query?: string;
  target?: Record<string, unknown>;
  tags?: string[];
  // Grafana: every tag must match unless matchAny; limit caps the count.
  matchAny?: boolean;
  limit?: number;
  // Which panels show this query's annotations (Grafana's filter).
  filter?: { exclude?: boolean; ids?: (string | number)[] };
  titleFormat?: string;
  textFormat?: string;
  [key: string]: unknown;
};

export type DashboardLink = {
  title: string;
  type?: "link" | "dashboards";
  url?: string;
  tooltip?: string;
  icon?: string;
  tags?: string[];
  asDropdown?: boolean;
  targetBlank?: boolean;
  includeVars?: boolean;
  keepTime?: boolean;
};

export type DashboardSummary = Pick<
  Dashboard,
  | "id"
  | "name"
  | "slug"
  | "description"
  | "owner"
  | "position"
  | "version"
  | "updatedAt"
> & {
  widgets: number;
  uid?: string;
  folderId?: string;
  tags?: string[];
  columns?: number;
  access?: string;
  ownerId?: string;
  provisionedFrom?: string;
};

export type Folder = {
  id: string;
  uid: string;
  parentId: string;
  title: string;
  owner: string;
  ownerId: string;
  provisionedFrom?: string;
  access: "view" | "edit" | "admin" | "";
  dashboards: number;
  version: number;
  createdAt: string;
  updatedAt: string;
};

export type FolderPermission = {
  principalKind: "user" | "group";
  principalId: string;
  level: "view" | "edit" | "admin";
  name?: string;
};

export type LibraryPanel = {
  uid: string;
  folderId: string;
  name: string;
  type: string;
  model: Record<string, unknown>;
  version: number;
  createdBy: string;
  updatedBy: string;
  updatedAt: string;
  access: string;
};

export type DashboardVersion = {
  version: number;
  message: string;
  createdBy: string;
  createdByName: string;
  createdAt: string;
  data?: Record<string, unknown>;
};

export type Spec = {
  type: string;
  category: string;
  name: string;
  description: string;
  minW: number;
  minH: number;
  w: number;
  h: number;
  role: string;
  container?: boolean;
};

export type Catalog = { categories: string[]; widgets: Spec[] };

export type Template = {
  key: string;
  name: string;
  description: string;
  widgets: Widget[];
  layouts: Layouts;
};

export type Preferences = {
  defaultDashboardId: string;
  startPage: "overview" | "dashboard" | "start";
};

/** PreferencesView adds the home page an administrator chose for the person,
 * if any, and whether they may have one of their own. */
export type PreferencesView = Preferences & {
  home?: { dashboardId: string; name: string };
  ownHome: boolean;
};

export type HomeSettings = {
  /** The dashboard for everyone; empty leaves the start page as it is. */
  everyone: string;
  everyoneName?: string;
  groups: {
    groupId: string;
    group?: string;
    dashboardId: string;
    dashboard?: string;
    members?: number;
  }[];
  ownPages: boolean;
};

// A read one or more widgets use, made by Core as the viewer.
export type Result = { status: number; data?: unknown; error?: string };
export type Data = {
  keys: Record<string, Result>;
  widgets: Record<string, string[]>;
  at: string;
};

export const loadDashboards = () => api<DashboardSummary[]>("/dashboards");
export const loadDashboard = (ref: string) =>
  api<Dashboard>("/dashboards/" + encodeURIComponent(ref));
export const loadCatalog = () => api<Catalog>("/dashboards/widgets");
export const loadTemplates = () => api<Template[]>("/dashboards/templates");
export const loadPreferences = () =>
  api<PreferencesView>("/dashboards/preferences");
export const savePreferences = (p: Preferences) =>
  api<Preferences>("/dashboards/preferences", "PUT", {
    defaultDashboardId: p.defaultDashboardId,
    startPage: p.startPage,
  });
export const loadHomes = () => api<HomeSettings>("/dashboards/home");
export const saveHomes = (h: HomeSettings) =>
  api<HomeSettings>("/dashboards/home", "PUT", {
    everyone: h.everyone,
    groups: h.groups.map(({ groupId, dashboardId }) => ({
      groupId,
      dashboardId,
    })),
    ownPages: h.ownPages,
  });
/** resetDashboard puts one of the caller's dashboards back to the default
 * home page, as a new version. */
export const resetDashboard = (id: string) =>
  api<Dashboard>("/dashboards/" + id + "/reset", "POST");

// saveDashboard saves a dashboard, with its observability settings when
// it has them (left out, the server keeps what it saved).
export const saveDashboard = (d: Dashboard, msg = "") =>
  api<Dashboard>("/dashboards/" + d.id, "PUT", {
    name: d.name,
    description: d.description,
    look: d.look,
    widgets: d.widgets,
    layouts: d.layouts,
    locked: d.locked,
    compact: d.compact,
    version: d.version,
    ...(d.uid ? { uid: d.uid } : {}),
    ...(d.folderId !== undefined ? { folderId: d.folderId } : {}),
    ...(d.columns ? { columns: d.columns } : {}),
    ...(d.time ? { time: d.time } : {}),
    ...(d.variables ? { variables: d.variables } : {}),
    ...(d.annotations ? { annotations: d.annotations } : {}),
    ...(d.links ? { links: d.links } : {}),
    ...(d.tags ? { tags: d.tags } : {}),
    ...(d.keepColours !== undefined ? { keepColours: d.keepColours } : {}),
    ...(msg ? { message: msg } : {}),
  });

export const createDashboard = (input: {
  name?: string;
  description?: string;
  template?: string;
  from?: string;
  columns?: 12 | 24;
  folderId?: string;
}) => api<Dashboard>("/dashboards", "POST", input);

// Folders, library panels, versions and import.
export const loadFolders = () => api<Folder[]>("/dashboard-folders");
export const createFolder = (title: string, parentId = "") =>
  api<Folder>("/dashboard-folders", "POST", { title, parentId });
export const saveFolder = (f: Folder) =>
  api<Folder>("/dashboard-folders/" + f.id, "PUT", {
    title: f.title,
    parentId: f.parentId,
    version: f.version,
  });
export const deleteFolder = (id: string) =>
  api("/dashboard-folders/" + id, "DELETE");
export const loadFolderPermissions = (id: string) =>
  api<{ permissions: FolderPermission[] }>(
    `/dashboard-folders/${id}/permissions`,
  );
export const saveFolderPermissions = (id: string, p: FolderPermission[]) =>
  api<{ permissions: FolderPermission[] }>(
    `/dashboard-folders/${id}/permissions`,
    "PUT",
    { permissions: p },
  );
export const loadLibraryPanels = () =>
  api<LibraryPanel[]>("/dashboard-library-panels");
export const loadLibraryPanel = (uid: string) =>
  api<LibraryPanel>("/dashboard-library-panels/" + encodeURIComponent(uid));
export const createLibraryPanel = (p: {
  name: string;
  type: string;
  model: Record<string, unknown>;
  folderId?: string;
}) => api<LibraryPanel>("/dashboard-library-panels", "POST", p);
export const saveLibraryPanel = (p: LibraryPanel) =>
  api<LibraryPanel>(
    "/dashboard-library-panels/" + encodeURIComponent(p.uid),
    "PUT",
    {
      name: p.name,
      type: p.type,
      model: p.model,
      folderId: p.folderId,
      version: p.version,
    },
  );
export const deleteLibraryPanel = (uid: string) =>
  api("/dashboard-library-panels/" + encodeURIComponent(uid), "DELETE");
export const loadLibraryConnections = (uid: string) =>
  api<{ count: number; dashboards: DashboardSummary[] }>(
    `/dashboard-library-panels/${encodeURIComponent(uid)}/connections`,
  );
export const loadVersions = (id: string) =>
  api<DashboardVersion[]>(`/dashboards/${id}/versions`);
export const loadVersion = (id: string, v: number) =>
  api<DashboardVersion>(`/dashboards/${id}/versions/${v}`);
export const restoreVersion = (id: string, v: number) =>
  api<Dashboard>(`/dashboards/${id}/versions/${v}/restore`, "POST");

// isConflict says whether a save failed because the dashboard changed
// elsewhere (409).
export const isConflict = (text: string) =>
  /changed in another window/i.test(text);

// limitsOf gives each widget its smallest size, from the catalog. On a
// 24-column dashboard other widgets keep their width (twice the columns),
// and panels may be as narrow as Grafana's.
export function limitsOf(
  widgets: Widget[],
  catalog: Catalog | null,
  columns = 12,
): Limits {
  const out: Limits = {};
  for (const w of widgets) {
    const s = catalog?.widgets.find((x) => x.type === w.type);
    const minW = s?.minW ?? 1;
    out[w.id] = {
      minW: columns === 24 && !w.type.startsWith("obs.") ? minW * 2 : minW,
      minH: s?.minH ?? 1,
    };
  }
  return out;
}

// newID makes a widget ID that is not yet on the dashboard.
export function newID(type: string, taken: string[]) {
  const base = type.replace(/[^a-z0-9]+/gi, "-").slice(0, 30);
  for (let i = 1; ; i++) {
    const id = i === 1 ? base : `${base}-${i}`;
    if (!taken.includes(id)) return id;
  }
}

// dashboardFromLocation reads #dashboard/<slug>.
export function dashboardFromLocation(): string {
  if (!location.hash.startsWith("#dashboard/")) return "";
  try {
    return decodeURIComponent(
      location.hash.slice("#dashboard/".length).split("?")[0],
    );
  } catch {
    return "";
  }
}

export const dashboardHash = (slug: string, params?: URLSearchParams) =>
  "#dashboard/" +
  encodeURIComponent(slug) +
  (params && [...params.keys()].length ? "?" + params.toString() : "");

// hashParams reads the query after #dashboard/<slug>?: from, to,
// timezone, refresh, var-<name> (repeatable), viewPanel, editPanel.
export function hashParams(): URLSearchParams {
  const i = location.hash.indexOf("?");
  return new URLSearchParams(i < 0 ? "" : location.hash.slice(i + 1));
}

// setHashParams rewrites the query part of the link without a new
// history entry.
export function setHashParams(p: URLSearchParams) {
  const base = location.hash.split("?")[0];
  const q = p.toString();
  const next = base + (q ? "?" + q : "");
  if (next !== location.hash) history.replaceState(null, "", next);
}

// useData reads a dashboard's widget data when it opens, then again every
// refresh seconds while the page is visible. version reloads it after
// the dashboard is saved.
export function useData(
  id: string | undefined,
  version: number,
  refreshSeconds: number,
) {
  const [data, setData] = useState<Data | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false),
    [tick, setTick] = useState(0);
  const seq = useRef(0);
  useEffect(() => {
    setData(null);
  }, [id]);
  useEffect(() => {
    if (!id) return;
    let alive = true;
    const load = () => {
      if (document.visibilityState !== "visible") return;
      const mine = ++seq.current;
      setLoading(true);
      api<Data>(`/dashboards/${id}/data`)
        .then((d) => {
          if (alive && mine === seq.current) {
            setData(d);
            setError("");
          }
        })
        .catch((e) => alive && setError(message(e)))
        .finally(() => alive && setLoading(false));
    };
    load();
    // Rests while the tab is hidden and reads once when it is shown.
    const stopTimer = poll(load, Math.max(5, refreshSeconds) * 1000);
    return () => {
      alive = false;
      stopTimer();
    };
  }, [id, version, refreshSeconds, tick]);
  return { data, error, loading, setData, reload: () => setTick((t) => t + 1) };
}

// preview reads one widget's data before it is saved.
export const preview = (w: Widget) =>
  api<Data>(
    "/dashboards/data?" +
      new URLSearchParams({
        type: w.type,
        config: JSON.stringify(w.config ?? {}),
      }),
  );
