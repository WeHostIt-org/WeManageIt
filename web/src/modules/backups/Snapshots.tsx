import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, Empty, ErrorBox, Field } from "../../components/ui";
import { size } from "./format";
import { JobDialog } from "../jobs/Executions";

export type Snapshot = {
  id: string;
  snapshot: string;
  repositoryId: string;
  repositoryName: string;
  time: string;
  host: string;
  paths: string[];
  tags: string[];
  bytes: number;
  files: number;
  added: number;
  policyId: string;
  policyName: string;
  source: string;
  volume: string;
  runId: string;
  jobId: string;
  provenance: string;
  recordedBy: string;
  recordedAt: string;
};
type Page = { items: Snapshot[]; nextCursor: string; hosts: string[] };
type Named = { id: string; name: string };

// day turns a date input's value into the start of that day, local time.
const day = (d: string) => (d ? new Date(d + "T00:00:00").toISOString() : "");

// Snapshots lists the snapshot catalog of every repository, newest first.
export default function Snapshots() {
  const [policies, setPolicies] = useState<Named[]>([]),
    [repositories, setRepositories] = useState<Named[]>([]),
    [filter, setFilter] = useState({
      policy: "",
      repository: "",
      host: "",
      provenance: "",
      from: "",
      to: "",
    }),
    [page, setPage] = useState<Page | null>(null),
    [job, setJob] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    void Promise.all([
      api<Named[]>("/backup-policies"),
      api<Named[]>("/backup-repositories"),
    ])
      .then(([p, r]) => {
        setPolicies(p);
        setRepositories(r);
      })
      .catch((e) => setError(message(e)));
  }, []);
  function query(cursor: string) {
    const q = new URLSearchParams();
    for (const [k, v] of Object.entries(filter)) {
      if (!v) continue;
      if (k === "from") q.set(k, day(v));
      else if (k === "to") {
        // Through the end of the chosen day.
        const next = new Date(v + "T00:00:00");
        next.setDate(next.getDate() + 1);
        q.set(k, next.toISOString());
      } else q.set(k, v);
    }
    if (cursor) q.set("cursor", cursor);
    return "/backup-snapshots?" + q.toString();
  }
  async function load(cursor = "") {
    try {
      const next = await api<Page>(query(cursor));
      setPage((prev) =>
        cursor && prev
          ? { ...next, items: [...prev.items, ...next.items] }
          : next,
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [filter]);
  const set = (k: keyof typeof filter) => (v: string) =>
    setFilter({ ...filter, [k]: v });
  return (
    <>
      <div className="toolbar">
        <span className="muted">
          Every snapshot WeManageIt knows of, in every repository: made by
          policies, or found in a repository and imported.
        </span>
      </div>
      <div className="form-grid" aria-label="Filter snapshots" role="search">
        <Field label="Policy">
          <select
            value={filter.policy}
            onChange={(e) => set("policy")(e.target.value)}
          >
            <option value="">Any</option>
            {policies.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Repository">
          <select
            value={filter.repository}
            onChange={(e) => set("repository")(e.target.value)}
          >
            <option value="">Any</option>
            {repositories.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Host">
          <select
            value={filter.host}
            onChange={(e) => set("host")(e.target.value)}
          >
            <option value="">Any</option>
            {page?.hosts.map((h) => (
              <option key={h} value={h}>
                {h}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Origin">
          <select
            value={filter.provenance}
            onChange={(e) => set("provenance")(e.target.value)}
          >
            <option value="">Any</option>
            <option value="backup">Made by a policy</option>
            <option value="imported">Imported</option>
          </select>
        </Field>
        <Field label="From">
          <input
            type="date"
            value={filter.from}
            onChange={(e) => set("from")(e.target.value)}
          />
        </Field>
        <Field label="Through">
          <input
            type="date"
            value={filter.to}
            onChange={(e) => set("to")(e.target.value)}
          />
        </Field>
      </div>
      <ErrorBox error={error} />
      {page?.items.length === 0 && (
        <Empty title="No snapshots">
          Snapshots appear here after backups, and when a repository's catalog
          is synchronized or imported.
        </Empty>
      )}
      {page && page.items.length > 0 && (
        <div className="table-wrap">
          <table aria-label="Repository snapshots">
            <thead>
              <tr>
                <th>TIME</th>
                <th>SNAPSHOT</th>
                <th>REPOSITORY</th>
                <th>POLICY</th>
                <th>HOST</th>
                <th>PATHS</th>
                <th>SIZE</th>
                <th>ORIGIN</th>
              </tr>
            </thead>
            <tbody>
              {page.items.map((s) => (
                <tr key={s.id}>
                  <td>{new Date(s.time).toLocaleString()}</td>
                  <td>
                    <span className="mono" title={s.snapshot}>
                      {s.snapshot.slice(0, 8)}
                    </span>
                    {s.tags.length > 0 && (
                      <small className="mono">{s.tags.join(", ")}</small>
                    )}
                  </td>
                  <td>{s.repositoryName}</td>
                  <td>
                    {s.policyName || <span className="muted">—</span>}
                    {s.source && (
                      <small>
                        {s.source}
                        {s.volume && " · volume " + s.volume}
                      </small>
                    )}
                  </td>
                  <td>{s.host}</td>
                  <td>
                    <span className="mono">{s.paths[0]}</span>
                    {s.paths.length > 1 && (
                      <small>and {s.paths.length - 1} more</small>
                    )}
                  </td>
                  <td>
                    {s.bytes ? size(s.bytes) : "—"}
                    {s.files > 0 && (
                      <small>
                        {s.files.toLocaleString()} files
                        {s.added > 0 && ", " + size(s.added) + " added"}
                      </small>
                    )}
                  </td>
                  <td>
                    {s.provenance === "backup" ? (
                      s.jobId ? (
                        <button
                          className="text-button"
                          onClick={() => setJob(s.jobId)}
                        >
                          <Badge tone="good">Backup run</Badge>
                        </button>
                      ) : (
                        <Badge tone="good">Backup run</Badge>
                      )
                    ) : (
                      <>
                        <Badge tone="neutral">Imported</Badge>
                        <small>
                          by {s.recordedBy || "WeManageIt"}{" "}
                          {new Date(s.recordedAt).toLocaleDateString()}
                        </small>
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {page?.nextCursor && (
        <button onClick={() => void load(page.nextCursor)}>Load more</button>
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </>
  );
}
