import { ItemStar } from "../../components/QuickAccessStar";
import { serverItem } from "../../lib/quickaccess";
import { useCallback, useState, type FormEvent } from "react";
import { CloudFields, OmniPanel, type CloudAuth } from "../kubernetes/Cloud";
import {
  Plus,
  Server,
  ArrowUpRight,
  Pencil,
  Trash2,
  ShieldCheck,
  ListChecks,
  LayoutGrid,
  Rows3,
} from "lucide-react";
import { useViewChoice } from "../../lib/viewChoices";
import EnvironmentTable from "./EnvironmentTable";
import { environmentRow, withoutDocker } from "./rows";
import { deviceHash } from "../devices/model";
import { SecurityRestrictions, restrictionSummary } from "./Restrictions";
import { viewEnvironment } from "./open";
import EnvironmentSetup from "./EnvironmentSetup";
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
import {
  ReviewStep,
  StepHeading,
  StepList,
  useReview,
} from "../../components/ReviewStep";
import type { Review } from "../../lib/review";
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

type ConnectType =
  | "agent"
  | "windows"
  | "docker"
  | "kubernetes"
  | "kubeconfig"
  | "cloud"
  | "socket";

// connections are what can be connected, and how each communicates.
const connections: { type: ConnectType; name: string; about: string }[] = [
  {
    type: "agent",
    name: "Linux Server (Install Script)",
    about: "An agent on the Server connects out over HTTPS. Suggested.",
  },
  {
    type: "windows",
    name: "Windows Server or PC",
    about:
      "Windows 10, 11, or Server 2019 and newer. An agent on it connects out over HTTPS.",
  },
  {
    type: "docker",
    name: "Docker Engine",
    about:
      "Core connects to a local socket, or to an HTTPS address with client certificates.",
  },
  {
    type: "kubernetes",
    name: "Kubernetes API",
    about: "Core connects to the API server with a token or certificate.",
  },
  {
    type: "kubeconfig",
    name: "Import Kubeconfig",
    about: "Core connects with one of the file's contexts.",
  },
  {
    type: "cloud",
    name: "Managed Cluster (EKS, AKS, GKE)",
    about: "Core signs in to the provider and connects to the cluster.",
  },
  {
    type: "socket",
    name: "Read-Only Docker Socket Proxy",
    about: "Watched in Status only; nothing on the host can be changed.",
  },
];
const clusterTypes: ConnectType[] = ["kubernetes", "kubeconfig", "cloud"];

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
  const [type, setType] = useState<ConnectType>(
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
    [generated, setGenerated] = useState(false),
    // Connecting is a wizard: 0 what to connect, then the connection, an
    // agent's capabilities, and the review. Editing is one form.
    [step, setStep] = useState(existing || kind ? 1 : 0);
  const review = useReview<{
    path: string;
    method: string;
    body: Record<string, unknown>;
  }>();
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
      let path: string,
        body: Record<string, unknown>,
        ask = "";
      if (type === "cloud") {
        path = "/kubernetes/cloud";
        body = { name: f.get("name"), tags, auth: cloud };
      } else if (type === "kubeconfig") {
        path = "/kubeconfig/import";
        ask = "/kubeconfig/review";
        body = { name: f.get("name"), kubeconfig, context, tags };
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
        path = existing
          ? (agent ? "/agents/" : "/environments/") + existing.id
          : "/environments";
        body = {
          name: f.get("name"),
          ...(agent ? {} : { endpoint }),
          ...(existing ? {} : { kind: type }),
          tags,
          ...(tls ? { tls } : {}),
        };
      }
      if (existing) {
        await api(path, "PUT", body);
        onSaved();
        onClose();
        return;
      }
      await review.open({ path, method: "POST", body }, () =>
        api<Review>(ask || path + "/review", "POST", body),
      );
      setStep(2);
    } catch (e) {
      errs.fail(e);
    } finally {
      setBusy(false);
    }
  }
  async function connect() {
    if (!review.step) return;
    const { path, method, body } = review.step.body;
    setBusy(true);
    setError("");
    try {
      await api(path, method, body);
      onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  function choose(next: ConnectType) {
    if (next === type) return;
    setType(next);
    errs.clear();
    if (next === "docker") setEndpoint("unix:///var/run/docker.sock");
    if (next === "kubernetes") setEndpoint("");
  }
  const byAgent = type === "agent" || type === "windows";
  const steps = byAgent
    ? ["What to Connect", "Connection", "Capabilities", "Review"]
    : type === "socket"
      ? ["What to Connect"]
      : ["What to Connect", "Connection", "Review"];
  const choice = step === 0 && (
    <>
      <StepHeading>What to Connect</StepHeading>
      <fieldset className="choice-list">
        <legend className="sr-only">What to connect</legend>
        {connections
          .filter((c) => kubernetes || !clusterTypes.includes(c.type))
          .map((c) => (
            <label key={c.type}>
              <input
                type="radio"
                name="connect"
                checked={type === c.type}
                onChange={() => choose(c.type)}
              />
              <span>
                <strong>{c.name}</strong>
                <small>{c.about}</small>
              </span>
            </label>
          ))}
      </fieldset>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        {type === "socket" ? (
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
        ) : (
          <button type="button" className="primary" onClick={() => setStep(1)}>
            Next
          </button>
        )}
      </div>
    </>
  );
  const title = existing ? "Edit Environment" : "Connect an Environment";
  if (byAgent)
    return (
      <Modal closeOnBackdrop={false} title={title} onClose={onClose} medium>
        {!generated && <StepList steps={steps} current={step} />}
        <div className="modal-scroll">
          {choice}
          <AgentInstall
            key={type}
            windows={type === "windows"}
            step={step}
            onStep={setStep}
            onClose={onClose}
            onSaved={onSaved}
            onGenerated={() => setGenerated(true)}
          />
        </div>
      </Modal>
    );
  return (
    <Modal title={title} onClose={onClose} medium>
      {!existing && <StepList steps={steps} current={step} />}
      <div className="modal-scroll">
        {choice}
        {step === 2 && review.step && (
          <ReviewStep
            review={review.step.review}
            confirmLabel={
              type === "kubeconfig" ? "Import Cluster" : "Connect Environment"
            }
            busyLabel="Connecting…"
            busy={busy}
            error={error}
            onBack={() => {
              setError("");
              review.close();
              setStep(1);
            }}
            onConfirm={() => void connect()}
          />
        )}
        <form ref={errs.formRef} onSubmit={submit} hidden={step !== 1}>
          <ErrorBox error={step === 2 ? "" : error} stay />
          {step === 1 && !existing && <StepHeading>Connection</StepHeading>}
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
                  <Field
                    label="Client private key (PEM)"
                    {...errs.field("key")}
                  >
                    <textarea name="key" rows={3} required spellCheck={false} />
                  </Field>
                </>
              )}
              <Field
                helpDoc="environments"
                label="Cluster CA certificate (PEM)"
                {...errs.field("ca")}
                hint="Optional when the API server uses a publicly trusted certificate."
              >
                <textarea name="ca" rows={3} spellCheck={false} />
              </Field>
            </>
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
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            {!existing && (
              <button type="button" onClick={() => setStep(0)}>
                Back
              </button>
            )}
            <button
              className="primary"
              disabled={busy || (type === "kubeconfig" && !context)}
            >
              {existing
                ? busy
                  ? "Saving…"
                  : "Save Environment"
                : busy
                  ? "Checking…"
                  : "Review Connection"}
            </button>
          </div>
        </form>
      </div>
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
  onSelect: (id: string, tab?: string) => void;
  onCluster: (id: string) => void;
}) {
  const [edit, setEdit] = useState<Environment | true | null>(null),
    [remove, setRemove] = useState<Environment | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [describing, setDescribing] = useState<Resource | null>(null),
    [securing, setSecuring] = useState<Environment | null>(null),
    [setup, setSetup] = useState<Environment | null>(null);
  const [view, setView] = useViewChoice("environments");
  const asTable = view === "table";
  const closeSetup = useCallback(() => setSetup(null), []);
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
  // An environment's buttons, the same on its card and its row.
  const actions = (e: Environment) => (
    <div className="button-row">
      {e.kind === "docker" && serves(edition, "containers") && (
        <button
          className="icon-button"
          title="Setup for This Environment"
          aria-label={"Setup of " + e.name}
          onClick={() => setSetup(e)}
        >
          <ListChecks size={16} />
        </button>
      )}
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
  );
  return (
    <>
      <SectionTitle
        helpDoc="environments"
        eyebrow="YOUR FLEET"
        title="Environments"
        description="An environment is one engine you manage, such as Docker on a Server or a Kubernetes cluster: what containers and Stacks run on."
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
        <div className="environment-view" role="group" aria-label="Show As">
          <button
            type="button"
            aria-pressed={!asTable}
            onClick={() => setView("")}
          >
            <LayoutGrid size={16} aria-hidden="true" />
            Cards
          </button>
          <button
            type="button"
            aria-pressed={asTable}
            onClick={() => setView("table")}
          >
            <Rows3 size={16} aria-hidden="true" />
            Table
          </button>
        </div>
      )}
      {environments.length > 0 && asTable && (
        <EnvironmentTable
          rows={environments.map((e) =>
            environmentRow(e, health[e.id], failures[e.id], checks[e.id]),
          )}
          onOpen={(e) => viewEnvironment(e, onSelect, onCluster)}
          actions={admin ? actions : undefined}
        />
      )}
      {environments.length > 0 && !asTable && (
        <div className="card-grid">
          {environments.map((e) => {
            const noDocker = withoutDocker(e, failures[e.id]);
            return (
              <article className="environment-card" key={e.id}>
                <div className="card-body">
                  <div className="card-top">
                    <span className="tile-icon">
                      <Server size={21} />
                    </span>
                    <Badge
                      tone={
                        noDocker
                          ? "good"
                          : failures[e.id]
                            ? "bad"
                            : health[e.id]
                              ? "good"
                              : "neutral"
                      }
                    >
                      {noDocker
                        ? "Online"
                        : failures[e.id]
                          ? "Unreachable"
                          : health[e.id]
                            ? "Connected"
                            : "Checking"}
                    </Badge>
                  </div>
                  <div className="title-with-star">
                    <h3>{e.name}</h3>
                    {e.kind !== "kubernetes" && (
                      <ItemStar item={serverItem(e.id)} name={e.name} />
                    )}
                  </div>
                  <p className="mono endpoint">{e.endpoint}</p>
                  <p className="environment-kind">
                    {noDocker
                      ? "Windows, without Docker"
                      : e.kind === "kubernetes"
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
                    !noDocker &&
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
                      noDocker
                        ? (location.hash = deviceHash(e.id))
                        : viewEnvironment(e, onSelect, onCluster)
                    }
                  >
                    {noDocker
                      ? "View Device"
                      : e.kind === "kubernetes"
                        ? "View Cluster"
                        : "View Containers"}
                    <ArrowUpRight size={16} />
                  </button>
                  {admin && actions(e)}
                </div>
              </article>
            );
          })}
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
      {setup && (
        <EnvironmentSetup
          environment={setup}
          connected={!failures[setup.id] && !!health[setup.id]}
          onEdit={() => {
            setEdit(setup);
            setSetup(null);
          }}
          onClose={closeSetup}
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
