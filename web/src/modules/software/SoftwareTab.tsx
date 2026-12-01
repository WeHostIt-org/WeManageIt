// SoftwareTab is the Software tab of a Server or Stack: the packages of
// the host and of each image its containers run, from the SBOMs
// vulnerability scans keep, with CycloneDX and SPDX export.
import { useCallback, useEffect, useState } from "react";
import { Download, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Ago, MetricStrip, Panel } from "../../components/workspace";
import { Badge, Empty, ErrorBox } from "../../components/ui";
import FilterBar, { type Chip } from "../../components/FilterBar";
import { JobDialog } from "../jobs/Executions";
import type { Job } from "../jobs/model";
import {
  artifactLabel,
  ecosystemLabel,
  hostNote,
  liveKeys,
  noFilters,
  query,
  type Filters,
  type Inventory,
} from "./model";

const pageSize = 200;

export default function SoftwareTab({
  kind,
  id,
  serverId,
  name,
  admin,
}: {
  kind: "server" | "stack";
  id: string;
  serverId: string;
  name: string;
  admin: boolean;
}) {
  const [inv, setInv] = useState<Inventory | null>(null),
    [error, setError] = useState(""),
    [filters, setFilters] = useState<Filters>(noFilters),
    [limit, setLimit] = useState(pageSize),
    [job, setJob] = useState("");
  const base = `/vulnerabilities/software/${kind === "server" ? "servers" : "stacks"}/${id}`;
  const load = useCallback(
    () =>
      api<Inventory>(base + query(filters, { limit }))
        .then((r) => (setInv(r), setError("")))
        .catch((e) => setError(message(e))),
    [base, filters, limit],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useLive(liveKeys(serverId), load);

  async function refresh() {
    try {
      const j = await api<Job>("/vulnerabilities/scan", "POST", {
        environmentId: serverId,
      });
      setJob(j.id);
    } catch (e) {
      setError(message(e));
    }
  }

  const set = (patch: Partial<Filters>) => {
    setFilters((f) => ({ ...f, ...patch }));
    setLimit(pageSize);
  };
  const chips: Chip[] = [];
  if (filters.ecosystem)
    chips.push({
      key: "ecosystem",
      label: "Ecosystem: " + ecosystemLabel(filters.ecosystem),
      remove: () => set({ ecosystem: "" }),
    });
  if (filters.artifact && inv) {
    const a = inv.artifacts.find((x) => x.id === filters.artifact);
    chips.push({
      key: "artifact",
      label: "In: " + (a ? artifactLabel(a) : "one SBOM"),
      remove: () => set({ artifact: "" }),
    });
  }
  if (filters.version)
    chips.push({
      key: "version",
      label: "Version: " + filters.version,
      remove: () => set({ version: "" }),
    });
  if (filters.license)
    chips.push({
      key: "license",
      label: "License: " + filters.license,
      remove: () => set({ license: "" }),
    });

  const images = inv?.artifacts.filter((a) => a.kind !== "host") ?? [];
  const host = inv?.artifacts.find((a) => a.kind === "host");
  const indexed = inv?.artifacts
    .map((a) => a.indexed)
    .filter((x): x is string => !!x)
    .sort()
    .at(-1);
  const packages = inv?.artifacts.reduce((n, a) => n + a.components, 0) ?? 0;
  const os = host?.os || images.find((a) => a.os)?.os || "";
  const byId = new Map(inv?.artifacts.map((a) => [a.id, a]) ?? []);
  const note = inv ? hostNote(inv) : "";
  const exportPath = "/api" + base + "/export";

  return (
    <>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
      <MetricStrip
        label={`${name} software summary`}
        items={[
          { label: "Packages", value: inv ? packages.toLocaleString() : "…" },
          { label: "Images", value: inv ? String(images.length) : "…" },
          { label: "Operating System", value: os || "Unknown" },
          {
            label: "Last Indexed",
            value: indexed ? <Ago at={indexed} /> : "Never",
          },
        ]}
      />
      <ErrorBox error={error} />
      {note && (
        <p className="notice" role="status">
          {note}
        </p>
      )}
      <Panel
        title="Software"
        meta={
          kind === "server"
            ? "Host packages and the contents of each image"
            : "Contents of the images this Stack runs"
        }
        action={
          <div className="button-row">
            {admin && (
              <button type="button" onClick={() => void refresh()}>
                <RefreshCw size={16} aria-hidden="true" />
                Refresh Inventory
              </button>
            )}
            <a className="button" href={exportPath} download>
              <Download size={16} aria-hidden="true" />
              Export CycloneDX
            </a>
            <a className="button" href={exportPath + "?format=spdx"} download>
              <Download size={16} aria-hidden="true" />
              Export SPDX
            </a>
          </div>
        }
      >
        {inv && inv.artifacts.length === 0 ? (
          <Empty
            title="No Inventory Yet"
            action={
              admin ? (
                <button type="button" onClick={() => void refresh()}>
                  Refresh Inventory
                </button>
              ) : undefined
            }
          >
            {inv.scanned
              ? `No SBOMs are linked to ${name} yet.`
              : `Software is listed after the first vulnerability scan of this ${kind === "server" ? "Server" : "Stack's Server"}.`}
          </Empty>
        ) : (
          <>
            <FilterBar
              search={filters.q}
              onSearch={(q) => set({ q })}
              searchLabel={`Search ${name} software`}
              placeholder="Package, source package or purl"
              chips={chips}
              shown={inv?.packages.length ?? 0}
              total={inv?.total ?? 0}
              noun="Packages"
              onClear={() => set(noFilters)}
            >
              <label>
                Ecosystem
                <select
                  value={filters.ecosystem}
                  onChange={(e) => set({ ecosystem: e.target.value })}
                >
                  <option value="">Any</option>
                  {(inv?.ecosystems ?? []).map((e) => (
                    <option key={e} value={e}>
                      {ecosystemLabel(e)}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                Found In
                <select
                  value={filters.artifact}
                  onChange={(e) => set({ artifact: e.target.value })}
                >
                  <option value="">Anywhere</option>
                  {(inv?.artifacts ?? []).map((a) => (
                    <option key={a.id} value={a.id}>
                      {artifactLabel(a)}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                Version
                <input
                  value={filters.version}
                  placeholder="3.0, 3.0.* or >=3.0.10"
                  onChange={(e) => set({ version: e.target.value })}
                />
              </label>
              <label>
                License
                <input
                  value={filters.license}
                  onChange={(e) => set({ license: e.target.value })}
                />
              </label>
            </FilterBar>
            {inv && inv.packages.length === 0 ? (
              <p className="muted">No packages match these filters.</p>
            ) : (
              <div
                className="table-scroll"
                tabIndex={0}
                aria-label={`${name} packages`}
              >
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Name</th>
                      <th scope="col">Version</th>
                      <th scope="col">Ecosystem</th>
                      <th scope="col">Licenses</th>
                      <th scope="col">Found In</th>
                    </tr>
                  </thead>
                  <tbody>
                    {inv?.packages.map((p) => {
                      const a = byId.get(p.artifactId);
                      return (
                        <tr key={p.artifactId + "/" + p.ref}>
                          <th scope="row">
                            <span className="mono">{p.name}</span>
                            {p.source && (
                              <small className="muted">
                                Source package {p.source}
                              </small>
                            )}
                          </th>
                          <td className="mono">{p.version}</td>
                          <td>{ecosystemLabel(p.ecosystem)}</td>
                          <td>{p.licenses.join(", ") || "—"}</td>
                          <td>
                            {a ? (
                              <>
                                <Badge>
                                  {a.kind === "host" ? "Host" : "Image"}
                                </Badge>{" "}
                                {a.kind === "host" ? name : a.name}
                                {a.uses.length > 0 && (
                                  <small className="muted">
                                    {a.uses.map((u) => u.resource).join(", ")}
                                  </small>
                                )}
                              </>
                            ) : (
                              "—"
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
            {inv && inv.packages.length < inv.total && (
              <button
                type="button"
                onClick={() => setLimit((l) => l + pageSize)}
              >
                Show More ({(inv.total - inv.packages.length).toLocaleString()}{" "}
                more)
              </button>
            )}
          </>
        )}
      </Panel>
    </>
  );
}
