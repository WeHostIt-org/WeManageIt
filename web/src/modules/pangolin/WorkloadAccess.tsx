import { useEffect, useState } from "react";
import { ExternalLink, Send } from "lucide-react";
import { Publish } from "./Publish";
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
  managed: string;
  owner: string;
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
  admin,
  onClose,
  inline = false,
}: {
  environmentId: string;
  container: string;
  admin: boolean;
  onClose?: () => void;
  // inline shows the same evidence as a panel on a container's page.
  inline?: boolean;
}) {
  const [access, setAccess] = useState<Access | null>(null),
    [publishing, setPublishing] = useState(false),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  function load() {
    void api<Access>(
      `/environments/${environmentId}/pangolin-access?container=${encodeURIComponent(container)}`,
    )
      .then(setAccess)
      .catch((e) => setError(message(e)));
  }
  useEffect(load, [environmentId, container]);
  async function unpublish(x: Exposure) {
    // The managed workload is server/container/name or
    // server/service/project/service.
    const [, kind, ...rest] = x.managed.split("/");
    if (
      !confirm(
        `Remove ${x.name} from Pangolin? Only what WeManageIt created is removed.`,
      )
    )
      return;
    try {
      const job = await api<{ id: string }>(
        `/pangolin/connections/${x.connectionId}/unpublish`,
        "POST",
        { environmentId, [kind]: rest.join("/") },
      );
      setNotice("Unpublishing as execution " + job.id.slice(0, 8));
      setTimeout(load, 2000);
    } catch (e) {
      setError(message(e));
    }
  }
  if (publishing)
    return (
      <Publish
        environmentId={environmentId}
        container={container}
        service={access?.service ?? ""}
        onClose={() => setPublishing(false)}
        onDone={load}
      />
    );
  const body = (
    <>
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {admin && (
        <div className="toolbar">
          <button onClick={() => setPublishing(true)}>
            <Send size={16} />
            Publish through Pangolin
          </button>
        </div>
      )}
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
                  {x.managed && (
                    <div className="muted">
                      Managed by{" "}
                      {x.owner === "wemanageit" ? "WeManageIt" : x.owner}
                      {admin && x.owner === "wemanageit" && (
                        <>
                          {" "}
                          <button onClick={() => void unpublish(x)}>
                            Unpublish
                          </button>
                        </>
                      )}
                    </div>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </>
  );
  return inline || !onClose ? (
    <section className="rpanel" aria-label="Pangolin access">
      <header>
        <h2>Pangolin access</h2>
      </header>
      <div className="rpanel-body">{body}</div>
    </section>
  ) : (
    <Modal title={container + " · networking & access"} onClose={onClose} wide>
      {body}
    </Modal>
  );
}
