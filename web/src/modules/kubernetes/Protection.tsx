import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field } from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";

type Run = {
  id: string;
  kind: string;
  status: string;
  jobId: string;
  requestedBy: string;
  consistency: string;
  snapshots: { pvc: string; snapshot: string; restoreSize: string }[];
  targetNamespace: string;
  createdAt: string;
};
type Plan = {
  id: string;
  name: string;
  namespace: string;
  pvcs: string[];
  mode: string;
  workloads: string[];
  snapshotClass: string;
  keep: number;
  verify: { image: string; command: string[]; timeoutSeconds: number } | null;
  version: number;
  verified: boolean;
  runs: Run[];
};

const tones: Record<string, string> = {
  succeeded: "good",
  failed: "bad",
  running: "warn",
  queued: "neutral",
  pruned: "neutral",
};
const list = (s: string) =>
  s
    .split(/[\s,]+/)
    .map((x) => x.trim())
    .filter(Boolean);

// Protection snapshots a namespace's persistent volume claims with CSI
// volume snapshots, consistent when it stops their writers, runs restore
// drills in isolated namespaces with an application check, and restores
// into a namespace of the same cluster.
export function Protection({
  cluster,
  namespaces,
  direct,
}: {
  cluster: string;
  namespaces: string[];
  direct: boolean;
}) {
  const [plans, setPlans] = useState<Plan[]>([]),
    [form, setForm] = useState({
      name: "",
      namespace: namespaces[0] ?? "",
      pvcs: "",
      mode: "quiesce",
      workloads: "",
      snapshotClass: "",
      keep: 7,
      image: "",
      command: "",
    }),
    [target, setTarget] = useState(""),
    [job, setJob] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      setPlans(
        await api<Plan[]>(`/environments/${cluster}/kubernetes/protection`),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [cluster]);
  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true);
    try {
      await fn();
      setNotice(done);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const queue = (path: string, body?: unknown) =>
    act(async () => {
      const j = await api<Job>(`/kubernetes-protection/${path}`, "POST", body);
      if (j.id) setJob(j.id);
    }, "Started.");
  return (
    <section aria-label="Volume protection">
      <h3>Volume protection</h3>
      <p className="muted">
        CSI volume snapshots of a namespace's claims. <strong>Quiesce</strong>{" "}
        stops the deployments or stateful sets that write to them while the
        snapshots are taken, so the copies are consistent;{" "}
        <strong>crash</strong> takes them while running, which is not a verified
        application backup until a restore drill passes. Drills restore into an
        isolated namespace and run your check, such as starting the database on
        the restored files. Snapshots stay in this cluster.
      </p>
      {!direct && (
        <p className="notice" role="note">
          This cluster is connected through an agent, which is read-only.
          Connect it with credentials that may manage snapshots, claims, jobs
          and namespaces to protect its volumes.
        </p>
      )}
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {plans.map((p) => (
        <article key={p.id} className="panel" aria-label={"Plan " + p.name}>
          <h4>
            {p.name}{" "}
            <Badge tone={p.verified ? "good" : "warn"}>
              {p.verified ? "verified by a drill" : "not verified"}
            </Badge>
          </h4>
          <p className="muted small">
            {p.namespace}: {p.pvcs.join(", ")} · {p.mode}
            {p.workloads.length > 0 && ` (stops ${p.workloads.join(", ")})`} ·
            keeps {p.keep}
            {p.verify &&
              ` · check: ${p.verify.image} ${p.verify.command.join(" ")}`}
          </p>
          <div className="row">
            <button
              disabled={busy}
              onClick={() => void queue(`${p.id}/snapshot`)}
            >
              Snapshot now
            </button>
            <button
              disabled={busy}
              onClick={() => void queue(`${p.id}/drill`, {})}
            >
              Run restore drill
            </button>
            <input
              aria-label={"Restore " + p.name + " into namespace"}
              placeholder="Restore into namespace"
              value={target}
              onChange={(e) => setTarget(e.target.value)}
            />
            <button
              disabled={busy || !target}
              onClick={() =>
                void queue(`${p.id}/restore`, { targetNamespace: target })
              }
            >
              Restore
            </button>
            <button
              className="text-button destructive"
              disabled={busy}
              onClick={() =>
                void act(
                  () => api(`/kubernetes-protection/${p.id}`, "DELETE"),
                  "Plan removed; its snapshots stay in the cluster.",
                )
              }
            >
              Remove plan
            </button>
          </div>
          {p.runs.length > 0 && (
            <ul className="update-events" aria-label={"Runs of " + p.name}>
              {p.runs.map((r) => (
                <li key={r.id}>
                  <Badge tone={tones[r.status] ?? "neutral"}>
                    {r.kind} {r.status}
                  </Badge>
                  <span>
                    {r.consistency}
                    {r.snapshots.length > 0 &&
                      r.kind === "snapshot" &&
                      ` · ${r.snapshots.map((s) => `${s.pvc} ${s.restoreSize}`).join(", ")}`}
                    <small> · {r.requestedBy}</small>
                  </span>
                  <time>{new Date(r.createdAt).toLocaleString()}</time>
                  {r.jobId && (
                    <button
                      className="text-button"
                      onClick={() => setJob(r.jobId)}
                    >
                      Execution
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </article>
      ))}
      {direct && (
        <fieldset className="backup-source">
          <legend>New protection plan</legend>
          <div className="form-grid">
            <Field label="Plan name">
              <input
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
              />
            </Field>
            <Field label="Namespace">
              <select
                value={form.namespace}
                onChange={(e) =>
                  setForm({ ...form, namespace: e.target.value })
                }
              >
                {namespaces.map((n) => (
                  <option key={n}>{n}</option>
                ))}
              </select>
            </Field>
            <Field label="Claims" hint="Persistent volume claim names.">
              <input
                value={form.pvcs}
                onChange={(e) => setForm({ ...form, pvcs: e.target.value })}
              />
            </Field>
            <Field label="Consistency">
              <select
                value={form.mode}
                onChange={(e) => setForm({ ...form, mode: e.target.value })}
              >
                <option value="quiesce">Quiesce: stop the writers</option>
                <option value="crash">Crash: while running</option>
              </select>
            </Field>
            {form.mode === "quiesce" && (
              <Field
                label="Writers to stop"
                hint="deployment/NAME or statefulset/NAME; scaled to 0 and back."
              >
                <input
                  value={form.workloads}
                  onChange={(e) =>
                    setForm({ ...form, workloads: e.target.value })
                  }
                />
              </Field>
            )}
            <Field
              label="Snapshot class"
              hint="Optional; the default class otherwise."
            >
              <input
                value={form.snapshotClass}
                onChange={(e) =>
                  setForm({ ...form, snapshotClass: e.target.value })
                }
              />
            </Field>
            <Field label="Keep snapshot sets">
              <input
                type="number"
                min={1}
                max={100}
                value={form.keep}
                onChange={(e) =>
                  setForm({ ...form, keep: Number(e.target.value) })
                }
              />
            </Field>
            <Field
              label="Drill check image"
              hint="Optional, such as postgres:16. Claims are mounted at /restore/<claim>."
            >
              <input
                value={form.image}
                onChange={(e) => setForm({ ...form, image: e.target.value })}
              />
            </Field>
            <Field label="Drill check command" hint="Run with sh -c.">
              <input
                value={form.command}
                onChange={(e) => setForm({ ...form, command: e.target.value })}
              />
            </Field>
          </div>
          <button
            disabled={busy}
            onClick={() =>
              void act(
                () =>
                  api(
                    `/environments/${cluster}/kubernetes/protection`,
                    "POST",
                    {
                      name: form.name,
                      namespace: form.namespace,
                      pvcs: list(form.pvcs),
                      mode: form.mode,
                      workloads:
                        form.mode === "quiesce" ? list(form.workloads) : [],
                      snapshotClass: form.snapshotClass,
                      keep: form.keep,
                      verify: form.image
                        ? {
                            image: form.image,
                            command: ["sh", "-c", form.command],
                            timeoutSeconds: 600,
                          }
                        : null,
                    },
                  ),
                "Plan saved.",
              )
            }
          >
            Save plan
          </button>
        </fieldset>
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
    </section>
  );
}
