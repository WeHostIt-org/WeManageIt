import { useEffect, useState, type FormEvent } from "react";
import { parseBlock } from "../agents/agentOptions";
import { AgentServerProvider } from "../../components/AgentOptionBlock";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, TableWrap } from "../../components/ui";
import { backupGateServed, useEdition } from "../../lib/edition";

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
  const edition = useEdition();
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
          What backups protect on each Server: the Server's files, its Docker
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
      {/* Only image updates, vulnerability fixes and package updates consult
          the gate; WeRecoverIt runs none of them (docs/EDITIONS.md). */}
      {backupGateServed(edition) && <UpdateGate />}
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
            {s.error &&
              (parseBlock(s.error) ? (
                <AgentServerProvider id={s.id} name={s.name}>
                  <ErrorBox error={s.error} />
                </AgentServerProvider>
              ) : (
                <p className="notice" role="note">
                  {s.error}
                </p>
              ))}
            {shown.length === 0 ? (
              <p className="muted">Everything here is protected.</p>
            ) : (
              <TableWrap>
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
              </TableWrap>
            )}
          </section>
        );
      })}
    </>
  );
}

type GateSettings = {
  mode: string;
  maxAgeHours: number;
  copies: number;
  verifyDays: number;
  version: number;
};

// UpdateGate sets the backup gate updates pass first: the data each update
// affects must be backed up recently, in enough repositories, and
// restore-tested.
function UpdateGate() {
  const [gate, setGate] = useState<GateSettings | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    void api<GateSettings>("/backup-gate")
      .then(setGate)
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!gate) return;
    try {
      setGate(await api<GateSettings>("/backup-gate", "PUT", gate));
      setNotice("Saved.");
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  if (!gate) return <ErrorBox error={error} />;
  const set = (k: keyof GateSettings, v: string | number) =>
    setGate({ ...gate, [k]: v });
  return (
    <form className="panel" aria-label="Update gate" onSubmit={save}>
      <h3>Backup Gate Before Updates</h3>
      <p className="muted">
        Image updates and vulnerability fixes check that the data they affect
        (each container's volumes and mounts, or the Server's files) has a
        recent copy in enough repositories and a passed restore test. An
        unverified or unknown backup does not count.
      </p>
      <ErrorBox error={error} />
      <div className="form-grid">
        <Field label="Gate">
          <select
            value={gate.mode}
            onChange={(e) => set("mode", e.target.value)}
          >
            <option value="off">Off</option>
            <option value="warn">Warn: update, noting what is missing</option>
            <option value="block">Block: wait until it is backed up</option>
          </select>
        </Field>
        <Field label="Copy within (hours)">
          <input
            type="number"
            min={1}
            max={8760}
            value={gate.maxAgeHours}
            onChange={(e) => set("maxAgeHours", Number(e.target.value))}
          />
        </Field>
        <Field label="Repositories with a copy">
          <input
            type="number"
            min={1}
            max={5}
            value={gate.copies}
            onChange={(e) => set("copies", Number(e.target.value))}
          />
        </Field>
        <Field label="Restore-tested within (days)">
          <input
            type="number"
            min={1}
            max={365}
            value={gate.verifyDays}
            onChange={(e) => set("verifyDays", Number(e.target.value))}
          />
        </Field>
      </div>
      <button type="submit">Save Gate</button>{" "}
      {notice && <small role="status">{notice}</small>}
    </form>
  );
}
