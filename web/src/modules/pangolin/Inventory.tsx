import { useEffect, useState } from "react";
import { Link2, Plus, RefreshCw } from "lucide-react";
import {
  ConnectorCell,
  ProvisionSite,
  SiteAction,
  type Connector,
} from "./Sites";
import { PangolinChanges } from "./Changes";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";

type Target = {
  targetId: number;
  siteId: number;
  ip: string;
  port: number;
  enabled: boolean;
  healthStatus: string | null;
};
type Candidate = { kind: string; resource: string; via: string };
export type Mapping = {
  objectKind: string;
  objectId: string;
  siteId: string;
  state: "linked" | "matched" | "ambiguous" | "unmapped";
  environmentId: string;
  environmentName: string;
  kind: string;
  resource: string;
  via: string;
  candidates: Candidate[];
  reason: string;
  target?: Target;
};
type Site = {
  siteId: number;
  niceId: string;
  name: string;
  type: string;
  online: boolean;
  newtVersion: string;
  environmentId: string;
  environmentName: string;
};
type Resource = {
  resourceId: number;
  name: string;
  mode: string;
  enabled: boolean;
  blockAccess: boolean;
  address: string;
  authentication: string[];
  mappings: Mapping[];
  managedBy: string;
};
type Private = {
  siteResourceId: number;
  siteId: number;
  name: string;
  mode: string;
  destination: string;
  mapping: Mapping;
};
export type Inventory = {
  syncedAt: string | null;
  stale: boolean;
  error: string;
  sites: Site[];
  resources: Resource[];
  private: Private[];
  domains: { domainId: string; baseDomain: string; verified: boolean }[];
  roles: { roleId: number; name: string; isAdmin: boolean }[];
  summary: Record<string, number>;
  conflicts: string[];
};
type Environment = { id: string; name: string };

export const mappingTone = (state: string) =>
  state === "linked" || state === "matched"
    ? "good"
    : state === "ambiguous"
      ? "warn"
      : "bad";

export function workload(m: Mapping) {
  if (m.kind === "host") return m.environmentName + " (host)";
  if (m.kind === "network") return m.resource;
  return (m.environmentName ? m.environmentName + " / " : "") + m.resource;
}

