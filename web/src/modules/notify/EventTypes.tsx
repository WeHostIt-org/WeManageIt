import { useState } from "react";
import { ErrorBox, TableWrap } from "../../components/ui";
import { message } from "../../lib/api";
import { ListState } from "../../components/ListState";
import { Panel, ResourceHeader, Status } from "../../components/workspace";
import { useList } from "../../lib/liststate";
import {
  levels,
  matchExtras,
  originLabels,
  routesTaking,
  type EventType,
  type Route,
} from "./routesModel";

// Event Types (docs/NOTIFICATIONS.md#event-types): every type routes and
// templates can select, and the routes that take each. Read only: types
// come from WeManageIt, plugins and sources.

const routeHref = (r: Route) => `#Routes?route=${encodeURIComponent(r.id)}`;

export default function EventTypes({ title }: { title: string }) {
  const types = useList<EventType[]>("/notify/event-types"),
    routes = useList<Route[]>("/notify/routes"),
    sources = useList<{ id: string; name: string }[]>("/notify/sources");
  const [text, setText] = useState(""),
    [origin, setOrigin] = useState(""),
    [use, setUse] = useState("");
  const names = Object.fromEntries(
    (sources.data ?? []).map((s) => [s.id, s.name]),
  );
  const q = text.trim().toLowerCase();
  const rows = (types.data ?? []).map((t) => ({
    ...t,
    routes: routesTaking(t, routes.data ?? []),
  }));
  const shown = rows.filter(
    (t) =>
      (!origin || t.origin === origin) &&
      (!use || t.routes.some((r) => r.enabled) === (use === "used")) &&
      (!q || `${t.key} ${t.label} ${t.description}`.toLowerCase().includes(q)),
  );
  const unused = rows.filter((t) => !t.routes.some((r) => r.enabled)).length;
  return (
    <div className="workspace-page notify-page">
      <ResourceHeader
        title={title}
        meta="Every type of event that routes and templates can select, and the routes that take it."
      />
      <ErrorBox error={routes.error ? message(routes.error) : ""} />
      <div className="toolbar notify-filters">
        <label>
          Search{" "}
          <input
            type="search"
            placeholder="Search event types"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </label>
        <label>
          Comes From{" "}
          <select value={origin} onChange={(e) => setOrigin(e.target.value)}>
            <option value="">All</option>
            {Object.entries(originLabels).map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </label>
        <label>
          Routes{" "}
          <select value={use} onChange={(e) => setUse(e.target.value)}>
            <option value="">All</option>
            <option value="used">Taken by an Enabled Route</option>
            <option value="unused">No Enabled Route</option>
          </select>
        </label>
      </div>
      <Panel
        title="Event Types"
        action={
          types.data && routes.data ? (
            <span className="muted">
              {shown.length} shown, {unused} not taken by an enabled route
            </span>
          ) : undefined
        }
        flush
      >
        <ListState
          read={types}
          loading="Loading event types…"
          empty={<p className="notify-pad">No event types yet.</p>}
        >
          {shown.length === 0 ? (
            <p className="notify-pad">No event types match the filters.</p>
          ) : (
            <TableWrap>
              <table
                className="notify-table notify-rows"
                aria-label="Event types"
              >
                <thead>
                  <tr>
                    <th>Event Type</th>
                    <th>Comes From</th>
                    <th>Default Level</th>
                    <th>Routes</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((t) => (
                    <tr key={t.key}>
                      <td>
                        <strong>{t.label || t.key}</strong>{" "}
                        {t.label && t.label !== t.key && (
                          <code className="notify-small">{t.key}</code>
                        )}
                        {t.description && (
                          <div className="muted notify-small">
                            {t.description}
                          </div>
                        )}
                      </td>
                      <td>
                        <span className="update-chip">
                          {originLabels[t.origin] ?? t.origin}
                        </span>
                      </td>
                      <td>
                        {levels.find(([id]) => id === t.defaultSeverity)?.[1] ??
                          t.defaultSeverity}
                      </td>
                      <td>
                        {!routes.data ? (
                          <span className="muted">
                            {routes.error ? "Not known" : "Loading…"}
                          </span>
                        ) : t.routes.length === 0 ? (
                          <span className="muted">No route</span>
                        ) : (
                          <ul className="notify-type-routes">
                            {t.routes.map((r) => {
                              const only = matchExtras(r.match, names);
                              return (
                                <li key={r.id}>
                                  <a href={routeHref(r)}>{r.name}</a>
                                  {!r.enabled && (
                                    <>
                                      {" "}
                                      <Status tone="neutral">Off</Status>
                                    </>
                                  )}
                                  {only && (
                                    <span className="muted notify-small">
                                      {" "}
                                      {only}
                                    </span>
                                  )}
                                </li>
                              );
                            })}
                          </ul>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </ListState>
      </Panel>
    </div>
  );
}
