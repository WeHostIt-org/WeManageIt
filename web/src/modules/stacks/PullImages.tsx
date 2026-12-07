import { Button } from "../../components/Button";
// PullImages pulls a Stack's images again on its Server and shows each
// service's image arriving, then what changed: the image the reference
// named before and after, and the services still running an older one,
// which Recreate moves to what was pulled. Pull and Redeploy does both at
// once. Everything follows live updates: the execution's progress and
// result, and the Stack itself.
import { useEffect, useState } from "react";
import { Download, RefreshCw, Upload } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Badge, ErrorBox, Modal, TableWrap } from "../../components/ui";
import { ImpactGate } from "../../components/ImpactSummary";
import { LogView } from "../jobs/LogView";
import { active, type Job } from "../jobs/model";
import {
  LIVE_LABELS,
  RESULT_LABELS,
  pulling,
  recreatable,
  short,
  summary,
  tone,
  type PullResult,
} from "./pull";

export default function PullImages({
  stack,
  name,
  server,
  version,
  services,
  initial,
  scripts,
  onClose,
  onQueued,
}: {
  stack: string;
  name: string;
  server: string;
  version: number;
  /** The Stack's services, declared and running. */
  services: string[];
  /** The services chosen when the dialog opens; all when empty. */
  initial: string[];
  /** The Stack's own Update and Pull commands, when they are scripts. */
  scripts?: { update?: string; pull?: string };
  onClose: () => void;
  /** onQueued follows a deploy this dialog queued (Recreate, Pull and
   * Redeploy) in the execution dialog. */
  onQueued: (job: string) => void;
}) {
  const [chosen, setChosen] = useState<string[]>(
      initial.length ? initial : services,
    ),
    [jobId, setJobId] = useState(""),
    [job, setJob] = useState<Job | null>(null),
    [result, setResult] = useState<PullResult | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [impactReady, setImpactReady] = useState(true),
    [changed, setChanged] = useState(0);
  const all = chosen.length === services.length;
  const selection = all ? [] : chosen;
  // The execution's state and progress, and its result once saved.
  useLive(
    jobId ? [`job:${jobId}`, `api:/stacks/${stack}/pull`] : [],
    () => setChanged((n) => n + 1),
    { enabled: !!jobId },
  );
  useEffect(() => {
    if (!jobId) return;
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const current = await api<Job>("/jobs/" + jobId);
        if (!live) return;
        setJob(current);
        if (!active(current)) {
          const saved = await api<PullResult | null>(
            `/stacks/${stack}/pull?job=${jobId}`,
          );
          if (live) setResult(saved);
          return;
        }
      } catch (e) {
        if (live) setError(message(e));
      }
      // Output arrives between state changes, so a running pull is read
      // again shortly as well.
      if (live) timer = setTimeout(load, 1500);
    }
    void load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [jobId, changed, stack]);

  async function queue(path: string, body: object) {
    setBusy(true);
    setError("");
    try {
      return await api<Job>(`/stacks/${stack}/${path}`, "POST", {
        version,
        ...body,
      });
    } catch (e) {
      setError(message(e));
      return null;
    } finally {
      setBusy(false);
    }
  }
  async function pull() {
    setResult(null);
    setJob(null);
    const queued = await queue("pull", { services: selection });
    if (queued) setJobId(queued.id);
  }
  async function redeploy(body: object) {
    const queued = await queue("deploy", body);
    if (queued) onQueued(queued.id);
  }
  const toggle = (service: string, on: boolean) =>
    setChosen((c) =>
      on
        ? services.filter((s) => s === service || c.includes(s))
        : c.filter((s) => s !== service),
    );

  const running = !!job && active(job);
  const live = pulling(job?.progress as { data?: Record<string, unknown> });
  const recreate = recreatable(result);
  return (
    <Modal
      title={`Pull Images for ${name}`}
      onClose={onClose}
      wide={!!result}
      medium={!result}
    >
      <ErrorBox error={error} />
      {!jobId && (
        <>
          <p>
            Pulls the images of {all ? "every service" : "the chosen services"}{" "}
            on {server || "the Server"} again, including tags such as latest
            that already have an image there. Running containers keep their
            image until they are recreated.
          </p>
          {services.length > 1 && (
            <fieldset className="pull-services">
              <legend>Services</legend>
              {services.map((s) => (
                <label className="check" key={s}>
                  <input
                    type="checkbox"
                    checked={chosen.includes(s)}
                    onChange={(e) => toggle(s, e.target.checked)}
                  />
                  {s}
                </label>
              ))}
            </fieldset>
          )}
          {all && scripts?.update && (
            <p className="notice" role="note">
              Pull and Redeploy runs the Stack&apos;s script instead of Compose:{" "}
              <code>{scripts.update}</code>
            </p>
          )}
          {all && scripts?.pull && (
            <p className="notice" role="note">
              Pull Images runs the Stack&apos;s script instead of Compose:{" "}
              <code>{scripts.pull}</code>
            </p>
          )}
          {all && (
            <ImpactGate
              route={{ method: "POST", path: `/api/stacks/${stack}/deploy` }}
              name={name}
              onReady={(ok) => setImpactReady(ok)}
            />
          )}
          <div className="form-actions">
            <button onClick={onClose}>Cancel</button>
            <button
              title="Pull every chosen image again, then deploy"
              disabled={busy || !chosen.length || (all && !impactReady)}
              onClick={() => void redeploy({ services: selection, pull: true })}
            >
              <Upload size={16} />
              Pull and Redeploy
            </button>
            <Button
              busyLabel="Pulling…"
              className="primary"
              disabled={busy || !chosen.length}
              onClick={() => pull()}
            >
              <Download size={16} />
              Pull Images
            </Button>
          </div>
        </>
      )}
      {jobId && !result && (
        <>
          <p role="status">
            {job?.state === "pending"
              ? "Waiting for the pull to start."
              : running
                ? (job?.progress?.message ?? "Pulling images.")
                : job?.state === "failed"
                  ? "The pull failed; reading what reached the Server."
                  : "Reading the result."}
          </p>
          {live.length > 0 && (
            <ul className="pull-progress" aria-label="Images">
              {live.map((i) => (
                <li key={i.service}>
                  <strong>{i.service}</strong>
                  <span className="mono">{i.image || "built image"}</span>
                  <Badge tone={tone(i.state)}>
                    {LIVE_LABELS[i.state] ?? i.state}
                  </Badge>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      {result && (
        <>
          <p role="status">{summary(result)}</p>
          <ErrorBox error={result.failed ?? ""} />
          <TableWrap>
            <table>
              <thead>
                <tr>
                  <th>Service</th>
                  <th>Image</th>
                  <th>Running</th>
                  <th>Before → After</th>
                  <th>Status</th>
                </tr>
              </thead>
              <tbody>
                {result.services.map((s) => (
                  <tr key={s.service}>
                    <td>
                      <strong>{s.service}</strong>
                    </td>
                    <td className="mono">{s.image || "—"}</td>
                    <td
                      className="mono"
                      title={s.running.digest || s.running.id}
                    >
                      {short(s.running)}
                    </td>
                    <td
                      className="mono"
                      title={`Before: ${s.before.digest || s.before.id || "none"}\nAfter: ${s.after.digest || s.after.id || "none"}`}
                    >
                      {short(s.before)} → {short(s.after)}
                    </td>
                    <td>
                      <Badge tone={tone(s.state)}>
                        {RESULT_LABELS[s.state]}
                      </Badge>
                      {s.recreate && <small>Runs an older image</small>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </>
      )}
      {jobId && (
        <details className="pull-output">
          <summary>Compose Output</summary>
          <LogView
            text={(job?.output ?? "").replace(/^WMI_PROGRESS .*\n?/gm, "")}
            live={running}
            name={`${name}-pull`}
            placeholder="No output yet."
          />
        </details>
      )}
      {jobId && (
        <div className="form-actions">
          <button onClick={onClose}>Close</button>
          {result && (
            <Button busyLabel="Pulling…" disabled={busy} onClick={() => pull()}>
              <RefreshCw size={16} />
              Pull Again
            </Button>
          )}
          {recreate.length > 0 && (
            <button
              className="primary"
              disabled={busy}
              title="Deploy these services from the images now on the Server, without pulling"
              onClick={() => void redeploy({ services: recreate, local: true })}
            >
              Recreate{" "}
              {recreate.length === 1
                ? recreate[0]
                : `${recreate.length} Services`}
            </button>
          )}
        </div>
      )}
    </Modal>
  );
}
