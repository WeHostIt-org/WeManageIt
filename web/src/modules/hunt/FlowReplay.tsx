// Flow Replay in Hunt (docs/SECURITY-BEHAVIOUR.md#flow-replay): who a
// Server talked to over time, slot by slot, from the flows the agents
// collect. Read-only: nothing here changes a Server or a rule.
import { useState } from "react";
import { Play } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { Empty, ErrorBox, Field } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import {
  bytesText,
  replayRange,
  type FlowReplay as Replay,
} from "../detections/behaviourModel";

const windows = [
  { hours: 1, label: "Last Hour" },
  { hours: 6, label: "Last 6 Hours" },
  { hours: 24, label: "Last Day" },
  { hours: 72, label: "Last 3 Days" },
  { hours: 168, label: "Last 7 Days" },
];

function startFromHash(): { server: string; peer: string } {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return { server: q.get("replay") ?? "", peer: q.get("peer") ?? "" };
}

export default function FlowReplay({ servers }: { servers: Environment[] }) {
  const start = startFromHash();
  const [server, setServer] = useState(start.server),
    [peer, setPeer] = useState(start.peer),
    [hours, setHours] = useState(6),
    [replay, setReplay] = useState<Replay | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function run() {
    setBusy(true);
    try {
      const { from, to } = replayRange(hours);
      const q = new URLSearchParams({ server, from, to });
      if (peer.trim()) q.set("peer", peer.trim());
      setReplay(await api<Replay>(`/hunt/flow-replay?${q.toString()}`));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title="Flow Replay">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void run();
        }}
      >
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Server" required>
            <select value={server} onChange={(e) => setServer(e.target.value)}>
              <option value="">Choose a Server</option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Window">
            <select
              value={hours}
              onChange={(e) => setHours(Number(e.target.value))}
            >
              {windows.map((w) => (
                <option key={w.hours} value={w.hours}>
                  {w.label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Peer" hint="One address; empty shows every peer.">
            <input
              value={peer}
              spellCheck={false}
              onChange={(e) => setPeer(e.target.value)}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="submit" className="primary" disabled={!server || busy}>
            <Play size={16} aria-hidden="true" /> Replay
          </button>
          <HelpTip as="span" doc="security-behaviour">
            At most 25 peers a slot, busiest first. Over a day reads the hourly
            roll-up. Read-only.
          </HelpTip>
        </div>
      </form>
      {replay &&
        (replay.slots.length === 0 ? (
          <Empty title="No Flows">
            No flows for this Server in the window. Flows come from the agents
            when Firewall Management collects traffic.
          </Empty>
        ) : (
          <>
            <p className="help-text">
              {replay.slots.length} slots of {replay.slotMinutes}{" "}
              {replay.slotMinutes === 1 ? "minute" : "minutes"}
              {replay.truncated && (
                <>
                  {" "}
                  <Status tone="warn">Truncated</Status>
                </>
              )}
            </p>
            <div className="table-scroll">
              <table aria-label="Flow replay">
                <thead>
                  <tr>
                    <th>Slot</th>
                    <th>Peer</th>
                    <th>Direction</th>
                    <th>Port</th>
                    <th>Process</th>
                    <th>Connections</th>
                    <th>In</th>
                    <th>Out</th>
                  </tr>
                </thead>
                <tbody>
                  {replay.slots.flatMap((s) =>
                    s.peers.map((p, i) => (
                      <tr key={s.at + p.peer + p.port + p.direction + i}>
                        <td>{i === 0 ? formatDateTime(s.at) : ""}</td>
                        <td>
                          <code>{p.peer}</code>
                        </td>
                        <td>{p.direction === "out" ? "Out" : "In"}</td>
                        <td>{p.port || "-"}</td>
                        <td>{p.process || "-"}</td>
                        <td>{p.connections.toLocaleString()}</td>
                        <td>{bytesText(p.bytesIn)}</td>
                        <td>{bytesText(p.bytesOut)}</td>
                      </tr>
                    )),
                  )}
                </tbody>
              </table>
            </div>
          </>
        ))}
    </Panel>
  );
}
