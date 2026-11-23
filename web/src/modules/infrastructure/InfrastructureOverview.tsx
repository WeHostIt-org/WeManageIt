import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useRef, useState } from "react";
import {
  ArrowRight,
  BellRing,
  Box,
  Gauge,
  Hexagon,
  Layers3,
  Rocket,
  Server,
  Ship,
  Siren,
  SlidersHorizontal,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { pageHash, pageTitle } from "../../lib/workspaces";
import { Badge, Empty } from "../../components/ui";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
} from "../../components/workspace";
import { bytes } from "../hosts/Hosts";
import { Meter, ratio } from "../monitoring/Monitoring";
import { incidentHash } from "../incidents/model";
import {
  filterServers,
  freshness,
  itemHref,
  serverHealth,
  type Filter,
  type InfrastructureItem,
  type InfrastructureOverview as Overview,
  type InfrastructureServer,
} from "./model";

const icons: Record<string, typeof Server> = {
  Server,
  Container: Box,
  Kubernetes: Ship,
  Stack: Layers3,
  Swarm: Hexagon,
  Deployment: Rocket,
  "Image update": BellRing,
};
const shown = 12;

/** Polls the overview while the tab is visible, twice per live sample so a
 * new sample shows within seconds of being taken; each
 * poll also keeps Core sampling Servers live. */
function useOverview() {
  const [data, setData] = useState<Overview | null>(null),
    [error, setError] = useState(""),
    every = useRef(10);
  useEffect(() => {
    let stopped = false,
      timer: ReturnType<typeof setTimeout> | undefined;
    async function poll() {
      clearTimeout(timer);
      if (document.hidden) return;
      try {
        const next = await api<Overview>("/infrastructure/overview");
        if (stopped) return;
        every.current = next.liveSeconds || 10;
        setData(next);
        setError("");
      } catch (e) {
        if (!stopped) setError(message(e));
      }
      if (!stopped) timer = setTimeout(poll, every.current * 500);
    }
    const visible = () => {
      if (!document.hidden) void poll();
    };
    document.addEventListener("visibilitychange", visible);
    void poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", visible);
    };
  }, []);
  return { data, error };
}

// useNow ticks every second so "updated 4s ago" stays true.
function useNow() {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, []);
  return now;
}

function Item({ i, admin }: { i: InfrastructureItem; admin: boolean }) {
  const Icon = icons[i.category] ?? Siren;
  const tone =
    i.level === "critical" ? "bad" : i.level === "warning" ? "warn" : "neutral";
  return (
    <li>
      <Icon size={19} aria-hidden="true" />
      <div>
        <strong>{i.title}</strong>
        <span>
          {[
            i.category,
            i.environment !== i.resourceName && i.environment,
            i.detail,
          ]
            .filter(Boolean)
            .join(" · ")}
        </span>
        <small>
          <Status tone={tone}>
            {i.level === "critical"
              ? "Critical"
              : i.level === "warning"
                ? "Warning"
                : "Info"}
          </Status>
          <Ago at={i.at} prefix={i.source === "agent" ? "last seen " : ""} />
          {i.incident && (
            <a
              className="infra-incident"
              href={incidentHash(i.incident.number)}
              title={i.incident.title}
            >
              Incident #{i.incident.number}
            </a>
          )}
        </small>
      </div>
      <a
        className="button"
        href={itemHref(i, admin)}
        aria-label={`Review: ${i.title}`}
      >
        Review <ArrowRight size={15} aria-hidden="true" />
      </a>
    </li>
  );
}

function ServerCard({
  s,
  admin,
  now,
}: {
  s: InfrastructureServer;
  admin: boolean;
  now: number;
}) {
  const health = serverHealth(s),
    l = s.latest,
    offline = health.label === "Offline";
  return (
    <article
      className={
        "panel monitor-server infra-server" + (offline ? " offline" : "")
      }
      aria-label={s.name}
    >
      <div className="monitor-server-head">
        <div>
          <h3>
            <a href={"#server/" + encodeURIComponent(s.environmentId)}>
              {s.name}
            </a>
          </h3>
          <small>
            {s.agent ? (
              <>
                {s.agent.online ? "Agent online" : "Agent offline"} · last
                report {freshness(s.agent.lastSeen, now)}
              </>
            ) : s.kind === "kubernetes" ? (
              "Kubernetes cluster"
            ) : (
              "Direct connection"
            )}
          </small>
        </div>
        <Badge tone={health.tone}>{health.label}</Badge>
      </div>
      {!s.supported ? (
        <p className="muted">
          {s.kind === "kubernetes"
            ? "Clusters report through Kubernetes, not host metrics."
            : "Host metrics require an agent-managed Server."}
        </p>
      ) : !l ? (
        <p className="muted">
          {s.lastError || "Waiting for the first sample."}
        </p>
      ) : (
        <>
          {s.lastError && !offline && (
            <p className="connection-error">{s.lastError}</p>
          )}
          <Meter
            label="CPU"
            value={l.cpu}
            detail="Average across all cores"
            warning={s.thresholds.cpuWarning}
            critical={s.thresholds.cpuCritical}
          />
          <Meter
            label="Memory"
            value={ratio(l.memoryUsed, l.memoryTotal)}
            detail={bytes(l.memoryUsed) + " of " + bytes(l.memoryTotal)}
            warning={s.thresholds.memoryWarning}
            critical={s.thresholds.memoryCritical}
          />
          {l.diskTotal > 0 && (
            <Meter
              label="Disk"
              value={ratio(l.diskUsed, l.diskTotal)}
              detail={bytes(l.diskUsed) + " of " + bytes(l.diskTotal)}
              warning={s.thresholds.diskWarning}
              critical={s.thresholds.diskCritical}
            />
          )}
          <small className="infra-sampled">
            {offline ? "Last values, " : "Updated "}
            <time dateTime={l.at} title={new Date(l.at).toLocaleString()}>
              {freshness(l.at, now)}
            </time>
          </small>
        </>
      )}
      {admin && s.supported && (
        <a
          className="button"
          href={pageHash("Monitoring")}
          aria-label={"Edit thresholds for " + s.name}
        >
          <SlidersHorizontal size={14} aria-hidden="true" />
          Edit Thresholds
        </a>
      )}
    </article>
  );
}