// Inventory imports a connection's sites, resources and domains and maps
// targets to workloads on the servers sites are linked to.
export function PangolinInventory({ connectionId }: { connectionId: string }) {
  const [inv, setInv] = useState<Inventory | null>(null),
    [envs, setEnvs] = useState<Environment[]>([]),
    [linking, setLinking] = useState<Mapping | null>(null),
    [connectors, setConnectors] = useState<Connector[]>([]),
    [provisioning, setProvisioning] = useState(false),
    [siteAction, setSiteAction] = useState<{
      site: Site;
      action: "rotate" | "update" | "adopt";
    } | null>(null),
    [note, setNote] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    setInv(null);
    void api<Inventory>(`/pangolin/connections/${connectionId}/inventory`)
      .then(setInv)
      .catch((e) => setError(message(e)));
    void api<Environment[]>("/environments")
      .then(setEnvs)
      .catch(() => {});
    loadConnectors();
  }, [connectionId]);
  function loadConnectors() {
    void api<Connector[]>(`/pangolin/connections/${connectionId}/connectors`)
      .then(setConnectors)
      .catch(() => {});
  }
  async function sync() {
    setBusy(true);
    try {
      setInv(
        await api<Inventory>(
          `/pangolin/connections/${connectionId}/sync`,
          "POST",
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function linkSite(site: number, environmentId: string) {
    try {
      setInv(
        await api<Inventory>(
          `/pangolin/connections/${connectionId}/sites/${site}/link`,
          "PUT",
          { environmentId },
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  const siteName = (id: number | string) =>
    inv?.sites.find((s) => String(s.siteId) === String(id))?.name ??
    "site " + id;
  return (
    <section className="panel" aria-label="Inventory">
      <div className="toolbar">
        <h3>Inventory</h3>
        <button disabled={busy} onClick={() => void sync()}>
          <RefreshCw size={16} />
          {busy ? "Importing…" : "Import now"}
        </button>
        <button onClick={() => setProvisioning(true)}>
          <Plus size={16} />
          Create site
        </button>
      </div>
      <ErrorBox error={error} />
      {note && <p role="status">{note}</p>}
      {inv && (
        <>
          <p className="muted" aria-label="Freshness">
            {inv.syncedAt
              ? "Imported " + new Date(inv.syncedAt).toLocaleString()
              : "Not imported yet"}
            {inv.stale && inv.syncedAt && " · stale"}
            {inv.error && " · last import failed: " + inv.error}
            {Object.keys(inv.summary).length > 0 &&
              " · " +
                Object.entries(inv.summary)
                  .map(([k, v]) => `${v} ${k}`)
                  .join(", ")}
          </p>
          {inv.conflicts.length > 0 && (
            <div
              className="notice"
              role="note"
              aria-label="Ownership conflicts"
            >
              Two configuration owners claim the same objects; keep one:
              <ul>
                {inv.conflicts.map((c) => (
                  <li key={c}>{c}</li>
                ))}
              </ul>
            </div>
          )}
          {inv.sites.length > 0 && (
            <div className="table-wrap">
              <table aria-label="Pangolin sites">
                <thead>
                  <tr>
                    <th>Site</th>
                    <th>Connector</th>
                    <th>Server it reaches</th>
                  </tr>
                </thead>
                <tbody>
                  {inv.sites.map((s) => (
                    <tr key={s.siteId}>
                      <td>
                        {s.name}{" "}
                        <Badge tone={s.online ? "good" : "bad"}>
                          {s.online ? "online" : "offline"}
                        </Badge>
                      </td>
                      <td>
                        {s.type}
                        {s.newtVersion && " " + s.newtVersion}
                        <div>
                          <ConnectorCell
                            connector={connectors.find(
                              (c) => c.siteId === String(s.siteId),
                            )}
                            siteName={s.name}
                            canAdopt={!!s.environmentId}
                            onAction={(action) =>
                              setSiteAction({ site: s, action })
                            }
                          />
                        </div>
                      </td>
                      <td>
                        <select
                          aria-label={"Server for site " + s.name}
                          value={s.environmentId}
                          onChange={(e) =>
                            void linkSite(s.siteId, e.target.value)
                          }
                        >
                          <option value="">Not linked</option>
                          {envs.map((e) => (
                            <option key={e.id} value={e.id}>
                              {e.name}
                            </option>
                          ))}
                        </select>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {inv.resources.length > 0 && (
            <div className="table-wrap">
              <table aria-label="Pangolin resources">
                <thead>
                  <tr>
                    <th>Resource</th>
                    <th>Access</th>
                    <th>Target</th>
                    <th>Workload</th>
                  </tr>
                </thead>
                <tbody>
                  {inv.resources.flatMap((r) =>
                    (r.mappings.length ? r.mappings : [null]).map((m, i) => (
                      <tr key={r.resourceId + ":" + i}>
                        <td>
                          {r.name}
                          <div className="muted">
                            {r.address} · {r.mode.toUpperCase()}
                            {!r.enabled && " · disabled"}
                            {r.blockAccess && " · blocked"}
                          </div>
                          {r.managedBy && (
                            <div className="muted">
                              Managed by {r.managedBy}
                            </div>
                          )}
                        </td>
                        <td>
                          {r.mode === "tcp" || r.mode === "udp" ? (
                            <Badge tone="warn">
                              No Pangolin authentication
                            </Badge>
                          ) : r.authentication.length ? (
                            r.authentication.join(", ")
                          ) : (
                            <Badge tone="warn">Public</Badge>
                          )}
                        </td>
                        <td className="mono">
                          {m?.target
                            ? `${m.target.ip}:${m.target.port} via ${siteName(m.target.siteId)}`
                            : "No targets"}
                        </td>
                        <td>
                          {m && (
                            <MappingCell
                              mapping={m}
                              onLink={() => setLinking(m)}
                            />
                          )}
                        </td>
                      </tr>
                    )),
                  )}
                </tbody>
              </table>
            </div>
          )}
          {inv.private.length > 0 && (
            <div className="table-wrap">
              <table aria-label="Pangolin private resources">
                <thead>
                  <tr>
                    <th>Private resource</th>
                    <th>Destination</th>
                    <th>Workload</th>
                  </tr>
                </thead>
                <tbody>
                  {inv.private.map((p) => (
                    <tr key={p.siteResourceId}>
                      <td>{p.name}</td>
                      <td className="mono">
                        {p.destination} via {siteName(p.siteId)}
                      </td>
                      <td>
                        <MappingCell mapping={p.mapping} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {inv.domains.length > 0 && (
            <p>
              Domains:{" "}
              {inv.domains
                .map((d) => d.baseDomain + (d.verified ? "" : " (unverified)"))
                .join(", ")}
            </p>
          )}
        </>
      )}
      {inv && (
        <PangolinChanges
          connectionId={connectionId}
          resources={inv.resources}
        />
      )}
      {provisioning && (
        <ProvisionSite
          connectionId={connectionId}
          envs={envs}
          onClose={() => setProvisioning(false)}
          onQueued={(n) => {
            setProvisioning(false);
            setNote(n);
          }}
        />
      )}
      {siteAction && (
        <SiteAction
          connectionId={connectionId}
          siteId={String(siteAction.site.siteId)}
          siteName={siteAction.site.name}
          action={siteAction.action}
          environmentId={siteAction.site.environmentId}
          onClose={() => setSiteAction(null)}
          onQueued={(n) => {
            setSiteAction(null);
            setNote(n);
            loadConnectors();
          }}
        />
      )}
      {linking && (
        <LinkTarget
          connectionId={connectionId}
          mapping={linking}
          envs={envs}
          onClose={() => setLinking(null)}
          onLinked={(next) => {
            setInv(next);
            setLinking(null);
          }}
        />
      )}
    </section>
  );
}

function MappingCell({
  mapping,
  onLink,
}: {
  mapping: Mapping;
  onLink?: () => void;
}) {
  return (
    <>
      <Badge tone={mappingTone(mapping.state)}>{mapping.state}</Badge>{" "}
      {(mapping.state === "matched" || mapping.state === "linked") &&
        workload(mapping)}
      <div className="muted">
        {mapping.state === "ambiguous"
          ? mapping.reason +
            ": " +
            mapping.candidates.map((c) => c.resource).join(", ")
          : mapping.state === "unmapped"
            ? mapping.reason
            : mapping.via}
      </div>
      {onLink && mapping.target && (
        <button
          className="icon-button"
          aria-label={"Link target " + mapping.objectId}
          onClick={onLink}
        >
          <Link2 size={16} />
        </button>
      )}
    </>
  );
}

function LinkTarget({
  connectionId,
  mapping,
  envs,
  onClose,
  onLinked,
}: {
  connectionId: string;
  mapping: Mapping;
  envs: Environment[];
  onClose: () => void;
  onLinked: (inv: Inventory) => void;
}) {
  const first = mapping.candidates[0];
  const [environmentId, setEnvironmentId] = useState(
      mapping.environmentId || envs[0]?.id || "",
    ),
    [kind, setKind] = useState(first?.kind ?? mapping.kind ?? "container"),
    [resource, setResource] = useState(first?.resource ?? mapping.resource),
    [error, setError] = useState("");
  async function save(clear = false) {
    try {
      onLinked(
        await api<Inventory>(
          `/pangolin/connections/${connectionId}/targets/${mapping.objectId}/link`,
          "PUT",
          clear ? { environmentId: "" } : { environmentId, kind, resource },
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal
      title={`Link ${mapping.target?.ip}:${mapping.target?.port}`}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      <p className="muted">
        Say which workload this target reaches. Links are kept until removed,
        across imports.
      </p>
      {mapping.candidates.length > 0 && (
        <Field label="Candidate">
          <select
            value={resource}
            onChange={(e) => {
              const c = mapping.candidates.find(
                (x) => x.resource === e.target.value,
              );
              setResource(e.target.value);
              if (c) setKind(c.kind);
            }}
          >
            {mapping.candidates.map((c) => (
              <option key={c.kind + c.resource} value={c.resource}>
                {c.resource} ({c.via})
              </option>
            ))}
          </select>
        </Field>
      )}
      <Field label="Server">
        <select
          value={environmentId}
          onChange={(e) => setEnvironmentId(e.target.value)}
        >
          {envs.map((e) => (
            <option key={e.id} value={e.id}>
              {e.name}
            </option>
          ))}
        </select>
      </Field>
      <Field label="Kind">
        <select value={kind} onChange={(e) => setKind(e.target.value)}>
          <option value="container">Container</option>
          <option value="service">Compose service (project/service)</option>
          <option value="host">The server itself</option>
        </select>
      </Field>
      {kind !== "host" && (
        <Field label="Workload">
          <input
            className="mono"
            value={resource}
            onChange={(e) => setResource(e.target.value)}
          />
        </Field>
      )}
      <div className="form-actions">
        {mapping.state === "linked" && (
          <button type="button" onClick={() => void save(true)}>
            Remove link
          </button>
        )}
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button className="primary" onClick={() => void save()}>
          Link
        </button>
      </div>
    </Modal>
  );
}
