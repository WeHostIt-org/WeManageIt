import { useCallback, useEffect, useState } from "react";
import { DoorOpen, ExternalLink } from "lucide-react";
import { api } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Ago } from "../../components/workspace";
import type { TeleportServerAccess } from "./types";

// ServerTeleport is a Server's Teleport access: its nodes, latest sessions
// and their recordings in Teleport. It shows nothing while no Teleport node
// is matched to the Server.
export function ServerTeleport({ serverId }: { serverId: string }) {
  const [access, setAccess] = useState<TeleportServerAccess | null>(null);
  const path = "/servers/" + serverId + "/teleport";
  const load = useCallback(async () => {
    try {
      setAccess(await api<TeleportServerAccess>(path));
    } catch {
      setAccess(null);
    }
  }, [path]);
  useEffect(() => {
    setAccess(null);
    void load();
  }, [load]);
  useLive(["api:" + path, "api:/teleport/connections"], load);
  if (!access || access.nodes.length === 0) return null;
  return (
    <section className="panel" aria-labelledby="server-teleport-title">
      <div className="panel-heading">
        <h2 id="server-teleport-title">
          <DoorOpen size={18} aria-hidden="true" /> Teleport Access
        </h2>
      </div>
      <ul className="host-list">
        {access.nodes.map((n) => (
          <li key={n.connection + "/" + n.id}>
            <strong>{n.hostname}</strong>{" "}
            <span className="muted small">
              {n.connectionName} · {n.cluster}
              {n.version && " · Teleport " + n.version}
            </span>{" "}
            <a href={n.webUrl} target="_blank" rel="noreferrer">
              Open in Teleport <ExternalLink size={14} aria-hidden="true" />
            </a>
          </li>
        ))}
      </ul>
      {access.terminals.length > 0 && (
        <p className="muted small">
          Open a Teleport Terminal from Terminals › New Terminal.
        </p>
      )}
      <h3>Recent Sessions</h3>
      {access.sessions.length === 0 ? (
        <p className="muted">No Teleport sessions on this Server yet.</p>
      ) : (
        <table className="table">
          <thead>
            <tr>
              <th>User</th>
              <th>Login</th>
              <th>Started</th>
              <th>Ended</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {access.sessions.map((s) => (
              <tr key={s.connection + "/" + s.id}>
                <td>
                  {s.user}
                  {s.impersonator && (
                    <small className="muted"> via {s.impersonator}</small>
                  )}
                </td>
                <td>{s.login}</td>
                <td>
                  <Ago at={s.startedAt} />
                </td>
                <td>{s.endedAt ? <Ago at={s.endedAt} /> : "Running"}</td>
                <td>
                  <a href={s.recordingUrl} target="_blank" rel="noreferrer">
                    Recording <ExternalLink size={14} aria-hidden="true" />
                  </a>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
