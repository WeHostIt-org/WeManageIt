import { LoadingPlaceholder } from "../../components/Skeleton";
import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type CSSProperties,
} from "react";
import { Pause, Play, Plus, Search, Trash2 } from "lucide-react";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, ErrorBox } from "../../components/ui";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import {
  allows,
  api,
  message,
  type Environment,
  type Role,
} from "../../lib/api";
import BeatBar from "./BeatBar";
import MonitorPage from "./MonitorPage";
import {
  monitorFromLocation,
  monitorHash,
  ms,
  percent,
  statusTone,
  statusWord,
  target,
  typeGroups,
  typeLabel,
  type Monitor,
  type MonitorStatus,
  type Tag,
} from "./model";
import { poll } from "../../lib/poll";
import { AIHelpButton } from "../ai/assistant/AIHelp";
import { currentEdition } from "../../lib/edition";

// useMonitorRoute follows #monitor/<id>/<tab> links; the list stays
// mounted underneath so Back returns to it as it was.
export function useMonitorRoute() {
  const [route, setRoute] = useState(monitorFromLocation);
  useEffect(() => {
    const follow = () => setRoute(monitorFromLocation());
    addEventListener("popstate", follow);
    addEventListener("hashchange", follow);
    return () => {
      removeEventListener("popstate", follow);
      removeEventListener("hashchange", follow);
    };
  }, []);
  const open = useCallback((id: string | null, tab = "overview") => {
    const hash = id ? monitorHash(id, tab) : "#Monitors";
    if (location.hash !== hash) history.pushState(null, "", hash);
    setRoute(monitorFromLocation());
    if (!id) return;
    window.scrollTo(0, 0);
  }, []);
  return [route, open] as const;
}

