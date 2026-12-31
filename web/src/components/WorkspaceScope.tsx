// A workspace's own tab of a page that lives elsewhere (areaCopies) opens on
// what belongs to that workspace, and can show every workspace's.
import { useEffect, useId, useState } from "react";
import {
  areaById,
  copiedIn,
  workspaceAreas,
  type Page,
  areaIds,
  areaOfHash,
  areaTitle,
  withWorkspace,
  type WorkspaceArea,
} from "../lib/workspaces";
import { routeEvent } from "../lib/workroute";
import { Empty } from "./ui";

/** useWorkspace is the workspace a page's list is narrowed to, as its
 * address says (#Incidents?workspace=status). area is the workspace whose
 * own tab the page is; address finds the page's own addresses. */
export function useWorkspace(area: WorkspaceArea | undefined, address: RegExp) {
  const [named, setNamed] = useState(() => areaOfHash(location.hash)),
    [only, setOnly] = useState(named);
  useEffect(() => {
    const follow = () => {
      if (!address.test(location.hash)) return;
      const next = areaOfHash(location.hash);
      setNamed(next);
      setOnly(next);
    };
    const events = ["hashchange", "popstate", routeEvent];
    for (const e of events) window.addEventListener(e, follow);
    return () => {
      for (const e of events) window.removeEventListener(e, follow);
    };
  }, []);
  // The workspace an address named comes before the one it is read in.
  const own = named ?? area;
  return {
    own,
    /** The id to list, or "" for every workspace. */
    id: only ? areaIds[only] : "",
    /** Whether a workspace's own tab shows every workspace. */
    all: !!own && !only,
    show(all: boolean) {
      const next = all ? undefined : own;
      setOnly(next);
      history.replaceState(
        null,
        "",
        withWorkspace(location.hash, next && areaIds[next]),
      );
    },
  };
}
export type WorkspaceView = ReturnType<typeof useWorkspace>;

/** NoneInWorkspace is the empty list of one workspace. */
export function NoneInWorkspace({
  of,
  view,
  children,
}: {
  /** What the page lists, such as "Incidents". */
  of: string;
  view: WorkspaceView;
  children: React.ReactNode;
}) {
  return (
    <Empty
      title={`No ${of} in ${areaTitle(view.own!)}`}
      action={
        <button type="button" onClick={() => view.show(true)}>
          Show All Workspaces
        </button>
      }
    >
      {children}
    </Empty>
  );
}

/** WorkspaceScope chooses between the workspace and all of them. counts are
 * how many each lists, when the page knows. */
export function WorkspaceScope({
  area,
  all,
  counts,
  onChange,
}: {
  area: WorkspaceArea;
  all: boolean;
  counts?: [number, number];
  onChange: (all: boolean) => void;
}) {
  return (
    <div className="workspace-scope" role="group" aria-label="Workspaces shown">
      {[false, true].map((every) => (
        <button
          key={String(every)}
          type="button"
          aria-pressed={all === every}
          onClick={() => all !== every && onChange(every)}
        >
          {every ? "All Workspaces" : areaTitle(area)}
          {counts && (
            <span className="workspace-scope-count">
              {counts[every ? 1 : 0].toLocaleString()}
            </span>
          )}
        </button>
      ))}
    </div>
  );
}

/** WorkspaceCell names the workspace a row belongs to. */
export function WorkspaceCell({ id }: { id?: string }) {
  return (
    <td>
      {id ? areaTitle(areaById(id)) : <span className="muted">None</span>}
    </td>
  );
}

/** WorkspaceNames names every workspace a row belongs to. */
export function WorkspaceNames({ ids }: { ids?: readonly string[] }) {
  return (
    <td>
      {ids?.length ? (
        ids.map((id) => areaTitle(areaById(id))).join(", ")
      ) : (
        <span className="muted">None</span>
      )}
    </td>
  );
}

/** WorkspacesField chooses the workspaces that list something in their own
 * tab of a page: those with one, and any already chosen. */
export function WorkspacesField({
  page,
  value,
  onChange,
  children,
}: {
  page: Page;
  value: readonly string[];
  onChange: (ids: string[]) => void;
  /** What choosing one does. */
  children: React.ReactNode;
}) {
  const hint = useId();
  return (
    <fieldset className="workspaces-field" aria-describedby={hint}>
      <legend>Also Show In</legend>
      <div>
        {workspaceAreas
          .filter((a) => copiedIn(a, page) || value.includes(areaIds[a]))
          .map((a) => (
            <label key={a} className="check">
              <input
                type="checkbox"
                checked={value.includes(areaIds[a])}
                onChange={(e) =>
                  onChange(
                    e.target.checked
                      ? [...value, areaIds[a]]
                      : value.filter((id) => id !== areaIds[a]),
                  )
                }
              />
              {areaTitle(a)}
            </label>
          ))}
      </div>
      <p id={hint} className="muted">
        {children}
      </p>
    </fieldset>
  );
}
