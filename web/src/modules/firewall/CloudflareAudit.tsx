// Bot scores and the DNS audit of Cloudflare zones, read once an hour
// (docs/FIREWALL.md#cloudflare).
import { useState } from "react";
import { Ago, Panel, Status } from "../../components/workspace";
import { titleCase } from "../../lib/workspaces";
import { botRows } from "./insight";
import type { CloudflareConnection } from "./model";

export function CloudflareAuditPanels({
  connections,
}: {
  connections: CloudflareConnection[];
}) {
  const zones = connections.flatMap((c) =>
    c.zones
      .filter((z) => z.auditedAt)
      .map((z) => ({ ...z, key: c.id + z.id, connection: c.name })),
  );
  const [chosen, setChosen] = useState("");
  const z = zones.find((x) => x.key === chosen) ?? zones[0];
  if (!z) return null;
  return (
    <>
      <div className="toolbar">
        <label className="inline-field">
          Zone{" "}
          <select value={z.key} onChange={(e) => setChosen(e.target.value)}>
            {zones.map((x) => (
              <option key={x.key} value={x.key}>
                {x.name}
                {connections.length > 1 && ` (${x.connection})`}
              </option>
            ))}
          </select>
        </label>
        <Ago at={z.auditedAt!} prefix="audited " />
      </div>
      <div className="workspace-columns">
        <Panel title="Bot Scores" meta="Last 24 hours">
          {!z.bots || z.bots.message ? (
            <p className="panel-text">{z.bots?.message || "Not read yet."}</p>
          ) : (
            <>
              <dl className="facts">
                {botRows(z.bots).map((r) => (
                  <div key={r.label}>
                    <dt>{r.label}</dt>
                    <dd>
                      {r.value.toLocaleString()} requests{" "}
                      <span className="muted">{r.share}%</span>
                    </dd>
                  </div>
                ))}
              </dl>
              {z.bots.sources.length > 0 && (
                <p className="help-text">
                  Scored by{" "}
                  {z.bots.sources
                    .map((s) => `${s.key} (${s.count.toLocaleString()})`)
                    .join(", ")}
                  .
                </p>
              )}
            </>
          )}
        </Panel>
        <Panel
          title="DNS Audit"
          meta={
            z.dns
              ? `${z.dns.records} records, ${z.dns.proxied} proxied`
              : undefined
          }
          flush
        >
          {z.dns?.message && <p className="panel-note">{z.dns.message}</p>}
          {z.dns?.dnssec && (
            <p className="panel-note">DNSSEC: {titleCase(z.dns.dnssec)}</p>
          )}
          {!z.dns ? (
            <p className="panel-note">Not read yet.</p>
          ) : z.dns.findings.length === 0 ? (
            !z.dns.message && <p className="panel-note">Nothing found.</p>
          ) : (
            <div className="table-scroll">
              <table aria-label="Findings about the zone's DNS records">
                <thead>
                  <tr>
                    <th>Record</th>
                    <th>Severity</th>
                    <th>Finding</th>
                  </tr>
                </thead>
                <tbody>
                  {z.dns.findings.map((f, i) => (
                    <tr key={f.kind + f.name + i}>
                      <td className="wrap-anywhere">
                        <code>{f.name}</code>
                      </td>
                      <td>
                        <Status
                          tone={
                            f.severity === "high"
                              ? "bad"
                              : f.severity === "medium"
                                ? "warn"
                                : "neutral"
                          }
                        >
                          {titleCase(f.severity)}
                        </Status>
                      </td>
                      <td>{f.text}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {z.dns?.more && (
            <p className="panel-note">Only the first 200 are shown.</p>
          )}
        </Panel>
      </div>
    </>
  );
}
