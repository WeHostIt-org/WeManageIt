// Newer versions of a Stack's images (docs/TENANTS.md, "Stacks"): read from
// the registries the tenant may pull from, applied by the person.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Modal, TableWrap } from "../../components/ui";
import { Status, type Tone } from "../../components/workspace";
import type { TenantStack } from "./stacks";
import type { WorkResult } from "./workloads";

type Version = {
  service: string;
  image: string;
  state: "current" | "newer" | "moved" | "unknown";
  target: string;
  change: string;
  message: string;
};
type Versions = { images: Version[]; definition: string; version: number };

const states: Record<Version["state"], [Tone, string]> = {
  current: ["good", "Current"],
  newer: ["warn", "Newer Version"],
  moved: ["warn", "Tag Was Updated"],
  unknown: ["neutral", "Not Checked"],
};

export function VersionsDialog({
  stack,
  canWrite,
  onClose,
  onDone,
}: {
  stack: TenantStack;
  canWrite: boolean;
  onClose: () => void;
  onDone: (notice: string) => void;
}) {
  const [found, setFound] = useState<Versions | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const path = `/tenant/stacks/${encodeURIComponent(stack.id)}`;
  useEffect(() => {
    api<Versions>(path + "/versions")
      .then(setFound)
      .catch((e) => setError(message(e)));
  }, [path]);
  async function run(what: () => Promise<WorkResult>, done: string) {
    setBusy(true);
    setError("");
    try {
      const r = await what();
      if (r.error) setError(r.error);
      else return onDone(done);
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  return (
    <Modal title={`Image Versions of “${stack.name}”`} onClose={onClose} wide>
      <ErrorBox error={error} stay />
      {!found ? (
        !error && <p aria-busy="true">Asking the registries…</p>
      ) : (
        <TableWrap label="Image versions">
          <table>
            <thead>
              <tr>
                <th scope="col">Service</th>
                <th scope="col">Image</th>
                <th scope="col">State</th>
                <th scope="col">Newer Version</th>
              </tr>
            </thead>
            <tbody>
              {found.images.map((v) => {
                const [tone, label] = states[v.state];
                return (
                  <tr key={v.service}>
                    <th scope="row" className="mono">
                      {v.service}
                    </th>
                    <td className="mono">{v.image}</td>
                    <td>
                      <Status tone={tone}>{label}</Status>
                      {v.message && <div className="muted">{v.message}</div>}
                    </td>
                    <td className="mono">{v.target || "None"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
        {canWrite && found && (
          <button
            type="button"
            className={found.definition ? undefined : "primary"}
            disabled={busy}
            onClick={() =>
              void run(
                () => api<WorkResult>(path + "/update", "POST"),
                `Pulled the images of ${stack.name} again and deployed it.`,
              )
            }
          >
            Pull Same Tags Again and Deploy
          </button>
        )}
        {canWrite && found?.definition && (
          <button
            type="button"
            className="primary"
            disabled={busy}
            onClick={() =>
              void run(
                () =>
                  api<WorkResult>(path, "PUT", {
                    definition: found.definition,
                    version: found.version,
                  }),
                `Moved ${stack.name} to the newer versions and deployed it.`,
              )
            }
          >
            Use Newer Versions and Deploy
          </button>
        )}
      </div>
    </Modal>
  );
}
