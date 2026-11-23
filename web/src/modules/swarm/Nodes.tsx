import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status, bytes, type Tone } from "../../components/workspace";
import { lines, pairs, type SwarmNode } from "./types";

const stateTone = (n: SwarmNode): Tone =>
  n.state === "ready" ? "good" : n.state === "unknown" ? "unknown" : "bad";

const availability: Record<SwarmNode["availability"], [Tone, string]> = {
  active: ["good", "Active"],
  pause: ["warn", "Paused"],
  drain: ["neutral", "Drained"],
};

// What each availability does, so the choice explains its impact.
const availabilityHelp: Record<SwarmNode["availability"], string> = {
  active: "Runs new and existing tasks.",
  pause: "Keeps its running tasks but takes no new ones.",
  drain:
    "Moves its tasks to other nodes and takes no new ones. Use before maintenance.",
};

export default function Nodes({
  swarm,
  admin,
  onChanged,
}: {
  swarm: string;
  admin: boolean;
  onChanged: () => void;
}) {
  const [nodes, setNodes] = useState<SwarmNode[] | null>(null),
    [error, setError] = useState(""),
    [managing, setManaging] = useState<SwarmNode | null>(null);
  async function load() {
    try {
      setNodes(await api<SwarmNode[]>(`/swarms/${swarm}/nodes`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [swarm]);
  return (
    <>
      <ErrorBox error={error} />
      <Panel
        title="Nodes"
        flush
        meta={nodes ? `${nodes.length} in the Swarm` : undefined}
      >
        {!nodes && !error && (
          <LoadingPlaceholder label="Reading nodes…" inset />
        )}
        {nodes && (
          <div className="table-scroll" tabIndex={0} aria-label="Nodes">
            <table>
              <thead>
                <tr>
                  <th scope="col">Node</th>
                  <th scope="col">State</th>
                  <th scope="col">Role</th>
                  <th scope="col">Availability</th>
                  <th scope="col">Engine</th>
                  <th scope="col">Capacity</th>
                  {admin && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {nodes.map((n) => {
                  const [tone, word] = availability[n.availability] ?? [
                    "unknown",
                    n.availability,
                  ];
                  const labels = Object.entries(n.labels);
                  return (
                    <tr key={n.id}>
                      <th scope="row">
                        {n.hostname}
                        <small className="row-detail">
                          {[
                            n.addr,
                            `${n.os}/${n.architecture}`,
                            n.via && "WeManageIt connects here",
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </small>
                        {labels.length > 0 && (
                          <small className="row-detail mono-cell">
                            {labels.map(([k, v]) => `${k}=${v}`).join(" ")}
                          </small>
                        )}
                      </th>
                      <td>
                        <Status tone={stateTone(n)}>
                          {n.state === "ready" ? "Ready" : n.state}
                        </Status>
                        {n.message && n.state !== "ready" && (
                          <small className="row-detail">{n.message}</small>
                        )}
                      </td>
                      <td>
                        {n.role === "manager" ? (
                          <>
                            {n.leader ? "Manager · leader" : "Manager"}
                            {n.reachability &&
                              n.reachability !== "reachable" && (
                                <small className="row-detail">
                                  <Status tone="bad">{n.reachability}</Status>
                                </small>
                              )}
                          </>
                        ) : (
                          "Worker"
                        )}
                      </td>
                      <td>
                        <Status tone={tone}>{word}</Status>
                      </td>
                      <td className="mono-cell">{n.engineVersion || "—"}</td>
                      <td>
                        {n.cpus ? `${n.cpus} CPU · ${bytes(n.memory)}` : "—"}
                      </td>
                      {admin && (
                        <td>
                          <button
                            type="button"
                            className="text-button"
                            onClick={() => setManaging(n)}
                            aria-label={`Manage ${n.hostname}`}
                          >
                            Manage
                          </button>
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {managing && (
        <ManageNode
          swarm={swarm}
          node={managing}
          onClose={() => setManaging(null)}
          onDone={() => {
            setManaging(null);
            void load();
            onChanged();
          }}
        />
      )}
    </>
  );
}

function ManageNode({
  swarm,
  node,
  onClose,
  onDone,
}: {
  swarm: string;
  node: SwarmNode;
  onClose: () => void;
  onDone: () => void;
}) {
  const [avail, setAvail] = useState(node.availability),
    [role, setRole] = useState(node.role),
    [labels, setLabels] = useState(lines(node.labels)),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [removing, setRemoving] = useState(false);
  const base = `/swarms/${swarm}/nodes/${encodeURIComponent(node.id)}`;
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(base, "PUT", {
        availability: avail,
        role,
        labels: pairs("labels", labels),
      });
      onDone();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    setBusy(true);
    try {
      await api(base + (node.state === "ready" ? "?force=1" : ""), "DELETE");
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Manage ${node.hostname}`} onClose={onClose} wide>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <fieldset className="swarm-choice">
          <legend>Availability</legend>
          {(["active", "pause", "drain"] as const).map((a) => (
            <label key={a} className="check">
              <input
                type="radio"
                name="availability"
                checked={avail === a}
                onChange={() => setAvail(a)}
              />
              <span>
                <strong>{availability[a][1]}</strong>
                <small className="row-detail">{availabilityHelp[a]}</small>
              </span>
            </label>
          ))}
        </fieldset>
        <div className="form-grid">
          <Field
            label="Role"
            hint={
              node.via
                ? "WeManageIt connects through this manager; demote it through another one."
                : "Keep an odd number of managers (3 or 5) so the Swarm keeps quorum."
            }
          >
            <select
              value={role}
              disabled={node.via && node.role === "manager"}
              onChange={(e) => setRole(e.target.value as SwarmNode["role"])}
            >
              <option value="worker">Worker</option>
              <option value="manager">Manager</option>
            </select>
          </Field>
          <Field
            label="Node labels"
            hint="key=value, one per line. Placement constraints such as node.labels.zone==a use them."
          >
            <textarea
              className="mono"
              rows={4}
              value={labels}
              onChange={(e) => setLabels(e.target.value)}
            />
          </Field>
        </div>
        <div className="action-danger">
          <p>
            {node.role === "manager"
              ? "Managers must be demoted to workers before they can be removed."
              : node.state === "ready"
                ? "This node is still up. Run docker swarm leave on it first; removing it by force leaves its tasks to be rescheduled."
                : "Removes this node, which has left the Swarm, from the node list."}
          </p>
          {removing ? (
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => void remove()}
            >
              {node.state === "ready" ? "Remove by Force" : "Confirm Removal"}
            </button>
          ) : (
            <button
              type="button"
              disabled={node.role === "manager"}
              onClick={() => setRemoving(true)}
            >
              Remove Node…
            </button>
          )}
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Node
          </button>
        </div>
      </form>
    </Modal>
  );
}
