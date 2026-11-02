// Software is the fleet-wide software inventory: every package the SBOMs
// of vulnerability scans list, grouped by name and version, with the
// Servers and Stacks that run it ("which Servers run openssl 3.0.x?").
import { Fragment, useCallback, useEffect, useState } from "react";
import { ChevronDown, ChevronRight, Search } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { searchHash } from "../../lib/search";
import { Empty, ErrorBox, SectionTitle } from "../../components/ui";
import { Ago } from "../../components/workspace";
import FilterBar, { type Chip } from "../../components/FilterBar";
import type { Detail } from "../../lib/workspaces";
import {
  ecosystemLabel,
  noFilters,
  query,
  searchQuery,
  whereLabel,
  type FleetPage,
  type Filters,
} from "./model";

const ecosystems = [
  "deb",
  "apk",
  "rpm",
  "npm",
  "pypi",
  "golang",
  "maven",
  "gem",
  "cargo",
  "nuget",
  "composer",
];
const pageSize = 100;

export default function Software({
  onOpen,
}: {
  onOpen: (detail: Detail) => void;
}) {
  const [filters, setFilters] = useState<Filters>(noFilters),
    [page, setPage] = useState<FleetPage | null>(null),
    [error, setError] = useState(""),
    [limit, setLimit] = useState(pageSize),
    [open, setOpen] = useState<string>("");
  const load = useCallback(
    () =>
      api<FleetPage>("/vulnerabilities/software" + query(filters, { limit }))
        .then((p) => (setPage(p), setError("")))
        .catch((e) => setError(message(e))),
    [filters, limit],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/vulnerabilities/software"], load);

  const set = (patch: Partial<Filters>) => {
    setFilters((f) => ({ ...f, ...patch }));
    setLimit(pageSize);
  };
  const chips: Chip[] = [];
  if (filters.name)
    chips.push({
      key: "name",
      label: "Name: " + filters.name,
      remove: () => set({ name: "" }),
    });
  if (filters.version)
    chips.push({
      key: "version",
      label: "Version: " + filters.version,
      remove: () => set({ version: "" }),
    });
  if (filters.ecosystem)
    chips.push({
      key: "ecosystem",
      label: "Ecosystem: " + ecosystemLabel(filters.ecosystem),
      remove: () => set({ ecosystem: "" }),
    });
  if (filters.license)
    chips.push({
      key: "license",
      label: "License: " + filters.license,
      remove: () => set({ license: "" }),
    });

  return (
    <section className="software-page">
      <SectionTitle
        eyebrow="KNOW WHAT RUNS"
        title="Software"
        description="Every package on your Servers and in the images they run, from the SBOMs vulnerability scans keep. Find which Servers and Stacks run a package or version."
        action={
          <a className="button" href={searchHash({ q: searchQuery(filters) })}>
            <Search size={16} aria-hidden="true" />
            Open in Search
          </a>
        }
      />
      <ErrorBox error={error} />
      {page && (
        <p className="muted">
          {page.servers.toLocaleString()} Server{page.servers === 1 ? "" : "s"}{" "}
          with an inventory
          {page.indexed && (
            <>
              {" "}
              · last indexed <Ago at={page.indexed} />
            </>
          )}
        </p>
      )}
      <FilterBar
        search={filters.q}
        onSearch={(q) => set({ q })}
        searchLabel="Search software"
        placeholder="Package, source package or purl"
        chips={chips}
        shown={page?.items.length ?? 0}
        total={page?.total ?? 0}
        noun="Packages"
        onClear={() => set(noFilters)}
      >
        <label>
          Exact Name
          <input
            value={filters.name}
            placeholder="openssl"
            onChange={(e) => set({ name: e.target.value })}
          />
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
          Ecosystem
          <select
            value={filters.ecosystem}
            onChange={(e) => set({ ecosystem: e.target.value })}
          >
            <option value="">Any</option>
            {ecosystems.map((e) => (
              <option key={e} value={e}>
                {ecosystemLabel(e)}
              </option>
            ))}
          </select>
        </label>
        <label>
          License
          <input
            value={filters.license}
            onChange={(e) => set({ license: e.target.value })}
          />
        </label>
      </FilterBar>
      {page && page.servers === 0 ? (
        <Empty title="No Inventory Yet">
          Software is listed after Servers are scanned for vulnerabilities. Scan
          a Server from Vulnerabilities to start.
        </Empty>
      ) : page && page.items.length === 0 ? (
        <p className="muted">No packages match these filters.</p>
      ) : (
        <div className="table-wrap">
          <table aria-label="Software">
            <thead>
              <tr>
                <th scope="col">Package</th>
                <th scope="col">Version</th>
                <th scope="col">Ecosystem</th>
                <th scope="col">Licenses</th>
                <th scope="col">Servers</th>
                <th scope="col">Stacks</th>
              </tr>
            </thead>
            <tbody>
              {page?.items.map((g) => {
                const key = g.name + "@" + g.version + "/" + g.ecosystem;
                const expanded = open === key;
                return (
                  <Fragment key={key}>
                    <tr>
                      <th scope="row">
                        <button
                          type="button"
                          className="row-link"
                          aria-expanded={expanded}
                          onClick={() => setOpen(expanded ? "" : key)}
                        >
                          {expanded ? (
                            <ChevronDown size={14} aria-hidden="true" />
                          ) : (
                            <ChevronRight size={14} aria-hidden="true" />
                          )}
                          <span className="mono">{g.name}</span>
                        </button>
                        {g.purl && (
                          <small className="mono muted">{g.purl}</small>
                        )}
                      </th>
                      <td className="mono">{g.version}</td>
                      <td>{ecosystemLabel(g.ecosystem)}</td>
                      <td>{g.licenses.join("; ") || "—"}</td>
                      <td>{g.servers}</td>
                      <td>{g.stacks}</td>
                    </tr>
                    {expanded && (
                      <tr className="detail-row">
                        <td colSpan={6}>
                          <ul className="plain-list">
                            {g.uses.map((u) => (
                              <li key={u.serverId + u.kind + u.resource}>
                                <button
                                  type="button"
                                  className="row-link"
                                  onClick={() =>
                                    onOpen({
                                      kind: "server",
                                      environment: u.serverId,
                                      tab: "software",
                                    })
                                  }
                                >
                                  {u.serverName || u.serverId}
                                </button>{" "}
                                · {whereLabel(u)}
                                {u.stackId && (
                                  <>
                                    {" "}
                                    · Stack{" "}
                                    <button
                                      type="button"
                                      className="row-link"
                                      onClick={() =>
                                        onOpen({
                                          kind: "stack",
                                          stack: u.stackId!,
                                          tab: "software",
                                        })
                                      }
                                    >
                                      {u.stack}
                                    </button>
                                  </>
                                )}
                              </li>
                            ))}
                            {g.uses.length < g.servers && (
                              <li className="muted">
                                Showing the first {g.uses.length} places.
                              </li>
                            )}
                          </ul>
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {page && page.items.length < page.total && (
        <button
          type="button"
          className="link-button"
          onClick={() => setLimit((l) => l + pageSize)}
        >
          Show More ({(page.total - page.items.length).toLocaleString()} more)
        </button>
      )}
    </section>
  );
}
