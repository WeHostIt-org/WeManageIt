import { useState } from "react";
import { ListState } from "../../components/ListState";
import { Empty, TableWrap } from "../../components/ui";
import { useList } from "../../lib/liststate";
import { RefSelect } from "./dialogs";
import {
  lanes,
  nodeHeight,
  nodeWidth,
  place,
  side,
  title,
  type Elevation,
  type NetObject,
  type Page,
  type Topology,
} from "./model";

// ElevationPanel draws a rack from the front and the rear, one row a unit.
export function ElevationPanel({
  rack,
  onClose,
}: {
  rack: NetObject;
  onClose: () => void;
}) {
  const read = useList<Elevation>(`/ipam/racks/${rack.id}/elevation`, {
    isEmpty: () => false,
  });
  const e = read.data;
  return (
    <section className="panel" aria-label={"Elevation of " + rack.name}>
      <div className="panel-heading">
        <h2>{rack.name}</h2>
        <button type="button" onClick={onClose}>
          Close Elevation
        </button>
      </div>
      <ListState read={read} loading="Loading the rack" empty={null}>
        {e && (
          <>
            <p className="muted">
              {e.used} of {e.units} units used
              {e.power.length > 0 &&
                `, fed by ${e.power.map((p) => p.name).join(", ")}`}
              .
            </p>
            <div className="net-rack">
              {(["front", "rear"] as const).map((face) => (
                <table key={face} aria-label={title(face) + " of the rack"}>
                  <caption>{title(face)}</caption>
                  <thead className="net-hidden">
                    <tr>
                      <th>Unit</th>
                      <th>Device</th>
                    </tr>
                  </thead>
                  <tbody>
                    {side(e, face).map((c) => (
                      <tr
                        key={c.unit}
                        className={c.slot ? "net-taken-unit" : undefined}
                        style={{ height: c.height * 28 }}
                      >
                        <th scope="row">
                          {c.height > 1
                            ? `${c.unit}-${c.unit + c.height - 1}`
                            : c.unit}
                        </th>
                        <td>
                          {c.slot ? (
                            <>
                              <strong>{c.slot.name}</strong>{" "}
                              <span className="muted">
                                {title(String(c.slot.values.role))}
                              </span>
                            </>
                          ) : (
                            <span className="muted">Free</span>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              ))}
            </div>
            {e.loose.length > 0 && (
              <p>Also in this rack: {e.loose.map((d) => d.name).join(", ")}.</p>
            )}
          </>
        )}
      </ListState>
    </section>
  );
}

// TopologyPanel draws what is connected to what, and lists it as well.
export function TopologyPanel() {
  const [site, setSite] = useState("");
  const read = useList<Topology>(
    "/ipam/topology" + (site ? "?site=" + site : ""),
    { isEmpty: (t) => !t.nodes.length },
  );
  const t = read.data;
  const map = t && place(t);
  const at = new Map(map?.nodes.map((n) => [n.id, n]));
  const name = (id: string) => at.get(id)?.name ?? "";
  return (
    <section className="panel" aria-label="Map">
      <div className="panel-heading">
        <h2>Map</h2>
      </div>
      <div className="toolbar">
        <RefSelect
          aria-label="Site"
          kind="sites"
          value={site}
          none="Every Site"
          onChange={setSite}
        />
      </div>
      <ListState
        read={read}
        loading="Loading the map"
        empty={
          <Empty title="Nothing to Draw">
            Devices show here, joined by their cables and by what agents see.
          </Empty>
        }
      >
        {t && map && (
          <>
            {t.truncated && (
              <p className="notice" role="note">
                Only the first 500 devices are drawn. Choose a site to see its
                own.
              </p>
            )}
            <div
              className="net-map"
              tabIndex={0}
              role="region"
              aria-label="Drawing of the network"
            >
              <svg
                width={map.width}
                height={map.height}
                viewBox={`0 0 ${map.width} ${map.height}`}
                role="img"
                aria-label={`${t.nodes.length} devices and ${t.links.length} links. They are listed below.`}
              >
                {t.links.map((l, i) => {
                  const a = at.get(l.a),
                    b = at.get(l.b);
                  if (!a || !b) return null;
                  return (
                    <line
                      key={i}
                      className={"net-link " + l.kind}
                      x1={a.x + nodeWidth / 2}
                      y1={a.y + nodeHeight / 2}
                      x2={b.x + nodeWidth / 2}
                      y2={b.y + nodeHeight / 2}
                    />
                  );
                })}
                {map.nodes.map((n) => (
                  <g key={n.id} className="net-node">
                    <title>{`${n.name}, ${title(n.role)}${n.site ? ", " + n.site : ""}`}</title>
                    <rect
                      x={n.x}
                      y={n.y}
                      width={nodeWidth}
                      height={nodeHeight}
                      rx={7}
                    />
                    <text x={n.x + nodeWidth / 2} y={n.y + 18}>
                      {n.name.length > 18 ? n.name.slice(0, 17) + "…" : n.name}
                    </text>
                    <text
                      className="muted"
                      x={n.x + nodeWidth / 2}
                      y={n.y + 35}
                    >
                      {title(n.role)}
                    </text>
                  </g>
                ))}
              </svg>
            </div>
            <p className="muted">
              Solid lines are cables. Dashed lines join devices that saw each
              other on the network in the last 7 days.
            </p>
            {t.links.length > 0 && (
              <TableWrap>
                <table aria-label="Links">
                  <thead>
                    <tr>
                      <th>From</th>
                      <th>To</th>
                      <th>Known From</th>
                    </tr>
                  </thead>
                  <tbody>
                    {t.links.map((l, i) => (
                      <tr key={i}>
                        <td>
                          <strong>{name(l.a)}</strong>
                          <small>{l.aInterface}</small>
                        </td>
                        <td>
                          <strong>{name(l.b)}</strong>
                          <small>{l.bInterface}</small>
                        </td>
                        <td>
                          {l.kind === "cable"
                            ? "Cable" + (l.label ? " " + l.label : "")
                            : "Seen by an Agent"}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </>
        )}
      </ListState>
    </section>
  );
}

// VLANMap shows which numbers of each group are used, for what, and which
// are free.
export function VLANMap() {
  const vlans = useList<Page>("/ipam/objects/vlans?limit=1000", {
    isEmpty: (p) => !p.items.length,
  });
  const prefixes = useList<Page>("/ipam/objects/prefixes?limit=1000", {
    isEmpty: () => false,
  });
  const nets = new Map<string, string[]>();
  for (const p of prefixes.data?.items ?? []) {
    const id = String(p.values.vlan ?? "");
    if (id) nets.set(id, [...(nets.get(id) ?? []), p.name]);
  }
  const groups = new Map<string, NetObject[]>();
  for (const v of vlans.data?.items ?? []) {
    const g = v.refs.group?.name ?? "";
    groups.set(g, [...(groups.get(g) ?? []), v]);
  }
  if (!vlans.data?.items.length) return null;
  return (
    <section className="panel" aria-label="VLAN map">
      <div className="panel-heading">
        <h2>VLAN Map</h2>
      </div>
      <div className="net-rack net-lanes">
        {[...groups]
          .sort(([a], [b]) => a.localeCompare(b))
          .map(([group, list]) => (
            <table key={group} aria-label={group || "Without a group"}>
              <caption>{group || "Without a Group"}</caption>
              <thead className="net-hidden">
                <tr>
                  <th>Number</th>
                  <th>VLAN and Prefixes</th>
                </tr>
              </thead>
              <tbody>
                {lanes(list).map((l) => (
                  <tr
                    key={l.from}
                    className={l.vlan ? "net-taken-unit" : undefined}
                  >
                    <th scope="row">
                      {l.from === l.to ? l.from : `${l.from}-${l.to}`}
                    </th>
                    <td>
                      {l.vlan ? (
                        <>
                          <strong>{l.vlan.name}</strong>{" "}
                          <span className="muted mono">
                            {nets.get(l.vlan.id)?.join(", ")}
                          </span>
                        </>
                      ) : (
                        <span className="muted">Free</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          ))}
      </div>
    </section>
  );
}
