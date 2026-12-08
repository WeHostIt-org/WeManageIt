import { useCallback, useEffect, useState } from "react";
import { BookOpenCheck, Play } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  runHash,
  runTone,
  runWords,
  runbookHash,
  type Run,
  type Suggestion,
  type Suggestions,
} from "./model";
import "./runbooks.css";

// The Runbooks panel of an incident, Server or Stack page, and the Start
// Run dialog. They stay out of the Runbooks page's bundle, which carries
// the Markdown reader.

export type Subject = { kind: "environment" | "stack"; id: string };

function go(hash: string) {
  history.pushState(null, "", hash);
  dispatchEvent(new PopStateEvent("popstate"));
  window.scrollTo(0, 0);
}

export function StartRun({
  runbook,
  subject,
  incident,
  onClose,
}: {
  runbook: { id: string; name: string };
  subject?: Subject;
  incident?: string;
  onClose: () => void;
}) {
  const [title, setTitle] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function start() {
    setBusy(true);
    setError("");
    try {
      const run = await api<Run>(`/runbooks/${runbook.id}/runs`, "POST", {
        title,
        subjectKind: subject?.kind ?? "",
        subjectId: subject?.id ?? "",
        incident: incident ?? "",
      });
      onClose();
      go(runHash(run.number));
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Start a Run" onClose={onClose}>
      <ErrorBox error={error} />
      <p>
        <strong>{runbook.name}</strong>
      </p>
      <Field
        helpDoc="runbooks"
        label="Title"
        hint="Leave empty to name it after the Runbook, its subject and incident."
      >
        <input
          value={title}
          maxLength={200}
          onChange={(e) => setTitle(e.target.value)}
        />
      </Field>
      <p>
        The run follows the published version. Run steps run as whoever runs
        them, with their own access.
      </p>
      <div className="form-actions">
        <button disabled={busy} onClick={onClose}>
          Cancel
        </button>
        <button
          className="primary"
          disabled={busy}
          onClick={() => void start()}
        >
          <Play size={16} aria-hidden="true" />
          {busy ? "Starting…" : "Start Run"}
        </button>
      </div>
    </Modal>
  );
}

export function RunRow({ run }: { run: Run }) {
  return (
    <li className="rb-run-row">
      <a href={runHash(run.number)}>
        RUN-{run.number} {run.title}
      </a>
      <Status tone={runTone(run.state)}>{runWords[run.state]}</Status>
      <span
        className="rb-progress"
        aria-label={`${run.progress.done} of ${run.progress.total} steps`}
      >
        <span
          style={{
            width: `${run.progress.total ? (100 * run.progress.done) / run.progress.total : 0}%`,
          }}
        />
      </span>
      <small>
        {run.progress.done}/{run.progress.total}
        {run.state === "running" && run.progress.current
          ? ` · ${run.progress.current}`
          : ""}{" "}
        · <Ago at={run.startedAt} />
      </small>
    </li>
  );
}

/** Runbooks offered for an incident, Server or Stack, with its runs. */
export function RunbooksPanel({
  query,
  subject,
  incident,
}: {
  // query is incident=…, stack=… or environment=…
  query: string;
  subject?: Subject;
  incident?: string;
}) {
  const [data, setData] = useState<Suggestions | null>(null),
    [error, setError] = useState(""),
    [starting, setStarting] = useState<Suggestion | null>(null);
  const load = useCallback(
    () =>
      api<Suggestions>("/runbooks/suggest?" + query)
        .then((d) => {
          setData(d);
          setError("");
        })
        .catch((e) => setError(message(e))),
    [query],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/runbooks", "api:/runbook-runs"], load);
  if (!data && !error) return null;
  if (data && data.runbooks.length === 0 && data.runs.length === 0) return null;
  return (
    <Panel title="Runbooks" flush>
      <ErrorBox error={error} />
      {data && data.runs.length > 0 && (
        <ul className="inc-list rb-runs" aria-label="Runs">
          {data.runs.map((r) => (
            <RunRow key={r.id} run={r} />
          ))}
        </ul>
      )}
      {data && data.runbooks.length > 0 && (
        <ul className="inc-list" aria-label="Suggested Runbooks">
          {data.runbooks.map((b) => (
            <li key={b.runbookId} className="rb-suggestion">
              <BookOpenCheck size={14} aria-hidden="true" />{" "}
              <a href={runbookHash(b.runbookId)}>{b.name}</a>{" "}
              <small>{b.reason}</small>
              {b.can.includes("run") && (
                <button
                  type="button"
                  className="small"
                  onClick={() => setStarting(b)}
                >
                  Start Run
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {starting && (
        <StartRun
          runbook={{ id: starting.runbookId, name: starting.name }}
          subject={subject}
          incident={incident}
          onClose={() => setStarting(null)}
        />
      )}
    </Panel>
  );
}
