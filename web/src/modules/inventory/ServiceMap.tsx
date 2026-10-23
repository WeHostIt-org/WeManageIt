import { useEffect, useMemo, useState } from "react";
import { Crosshair, Save, Table2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import GraphView from "../../components/graph/GraphView";
import {
  assetHash,
  edgeLabels,
  mapHash,
  type Graph,
  type GraphNode,
  type View,
} from "./types";
import {
  CriticalityBadge,
  HealthBadge,
  kindLabel,
  stages,
  useGroups,
  useKinds,
  useProjects,
} from "./shared";

function focusFromHash() {
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  return q.get("focus") ?? "";
}

// ServiceMap is the interactive map (§10.3): focus with depth, a grouped
// overview for large estates, filters, layers, saved views and a table
// view that is the screen-reader path.
export default function ServiceMap() {
  const kinds = useKinds();
  const groups = useGroups();
  const projects = useProjects();
  const [focus, setFocus] = useState(focusFromHash()),
    [depth, setDepth] = useState(2),
    [direction, setDirection] = useState("both"),
    [groupBy, setGroupBy] = useState("kind"),
    [expanded, setExpanded] = useState<string[]>([]),
    [owner, setOwner] = useState(""),
    [project, setProject] = useState(""),
    [stage, setStage] = useState(""),
    [health, setHealth] = useState(""),
    [layers, setLayers] = useState<string[]>(["incidents", "changes"]),
    [automation, setAutomation] = useState(false),
    [suggested, setSuggested] = useState(false),
    [protection, setProtection] = useState(false),
    [table, setTable] = useState(false),
    [graph, setGraph] = useState<Graph | null>(null),
    [selected, setSelected] = useState(""),
    [views, setViews] = useState<View[]>([]),
    [error, setError] = useState("");
  useEffect(() => {
    const follow = () => setFocus(focusFromHash());
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, []);
  const query = useMemo(() => {
    const p = new URLSearchParams();
    if (focus) {
      p.set("focus", focus);
      p.set("depth", String(depth));
      p.set("direction", direction);
    } else {
      p.set("groupBy", groupBy);
      expanded.forEach((g) => p.append("expand", g));
    }
    for (const [k, v] of [
      ["owner", owner],
      ["project", project],
      ["stage", stage],
      ["health", health],
    ])
      if (v) p.set(k, v);
    p.set("layers", layers.join(","));
    if (automation) p.set("automation", "show");
    if (suggested) p.set("suggested", "1");
    if (!protection)
      p.set(
        "types",
        "runs-on,part-of,depends-on,routes-to,stores-on,provisions",
      );
    return p;
  }, [
    focus,
    depth,
    direction,
    groupBy,
    expanded,
    owner,
    project,
    stage,
    health,
    layers,
    automation,
    suggested,
    protection,
  ]);
  async function load() {
    try {
      setGraph(await api<Graph>("/inventory/graph?" + query));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    // Live enough: health is recomputed every 15 seconds on the server.
    const t = setInterval(load, 15000);
    return () => clearInterval(t);
  }, [query]);
  useEffect(() => {
    api<View[]>("/inventory/views")
      .then((v) => setViews(v.filter((x) => x.kind === "map")))
      .catch(() => setViews([]));
  }, []);
  async function saveView() {
    const name = prompt("Name this view");
    if (!name) return;
    try {
      const v = await api<View>("/inventory/views", "POST", {
        name,
        kind: "map",
        query: Object.fromEntries(query.entries()),
      });
      setViews([...views, v]);
    } catch (e) {
      setError(message(e));
    }
  }
  function openView(id: string) {
    const v = views.find((x) => x.id === id);
    if (!v) return;
    const q = v.query as Record<string, string>;
    setFocus(q.focus ?? "");
    setDepth(Number(q.depth ?? 2));
    setDirection(q.direction ?? "both");
    setGroupBy(q.groupBy ?? "kind");
    setOwner(q.owner ?? "");
    setProject(q.project ?? "");
    setStage(q.stage ?? "");
    setHealth(q.health ?? "");
    setLayers((q.layers ?? "").split(",").filter(Boolean));
    setAutomation(q.automation === "show");
  }
  const node: GraphNode | undefined = graph?.nodes.find(
    (n) => n.id === selected,
  );
  const viewNodes = (graph?.nodes ?? []).map((n) => ({
    id: n.id,
    label: n.name,
    kind: kindLabel(kinds, n.kind),
    health: n.health,
    outlined: n.atRisk,
    badge:
      [
        n.incidents
          ? `${n.incidents} incident${n.incidents > 1 ? "s" : ""}`
          : "",
        n.findings ? `${n.findings} findings` : "",
        n.effectiveCriticality ? "C" + n.effectiveCriticality : "",
      ]
        .filter(Boolean)
        .join(" · ") || undefined,
  }));
  // Grouped overview: groups are nodes too, until expanded.
  const groupNodes = (graph?.groups ?? [])
    .filter((g) => !g.expanded)
    .map((g) => ({
      id: "group:" + g.id,
      label:
        (groupBy === "kind" ? kindLabel(kinds, g.label) : g.label) +
        ` (${g.count})`,
      kind: "Group · select to expand",
      health: g.health.down
        ? "down"
        : g.health.degraded
          ? "degraded"
          : g.health.ok
            ? "ok"
            : "unknown",
      badge: g.health.down ? `${g.health.down} down` : undefined,
    }));
  const groupEdges = (graph?.groupEdges ?? [])
    .filter((e) => !expanded.includes(e.from) || !expanded.includes(e.to))
    .map((e, i) => ({
      id: "ge" + i,
      from: "group:" + e.from,
      to: "group:" + e.to,
      label: String(e.count),
    }));
  const edges = (graph?.edges ?? []).map((e) => ({
    id: e.id,
    from: e.from,
    to: e.to,
    label: e.label || edgeLabels[e.type],
    dashed: e.type === "depends-on" || e.state === "suggested",
    faint: e.type === "monitored-by" || e.type === "backed-up-by",
  }));
  function select(id: string) {
    if (id.startsWith("group:")) {
      setExpanded([...expanded, id.slice(6)]);
      return;
    }
    setSelected(id);
  }
  return (
    <>
      <SectionTitle
        eyebrow="INFRASTRUCTURE"
        title="Service map"
        description="How what you run depends on each other, with health from monitors, alerts and incidents."
        action={
          <a className="button" href="#Inventory">
            Inventory
          </a>
        }
      />
      <div className="toolbar inv-toolbar">
        {focus ? (
          <>
            <span>
              Focused on{" "}
              <strong>
                {graph?.nodes.find((n) => n.id === graph.focus)?.name ?? focus}
              </strong>
            </span>
            <select
              aria-label="Depth"
              value={depth}
              onChange={(e) => setDepth(Number(e.target.value))}
            >
              {[1, 2, 3, 4].map((d) => (
                <option key={d} value={d}>
                  Depth {d}
                </option>
              ))}
            </select>
            <select
              aria-label="Direction"
              value={direction}
              onChange={(e) => setDirection(e.target.value)}
            >
              <option value="both">Both ways</option>
              <option value="out">What it relies on</option>
              <option value="in">What relies on it</option>
            </select>
            <button onClick={() => (location.hash = mapHash())}>
              Whole estate
            </button>
          </>
        ) : (
          <select
            aria-label="Group by"
            value={groupBy}
            onChange={(e) => {
              setGroupBy(e.target.value);
              setExpanded([]);
            }}
          >
            <option value="kind">Group by kind</option>
            <option value="project">Group by project</option>
            <option value="owner">Group by owner</option>
            <option value="stage">Group by stage</option>
            <option value="server">Group by server</option>
            <option value="workspace">Group by workspace</option>
            <option value="site">Group by site</option>
          </select>
        )}
        <select
          aria-label="Owner"
          value={owner}
          onChange={(e) => setOwner(e.target.value)}
        >
          <option value="">Any owner</option>
          {groups.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </select>
        <select
          aria-label="Project"
          value={project}
          onChange={(e) => setProject(e.target.value)}
        >
          <option value="">Any project</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
        <select
          aria-label="Stage"
          value={stage}
          onChange={(e) => setStage(e.target.value)}
        >
          <option value="">Any stage</option>
          {stages.map((s) => (
            <option key={s}>{s}</option>
          ))}
        </select>
        <select
          aria-label="Health"
          value={health}
          onChange={(e) => setHealth(e.target.value)}
        >
          <option value="">Any health</option>
          <option value="down">Down</option>
          <option value="degraded">Degraded</option>
        </select>
        <select
          aria-label="Saved views"
          value=""
          onChange={(e) => openView(e.target.value)}
        >
          <option value="">Saved views…</option>
          {views.map((v) => (
            <option key={v.id} value={v.id}>
              {v.name}
            </option>
          ))}
        </select>
        <button onClick={saveView}>
          <Save size={15} /> Save view
        </button>
      </div>
      <div className="toolbar inv-layers">
        {[
          ["incidents", "Incidents"],
          ["findings", "Compliance findings"],
          ["changes", "Changes (24 h)"],
        ].map(([k, label]) => (
          <label key={k} className="check">
            <input
              type="checkbox"
              checked={layers.includes(k)}
              onChange={(e) =>
                setLayers(
                  e.target.checked
                    ? [...layers, k]
                    : layers.filter((x) => x !== k),
                )
              }
            />{" "}
            {label}
          </label>
        ))}
        <label className="check">
          <input
            type="checkbox"
            checked={protection}
            onChange={(e) => setProtection(e.target.checked)}
          />{" "}
          Backups and monitors
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={suggested}
            onChange={(e) => setSuggested(e.target.checked)}
          />{" "}
          Suggested relationships
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={automation}
            onChange={(e) => setAutomation(e.target.checked)}
          />{" "}
          Automation and delivery
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={table}
            onChange={(e) => setTable(e.target.checked)}
          />{" "}
          <Table2 size={14} /> Table
        </label>
      </div>
      <ErrorBox error={error} />
      {graph?.truncated && (
        <p className="muted small">
          The map shows the 1,500 most critical assets; narrow it with filters
          or focus.
        </p>
      )}
      {graph && graph.nodes.length === 0 && groupNodes.length === 0 ? (
        <Empty title="Nothing to map">
          Assets appear as WeManageIt collects them; filters may hide them.
        </Empty>
      ) : (
        <div className="inv-map">
          {table ? (
            <MapTable graph={graph} kindName={(k) => kindLabel(kinds, k)} />
          ) : (
            <GraphView
              label="Service map"
              nodes={[...groupNodes, ...viewNodes]}
              edges={[...groupEdges, ...edges]}
              selected={selected || graph?.focus}
              onSelect={select}
              height={620}
            />
          )}
          {node && (
            <aside className="inv-side panel" aria-label="Selected asset">
              <h2>
                <a href={assetHash(node.id)}>{node.name}</a>
              </h2>
              <p>
                {kindLabel(kinds, node.kind)}
                {node.location && ` · ${node.location}`}
              </p>
              <p>
                <HealthBadge state={node.health} atRisk={node.atRisk} />
              </p>
              <p>
                <CriticalityBadge
                  own={node.criticality}
                  effective={node.effectiveCriticality}
                />
              </p>
              {node.owner && <p>Owner: {node.owner.name}</p>}
              {node.project && <p>Project: {node.project.name}</p>}
              {node.incidents > 0 && <p>{node.incidents} open incidents</p>}
              {node.changed && (
                <p className="small muted">
                  Changed {new Date(node.changed).toLocaleString()}
                </p>
              )}
              <h3>Relationships here</h3>
              <ul className="small">
                {(graph?.edges ?? [])
                  .filter((e) => e.from === node.id || e.to === node.id)
                  .slice(0, 12)
                  .map((e) => (
                    <li key={e.id}>
                      {e.from === node.id ? "→ " : "← "}
                      {e.label || edgeLabels[e.type]}{" "}
                      {
                        graph?.nodes.find(
                          (n) => n.id === (e.from === node.id ? e.to : e.from),
                        )?.name
                      }
                      <span className="muted">
                        {" "}
                        ({e.origin}
                        {e.state !== "active" ? ", " + e.state : ""})
                      </span>
                    </li>
                  ))}
              </ul>
              <p>
                <button onClick={() => (location.hash = mapHash(node.id))}>
                  <Crosshair size={14} /> Focus here
                </button>{" "}
                <a href={assetHash(node.id)}>Open</a>
              </p>
            </aside>
          )}
        </div>
      )}
    </>
  );
}

// MapTable is the map as a table: the accessible way to read it.
function MapTable({
  graph,
  kindName,
}: {
  graph: Graph | null;
  kindName: (k: string) => string;
}) {
  if (!graph) return null;
  const name = (id: string) => graph.nodes.find((n) => n.id === id)?.name ?? id;
  return (
    <div className="table-wrap">
      <table aria-label="Service map relationships">
        <thead>
          <tr>
            <th>ASSET</th>
            <th>KIND</th>
            <th>HEALTH</th>
            <th>RELATIONSHIPS</th>
          </tr>
        </thead>
        <tbody>
          {graph.nodes.map((n) => (
            <tr key={n.id}>
              <td>
                <a href={assetHash(n.id)}>{n.name}</a>
              </td>
              <td>{kindName(n.kind)}</td>
              <td>
                <HealthBadge state={n.health} atRisk={n.atRisk} />
              </td>
              <td className="small">
                {graph.edges
                  .filter((e) => e.from === n.id)
                  .map((e) => `${e.label || edgeLabels[e.type]} ${name(e.to)}`)
                  .join("; ") || "—"}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
