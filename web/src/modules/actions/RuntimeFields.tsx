import { SuggestInput } from "../../components/Combobox";
import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { Container, Globe, Plus, Server, X } from "lucide-react";
import { Field } from "../../components/ui";
import { api, type Environment } from "../../lib/api";
import { IsolationDialog, SandboxFields, type Sandbox } from "./SandboxFields";
import {
  needsContainer,
  placementCards,
  placementOf,
  withPlacement,
  type Placement,
} from "./placement";
import { HostFields } from "./HostFields";
import { hostCapable, hostLabel, type HostSettings } from "./hostTargets";
import { HelpTip } from "../../components/HelpTip";
import { LibrarySelect } from "../agentlib/library";

// ScriptPlacement is GET /api/actions/placement: the Default Docker Server
// for Container Runtimes and what the bundled runner offers.
export type ScriptPlacement = {
  defaultEnvironmentId: string;
  runner: { tag: string; workers: number; runtimes: string[] };
};

const placementIcons = { core: Globe, container: Container, host: Server };

export type RuntimeOption = {
  id: string;
  label: string;
  kind: "deno" | "container" | "sql" | "ssh";
  image?: string;
  language: string;
  template: string;
};
export type RuntimeSettings = {
  // placement is core (WeManageIt), container (on environmentId) or host
  // (on Server hosts through their agents, with host); empty is read from
  // the other settings (placementOf).
  placement?: Placement;
  host?: HostSettings;
  environmentId?: string;
  image?: string;
  command?: string;
  env?: Record<string, string>;
  inventory?: string;
  connection?: string;
  dialect?: string;
  // Worker routing and queue controls.
  tag?: string;
  priority?: number;
  debounceSeconds?: number;
  // ssh names the shared secret with the SSH host and credentials.
  ssh?: string;
  // sandbox isolates runs; none uses the instance default.
  sandbox?: Sandbox;
  // volumes persist folders between runs in the workspace's storage.
  volumes?: { name: string; path: string }[];
  // sandboxTemplate runs it in a template of the Agent Library, whose
  // volumes a container mounts.
  sandboxTemplate?: string;
  // artifacts copies a folder of the run to the workspace's storage.
  artifacts?: { from?: string; to: string };
};
export const dialectLabels: Record<string, string> = {
  postgresql: "PostgreSQL",
  mysql: "MySQL",
  mssql: "Microsoft SQL Server",
  oracle: "Oracle",
  bigquery: "BigQuery",
  snowflake: "Snowflake",
};
const connectionHints: Record<string, string> = {
  postgresql:
    "A connection URL, such as postgres://user:password@host:5432/db.",
  mysql:
    "A DSN such as user:password@tcp(host:3306)/db; add ?multiStatements=true to run several statements.",
  mssql: "A URL such as sqlserver://user:password@host:1433?database=db.",
  oracle:
    "A URL such as oracle://user:password@host:1521/service. One statement per run.",
  bigquery:
    'A service account key (JSON) with project_id; add "location" if needed.',
  snowflake:
    "JSON with account, user and privateKey (unencrypted PKCS#8 PEM). One statement per run.",
};

