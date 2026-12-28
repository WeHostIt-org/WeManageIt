import { Button } from "../../components/Button";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { ArrowLeft, Download, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Item = {
  key: string;
  kind: string;
  name: string;
  server?: string;
  status: "new" | "exists" | "unmapped" | "unsupported";
  detail: string;
  notes: string[];
  selected: boolean;
  result?: { status: "created" | "skipped" | "failed"; message: string };
};
type Server = {
  name: string;
  kind: string;
  connection: string;
  tags: string[];
  environmentId: string;
  environment: string;
};
type Plan = {
  id: string;
  source: "komodo" | "portainer";
  address: string;
  title: string;
  createdAt: string;
  version: number;
  appliedAt: string | null;
  servers: Server[];
  items: Item[];
  notes: string[];
};
type Summary = {
  id: string;
  source: string;
  address: string;
  createdAt: string;
  createdBy: string;
  appliedAt: string | null;
  items: number;
};

const groups: [string, string][] = [
  ["setting", "Settings"],
  ["environment", "Servers and Tags"],
  ["git-account", "Git Accounts"],
  ["registry", "Registries"],
  ["variable", "Shared Values"],
  ["repository", "Git Repositories"],
  ["checkout", "Checkouts"],
  ["network", "Networks"],
  ["volume", "Volumes"],
  ["stack", "Compose Stacks"],
  ["build", "Image Builds"],
  ["container", "Containers"],
  ["action", "Actions"],
  ["procedure", "Procedures"],
  ["alerter", "Alerters"],
  ["user", "Users"],
];
const statuses: Record<Item["status"], [string, string]> = {
  new: ["New", "good"],
  exists: ["Already here", "neutral"],
  unmapped: ["Map its server", "warn"],
  unsupported: ["Not supported", "neutral"],
};
const results: Record<string, [string, string]> = {
  created: ["Imported", "good"],
  skipped: ["Skipped", "neutral"],
  failed: ["Failed", "bad"],
};
const sourceNames = { komodo: "Komodo", portainer: "Portainer" };

// Import brings servers, stacks, containers, repositories and settings
// over from Komodo or Portainer, with a reviewed plan.
export default function Import({
  environments,
}: {
  environments: Environment[];
}) {
  const [list, setList] = useState<Summary[]>([]),
    [plan, setPlan] = useState<Plan | null>(null),
    [source, setSource] = useState<"komodo" | "portainer">("komodo"),
    [form, setForm] = useState({ address: "", key: "", secret: "", token: "" }),
    [files, setFiles] = useState<{ name: string; content: string }[]>([]),
    [chosen, setChosen] = useState<Set<string>>(new Set()),
    [deploy, setDeploy] = useState(true),
    [job, setJob] = useState(""),
    [remove, setRemove] = useState<Summary | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(""),
    [confirm, setConfirm] = useState(false);
  const docker = environments.filter((e) => e.kind !== "kubernetes");
  async function loadList() {
    try {
      setList(await api<Summary[]>("/imports"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void loadList();
  }, []);
  function show(p: Plan) {
    setPlan(p);
    setChosen(new Set(p.items.filter((i) => i.selected).map((i) => i.key)));
    setError("");
  }
  async function act<T>(label: string, fn: () => Promise<T>) {
    setBusy(label);
    setError("");
    try {
      return await fn();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function scan(e: FormEvent) {
    e.preventDefault();
    const body =
      source === "komodo"
        ? files.length
          ? { source, files }
          : {
              source,
              address: form.address,
              key: form.key,
              secret: form.secret,
            }
        : { source, address: form.address, token: form.token };
    const p = await act("Reading " + sourceNames[source] + "…", () =>
      api<Plan>("/imports", "POST", body),
    );
    if (p) {
      setForm({ ...form, key: "", secret: "", token: "" });
      setFiles([]);
      show(p);
      void loadList();
    }
  }
  async function open(id: string) {
    const p = await act("Loading…", () => api<Plan>("/imports/" + id));
    if (p) show(p);
  }
  async function map(server: string, environmentId: string) {
    if (!plan) return;
    const servers = Object.fromEntries(
      plan.servers.map((s) => [s.name, s.environmentId]),
    );
    servers[server] = environmentId;
    const p = await act("Updating…", () =>
      api<Plan>(`/imports/${plan.id}/mapping`, "PUT", {
        servers,
        version: plan.version,
      }),
    );
    if (p) show(p);
  }
  async function apply() {
    if (!plan) return;
    setConfirm(false);
    const j = await act("Starting…", () =>
      api<Job>(`/imports/${plan.id}/apply`, "POST", {
        items: [...chosen],
        deploy,
        version: plan.version,
      }),
    );
    if (j) setJob(j.id);
  }
  const counts = useMemo(() => {
    const c = { new: 0, exists: 0, unmapped: 0, unsupported: 0 };
    plan?.items.forEach((i) => c[i.status]++);
    return c;
  }, [plan]);
  function toggle(keys: string[], on: boolean) {
    const next = new Set(chosen);
    keys.forEach((k) => (on ? next.add(k) : next.delete(k)));
    setChosen(next);
  }
  return (
    <>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            if (plan) void open(plan.id);
            void loadList();
          }}
        />
      )}
      <SectionTitle
        helpDoc="imports"
        eyebrow="MOVE IN"
        title="Import"
        description="Bring servers, stacks, containers, repositories and settings over from Komodo or Portainer. Nothing changes until you review the plan."
        action={
          plan && (
            <button onClick={() => setPlan(null)}>
              <ArrowLeft size={17} />
              All Imports
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {busy && (
        <div className="notice" role="status">
          {busy}
        </div>
      )}
      {!plan ? (
        <>
          <HelpTip doc="imports" className="muted small">
            Moving from Uptime Kuma? Its monitors, notifications, maintenance
            and status pages are imported under{" "}
            <a href={"#" + encodeURIComponent("Uptime import")}>
              Status → Uptime Import
            </a>
            .
          </HelpTip>
          <section className="panel">
            <h3>Read a Source</h3>
            <form onSubmit={scan}>
              <fieldset className="segmented">
                <legend>Import from</legend>
                {(["komodo", "portainer"] as const).map((s) => (
                  <label key={s}>
                    <input
                      type="radio"
                      name="source"
                      checked={source === s}
                      onChange={() => setSource(s)}
                    />
                    {sourceNames[s]}
                  </label>
                ))}
              </fieldset>
              {!(source === "komodo" && files.length > 0) && (
                <Field
                  helpDoc="imports"
                  label={sourceNames[source] + " address"}
                  hint={
                    source === "komodo"
                      ? "Komodo Core's URL, such as https://komodo.example.org"
                      : "Portainer's URL, such as https://portainer.example.org:9443"
                  }
                >
                  <input
                    type="url"
                    required
                    value={form.address}
                    onChange={(e) =>
                      setForm({ ...form, address: e.target.value })
                    }
                  />
                </Field>
              )}
              {source === "komodo" && files.length === 0 && (
                <div className="form-grid">
                  <Field
                    helpDoc="imports"
                    label="API key"
                    hint="Settings → Profile → API keys, from an administrator so secrets and accounts are included"
                  >
                    <input
                      required
                      autoComplete="off"
                      value={form.key}
                      onChange={(e) =>
                        setForm({ ...form, key: e.target.value })
                      }
                    />
                  </Field>
                  <Field label="API secret">
                    <input
                      required
                      type="password"
                      autoComplete="off"
                      value={form.secret}
                      onChange={(e) =>
                        setForm({ ...form, secret: e.target.value })
                      }
                    />
                  </Field>
                </div>
              )}
              {source === "komodo" && (
                <Field
                  helpDoc="imports"
                  label="Or upload resource TOML"
                  hint="Komodo's export or resource sync files. Files carry no tokens, networks, volumes or running state."
                >
                  <input
                    type="file"
                    multiple
                    accept=".toml,text/plain"
                    onChange={async (e) =>
                      setFiles(
                        await Promise.all(
                          [...(e.target.files ?? [])].map(async (f) => ({
                            name: f.name,
                            content: await f.text(),
                          })),
                        ),
                      )
                    }
                  />
                </Field>
              )}
              {source === "portainer" && (
                <Field
                  helpDoc="imports"
                  label="Access token"
                  hint="My account → Access tokens, from an administrator"
                >
                  <input
                    required
                    type="password"
                    autoComplete="off"
                    value={form.token}
                    onChange={(e) =>
                      setForm({ ...form, token: e.target.value })
                    }
                  />
                </Field>
              )}
              <p className="muted small">
                Credentials are used for this read only and are not saved. What
                the source returns, including secrets, is stored encrypted with
                the import until you delete it.
              </p>
              <div className="form-actions">
                <button className="primary" disabled={!!busy}>
                  <Download size={17} />
                  Read {sourceNames[source]}
                </button>
              </div>
            </form>
          </section>
          {list.length > 0 && (
            <TableWrap>
              <table aria-label="Imports">
                <thead>
                  <tr>
                    <th>Source</th>
                    <th>Read</th>
                    <th>Applied</th>
                    <th>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {list.map((s) => (
                    <tr key={s.id}>
                      <td>
                        <strong>
                          {sourceNames[s.source as "komodo"] ?? s.source}
                        </strong>
                        <small className="mono">{s.address}</small>
                      </td>
                      <td>
                        {formatDateTime(s.createdAt)}
                        <small>{s.createdBy}</small>
                      </td>
                      <td>
                        {s.appliedAt ? (
                          <>
                            {formatDateTime(s.appliedAt)}
                            <small>{s.items} item(s)</small>
                          </>
                        ) : (
                          <span className="muted">Not yet</span>
                        )}
                      </td>
                      <td>
                        <div className="button-row">
                          <button onClick={() => void open(s.id)}>
                            Review
                          </button>
                          <button
                            className="icon-button destructive"
                            aria-label={"Delete import of " + s.address}
                            title="Delete"
                            onClick={() => setRemove(s)}
                          >
                            <Trash2 size={16} />
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </>
      ) : (
        <>
          <section className="update-summary" aria-label="Import summary">
            <div>
              <span>{sourceNames[plan.source]}</span>
              <strong>{plan.title || plan.address}</strong>
              <small>
                Read {formatDateTime(plan.createdAt)}
                {plan.appliedAt &&
                  " · applied " + formatDateTime(plan.appliedAt)}
              </small>
            </div>
            <div>
              <span>New</span>
              <strong>{counts.new}</strong>
              <small>{counts.exists} already in WeManageIt</small>
            </div>
            <div>
              <span>Waiting</span>
              <strong>{counts.unmapped}</strong>
              <small>
                {counts.unmapped
                  ? "Map their servers below"
                  : "Every server is mapped"}
                {counts.unsupported > 0 &&
                  ` · ${counts.unsupported} not supported`}
              </small>
            </div>
          </section>
          {plan.notes.length > 0 && (
            <details className="panel">
              <summary>
                {plan.notes.length} note(s) about what is not imported
              </summary>
              <ul>
                {plan.notes.map((n, i) => (
                  <li key={i}>{n}</li>
                ))}
              </ul>
            </details>
          )}
          <h3>Servers</h3>
          <HelpTip doc="imports" className="muted">
            Map each {sourceNames[plan.source]} server to a WeManageIt
            environment. Resources already there are skipped; missing ones are
            created.
          </HelpTip>
          <TableWrap>
            <table aria-label="Servers">
              <thead>
                <tr>
                  <th>Source Server</th>
                  <th>WeManageIt Environment</th>
                </tr>
              </thead>
              <tbody>
                {plan.servers.map((s) => (
                  <tr key={s.name}>
                    <td>
                      <strong>{s.name}</strong>
                      <small>
                        {s.connection}
                        {s.tags.length > 0 && " · " + s.tags.join(", ")}
                      </small>
                    </td>
                    <td>
                      {s.kind === "docker" ? (
                        <select
                          aria-label={"Environment for " + s.name}
                          value={s.environmentId}
                          disabled={!!busy}
                          onChange={(e) => void map(s.name, e.target.value)}
                        >
                          <option value="">Not mapped</option>
                          {docker.map((e) => (
                            <option key={e.id} value={e.id}>
                              {e.name}
                            </option>
                          ))}
                        </select>
                      ) : (
                        <span className="muted">
                          {s.kind === "kubernetes"
                            ? "Kubernetes: connect it under Kubernetes"
                            : "Not a Docker server"}
                        </span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          {plan.items.length === 0 && (
            <Empty title="Nothing to Import">
              The source has no resources WeManageIt can import.
            </Empty>
          )}
          {groups.map(([kind, label]) => {
            const items = plan.items.filter((i) => i.kind === kind);
            if (items.length === 0) return null;
            const selectable = items
              .filter((i) => i.status === "new")
              .map((i) => i.key);
            const all =
              selectable.length > 0 && selectable.every((k) => chosen.has(k));
            return (
              <section key={kind} aria-label={label}>
                <h3>
                  {label} <small className="muted">({items.length})</small>
                </h3>
                <TableWrap>
                  <table aria-label={label}>
                    <thead>
                      <tr>
                        <th>
                          <input
                            type="checkbox"
                            aria-label={"Select all " + label}
                            disabled={selectable.length === 0}
                            checked={all}
                            onChange={(e) =>
                              toggle(selectable, e.target.checked)
                            }
                          />
                        </th>
                        <th>Name</th>
                        <th>Status</th>
                        <th>Details</th>
                      </tr>
                    </thead>
                    <tbody>
                      {items.map((i) => (
                        <tr key={i.key}>
                          <td>
                            <input
                              type="checkbox"
                              aria-label={"Import " + i.name}
                              disabled={i.status !== "new"}
                              checked={chosen.has(i.key)}
                              onChange={(e) =>
                                toggle([i.key], e.target.checked)
                              }
                            />
                          </td>
                          <td>
                            <strong>{i.name}</strong>
                            {i.server && <small>{i.server}</small>}
                          </td>
                          <td>
                            <Badge tone={statuses[i.status][1]}>
                              {statuses[i.status][0]}
                            </Badge>
                            {i.result && (
                              <Badge tone={results[i.result.status][1]}>
                                {results[i.result.status][0]}
                              </Badge>
                            )}
                          </td>
                          <td>
                            {i.detail}
                            {[
                              ...i.notes,
                              ...(i.result?.message ? [i.result.message] : []),
                            ].map((n, x) => (
                              <small key={x}>{n}</small>
                            ))}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              </section>
            );
          })}
          <div className="panel import-apply">
            <label className="check">
              <input
                type="checkbox"
                checked={deploy}
                onChange={(e) => setDeploy(e.target.checked)}
              />
              Start containers and deploy stacks that were running at the source
              (when the environment does not already run them)
            </label>
            <div className="form-actions">
              <button
                className="primary"
                disabled={chosen.size === 0 || !!busy}
                onClick={() => setConfirm(true)}
              >
                Import {chosen.size} Item(s)
              </button>
            </div>
          </div>
        </>
      )}
      {confirm && plan && (
        <Modal
          title="Import the Selected Items?"
          onClose={() => setConfirm(false)}
        >
          <p>
            {chosen.size} item(s) are created in WeManageIt
            {deploy ? ", and running workloads are started" : ""}. Existing
            resources are not changed. Progress and results are saved in
            Executions.
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm(false)}>Cancel</button>
            <Button
              busyLabel="Importing…"
              className="primary"
              onClick={() => apply()}
            >
              Import
            </Button>
          </div>
        </Modal>
      )}
      {remove && (
        <Modal title="Delete This Import?" onClose={() => setRemove(null)}>
          <p>
            The saved scan of {remove.address}, including the secrets it read,
            is deleted. Imported resources stay.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void act("Deleting…", async () => {
                  await api(`/imports/${remove.id}`, "DELETE");
                  setRemove(null);
                  await loadList();
                })
              }
            >
              Delete Import
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
