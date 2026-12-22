import { useCallback, useEffect, useState, type ReactNode } from "react";
import {
  Activity,
  ArchiveRestore,
  ArrowUpRight,
  Box,
  Boxes,
  CircleDot,
  GitBranch,
  Globe,
  HardDrive,
  Layers,
  Monitor,
  Network,
  Package,
  Server,
  type LucideIcon,
} from "lucide-react";
import { api } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Badge } from "../../components/ui";
import { Ago, Panel } from "../../components/workspace";
import { ConnectionNow } from "../../components/HostState";
import type { HostConnection } from "../../lib/connection";
import {
  assetHash,
  assetPath,
  edgeLabels,
  healthLabels,
  mapHash,
  type Edge,
  type HealthState,
  type Relationships,
} from "./types";
import { kindLabel, useKinds } from "./shared";

// Each group shows this many relations; the rest are in the inventory.
const shown = 8;

// What an incoming relation means from this asset's side: a container that
// runs on a server makes the server its host.
const inverseLabels: Record<string, string> = {
  "runs-on": "hosts",
  "part-of": "contains",
  "depends-on": "needed by",
  "routes-to": "receives from",
  "backed-up-by": "backs up",
  "monitored-by": "monitors",
  "stores-on": "holds data of",
  provisions: "provisioned by",
};

const kindIcons: Record<string, LucideIcon> = {
  server: Server,
  "proxmox-node": Server,
  "proxmox-guest": Monitor,
  container: Box,
  stack: Layers,
  "swarm-stack": Layers,
  service: Boxes,
  "stack-service": Boxes,
  volume: HardDrive,
  "proxmox-storage": HardDrive,
  network: Network,
  cluster: Network,
  "proxmox-cluster": Network,
  website: Globe,
  "uptime-monitor": Activity,
  "backup-policy": ArchiveRestore,
  repository: GitBranch,
  registry: Package,
};

const healthTones: Record<HealthState, string> = {
  down: "bad",
  degraded: "warn",
  maintenance: "neutral",
  ok: "good",
  unknown: "neutral",
};

// RelatedPanel shows, on a server, stack or container page, what the
// inventory relates it to (§10.6), and follows inventory changes. It shows
// nothing when the asset is not in the inventory (not yet collected) or not
// readable. The connection to its Server now is named apart from the state
// each related resource had when the inventory last read it.
export default function RelatedPanel({
  assetKey,
  connection,
}: {
  assetKey: string;
  connection?: HostConnection;
}) {
  const [rels, setRels] = useState<Relationships | null>(null);
  const kinds = useKinds();
  const path = assetPath(assetKey) + "/relationships";
  const load = useCallback(
    () =>
      api<Relationships>(path)
        .then(setRels)
        .catch(() => setRels(null)),
    [path],
  );
  useEffect(() => {
    setRels(null);
    void load();
  }, [load]);
  useLive(["api:/inventory/assets"], load);
  if (!rels) return null;
  return <RelatedView rels={rels} kinds={kinds} connection={connection} />;
}

export function RelatedView({
  rels,
  kinds,
  connection,
}: {
  rels: Relationships;
  kinds: ReturnType<typeof useKinds>;
  connection?: HostConnection;
}) {
  const down = connection?.state === "unreachable";
  const node = (id: string) => rels.nodes.find((n) => n.id === id);
  const out = rels.edges.filter((e) => e.from === rels.asset);
  const inn = rels.edges.filter((e) => e.to === rels.asset);
  const row = (e: Edge, other: string, verb: string) => {
    const n = node(other);
    const name = n?.name ?? other;
    const kind = n ? kindLabel(kinds, n.kind) : "";
    const Icon = (n && kindIcons[n.kind]) || CircleDot;
    return (
      <li key={e.id} className="related-row">
        <span className="related-verb">{verb}</span>
        <a
          className="related-target"
          href={assetHash(other)}
          title={kind ? `${kind} ${name}` : name}
        >
          <Icon size={16} aria-hidden="true" />
          {kind && <span className="sr-only">{kind} </span>}
          <span className="related-name">{name}</span>
        </a>
        {n && (
          <span className="related-state">
            <Badge tone={healthTones[n.health]}>{healthLabels[n.health]}</Badge>
            {n.lastSeen && (
              <small>
                <Ago
                  at={n.lastSeen}
                  prefix={down ? "last known, read " : "read "}
                />
              </small>
            )}
          </span>
        )}
      </li>
    );
  };
  const group = (label: string, edges: Edge[], item: (e: Edge) => ReactNode) =>
    edges.length > 0 && (
      <div className="related-group">
        <h3>
          {label} <span>· {edges.length}</span>
        </h3>
        <ul>{edges.slice(0, shown).map(item)}</ul>
        {edges.length > shown && (
          <p className="related-more">
            {edges.length - shown} more in the inventory
          </p>
        )}
      </div>
    );
  return (
    <Panel
      title="Relationships"
      className="related-panel"
      action={
        <div className="related-actions">
          <a className="button" href={assetHash(rels.asset)}>
            Open in Inventory
            <ArrowUpRight size={16} aria-hidden="true" />
          </a>
          <a className="button" href={mapHash(rels.asset)}>
            Show on Service Map
            <ArrowUpRight size={16} aria-hidden="true" />
          </a>
        </div>
      }
      meta={connection && <ConnectionNow connection={connection} />}
      flush
    >
      {rels.edges.length === 0 ? (
        <div className="quiet-state">
          <strong>No relationships yet</strong>
          <p>
            The inventory has not linked this to anything it runs on, stores on
            or serves.
          </p>
        </div>
      ) : (
        <>
          {group("Relies on", out, (e) =>
            row(e, e.to, edgeLabels[e.type] ?? e.type),
          )}
          {group("Used by", inn, (e) =>
            row(e, e.from, inverseLabels[e.type] ?? e.type),
          )}
        </>
      )}
    </Panel>
  );
}