// RuntimeFields edits where and how an Action's script runs.
export function RuntimeFields({
  runtime,
  runtimes,
  dialects,
  settings,
  servers,
  secrets,
  onRuntime,
  onSettings,
  locked = false,
  workspaceId,
}: {
  // workspaceId is whose Agent Library is offered.
  workspaceId?: string;
  // locked keeps a saved Action's language.
  locked?: boolean;
  runtime: string;
  runtimes: RuntimeOption[];
  dialects: string[];
  settings: RuntimeSettings;
  servers: Environment[];
  secrets: string[];
  onRuntime: (id: string) => void;
  onSettings: (s: RuntimeSettings) => void;
}) {
  const rt = runtimes.find((r) => r.id === runtime);
  const set = (patch: Partial<RuntimeSettings>) =>
    onSettings({ ...settings, ...patch });
  const env = Object.entries(settings.env ?? {});
  const [tags, setTags] = useState<string[]>([]),
    [defaults, setDefaults] = useState(false);
  const [placementInfo, setPlacementInfo] = useState<ScriptPlacement | null>(
    null,
  );
  useEffect(() => {
    void api<{ tags: string[] }[]>("/worker-groups")
      .then((groups) => setTags([...new Set(groups.flatMap((g) => g.tags))]))
      .catch(() => {});
    void api<ScriptPlacement>("/actions/placement")
      .then(setPlacementInfo)
      .catch(() => {});
  }, []);
  // Scripts on Core or in containers can run on tagged workers; SQL and SSH
  // connect out from Core.
  const placement = placementOf(rt?.kind, settings);
  const onHosts = placement === "host";
  const template = settings.sandboxTemplate ?? "";
  // Containers mount the Agent Library's volumes; Deno on Core syncs
  // folders with the workspace's storage instead.
  const inContainer =
    !!template ||
    placement === "container" ||
    settings.sandbox?.mode === "container";
  const remote = !onHosts && (rt?.kind === "deno" || rt?.kind === "container");
  const onCore = rt?.kind === "container" && placement === "core";
  const fallbackName = servers.find(
    (s) => s.id === placementInfo?.defaultEnvironmentId,
  )?.name;
  const runnerOffers =
    !needsContainer(runtime) &&
    !!placementInfo?.runner.runtimes.includes(runtime);
  const coreHint = settings.tag
    ? `Runs on a worker group tagged ${settings.tag}.`
    : runnerOffers
      ? "The bundled runner offers this language now; each run is sandboxed with outbound network only."
      : fallbackName
        ? `No runner offers this language${needsContainer(runtime) ? " (it needs a real container)" : ""}; it runs on the Default Docker Server, ${fallbackName}.`
        : placementInfo
          ? "No runner offers this language and no Default Docker Server for Container Runtimes is set, so runs fail. Set one under Instance Defaults and Requirement…, start the wmi-runner service, or choose Container on a Server."
          : "Runs on the bundled runner, or on the Default Docker Server for Container Runtimes.";
  return (
    <div className="runtime-fields">
      <div
        className="placement-choices"
        role="radiogroup"
        aria-label="Where It Runs"
      >
        {placementCards(rt?.kind, runtime).map((card) => {
          const Icon = placementIcons[card.id];
          return (
            <button
              key={card.id}
              type="button"
              role="radio"
              className="placement-choice"
              aria-checked={placement === card.id}
              disabled={card.disabled}
              title={card.reason}
              onClick={() => onSettings(withPlacement(settings, card.id))}
            >
              <Icon size={18} aria-hidden />
              <strong>{card.name}</strong>
              <HelpTip as="small" doc="actions">
                {card.description}
              </HelpTip>
            </button>
          );
        })}
      </div>
      {onCore && <p className="muted">{coreHint}</p>}
      <div className="form-grid">
        <Field
          helpDoc="actions"
          label={onHosts ? "Language" : "Runtime"}
          hint={
            locked
              ? "Fixed once saved, so runs and callers keep working. Copy the Action to use another language."
              : undefined
          }
        >
          <select
            value={runtime}
            disabled={locked}
            onChange={(e) => onRuntime(e.target.value)}
          >
            {onHosts ? (
              runtimes
                .filter((r) => r.kind === "container" && hostCapable(r.id))
                .map((r) => (
                  <option key={r.id} value={r.id}>
                    {hostLabel(r.id)}
                  </option>
                ))
            ) : (
              <>
                <optgroup label="On Core">
                  {runtimes
                    .filter((r) => r.kind !== "container" && r.kind !== "ssh")
                    .map((r) => (
                      <option key={r.id} value={r.id}>
                        {r.label}
                      </option>
                    ))}
                </optgroup>
                <optgroup label="On another host">
                  {runtimes
                    .filter((r) => r.kind === "ssh")
                    .map((r) => (
                      <option key={r.id} value={r.id}>
                        {r.label}
                      </option>
                    ))}
                </optgroup>
                <optgroup label="Interpreters and Containers">
                  {runtimes
                    .filter((r) => r.kind === "container")
                    .map((r) => (
                      <option key={r.id} value={r.id}>
                        {r.label}
                      </option>
                    ))}
                </optgroup>
              </>
            )}
          </select>
        </Field>
        {rt?.kind === "container" && placement === "container" && !template && (
          <Field
            helpDoc="actions"
            label="Server"
            hint="A short-lived container runs here; the image is pulled on first use."
          >
            <select
              value={settings.environmentId ?? ""}
              onChange={(e) => set({ environmentId: e.target.value })}
            >
              <option value="">Choose a Server</option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {rt?.kind === "ssh" && (
          <Field
            label="SSH host"
            hint="A shared secret with host: host:port, user: name, password: or a PEM private key, and fingerprint: SHA256:…."
            keepHint
          >
            <select
              value={settings.ssh ?? ""}
              onChange={(e) => set({ ssh: e.target.value })}
            >
              <option value="">Choose a shared secret</option>
              {secrets.map((s) => (
                <option key={s}>{s}</option>
              ))}
            </select>
          </Field>
        )}
        {rt?.kind === "sql" && (
          <>
            <Field
              label="Database"
              helpDoc="actions"
              hint="A comment such as “-- s3 format=csv” in the script writes the result to a file in the workspace's storage. An input declared with “-- $1 orders (file)” reads one."
            >
              <select
                value={settings.dialect ?? ""}
                onChange={(e) => set({ dialect: e.target.value })}
              >
                <option value="">Choose a database</option>
                {dialects.map((d) => (
                  <option key={d} value={d}>
                    {dialectLabels[d] ?? d}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label="Connection secret"
              hint={
                connectionHints[settings.dialect ?? ""] ??
                "The shared secret holding the connection."
              }
              keepHint
            >
              <select
                value={settings.connection ?? ""}
                onChange={(e) => set({ connection: e.target.value })}
              >
                <option value="">Choose a shared secret</option>
                {secrets.map((s) => (
                  <option key={s}>{s}</option>
                ))}
              </select>
            </Field>
          </>
        )}
      </div>
      {onHosts && (
        <HostFields
          value={settings.host ?? {}}
          servers={servers}
          onChange={(host) => set({ host })}
        />
      )}
      {!onHosts && (
        <fieldset className="runtime-routing">
          <legend>Routing and Queue</legend>
          {remote && (rt?.kind === "deno" || onCore || !!settings.tag) && (
            <details className="runtime-advanced" open={!!settings.tag}>
              <summary>Advanced</summary>
              <Field
                helpDoc="actions"
                label="Worker tag (optional)"
                hint={
                  rt?.kind === "deno"
                    ? "Runs on a worker group with this tag (GPU, Windows, a private network); empty runs on Core."
                    : "Runs on a worker group with this tag (GPU, Windows, a private network) instead of the bundled runner."
                }
              >
                <SuggestInput
                  suggestions={tags}
                  value={settings.tag ?? ""}
                  onChange={(e) =>
                    set({ tag: e.target.value.trim() || undefined })
                  }
                />
              </Field>
            </details>
          )}
          <div className="form-grid">
            <Field
              helpDoc="actions"
              label="Priority"
              hint="−100 to 100; higher runs first among waiting work."
            >
              <input
                type="number"
                min={-100}
                max={100}
                value={settings.priority ?? 0}
                onChange={(e) =>
                  set({ priority: Number(e.target.value) || undefined })
                }
              />
            </Field>
            <Field
              helpDoc="actions"
              label="Debounce (seconds)"
              hint="Waits this long for more runs; a newer one replaces a waiting one. 0 runs each."
            >
              <input
                type="number"
                min={0}
                max={3600}
                value={settings.debounceSeconds ?? 0}
                onChange={(e) =>
                  set({ debounceSeconds: Number(e.target.value) || undefined })
                }
              />
            </Field>
            {rt?.kind === "deno" && !settings.tag && !inContainer && (
              <Field
                label="Volumes"
                hint="name:folder pairs separated by commas, such as cache:cache."
                keepHint
              >
                <input
                  value={(settings.volumes ?? [])
                    .map((v) => v.name + ":" + v.path)
                    .join(", ")}
                  onChange={(e) => {
                    const volumes = e.target.value
                      .split(",")
                      .map((s) => s.trim())
                      .filter(Boolean)
                      .map((s) => {
                        const [name, path] = s.split(":");
                        return {
                          name: name.trim(),
                          path: (path ?? name).trim(),
                        };
                      });
                    set({ volumes: volumes.length ? volumes : undefined });
                  }}
                />
              </Field>
            )}
          </div>
        </fieldset>
      )}
      {remote && (
        <fieldset className="runtime-sandbox">
          <legend>Isolation</legend>
          {workspaceId && !settings.tag && (
            <Field
              helpDoc="actions"
              label="Sandbox Template"
              hint="From the Agent Library. The run gets the template's image, limits, network and server as they are when it starts."
            >
              <LibrarySelect
                kind="sandboxes"
                workspaceId={workspaceId}
                value={template}
                onChange={(id) =>
                  set({
                    sandboxTemplate: id || undefined,
                    ...(id && { sandbox: undefined, environmentId: undefined }),
                  })
                }
              />
            </Field>
          )}
          {!template && (
            <SandboxFields
              value={settings.sandbox ?? {}}
              kind={rt?.kind === "deno" ? "deno" : "container"}
              inherit="Instance default"
              onChange={(s) => set({ sandbox: s.mode ? s : undefined })}
            />
          )}
          {inContainer && workspaceId && (
            <LibraryFiles
              workspaceId={workspaceId}
              settings={settings}
              set={set}
            />
          )}
          {!template &&
            rt?.kind === "deno" &&
            settings.sandbox?.mode === "container" && (
              <div className="form-grid">
                <Field
                  helpDoc="actions"
                  label="Server"
                  hint="The Docker Server the sandbox container runs on."
                >
                  <select
                    value={settings.environmentId ?? ""}
                    onChange={(e) => set({ environmentId: e.target.value })}
                  >
                    <option value="">Choose a Server</option>
                    {servers.map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field label="Image (optional)">
                  <input
                    value={settings.image ?? ""}
                    placeholder="denoland/deno:2.5.4"
                    onChange={(e) => set({ image: e.target.value })}
                  />
                </Field>
              </div>
            )}
          <button type="button" onClick={() => setDefaults(true)}>
            Instance Defaults and Requirement…
          </button>
          {defaults &&
            createPortal(
              <IsolationDialog onClose={() => setDefaults(false)} />,
              document.body,
            )}
        </fieldset>
      )}
      {rt?.kind === "container" && !onHosts && (
        <>
          <div className="form-grid">
            <Field
              label={runtime === "container" ? "Image" : "Image (optional)"}
            >
              <input
                value={settings.image ?? ""}
                placeholder={rt.image || "registry/image:tag"}
                onChange={(e) => set({ image: e.target.value })}
              />
            </Field>
            {runtime === "container" && (
              <Field
                helpDoc="actions"
                label="Command"
                hint="Run with sh -c; empty runs the image's own command. The script is /work/script."
              >
                <input
                  value={settings.command ?? ""}
                  placeholder="sh /work/script"
                  onChange={(e) => set({ command: e.target.value })}
                />
              </Field>
            )}
          </div>
          {runtime === "ansible" && (
            <Field
              helpDoc="actions"
              label="Inventory"
              hint="INI inventory; empty runs on the container itself (localhost)."
            >
              <textarea
                className="actions-arguments"
                rows={3}
                value={settings.inventory ?? ""}
                placeholder="web1 ansible_host=10.0.0.5 ansible_user=deploy"
                onChange={(e) => set({ inventory: e.target.value })}
              />
            </Field>
          )}
          <fieldset className="runtime-env">
            <legend>Environment from shared configuration</legend>
            {env.map(([name, value], i) => (
              <div className="runtime-env-row" key={i}>
                <input
                  aria-label="Variable name"
                  value={name}
                  placeholder="NAME"
                  onChange={(e) => {
                    const next = [...env];
                    next[i] = [e.target.value, value];
                    set({ env: Object.fromEntries(next) });
                  }}
                />
                <select
                  aria-label={"Shared value for " + (name || "variable")}
                  value={value}
                  onChange={(e) => {
                    const next = [...env];
                    next[i] = [name, e.target.value];
                    set({ env: Object.fromEntries(next) });
                  }}
                >
                  <option value="">Choose a shared value</option>
                  {secrets.map((s) => (
                    <option key={s}>{s}</option>
                  ))}
                </select>
                <button
                  type="button"
                  className="icon-button"
                  aria-label={"Remove " + (name || "variable")}
                  onClick={() =>
                    set({
                      env: Object.fromEntries(env.filter((_, j) => j !== i)),
                    })
                  }
                >
                  <X size={16} />
                </button>
              </div>
            ))}
            <button
              type="button"
              onClick={() =>
                set({
                  env: {
                    ...(settings.env ?? {}),
                    ["VAR_" + (env.length + 1)]: "",
                  },
                })
              }
            >
              <Plus size={16} />
              Add Variable
            </button>
          </fieldset>
        </>
      )}
    </div>
  );
}

// LibraryFiles mounts volumes of the Agent Library into the container, and
// says where the run's artifacts go.
function LibraryFiles({
  workspaceId,
  settings,
  set,
}: {
  workspaceId: string;
  settings: RuntimeSettings;
  set: (patch: Partial<RuntimeSettings>) => void;
}) {
  const volumes = settings.volumes ?? [];
  const change = (list: { name: string; path: string }[]) =>
    set({ volumes: list.length ? list : undefined });
  return (
    <>
      <fieldset className="runtime-env">
        <legend>Volumes</legend>
        {volumes.map((v, i) => (
          <div className="runtime-env-row" key={i}>
            <LibrarySelect
              aria-label={`Volume ${i + 1}`}
              kind="volumes"
              required
              workspaceId={workspaceId}
              value={v.name}
              onChange={(name) =>
                change(volumes.map((x, n) => (n === i ? { ...x, name } : x)))
              }
            />
            <input
              aria-label={`Folder of volume ${i + 1}`}
              className="mono"
              value={v.path}
              placeholder="/workspace"
              onChange={(e) =>
                change(
                  volumes.map((x, n) =>
                    n === i ? { ...x, path: e.target.value } : x,
                  ),
                )
              }
            />
            <button
              type="button"
              className="icon-button"
              aria-label={`Remove volume ${i + 1}`}
              onClick={() => change(volumes.filter((_, n) => n !== i))}
            >
              <X size={16} aria-hidden="true" />
            </button>
          </div>
        ))}
        {volumes.length < 4 && (
          <button
            type="button"
            onClick={() =>
              change([...volumes, { name: "", path: "/workspace" }])
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Volume
          </button>
        )}
      </fieldset>
      <Field
        helpDoc="actions"
        label="Copy Artifacts To"
        hint="A folder of the workspace's storage. Files the run leaves in the folder WMI_ARTIFACTS names are copied there when it ends."
      >
        <input
          value={settings.artifacts?.to ?? ""}
          placeholder="builds"
          onChange={(e) =>
            set({
              artifacts: e.target.value
                ? { ...settings.artifacts, to: e.target.value }
                : undefined,
            })
          }
        />
      </Field>
    </>
  );
}