export default function Monitors({
  role,
  environments,
}: {
  role: Role;
  environments: Environment[];
}) {
  const [monitors, setMonitors] = useState<Monitor[] | null>(null);
  const [tags, setTags] = useState<Tag[]>([]);
  const [error, setError] = useState("");
  const [q, setQ] = useState("");
  const [state, setState] = useState("");
  const [type, setType] = useState("");
  const [tag, setTag] = useState("");
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [route, open] = useMonitorRoute();
  const admin = allows(role, "admin"),
    operator = allows(role, "operator");

  const load = useCallback(() => {
    api<Monitor[]>("/uptime/monitors?recent=1")
      .then((list) => {
        setMonitors(list);
        setError("");
      })
      .catch((e) => setError(message(e)));
    api<Tag[]>("/uptime/tags")
      .then(setTags)
      .catch(() => {});
  }, []);
  useEffect(() => {
    load();
    return poll(load, 20000);
  }, [load]);

  // Groups first, each followed by its members, so the list reads as a
  // tree; filtered views list matches flat.
  const rows = useMemo(() => {
    if (!monitors) return [];
    const text = q.trim().toLowerCase();
    const match = (m: Monitor) =>
      (!text ||
        m.name.toLowerCase().includes(text) ||
        target(m).toLowerCase().includes(text)) &&
      (!state || m.state.status === state) &&
      (!type || m.type === type) &&
      (!tag || m.tags.some((t) => t.id === tag));
    const filtered = text || state || type || tag;
    if (filtered) return monitors.filter(match).map((m) => ({ m, depth: 0 }));
    const byParent = new Map<string, Monitor[]>();
    monitors.forEach((m) => {
      const p =
        m.parentId && monitors.some((x) => x.id === m.parentId)
          ? m.parentId
          : "";
      byParent.set(p, [...(byParent.get(p) ?? []), m]);
    });
    const out: { m: Monitor; depth: number }[] = [];
    const walk = (parent: string, depth: number) =>
      (byParent.get(parent) ?? []).forEach((m) => {
        out.push({ m, depth });
        if (depth < 8) walk(m.id, depth + 1);
      });
    walk("", 0);
    return out;
  }, [monitors, q, state, type, tag]);

  const counts = useMemo(() => {
    const c: Partial<Record<MonitorStatus, number>> = {};
    monitors?.forEach(
      (m) => (c[m.state.status] = (c[m.state.status] ?? 0) + 1),
    );
    return c;
  }, [monitors]);

  async function bulk(action: "pause" | "resume" | "delete") {
    if (
      action === "delete" &&
      !(await confirmAction({
        title: `Delete ${picked.size} Monitors and Their History?`,
        body: "This cannot be undone.",
        confirmLabel: "Delete Monitors",
        danger: true,
      }))
    )
      return;
    setBusy(true);
    try {
      await api("/uptime/monitors/bulk", "POST", { action, ids: [...picked] });
      setPicked(new Set());
      load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  const detail = route && (
    <MonitorPage
      key={route.id}
      id={route.id}
      tab={route.tab}
      role={role}
      environments={environments}
      monitors={monitors ?? []}
      tags={tags}
      onTab={(tab) => open(route.id, tab)}
      onOpen={(id, tab) => open(id, tab)}
      onClose={() => open(null)}
      onChanged={load}
    />
  );
  const usedTypes = new Set(monitors?.map((m) => m.type));
  const all = picked.size > 0 && rows.every((r) => picked.has(r.m.id));
  return (
    <>
      {detail}
      <div className="workspace-page st-page" hidden={!!route}>
        <ResourceHeader
          title="Monitors"
          meta={
            // While loading, the table's placeholder says so (role status).
            monitors
              ? `${monitors.length} monitors · ${counts.down ?? 0} down · ${counts.pending ?? 0} pending`
              : undefined
          }
          actions={
            admin && (
              <button
                type="button"
                className="primary"
                onClick={() => open("new")}
              >
                <Plus size={16} aria-hidden="true" /> New Monitor
              </button>
            )
          }
        />
        <ErrorBox error={error} />
        {monitors && monitors.length === 0 ? (
          <Empty
            title="Nothing Is Monitored Yet"
            action={
              admin && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => open("new")}
                >
                  New Monitor
                </button>
              )
            }
          >
            Watch a website, an API, a port, a database or anything{" "}
            {currentEdition().product} already runs.
          </Empty>
        ) : (
          <Panel
            title="All Monitors"
            flush
            meta={
              monitors && rows.length !== monitors.length
                ? `${rows.length} of ${monitors.length}`
                : undefined
            }
          >
            <div className="st-filters" role="search">
              <label className="st-search">
                <Search size={16} aria-hidden="true" />
                <span className="sr-only">Search monitors</span>
                <input
                  type="search"
                  placeholder="Search by name, address or host"
                  value={q}
                  onChange={(e) => setQ(e.target.value)}
                />
              </label>
              <label>
                <span className="sr-only">State</span>
                <select
                  value={state}
                  onChange={(e) => setState(e.target.value)}
                >
                  <option value="">Every state</option>
                  {(Object.keys(statusWord) as MonitorStatus[]).map((s) => (
                    <option key={s} value={s}>
                      {statusWord[s]}
                      {counts[s] ? ` (${counts[s]})` : ""}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                <span className="sr-only">Type</span>
                <select value={type} onChange={(e) => setType(e.target.value)}>
                  <option value="">Every type</option>
                  {typeGroups.map((g) => {
                    const used = g.types.filter((t) => usedTypes.has(t.type));
                    return used.length ? (
                      <optgroup key={g.group} label={g.group}>
                        {used.map((t) => (
                          <option key={t.type} value={t.type}>
                            {t.label}
                          </option>
                        ))}
                      </optgroup>
                    ) : null;
                  })}
                </select>
              </label>
              {tags.length > 0 && (
                <label>
                  <span className="sr-only">Tag</span>
                  <select value={tag} onChange={(e) => setTag(e.target.value)}>
                    <option value="">Every tag</option>
                    {tags.map((t) => (
                      <option key={t.id} value={t.id}>
                        {t.name}
                      </option>
                    ))}
                  </select>
                </label>
              )}
            </div>
            {picked.size > 0 && (
              <div
                className="st-bulk"
                role="region"
                aria-label="Selected monitors"
              >
                <span>{picked.size} selected</span>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => bulk("pause")}
                >
                  <Pause size={16} aria-hidden="true" /> Pause
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => bulk("resume")}
                >
                  <Play size={16} aria-hidden="true" /> Resume
                </button>
                {admin && (
                  <button
                    type="button"
                    className="danger"
                    disabled={busy}
                    onClick={() => bulk("delete")}
                  >
                    <Trash2 size={16} aria-hidden="true" /> Delete
                  </button>
                )}
                <button type="button" onClick={() => setPicked(new Set())}>
                  Clear Selection
                </button>
              </div>
            )}
            <div className="table-scroll">
              <table className="st-table">
                <thead>
                  <tr>
                    {operator && (
                      <th scope="col" className="st-pick">
                        <input
                          type="checkbox"
                          aria-label="Select every monitor shown"
                          checked={all}
                          onChange={() =>
                            setPicked(
                              all
                                ? new Set()
                                : new Set(rows.map((r) => r.m.id)),
                            )
                          }
                        />
                      </th>
                    )}
                    <th scope="col">Monitor</th>
                    <th scope="col">State</th>
                    <th scope="col">Recent Checks</th>
                    <th scope="col" className="num">
                      Uptime 24 H
                    </th>
                    <th scope="col" className="num">
                      Response
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {!monitors && (
                    <tr>
                      <td colSpan={6} className="st-quiet">
                        <LoadingPlaceholder
                          label="Loading monitors…"
                          rows={3}
                          columns={6}
                          inset
                        />
                      </td>
                    </tr>
                  )}
                  {monitors && rows.length === 0 && (
                    <tr>
                      <td colSpan={6} className="st-quiet">
                        No monitor matches these filters.
                      </td>
                    </tr>
                  )}
                  {rows.map(({ m, depth }) => (
                    <tr key={m.id} className={m.active ? "" : "st-paused"}>
                      {operator && (
                        <td className="st-pick">
                          <input
                            type="checkbox"
                            aria-label={"Select " + m.name}
                            checked={picked.has(m.id)}
                            onChange={() => {
                              const next = new Set(picked);
                              if (next.has(m.id)) next.delete(m.id);
                              else next.add(m.id);
                              setPicked(next);
                            }}
                          />
                        </td>
                      )}
                      <th
                        scope="row"
                        style={{
                          paddingInlineStart: `calc(1.25rem + ${depth * 1.5}rem)`,
                        }}
                      >
                        <a
                          className="row-link"
                          href={monitorHash(m.id)}
                          onClick={(e) => {
                            e.preventDefault();
                            open(m.id);
                          }}
                        >
                          {m.name}
                        </a>
                        <small className="st-target">
                          {[typeLabel(m.type), target(m)]
                            .filter(Boolean)
                            .join(" · ")}
                        </small>
                        {m.tags.length > 0 && (
                          <span className="st-tags">
                            {m.tags.map((t) => (
                              <span
                                key={t.id + t.value}
                                className="st-tag"
                                style={{ "--tag": t.color } as CSSProperties}
                              >
                                {t.name}
                                {t.value && <b>{t.value}</b>}
                              </span>
                            ))}
                          </span>
                        )}
                      </th>
                      <td>
                        <Status tone={statusTone[m.state.status]}>
                          {statusWord[m.state.status]}
                        </Status>
                        {m.state.lastChange && (
                          <small className="st-since">
                            <Ago at={m.state.lastChange} prefix="since " />
                          </small>
                        )}
                        {m.state.status === "down" && (
                          <AIHelpButton
                            kind="error"
                            node="status/monitors"
                            title={m.name}
                            item={{ kind: "monitor", id: m.id, name: m.name }}
                            error={
                              m.state.recent?.at(-1)?.message ||
                              `The health check ${m.name} is down.`
                            }
                            details={{ Type: typeLabel(m.type) }}
                          />
                        )}
                      </td>
                      <td className="st-beats-cell">
                        <BeatBar
                          beats={m.state.recent ?? []}
                          slots={30}
                          label={m.name}
                        />
                      </td>
                      <td className="num">{percent(m.state.uptime24h)}</td>
                      <td className="num">
                        {m.state.status === "paused"
                          ? "—"
                          : ms(m.state.latencyMs)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
        )}
      </div>
    </>
  );
}
