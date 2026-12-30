// The posture score on the Overview and the engine catalog
// (docs/FIREWALL.md#posture-score, docs/FIREWALL-ENGINES.md).
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import {
  capabilityText,
  reachedText,
  scoreTone,
  worstReasons,
  type EngineInfo,
  type Posture,
} from "./insight";

export function PosturePanel({
  posture,
  onOpen,
}: {
  posture: Posture;
  onOpen: (id: string) => void;
}) {
  if (posture.score === null) return null;
  const reasons = worstReasons(posture),
    all = posture.servers.reduce((n, s) => n + s.reasons.length, 0);
  return (
    <Panel
      title="Posture Score"
      detail={
        "The average of the Servers read. 100 means nothing was found." +
        (posture.unscored
          ? ` ${posture.unscored} not read yet, so not counted.`
          : "")
      }
    >
      <div className="fw-score">
        <p>
          <strong>{posture.score}</strong> of 100{" "}
          <Status tone={scoreTone(posture.score)}>
            {posture.score >= 85
              ? "Good"
              : posture.score >= 60
                ? "Needs Attention"
                : "Weak"}
          </Status>
        </p>
        {reasons.length ? (
          <ul className="plain-list">
            {reasons.map((r) => (
              <li key={r.environmentId + r.kind}>
                <button
                  type="button"
                  className="link-button"
                  onClick={() => onOpen(r.environmentId)}
                >
                  {r.server}
                </button>
                : {r.text} <span className="muted">-{r.points}</span>
              </li>
            ))}
            {all > reasons.length && (
              <li className="muted">
                And {all - reasons.length} more, on each Server's own page under
                Investigate.
              </li>
            )}
          </ul>
        ) : (
          <p className="panel-note">Nothing lowers the score.</p>
        )}
      </div>
      <a className="button" href="#Firewall?tab=exposure">
        Open Exposure
      </a>
    </Panel>
  );
}

/** EngineCatalog lists what WeManageIt can do with each engine. */
export function EngineCatalog() {
  const [list, setList] = useState<EngineInfo[] | null>(null),
    [open, setOpen] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    if (!open || list) return;
    api<EngineInfo[]>("/firewall/engines")
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [open, list]);
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>What Each Engine Can Do</summary>
      <ErrorBox error={error} />
      {list && (
        <div className="table-scroll">
          <table aria-label="What each firewall engine can do">
            <thead>
              <tr>
                <th>Engine</th>
                <th>Reached</th>
                <th>WeManageIt Can</th>
                <th>Freshness</th>
              </tr>
            </thead>
            <tbody>
              {list.map((e) => (
                <tr key={e.id}>
                  <td>{e.label}</td>
                  <td>{e.available ? reachedText(e.reached) : "-"}</td>
                  <td>
                    {e.available ? (
                      capabilityText(e.capabilities)
                    ) : (
                      <span className="muted">Not supported yet</span>
                    )}
                  </td>
                  <td>{e.freshness || "-"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </details>
  );
}
