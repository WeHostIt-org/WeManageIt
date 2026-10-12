import { useEffect, useState } from "react";
import { Radio } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox } from "../../components/ui";

type Status = {
  streaming: boolean;
  streamedAt: string | null;
  polling: string;
  polledAt: string | null;
  stale: boolean;
  note: string;
  retentionDays: number;
  events: {
    kind: string;
    at: string;
    actor: string;
    action: string;
    detail: Record<string, unknown>;
    source: string;
  }[];
};

const when = (s: string | null) => (s ? new Date(s).toLocaleString() : "never");

// PangolinEvents shows Pangolin's health changes and access and
// administrative events, streamed or polled, and how fresh they are.
// Health problems are Alerters' alerts; events are history, not alerts.
export function PangolinEvents({ connectionId }: { connectionId: string }) {
  const [status, setStatus] = useState<Status | null>(null),
    [error, setError] = useState(""),
    [note, setNote] = useState("");
  function load() {
    void api<Status>(`/pangolin/connections/${connectionId}/events`)
      .then(setStatus)
      .catch((e) => setError(message(e)));
  }
  useEffect(load, [connectionId]);
  async function stream() {
    try {
      await api(
        `/pangolin/connections/${connectionId}/events/stream`,
        "POST",
        {},
      );
      setNote("Pangolin now streams events here.");
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!status) return <ErrorBox error={error} />;
  return (
    <section className="panel" aria-label="Pangolin events">
      <div className="toolbar">
        <h3>Events</h3>
        {!status.streaming && (
          <button onClick={() => void stream()}>
            <Radio size={16} />
            Stream events here
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {note && <p role="status">{note}</p>}
      <p className="muted" aria-label="Event sources">
        {status.streaming
          ? `Streamed (last ${when(status.streamedAt)})`
          : "Not streamed"}{" "}
        · Polling the action log:{" "}
        {status.polling === "available"
          ? `last ${when(status.polledAt)}`
          : "not in this edition"}{" "}
        · kept {status.retentionDays} days
        {status.stale && (
          <>
            {" "}
            <Badge tone="warn">stale</Badge>
          </>
        )}
      </p>
      {status.note && (
        <p className="notice" role="note">
          {status.note}
        </p>
      )}
      <div className="table-wrap">
        <table aria-label="Pangolin event list">
          <thead>
            <tr>
              <th>When</th>
              <th>Kind</th>
              <th>Who</th>
              <th>What</th>
            </tr>
          </thead>
          <tbody>
            {status.events.slice(0, 50).map((e, i) => (
              <tr key={i}>
                <td>{new Date(e.at).toLocaleString()}</td>
                <td>
                  <Badge tone={e.kind === "health" ? "warn" : "neutral"}>
                    {e.kind}
                  </Badge>
                </td>
                <td>{e.actor}</td>
                <td>
                  {e.action}
                  {e.kind === "health" &&
                    typeof e.detail.object === "string" &&
                    ` · ${e.detail.object}`}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
