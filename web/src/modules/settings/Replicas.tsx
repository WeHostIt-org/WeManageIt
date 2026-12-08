import { useEffect, useState } from "react";
import { Server } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, TableWrap } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import { poll } from "../../lib/poll";
import { currentEdition } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";

type Replica = {
  id: string;
  url: string;
  role: string;
  version: string;
  startedAt: string;
  seenAt: string;
  current: boolean;
  stale: boolean;
};
type List = {
  replicas: Replica[] | null;
  current: string;
  highAvailability: boolean;
};

// Replicas lists the Cores sharing the database: with WMI_HA=on, one is
// active and the others are standbys that forward requests to it and take
// over when it stops.
export function Replicas() {
  const [list, setList] = useState<List | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    const load = () =>
      api<List>("/instance/replicas")
        .then((v) => {
          if (!live) return;
          setList(v);
          setError("");
        })
        .catch((e) => live && setError(message(e)));
    void load();
    const stopT = poll(load, 10000);
    return () => {
      live = false;
      stopT();
    };
  }, []);
  if (!list) return <ErrorBox error={error} />;
  const replicas = list.replicas ?? [],
    live = replicas.filter((r) => !r.stale),
    standbys = live.filter((r) => r.role === "standby").length,
    versions = new Set(live.map((r) => r.version));
  return (
    <section className="panel" aria-label="Core replicas">
      <h3>
        <Server size={20} />
        Core Replicas
      </h3>
      {list.highAvailability ? (
        <p className="muted">
          <HelpTip as="span" doc="settings.replicas">
            One Core is active. Standbys forward every request to it and take
            over within seconds when it stops.
          </HelpTip>{" "}
          {standbys === 0
            ? `No standby is running, so a failure stops ${currentEdition().product} until the active Core restarts.`
            : `${standbys} ${standbys === 1 ? "standby is" : "standbys are"} ready to take over.`}
        </p>
      ) : (
        <p className="muted">
          One Core serves this installation.{" "}
          <HelpTip as="span" doc="settings.replicas">
            To keep {currentEdition().product} running when it stops, run more
            Cores on the same database with <code>WMI_HA=on</code> and the same
            master key.
          </HelpTip>
        </p>
      )}
      <ErrorBox error={error} />
      {versions.size > 1 && (
        <p role="status">
          <Status tone="warn">
            The Cores run different versions ({[...versions].join(", ")}).
            Upgrade them all so a takeover keeps the same behaviour.
          </Status>
        </p>
      )}
      <TableWrap>
        <table aria-label="Core replicas">
          <thead>
            <tr>
              <th>CORE</th>
              <th>ROLE</th>
              <th>VERSION</th>
              <th>STARTED</th>
              <th>LAST SEEN</th>
            </tr>
          </thead>
          <tbody>
            {replicas.map((r) => (
              <tr key={r.id}>
                <td>
                  <span className="mono">{r.url || "This Core"}</span>
                  {r.current && (
                    <small className="muted"> · answered this request</small>
                  )}
                </td>
                <td>
                  {r.stale ? (
                    <Status tone="bad">Not responding</Status>
                  ) : r.role === "active" ? (
                    <Status tone="good">Active</Status>
                  ) : (
                    <Status tone="neutral">Standby</Status>
                  )}
                </td>
                <td className="mono">{r.version}</td>
                <td>
                  <Ago at={r.startedAt} />
                </td>
                <td>
                  <Ago at={r.seenAt} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </section>
  );
}
