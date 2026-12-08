import { useEffect, useState } from "react";
import { ErrorBox } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { api, message } from "../../lib/api";
import {
  beatStatus,
  ms,
  quorumLabel,
  statusTone,
  statusWord,
  whereLabel,
  type MonitorVantage,
} from "./model";
import { currentEdition } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";

// MonitorChecks shows each vantage point's latest result for a monitor and
// how they last agreed.
export default function MonitorChecks({
  id,
  lastCheck,
}: {
  id: string;
  lastCheck: string | null;
}) {
  const [v, setV] = useState<MonitorVantage | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api<MonitorVantage>(`/uptime/monitors/${id}/vantage`)
      .then((x) => {
        setV(x);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [id, lastCheck]);
  if (!v) return <ErrorBox error={error} />;
  const d = v.decision;
  return (
    <div className="workspace-stack">
      <ErrorBox error={error} />
      <Panel
        title="Vantage Points"
        flush
        meta={`${whereLabel[v.where]}${v.where === "core" ? "" : " · " + quorumLabel[v.quorum].split(":")[0] + " must fail"}`}
      >
        <div className="table-scroll">
          <table className="st-table">
            <thead>
              <tr>
                <th scope="col">Vantage point</th>
                <th scope="col">Latest result</th>
                <th scope="col">When</th>
                <th scope="col" className="num">
                  Response
                </th>
                <th scope="col">Message</th>
              </tr>
            </thead>
            <tbody>
              {v.points.map((p) => (
                <tr key={p.id}>
                  <th scope="row">
                    {p.name}
                    <span className="st-target">
                      {p.id === "core"
                        ? `${currentEdition().product} itself`
                        : [
                            p.online ? "online" : "offline",
                            p.fresh ? "fresh" : "not fresh: no answer",
                            p.assigned ? "" : "no longer assigned",
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                    </span>
                  </th>
                  <td>
                    {p.status === null ? (
                      <Status tone="unknown">No result yet</Status>
                    ) : (
                      <Status tone={statusTone[beatStatus(p.status)]}>
                        {statusWord[beatStatus(p.status)]}
                      </Status>
                    )}
                    {p.late && <span className="st-target">arrived late</span>}
                  </td>
                  <td>{p.at ? <Ago at={p.at} /> : "—"}</td>
                  <td className="num">{ms(p.latencyMs)}</td>
                  <td className="st-message">{p.message || "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {v.where === "core" ? (
          <p className="st-quiet st-decision">
            Only {currentEdition().product} checks this monitor.{" "}
            <HelpTip as="span" doc="status">
              Choose agents under Settings → Vantage points so outages are
              confirmed before anyone is told.
            </HelpTip>
          </p>
        ) : (
          <HelpTip
            doc="status"
            keep={v.degraded}
            className="st-quiet st-decision"
          >
            <HelpTip as="span" doc="status">
              An agent counts while it is online and its result is at most twice
              the interval plus 30 seconds old.
            </HelpTip>
            {v.degraded &&
              ` ${currentEdition().product}'s network is degraded: its own failures do not count now.`}
          </HelpTip>
        )}
      </Panel>
      {d && v.decisionAt && (
        <Panel title="Last Decision" meta={<Ago at={v.decisionAt} />}>
          <p className="st-verdict">
            {d.note === "path" ? (
              <Status tone="warn">
                Up: {currentEdition().product}'s path is failing, agents confirm
                it is up
              </Status>
            ) : d.result === "down" ? (
              <Status tone="bad">
                Down,{" "}
                {d.note === "verified"
                  ? "verified by the vantage points"
                  : "not verified: agents could not answer"}
              </Status>
            ) : (
              <Status tone="good">Up from the agents</Status>
            )}
          </p>
          <ul className="st-list st-canaries">
            {[...(d.core ? [d.core] : []), ...d.agents].map((p) => (
              <li key={p.id}>
                <span>
                  <strong>{p.name}</strong>
                  <small>{p.message || "—"}</small>
                </span>
                <Status tone={p.up ? "good" : "bad"}>
                  {p.up ? "Up" : "Down"}
                </Status>
                <small>
                  <Ago at={p.at} />
                </small>
              </li>
            ))}
          </ul>
        </Panel>
      )}
    </div>
  );
}
