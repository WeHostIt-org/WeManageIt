import { useState, type FormEvent } from "react";
import { CloudFields, OmniPanel, type CloudAuth } from "../kubernetes/Cloud";
import {
  Plus,
  Server,
  ArrowUpRight,
  Pencil,
  Trash2,
  ShieldCheck,
} from "lucide-react";
import { SecurityRestrictions, restrictionSummary } from "./Restrictions";
import AgentInstall from "../agents/AgentInstall";
import {
  api,
  message,
  type Environment,
  type Health,
  type Resource,
} from "../../lib/api";
import {
  Details,
  DetailsEditor,
  useResourceDetails,
} from "../resources/Resources";
import {
  Modal,
  Field,
  ErrorBox,
  Empty,
  Badge,
  SectionTitle,
} from "../../components/ui";
import { currentEdition, serves, useEdition } from "../../lib/edition";
import { useFormErrors } from "../../lib/formErrors";
import { formatTime } from "../../lib/datetime";
import type { EnvironmentHealth } from "../../lib/healthpoll";
import { Ago } from "../../components/workspace";
import { useKnownList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { HelpTip } from "../../components/HelpTip";
// every formats a check-in interval in seconds.
export const every = (s: number) =>
  s % 3600 === 0 ? `${s / 3600}h` : s % 60 === 0 ? `${s / 60}m` : `${s}s`;

type ContextInfo = {
  name: string;
  cluster: string;
  server: string;
  user: string;
  auth: string;
  current: boolean;
  problem?: string;
};

export function EnvironmentForm({
  existing,
  kind,
  onClose,
  onSaved,
}: {
  existing?: Environment;
  /** kind opens a new environment's form on the Kubernetes API choice, as
   * the Kubernetes page's Connect Cluster does. */
  kind?: "kubernetes";
  onClose: () => void;
  onSaved: () => void;
}) {
  const [type, setType] = useState<
      "agent" | "docker" | "kubernetes" | "kubeconfig" | "cloud" | "socket"
    >(
      existing?.kind === "kubernetes" || (!existing && kind === "kubernetes")
        ? "kubernetes"
        : existing
          ? "docker"
          : "agent",
    ),
    [endpoint, setEndpoint] = useState(
      existing?.endpoint || "unix:///var/run/docker.sock",
    ),
    [busy, setBusy] = useState(false),
    [replaceTLS, setReplaceTLS] = useState(false),
    [auth, setAuth] = useState<"token" | "certificate">("token"),
    [kubeconfig, setKubeconfig] = useState(""),
    [contexts, setContexts] = useState<ContextInfo[] | null>(null),
    [context, setContext] = useState(""),
    [cloud, setCloud] = useState<CloudAuth>({ provider: "eks" }),
    [generated, setGenerated] = useState(false);
  // Errors from Core show under the field they name.
  const errs = useFormErrors({
      name: ["name", "server name", "environment name"],
      endpoint: ["endpoint", "socket", "API server"],
      tags: ["tag", "tags"],
      kubeconfig: ["kubeconfig"],
      ca: ["CA", "CA certificate"],
      certificate: ["client certificate"],
      key: ["private key", "key"],
      token: ["bearer token", "token"],
    }),
    error = errs.error,
    setError = errs.setForm;
  const agent = endpoint.startsWith("agent://");
  // Kubernetes clusters need the kubernetes module, which a standalone app
  // (docs/EDITIONS.md) may leave out.
  const kubernetes = serves(useEdition(), "kubernetes");
  const remote = type === "docker" && endpoint.startsWith("https:");
  const credentials = !existing?.hasTLS || replaceTLS;
  async function readContexts() {
    setError("");
    try {
      const list = await api<ContextInfo[]>("/kubeconfig/contexts", "POST", {
        kubeconfig,
      });
      setContexts(list);
      const usable =
        list.find((c) => c.current && !c.problem) ??
        list.find((c) => !c.problem);
      setContext(usable?.name ?? "");
    } catch (e) {
      setError(message(e));
    }
  }
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    const tags = String(f.get("tags") ?? "")
      .split(",")
      .map((x) => x.trim())
      .filter(Boolean);
    setBusy(true);
    setError("");
    try {
      if (type === "cloud") {
        await api("/kubernetes/cloud", "POST", {
          name: f.get("name"),
          tags,
          auth: cloud,
        });
      } else if (type === "kubeconfig") {
        await api("/kubeconfig/import", "POST", {
          name: f.get("name"),
          kubeconfig,
          context,
          tags,
        });
      } else {
        let tls: Record<string, FormDataEntryValue | null> | undefined;
        if (remote && credentials)
          tls = {
            ca: f.get("ca"),
            certificate: f.get("certificate"),
            key: f.get("key"),
          };
        if (type === "kubernetes" && credentials)
          tls =
            auth === "token"
              ? { ca: f.get("ca"), token: f.get("token") }
              : {
                  ca: f.get("ca"),
                  certificate: f.get("certificate"),
                  key: f.get("key"),
                };
        await api(
          existing
            ? (agent ? "/agents/" : "/environments/") + existing.id
            : "/environments",
          existing ? "PUT" : "POST",
          {
            name: f.get("name"),
            ...(agent ? {} : { endpoint }),
            ...(existing ? {} : { kind: type }),
            tags,
            ...(tls ? { tls } : {}),
          },
        );
      }
      onSaved();
      onClose();
    } catch (e) {
      errs.fail(e);
    } finally {
      setBusy(false);
    }
  }
  const choice = !existing && (
    <fieldset className="terminal-choice">
      <legend>Connection</legend>
      <label>
        <input
          type="radio"
          checked={type === "agent"}
          onChange={() => setType("agent")}
        />
        Linux server (install script)
      </label>
      <label>
        <input
          type="radio"
          checked={type === "docker"}
          onChange={() => {
            setType("docker");
            setEndpoint("unix:///var/run/docker.sock");
          }}
        />
        Docker engine
      </label>
      {kubernetes && (
        <>
          <label>
            <input
              type="radio"
              checked={type === "kubernetes"}
              onChange={() => {
                setType("kubernetes");
                setEndpoint("");
              }}
            />
            Kubernetes API
          </label>
          <label>
            <input
              type="radio"
              checked={type === "kubeconfig"}
              onChange={() => setType("kubeconfig")}
            />
            Import kubeconfig
          </label>
          <label>
            <input
              type="radio"
              checked={type === "cloud"}
              onChange={() => setType("cloud")}
            />
            Managed cluster (EKS, AKS, GKE)
          </label>
        </>
      )}
      <label>
        <input
          type="radio"
          checked={type === "socket"}
          onChange={() => setType("socket")}
        />
        Docker host through a read-only socket proxy
      </label>
    </fieldset>
  );
  if (type === "socket")
    return (
      <Modal title="Connect an Environment" onClose={onClose}>
        {choice}
        <div>
          <HelpTip doc="environments">
            A host you cannot install an agent on, such as a NAS, can be watched
            through a read-only Docker socket proxy. It is not managed and does
            not appear in Infrastructure.
          </HelpTip>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              onClick={() => {
                onClose();
                location.hash = "#" + encodeURIComponent("Docker sockets");
              }}
            >
              Open Status → Docker Sockets
            </button>
          </div>
        </div>
      </Modal>
    );
  if (type === "agent")
    return (
      <Modal title="Connect an Environment" onClose={onClose}>
        {!generated && choice}
        <AgentInstall
          onClose={onClose}
          onSaved={onSaved}
          onGenerated={() => setGenerated(true)}
        />
      </Modal>
    );
  return (
    <Modal
      title={existing ? "Edit Environment" : "Connect an Environment"}
      onClose={onClose}
    >
      <form ref={errs.formRef} onSubmit={submit}>
        <ErrorBox error={error} stay />
        {choice}
        <Field
          helpDoc="environments"
          label="Environment name"
          {...errs.field("name")}
          hint={
            type === "kubeconfig"
              ? "Optional; defaults to the context name."
              : undefined
          }
        >
          <input
            name="name"
            placeholder="Production · Toronto"
            defaultValue={existing?.name}
            required={type !== "kubeconfig"}
            maxLength={80}
          />
        </Field>
        {type === "cloud" ? (
          <CloudFields auth={cloud} onChange={setCloud} />
        ) : type === "kubeconfig" ? (
          <>
            <Field
              label="Kubeconfig"
              keepHint
              {...errs.field("kubeconfig")}
              hint="Paste it or choose a file. It must embed certificates and tokens: kubectl config view --minify --flatten --raw."
            >
              <textarea
                rows={6}
                spellCheck={false}
                className="actions-arguments"
                value={kubeconfig}
                onChange={(e) => {
                  setKubeconfig(e.target.value);
                  setContexts(null);
                }}
              />
            </Field>
            <div className="form-actions">
              <input
                type="file"
                aria-label="Kubeconfig file"
                accept=".yaml,.yml,.conf,.config,text/*"
                onChange={async (e) => {
                  const file = e.target.files?.[0];
                  if (file) {
                    setKubeconfig(await file.text());
                    setContexts(null);
                  }
                }}
              />
              <button
                type="button"
                disabled={!kubeconfig}
                onClick={() => void readContexts()}
              >
                Read Contexts
              </button>
            </div>
            {contexts && (
              <fieldset className="registry-scope">
                <legend>Context</legend>
                {contexts.map((c) => (
                  <label key={c.name} className="check">
                    <input
                      type="radio"
                      name="context"
                      disabled={!!c.problem}
                      checked={context === c.name}
                      onChange={() => setContext(c.name)}
                    />
                    <span>
                      <strong>{c.name}</strong> · {c.server || c.cluster}
                      {c.auth && ` · ${c.auth}`}
                      {c.problem && (
                        <small className="context-problem">{c.problem}</small>
                      )}
                    </span>
                  </label>
                ))}
              </fieldset>
            )}
          </>
        ) : (
          <Field
            keepHint
            {...errs.field("endpoint")}
            label={
              type === "kubernetes"
                ? "Kubernetes API server"
                : "Docker endpoint"
            }
            hint={
              agent
                ? "Managed by an outbound agent. Connection identity cannot be changed."
                : type === "kubernetes"
                  ? "HTTPS address of the API server, such as https://k8s.example.com:6443."
                  : "A local socket (unix:///var/run/docker.sock, or unix:///run/podman/podman.sock for Podman) or an HTTPS Docker API with client certificates."
            }
          >
            <input
              disabled={agent}
              value={endpoint}
              placeholder={
                type === "kubernetes"
                  ? "https://k8s.example.com:6443"
                  : undefined
              }
              onChange={(e) => setEndpoint(e.target.value)}
              required
            />
          </Field>
        )}
        <Field
          label="Tags"
          hint="Separate tags with commas."
          {...errs.field("tags")}
        >
          <input
            name="tags"
            placeholder="production, toronto"
            defaultValue={existing?.tags.join(", ")}
          />
        </Field>
        {(remote || type === "kubernetes") && existing?.hasTLS && !agent && (
          <label className="check">
            <input
              type="checkbox"
              checked={replaceTLS}
              onChange={(e) => setReplaceTLS(e.target.checked)}
            />
            Replace saved credentials
          </label>
        )}
        {remote && credentials && (
          <>
            <Field label="CA certificate (PEM)" {...errs.field("ca")}>
              <textarea name="ca" rows={3} required spellCheck={false} />
            </Field>
            <Field
              label="Client certificate (PEM)"
              {...errs.field("certificate")}
            >
              <textarea
                name="certificate"
                rows={3}
                required
                spellCheck={false}
              />
            </Field>
            <Field
              helpDoc="environments"
              label="Client private key (PEM)"
              hint="Encrypted at rest and never returned through the API."
              {...errs.field("key")}
            >
              <textarea name="key" rows={3} required spellCheck={false} />
            </Field>
          </>
        )}
        {type === "kubernetes" && credentials && !agent && (
          <>
            <Field
              helpDoc="environments"
              label="Cluster CA certificate (PEM)"
              {...errs.field("ca")}
              hint="Optional when the API server uses a publicly trusted certificate."
            >
              <textarea name="ca" rows={3} spellCheck={false} />
            </Field>
            <fieldset className="terminal-choice">
              <legend>Authenticate with</legend>
              <label>
                <input
                  type="radio"
                  checked={auth === "token"}
                  onChange={() => setAuth("token")}
                />
                Bearer token
              </label>
              <label>
                <input
                  type="radio"
                  checked={auth === "certificate"}
                  onChange={() => setAuth("certificate")}
                />
                Client certificate
              </label>
            </fieldset>
            {auth === "token" ? (
              <Field
                helpDoc="environments"
                label="Bearer token"
                {...errs.field("token")}
                hint="A service account token with read access. Encrypted at rest and never returned."
              >
                <textarea name="token" rows={3} required spellCheck={false} />
              </Field>
            ) : (
              <>
                <Field
                  label="Client certificate (PEM)"
                  {...errs.field("certificate")}
                >
                  <textarea
                    name="certificate"
                    rows={3}
                    required
                    spellCheck={false}
                  />
                </Field>
                <Field label="Client private key (PEM)" {...errs.field("key")}>
                  <textarea name="key" rows={3} required spellCheck={false} />
                </Field>
              </>
            )}
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || (type === "kubeconfig" && !context)}
          >
            {busy
              ? "Saving…"
              : type === "kubeconfig"
                ? "Import Cluster"
                : "Save Environment"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
export default function Environments({
  environments,
  health,
  failures,
  checks,
  admin,
  onRefresh,
  onSelect,
  onCluster,
}: {
  environments: Environment[];
  health: Record<string, Health>;
  failures: Record<string, string>;
  checks: Record<string, EnvironmentHealth>;
  admin: boolean;
  onRefresh: () => void;
  onSelect: (id: string) => void;
  onCluster: (id: string) => void;
}) {
  const [edit, setEdit] = useState<Environment | true | null>(null),
    [remove, setRemove] = useState<Environment | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [describing, setDescribing] = useState<Resource | null>(null),
    [securing, setSecuring] = useState<Environment | null>(null);
  const edition = useEdition();
  // None here may only mean the app has not read them yet.
  const known = useKnownList(environments, "/environments");
  const { details, reload } = useResourceDetails(
    "environment",
    environments.map((e) => e.id).join(),
  );
  async function forget() {
    if (!remove) return;
    setBusy(true);
    try {
      await api("/environments/" + remove.id, "DELETE");
      setRemove(null);
      onRefresh();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SectionTitle
        helpDoc="environments"
        eyebrow="YOUR FLEET"
        title="Environments"
        description="A clear view of every engine you manage."
        action={
          admin && (
            <button className="primary" onClick={() => setEdit(true)}>
              <Plus size={18} />
              Connect Environment
            </button>
          )
        }
      />
      {environments.length > 0 && (
        <div className="card-grid">
          {environments.map((e) => (
            <article className="environment-card" key={e.id}>
              <div className="card-body">
                <div className="card-top">
                  <span className="tile-icon">
                    <Server size={21} />
                  </span>
                  <Badge
                    tone={
                      failures[e.id] ? "bad" : health[e.id] ? "good" : "neutral"
                    }
                  >
                    {failures[e.id]
                      ? "Unreachable"
                      : health[e.id]
                        ? "Connected"
                        : "Checking"}
                  </Badge>
                </div>
                <h3>{e.name}</h3>
                <p className="mono endpoint">{e.endpoint}</p>
                <p className="environment-kind">
                  {e.kind === "kubernetes"
                    ? "Kubernetes cluster"
                    : health[e.id]?.engine === "Podman"
                      ? `Podman ${health[e.id].version} (Docker API ${health[e.id].apiVersion})`
                      : "Docker engine"}
                  {e.connection &&
                    (e.connection.mode === "async"
                      ? ` · Async agent, checks in every ${every(e.connection.checkinSeconds)}`
                      : " · Standard agent")}
                </p>
                {e.connection?.mode === "async" && e.connection.asleep && (
                  <p className="muted small">
                    Asleep. Showing the snapshot from{" "}
                    {e.connection.snapshotAt
                      ? formatTime(e.connection.snapshotAt)
                      : "its next check-in"}
                    .
                  </p>
                )}
                {restrictionSummary(e.security) && (
                  <p className="restriction-summary">
                    <ShieldCheck size={16} aria-hidden="true" />
                    <span>
                      Refuses {restrictionSummary(e.security).toLowerCase()}
                    </span>
                  </p>
                )}
                <div className="tags">
                  {e.tags.map((t) => (
                    <span key={t}>{t}</span>
                  ))}
                </div>
                <Details
                  resource={details[e.id]}
                  hide={["tags"]}
                  onEdit={
                    admin && details[e.id]
                      ? () => setDescribing(details[e.id])
                      : undefined
                  }
                />
                {!serves(
                  edition,
                  e.kind === "kubernetes" ? "kubernetes" : "containers",
                ) || !health[e.id] ? null : (
                  <div className="env-facts">
                    <span>
                      <b>{health[e.id].running}</b>{" "}
                      {e.kind === "kubernetes" ? "pods running" : "running"}
                    </span>
                    <span>
                      <b>{health[e.id].cpus}</b> CPUs
                    </span>
                    <span>
                      <b>{Math.round(health[e.id].memory / 1073741824)}</b> GB
                      RAM
                    </span>
                  </div>
                )}
                {serves(
                  edition,
                  e.kind === "kubernetes" ? "kubernetes" : "containers",
                ) &&
                  (failures[e.id] || !health[e.id]) && (
                    <p className="connection-error">
                      {failures[e.id] ||
                        (e.kind === "kubernetes"
                          ? "Contacting cluster…"
                          : "Contacting Docker engine…")}
                      {health[e.id] && checks[e.id]?.healthAt && (
                        <>
                          {" · "}
                          <Ago
                            at={checks[e.id].healthAt!}
                            prefix="figures as of "
                          />
                        </>
                      )}
                    </p>
                  )}
              </div>
              <div className="card-bottom">
                <button
                  onClick={() =>
                    e.kind === "kubernetes" ? onCluster(e.id) : onSelect(e.id)
                  }
                >
                  {e.kind === "kubernetes" ? "View Cluster" : "View Containers"}
                  <ArrowUpRight size={16} />
                </button>
                {admin && (
                  <div className="button-row">
                    {e.kind === "docker" && (
                      <button
                        className="icon-button"
                        title="Security restrictions"
                        aria-label={"Security restrictions for " + e.name}
                        onClick={() => setSecuring(e)}
                      >
                        <ShieldCheck size={16} />
                      </button>
                    )}
                    <button
                      className="icon-button"
                      title="Edit environment"
                      aria-label={"Edit " + e.name}
                      onClick={() => setEdit(e)}
                    >
                      <Pencil size={16} />
                    </button>
                    <button
                      className="icon-button"
                      title="Forget environment"
                      aria-label={"Forget " + e.name}
                      onClick={() => {
                        setError("");
                        setRemove(e);
                      }}
                    >
                      <Trash2 size={16} />
                    </button>
                  </div>
                )}
              </div>
            </article>
          ))}
        </div>
      )}
      {known.phase !== "loaded" && (
        <ListState
          read={known}
          loading={
            <LoadingPlaceholder label="Loading environments…" kind="cards" />
          }
          empty={
            <Empty
              title="Your First Connection Starts Here"
              action={
                admin && (
                  <button className="primary" onClick={() => setEdit(true)}>
                    <Plus size={17} />
                    Connect Environment
                  </button>
                )
              }
            >
              Connect a Docker engine to see its containers, health, and
              configuration.
            </Empty>
          }
        />
      )}
      {admin && serves(edition, "kubernetes") && (
        <OmniPanel onChanged={onRefresh} />
      )}
      {edit && (
        <EnvironmentForm
          existing={edit === true ? undefined : edit}
          onClose={() => setEdit(null)}
          onSaved={onRefresh}
        />
      )}
      {securing && (
        <SecurityRestrictions
          environment={securing}
          onClose={() => setSecuring(null)}
          onSaved={onRefresh}
        />
      )}
      {describing && (
        <DetailsEditor
          resource={describing}
          onClose={() => setDescribing(null)}
          onSaved={() => {
            void reload();
            onRefresh();
          }}
        />
      )}
      {remove && (
        <Modal title="Forget This Environment?" onClose={() => setRemove(null)}>
          <p>
            This removes <strong>{remove.name}</strong> from{" "}
            {currentEdition().product}. Its containers remain on the engine.
            Saved Stacks must be removed first. Accepted executions keep their
            connection snapshot; cancel them in Executions first if you do not
            want them to run.
          </p>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button onClick={() => setRemove(null)}>Cancel</button>
            <button className="danger" disabled={busy} onClick={forget}>
              Forget Environment
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
