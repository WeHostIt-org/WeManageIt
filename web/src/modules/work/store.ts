// The projects a person may browse, as the sidebar and the project pages
// share them: starring one anywhere shows everywhere at once.
import { workHash } from "../../lib/workroute";
import { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { useLive } from "../../lib/live";
import { routeEvent } from "../../lib/workroute";
import { setWorkday, type Mark, type Project, type Workday } from "./model";

export const projectsEvent = "wmi-work-projects";

/** projectsChanged asks every list of projects on screen to load again. */
export const projectsChanged = () =>
  window.dispatchEvent(new Event(projectsEvent));

export async function starProject(key: string, on: boolean) {
  await api(
    `/work/projects/${encodeURIComponent(key)}/star`,
    on ? "POST" : "DELETE",
  );
  projectsChanged();
}

/** useWorkProjects is the list, loaded again when a project changes; null
 * until it answers. */
export function useWorkProjects() {
  const [projects, setProjects] = useState<Project[] | null>(null);
  const load = () =>
    api<Project[]>("/work/projects")
      .then(setProjects)
      .catch(() => {});
  useEffect(() => {
    void load();
    window.addEventListener(projectsEvent, load);
    return () => window.removeEventListener(projectsEvent, load);
  }, []);
  useLive(["api:/work/projects"], load);
  return projects;
}

export const marksEvent = "wmi-work-marks";

const markPath = (kind: Mark["kind"], id: string) =>
  `/work/marks/${kind}/${encodeURIComponent(id)}`;

export async function starItem(kind: Mark["kind"], id: string, on: boolean) {
  await api(markPath(kind, id) + "/star", on ? "POST" : "DELETE");
  window.dispatchEvent(new Event(marksEvent));
}

/** useVisit records that the person opened an item, for Your Work. */
export function useVisit(kind: Mark["kind"], id: string | undefined) {
  useEffect(() => {
    if (id) void api(markPath(kind, id) + "/visit", "POST").catch(() => {});
  }, [kind, id]);
}

// One list for the page: stars drawn side by side share one request.
let markList: Mark[] = [];
let marksLoading: Promise<void> | null = null;
const loadMarks = () =>
  (marksLoading ??= api<Mark[]>("/work/marks")
    .then((m) => {
      markList = m;
    })
    .catch(() => {})
    .finally(() => {
      marksLoading = null;
    }));

/** markHash is where a starred board, filter or dashboard opens. */
export const markHash = (m: Mark) =>
  m.kind === "board"
    ? workHash(m.projectKey, "board", { board: m.id })
    : `#Work ${m.kind}s?${m.kind}=${encodeURIComponent(m.id)}`;

/** useMarks is the boards, filters and dashboards the person starred or
 * opened, loaded again when they star one. */
export function useMarks() {
  const [marks, setMarks] = useState(markList);
  useEffect(() => {
    const load = () => void loadMarks().then(() => setMarks(markList));
    load();
    window.addEventListener(marksEvent, load);
    return () => window.removeEventListener(marksEvent, load);
  }, []);
  return marks;
}

/** Preferences are how the person likes Work: their list columns, the view
 * and whether single-key shortcuts work. */
export type Preferences = {
  columns: string[];
  view: "list" | "split";
  /** How an issue chosen on a project's page opens: beside it or over it. */
  issueOpens?: "panel" | "popup";
  shortcuts: boolean;
  /** The details shown first on an issue: a field's name, or a custom
   * field's ID. */
  pinnedFields?: string[];
  /** The tenant's working day and week; read-only here. */
  workday?: Workday;
};
const preferencesEvent = "wmi-work-preferences";
let preferences: Preferences = {
  columns: ["status", "priority", "assignee", "updated"],
  view: "list",
  shortcuts: true,
};
let preferencesRead = false;

const preferencesAre = (p: Preferences) => {
  preferences = p;
  if (p.workday) setWorkday(p.workday);
  window.dispatchEvent(new Event(preferencesEvent));
};

export function usePreferences() {
  const [p, setP] = useState(preferences);
  useEffect(() => {
    const changed = () => setP(preferences);
    window.addEventListener(preferencesEvent, changed);
    changed();
    if (!preferencesRead) {
      preferencesRead = true;
      api<Preferences>("/work/preferences")
        .then(preferencesAre)
        .catch(() => {
          preferencesRead = false;
        });
    }
    return () => window.removeEventListener(preferencesEvent, changed);
  }, []);
  return p;
}

export async function savePreferences(p: Preferences) {
  preferencesAre(await api<Preferences>("/work/preferences", "PUT", p));
}

/** useWorkHash is the address's fragment, read again when it changes. A
 * page rewriting its own query with replaceState changes nothing here. */
export function useWorkHash() {
  const [, tick] = useState(0);
  useEffect(() => {
    const changed = () => tick((n) => n + 1);
    window.addEventListener("hashchange", changed);
    window.addEventListener("popstate", changed);
    window.addEventListener(routeEvent, changed);
    return () => {
      window.removeEventListener("hashchange", changed);
      window.removeEventListener("popstate", changed);
      window.removeEventListener(routeEvent, changed);
    };
  }, []);
  return location.hash;
}

/** useKeptList is a list that this browser remembers, empty until something
 * is added. */
export function useKeptList(key: string) {
  const [list, setList] = useState<string[]>(() => {
    try {
      const kept: unknown = JSON.parse(localStorage.getItem(key) ?? "[]");
      return Array.isArray(kept)
        ? kept.filter((x): x is string => typeof x === "string")
        : [];
    } catch {
      return [];
    }
  });
  return [
    list,
    (next: string[]) => {
      setList(next);
      try {
        localStorage.setItem(key, JSON.stringify(next));
      } catch {
        /* Storage can be unavailable; the choice lasts while this is open. */
      }
    },
  ] as const;
}

/** useKept is a yes or no that this browser remembers, no until chosen. */
export function useKept(key: string) {
  const [on, setOn] = useState(() => {
    try {
      return localStorage.getItem(key) === "true";
    } catch {
      return false;
    }
  });
  return [
    on,
    (next: boolean) => {
      setOn(next);
      try {
        localStorage.setItem(key, String(next));
      } catch {
        /* Storage can be unavailable; the choice lasts while this is open. */
      }
    },
  ] as const;
}
