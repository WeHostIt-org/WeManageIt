import { LoadingPlaceholder } from "../../../components/Skeleton";
import { useEffect, useState } from "react";
import { RotateCcw } from "lucide-react";
import { api, message } from "../../../lib/api";
import { Badge, Modal, TableWrap } from "../../../components/ui";
import { useLive } from "../../../lib/live";
import { formatDateTime } from "../../../lib/datetime";
import { HelpTip } from "../../../components/HelpTip";

type Version = {
  version: number;
  kind: string;
  savedBy: string;
  savedAt: string;
  note: string;
};

// FlowVersions lists a Flow's saved versions. Restoring one saves it as
// the next version, so nothing is lost and a restore can be undone too.
export function FlowVersions({
  flowId,
  version,
  dirty,
  onRestored,
  onCompare,
  onError,
  canRestore = true,
}: {
  flowId: string;
  version: number;
  dirty: boolean;
  onRestored: (f: { version: number }) => void;
  // onCompare opens the diff of a version with the current one.
  onCompare?: (version: number) => void;
  onError: (e: string) => void;
  canRestore?: boolean;
}) {
  const [list, setList] = useState<Version[] | null>(null);
  const [confirm, setConfirm] = useState<Version | null>(null);
  const load = () =>
    api<Version[]>(`/flows/${flowId}/versions`)
      .then(setList)
      .catch((e) => onError(message(e)));
  useEffect(() => {
    void load();
  }, [flowId, version]);
  useLive(["api:/flows"], load);
  if (!list) return <LoadingPlaceholder label="Loading versions…" />;
  return (
    <section aria-label="Versions">
      <HelpTip doc="flows.builder" className="muted small">
        Every save keeps a version. Restoring one saves it again as the newest
        version.
      </HelpTip>
      <TableWrap>
        <table aria-label="Flow versions">
          <thead>
            <tr>
              <th>Version</th>
              <th>Kind</th>
              <th>Saved</th>
              <th>By</th>
              <th>Note</th>
              <th aria-label="Actions" />
            </tr>
          </thead>
          <tbody>
            {list.map((v) => (
              <tr key={v.version}>
                <td>
                  {v.version}{" "}
                  {v.version === version && <Badge tone="good">current</Badge>}
                </td>
                <td>{v.kind === "graph" ? "Builder" : "Outline"}</td>
                <td>{formatDateTime(v.savedAt)}</td>
                <td>{v.savedBy}</td>
                <td>{v.note}</td>
                <td className="bn-version-actions">
                  {v.version !== version && onCompare && (
                    <button
                      type="button"
                      className="link-button"
                      onClick={() => onCompare(v.version)}
                    >
                      Compare
                    </button>
                  )}
                  {canRestore && v.version !== version && (
                    <button
                      type="button"
                      className="link-button"
                      onClick={() => setConfirm(v)}
                    >
                      Restore
                    </button>
                  )}
                </td>
              </tr>
            ))}
            {list.length === 0 && (
              <tr>
                <td colSpan={6} className="muted">
                  No versions kept yet.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </TableWrap>
      {confirm && (
        <Modal
          title={`Restore Version ${confirm.version}`}
          onClose={() => setConfirm(null)}
        >
          <p>
            Saves version {confirm.version} as version {version + 1}. Version{" "}
            {version} stays in this list.
            {dirty && " Your unsaved changes in the editor are discarded."}
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(null)}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              onClick={() =>
                void api<{ version: number }>(
                  `/flows/${flowId}/versions/${confirm.version}/restore`,
                  "POST",
                  { version },
                )
                  .then((f) => {
                    setConfirm(null);
                    onRestored(f);
                  })
                  .catch((e) => {
                    setConfirm(null);
                    onError(message(e));
                  })
              }
            >
              <RotateCcw size={16} /> Restore
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}
