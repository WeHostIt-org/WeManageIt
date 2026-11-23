import { Button } from "../../components/Button";
import { useEffect, useState } from "react";
import { Check, Trash2, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { useLive } from "../../lib/live";
import { JobDialog } from "../jobs/Executions";
import { ExecutionState, when } from "../fleets/shared";
import { kinds, type AppDeployment } from "./types";

const running = (d: AppDeployment) =>
  d.execution === "pending" || d.execution === "running";

// status is a deployment's state in words: an active deployment is only
// deployed once its execution succeeded.
function status(d: AppDeployment): [string, string] {
  switch (d.state) {
    case "pending":
      return ["warn", "Waiting for approval"];
    case "rejected":
      return ["bad", "Rejected"];
    case "removed":
      return running(d)
        ? ["warn", "Removing"]
        : d.execution === "failed"
          ? ["bad", "Removal failed"]
          : ["neutral", "Removed"];
  }
  if (running(d)) return ["warn", "Deploying"];
  if (d.execution === "failed") return ["bad", "Deployment failed"];
  if (d.execution === "cancelled") return ["neutral", "Deployment cancelled"];
  return ["good", "Deployed"];
}

export default function Deployed({
  deployments,
  admin,
  onChanged,
}: {
  deployments: AppDeployment[];
  admin: boolean;
  onChanged: () => void;
}) {
  const [error, setError] = useState(""),
    [confirm, setConfirm] = useState(""),
    [job, setJob] = useState(""),
    [rejecting, setRejecting] = useState<AppDeployment | null>(null),
    [note, setNote] = useState("");
  async function act(
    d: AppDeployment,
    action: "remove" | "approve" | "reject",
  ) {
    setError("");
    try {
      if (action === "remove")
        await api(`/templates/deployments/${d.id}`, "DELETE");
      else if (action === "approve")
        await api(`/templates/deployments/${d.id}/approve`, "POST");
      else await api(`/templates/deployments/${d.id}/reject`, "POST", { note });
      setConfirm("");
      setRejecting(null);
      setNote("");
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  }
  const pending = deployments.filter((d) => d.state === "pending").length;
  // Follow executions until they finish.
  useEffect(() => {
    if (!deployments.some(running)) return;
    const t = setTimeout(onChanged, 3000);
    return () => clearTimeout(t);
  }, [deployments]);
  // The deployments come from the parent: it reloads them.
  useLive(
    ["api:/templates/deployments", ...(job ? [`job:${job}`] : [])],
    onChanged,
  );
  return (
    <div className="tab-panel">
      <section className="rpanel" aria-labelledby="app-deployed-title">
        <header>
          <h2 id="app-deployed-title">
            {admin ? "Deployed Applications" : "My Applications"}
          </h2>
          {pending > 0 && (
            <span className="rpanel-meta">{pending} waiting for approval</span>
          )}
        </header>
        <ErrorBox error={error} />
        {deployments.length === 0 ? (
          <div className="quiet-state">
            <strong>Nothing deployed yet</strong>
            <p>
              Applications you deploy from the catalog appear here, with their
              state and removal.
            </p>
          </div>
        ) : (
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Deployed applications"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Application</th>
                  <th scope="col">Where</th>
                  <th scope="col">State</th>
                  {admin && <th scope="col">Requested by</th>}
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {deployments.map((d) => {
                  const [tone, label] = status(d);
                  return (
                    <tr key={d.id}>
                      <th scope="row">
                        {d.name}
                        <span className="row-detail">
                          {d.templateTitle} · {kinds[d.kind]}
                        </span>
                      </th>
                      <td>
                        {d.environment}
                        {d.namespace && (
                          <span className="row-detail">
                            namespace {d.namespace}
                          </span>
                        )}
                      </td>
                      <td>
                        <span className={"status-text " + tone}>{label}</span>
                        {d.execution && admin && d.jobId && (
                          <button
                            className="row-link row-detail"
                            onClick={() => setJob(d.jobId!)}
                          >
                            Execution: <ExecutionState state={d.execution} />
                          </button>
                        )}
                        {d.note && <span className="row-detail">{d.note}</span>}
                      </td>
                      {admin && (
                        <td>
                          {d.requestedBy}
                          <span className="row-detail">
                            {when(d.createdAt)}
                          </span>
                        </td>
                      )}
                      <td className="app-actions">
                        {admin && d.state === "pending" && (
                          <>
                            <Button
                              busyLabel="Approving…"
                              onClick={() => act(d, "approve")}
                            >
                              <Check size={16} aria-hidden />
                              Approve
                            </Button>
                            <button onClick={() => setRejecting(d)}>
                              <X size={16} aria-hidden />
                              Reject
                            </button>
                          </>
                        )}
                        {(d.state === "pending" || d.state === "active") &&
                          (confirm === d.id ? (
                            <button
                              className="danger"
                              onClick={() => void act(d, "remove")}
                            >
                              {d.state === "pending"
                                ? "Withdraw Request"
                                : "Take down " + d.name}
                            </button>
                          ) : (
                            <button onClick={() => setConfirm(d.id)}>
                              <Trash2 size={16} aria-hidden />
                              {d.state === "pending" ? "Withdraw" : "Remove"}
                            </button>
                          ))}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {confirm && (
          <p className="panel-note">
            Removing a Compose application runs docker compose down and forgets
            the stack; its named volumes are kept. Removing a Kubernetes
            application deletes the objects it created; the namespace is kept.
          </p>
        )}
      </section>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      {rejecting && (
        <Modal
          title={"Reject " + rejecting.name}
          onClose={() => setRejecting(null)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void act(rejecting, "reject");
            }}
          >
            <Field
              label={"Tell " + rejecting.requestedBy + " why"}
              hint="Optional. Shown with the request."
            >
              <textarea
                rows={3}
                value={note}
                maxLength={500}
                onChange={(e) => setNote(e.target.value)}
              />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={() => setRejecting(null)}>
                Cancel
              </button>
              <button className="primary">Reject Request</button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}
