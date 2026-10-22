import { useEffect, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import type { Layouts, Limits } from "../../components/grid/layout";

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
> & { widgets: number };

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
  startPage: "overview" | "dashboard";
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
  api<Preferences>("/dashboards/preferences");
export const savePreferences = (p: Preferences) =>
  api<Preferences>("/dashboards/preferences", "PUT", p);

export const saveDashboard = (d: Dashboard) =>
  api<Dashboard>("/dashboards/" + d.id, "PUT", {
    name: d.name,
    description: d.description,
    look: d.look,
    widgets: d.widgets,
    layouts: d.layouts,
    locked: d.locked,
    compact: d.compact,
    version: d.version,
  });

export const createDashboard = (input: {
  name?: string;
  description?: string;
  template?: string;
  from?: string;
}) => api<Dashboard>("/dashboards", "POST", input);

// limitsOf gives each widget its smallest size, from the catalog.
export function limitsOf(widgets: Widget[], catalog: Catalog | null): Limits {
  const out: Limits = {};
  for (const w of widgets) {
    const s = catalog?.widgets.find((x) => x.type === w.type);
    out[w.id] = { minW: s?.minW ?? 1, minH: s?.minH ?? 1 };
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

export const dashboardHash = (slug: string) =>
  "#dashboard/" + encodeURIComponent(slug);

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
    const timer = setInterval(load, Math.max(5, refreshSeconds) * 1000);
    const visible = () => document.visibilityState === "visible" && load();
    document.addEventListener("visibilitychange", visible);
    return () => {
      alive = false;
      clearInterval(timer);
      document.removeEventListener("visibilitychange", visible);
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
