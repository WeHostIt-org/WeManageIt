// AdoptDirectories records, for Git Stacks adopted from another tool, the
// directories their containers run from, so deploys keep relative bind
// mounts where they are.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";

type Adopted = {
  id: string;
  name: string;
  workingDirectory?: string;
  outcome: "found" | "set" | "unchanged" | "none" | "failed";
  message?: string;
};

const outcomes: Record<Adopted["outcome"], string> = {
  found: "Will be recorded",
  set: "Recorded",
  unchanged: "Already set",
  none: "No containers",
  failed: "Not recorded",
};

export default function AdoptDirectories({
  onClose,
  onDone,
}: {
  onClose: () => void;
  onDone: () => void;
}) {
  const [rows, setRows] = useState<Adopted[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [applied, setApplied] = useState(false);
  async function run(apply: boolean) {
    setBusy(true);
    setError("");
    try {
      setRows(
        await api<Adopted[]>("/stacks/working-directories", "POST", { apply }),
      );
      if (apply) {
        setApplied(true);
        onDone();
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void run(false);
  }, []);
  const found = rows?.filter((r) => r.outcome === "found").length ?? 0;
  return (
    <Modal wide title="Adopt Running Directories" onClose={onClose}>
      <p>
        Git Stacks adopted from another tool keep running Compose in the
        directory their containers already run from, so relative bind mounts
        such as ./data keep their data. Each Server's agent must allow those
        directories with WMI_STACK_DIRS before they deploy: Komodo runs Stacks
        in /etc/komodo/stacks, and Stacks from linked repositories in
        /etc/komodo/repos. Allow the directories listed below, with install.sh
        --update-options --stack-dirs.
      </p>
      <ErrorBox error={error} />
      {!rows ? (
        <p>{busy ? "Reading the Stacks' containers…" : ""}</p>
      ) : rows.length === 0 ? (
        <p>No Git Stacks.</p>
      ) : (
        <div className="table-scroll" tabIndex={0} aria-label="Git Stacks">
          <table>
            <thead>
              <tr>
                <th scope="col">Stack</th>
                <th scope="col">Working directory</th>
                <th scope="col">Outcome</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.id}>
                  <td>{r.name}</td>
                  <td>
                    {r.workingDirectory ? (
                      <code>{r.workingDirectory}</code>
                    ) : (
                      "—"
                    )}
                  </td>
                  <td>
                    {outcomes[r.outcome]}
                    {r.message && (
                      <small className="row-detail">{r.message}</small>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          {applied ? "Close" : "Cancel"}
        </button>
        {!applied && (
          <button
            type="button"
            className="primary"
            disabled={busy || found === 0}
            onClick={() => void run(true)}
          >
            Record {found} Director{found === 1 ? "y" : "ies"}
          </button>
        )}
      </div>
    </Modal>
  );
}
