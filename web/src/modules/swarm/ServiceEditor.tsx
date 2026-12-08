import { useState, type FormEvent, type ReactNode } from "react";
import { Plus, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import { ResourceHeader, type Crumb } from "../../components/workspace";
import { lines, pairs } from "./types";
import { FileReferences, useObjectNames } from "./Objects";
import {
  emptyInput,
  type ServiceInput,
  type ServiceMode,
  type UpdatePolicy,
} from "./serviceTypes";
import { HelpTip } from "../../components/HelpTip";

const MiB = 1 << 20;
const list = (text: string) =>
  text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

// splitArgs reads a command line, keeping quoted words together.
export function splitArgs(text: string) {
  const out: string[] = [];
  const re = /"((?:[^"\\]|\\.)*)"|'([^']*)'|(\S+)/g;
  for (const m of text.matchAll(re))
    out.push(
      m[1] !== undefined ? m[1].replace(/\\(.)/g, "$1") : (m[2] ?? m[3]),
    );
  return out;
}
const joinArgs = (args: string[]) =>
  args.map((a) => (/[\s"']/.test(a) ? JSON.stringify(a) : a)).join(" ");

function Section({
  id,
  title,
  children,
}: {
  id: string;
  title: string;
  children: ReactNode;
}) {
  return (
    <section
      className="rpanel form-section"
      id={id}
      aria-labelledby={id + "-title"}
    >
      <header>
        <h2 id={id + "-title"}>{title}</h2>
      </header>
      <div className="rpanel-body">{children}</div>
    </section>
  );
}

function PolicyFields({
  label,
  value,
  onChange,
}: {
  label: string;
  value: UpdatePolicy;
  onChange: (p: UpdatePolicy) => void;
}) {
  return (
    <div className="swarm-split">
      <Field label={`${label}: tasks at a time`} hint="0 changes all at once.">
        <input
          type="number"
          min={0}
          max={1000}
          value={value.parallelism}
          onChange={(e) =>
            onChange({ ...value, parallelism: Number(e.target.value) })
          }
        />
      </Field>
      <Field label={`${label}: order`}>
        <select
          value={value.order || "stop-first"}
          onChange={(e) => onChange({ ...value, order: e.target.value })}
        >
          <option value="stop-first">Stop the old task first</option>
          <option value="start-first">Start the new task first</option>
        </select>
      </Field>
      <Field label={`${label}: delay between batches`} hint="Such as 10s.">
        <input
          value={value.delay ?? ""}
          placeholder="0s"
          onChange={(e) => onChange({ ...value, delay: e.target.value })}
        />
      </Field>
      <Field label={`${label}: when a task fails`}>
        <select
          value={value.failureAction || "pause"}
          onChange={(e) =>
            onChange({ ...value, failureAction: e.target.value })
          }
        >
          <option value="pause">Pause</option>
          <option value="continue">Continue</option>
          {label === "Update" && <option value="rollback">Roll back</option>}
        </select>
      </Field>
    </div>
  );
}

// ServiceEditor creates or changes a Swarm service. Changing keeps the
// settings this form does not show (health checks, DNS and others).
export default function ServiceEditor({
  swarm,
  crumbs,
  initial,
  onClose,
  onSaved,
}: {
  swarm: string;
  crumbs: Crumb[];
  initial?: ServiceInput;
  onClose: () => void;
  onSaved: (name: string, warnings: string[]) => void;
}) {
  const editing = !!initial;
  const [v, setV] = useState<ServiceInput>(initial ?? emptyInput()),
    [command, setCommand] = useState(joinArgs(initial?.command ?? [])),
    [args, setArgs] = useState(joinArgs(initial?.args ?? [])),
    [env, setEnv] = useState((initial?.env ?? []).join("\n")),
    [labels, setLabels] = useState(lines(initial?.labels)),
    [containerLabels, setContainerLabels] = useState(
      lines(initial?.containerLabels),
    ),
    [constraints, setConstraints] = useState(
      (initial?.placement.constraints ?? []).join("\n"),
    ),
    [preferences, setPreferences] = useState(
      (initial?.placement.preferences ?? []).join("\n"),
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (patch: Partial<ServiceInput>) => setV({ ...v, ...patch });
  const configNames = useObjectNames(swarm, "configs"),
    secretNames = useObjectNames(swarm, "secrets");
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body: ServiceInput = {
        ...v,
        command: splitArgs(command),
        args: splitArgs(args),
        env: list(env),
        labels: pairs("service labels", labels),
        containerLabels: pairs("container labels", containerLabels),
        placement: {
          ...v.placement,
          constraints: list(constraints),
          preferences: list(preferences),
        },
      };
      const out = await api<{ warnings: string[] }>(
        editing
          ? `/swarms/${swarm}/services/${encodeURIComponent(initial!.name)}`
          : `/swarms/${swarm}/services`,
        editing ? "PUT" : "POST",
        body,
      );
      onSaved(body.name, out.warnings ?? []);
    } catch (e) {
      setError(message(e));
      setBusy(false);
      window.scrollTo({ top: 0 });
    }
  }
  const sections: [string, string][] = [
    ["svc-general", "General"],
    ["svc-command", "Command and Environment"],
    ["svc-network", "Ports and Networks"],
    ["svc-storage", "Storage"],
    ["svc-files", "Configs and Secrets"],
    ["svc-placement", "Placement"],
    ["svc-resources", "Resources"],
    ["svc-policies", "Restart and Rollout"],
    ["svc-labels", "Labels"],
  ];
  const replicated = v.mode === "replicated" || v.mode === "replicated-job";
  return (
    <div className="workspace-page">
      <ResourceHeader
        crumbs={[...crumbs, { label: editing ? initial!.name : "New Service" }]}
        title={editing ? `Edit ${initial!.name}` : "New Service"}
        kind="Swarm service"
        meta={
          <HelpTip as="span" doc="swarm">
            {editing
              ? "Docker rolls the change out with the update policy"
              : "Docker schedules the tasks as soon as you create it"}
          </HelpTip>
        }
      />
      <div className="sectioned">
        <nav className="section-index" aria-label="Service sections">
          <ol>
            {sections.map(([id, label]) => (
              <li key={id}>
                <a
                  href={"#" + id}
                  onClick={(e) => {
                    e.preventDefault();
                    const el = document.getElementById(id);
                    el?.scrollIntoView({ block: "start" });
                    (
                      el?.querySelector(
                        "input, select, textarea, button",
                      ) as HTMLElement | null
                    )?.focus({ preventScroll: true });
                  }}
                >
                  {label}
                </a>
              </li>
            ))}
          </ol>
        </nav>
        <form
          onSubmit={save}
          className="sectioned-form swarm-form"
          aria-label="Service"
        >
          <ErrorBox error={error} />
          <Section id="svc-general" title="General">
            <div className="form-grid">
              <Field label="Name">
                <input
                  required
                  maxLength={63}
                  value={v.name}
                  disabled={editing}
                  onChange={(e) => set({ name: e.target.value })}
                />
              </Field>
              <Field
                helpDoc="swarm"
                label="Image"
                hint="Such as nginx:1.27. Registry credentials for the manager server apply."
              >
                <input
                  required
                  className="mono"
                  value={v.image}
                  onChange={(e) => set({ image: e.target.value })}
                />
              </Field>
              <Field
                helpDoc="swarm"
                label="Mode"
                hint={
                  editing
                    ? "Docker cannot change a service's mode; create a new service instead."
                    : "Global runs one task on every eligible node."
                }
              >
                <select
                  value={v.mode}
                  disabled={editing}
                  onChange={(e) => set({ mode: e.target.value as ServiceMode })}
                >
                  <option value="replicated">Replicated</option>
                  <option value="global">Global</option>
                  <option value="replicated-job">Replicated job</option>
                  <option value="global-job">Global job</option>
                </select>
              </Field>
              {replicated && (
                <Field
                  label={v.mode === "replicated" ? "Replicas" : "Completions"}
                >
                  <input
                    type="number"
                    min={0}
                    max={1000}
                    value={v.replicas ?? 1}
                    onChange={(e) => set({ replicas: Number(e.target.value) })}
                  />
                </Field>
              )}
            </div>
          </Section>
          <Section id="svc-command" title="Command and Environment">
            <div className="form-grid">
              <Field
                helpDoc="swarm"
                label="Entrypoint"
                hint="Replaces the image's entrypoint. Leave empty to keep it."
              >
                <input
                  className="mono"
                  value={command}
                  onChange={(e) => setCommand(e.target.value)}
                />
              </Field>
              <Field label="Arguments" hint="Quote words that contain spaces.">
                <input
                  className="mono"
                  value={args}
                  onChange={(e) => setArgs(e.target.value)}
                />
              </Field>
              <Field label="Working directory">
                <input
                  className="mono"
                  value={v.workdir}
                  onChange={(e) => set({ workdir: e.target.value })}
                />
              </Field>
              <Field label="User" hint="Such as 1000:1000.">
                <input
                  className="mono"
                  value={v.user}
                  onChange={(e) => set({ user: e.target.value })}
                />
              </Field>
            </div>
            <Field
              label="Environment"
              keepHint
              hint={
                editing
                  ? "NAME=value, one per line. Masked values (••••••) keep what the service has."
                  : "NAME=value, one per line. Use a secret for passwords and keys."
              }
            >
              <textarea
                className="mono"
                rows={5}
                value={env}
                onChange={(e) => setEnv(e.target.value)}
              />
            </Field>
          </Section>
          <Section id="svc-network" title="Ports and Networks">
            <h3>Published Ports</h3>
            <HelpTip doc="swarm" className="field-hint">
              Leave the published port empty to let Docker pick one. The routing
              mesh answers on every node; host mode only on nodes running a
              task.
            </HelpTip>
            <div className="swarm-rows">
              {v.ports.map((p, i) => (
                <div key={i}>
                  <Field label="Container port">
                    <input
                      type="number"
                      min={1}
                      max={65535}
                      required
                      value={p.target || ""}
                      onChange={(e) =>
                        set({
                          ports: v.ports.map((x, j) =>
                            j === i
                              ? { ...x, target: Number(e.target.value) }
                              : x,
                          ),
                        })
                      }
                    />
                  </Field>
                  <Field label="Published port">
                    <input
                      type="number"
                      min={0}
                      max={65535}
                      value={p.published || ""}
                      onChange={(e) =>
                        set({
                          ports: v.ports.map((x, j) =>
                            j === i
                              ? { ...x, published: Number(e.target.value) }
                              : x,
                          ),
                        })
                      }
                    />
                  </Field>
                  <Field label="Protocol">
                    <select
                      value={p.protocol}
                      onChange={(e) =>
                        set({
                          ports: v.ports.map((x, j) =>
                            j === i ? { ...x, protocol: e.target.value } : x,
                          ),
                        })
                      }
                    >
                      <option>tcp</option>
                      <option>udp</option>
                      <option>sctp</option>
                    </select>
                  </Field>
                  <Field label="Published on">
                    <select
                      value={p.mode}
                      onChange={(e) =>
                        set({
                          ports: v.ports.map((x, j) =>
                            j === i ? { ...x, mode: e.target.value } : x,
                          ),
                        })
                      }
                    >
                      <option value="ingress">Every node (routing mesh)</option>
                      <option value="host">Only the task's node</option>
                    </select>
                  </Field>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Remove port ${i + 1}`}
                    onClick={() =>
                      set({ ports: v.ports.filter((_, j) => j !== i) })
                    }
                  >
                    <X size={17} />
                  </button>
                </div>
              ))}
            </div>
            <button
              type="button"
              onClick={() =>
                set({
                  ports: [
                    ...v.ports,
                    { target: 0, protocol: "tcp", mode: "ingress" },
                  ],
                })
              }
            >
              <Plus size={16} aria-hidden="true" /> Add Port
            </button>
            <h3>Networks</h3>
            <HelpTip doc="swarm" section="Networks" className="field-hint">
              Overlay networks by name, with comma-separated aliases the service
              also answers to.
            </HelpTip>
            <div className="swarm-rows">
              {v.networks.map((n, i) => (
                <div key={i}>
                  <Field label="Network">
                    <input
                      required
                      value={n.target}
                      onChange={(e) =>
                        set({
                          networks: v.networks.map((x, j) =>
                            j === i ? { ...x, target: e.target.value } : x,
                          ),
                        })
                      }
                    />
                  </Field>
                  <Field label="Aliases">
                    <input
                      value={(n.aliases ?? []).join(", ")}
                      onChange={(e) =>
                        set({
                          networks: v.networks.map((x, j) =>
                            j === i
                              ? {
                                  ...x,
                                  aliases: e.target.value
                                    .split(",")
                                    .map((a) => a.trim())
                                    .filter(Boolean),
                                }
                              : x,
                          ),
                        })
                      }
                    />
                  </Field>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Remove network ${n.target || i + 1}`}
                    onClick={() =>
                      set({ networks: v.networks.filter((_, j) => j !== i) })
                    }
                  >
                    <X size={17} />
                  </button>
                </div>
              ))}
            </div>
            <button
              type="button"
              onClick={() =>
                set({ networks: [...v.networks, { target: "", aliases: [] }] })
              }
            >
              <Plus size={16} aria-hidden="true" /> Attach Network
            </button>
          </Section>
          <Section id="svc-storage" title="Storage">
            <HelpTip doc="swarm" className="field-hint">
              Volumes are created on each node when missing; host paths must
              exist on every node that runs a task.
            </HelpTip>
            <div className="swarm-rows">
              {v.mounts.map((m, i) => (
                <div key={i}>
                  <Field label="Type">
                    <select
                      value={m.type}
                      onChange={(e) =>
                        set({
                          mounts: v.mounts.map((x, j) =>
                            j === i ? { ...x, type: e.target.value } : x,
                          ),
                        })
                      }
                    >
                      <option value="volume">Volume</option>
                      <option value="cluster">Cluster volume</option>
                      <option value="bind">Host path</option>
                      <option value="tmpfs">Memory (tmpfs)</option>
                    </select>
                  </Field>
                  {m.type !== "tmpfs" && (
                    <Field label={m.type === "bind" ? "Host path" : "Volume"}>
                      <input
                        className="mono"
                        required={m.type !== "volume"}
                        value={m.source ?? ""}
                        onChange={(e) =>
                          set({
                            mounts: v.mounts.map((x, j) =>
                              j === i ? { ...x, source: e.target.value } : x,
                            ),
                          })
                        }
                      />
                    </Field>
                  )}
                  <Field label="Path in the container">
                    <input
                      className="mono"
                      required
                      value={m.target}
                      onChange={(e) =>
                        set({
                          mounts: v.mounts.map((x, j) =>
                            j === i ? { ...x, target: e.target.value } : x,
                          ),
                        })
                      }
                    />
                  </Field>
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={m.readOnly}
                      onChange={(e) =>
                        set({
                          mounts: v.mounts.map((x, j) =>
                            j === i ? { ...x, readOnly: e.target.checked } : x,
                          ),
                        })
                      }
                    />
                    Read-only
                  </label>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={`Remove mount ${m.target || i + 1}`}
                    onClick={() =>
                      set({ mounts: v.mounts.filter((_, j) => j !== i) })
                    }
                  >
                    <X size={17} />
                  </button>
                </div>
              ))}
            </div>
            {v.mounts.length === 0 && (
              <p className="panel-text">
                No mounts. Tasks keep only what their image holds.
              </p>
            )}
            <button
              type="button"
              onClick={() =>
                set({
                  mounts: [
                    ...v.mounts,
                    { type: "volume", source: "", target: "", readOnly: false },
                  ],
                })
              }
            >
              <Plus size={16} aria-hidden="true" /> Add Mount
            </button>
          </Section>
          <Section id="svc-files" title="Configs and Secrets">
            <HelpTip doc="swarm" className="field-hint">
              Each task gets them as files, readable by everyone in the
              container (0444) unless you set a mode and owner.
            </HelpTip>
            <h3>Configs</h3>
            <FileReferences
              kind="configs"
              value={v.configs}
              options={configNames}
              onChange={(configs) => set({ configs })}
            />
            <h3>Secrets</h3>
            <FileReferences
              kind="secrets"
              value={v.secrets}
              options={secretNames}
              onChange={(secrets) => set({ secrets })}
            />
          </Section>
          <Section id="svc-placement" title="Placement">
            <div className="form-grid">
              <Field
                label="Constraints"
                hint="One per line, such as node.role==worker."
              >
                <textarea
                  className="mono"
                  rows={4}
                  value={constraints}
                  onChange={(e) => setConstraints(e.target.value)}
                />
              </Field>
              <Field
                helpDoc="swarm"
                label="Spread over"
                hint="Node attributes to spread tasks evenly over, such as node.labels.zone, one per line."
              >
                <textarea
                  className="mono"
                  rows={4}
                  value={preferences}
                  onChange={(e) => setPreferences(e.target.value)}
                />
              </Field>
            </div>
            <Field label="Tasks per node" hint="0 is no limit.">
              <input
                type="number"
                min={0}
                max={1000}
                value={v.placement.maxReplicas}
                onChange={(e) =>
                  set({
                    placement: {
                      ...v.placement,
                      maxReplicas: Number(e.target.value),
                    },
                  })
                }
              />
            </Field>
          </Section>
          <Section id="svc-resources" title="Resources">
            <HelpTip doc="swarm" className="field-hint">
              Limits cap each task; reservations make the scheduler place a task
              only where that much is free. 0 means none.
            </HelpTip>
            <div className="swarm-split">
              {(
                [
                  ["cpuLimit", "CPU limit", "CPUs, such as 0.5", 0.01, 1],
                  ["cpuReservation", "CPU reservation", "CPUs", 0.01, 1],
                  ["memoryLimit", "Memory limit", "MiB", 1, MiB],
                  ["memoryReservation", "Memory reservation", "MiB", 1, MiB],
                  ["pidsLimit", "Process limit", "Processes", 1, 1],
                ] as const
              ).map(([key, label, hint, step, scale]) => (
                <Field helpDoc="swarm" key={key} label={label} hint={hint}>
                  <input
                    type="number"
                    min={0}
                    step={step}
                    value={v.resources[key] / scale || ""}
                    onChange={(e) =>
                      set({
                        resources: {
                          ...v.resources,
                          [key]:
                            scale > 1
                              ? Math.round(Number(e.target.value) * scale)
                              : Number(e.target.value),
                        },
                      })
                    }
                  />
                </Field>
              ))}
            </div>
          </Section>
          <Section id="svc-policies" title="Restart and Rollout">
            <h3>Restart</h3>
            <div className="swarm-split">
              <Field label="Restart tasks">
                <select
                  value={v.restart.condition || "any"}
                  onChange={(e) =>
                    set({
                      restart: { ...v.restart, condition: e.target.value },
                    })
                  }
                >
                  <option value="any">Always</option>
                  <option value="on-failure">When they fail</option>
                  <option value="none">Never</option>
                </select>
              </Field>
              <Field label="Delay" hint="Such as 5s.">
                <input
                  value={v.restart.delay ?? ""}
                  onChange={(e) =>
                    set({ restart: { ...v.restart, delay: e.target.value } })
                  }
                />
              </Field>
              <Field label="Attempts" hint="0 is unlimited.">
                <input
                  type="number"
                  min={0}
                  max={1000}
                  value={v.restart.maxAttempts}
                  onChange={(e) =>
                    set({
                      restart: {
                        ...v.restart,
                        maxAttempts: Number(e.target.value),
                      },
                    })
                  }
                />
              </Field>
            </div>
            <h3>Updates</h3>
            <PolicyFields
              label="Update"
              value={v.update}
              onChange={(update) => set({ update })}
            />
            <h3>Rollbacks</h3>
            <PolicyFields
              label="Rollback"
              value={v.rollback}
              onChange={(rollback) => set({ rollback })}
            />
          </Section>
          <Section id="svc-labels" title="Labels">
            <div className="form-grid">
              <Field label="Service labels" hint="key=value, one per line.">
                <textarea
                  className="mono"
                  rows={4}
                  value={labels}
                  onChange={(e) => setLabels(e.target.value)}
                />
              </Field>
              <Field
                label="Container labels"
                hint="Set on every task's container."
              >
                <textarea
                  className="mono"
                  rows={4}
                  value={containerLabels}
                  onChange={(e) => setContainerLabels(e.target.value)}
                />
              </Field>
            </div>
          </Section>
          <div className="form-actions sticky-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary" disabled={busy}>
              {busy
                ? "Saving…"
                : editing
                  ? "Save and Roll Out"
                  : "Create Service"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
