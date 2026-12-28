import { useEffect, useMemo, useState } from "react";
import { RefreshCw } from "lucide-react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import {
  Badge,
  Empty,
  ErrorBox,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  filterResources,
  loadProjects,
  loadResources,
  type Project,
  type Resource,
} from "./api";
import "./iac.css";

const cloudNames: Record<string, string> = {
  hetzner: "Hetzner Cloud",
  digitalocean: "DigitalOcean",
};

/** IacResources lists what each OpenTofu or Terraform environment's newest
 * built-in state manages: address, type, the provider's ID and addresses,
 * never other attributes. Cloud servers among them show on Cloud with a
 * Managed by IaC badge. */
export default function IacResources() {
  const [list, setList] = useState<Resource[] | null>(null),
    [projects, setProjects] = useState<Project[]>([]),
    [environment, setEnvironment] = useState(""),
    [q, setQ] = useState(""),
    [error, setError] = useState("");
  async function load(env = environment) {
    try {
      setList(await loadResources(env));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load(environment);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [environment]);
  useEffect(() => {
    loadProjects()
      .then(setProjects)
      .catch(() => setProjects([]));
  }, []);
  const shown = useMemo(() => filterResources(list ?? [], q), [list, q]);
  const environments = projects
    .filter((p) => p.tool !== "ansible")
    .flatMap((p) =>
      (p.environments ?? []).map((e) => ({
        id: e.id,
        name: p.name + " / " + e.name,
      })),
    );
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow="INFRASTRUCTURE AS CODE"
        title="IaC Resources"
        description="What each environment's built-in state manages, linked to Cloud servers and the inventory."
        action={
          <span className="iac-actions">
            <label className="iac-inline">
              <span>Environment</span>
              <select
                aria-label="Environment"
                value={environment}
                onChange={(e) => setEnvironment(e.target.value)}
              >
                <option value="">Every Environment</option>
                {environments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
              </select>
            </label>
            <button onClick={() => void load()}>
              <RefreshCw size={16} />
              Refresh
            </button>
          </span>
        }
      />
      <ErrorBox error={error} />
      <p className="help-text">
        Each new version of an environment&apos;s built-in state replaces its
        list. Only the address, type, provider, the provider&apos;s ID and
        addresses are read; values the state marks sensitive never are. State
        kept in the repository&apos;s own backend is not listed.
      </p>
      <label className="iac-inline iac-search">
        <span>Search</span>
        <input
          type="search"
          value={q}
          placeholder="Address, type, ID or IP address"
          onChange={(e) => setQ(e.target.value)}
        />
      </label>
      {list === null ? (
        !error && <p className="muted">Loading resources…</p>
      ) : shown.length === 0 ? (
        <Empty title="No Resources">
          {list.length === 0
            ? "No environment with built-in state manages resources yet. They appear after an apply, or when state is imported."
            : "No resource matches the search."}
        </Empty>
      ) : (
        <TableWrap label="IaC resources">
          <table className="iac-table">
            <thead>
              <tr>
                <th scope="col">Resource</th>
                <th scope="col">Environment</th>
                <th scope="col">Provider ID</th>
                <th scope="col">Addresses</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((r) => (
                <tr key={r.id}>
                  <td>
                    <strong className="iac-name iac-code-text">
                      {r.address}
                    </strong>
                    <small className="iac-sub">
                      {r.type} · {r.provider}
                    </small>
                    {r.cloud && (
                      <Badge tone="info">
                        {(cloudNames[r.cloud] ?? r.cloud) + " Server"}
                      </Badge>
                    )}
                  </td>
                  <td>
                    {r.project} / {r.environment}
                    <small className="iac-sub">
                      Updated {formatDateTime(r.updatedAt)}
                    </small>
                  </td>
                  <td className="iac-code-text">{r.externalId || "—"}</td>
                  <td>{r.addresses.join(", ") || "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </section>
  );
}
