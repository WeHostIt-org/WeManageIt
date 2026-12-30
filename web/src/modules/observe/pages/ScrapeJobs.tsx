// Scrape jobs (Observe › Ingestion › Pull Sources): Prometheus /metrics
// addresses that Core or an agent reads on a schedule, and their targets.
import { useState } from "react";
import { Plus } from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { currentEdition, serves } from "../../../lib/edition";
import { useLive } from "../../../lib/live";
import { confirmAction } from "../../../components/ConfirmDialog";
import { HelpTip } from "../../../components/HelpTip";
import { LoadingPlaceholder } from "../../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import { Ago, Panel, Status } from "../../../components/workspace";
import {
  IntervalHint,
  LiveForm,
  splitList,
  useLiveForm,
  useLoad,
} from "./common";

type ScrapeJob = {
  id: string;
  name: string;
  scraper: "core" | "agent";
  agentServer: string;
  targets: string[] | null;
  discovery: { containers: boolean; httpSd: string };
  // 0 uses the instance's default collection interval.
  intervalSeconds: number;
  effectiveIntervalSeconds?: number;
  activeSeries?: number;
  timeoutSeconds: number;
  metricsPath: string;
  scheme: string;
  honorLabels: boolean;
  relabel: unknown[] | null;
  metricRelabel: unknown[] | null;
  auth: Record<string, boolean> | null;
  basicUser: string;
  allowPrivate: boolean;
  sampleLimit: number;
  environmentId: string;
  enabled: boolean;
  lastScrape: string | null;
  lastError: string;
  targetsUp: number;
  targetsDown: number;
  version: number;
};
type Target = {
  target: string;
  up: boolean;
  error: string;
  samples: number;
  durationSeconds: number;
  at: string;
};
export function ScrapeJobs({ environments }: { environments: Environment[] }) {
  const list = useLoad(() => api<ScrapeJob[]>("/observe/scrape-jobs"), [], {
    keys: ["api:/observe/scrape-jobs"],
  });
  const [editing, setEditing] = useState<ScrapeJob | "new" | null>(null);
  const [targets, setTargets] = useState<{
    job: ScrapeJob;
    list: Target[] | null;
    error: string;
  } | null>(null);
  const [error, setError] = useState("");
  const showTargets = (job: ScrapeJob, quiet = false) => {
    if (!quiet) setTargets({ job, list: null, error: "" });
    return api<Target[]>(`/observe/scrape-jobs/${job.id}/targets`)
      .then((l) =>
        setTargets((t) =>
          t && t.job.id === job.id ? { job, list: l, error: "" } : t,
        ),
      )
      .catch((e) =>
        setTargets((t) =>
          t && t.job.id === job.id
            ? { job, list: t.list ?? [], error: message(e) }
            : t,
        ),
      );
  };
  // Each scrape that changes a target's health publishes the job.
  useLive(
    targets ? [`api:/observe/scrape-jobs/${targets.job.id}`] : [],
    () => targets && showTargets(targets.job, true),
  );
  return (
    <Panel
      title="Scrape Jobs"
      detail="Read Prometheus /metrics addresses on a schedule."
      action={
        <button type="button" onClick={() => setEditing("new")}>
          <Plus size={16} aria-hidden="true" /> New Scrape Job
        </button>
      }
      flush
    >
      <ErrorBox error={error || list.error} />
      {list.data && list.data.length === 0 && (
        <p className="panel-note">
          No scrape jobs.{" "}
          <HelpTip as="span" doc="observe">
            A job reads Prometheus /metrics endpoints on a schedule, from{" "}
            {currentEdition().product} or an agent.
          </HelpTip>
        </p>
      )}
      {list.data && list.data.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Scrape jobs"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Job</th>
                <th scope="col">Read By</th>
                <th scope="col">Targets</th>
                <th scope="col">Last Read</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((j) => (
                <tr key={j.id}>
                  <th scope="row">
                    {j.name}
                    <span className="ox-detail">
                      every {j.effectiveIntervalSeconds ?? j.intervalSeconds} s
                      {!j.intervalSeconds ? " (default)" : ""} · {j.scheme}://…
                      {j.metricsPath}
                    </span>
                  </th>
                  <td>
                    {j.scraper === "agent"
                      ? `Agent on ${environments.find((e) => e.id === j.agentServer)?.name ?? j.agentServer}`
                      : currentEdition().product}
                  </td>
                  <td>
                    {!j.enabled ? (
                      <Status tone="neutral">Disabled</Status>
                    ) : j.targetsDown ? (
                      <Status tone="bad">
                        {j.targetsDown} down, {j.targetsUp} up
                      </Status>
                    ) : (
                      <Status tone={j.targetsUp ? "good" : "unknown"}>
                        {j.targetsUp ? `${j.targetsUp} up` : "Not scraped yet"}
                      </Status>
                    )}
                  </td>
                  <td>
                    {j.lastScrape ? <Ago at={j.lastScrape} /> : "Never"}
                    {j.lastError && (
                      <span className="ox-detail">{j.lastError}</span>
                    )}
                  </td>
                  <td>
                    <div className="button-row">
                      <button type="button" onClick={() => showTargets(j)}>
                        Targets
                      </button>
                      <button type="button" onClick={() => setEditing(j)}>
                        Edit
                      </button>
                      <button
                        type="button"
                        onClick={async () => {
                          if (
                            await confirmAction({
                              title: `Delete Scrape Job “${j.name}”?`,
                              confirmLabel: "Delete Scrape Job",
                              danger: true,
                            })
                          )
                            api(`/observe/scrape-jobs/${j.id}`, "DELETE")
                              .then(() => list.reload())
                              .catch((e) => setError(message(e)));
                        }}
                      >
                        Delete
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {targets && (
        <Modal
          title={`Targets of ${targets.job.name}`}
          onClose={() => setTargets(null)}
          wide
        >
          <ErrorBox error={targets.error} />
          {!targets.list && <LoadingPlaceholder label="Reading targets…" />}
          {targets.list && (
            <div
              className="table-scroll"
              tabIndex={0}
              role="region"
              aria-label="Targets"
            >
              <table className="ox-table">
                <thead>
                  <tr>
                    <th scope="col">Target</th>
                    <th scope="col">State</th>
                    <th scope="col" className="num">
                      Samples
                    </th>
                    <th scope="col" className="num">
                      Duration
                    </th>
                    <th scope="col">Scraped</th>
                  </tr>
                </thead>
                <tbody>
                  {targets.list.map((t) => (
                    <tr key={t.target}>
                      <th scope="row">{t.target}</th>
                      <td>
                        <Status tone={t.up ? "good" : "bad"}>
                          {t.up ? "Up" : "Down"}
                        </Status>
                        {t.error && (
                          <span className="ox-detail">{t.error}</span>
                        )}
                      </td>
                      <td className="num">{t.samples}</td>
                      <td className="num">
                        {(t.durationSeconds * 1000).toFixed(0)} ms
                      </td>
                      <td>
                        <Ago at={t.at} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Modal>
      )}
      {editing && (
        <ScrapeForm
          job={editing === "new" ? null : editing}
          latest={
            editing === "new"
              ? null
              : list.data?.find((x) => x.id === editing.id)
          }
          environments={environments}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void list.reload();
          }}
        />
      )}
    </Panel>
  );
}

function ScrapeForm({
  job,
  latest,
  environments,
  onClose,
  onSaved,
}: {
  job: ScrapeJob | null;
  latest: ScrapeJob | null | undefined;
  environments: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [j, setJ] = useState<Partial<ScrapeJob>>(
    job ?? {
      name: "",
      scraper: "core",
      agentServer: "",
      targets: [],
      discovery: { containers: false, httpSd: "" },
      intervalSeconds: 0,
      timeoutSeconds: 10,
      metricsPath: "/metrics",
      scheme: "http",
      honorLabels: false,
      relabel: [],
      metricRelabel: [],
      basicUser: "",
      allowPrivate: false,
      sampleLimit: 0,
      environmentId: "",
      enabled: true,
    },
  );
  const [password, setPassword] = useState<string | undefined>(undefined);
  const [bearer, setBearer] = useState<string | undefined>(undefined);
  const [relabel, setRelabel] = useState(
    JSON.stringify(j.relabel ?? [], null, 2),
  );
  const [error, setError] = useState("");
  const live = useLiveForm(latest, {
    values: { j, relabel, password, bearer },
    init: (x: ScrapeJob) => ({
      j: x as Partial<ScrapeJob>,
      relabel: JSON.stringify(x.relabel ?? [], null, 2),
      password: undefined as string | undefined,
      bearer: undefined as string | undefined,
    }),
    apply: (v) => {
      setJ(v.j);
      setRelabel(v.relabel);
      setPassword(v.password);
      setBearer(v.bearer);
    },
    version: (x) => x.version,
  });
  const save = () => {
    let rl: unknown[] = [];
    try {
      rl = JSON.parse(relabel || "[]");
    } catch {
      setError("Relabel rules are not valid JSON.");
      return;
    }
    const body = {
      ...j,
      relabel: rl,
      basicPassword: password ?? "",
      bearerToken: bearer ?? "",
    };
    (job
      ? api(`/observe/scrape-jobs/${job.id}`, "PUT", body)
      : api("/observe/scrape-jobs", "POST", body)
    )
      .then(onSaved)
      .catch((e) => setError(message(e)));
  };
  return (
    <Modal
      title={job ? `Edit ${job.name}` : "New Scrape Job"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <div className="ox-grid">
          <Field label="Name">
            <input
              value={j.name ?? ""}
              onChange={(e) => setJ({ ...j, name: e.target.value })}
              required
            />
          </Field>
          <Field label="Scraped by">
            <select
              value={j.scraper}
              onChange={(e) =>
                setJ({ ...j, scraper: e.target.value as "core" | "agent" })
              }
            >
              <option value="core">{currentEdition().product}</option>
              <option value="agent">An agent</option>
            </select>
          </Field>
          {j.scraper === "agent" && (
            <Field label="Agent">
              <select
                value={j.agentServer}
                onChange={(e) => setJ({ ...j, agentServer: e.target.value })}
                required
              >
                <option value="">Choose a Server</option>
                {environments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Label data with Server">
            <select
              value={j.environmentId}
              onChange={(e) => setJ({ ...j, environmentId: e.target.value })}
            >
              <option value="">None (instance level)</option>
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Scheme">
            <select
              value={j.scheme}
              onChange={(e) => setJ({ ...j, scheme: e.target.value })}
            >
              <option value="http">http</option>
              <option value="https">https</option>
            </select>
          </Field>
          <Field label="Metrics path">
            <input
              value={j.metricsPath ?? ""}
              onChange={(e) => setJ({ ...j, metricsPath: e.target.value })}
            />
          </Field>
          <Field label="Interval (Seconds)">
            <input
              type="number"
              min={0}
              max={3600}
              value={j.intervalSeconds}
              aria-describedby="scrape-interval-hint"
              onChange={(e) =>
                setJ({ ...j, intervalSeconds: Number(e.target.value) })
              }
            />
            <span id="scrape-interval-hint">
              <IntervalHint
                seconds={j.intervalSeconds ?? 0}
                effective={job?.effectiveIntervalSeconds}
                series={job?.activeSeries}
              />
            </span>
          </Field>
          <Field label="Timeout (seconds)">
            <input
              type="number"
              min={1}
              value={j.timeoutSeconds}
              onChange={(e) =>
                setJ({ ...j, timeoutSeconds: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Sample limit (0 for none)">
            <input
              type="number"
              min={0}
              value={j.sampleLimit}
              onChange={(e) =>
                setJ({ ...j, sampleLimit: Number(e.target.value) })
              }
            />
          </Field>
        </div>
        <Field label="Targets (host:port, one per line)">
          <textarea
            rows={4}
            value={(j.targets ?? []).join("\n")}
            onChange={(e) => setJ({ ...j, targets: splitList(e.target.value) })}
          />
        </Field>
        <fieldset className="ox-checks">
          <legend>Discovery</legend>
          {/* A Server's containers only where the edition runs them. */}
          {(serves(currentEdition(), "containers") ||
            !!j.discovery?.containers) && (
            <label className="check">
              <input
                type="checkbox"
                checked={!!j.discovery?.containers}
                onChange={(e) =>
                  setJ({
                    ...j,
                    discovery: {
                      httpSd: j.discovery?.httpSd ?? "",
                      containers: e.target.checked,
                    },
                  })
                }
              />
              Containers labelled prometheus.io/scrape=true on{" "}
              {j.scraper === "agent"
                ? "the agent's Server"
                : "the Server the data is labelled with"}
            </label>
          )}
          <Field label="HTTP service discovery address">
            <input
              type="url"
              value={j.discovery?.httpSd ?? ""}
              onChange={(e) =>
                setJ({
                  ...j,
                  discovery: {
                    containers: !!j.discovery?.containers,
                    httpSd: e.target.value,
                  },
                })
              }
            />
          </Field>
        </fieldset>
        <div className="ox-grid">
          <Field label="Basic auth user">
            <input
              value={j.basicUser ?? ""}
              onChange={(e) => setJ({ ...j, basicUser: e.target.value })}
            />
          </Field>
          <Field
            label={
              j.auth?.basicPassword && password === undefined
                ? "Basic auth password: stored"
                : "Basic auth password"
            }
          >
            <input
              type="password"
              autoComplete="new-password"
              placeholder={j.auth?.basicPassword ? "Leave empty to keep" : ""}
              value={password ?? ""}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          <Field
            label={
              j.auth?.bearerToken && bearer === undefined
                ? "Bearer token: stored"
                : "Bearer token"
            }
          >
            <input
              type="password"
              autoComplete="new-password"
              placeholder={j.auth?.bearerToken ? "Leave empty to keep" : ""}
              value={bearer ?? ""}
              onChange={(e) => setBearer(e.target.value)}
            />
          </Field>
        </div>
        {(j.auth?.basicPassword || j.auth?.bearerToken) && (
          <div className="button-row">
            {j.auth?.basicPassword && (
              <button type="button" onClick={() => setPassword("-")}>
                Remove the Stored Password
              </button>
            )}
            {j.auth?.bearerToken && (
              <button type="button" onClick={() => setBearer("-")}>
                Remove the Stored Token
              </button>
            )}
          </div>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={!!j.honorLabels}
            onChange={(e) => setJ({ ...j, honorLabels: e.target.checked })}
          />
          Honor labels from the target
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={!!j.allowPrivate}
            onChange={(e) => setJ({ ...j, allowPrivate: e.target.checked })}
          />
          Allow private network addresses (needed for targets on your own
          network when {currentEdition().product} scrapes)
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={!!j.enabled}
            onChange={(e) => setJ({ ...j, enabled: e.target.checked })}
          />
          Enabled
        </label>
        <Field label="Relabel rules (Prometheus relabel_configs as JSON)">
          <textarea
            rows={4}
            className="ox-mono"
            value={relabel}
            onChange={(e) => setRelabel(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary">
            {job ? "Save" : "Create the Job"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
