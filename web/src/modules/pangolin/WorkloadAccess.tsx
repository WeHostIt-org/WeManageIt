import { useEffect, useState } from "react";
import { ExternalLink } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Modal } from "../../components/ui";

type Exposure = {
  connectionId: string;
  connection: string;
  visibility: "public" | "private";
  name: string;
  mode: string;
  address: string;
  domain: string;
  site: string;
  siteOnline: boolean | null;
  target: string;
  enabled: boolean;
  authentication: string[];
  unauthenticated: boolean;
  blocked: boolean;
  health: string;
  mapping: string;
  via: string;
  openUrl: string;
  syncedAt: string | null;
  stale: boolean;
};
type Access = {
  workload: string;
  service: string;
  exposures: Exposure[];
  unmapped: number;
  connections: {
    id: string;
    name: string;
    syncedAt: string | null;
    stale: boolean;
    error: string;
  }[];
};

const healthTone = (h: string) =>
  h === "healthy"
    ? "good"
    : h === "unhealthy" || h === "offline"
      ? "bad"
      : "warn";

// WorkloadAccess shows how a container is reached through Pangolin. The
// container stays the inventory record; this is Pangolin's evidence.
export function WorkloadAccess({
  environmentId,
  container,
  onClose,
}: {
  environmentId: string;
  container: string;
  onClose: () => void;
}) {
  const [access, setAccess] = useState<Access | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    void api<Access>(
      `/environments/${environmentId}/pangolin-access?container=${encodeURIComponent(container)}`,
    )
      .then(setAccess)
      .catch((e) => setError(message(e)));
  }, [environmentId, container]);
  return (
    <Modal title={container + " · networking & access"} onClose={onClose} wide>
      <ErrorBox error={error} />
      {access && (
        <div aria-label="Networking and access">
          {access.connections.length === 0 ? (
            <p className="muted">
              No Pangolin site is linked to this server, so nothing here says
              how it is reached. Link a site under Integrations → Pangolin.
            </p>
          ) : (
            <p className="muted">
              Evidence from{" "}
              {access.connections
                .map(
                  (c) =>
                    c.name +
                    (c.syncedAt
                      ? ", imported " + new Date(c.syncedAt).toLocaleString()
                      : ", not imported") +
                    (c.stale ? " (stale)" : "") +
                    (c.error ? " (last import failed)" : ""),
                )
                .join("; ")}
              {access.service && <> · Compose service {access.service}</>}
            </p>
          )}
          {access.connections.some((c) => c.stale || c.error) && (
            <p className="notice" role="note">
              Pangolin evidence is stale or incomplete; this is not proof that
              the workload is unreachable.
            </p>
          )}
          {access.unmapped > 0 && (
            <p className="notice" role="note">
              {access.unmapped} ambiguous target
              {access.unmapped === 1 ? "" : "s"} may reach this workload; link
              them under Integrations → Pangolin.
            </p>
          )}
          {access.connections.length > 0 && access.exposures.length === 0 && (
            <p>Not published through Pangolin.</p>
          )}
          {access.exposures.length > 0 && (
            <ul className="update-events" aria-label="Exposures">
              {access.exposures.map((x, i) => (
                <li key={i}>
                  <strong>{x.name}</strong>{" "}
                  <Badge tone={x.visibility === "public" ? "warn" : "neutral"}>
                    {x.visibility}
                  </Badge>{" "}
                  {x.address && <span className="mono">{x.address}</span>} ·{" "}
                  {x.mode.toUpperCase()}
                  {!x.enabled && " · disabled"}
                  {x.blocked && " · blocked"}
                  <div>
                    {x.unauthenticated ? (
                      <Badge tone="bad">No Pangolin authentication</Badge>
                    ) : x.authentication.length ? (
                      "Requires " + x.authentication.join(", ")
                    ) : (
                      <Badge tone="warn">Open to anyone</Badge>
                    )}
                  </div>
                  <div className="muted">
                    {x.target} via site {x.site}
                    {x.siteOnline != null &&
                      (x.siteOnline ? " (online)" : " (offline)")}{" "}
                    · <Badge tone={healthTone(x.health)}>{x.health}</Badge> ·{" "}
                    {x.mapping} by {x.via} · {x.connection}
                    {x.stale && " · stale"}
                  </div>
                  {x.openUrl && (
                    <a href={x.openUrl} target="_blank" rel="noreferrer">
                      <ExternalLink size={14} /> Open in Pangolin
                    </a>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </Modal>
  );
}
