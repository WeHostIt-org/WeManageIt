import { useEffect, useState } from "react";
import { Square } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge } from "../../components/ui";
import { Status } from "../../components/workspace";
import { duration } from "./RunPanel";
import {
  hostRunDone,
  statusLabels,
  statusTone,
  type HostRun,
} from "./hostTargets";

// HostRunPanel is the drawer under the editor for a script on Server
// hosts: the chosen run's result on each Server, and the run history.
export default function HostRunPanel({
  actionId,
  selected,
  onSelect,
}: {
  actionId?: string;
  selected: string;
  onSelect: (id: string) => void;
}) {
  const [runs, setRuns] = useState<HostRun[]>([]),
    [run, setRun] = useState<HostRun | null>(null),
    [open, setOpen] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    if (!actionId) return;
    void api<HostRun[]>(`/actions/${actionId}/host-runs`)
      .then((r) => {
        setRuns(r);
        if (!selected && r.length) onSelect(r[0].id);
      })
      .catch((e) => setError(message(e)));
    // Reload the history when another run is chosen or started.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [actionId, selected, run?.state]);
  useEffect(() => {
    setRun(null);
    setOpen("");
    if (!selected) return;
    let live = true,
      timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const r = await api<HostRun>("/host-runs/" + selected);
        if (!live) return;
        setRun(r);
        if (!hostRunDone(r.state)) timer = setTimeout(load, 2000);
      } catch (e) {
        if (live) setError(message(e));
      }
    }
    void load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [selected]);
  const cancel = () =>
    void api<HostRun>(`/host-runs/${selected}/cancel`, "POST")
      .then(setRun)
      .catch((e) => setError(message(e)));
  const target = run?.targets.find((t) => t.serverId === open);
  return (
    <section className="studio-drawer" aria-label="Host runs">
      <div className="drawer-head">
        <h3>Server Results</h3>
        {run && (
          <div className="drawer-status">
            <Status tone={statusTone(run.state)}>
              {(run.test ? "Test" : "Version " + run.version) +
                " · " +
                (statusLabels[run.state] ?? run.state) +
                " · " +
                run.summaryText}
            </Status>
            {!hostRunDone(run.state) && (
              <button type="button" onClick={cancel}>
                <Square size={14} />
                Cancel
              </button>
            )}
          </div>
        )}
      </div>
      {error && (
        <p className="drawer-error" role="alert">
          {error}
        </p>
      )}
      <div className="drawer-body">
        {!run ? (
          <p className="drawer-empty">
            {actionId
              ? "Run the deployed version to see each Server's result here."
              : "Save the script to run it."}
          </p>
        ) : (
          <>
            {run.error && <p className="drawer-error">{run.error}</p>}
            {run.state === "waiting" && (
              <p className="notice" role="status">
                Waiting for an Approval under Approvals. Nothing runs on any
                Server until it is approved.
              </p>
            )}
            <dl className="drawer-facts">
              <dt>Runs As</dt>
              <dd>{run.runAs}</dd>
              <dt>Interpreter</dt>
              <dd>{run.interpreter}</dd>
              <dt>Script SHA-256</dt>
              <dd>
                <code>{run.scriptSha256}</code>
              </dd>
              <dt>Started By</dt>
              <dd>{run.actor}</dd>
              <dt>Approval</dt>
              <dd>
                {run.waived
                  ? "Ran Without Approval"
                  : run.approvedBy
                    ? (run.state === "rejected"
                        ? "Rejected by "
                        : "Approved by ") + run.approvedBy
                    : run.state === "waiting"
                      ? "Waiting"
                      : "—"}
              </dd>
            </dl>
            <table className="drawer-table">
              <caption className="sr-only">Result on each Server</caption>
              <thead>
                <tr>
                  <th scope="col">Server</th>
                  <th scope="col">Status</th>
                  <th scope="col">Reason</th>
                  <th scope="col" className="num">
                    Exit Code
                  </th>
                  <th scope="col" className="num">
                    Duration
                  </th>
                  <th scope="col" aria-label="Output" />
                </tr>
              </thead>
              <tbody>
                {run.targets.map((t) => (
                  <tr
                    key={t.serverId}
                    className={t.serverId === open ? "selected" : undefined}
                  >
                    <td>{t.server}</td>
                    <td>
                      <Status tone={statusTone(t.status)}>
                        {statusLabels[t.status] ?? t.status}
                      </Status>
                    </td>
                    <td>{t.reason}</td>
                    <td className="num">{t.exitCode ?? "—"}</td>
                    <td className="num">{duration(t.durationMs)}</td>
                    <td>
                      {(t.bytes > 0 || t.output) && (
                        <button
                          type="button"
                          className="text-button"
                          onClick={() =>
                            setOpen(open === t.serverId ? "" : t.serverId)
                          }
                        >
                          {open === t.serverId ? "Hide Output" : "Show Output"}
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {target && (
              <div className="drawer-log">
                <h3>
                  Output from {target.server}
                  {target.truncated && " (last 1 MiB)"}
                </h3>
                <pre tabIndex={0} aria-label={"Output from " + target.server}>
                  {target.output || "No output."}
                </pre>
              </div>
            )}
          </>
        )}
        {runs.length > 0 && (
          <section aria-label="Recent host runs">
            <h3>History</h3>
            <table className="drawer-table">
              <thead>
                <tr>
                  <th scope="col">Started</th>
                  <th scope="col">State</th>
                  <th scope="col">Of</th>
                  <th scope="col">Servers</th>
                  <th scope="col">By</th>
                  <th scope="col" aria-label="Show" />
                </tr>
              </thead>
              <tbody>
                {runs.map((r) => (
                  <tr
                    key={r.id}
                    className={r.id === selected ? "selected" : undefined}
                  >
                    <td>{new Date(r.createdAt).toLocaleString()}</td>
                    <td>
                      <Status tone={statusTone(r.state)}>
                        {statusLabels[r.state] ?? r.state}
                      </Status>
                    </td>
                    <td>
                      {r.test ? (
                        <Badge tone="warn">Draft Test</Badge>
                      ) : (
                        `Version ${r.version}`
                      )}
                    </td>
                    <td>{r.summaryText}</td>
                    <td>{r.actor}</td>
                    <td>
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => onSelect(r.id)}
                      >
                        Show Servers
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
        )}
      </div>
    </section>
  );
}
