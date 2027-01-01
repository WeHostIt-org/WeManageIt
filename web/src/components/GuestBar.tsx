// The bar over a page that is open in another workspace than its own: the
// way back, and the way to its workspace for those who want to go there.
import { ArrowUpRight } from "lucide-react";
import type { From } from "../lib/place";
import { areaTitle, type WorkspaceArea } from "../lib/workspaces";
import { Breadcrumbs } from "./workspace";

export function GuestBar({
  title,
  from,
  home,
  onBack,
  onMove,
}: {
  title: string;
  /** Where the person opened it from, if the app saw that. */
  from?: From | null;
  home: WorkspaceArea;
  onBack: (hash: string) => void;
  /** Left out for someone who does not see that workspace. */
  onMove?: (home: WorkspaceArea) => void;
}) {
  return (
    <div className="guest-bar">
      {from && (
        <Breadcrumbs
          items={[
            { label: from.title, onClick: () => onBack(from.hash) },
            { label: title },
          ]}
        />
      )}
      {onMove && (
        <button type="button" onClick={() => onMove(home)}>
          <ArrowUpRight size={16} aria-hidden="true" />
          Open in {areaTitle(home)}
        </button>
      )}
    </div>
  );
}
