// The standing of networks and countries (docs/FIREWALL.md#threat-intel).
import { useCallback, useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import {
  groupName,
  standingText,
  type GroupReputation,
  type GroupsView,
} from "./insight";

const shownFirst = 10;

function Groups({
  title,
  noun,
  list,
}: {
  title: string;
  noun: string;
  list: GroupReputation[];
}) {
  const [all, setAll] = useState(false);
  return (
    <Panel title={title} flush>
      {list.length === 0 ? (
        <p className="panel-note">No public addresses in this period.</p>
      ) : (
        <>
          <div className="table-scroll">
            <table aria-label={title + " and their standing"}>
              <thead>
                <tr>
                  <th>{noun}</th>
                  <th>Standing</th>
                  <th>Bad Addresses</th>
                  <th>Refused</th>
                </tr>
              </thead>
              <tbody>
                {(all ? list : list.slice(0, shownFirst)).map((g) => {
                  const st = standingText(g.standing);
                  return (
                    <tr key={g.name}>
                      <td>
                        {groupName(g.name)}
                        {g.label && <div className="muted">{g.label}</div>}
                      </td>
                      <td>
                        <Status tone={st.tone}>{st.text}</Status>
                        {g.feeds.length > 0 && (
                          <div className="muted">{g.feeds.join(", ")}</div>
                        )}
                      </td>
                      <td>
                        {g.bad.toLocaleString()} of{" "}
                        {g.addresses.toLocaleString()}
                      </td>
                      <td>{g.refused.toLocaleString()}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {list.length > shownFirst && (
            <div className="toolbar">
              <button type="button" onClick={() => setAll((v) => !v)}>
                {all ? "Show Fewer" : `Show All ${list.length}`}
              </button>
            </div>
          )}
        </>
      )}
    </Panel>
  );
}

export function StandingPanels() {
  const [view, setView] = useState<GroupsView | null>(null),
    [hours, setHours] = useState(24),
    [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setView(
        await api<GroupsView>(`/firewall/threat-intel/groups?hours=${hours}`),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [hours]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/firewall/threat"], load);
  if (!view) return <ErrorBox error={error} />;
  if (!view.geoip)
    return (
      <p className="notice" role="note">
        Turn on GeoIP in Settings to see how networks and countries behave.
      </p>
    );
  return (
    <>
      <ErrorBox error={error} />
      <div className="toolbar">
        <label className="inline-field">
          Networks and Countries{" "}
          <select
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          >
            <option value={1}>Last Hour</option>
            <option value={24}>Last 24 Hours</option>
            <option value={168}>Last 7 Days</option>
          </select>
        </label>
      </div>
      <div className="workspace-columns">
        <Groups title="Networks" noun="Network" list={view.networks} />
        <Groups title="Countries" noun="Country" list={view.countries} />
      </div>
      <p className="help-text">
        From the addresses your Servers saw. A bad address was refused, banned
        or listed by a feed. Nothing is blocked because of these lists.
        {view.partial && " Only the 50,000 busiest addresses were counted."}
      </p>
    </>
  );
}
