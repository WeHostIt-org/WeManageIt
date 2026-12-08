import { Button } from "../../components/Button";
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, Empty, ErrorBox, TableWrap } from "../../components/ui";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Delivery = {
  id: number;
  alertId: number;
  alertTitle: string;
  level: string;
  alerter: string;
  event: string;
  state: "pending" | "failed" | "exhausted" | "sent";
  attempts: number;
  maxAttempts: number;
  nextAttempt: string | null;
  lastError: string;
  createdAt: string;
  sentAt: string | null;
};
type List = {
  pending: number;
  failed: number;
  exhausted: number;
  deliveries: Delivery[];
};

const tones: Record<Delivery["state"], string> = {
  pending: "neutral",
  failed: "warn",
  exhausted: "bad",
  sent: "good",
};

// Deliveries shows administrators how notifications to Channels are
// going: waiting, retrying with backoff, given up, or sent, and retries
// those that failed.
export function Deliveries() {
  const [state, setState] = useState("unsent"),
    [list, setList] = useState<List | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<List>(`/alert-deliveries?state=${state}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [state]);
  async function retry(d: Delivery) {
    try {
      await api(`/alert-deliveries/${d.id}/retry`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section aria-label="Deliveries">
      <ErrorBox error={error} />
      <div className="toolbar">
        <select
          aria-label="Deliveries to show"
          value={state}
          onChange={(e) => setState(e.target.value)}
        >
          <option value="unsent">Not sent yet</option>
          <option value="pending">Waiting</option>
          <option value="failed">Retrying</option>
          <option value="exhausted">Given up</option>
          <option value="sent">Sent</option>
        </select>
        {list && (
          <span className="muted" aria-label="Delivery counts">
            {list.pending} waiting · {list.failed} retrying · {list.exhausted}{" "}
            given up
          </span>
        )}
      </div>
      <HelpTip doc="alerts" className="muted small">
        A failed delivery is retried after 30 seconds, then twice as long each
        time up to an hour, at most {list?.deliveries[0]?.maxAttempts ?? 8}{" "}
        times; then it gives up until you retry it.
      </HelpTip>
      {list && list.deliveries.length === 0 ? (
        <Empty title="Nothing Here">No deliveries in this state.</Empty>
      ) : (
        <TableWrap>
          <table aria-label="Alert deliveries">
            <thead>
              <tr>
                <th>ALERT</th>
                <th>CHANNEL</th>
                <th>STATE</th>
                <th>ATTEMPTS</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {list?.deliveries.map((d) => (
                <tr key={d.id}>
                  <td>
                    <strong>
                      {d.event === "resolve" ? "Resolved: " : ""}
                      {d.alertTitle}
                    </strong>
                    {d.lastError && <small>{d.lastError}</small>}
                  </td>
                  <td>{d.alerter}</td>
                  <td>
                    <Badge tone={tones[d.state]}>{d.state}</Badge>
                    {d.nextAttempt && (
                      <small>next {formatDateTime(d.nextAttempt)}</small>
                    )}
                    {d.sentAt && <small>{formatDateTime(d.sentAt)}</small>}
                  </td>
                  <td>
                    {d.attempts} of {d.maxAttempts}
                  </td>
                  <td>
                    {(d.state === "failed" || d.state === "exhausted") && (
                      <Button
                        busyLabel="Retrying…"
                        className="text-button"
                        onClick={() => retry(d)}
                      >
                        Retry Now
                      </Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </section>
  );
}
