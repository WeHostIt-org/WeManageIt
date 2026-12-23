// The projects a person may browse, as the sidebar and the project pages
// share them: starring one anywhere shows everywhere at once.
import { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { useLive } from "../../lib/live";
import { routeEvent } from "../../lib/workroute";
import type { Project } from "./model";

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
