import { useEffect, useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";

type Spec = {
  add?: {
    siteId: number;
    ip: string;
    port: number;
    method: string;
    healthPath: string;
  };
  enable?: number[];
  disable?: number[];
  readySeconds?: number;
  sso?: boolean;
  roleIds?: number[];
  blockAccess?: boolean;
  stateful?: boolean;
  acknowledgeStateful?: boolean;
};
type Run = {
  id: string;
  state: string;
  report: string[];
  actor: string;
  startedAt: string;
  rolledBackAt: string | null;
};
export type Change = {
  id: string;
  connectionId: string;
  name: string;
  kind: "switch" | "access";
  resourceId: number;
  spec: Spec;
  approval: string;
  approvedBy: string;
  createdBy: string;
  version: number;
  runs: Run[];
};
type Resource = { resourceId: number; name: string };

const ids = (s: string) =>
  s
    .split(/[\s,]+/)
    .filter(Boolean)
    .map(Number)
    .filter((n) => Number.isInteger(n) && n > 0);

// Changes are reviewed Pangolin target switches and access changes, run by
// hand or as Procedure steps once another administrator approves them.
export function PangolinChanges({
  connectionId,
  resources,
}: {
  connectionId: string;
  resources: Resource[];
}) {
  const [items, setItems] = useState<Change[]>([]),
    [editing, setEditing] = useState(false),
    [note, setNote] = useState(""),
    [error, setError] = useState("");
  function load() {
    void api<Change[]>("/pangolin/changes")
      .then((list) =>
        setItems(list.filter((c) => c.connectionId === connectionId)),
      )
      .catch((e) => setError(message(e)));
  }
  useEffect(load, [connectionId]);
  async function act(
    ch: Change,
    what: "approve" | "reject" | "run" | "rollback",
  ) {
    try {
      if (what === "approve" || what === "reject") {
        await api(`/pangolin/changes/${ch.id}/decision`, "POST", {
          approve: what === "approve",
          version: ch.version,
        });
      } else {
        const job = await api<{ id: string }>(
          `/pangolin/changes/${ch.id}/${what}`,
          "POST",
        );
        setNote(
          (what === "run" ? "Running " : "Rolling back ") +
            ch.name +
            " as execution " +
            job.id.slice(0, 8),
        );
      }
      setError("");
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  const name = (id: number) =>
    resources.find((r) => r.resourceId === id)?.name ?? "resource " + id;
  return (
    <section className="panel" aria-label="Changes">
      <div className="toolbar">
        <h3>Changes</h3>
        <button onClick={() => setEditing(true)}>
          <Plus size={16} />
          New change
        </button>
      </div>
      <p className="muted">
        Target switches and access changes, run by hand or as a Procedure's
        Pangolin step once another administrator approves them. Each run records
        the previous state, so it can be rolled back.
      </p>
      <ErrorBox error={error} />
      {note && <p role="status">{note}</p>}
      <ul className="update-events">
        {items.map((ch) => (
          <li key={ch.id}>
            <strong>{ch.name}</strong> ·{" "}
            {ch.kind === "switch" ? "target switch" : "access"} on{" "}
            {name(ch.resourceId)}{" "}
            <Badge
              tone={
                ch.approval === "approved"
                  ? "good"
                  : ch.approval === "rejected"
                    ? "bad"
                    : "warn"
              }
            >
              {ch.approval}
            </Badge>
            <div className="muted">
              Written by {ch.createdBy}
              {ch.approvedBy && ` · ${ch.approval} by ${ch.approvedBy}`}
              {ch.spec.stateful && " · stateful workload"}
            </div>
            <div className="toolbar">
              {ch.approval === "pending" && (
                <>
                  <button onClick={() => void act(ch, "approve")}>
                    Approve
                  </button>
                  <button onClick={() => void act(ch, "reject")}>Reject</button>
                </>
              )}
              {ch.approval === "approved" && (
                <button onClick={() => void act(ch, "run")}>Run now</button>
              )}
              {ch.runs[0]?.state === "succeeded" &&
                !ch.runs[0].rolledBackAt && (
                  <button onClick={() => void act(ch, "rollback")}>
                    Roll back
                  </button>
                )}
            </div>
            {ch.runs[0] && (
              <details>
                <summary>
                  Last run {ch.runs[0].state}
                  {ch.runs[0].rolledBackAt && ", rolled back"} ·{" "}
                  {new Date(ch.runs[0].startedAt).toLocaleString()}
                </summary>
                <ul>
                  {ch.runs[0].report.map((line, i) => (
                    <li key={i}>{line}</li>
                  ))}
                </ul>
              </details>
            )}
          </li>
        ))}
      </ul>
      {editing && (
        <ChangeEditor
          connectionId={connectionId}
          resources={resources}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            load();
          }}
        />
      )}
    </section>
  );
}

function ChangeEditor({
  connectionId,
  resources,
  onClose,
  onSaved,
}: {
  connectionId: string;
  resources: Resource[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(""),
    [kind, setKind] = useState<"switch" | "access">("switch"),
    [resourceId, setResourceId] = useState(
      String(resources[0]?.resourceId ?? ""),
    ),
    [siteId, setSiteId] = useState(""),
    [ip, setIp] = useState(""),
    [port, setPort] = useState(""),
    [healthPath, setHealthPath] = useState("/"),
    [enable, setEnable] = useState(""),
    [disable, setDisable] = useState(""),
    [readySeconds, setReadySeconds] = useState("120"),
    [sso, setSso] = useState("keep"),
    [block, setBlock] = useState("keep"),
    [stateful, setStateful] = useState(false),
    [acknowledge, setAcknowledge] = useState(false),
    [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    const spec: Spec = { stateful, acknowledgeStateful: acknowledge };
    if (kind === "switch") {
      if (ip)
        spec.add = {
          siteId: Number(siteId),
          ip,
          port: Number(port),
          method: "http",
          healthPath,
        };
      spec.enable = ids(enable);
      spec.disable = ids(disable);
      spec.readySeconds = Number(readySeconds);
    } else {
      if (sso !== "keep") spec.sso = sso === "on";
      if (block !== "keep") spec.blockAccess = block === "on";
    }
    try {
      await api("/pangolin/changes", "POST", {
        connectionId,
        name,
        kind,
        resourceId: Number(resourceId),
        spec,
      });
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="New Pangolin change" onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field label="Resource">
          <select
            value={resourceId}
            onChange={(e) => setResourceId(e.target.value)}
          >
            {resources.map((r) => (
              <option key={r.resourceId} value={r.resourceId}>
                {r.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Kind">
          <select
            value={kind}
            onChange={(e) => setKind(e.target.value as "switch" | "access")}
          >
            <option value="switch">Switch targets</option>
            <option value="access">Change access</option>
          </select>
        </Field>
        {kind === "switch" ? (
          <>
            <p className="muted">
              New targets must report healthy through a Pangolin health check
              before old ones are disabled; unknown is not healthy, and the
              previous targets are restored when the new ones are not ready.
            </p>
            <Field label="New target site ID">
              <input
                inputMode="numeric"
                value={siteId}
                onChange={(e) => setSiteId(e.target.value)}
              />
            </Field>
            <Field label="New target address">
              <input
                className="mono"
                value={ip}
                onChange={(e) => setIp(e.target.value)}
              />
            </Field>
            <Field label="New target port">
              <input
                inputMode="numeric"
                value={port}
                onChange={(e) => setPort(e.target.value)}
              />
            </Field>
            <Field label="Health check path">
              <input
                className="mono"
                value={healthPath}
                onChange={(e) => setHealthPath(e.target.value)}
              />
            </Field>
            <Field
              label="Targets to enable"
              hint="Target IDs, comma-separated."
            >
              <input
                value={enable}
                onChange={(e) => setEnable(e.target.value)}
              />
            </Field>
            <Field
              label="Targets to disable once ready"
              hint="Target IDs, comma-separated."
            >
              <input
                value={disable}
                onChange={(e) => setDisable(e.target.value)}
              />
            </Field>
            <Field label="Readiness wait (seconds)">
              <input
                inputMode="numeric"
                value={readySeconds}
                onChange={(e) => setReadySeconds(e.target.value)}
              />
            </Field>
          </>
        ) : (
          <>
            <Field label="Pangolin sign-in">
              <select value={sso} onChange={(e) => setSso(e.target.value)}>
                <option value="keep">Unchanged</option>
                <option value="on">Required</option>
                <option value="off">Not required</option>
              </select>
            </Field>
            <Field label="Block access">
              <select value={block} onChange={(e) => setBlock(e.target.value)}>
                <option value="keep">Unchanged</option>
                <option value="on">Blocked</option>
                <option value="off">Not blocked</option>
              </select>
            </Field>
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={stateful}
            onChange={(e) => setStateful(e.target.checked)}
          />
          The workload is stateful
        </label>
        {stateful && (
          <label className="check">
            <input
              type="checkbox"
              checked={acknowledge}
              onChange={(e) => setAcknowledge(e.target.checked)}
            />
            Its data is replicated or restored; a healthy probe alone does not
            show that
          </label>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit">
            Save for approval
          </button>
        </div>
      </form>
    </Modal>
  );
}
