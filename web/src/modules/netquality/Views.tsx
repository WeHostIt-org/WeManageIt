// Network Quality's matrix, map and link list. Each shows the same links:
// the map and the matrix are quick to scan, the list says everything in
// words.
import { useMemo, useState } from "react";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, TableWrap } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import FilterBar, { type Chip } from "../../components/FilterBar";
import {
  change,
  heat,
  loss,
  measures,
  methodLabels,
  ms,
  showValue,
  stateLabels,
  stateList,
  stateTones,
  valueOf,
  windows,
  type Group,
  type Link,
  type LinkState,
  type MatrixData,
  type Measure,
  type Route,
} from "./model";
import "./netquality.css";

const limitOf = (g: Group | undefined, m: Measure) =>
  !g
    ? 0
    : m === "p95"
      ? g.warnRttMs
      : m === "loss"
        ? g.warnLoss
        : g.warnJitterMs;

/** Matrix is a group's links over a window, sources down and targets
 * across, coloured against the group's thresholds. */
export function Matrix({
  groups,
  groupId,
  onGroup,
  onOpen,
}: {
  groups: Group[];
  groupId: string;
  onGroup: (id: string) => void;
  onOpen: (link: string) => void;
}) {
  const [window, setWindow] = useState("1h"),
    [measure, setMeasure] = useState<Measure>("p95");
  const group = groups.find((g) => g.id === groupId) ?? groups[0];
  const read = useList<MatrixData>(
    group ? `/network-quality/matrix?group=${group.id}&window=${window}` : null,
    {
      keep: "netquality-matrix",
      maxAge: 15_000,
      isEmpty: (d) => !d.cells.length,
    },
  );
  const data = read.data;
  const cells = useMemo(
    () =>
      new Map(
        (data?.cells ?? []).map((c) => [c.sourceId + " " + c.targetId, c]),
      ),
    [data],
  );
  const sources = useMemo(() => {
    const has = new Set((data?.cells ?? []).map((c) => c.sourceId));
    return (data?.nodes ?? []).filter((n) => has.has(n.id));
  }, [data]);
  const limit = limitOf(group, measure);
  return (
    <>
      <div className="nq-bar">
        <label>
          <span>Group</span>
          <select
            value={group?.id ?? ""}
            onChange={(e) => onGroup(e.target.value)}
          >
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          <span>Window</span>
          <select value={window} onChange={(e) => setWindow(e.target.value)}>
            {windows.map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </label>
        <label>
          <span>Show</span>
          <select
            value={measure}
            onChange={(e) => setMeasure(e.target.value as Measure)}
          >
            {measures.map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </label>
      </div>
      <ListState
        read={read}
        loading="Loading the matrix…"
        empty={
          <Empty title="Nothing Is Measured Yet">
            This group has no links between servers you can see, or its servers
            have not received their plan.
          </Empty>
        }
      >
        {data && (
          <>
            <p className="muted small">
              Rows measure columns. Each cell compares with the window before it
              {limit > 0
                ? `; the group's limit is ${showValue(limit, measure)}`
                : ""}
              .
            </p>
            <TableWrap label="Network matrix">
              <table className="nq-matrix">
                <thead>
                  <tr>
                    <th scope="col">
                      <span className="sr-only">Source</span>
                    </th>
                    {data.nodes.map((n) => (
                      <th scope="col" key={n.id} title={n.name}>
                        {n.name}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {sources.map((s) => (
                    <tr key={s.id}>
                      <th scope="row">{s.name}</th>
                      {data.nodes.map((t) => {
                        const c = cells.get(s.id + " " + t.id);
                        if (!c)
                          return (
                            <td key={t.id}>
                              <span className="nq-none">
                                <span aria-hidden="true">·</span>
                                <span className="sr-only">Not a link</span>
                              </span>
                            </td>
                          );
                        const v = valueOf(c.now, measure);
                        const silent =
                          c.state === "down" || c.state === "unreachable";
                        const moved = change(
                          v,
                          valueOf(c.before, measure),
                          (x) => showValue(x, measure),
                        );
                        return (
                          <td key={t.id}>
                            <button
                              type="button"
                              className="nq-cell"
                              data-state={c.state}
                              data-heat={
                                silent ? 4 : v === null ? 0 : heat(v, limit)
                              }
                              title={moved || undefined}
                              aria-label={`${s.name} to ${t.name}: ${showValue(v, measure)}, ${stateLabels[c.state]}${c.oneWay ? ", one way only" : ""}${moved ? ", " + moved : ""}`}
                              onClick={() => onOpen(c.linkId)}
                            >
                              <span>{showValue(v, measure)}</span>
                              {c.state !== "ok" && (
                                <small>
                                  {c.oneWay ? "One Way" : stateLabels[c.state]}
                                </small>
                              )}
                            </button>
                          </td>
                        );
                      })}
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </>
        )}
      </ListState>
    </>
  );
}

const worse: LinkState[] = ["ok", "unknown", "degraded", "unreachable", "down"];

/** NetworkMap draws servers on a circle and external targets on an outer
 * one, with one line for both directions in the state of the worse. */
export function NetworkMap({
  links,
  onOpen,
}: {
  links: Link[];
  onOpen: (link: string) => void;
}) {
  const { nodes, edges } = useMemo(() => {
    const nodes = new Map<string, { name: string; external: boolean }>();
    const edges = new Map<string, Link>();
    for (const l of links) {
      const target = l.targetId || "target:" + l.target;
      nodes.set(l.sourceId, { name: l.source, external: false });
      nodes.set(target, { name: l.target, external: !l.targetId });
      const key = [l.sourceId, target].sort().join(" ");
      const had = edges.get(key);
      if (!had || worse.indexOf(l.state) > worse.indexOf(had.state))
        edges.set(key, l);
    }
    return { nodes: [...nodes], edges: [...edges] };
  }, [links]);
  const W = 900,
    H = 620;
  const place = useMemo(() => {
    const out = new Map<string, { x: number; y: number; angle: number }>();
    for (const external of [false, true]) {
      const ring = nodes.filter(([, n]) => n.external === external);
      const rx = external ? 390 : 270,
        ry = external ? 285 : 205;
      ring.forEach(([id], i) => {
        const angle =
          (2 * Math.PI * (i + (external ? 0.4 : 0))) / ring.length -
          Math.PI / 2;
        out.set(id, {
          x: W / 2 + rx * Math.cos(angle),
          y: H / 2 + ry * Math.sin(angle),
          angle,
        });
      });
    }
    return out;
  }, [nodes]);
  const trouble = edges.filter(([, l]) => l.state !== "ok");
  return (
    <>
      <svg
        className="nq-map"
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`Map of ${nodes.length} servers and targets with ${edges.length} connections, ${trouble.length} of them not healthy. The Links tab lists them all.`}
      >
        {edges.map(([key, l]) => {
          const a = place.get(l.sourceId)!,
            b = place.get(l.targetId || "target:" + l.target)!;
          return (
            <line
              key={key}
              data-state={l.state}
              x1={a.x}
              y1={a.y}
              x2={b.x}
              y2={b.y}
              onClick={() => onOpen(l.id)}
            >
              <title>{`${l.source} and ${l.target}: ${stateLabels[l.state]}`}</title>
            </line>
          );
        })}
        {nodes.map(([id, n]) => {
          const p = place.get(id)!;
          const right = Math.cos(p.angle) >= -0.01;
          return (
            <g key={id}>
              {n.external ? (
                <rect x={p.x - 8} y={p.y - 8} width={16} height={16} />
              ) : (
                <circle cx={p.x} cy={p.y} r={9} />
              )}
              <text
                x={p.x + (right ? 14 : -14)}
                y={p.y + 4}
                textAnchor={right ? "start" : "end"}
              >
                {n.name.length > 22 ? n.name.slice(0, 21) + "…" : n.name}
              </text>
            </g>
          );
        })}
      </svg>
      <p className="nq-legend">
        {stateList.map((s) => (
          <Status key={s} tone={stateTones[s]}>
            {stateLabels[s]}: {edges.filter(([, l]) => l.state === s).length}
          </Status>
        ))}
        <span className="muted small">
          Circles are servers, squares external targets. A line shows the worse
          of its two directions.
        </span>
      </p>
    </>
  );
}

/** LinkTable lists links with everything known about them. */
export function LinkTable({
  links,
  onOpen,
  label,
}: {
  links: Link[];
  onOpen: (link: string) => void;
  label: string;
}) {
  return (
    <TableWrap label={label}>
      <table>
        <thead>
          <tr>
            <th scope="col">Link</th>
            <th scope="col">State</th>
            <th scope="col" className="num">
              Median
            </th>
            <th scope="col" className="num">
              95th Percentile
            </th>
            <th scope="col" className="num">
              Jitter
            </th>
            <th scope="col" className="num">
              Loss
            </th>
            <th scope="col">Method</th>
            <th scope="col">Last Round</th>
          </tr>
        </thead>
        <tbody>
          {links.map((l) => (
            <tr key={l.id}>
              <td>
                <button
                  type="button"
                  className="link-button"
                  onClick={() => onOpen(l.id)}
                >
                  {l.source} to {l.target}
                </button>
                <small className="muted">
                  {l.group}
                  {l.address ? " · " + l.address : ""}
                </small>
              </td>
              <td>
                <Status tone={stateTones[l.state]}>
                  {stateLabels[l.state]}
                </Status>
                {l.oneWay && (
                  <small className="muted"> One direction only</small>
                )}
                {(l.problem || l.error) && (
                  <>
                    <small>{l.problem || l.error}</small>
                  </>
                )}
              </td>
              <td className="num">{ms(l.p50Ms)}</td>
              <td className="num">{ms(l.p95Ms)}</td>
              <td className="num">{ms(l.jitterMs)}</td>
              <td className="num">{loss(l.loss)}</td>
              <td>
                {methodLabels[l.method]}
                {l.port ? ` ${l.port}` : ""}
              </td>
              <td>{l.lastAt ? <Ago at={l.lastAt} /> : "Never"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

/** LinkList is the Links tab: every link, searched and filtered. */
export function LinkList({
  links,
  groups,
  route,
  onRoute,
  onOpen,
}: {
  links: Link[];
  groups: Group[];
  route: Route;
  onRoute: (r: Partial<Route>) => void;
  onOpen: (link: string) => void;
}) {
  const [text, setText] = useState("");
  const servers = useMemo(
    () =>
      [...new Map(links.map((l) => [l.sourceId, l.source]))].sort((a, b) =>
        a[1].localeCompare(b[1]),
      ),
    [links],
  );
  const q = text.trim().toLowerCase();
  const shown = links.filter(
    (l) =>
      (!route.group || l.groupId === route.group) &&
      (!route.state || l.state === route.state) &&
      (!route.server ||
        l.sourceId === route.server ||
        l.targetId === route.server) &&
      (!q ||
        `${l.source} ${l.target} ${l.address} ${l.group}`
          .toLowerCase()
          .includes(q)),
  );
  const chips: Chip[] = [];
  const chip = (key: keyof Route, name: string, value?: string) => {
    if (route[key])
      chips.push({
        key,
        label: `${name}: ${value ?? "Unknown"}`,
        remove: () => onRoute({ [key]: "" }),
      });
  };
  chip("group", "Group", groups.find((g) => g.id === route.group)?.name);
  chip("state", "State", stateLabels[route.state as LinkState]);
  chip("server", "Server", servers.find(([id]) => id === route.server)?.[1]);
  const clear = () => {
    setText("");
    onRoute({ group: "", state: "", server: "" });
  };
  return (
    <>
      <FilterBar
        search={text}
        onSearch={setText}
        searchLabel="Search links"
        placeholder="Server, target or address"
        chips={chips}
        shown={shown.length}
        total={links.length}
        noun="Links"
        onClear={clear}
      >
        <label>
          <span>Group</span>
          <select
            value={route.group}
            onChange={(e) => onRoute({ group: e.target.value })}
          >
            <option value="">All Groups</option>
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          <span>State</span>
          <select
            value={route.state}
            onChange={(e) => onRoute({ state: e.target.value })}
          >
            <option value="">Any State</option>
            {stateList.map((s) => (
              <option key={s} value={s}>
                {stateLabels[s]}
              </option>
            ))}
          </select>
        </label>
        <label>
          <span>Server</span>
          <select
            value={route.server}
            onChange={(e) => onRoute({ server: e.target.value })}
          >
            <option value="">Any Server</option>
            {servers.map(([id, name]) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </select>
        </label>
      </FilterBar>
      {shown.length ? (
        <LinkTable links={shown} onOpen={onOpen} label="Network links" />
      ) : (
        <Empty
          title="No Links Match"
          action={
            <button type="button" onClick={clear}>
              Clear Filters
            </button>
          }
        >
          No link matches these filters.
        </Empty>
      )}
    </>
  );
}