export default function InfrastructureOverview({ admin }: { admin: boolean }) {
  const { data, error } = useOverview(),
    now = useNow(),
    [filter, setFilter] = useState<Filter>("all"),
    [all, setAll] = useState(false);
  const c = data?.counts;
  const urgent = data ? data.items.filter((i) => i.level !== "info").length : 0;
  const items = data ? (all ? data.items : data.items.slice(0, shown)) : [];
  const servers = data ? filterServers(data.servers, filter) : [];
  const stale = !!error && !!data;
  return (
    <div className="workspace-page">
      <ResourceHeader
        title={pageTitle("Infrastructure overview")}
        meta={
          data ? (
            <span className={"infra-live" + (stale ? " paused" : "")}>
              <i aria-hidden="true" />
              {stale ? "Live paused · retrying" : "Live"} · updated{" "}
              {freshness(data.generatedAt, now)}
            </span>
          ) : (
            "Loading"
          )
        }
      />
      {error && (
        <p className="inline-error" role="alert">
          {data
            ? "Could not refresh the overview: " + error
            : "Could not load the overview: " + error}
        </p>
      )}
      <MetricStrip
        label="Infrastructure summary"
        items={[
          {
            label: "Servers online",
            value: c ? c.online : "—",
            detail: c ? "of " + c.servers + " Servers" : undefined,
          },
          {
            label: "Servers offline",
            value: c ? c.offline : "—",
            detail: c?.offline ? "Agents not reporting" : undefined,
          },
          {
            label: "Alerts firing",
            value: c ? c.firing : "—",
            detail: c ? c.critical + " critical" : undefined,
          },
          { label: "Warnings", value: c ? c.warnings : "—" },
          {
            label: "Image updates",
            value: c ? c.imageUpdates : "—",
            detail: c?.failedDeployments
              ? c.failedDeployments + " failed deployments"
              : undefined,
          },
        ]}
      />
      <Panel
        title="Needs Attention"
        meta={data ? "Critical first, then newest" : undefined}
        flush
      >
        {!data ? (
          <LoadingPlaceholder
            label="Loading what needs attention…"
            kind="stats"
            inset
          />
        ) : data.items.length === 0 ? (
          <div className="quiet-state">
            <Status tone="good">No infrastructure warnings</Status>
            <p>
              No firing alerts, threshold breaches, offline agents, waiting
              image updates or failed deployments on the Servers you can see.
            </p>
          </div>
        ) : (
          <>
            {urgent === 0 && (
              <p className="panel-note">
                <Status tone="good">No warnings or alerts</Status>
              </p>
            )}
            <ul className="attention-list">
              {items.map((i) => (
                <Item key={i.id} i={i} admin={admin} />
              ))}
            </ul>
          </>
        )}
        {data && data.items.length > shown && (
          <p className="panel-note">
            <button type="button" onClick={() => setAll(!all)}>
              {all ? "Show Fewer" : `Show All ${data.items.length}`}
            </button>
          </p>
        )}
        {data && data.unavailable.length > 0 && (
          <p className="panel-note" role="status">
            <Status tone="unknown">
              Not checked: {data.unavailable.join(", ")}
            </Status>
          </p>
        )}
      </Panel>
      <div className="toolbar infra-toolbar">
        <h2>Servers</h2>
        <div className="segmented" role="group" aria-label="Show Servers">
          {(
            [
              ["all", "All"],
              ["attention", "Needs Attention"],
              ["offline", "Offline"],
            ] as [Filter, string][]
          ).map(([f, label]) => (
            <button
              key={f}
              aria-pressed={filter === f}
              className={filter === f ? "active" : ""}
              onClick={() => setFilter(f)}
            >
              {label}
            </button>
          ))}
        </div>
        {data && (
          <small className="muted">
            <Gauge size={14} aria-hidden="true" /> Usage refreshes every{" "}
            {data.liveSeconds}s while this page is open
          </small>
        )}
      </div>
      {!data ? (
        <div className="monitor-servers" aria-busy="true">
          {[0, 1, 2].map((n) => (
            <article
              key={n}
              className="panel monitor-server infra-skeleton"
              aria-hidden="true"
            >
              <i />
              <i />
              <i />
            </article>
          ))}
        </div>
      ) : data.servers.length === 0 ? (
        <Empty
          title="No Servers Yet"
          action={<a href={pageHash("Servers")}>Add a Server</a>}
        >
          Enroll a Server with the WeManageIt agent to see its CPU, memory and
          disk here.
        </Empty>
      ) : servers.length === 0 ? (
        <p className="panel-note">
          {filter === "offline"
            ? "Every Server's agent is reporting."
            : "No Server needs attention."}
        </p>
      ) : (
        <div className="monitor-servers">
          {servers.map((s) => (
            <ServerCard key={s.environmentId} s={s} admin={admin} now={now} />
          ))}
        </div>
      )}
    </div>
  );
}
