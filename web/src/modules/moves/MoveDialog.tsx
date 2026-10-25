import { useEffect, useState } from "react";
import { ArrowRightLeft } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import type { Job } from "../jobs/Executions";

export type MoveTarget =
  | { kind: "stack" | "git"; id: string }
  | { kind: "container"; environmentId: string; container: string };

type Plan = {
  name: string;
  source: { id: string; name: string };
  destination: { id: string; name: string };
  deployed: boolean;
  containers: {
    name: string;
    service?: string;
    image: string;
    state: string;
  }[];
  volumes: {
    name: string;
    driver: string;
    target: string;
    copy: boolean;
    reason?: string;
  }[];
  binds: { source: string; target: string; copy: boolean; reason?: string }[];
  networks: { name: string; action: "create" | "exists" | "compose" }[];
  ports: string[];
  warnings: string[];
  blockers: string[];
};

const networkActions = {
  create: "Created on the destination",
  exists: "Already there",
  compose: "Created by Compose",
};

// MoveDialog moves a stack, Git deployment or container to another
// environment with its data, after showing what the move will do.
export default function MoveDialog({
  target,
  name,
  sourceId,
  environments,
  onClose,
  onQueued,
}: {
  target: MoveTarget;
  name: string;
  sourceId: string;
  environments: Environment[];
  onClose: () => void;
  onQueued: (job: string) => void;
}) {
  const choices = environments.filter(
    (e) => e.kind !== "kubernetes" && e.id !== sourceId,
  );
  const [destination, setDestination] = useState(choices[0]?.id ?? ""),
    [removeSource, setRemoveSource] = useState(true),
    [plan, setPlan] = useState<Plan | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!destination) return;
    let active = true;
    setPlan(null);
    setError("");
    setBusy(true);
    api<Plan>("/moves/plan", "POST", { ...target, destination })
      .then((p) => active && setPlan(p))
      .catch((e) => active && setError(message(e)))
      .finally(() => active && setBusy(false));
    return () => {
      active = false;
    };
  }, [destination]);
  async function move() {
    setBusy(true);
    try {
      const job = await api<Job>("/moves", "POST", {
        ...target,
        destination,
        removeSource,
      });
      onQueued(job.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const copied = [
    ...(plan?.volumes ?? []).map((v) => ({
      label: v.name.length === 64 ? "anonymous volume at " + v.target : v.name,
      copy: v.copy,
      reason: v.reason,
      detail: v.target,
    })),
    ...(plan?.binds ?? []).map((b) => ({
      label: b.source,
      copy: b.copy,
      reason: b.reason,
      detail: b.target,
    })),
  ];
  return (
    <Modal title={"Move " + name} onClose={onClose} wide>
      {choices.length === 0 ? (
        <p>Connect another Docker environment to move this to.</p>
      ) : (
        <>
          <Field
            label="Move to"
            hint="It is stopped here, created there with the same configuration, its data is copied, and it starts there. Expect downtime while data is copied."
          >
            <select
              value={destination}
              onChange={(e) => setDestination(e.target.value)}
            >
              {choices.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
          <ErrorBox error={error} />
          {busy && !plan && <p className="muted">Checking both Servers…</p>}
          {plan && (
            <div className="move-plan" aria-label="Move plan">
              {plan.blockers.length > 0 && (
                <div className="error" role="alert">
                  <strong>This move cannot run yet:</strong>
                  <ul>
                    {plan.blockers.map((b) => (
                      <li key={b}>{b}</li>
                    ))}
                  </ul>
                </div>
              )}
              <h4>
                Containers on {plan.source.name}{" "}
                <small className="muted">({plan.containers.length})</small>
              </h4>
              {plan.containers.length === 0 ? (
                <p className="muted">
                  Nothing runs on {plan.source.name}; only the definition moves.
                </p>
              ) : (
                <ul className="plain-list">
                  {plan.containers.map((c) => (
                    <li key={c.name}>
                      <strong>{c.name}</strong>{" "}
                      <span className="mono muted">{c.image}</span>{" "}
                      <Badge tone={c.state === "running" ? "good" : "neutral"}>
                        {c.state}
                      </Badge>
                    </li>
                  ))}
                </ul>
              )}
              {copied.length > 0 && (
                <>
                  <h4>Data</h4>
                  <ul className="plain-list">
                    {copied.map((c) => (
                      <li key={c.label + c.detail}>
                        <Badge tone={c.copy ? "good" : "warn"}>
                          {c.copy ? "Copied" : "Not copied"}
                        </Badge>{" "}
                        <span className="mono">{c.label}</span>{" "}
                        <small className="muted">
                          → {c.detail}
                          {c.reason && " · " + c.reason}
                        </small>
                      </li>
                    ))}
                  </ul>
                </>
              )}
              {plan.networks.length > 0 && (
                <>
                  <h4>Networks</h4>
                  <ul className="plain-list">
                    {plan.networks.map((n) => (
                      <li key={n.name}>
                        <span className="mono">{n.name}</span>{" "}
                        <small className="muted">
                          {networkActions[n.action]}
                        </small>
                      </li>
                    ))}
                  </ul>
                </>
              )}
              {plan.ports.length > 0 && (
                <p>
                  Published ports on {plan.destination.name}:{" "}
                  <span className="mono">{plan.ports.join(", ")}</span>
                </p>
              )}
              {plan.warnings.length > 0 && (
                <div className="notice">
                  <ul>
                    {plan.warnings.map((w) => (
                      <li key={w}>{w}</li>
                    ))}
                  </ul>
                </div>
              )}
              <label className="check">
                <input
                  type="checkbox"
                  checked={removeSource}
                  onChange={(e) => setRemoveSource(e.target.checked)}
                />
                Remove the containers from {plan.source.name} once it runs on{" "}
                {plan.destination.name}. Otherwise they are kept stopped.
                Volumes on {plan.source.name} are always kept.
              </label>
            </div>
          )}
          <div className="form-actions">
            <button onClick={onClose}>Cancel</button>
            <button
              className="primary"
              disabled={!plan || plan.blockers.length > 0 || busy}
              onClick={() => void move()}
            >
              <ArrowRightLeft size={17} />
              {busy && plan ? "Starting…" : "Move"}
            </button>
          </div>
        </>
      )}
    </Modal>
  );
}
