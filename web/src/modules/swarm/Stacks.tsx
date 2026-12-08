import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { History, Pencil, Plus, RefreshCw, Rocket, Trash2 } from "lucide-react";
import { api, message, type Container, type Environment } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  type Crumb,
} from "../../components/workspace";
import { useLive } from "../../lib/live";
import { JobDialog } from "../jobs/Executions";
import { Confirm, ServicesTab, TaskTable, type Access } from "./Services";
import { lines, pairs } from "./types";
import type { SwarmTask } from "./serviceTypes";
import { HelpTip } from "../../components/HelpTip";

export type SwarmStack = {
  name: string;
  services: number;
  running: number;
  desired: number;
  networks: number;
  configs: number;
  secrets: number;
  saved: boolean;
  updatedBy?: string;
  updatedAt?: string;
  lastJob?: string;
};

type StackObject = { id: string; name: string; detail?: string };

type StackDetail = SwarmStack & {
  serviceList: unknown[];
  tasks: SwarmTask[];
  networkList: StackObject[];
  configList: StackObject[];
  secretList: StackObject[];
  definition?: {
    compose: string;
    variables: Record<string, string>;
    prune: boolean;
    resolveImage: string;
  };
};

export type StackDraft = {
  name: string;
  compose: string;
  variables: Record<string, string>;
  prune: boolean;
  resolveImage: string;
  existing: boolean;
};

const stackTone = (s: SwarmStack) =>
  s.services === 0
    ? ("neutral" as const)
    : s.running >= s.desired
      ? ("good" as const)
      : s.running === 0
        ? ("bad" as const)
        : ("warn" as const);

