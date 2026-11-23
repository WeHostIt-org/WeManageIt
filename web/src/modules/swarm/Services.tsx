import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import {
  Container,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  RotateCw,
  Scaling,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  bytes,
  type Crumb,
} from "../../components/workspace";
import LogViewer from "../containers/LogViewer";
import {
  convergence,
  modeWord,
  ports,
  taskTone,
  type ServiceDetail,
  type SwarmService,
  type SwarmTask,
} from "./serviceTypes";

export type Access = { admin: boolean; operator: boolean };

// ServicesTab lists a Swarm's services, optionally one stack's.
export function ServicesTab({
  swarm,
  access,
  stack,
  onOpen,
  onCreate,
  onFromContainer,
}: {
  swarm: string;
  access: Access;
  stack?: string;
  onOpen: (name: string) => void;
  onCreate?: () => void;
  onFromContainer?: () => void;
}) {
  const [services, setServices] = useState<SwarmService[] | null>(null),
    [error, setError] = useState(""),
    [filter, setFilter] = useState("");
  async function load() {
    try {
      setServices(
        await api<SwarmService[]>(
          `/swarms/${swarm}/services` +
            (stack ? `?stack=${encodeURIComponent(stack)}` : ""),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [swarm, stack]);
  const shown = useMemo(() => {
    const q = filter.trim().toLowerCase();
    return (services ?? []).filter(
      (s) =>
        !q ||
        s.name.toLowerCase().includes(q) ||
        s.image.toLowerCase().includes(q) ||
        (s.stack ?? "").toLowerCase().includes(q),
    );
  }, [services, filter]);
  const below = (services ?? []).filter(
    (s) => convergence(s).tone === "bad" || convergence(s).tone === "warn",
  ).length;
  return (
    <>
      {!stack && (
        <div className="swarm-toolbar">
          <input
            type="search"
            aria-label="Filter services"
            placeholder="Filter by name, image or stack"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
          <span className="spacer" />
          <button type="button" onClick={() => void load()}>
            <RefreshCw size={17} aria-hidden="true" />
            Refresh
          </button>
          {access.admin && onFromContainer && (
            <button type="button" onClick={onFromContainer}>
              <Container size={17} aria-hidden="true" />
              From a Container
            </button>
          )}
          {access.admin && onCreate && (
            <button type="button" className="primary" onClick={onCreate}>
              <Plus size={17} aria-hidden="true" />
              Create Service
            </button>
          )}
        </div>
      )}
      <ErrorBox error={error} />
      <Panel
        title={stack ? "Services" : "Services"}
        flush
        meta={
          services
            ? `${services.length} total${below ? ` · ${below} need attention` : ""}`
            : undefined
        }
      >
        {!services && !error && (
          <LoadingPlaceholder label="Reading services…" inset />
        )}
        {services && services.length === 0 && (
          <p className="panel-note">
            {stack
              ? "This stack has no services."
              : "No services yet. Create one, deploy a stack, or deploy a container definition as a service."}
          </p>
        )}
        {services && services.length > 0 && (
          <div className="table-scroll" tabIndex={0} aria-label="Services">
            <table>
              <thead>
                <tr>
                  <th scope="col">Service</th>
                  <th scope="col">Tasks</th>
                  <th scope="col">Mode</th>
                  <th scope="col">Image</th>
                  <th scope="col">Ports</th>
                  <th scope="col">Updated</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((s) => {
                  const c = convergence(s);
                  return (
                    <tr key={s.id}>
                      <th scope="row">
                        <button
                          type="button"
                          className="row-link"
                          onClick={() => onOpen(s.name)}
                        >
                          {s.name}
                        </button>
                        {s.stack && !stack && (
                          <small className="row-detail">Stack {s.stack}</small>
                        )}
                      </th>
                      <td>
                        <Status tone={c.tone}>{c.text}</Status>
                      </td>
                      <td>
                        {modeWord[s.mode]}
                        {s.mode === "replicated" && (
                          <small className="row-detail">
                            {s.replicas} replicas
                          </small>
                        )}
                      </td>
                      <td className="mono-cell">{s.image.split("@")[0]}</td>
                      <td>{ports(s.ports) || "—"}</td>
                      <td>
                        <Ago at={s.updatedAt} />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </>
  );
}

export function TaskTable({
  tasks,
  showService = false,
  title = "Tasks",
}: {
  tasks: SwarmTask[];
  showService?: boolean;
  title?: string;
}) {
  return (
    <Panel title={title} flush meta={`${tasks.length}`}>
      {tasks.length === 0 ? (
        <p className="panel-note">No tasks.</p>
      ) : (
        <div className="table-scroll" tabIndex={0} aria-label={title}>
          <table>
            <thead>
              <tr>
                <th scope="col">Task</th>
                <th scope="col">State</th>
                <th scope="col">Desired</th>
                <th scope="col">Node</th>
                <th scope="col">Since</th>
              </tr>
            </thead>
            <tbody>
              {tasks.map((t) => (
                <tr key={t.id}>
                  <th scope="row">
                    {showService ? t.service : "Task"}
                    {t.slot ? `.${t.slot}` : ""}
                    <small className="row-detail mono-cell">
                      {t.id.slice(0, 12)}
                      {t.containerId
                        ? ` · container ${t.containerId.slice(0, 12)}`
                        : ""}
                    </small>
                  </th>
                  <td>
                    <Status tone={taskTone(t)}>{t.state}</Status>
                    {(t.error || (t.message && t.state !== "running")) && (
                      <small className="row-detail">
                        {t.error || t.message}
                        {t.exitCode !== undefined && t.exitCode !== null
                          ? ` (exit ${t.exitCode})`
                          : ""}
                      </small>
                    )}
                  </td>
                  <td>{t.desiredState}</td>
                  <td>{t.node || "Unassigned"}</td>
                  <td>{t.timestamp ? <Ago at={t.timestamp} /> : "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  );
}

// TasksTab shows every task in the Swarm with counts by state.
export function TasksTab({ swarm }: { swarm: string }) {
  const [data, setData] = useState<{
      tasks: SwarmTask[];
      states: Record<string, number>;
      desired: Record<string, number>;
    } | null>(null),
    [error, setError] = useState(""),
    [state, setState] = useState("current");
  useEffect(() => {
    setData(null);
    api<{
      tasks: SwarmTask[];
      states: Record<string, number>;
      desired: Record<string, number>;
    }>(`/swarms/${swarm}/tasks?state=${state}`)
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [swarm, state]);
  const states = Object.entries(data?.states ?? {}).sort((a, b) => b[1] - a[1]);
  return (
    <>
      <ErrorBox error={error} />
      {data && (
        <MetricStrip
          label="Tasks by state"
          items={[
            {
              label: "Running",
              value: String(data.states.running ?? 0),
              detail: `of ${data.desired.running ?? 0} desired running`,
            },
            {
              label: "Failed or rejected",
              value: String(
                (data.states.failed ?? 0) + (data.states.rejected ?? 0),
              ),
            },
            {
              label: "Completed",
              value: String(data.states.complete ?? 0),
            },
            {
              label: "Shut down",
              value: String(data.states.shutdown ?? 0),
              detail: "Kept as history",
            },
          ]}
        />
      )}
      <div className="swarm-toolbar">
        <label className="inline-field">
          Show
          <select value={state} onChange={(e) => setState(e.target.value)}>
            <option value="current">Current tasks</option>
            <option value="">All tasks, with history</option>
            {states.map(([s, n]) => (
              <option key={s} value={s}>
                {s} ({n})
              </option>
            ))}
          </select>
        </label>
      </div>
      {!data && !error && <LoadingPlaceholder label="Reading tasks…" inset />}
      {data && <TaskTable tasks={data.tasks} showService title="Tasks" />}
    </>
  );
}

// ServicePage is one service: what it runs, where, and its tasks and logs.
export function ServicePage({
  swarm,
  name,
  crumbs,
  access,
  notice: initialNotice = "",
  onBack,
  onEdit,
}: {
  swarm: string;
  name: string;
  crumbs: Crumb[];
  access: Access;
  notice?: string;
  onBack: () => void;
  onEdit: (detail: ServiceDetail) => void;
}) {
  const [s, setS] = useState<ServiceDetail | null>(null),
    [error, setError] = useState(""),
    [tab, setTab] = useState("overview"),
    [notice, setNotice] = useState(initialNotice),
    [dialog, setDialog] = useState<
      "scale" | "restart" | "rollback" | "remove" | null
    >(null),
    [definition, setDefinition] = useState<string>("");
  const base = `/swarms/${swarm}/services/${encodeURIComponent(name)}`;
  async function load() {
    try {
      setS(await api<ServiceDetail>(base));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [base]);
  useEffect(() => {
    if (tab !== "definition" || definition) return;
    api<unknown>(base + "/inspect")
      .then((d) => setDefinition(JSON.stringify(d, null, 2)))
      .catch((e) => setDefinition("// " + message(e)));
  }, [tab]);
  const c = s ? convergence(s) : null;
  const input = s?.input;
  const current = s?.tasks.filter((t) => t.desiredState !== "shutdown") ?? [];
  const history = s?.tasks.filter((t) => t.desiredState === "shutdown") ?? [];
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[...crumbs, { label: name }]}
        title={name}
        kind="Swarm service"
        meta={
          s && c ? (
            <>
              <Status tone={c.tone}>{c.text}</Status> · {modeWord[s.mode]}
              {s.stack && <> · stack {s.stack}</>} ·{" "}
              <Ago at={s.updatedAt} prefix="updated " />
            </>
          ) : undefined
        }
        actions={
          s && (
            <>
              {access.operator && s.mode === "replicated" && (
                <button type="button" onClick={() => setDialog("scale")}>
                  <Scaling size={17} aria-hidden="true" />
                  Scale
                </button>
              )}
              {access.operator && (
                <button type="button" onClick={() => setDialog("restart")}>
                  <RotateCw size={17} aria-hidden="true" />
                  Restart
                </button>
              )}
              {access.operator && s.rollback && (
                <button type="button" onClick={() => setDialog("rollback")}>
                  <RotateCcw size={17} aria-hidden="true" />
                  Roll Back
                </button>
              )}
              {access.admin && (
                <>
                  <button type="button" onClick={() => onEdit(s)}>
                    <Pencil size={17} aria-hidden="true" />
                    Edit
                  </button>
                  <button type="button" onClick={() => setDialog("remove")}>
                    <Trash2 size={17} aria-hidden="true" />
                    Remove
                  </button>
                </>
              )}
            </>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {s && (
        <MetricStrip
          label="Service summary"
          items={[
            {
              label: "Tasks running",
              value: `${s.running} / ${s.desired}`,
              detail: s.completed ? `${s.completed} completed` : undefined,
            },
            {
              label: "Image",
              value: s.image.split("@")[0].split("/").pop() ?? s.image,
              detail: s.image.includes("@") ? "Pinned by digest" : undefined,
            },
            {
              label: "Placement",
              value: input?.placement.constraints.length
                ? `${input.placement.constraints.length} constraints`
                : "Any node",
              detail: input?.placement.maxReplicas
                ? `At most ${input.placement.maxReplicas} per node`
                : undefined,
            },
            {
              label: "Update",
              value: s.updateState
                ? s.updateState.replace(/_/g, " ")
                : "No update running",
              detail: s.updateDetail || undefined,
            },
          ]}
        />
      )}
      <Tabs
        label={`${name} sections`}
        tabs={[
          { id: "overview", label: "Overview" },
          { id: "tasks", label: "Tasks", badge: current.length },
          { id: "logs", label: "Logs" },
          { id: "definition", label: "Definition" },
        ]}
        active={tab}
        onChange={setTab}
      >
        {tab === "overview" && s && input && (
          <div className="workspace-columns">
            <div className="workspace-main">
              <Panel title="Runs">
                <Facts
                  items={[
                    ["Image", <code key="i">{s.image}</code>],
                    ["Command", [...input.command, ...input.args].join(" ")],
                    ["Working directory", input.workdir],
                    ["User", input.user],
                    [
                      "Environment",
                      input.env.length
                        ? input.env.map((e) => (
                            <code key={e} className="swarm-env">
                              {e}
                            </code>
                          ))
                        : "",
                    ],
                    ["Published ports", ports(s.ports)],
                    [
                      "Networks",
                      input.networks
                        .map(
                          (n) =>
                            n.target +
                            (n.aliases?.length
                              ? ` (${n.aliases.join(", ")})`
                              : ""),
                        )
                        .join(", "),
                    ],
                    [
                      "Mounts",
                      input.mounts
                        .map(
                          (m) =>
                            `${m.source ? m.source + " → " : ""}${m.target} (${m.type}${m.readOnly ? ", read-only" : ""})`,
                        )
                        .join("; "),
                    ],
                    [
                      "Configs",
                      input.configs
                        .map((r) => `${r.name} → ${r.target}`)
                        .join(", "),
                    ],
                    [
                      "Secrets",
                      input.secrets
                        .map((r) => `${r.name} → ${r.target}`)
                        .join(", "),
                    ],
                  ]}
                />
              </Panel>
              <Panel title="Placement and Resources">
                <Facts
                  items={[
                    [
                      "Constraints",
                      input.placement.constraints.join(", ") || "Any node",
                    ],
                    ["Spread over", input.placement.preferences.join(", ")],
                    [
                      "Per node",
                      input.placement.maxReplicas
                        ? `At most ${input.placement.maxReplicas}`
                        : "No limit",
                    ],
                    [
                      "CPU",
                      [
                        input.resources.cpuLimit &&
                          `limit ${input.resources.cpuLimit}`,
                        input.resources.cpuReservation &&
                          `reserved ${input.resources.cpuReservation}`,
                      ]
                        .filter(Boolean)
                        .join(" · ") || "Unlimited",
                    ],
                    [
                      "Memory",
                      [
                        input.resources.memoryLimit &&
                          `limit ${bytes(input.resources.memoryLimit)}`,
                        input.resources.memoryReservation &&
                          `reserved ${bytes(input.resources.memoryReservation)}`,
                      ]
                        .filter(Boolean)
                        .join(" · ") || "Unlimited",
                    ],
                    [
                      "Processes",
                      input.resources.pidsLimit
                        ? `At most ${input.resources.pidsLimit}`
                        : "",
                    ],
                  ]}
                />
              </Panel>
            </div>
            <Panel title="Policies">
              <Facts
                items={[
                  [
                    "Restart",
                    [
                      input.restart.condition || "any",
                      input.restart.delay && `after ${input.restart.delay}`,
                      input.restart.maxAttempts &&
                        `${input.restart.maxAttempts} attempts`,
                    ]
                      .filter(Boolean)
                      .join(", "),
                  ],
                  [
                    "Update",
                    [
                      `${input.update.parallelism || "all"} at a time`,
                      input.update.order,
                      input.update.delay && `${input.update.delay} apart`,
                      input.update.failureAction &&
                        `on failure ${input.update.failureAction}`,
                    ]
                      .filter(Boolean)
                      .join(", "),
                  ],
                  [
                    "Rollback",
                    [
                      `${input.rollback.parallelism || "all"} at a time`,
                      input.rollback.order,
                    ]
                      .filter(Boolean)
                      .join(", "),
                  ],
                  ["Created", new Date(s.createdAt).toLocaleString()],
                  ["Service ID", <code key="id">{s.id}</code>],
                ]}
              />
            </Panel>
          </div>
        )}
        {tab === "tasks" && s && (
          <>
            <TaskTable tasks={current} title="Current Tasks" />
            {history.length > 0 && (
              <TaskTable tasks={history} title="Task History" />
            )}
          </>
        )}
        {tab === "logs" && (
          <LogViewer title={`${name} Logs`} path={base + "/logs"} />
        )}
        {tab === "definition" && (
          <Panel title="Docker's Service Object" meta="Read-only">
            <pre className="swarm-logs">{definition || "Reading…"}</pre>
          </Panel>
        )}
      </Tabs>
      {s && dialog === "scale" && (
        <ScaleDialog
          base={base}
          current={s.replicas ?? 1}
          onClose={() => setDialog(null)}
          onDone={(n) => {
            setDialog(null);
            setNotice(
              `Scaling to ${n} replicas. Docker starts or stops tasks now.`,
            );
            void load();
          }}
        />
      )}
      {s && (dialog === "restart" || dialog === "rollback") && (
        <Confirm
          title={dialog === "restart" ? `Restart ${name}` : `Roll Back ${name}`}
          text={
            dialog === "restart"
              ? "Replaces every task with the same definition, a few at a time as the update policy says. Use it to pick up changed configs, secrets or a moved image tag."
              : "Returns to the definition before the last update, following the rollback policy. The current definition becomes the one you can roll back to."
          }
          action={dialog === "restart" ? "Restart tasks" : "Roll back"}
          run={() => api(`${base}/${dialog}`, "POST")}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null);
            setNotice(
              dialog === "restart"
                ? "Tasks are being replaced."
                : "Rolling back to the previous definition.",
            );
            void load();
          }}
        />
      )}
      {s && dialog === "remove" && (
        <Confirm
          title={`Remove ${name}`}
          text="Stops and removes every task of this service and the service itself. Volumes, configs, secrets and networks stay. This cannot be undone."
          action="Remove service"
          danger
          run={() => api(base, "DELETE")}
          onClose={() => setDialog(null)}
          onDone={onBack}
        />
      )}
    </div>
  );
}

function ScaleDialog({
  base,
  current,
  onClose,
  onDone,
}: {
  base: string;
  current: number;
  onClose: () => void;
  onDone: (n: number) => void;
}) {
  const [n, setN] = useState(current),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(base + "/scale", "POST", { replicas: n });
      onDone(n);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Scale Service" onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field
          label="Replicas"
          hint={`Now ${current}. 0 stops every task but keeps the service.`}
        >
          <input
            type="number"
            min={0}
            max={1000}
            required
            value={n}
            onChange={(e) => setN(Number(e.target.value))}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || n === current}>
            Scale to {n}
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function Confirm({
  title,
  text,
  action,
  danger = false,
  run,
  onClose,
  onDone,
}: {
  title: string;
  text: string;
  action: string;
  danger?: boolean;
  run: () => Promise<unknown>;
  onClose: () => void;
  onDone: () => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function go() {
    setBusy(true);
    try {
      await run();
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <ErrorBox error={error} />
      <p>{text}</p>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className={danger ? "danger" : "primary"}
          disabled={busy}
          onClick={() => void go()}
        >
          {action}
        </button>
      </div>
    </Modal>
  );
}
