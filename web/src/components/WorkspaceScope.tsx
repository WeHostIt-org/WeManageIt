// A workspace's own tab of a page that lives elsewhere (areaCopies) opens on
// what belongs to that workspace, and can show every workspace's.
import { areaTitle, areaById, type WorkspaceArea } from "../lib/workspaces";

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
