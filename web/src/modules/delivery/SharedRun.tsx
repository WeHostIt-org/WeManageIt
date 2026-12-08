import { useEffect, useState } from "react";
import { Brand, Badge, ErrorBox } from "../../components/ui";
import { failure, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";

type Shared = {
  label: string;
  state: string;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  output: string;
  result?: unknown;
  expiresAt: string;
};

/** A run shared by public link: readable without signing in. */
export default function SharedRun({ token }: { token: string }) {
  const [run, setRun] = useState<Shared | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const res = await fetch("/run-links/" + encodeURIComponent(token), {
          credentials: "omit",
        });
        const data = await res.json();
        if (!res.ok)
          throw failure(
            data.error || "This link expired or was revoked",
            data,
            res.headers,
          );
        if (!live) return;
        setRun(data);
        setError("");
        if (data.state === "pending" || data.state === "running")
          timer = setTimeout(load, 2000);
      } catch (e) {
        if (live) setError(e instanceof Error ? message(e) : String(e));
      }
    }
    void load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [token]);
  return (
    <main className="shared-run">
      <Brand />
      <ErrorBox error={error} />
      {run && (
        <article className="panel">
          <div className="job-detail-heading">
            <h1>{run.label}</h1>
            <Badge
              tone={
                run.state === "succeeded"
                  ? "good"
                  : run.state === "failed"
                    ? "bad"
                    : "warn"
              }
            >
              {run.state}
            </Badge>
          </div>
          <p className="muted">
            Queued {formatDateTime(run.createdAt)}
            {run.finishedAt
              ? " · finished " + formatDateTime(run.finishedAt)
              : ""}{" "}
            · this link works until {formatDateTime(run.expiresAt)}
          </p>
          <pre className="log-output" aria-label="Output">
            {run.output || "No output."}
          </pre>
          {run.result !== undefined && run.result !== null && (
            <>
              <h2>Result</h2>
              <pre className="log-output" aria-label="Result">
                {JSON.stringify(run.result, null, 2)}
              </pre>
            </>
          )}
        </article>
      )}
    </main>
  );
}
