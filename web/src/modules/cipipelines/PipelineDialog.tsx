// One pipeline: its jobs, the end of a job's log, and what can be done.
import { useState } from "react";
import { ExternalLink, RotateCcw } from "lucide-react";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { ErrorBox, Modal } from "../../components/ui";
import { StateText } from "./StateText";
import {
  elapsed,
  jobStages,
  person,
  progressText,
  providerName,
  stateName,
  took,
  type Act,
  type Detail,
  type Job,
  type Pipeline,
  type Project,
} from "./model";

function JobLog({ project, job }: { project: string; job: Job }) {
  const read = useList<{ text: string; cut: boolean }>(
    `/ci-pipelines/log?project=${encodeURIComponent(project)}&job=${job.id}`,
    { maxAge: 10_000, isEmpty: (d) => !d.text },
  );
  return (
    <section className="ci-log" aria-label={"Log of " + job.name}>
      <h3>End of the Log of {job.name}</h3>
      <ListState
        read={read}
        loading="Loading the log…"
        empty={<p className="muted">The log is empty.</p>}
      >
        <pre tabIndex={0}>{read.data?.text}</pre>
      </ListState>
    </section>
  );
}

const jobTime = (j: Job) => {
  if (j.state === "running") return "Running for " + took(elapsed(j));
  if (j.startedAt && j.finishedAt)
    return took(elapsed(j, new Date(j.finishedAt).getTime()));
  return "";
};

export default function PipelineDialog({
  project,
  pipelineKey,
  busy,
  error,
  act,
  onClose,
}: {
  project?: Project;
  pipelineKey: { project: string; id: number };
  busy: boolean;
  error: string;
  act: (p: Pipeline, what: Act, job?: number) => Promise<boolean>;
  onClose: () => void;
}) {
  const read = useList<Detail>(
    `/ci-pipelines/pipeline?project=${encodeURIComponent(pipelineKey.project)}&id=${pipelineKey.id}`,
    { maxAge: 10_000, isEmpty: () => false },
  );
  const d = read.data,
    p = d?.pipeline;
  // The log on show: the one asked for, or the first job that failed. 0 is
  // none.
  const [asked, setAsked] = useState<number | null>(null);
  const failed = d?.jobs.find((j) => j.state === "failed" && !j.optional);
  const shown = d?.jobs.find((j) => j.id === (asked ?? failed?.id));
  const can = (what: Act) => !!d?.can.includes(what);
  async function go(what: Act, job?: number) {
    if (p && (await act(p, what, job))) await read.retry();
  }
  const where = providerName(project?.provider ?? "gitlab");
  return (
    <Modal
      title={`${project?.name ?? "Pipeline"} #${p?.number ?? ""}`.trim()}
      onClose={onClose}
      wide
    >
      <ListState read={read} loading="Loading the pipeline…" empty={null}>
        {d && p && (
          <div className="ci-detail">
            <div className="ci-facts">
              <StateText state={p.state} />
              {p.ref && <span className="mono">{p.ref}</span>}
              {p.workflow && <span>{p.workflow}</span>}
              {p.by && <span>{person(p.by)}</span>}
              <span>{formatDateTime(p.createdAt)}</span>
              {p.state === "running" ? (
                <span>{progressText(p)}</span>
              ) : (
                p.seconds > 0 && <span>Took {took(p.seconds)}</span>
              )}
            </div>
            {p.title && <p>{p.title}</p>}
            {d.gates.length > 0 && (
              <p>Waits for an approval of {d.gates.join(", ")}.</p>
            )}
            {jobStages(d.jobs).map((s) => (
              <section key={s.name} className="ci-jobs">
                {s.name && <h3>{s.name}</h3>}
                <ul>
                  {s.jobs.map((j) => (
                    <li key={j.id}>
                      <StateText state={j.state} text={j.name} />
                      <span>
                        <span className="sr-only">{stateName[j.state]} </span>
                        {j.optional && j.state === "failed"
                          ? "May fail · " + jobTime(j)
                          : j.state === "waiting"
                            ? j.optional
                              ? "Can be started"
                              : "Waits for a person"
                            : jobTime(j) || stateName[j.state]}
                      </span>
                      {project?.provider === "gitlab" &&
                        j.state === "waiting" &&
                        can("approve") && (
                          <button
                            type="button"
                            className="secondary"
                            disabled={busy}
                            aria-label={"Start " + j.name}
                            onClick={() => void go("approve", j.id)}
                          >
                            Start
                          </button>
                        )}
                      {j.startedAt && j.state !== "skipped" && (
                        <button
                          type="button"
                          className="link-button"
                          aria-label={
                            (shown?.id === j.id ? "Hide log of " : "Log of ") +
                            j.name
                          }
                          aria-expanded={shown?.id === j.id}
                          onClick={() =>
                            setAsked(shown?.id === j.id ? 0 : j.id)
                          }
                        >
                          {shown?.id === j.id ? "Hide Log" : "Log"}
                        </button>
                      )}
                    </li>
                  ))}
                </ul>
              </section>
            ))}
            {!d.jobs.length && <p className="muted">It has no jobs.</p>}
            {shown && (
              <JobLog
                key={shown.id}
                project={pipelineKey.project}
                job={shown}
              />
            )}
          </div>
        )}
      </ListState>
      <ErrorBox error={error} stay />
      <div className="button-row ci-actions">
        {can("retry") && (
          <button
            type="button"
            className="primary"
            disabled={busy}
            onClick={() => void go("retry")}
          >
            <RotateCcw size={16} aria-hidden="true" />
            {project?.provider === "gitea"
              ? "Run It All Again"
              : "Retry Failed Jobs"}
          </button>
        )}
        {project?.provider === "github" && can("approve") && (
          <button
            type="button"
            className="primary"
            disabled={busy}
            onClick={() => void go("approve")}
          >
            Approve {d?.gates.join(", ")}
          </button>
        )}
        {can("cancel") && (
          <button
            type="button"
            className="secondary"
            disabled={busy}
            onClick={() => void go("cancel")}
          >
            Cancel Pipeline
          </button>
        )}
        {p && /^https?:\/\//.test(p.url) && (
          <a className="button" href={p.url} target="_blank" rel="noreferrer">
            <ExternalLink size={16} aria-hidden="true" /> Open in {where}
          </a>
        )}
      </div>
    </Modal>
  );
}
