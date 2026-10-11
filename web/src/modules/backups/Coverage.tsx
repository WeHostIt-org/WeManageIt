import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field } from "../../components/ui";

type Resource = {
  kind: string;
  name: string;
  detail: string;
  status: string;
  reason: string;
  policies: string[];
  lastCopy: string | null;
  lastVerified: string | null;
};
type CoverageData = {
  servers: {
    id: string;
    name: string;
    error?: string;
    resources: Resource[];
  }[];
  totals: Record<string, number>;
  staleHours: number;
  verifyDays: number;
};

const statuses: Record<string, [string, string]> = {
  unprotected: ["bad", "Unprotected"],
  stale: ["bad", "Stale"],
  unverified: ["warn", "Unverified"],
  protected: ["good", "Protected"],
  stateless: ["neutral", "No data"],
};
const kinds: Record<string, string> = {
  host: "Server",
  volume: "Volume",
  container: "Container",
};

// Coverage shows which servers, volumes and containers backups protect,
// and which are unprotected, stale or never restore-tested.
export default function Coverage() {
  const [data, setData] = useState<CoverageData | null>(null),
    [staleHours, setStaleHours] = useState(48),
    [verifyDays, setVerifyDays] = useState(30),
    [problems, setProblems] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    void api<CoverageData>(
      `/backup-coverage?staleHours=${staleHours}&verifyDays=${verifyDays}`,
    )
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [staleHours, verifyDays]);
  const when = (at: string | null) =>
    at ? new Date(at).toLocaleString() : "Never";
  return (
    <>
      <div className="toolbar">
        <span className="muted">
          What backups protect on each server: the server's files, its Docker
          volumes, and its containers through the volumes and directories they
          mount.
        </span>
      </div>
      <div className="form-grid" role="search" aria-label="Coverage limits">
        <Field
          label="Stale after (hours)"
          hint="Without a successful copy for this long."
        >
          <input
            type="number"
            min={1}
            max={8760}
            value={staleHours}
            onChange={(e) => setStaleHours(Number(e.target.value) || 48)}
          />
        </Field>
        <Field
          label="Verified within (days)"
          hint="A passed restore test of its data in this time."
        >
          <input
            type="number"
            min={1}
            max={8760}
            value={verifyDays}
            onChange={(e) => setVerifyDays(Number(e.target.value) || 30)}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={problems}
            onChange={(e) => setProblems(e.target.checked)}
          />
          Only what needs attention
        </label>
      </div>
      <ErrorBox error={error} />
      {data && (
        <section className="backup-stats" aria-label="Coverage totals">
          {Object.entries(statuses).map(([key, [, label]]) => (
            <div className="stat" key={key}>
              <strong>{data.totals[key] ?? 0}</strong>
              <span>{label}</span>
            </div>
          ))}
        </section>
      )}
      {data?.servers.map((s) => {
        const shown = s.resources.filter(
          (r) => !problems || !["protected", "stateless"].includes(r.status),
        );
        return (
          <section key={s.id} aria-label={"Coverage of " + s.name}>
            <h3>{s.name}</h3>
            {s.error && (
              <p className="notice" role="note">
                {s.error}
              </p>
            )}
            {shown.length === 0 ? (
              <p className="muted">Everything here is protected.</p>
            ) : (
              <div className="table-wrap">
                <table aria-label={"Resources of " + s.name}>
                  <thead>
                    <tr>
                      <th>RESOURCE</th>
                      <th>STATUS</th>
                      <th>POLICIES</th>
                      <th>LAST COPY</th>
                      <th>LAST VERIFIED</th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((r) => (
                      <tr key={r.kind + r.name}>
                        <td>
                          <strong>{r.name}</strong>
                          <small>
                            {kinds[r.kind] ?? r.kind}
                            {r.detail && " · " + r.detail}
                          </small>
                        </td>
                        <td>
                          <Badge tone={statuses[r.status]?.[0] ?? "neutral"}>
                            {statuses[r.status]?.[1] ?? r.status}
                          </Badge>
                          {r.reason && <small>{r.reason}</small>}
                        </td>
                        <td>
                          {r.policies.length ? (
                            r.policies.join(", ")
                          ) : (
                            <span className="muted">—</span>
                          )}
                        </td>
                        <td>
                          {r.status === "stateless" ? "—" : when(r.lastCopy)}
                        </td>
                        <td>
                          {r.status === "stateless"
                            ? "—"
                            : when(r.lastVerified)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
        );
      })}
    </>
  );
}