export function StacksTab({
  swarm,
  access,
  onOpen,
  onDeploy,
}: {
  swarm: string;
  access: Access;
  onOpen: (name: string) => void;
  onDeploy: () => void;
}) {
  const [stacks, setStacks] = useState<SwarmStack[] | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setStacks(await api<SwarmStack[]>(`/swarms/${swarm}/stacks`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [swarm]);
  return (
    <>
      <div className="swarm-toolbar">
        <span className="spacer" />
        <button type="button" onClick={() => void load()}>
          <RefreshCw size={17} aria-hidden="true" />
          Refresh
        </button>
        {access.admin && (
          <button type="button" className="primary" onClick={onDeploy}>
            <Plus size={17} aria-hidden="true" />
            Deploy a Stack
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      <Panel
        title="Stacks"
        flush
        meta={stacks ? `${stacks.length} in this Swarm` : undefined}
      >
        {!stacks && !error && (
          <LoadingPlaceholder label="Reading stacks…" inset />
        )}
        {stacks?.length === 0 && <p className="panel-note">No stacks.</p>}
        {stacks && stacks.length > 0 && (
          <div className="table-scroll" tabIndex={0} aria-label="Stacks">
            <table>
              <thead>
                <tr>
                  <th scope="col">Stack</th>
                  <th scope="col">Tasks</th>
                  <th scope="col">Services</th>
                  <th scope="col">Networks, configs, secrets</th>
                  <th scope="col">Deployed</th>
                </tr>
              </thead>
              <tbody>
                {stacks.map((s) => (
                  <tr key={s.name}>
                    <th scope="row">
                      <button
                        type="button"
                        className="row-link"
                        onClick={() => onOpen(s.name)}
                      >
                        {s.name}
                      </button>
                      <small className="row-detail">
                        {s.saved
                          ? "Definition kept in WeManageIt"
                          : "Deployed outside WeManageIt"}
                      </small>
                    </th>
                    <td>
                      <Status tone={stackTone(s)}>
                        {s.services === 0
                          ? "No services"
                          : `${s.running}/${s.desired} running`}
                      </Status>
                    </td>
                    <td>{s.services}</td>
                    <td>
                      {s.networks} · {s.configs} · {s.secrets}
                    </td>
                    <td>
                      {s.updatedAt ? (
                        <>
                          <Ago at={s.updatedAt} />
                          <small className="row-detail">by {s.updatedBy}</small>
                        </>
                      ) : (
                        "—"
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </>
  );
}

export function StackPage({
  swarm,
  name,
  crumbs,
  access,
  job: initialJob = "",
  onBack,
  onEdit,
  onOpenService,
}: {
  swarm: string;
  name: string;
  crumbs: Crumb[];
  access: Access;
  job?: string;
  onBack: () => void;
  onEdit: (draft: StackDraft) => void;
  onOpenService: (name: string) => void;
}) {
  const [d, setD] = useState<StackDetail | null>(null),
    [error, setError] = useState(""),
    [tab, setTab] = useState("services"),
    [job, setJob] = useState(initialJob),
    [removing, setRemoving] = useState(false),
    [removed, setRemoved] = useState<{
      removed: string[];
      failed: string[];
    } | null>(null);
  const base = `/swarms/${swarm}/stacks/${encodeURIComponent(name)}`;
  async function load() {
    try {
      setD(await api<StackDetail>(base));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [base]);
  useLive(
    [`api:/swarms/${swarm}/stacks`, ...(job ? [`job:${job}`] : [])],
    load,
  );
  const current = d?.tasks.filter((t) => t.desiredState !== "shutdown") ?? [];
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[...crumbs, { label: name }]}
        title={name}
        kind="Swarm stack"
        meta={
          d && (
            <>
              <Status tone={stackTone(d)}>
                {d.services === 0
                  ? "No services"
                  : `${d.running}/${d.desired} running`}
              </Status>
              {d.updatedAt && (
                <>
                  {" · "}
                  <Ago at={d.updatedAt} prefix="deployed " /> by {d.updatedBy}
                </>
              )}
            </>
          )
        }
        actions={
          d && (
            <>
              {d.lastJob && (
                <button type="button" onClick={() => setJob(d.lastJob!)}>
                  <History size={17} aria-hidden="true" />
                  Last Deployment
                </button>
              )}
              {access.admin && d.definition && (
                <button
                  type="button"
                  onClick={() =>
                    onEdit({
                      name,
                      compose: d.definition!.compose,
                      variables: d.definition!.variables,
                      prune: d.definition!.prune,
                      resolveImage: d.definition!.resolveImage,
                      existing: true,
                    })
                  }
                >
                  <Pencil size={17} aria-hidden="true" />
                  Edit and Redeploy
                </button>
              )}
              {access.admin && (
                <button type="button" onClick={() => setRemoving(true)}>
                  <Trash2 size={17} aria-hidden="true" />
                  Remove
                </button>
              )}
            </>
          )
        }
      />
      <ErrorBox error={error} />
      {removed && (
        <div className="notice" role="status">
          Removed {removed.removed.length} objects.
          {removed.failed.length > 0 &&
            ` Docker refused ${removed.failed.length}: ${removed.failed.join("; ")}. Remove the stack again once its tasks have stopped.`}
        </div>
      )}
      {d && (
        <MetricStrip
          label="Stack summary"
          items={[
            { label: "Services", value: String(d.services) },
            {
              label: "Tasks running",
              value: `${d.running} / ${d.desired}`,
            },
            { label: "Networks", value: String(d.networks) },
            {
              label: "Configs and secrets",
              value: `${d.configs} · ${d.secrets}`,
            },
          ]}
        />
      )}
      <Tabs
        label={`${name} sections`}
        tabs={[
          { id: "services", label: "Services", badge: d?.services },
          { id: "tasks", label: "Tasks", badge: current.length },
          { id: "objects", label: "Networks, Configs and Secrets" },
          ...(d?.definition ? [{ id: "definition", label: "Definition" }] : []),
        ]}
        active={tab}
        onChange={setTab}
      >
        {tab === "services" && (
          <ServicesTab
            swarm={swarm}
            access={access}
            stack={name}
            onOpen={onOpenService}
          />
        )}
        {tab === "tasks" && d && (
          <TaskTable tasks={current} showService title="Current Tasks" />
        )}
        {tab === "objects" && d && (
          <div className="swarm-split">
            {(
              [
                ["Networks", d.networkList],
                ["Configs", d.configList],
                ["Secrets", d.secretList],
              ] as const
            ).map(([title, list]) => (
              <Panel key={title} title={title} meta={String(list.length)}>
                {list.length === 0 ? (
                  <p className="panel-text">None.</p>
                ) : (
                  <Facts
                    items={list.map(
                      (o) =>
                        [o.name, o.detail || o.id.slice(0, 12)] as [
                          string,
                          string,
                        ],
                    )}
                  />
                )}
              </Panel>
            ))}
          </div>
        )}
        {tab === "definition" && d?.definition && (
          <div className="workspace-columns">
            <Panel title="Compose File" meta="As last deployed from here">
              <pre className="swarm-logs">{d.definition.compose}</pre>
            </Panel>
            <Panel title="Deployment">
              <Facts
                items={[
                  [
                    "Variables",
                    Object.keys(d.definition.variables).join(", ") || "None",
                  ],
                  [
                    "Removes services left out",
                    d.definition.prune ? "Yes (--prune)" : "No",
                  ],
                  ["Resolves images", d.definition.resolveImage],
                ]}
              />
            </Panel>
          </div>
        )}
      </Tabs>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      {removing && (
        <Confirm
          title={`Remove ${name}`}
          text="Removes the stack's services, then its networks, configs and secrets, as docker stack rm does, and forgets its definition here. Volumes stay. This cannot be undone."
          action="Remove stack"
          danger
          run={async () => {
            setRemoved(
              await api<{ removed: string[]; failed: string[] }>(
                base,
                "DELETE",
              ),
            );
          }}
          onClose={() => setRemoving(false)}
          onDone={() => {
            setRemoving(false);
            void load().catch(() => onBack());
          }}
        />
      )}
    </div>
  );
}

const example = `services:
  web:
    image: nginx:\${TAG:-1.27}
    ports:
      - "8080:80"
    deploy:
      replicas: 2
      placement:
        constraints: [node.role == worker]
`;

// StackEditor deploys a Compose file with docker stack deploy.
export function StackEditor({
  swarm,
  crumbs,
  draft,
  onClose,
  onDeployed,
}: {
  swarm: string;
  crumbs: Crumb[];
  draft?: StackDraft;
  onClose: () => void;
  onDeployed: (name: string, job: string) => void;
}) {
  const [name, setName] = useState(draft?.name ?? ""),
    [compose, setCompose] = useState(draft?.compose ?? example),
    [variables, setVariables] = useState(lines(draft?.variables)),
    [prune, setPrune] = useState(draft?.prune ?? false),
    [resolve, setResolve] = useState(draft?.resolveImage ?? "always"),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function deploy(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const job = await api<{ id: string }>(`/swarms/${swarm}/stacks`, "POST", {
        name,
        compose,
        variables: pairs("variables", variables),
        prune,
        resolveImage: resolve,
      });
      onDeployed(name, job.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[...crumbs, { label: draft ? draft.name : "Deploy a Stack" }]}
        title={draft ? `Redeploy ${draft.name}` : "Deploy a Stack"}
        kind="Swarm stack"
        meta={
          <HelpTip as="span" doc="swarm">
            Runs docker stack deploy through the Swarm's manager
          </HelpTip>
        }
      />
      <form onSubmit={deploy} className="sectioned-form swarm-form">
        <ErrorBox error={error} />
        <Panel title="Compose File">
          <div className="form-grid">
            <Field
              helpDoc="swarm"
              label="Stack name"
              hint="Prefixes the names of its services, networks, configs and secrets."
            >
              <input
                required
                maxLength={63}
                value={name}
                disabled={!!draft}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field
              helpDoc="swarm"
              label="Resolve images"
              hint="Pin each image to its registry digest so every node runs the same one."
            >
              <select
                value={resolve}
                onChange={(e) => setResolve(e.target.value)}
              >
                <option value="always">Always</option>
                <option value="changed">Only when the tag changed</option>
                <option value="never">Never</option>
              </select>
            </Field>
          </div>
          <Field
            helpDoc="swarm"
            label="Compose file"
            hint="Compose file format 3 with deploy keys. build is ignored by Swarm; use built images."
          >
            <textarea
              className="mono"
              rows={18}
              spellCheck={false}
              required
              value={compose}
              onChange={(e) => setCompose(e.target.value)}
            />
          </Field>
          <Field
            label="Variables"
            keepHint
            hint={
              draft
                ? "NAME=value, one per line, interpolated as ${NAME}. Masked values (••••••) keep the saved ones. Stored encrypted."
                : "NAME=value, one per line, interpolated as ${NAME}. Stored encrypted."
            }
          >
            <textarea
              className="mono"
              rows={4}
              value={variables}
              onChange={(e) => setVariables(e.target.value)}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={prune}
              onChange={(e) => setPrune(e.target.checked)}
            />
            Remove services that are no longer in the file (--prune)
          </label>
        </Panel>
        <div className="form-actions sticky-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            <Rocket size={17} aria-hidden="true" />
            {busy ? "Queueing…" : "Deploy"}
          </button>
        </div>
      </form>
    </div>
  );
}

// FromContainer deploys a container on a server as a Swarm service, after
// showing what carries over.
export function FromContainer({
  swarm,
  servers,
  onClose,
  onCreated,
}: {
  swarm: string;
  servers: Environment[];
  onClose: () => void;
  onCreated: (name: string) => void;
}) {
  const [server, setServer] = useState(servers[0]?.id ?? ""),
    [containers, setContainers] = useState<{ name: string }[]>([]),
    [container, setContainer] = useState(""),
    [name, setName] = useState(""),
    [replicas, setReplicas] = useState(1),
    [networks, setNetworks] = useState(""),
    [preview, setPreview] = useState<{
      input: { name: string; image: string };
      skipped: string[];
    } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!server) return;
    setContainers([]);
    api<Container[]>(`/environments/${server}/containers`)
      .then((rows) =>
        setContainers(
          rows
            // Swarm tasks and Compose services are deployed some other way.
            .filter(
              (r) =>
                !r.Labels?.["com.docker.swarm.service.id"] &&
                !r.Labels?.["com.docker.compose.project"],
            )
            .map((r) => ({ name: (r.Names?.[0] ?? "").replace(/^\//, "") }))
            .filter((r) => r.name),
        ),
      )
      .catch((e) => setError(message(e)));
  }, [server]);
  const body = (previewOnly: boolean) => ({
    environmentId: server,
    container,
    name: name || undefined,
    replicas,
    networks: networks
      .split(",")
      .map((n) => n.trim())
      .filter(Boolean)
      .map((target) => ({ target })),
    preview: previewOnly,
  });
  async function check() {
    setBusy(true);
    try {
      setPreview(
        await api(
          `/swarms/${swarm}/services/from-container`,
          "POST",
          body(true),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function create(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const out = await api<{ input: { name: string } }>(
        `/swarms/${swarm}/services/from-container`,
        "POST",
        body(false),
      );
      onCreated(out.input.name);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Deploy a Container as a Service" onClose={onClose} wide>
      <form onSubmit={create}>
        <ErrorBox error={error} />
        <HelpTip doc="swarm">
          Copies a container's image, command, environment, ports, mounts,
          restart policy and limits into a new Swarm service. The container
          itself is left as it is.
        </HelpTip>
        <div className="form-grid">
          <Field label="Server">
            <select
              value={server}
              onChange={(e) => {
                setServer(e.target.value);
                setPreview(null);
              }}
            >
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Container">
            <select
              required
              value={container}
              onChange={(e) => {
                setContainer(e.target.value);
                setPreview(null);
              }}
            >
              <option value="">Choose a container</option>
              {containers.map((c) => (
                <option key={c.name}>{c.name}</option>
              ))}
            </select>
          </Field>
          <Field label="Service name" hint="Defaults to the container's name.">
            <input
              value={name}
              maxLength={63}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Replicas">
            <input
              type="number"
              min={0}
              max={1000}
              value={replicas}
              onChange={(e) => setReplicas(Number(e.target.value))}
            />
          </Field>
        </div>
        <Field
          helpDoc="swarm"
          label="Overlay networks"
          hint="Comma-separated. A container's local bridge network cannot be joined by a service."
        >
          <input
            value={networks}
            onChange={(e) => setNetworks(e.target.value)}
          />
        </Field>
        {preview && (
          <div className="swarm-preview" role="status">
            <strong>
              {preview.input.name} runs {preview.input.image}
            </strong>
            {preview.skipped.length === 0 ? (
              <p className="panel-text">Everything carries over.</p>
            ) : (
              <ul className="attention-list">
                {preview.skipped.map((s) => (
                  <li key={s}>
                    <Status tone="warn">Not carried over</Status>
                    <div>{s}</div>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            busyLabel="Checking…"
            type="button"
            disabled={busy || !container}
            onClick={() => check()}
          >
            Check What Carries Over
          </Button>
          <button className="primary" disabled={busy || !container}>
            Create Service
          </button>
        </div>
      </form>
    </Modal>
  );
}
