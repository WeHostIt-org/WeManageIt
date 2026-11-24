import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  AlertTriangle,
  Copy,
  KeyRound,
  Pencil,
  Plus,
  RefreshCw,
} from "lucide-react";
import { api, message, type Environment, type User } from "../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import Nodes from "./Nodes";
import { ObjectsTab } from "./Objects";
import { NetworksTab, VolumesTab } from "./Storage";
import ServiceEditor from "./ServiceEditor";
import { ServicePage, ServicesTab, TasksTab, type Access } from "./Services";
import {
  FromContainer,
  StackEditor,
  StackPage,
  StacksTab,
  type StackDraft,
} from "./Stacks";
import type { ServiceInput } from "./serviceTypes";
import {
  healthTone,
  healthWord,
  type Swarm as SwarmRow,
  type SwarmHealth,
} from "./types";

// Docker Swarm keeps its own hierarchy: Swarm, node, service, task. A
// Swarm is reached through its manager servers, so the page always says
// which one answered and how fresh the reading is.
export default function Swarm({
  environments,
  user,
}: {
  environments: Environment[];
  user: User;
}) {
  const admin = user.role === "admin";
  const access: Access = {
    admin,
    operator: admin || user.role === "operator",
  };
  const [swarms, setSwarms] = useState<SwarmRow[] | null>(null),
    [error, setError] = useState(""),
    [open, setOpen] = useState<string>(() => {
      try {
        return sessionStorage.getItem("wmi.swarm") ?? "";
      } catch {
        return "";
      }
    }),
    [editing, setEditing] = useState<SwarmRow | "new" | null>(null);
  async function load() {
    try {
      setSwarms(await api<SwarmRow[]>("/swarms"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  function choose(id: string) {
    setOpen(id);
    try {
      if (id) sessionStorage.setItem("wmi.swarm", id);
      else sessionStorage.removeItem("wmi.swarm");
    } catch {
      /* Remembering the open Swarm is a convenience. */
    }
  }
  const current = swarms?.find((s) => s.id === open);
  const docker = environments.filter((e) => e.kind !== "kubernetes");
  return (
    <>
      {/* The list stays mounted under an open Swarm, so Back keeps it. */}
      <div className="workspace-page" hidden={!!current}>
        <ResourceHeader
          crumbs={[{ label: "Infrastructure" }, { label: "Docker Swarm" }]}
          title="Docker Swarm"
          meta="Swarms reached through their manager Servers"
          actions={
            <>
              <button type="button" onClick={() => void load()}>
                <RefreshCw size={17} aria-hidden="true" />
                Refresh
              </button>
              {admin && swarms && swarms.length > 0 && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setEditing("new")}
                >
                  <Plus size={17} aria-hidden="true" />
                  Connect a Swarm
                </button>
              )}
            </>
          }
        />
        <ErrorBox error={error} />
        {swarms === null && !error && (
          <LoadingPlaceholder label="Loading Swarms…" inset />
        )}
        {swarms?.length === 0 && (
          <Empty
            title="No Swarms Connected"
            action={
              admin ? (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setEditing("new")}
                  disabled={docker.length === 0}
                >
                  Connect a Swarm
                </button>
              ) : undefined
            }
          >
            {docker.length === 0
              ? "Add the Swarm's manager nodes as Docker Servers first, under Environments. A Swarm is then connected through them."
              : admin
                ? "Choose one or more Docker Servers that are managers of the Swarm. WeManageIt uses the first one that answers, so the Swarm stays manageable while a manager is down."
                : "An administrator connects Swarms through their manager Servers."}
          </Empty>
        )}
        {swarms && swarms.length > 0 && (
          <Panel title="Swarms" flush meta={`${swarms.length} connected`}>
            <div className="table-scroll" tabIndex={0} aria-label="Swarms">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Swarm</th>
                    <th scope="col">Health</th>
                    <th scope="col">Manager Servers</th>
                    <th scope="col">Checked</th>
                  </tr>
                </thead>
                <tbody>
                  {swarms.map((s) => (
                    <tr key={s.id}>
                      <th scope="row">
                        <button
                          type="button"
                          className="row-link"
                          onClick={() => choose(s.id)}
                        >
                          {s.name}
                        </button>
                        <small className="row-detail">
                          {s.description || s.clusterId}
                        </small>
                      </th>
                      <td>
                        <Status tone={healthTone[s.health]}>
                          {healthWord[s.health]}
                        </Status>
                        {s.healthSummary && s.health !== "healthy" && (
                          <small className="row-detail">
                            {s.healthSummary}
                          </small>
                        )}
                      </td>
                      <td>
                        {s.managers.map((m) => m.name).join(", ") || "None"}
                      </td>
                      <td>
                        {s.checkedAt ? <Ago at={s.checkedAt} /> : "Never"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
        )}
      </div>
      {current && (
        <SwarmWorkspace
          key={current.id}
          swarm={current}
          access={access}
          servers={docker}
          onBack={() => {
            choose("");
            void load();
          }}
          onEdit={() => setEditing(current)}
          onChanged={() => void load()}
        />
      )}
      {editing && (
        <ConnectSwarm
          swarm={editing === "new" ? null : editing}
          servers={docker}
          onClose={() => setEditing(null)}
          onSaved={(id) => {
            setEditing(null);
            void load();
            choose(id);
          }}
          onRemoved={() => {
            setEditing(null);
            choose("");
            void load();
          }}
        />
      )}
    </>
  );
}

// Sub is a page opened over the Swarm's tabs, which stay mounted beneath
// so Back returns to them as they were.
type Sub =
  | { kind: "service"; name: string; back?: Sub }
  | { kind: "edit"; input?: ServiceInput; back?: Sub }
  | { kind: "stack"; name: string; job?: string }
  | { kind: "deploy"; draft?: StackDraft; back?: Sub };

function SwarmWorkspace({
  swarm,
  access,
  servers,
  onBack,
  onEdit,
  onChanged,
}: {
  swarm: SwarmRow;
  access: Access;
  servers: Environment[];
  onBack: () => void;
  onEdit: () => void;
  onChanged: () => void;
}) {
  const [health, setHealth] = useState<SwarmHealth | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false),
    [tab, setTab] = useState("overview"),
    [join, setJoin] = useState(false),
    [sub, setSub] = useState<Sub | null>(null),
    [notice, setNotice] = useState(""),
    [generation, setGeneration] = useState(0),
    [fromContainer, setFromContainer] = useState(false);
  const admin = access.admin;
  async function check() {
    setLoading(true);
    try {
      setHealth(await api<SwarmHealth>(`/swarms/${swarm.id}/health`));
      setError("");
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void check();
  }, [swarm.id]);
  const state = health?.state ?? swarm.health;
  const reachable = health?.managers.filter((m) => m.reachable).length;
  const tabs: { id: string; label: string; badge?: ReactNode }[] = [
    { id: "overview", label: "Overview" },
    { id: "nodes", label: "Nodes", badge: health?.nodes.total },
    { id: "services", label: "Services", badge: health?.services },
    { id: "tasks", label: "Tasks" },
    { id: "stacks", label: "Stacks" },
    { id: "configs", label: "Configs" },
    { id: "secrets", label: "Secrets" },
    { id: "networks", label: "Networks" },
    { id: "volumes", label: "Volumes" },
  ];
  const crumbs = [
    { label: "Infrastructure" },
    { label: "Docker Swarm", onClick: onBack },
    { label: swarm.name, onClick: () => setSub(null) },
  ];
  const close = () => {
    setSub(null);
    setGeneration((g) => g + 1);
    void check();
  };
  return (
    <>
      {sub?.kind === "service" && (
        <ServicePage
          key={sub.name}
          swarm={swarm.id}
          name={sub.name}
          crumbs={[
            ...crumbs,
            ...(sub.back?.kind === "stack"
              ? [
                  { label: "Stacks", onClick: close },
                  { label: sub.back.name, onClick: () => setSub(sub.back!) },
                ]
              : [{ label: "Services", onClick: close }]),
          ]}
          access={access}
          notice={notice}
          onBack={() => (sub.back ? setSub(sub.back) : close())}
          onEdit={(d) => setSub({ kind: "edit", input: d.input, back: sub })}
        />
      )}
      {sub?.kind === "edit" && (
        <ServiceEditor
          swarm={swarm.id}
          crumbs={[...crumbs, { label: "Services", onClick: close }]}
          initial={sub.input}
          onClose={() => setSub(sub.back ?? null)}
          onSaved={(name, warnings) => {
            setNotice(
              warnings.length
                ? "Saved. Docker warned: " + warnings.join(" ")
                : "Saved. Docker is rolling the change out.",
            );
            setSub({ kind: "service", name });
          }}
        />
      )}
      {sub?.kind === "stack" && (
        <StackPage
          key={sub.name}
          swarm={swarm.id}
          name={sub.name}
          job={sub.job}
          crumbs={[...crumbs, { label: "Stacks", onClick: close }]}
          access={access}
          onBack={close}
          onEdit={(draft) => setSub({ kind: "deploy", draft, back: sub })}
          onOpenService={(name) => setSub({ kind: "service", name, back: sub })}
        />
      )}
      {sub?.kind === "deploy" && (
        <StackEditor
          swarm={swarm.id}
          crumbs={[...crumbs, { label: "Stacks", onClick: close }]}
          draft={sub.draft}
          onClose={() => setSub(sub.back ?? null)}
          onDeployed={(name, job) => setSub({ kind: "stack", name, job })}
        />
      )}
      {fromContainer && (
        <FromContainer
          swarm={swarm.id}
          servers={servers}
          onClose={() => setFromContainer(false)}
          onCreated={(name) => {
            setFromContainer(false);
            setNotice(
              "Created from the container. Docker is starting its tasks.",
            );
            setSub({ kind: "service", name });
          }}
        />
      )}
      <div className="workspace-page" hidden={!!sub}>
        <ResourceHeader
          crumbs={[
            { label: "Infrastructure" },
            { label: "Docker Swarm", onClick: onBack },
            { label: swarm.name },
          ]}
          title={swarm.name}
          kind="Docker Swarm"
          meta={
            <>
              <Status tone={healthTone[state]}>{healthWord[state]}</Status>
              {health?.via && <> · through {health.via}</>}
              {health ? (
                <>
                  {" · "}
                  <Ago at={health.checkedAt} prefix="checked " />
                </>
              ) : (
                loading && " · checking"
              )}
            </>
          }
          actions={
            <>
              <Button
                busyLabel="Checking…"
                type="button"
                onClick={() => check()}
                disabled={loading}
              >
                <RefreshCw size={17} aria-hidden="true" />
                Check Now
              </Button>
              {admin && (
                <>
                  <button type="button" onClick={() => setJoin(true)}>
                    <KeyRound size={17} aria-hidden="true" />
                    Join Commands
                  </button>
                  <button type="button" onClick={onEdit}>
                    <Pencil size={17} aria-hidden="true" />
                    Managers
                  </button>
                </>
              )}
            </>
          }
        />
        <ErrorBox error={error} />
        {health && (
          <MetricStrip
            label="Swarm summary"
            items={[
              {
                label: "Nodes ready",
                value: `${health.nodes.ready} / ${health.nodes.total}`,
                detail:
                  health.nodes.total === 0
                    ? "Unknown"
                    : [
                        health.nodes.down && `${health.nodes.down} down`,
                        health.nodes.drained &&
                          `${health.nodes.drained} drained`,
                        health.nodes.paused && `${health.nodes.paused} paused`,
                      ]
                        .filter(Boolean)
                        .join(" · ") || "All available",
              },
              {
                label: "Managers",
                value:
                  health.nodes.managers > 0
                    ? `${health.nodes.managersReachable} / ${health.nodes.managers}`
                    : "Unknown",
                detail:
                  health.nodes.managers === 0
                    ? "Not read"
                    : health.quorum
                      ? "Quorum held"
                      : "Quorum lost",
              },
              {
                label: "Services",
                value: health.nodes.total ? String(health.services) : "Unknown",
                detail: health.servicesDegraded
                  ? `${health.servicesDegraded} below desired`
                  : "All at desired",
              },
              {
                label: "Tasks running",
                value: health.nodes.total
                  ? `${health.tasks.running} / ${health.tasks.desired}`
                  : "Unknown",
                detail: health.tasks.completed
                  ? `${health.tasks.completed} completed`
                  : undefined,
              },
            ]}
          />
        )}
        <Tabs
          label={`${swarm.name} sections`}
          tabs={tabs}
          active={tab}
          onChange={setTab}
        >
          {tab === "overview" && (
            <div className="workspace-columns">
              <div className="workspace-main">
                <Panel
                  title="Health"
                  flush={!!health?.problems.length}
                  meta={health ? healthWord[health.state] : undefined}
                >
                  {!health && !error && (
                    <LoadingPlaceholder
                      label="Reading the Swarm…"
                      kind="detail"
                      inset
                    />
                  )}
                  {health && health.problems.length === 0 && (
                    <p className="panel-text">{health.summary}.</p>
                  )}
                  {health && health.problems.length > 0 && (
                    <ul className="attention-list">
                      {health.problems.map((p) => (
                        <li key={p}>
                          <AlertTriangle size={18} aria-hidden="true" />
                          <div>
                            <strong>{p}</strong>
                          </div>
                        </li>
                      ))}
                    </ul>
                  )}
                </Panel>
                <Panel
                  title="Manager Servers"
                  flush
                  meta={
                    health
                      ? `${reachable} of ${health.managers.length} reachable`
                      : `${swarm.managers.length} configured`
                  }
                >
                  <div
                    className="table-scroll"
                    tabIndex={0}
                    aria-label="Manager Servers"
                  >
                    <table>
                      <thead>
                        <tr>
                          <th scope="col">Server</th>
                          <th scope="col">Connection</th>
                          <th scope="col">Raft</th>
                        </tr>
                      </thead>
                      <tbody>
                        {(health?.managers ?? swarm.managers).map((m, i) => {
                          const h = health?.managers[i];
                          return (
                            <tr key={m.environmentId}>
                              <th scope="row">
                                {m.name}
                                <small className="row-detail">
                                  {i === 0 ? "Tried first" : `Fallback ${i}`}
                                </small>
                              </th>
                              <td>
                                {!h ? (
                                  <Status tone="unknown">Not checked</Status>
                                ) : h.reachable ? (
                                  <Status tone="good">
                                    {health?.via === m.name
                                      ? "Connected"
                                      : "Reachable"}
                                  </Status>
                                ) : (
                                  <>
                                    <Status tone="bad">Unreachable</Status>
                                    <small className="row-detail">
                                      {h.error}
                                    </small>
                                  </>
                                )}
                              </td>
                              <td>
                                {h?.leader
                                  ? "Leader"
                                  : h?.reachable
                                    ? "Follower"
                                    : "—"}
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </div>
                </Panel>
              </div>
              <Panel title="Facts">
                <Facts
                  items={[
                    ["Swarm ID", <code key="id">{swarm.clusterId}</code>],
                    ["Engine", health?.engineVersion || "Unknown"],
                    ["Description", swarm.description],
                    ["Connected by", swarm.createdBy],
                    [
                      "Connected",
                      new Date(swarm.createdAt).toLocaleDateString(),
                    ],
                  ]}
                />
              </Panel>
            </div>
          )}
          {tab === "nodes" && (
            <Nodes
              swarm={swarm.id}
              admin={admin}
              onChanged={() => void check()}
            />
          )}
          {tab === "services" && (
            <ServicesTab
              key={generation}
              swarm={swarm.id}
              access={access}
              onOpen={(name) => setSub({ kind: "service", name })}
              onCreate={() => setSub({ kind: "edit" })}
              onFromContainer={
                servers.length ? () => setFromContainer(true) : undefined
              }
            />
          )}
          {tab === "tasks" && <TasksTab key={generation} swarm={swarm.id} />}
          {tab === "networks" && (
            <NetworksTab key={generation} swarm={swarm.id} access={access} />
          )}
          {tab === "volumes" && (
            <VolumesTab key={generation} swarm={swarm.id} access={access} />
          )}
          {(tab === "configs" || tab === "secrets") && (
            <ObjectsTab
              key={tab + generation}
              swarm={swarm.id}
              kind={tab}
              access={access}
            />
          )}
          {tab === "stacks" && (
            <StacksTab
              key={generation}
              swarm={swarm.id}
              access={access}
              onOpen={(name) => setSub({ kind: "stack", name })}
              onDeploy={() => setSub({ kind: "deploy" })}
            />
          )}
        </Tabs>
        {join && (
          <JoinCommands swarm={swarm.id} onClose={() => setJoin(false)} />
        )}
      </div>
    </>
  );
}

function ConnectSwarm({
  swarm,
  servers,
  onClose,
  onSaved,
  onRemoved,
}: {
  swarm: SwarmRow | null;
  servers: Environment[];
  onClose: () => void;
  onSaved: (id: string) => void;
  onRemoved: () => void;
}) {
  const [name, setName] = useState(swarm?.name ?? ""),
    [description, setDescription] = useState(swarm?.description ?? ""),
    [managers, setManagers] = useState<string[]>(
      swarm?.managers.map((m) => m.environmentId) ?? [],
    ),
    [error, setError] = useState(""),
    [warnings, setWarnings] = useState<string[]>([]),
    [savedID, setSavedID] = useState(""),
    [busy, setBusy] = useState(false),
    [confirmRemove, setConfirmRemove] = useState(false);
  const toggle = (id: string) =>
    setManagers((m) =>
      m.includes(id) ? m.filter((x) => x !== id) : [...m, id],
    );
  const move = (id: string, by: number) =>
    setManagers((m) => {
      const i = m.indexOf(id),
        j = i + by;
      if (i < 0 || j < 0 || j >= m.length) return m;
      const next = [...m];
      [next[i], next[j]] = [next[j], next[i]];
      return next;
    });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = { name, description, managers, version: swarm?.version };
      const out = await api<{ swarm: SwarmRow; warnings: string[] }>(
        swarm ? `/swarms/${swarm.id}` : "/swarms",
        swarm ? "PUT" : "POST",
        body,
      );
      setError("");
      if (out.warnings?.length) {
        setWarnings(out.warnings);
        setSavedID(out.swarm.id);
      } else onSaved(out.swarm.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    if (!swarm) return;
    setBusy(true);
    try {
      await api(`/swarms/${swarm.id}`, "DELETE");
      onRemoved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  if (savedID)
    return (
      <Modal title="Swarm Saved with Warnings" onClose={() => onSaved(savedID)}>
        <p>
          The Swarm was saved, but some manager Servers did not answer. They
          stay in the list and are tried in order whenever the others are down.
        </p>
        <ul className="attention-list">
          {warnings.map((w) => (
            <li key={w}>
              <AlertTriangle size={18} aria-hidden="true" />
              <div>
                <strong>{w}</strong>
              </div>
            </li>
          ))}
        </ul>
        <div className="form-actions">
          <button className="primary" onClick={() => onSaved(savedID)}>
            Open the Swarm
          </button>
        </div>
      </Modal>
    );
  const chosen = managers
    .map((id) => servers.find((s) => s.id === id))
    .filter((s): s is Environment => !!s);
  return (
    <Modal
      title={swarm ? `Change ${swarm.name}` : "Connect a Swarm"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              required
              maxLength={80}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Description" hint="Optional.">
            <input
              maxLength={500}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
        </div>
        <fieldset className="swarm-managers">
          <legend>Manager Servers</legend>
          <p className="field-hint">
            Docker Servers on the Swarm's manager nodes. WeManageIt tries them
            in this order and uses the first that answers. Each must be a
            manager of the same Swarm.
          </p>
          {servers.length === 0 ? (
            <p className="panel-note">
              Add the manager nodes as Docker Servers under Environments first.
            </p>
          ) : (
            <ul className="swarm-pick">
              {servers.map((s) => (
                <li key={s.id}>
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={managers.includes(s.id)}
                      onChange={() => toggle(s.id)}
                    />
                    {s.name}
                  </label>
                  <small className="row-detail">{s.endpoint}</small>
                </li>
              ))}
            </ul>
          )}
          {chosen.length > 1 && (
            <ol className="swarm-order" aria-label="Order tried">
              {chosen.map((s, i) => (
                <li key={s.id}>
                  <span>{s.name}</span>
                  <button
                    type="button"
                    disabled={i === 0}
                    onClick={() => move(s.id, -1)}
                    aria-label={`Try ${s.name} earlier`}
                  >
                    Earlier
                  </button>
                  <button
                    type="button"
                    disabled={i === chosen.length - 1}
                    onClick={() => move(s.id, 1)}
                    aria-label={`Try ${s.name} later`}
                  >
                    Later
                  </button>
                </li>
              ))}
            </ol>
          )}
        </fieldset>
        {swarm && (
          <div className="action-danger">
            <p>
              Disconnecting forgets this Swarm in WeManageIt. Nothing changes on
              the Swarm or its Servers.
            </p>
            {confirmRemove ? (
              <button
                type="button"
                className="danger"
                disabled={busy}
                onClick={() => void remove()}
              >
                Confirm Disconnect
              </button>
            ) : (
              <button type="button" onClick={() => setConfirmRemove(true)}>
                Disconnect…
              </button>
            )}
          </div>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || managers.length === 0}>
            {swarm ? "Save Changes" : "Connect"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function JoinCommands({
  swarm,
  onClose,
}: {
  swarm: string;
  onClose: () => void;
}) {
  const [join, setJoin] = useState<{
      address: string;
      worker: string;
      manager: string;
    } | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    api<{ address: string; worker: string; manager: string }>(
      `/swarms/${swarm}/join`,
    )
      .then(setJoin)
      .catch((e) => setError(message(e)));
  }, [swarm]);
  return (
    <Modal title="Join Commands" onClose={onClose} wide>
      <ErrorBox error={error} />
      <p>
        Run one of these on a host with Docker to add it to the Swarm. The
        tokens are secrets: anyone holding one can join a node. Reading them is
        recorded in the audit trail.
      </p>
      {!join && !error && (
        <LoadingPlaceholder label="Reading tokens…" kind="dialog" inset />
      )}
      {join &&
        (
          [
            ["Add a worker", join.worker],
            ["Add a manager", join.manager],
          ] as const
        ).map(([label, command]) => (
          <div key={label} className="copy-row">
            <span>{label}</span>
            <code>{command}</code>
            <button
              type="button"
              className="icon-button"
              aria-label={"Copy command: " + label}
              onClick={() => void navigator.clipboard?.writeText(command)}
            >
              <Copy size={15} />
            </button>
          </div>
        ))}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
