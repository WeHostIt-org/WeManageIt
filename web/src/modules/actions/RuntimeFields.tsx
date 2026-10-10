import { Plus, X } from "lucide-react";
import { Field } from "../../components/ui";
import type { Environment } from "../../lib/api";

export type RuntimeOption = {
  id: string;
  label: string;
  kind: "deno" | "container" | "sql";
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
}: {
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
  return (
    <div className="runtime-fields">
      <div className="form-grid">
        <Field label="Runtime">
          <select value={runtime} onChange={(e) => onRuntime(e.target.value)}>
            <optgroup label="On Core">
              {runtimes
                .filter((r) => r.kind !== "container")
                .map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.label}
                  </option>
                ))}
            </optgroup>
            <optgroup label="In a container on a server">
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
            hint="A short-lived container runs here; the image is pulled on first use."
          >
            <select
              value={settings.environmentId ?? ""}
              onChange={(e) => set({ environmentId: e.target.value })}
            >
              <option value="">Choose a server</option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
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
