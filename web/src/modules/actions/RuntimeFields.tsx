import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { Plus, X } from "lucide-react";
import { Field } from "../../components/ui";
import { api, type Environment } from "../../lib/api";
import { IsolationDialog, SandboxFields, type Sandbox } from "./SandboxFields";

export type RuntimeOption = {
  id: string;
  label: string;
  kind: "deno" | "container" | "sql" | "ssh";
  image?: string;
  language: string;
  template: string;
};
export type RuntimeSettings = {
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
    "JSON with account, user and privateKey (unencrypted PKCS#8 PEM), and optionally warehouse, database, schema and role. One statement per run.",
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
}: {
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
  useEffect(() => {
    void api<{ tags: string[] }[]>("/worker-groups")
      .then((groups) => setTags([...new Set(groups.flatMap((g) => g.tags))]))
      .catch(() => {});
  }, []);
  // Scripts on Core or in containers can run on tagged workers; SQL and SSH
  // connect out from Core.
  const remote = rt?.kind === "deno" || rt?.kind === "container";
  return (
    <div className="runtime-fields">
      <div className="form-grid">
        <Field
          label="Runtime"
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
            <optgroup label="In a container on a Server">
              {runtimes
                .filter((r) => r.kind === "container")
                .map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.label}
                  </option>
                ))}
            </optgroup>
          </select>
        </Field>
        {rt?.kind === "container" && (
          <Field
            label="Server"
            hint={
              settings.tag
                ? "Runs on a worker with the tag instead; choose a Server to run here when no tag is set."
                : "A short-lived container runs here; the image is pulled on first use."
            }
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
            hint="A shared secret with host: host:port, user: name, and password: or a PEM private key; fingerprint: SHA256:… pins the host key."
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
            <Field label="Database">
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
                (connectionHints[settings.dialect ?? ""] ??
                  "The shared secret holding the connection.") +
                " Kept in Shared configuration."
              }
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
      <fieldset className="runtime-routing">
        <legend>Where and when it runs</legend>
        <div className="form-grid">
          {remote && (
            <Field
              label="Worker tag"
              hint="Runs on a worker group with this tag (GPU, Windows, a private network); empty runs on Core."
            >
              <input
                list="worker-tags"
                value={settings.tag ?? ""}
                onChange={(e) =>
                  set({ tag: e.target.value.trim() || undefined })
                }
              />
            </Field>
          )}
          <datalist id="worker-tags">
            {tags.map((t) => (
              <option key={t} value={t} />
            ))}
          </datalist>
          <Field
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
          {rt?.kind === "deno" && !settings.tag && (
            <Field
              label="Volumes"
              hint="Folders kept between runs in the workspace's storage, as name:folder separated by commas (cache:cache). Restored before each run, saved after a successful one."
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
                      return { name: name.trim(), path: (path ?? name).trim() };
                    });
                  set({ volumes: volumes.length ? volumes : undefined });
                }}
              />
            </Field>
          )}
        </div>
      </fieldset>
      {remote && (
        <fieldset className="runtime-sandbox">
          <legend>Isolation</legend>
          <SandboxFields
            value={settings.sandbox ?? {}}
            kind={rt?.kind === "deno" ? "deno" : "container"}
            inherit="Instance default"
            onChange={(s) => set({ sandbox: s.mode ? s : undefined })}
          />
          {rt?.kind === "deno" && settings.sandbox?.mode === "container" && (
            <div className="form-grid">
              <Field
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
          <button
            type="button"
            className="text-button"
            onClick={() => setDefaults(true)}
          >
            Instance defaults and requirement…
          </button>
          {defaults &&
            createPortal(
              <IsolationDialog onClose={() => setDefaults(false)} />,
              document.body,
            )}
        </fieldset>
      )}
      {rt?.kind === "container" && (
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
              Add variable
            </button>
          </fieldset>
        </>
      )}
    </div>
  );
}
