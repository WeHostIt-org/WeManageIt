import { useEffect, useState } from "react";
import { api } from "../../lib/api";
import {
  assetHash,
  assetPath,
  edgeLabels,
  mapHash,
  type Relationships,
} from "./types";
import { HealthBadge } from "./shared";

// RelatedPanel shows, on a server, stack or container page, what the
// inventory relates it to (§10.6). It shows nothing when the asset is not
// in the inventory (not yet collected) or not readable.
export default function RelatedPanel({ assetKey }: { assetKey: string }) {
  const [rels, setRels] = useState<Relationships | null>(null);
  useEffect(() => {
    let live = true;
    api<Relationships>(assetPath(assetKey) + "/relationships")
      .then((r) => live && setRels(r))
      .catch(() => live && setRels(null));
    return () => {
      live = false;
    };
  }, [assetKey]);
  if (!rels || rels.edges.length === 0) return null;
  const name = (id: string) => rels.nodes.find((n) => n.id === id);
  const out = rels.edges.filter((e) => e.from === rels.asset);
  const inn = rels.edges.filter((e) => e.to === rels.asset);
  const item = (id: string, label: string, key: string) => {
    const n = name(id);
    return (
      <li key={key}>
        {label} <a href={assetHash(id)}>{n?.name ?? id}</a>{" "}
        {n && <HealthBadge state={n.health} />}
      </li>
    );
  };
  return (
    <section className="panel inv-related" aria-label="Relationships">
      <h2>Relationships</h2>
      <div className="inv-facts">
        {out.length > 0 && (
          <div>
            <h3 className="small">It Relies on ({out.length})</h3>
            <ul>
              {out
                .slice(0, 8)
                .map((e) => item(e.to, edgeLabels[e.type] ?? e.type, e.id))}
            </ul>
          </div>
        )}
        {inn.length > 0 && (
          <div>
            <h3 className="small">Relies on It ({inn.length})</h3>
            <ul>
              {inn
                .slice(0, 8)
                .map((e) =>
                  item(e.from, "← " + (edgeLabels[e.type] ?? e.type), e.id),
                )}
            </ul>
          </div>
        )}
      </div>
      <p>
        <a href={assetHash(rels.asset)}>Open in Inventory</a> ·{" "}
        <a href={mapHash(rels.asset)}>Show on the map</a>
      </p>
    </section>
  );
}
