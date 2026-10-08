import { useState, useEffect, type FormEvent } from "react";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import { Field, ErrorBox, Modal } from "../../components/ui";
import { api, message, type StackConfiguration } from "../../lib/api";
export const emptyConfiguration = (): StackConfiguration => ({
  source: "editor",
  files: [],
  hostFiles: [],
  envFile: "",
  bindings: {},
  arguments: {},
  ignoredServices: [],
});
export const normalizeConfiguration = (
  c?: Partial<StackConfiguration>,
): StackConfiguration => ({
  source: c?.source || "editor",
  files: c?.files || [],
  hostFiles: c?.hostFiles || [],
  envFile: c?.envFile || "",
  bindings: c?.bindings || {},
  arguments: c?.arguments || {},
  ignoredServices: c?.ignoredServices || [],
});
export function ConfigurationFields({
  value,
  onChange,
  disabled,
}: {
  value: StackConfiguration;
  onChange: (c: StackConfiguration) => void;
  disabled: boolean;
}) {
  const [bindingText, setBindingText] = useState(
    Object.entries(value.bindings)
      .map(([k, v]) => `${k}=${v}`)
      .join("\n"),
  );
  function move(i: number, d: number) {
    const files = [...value.files];
    [files[i], files[i + d]] = [files[i + d], files[i]];
    onChange({ ...value, files });
  }
  return (
    <fieldset className="stack-configuration" disabled={disabled}>
      {value.source === "host" ? (
        <Field
          label="Host Compose files"
          hint="One absolute Linux path per line, in merge order. Files are read on the agent host, or inside Core for its local socket. Relative paths use the first file’s directory."
        >
          <textarea
            rows={3}
            value={value.hostFiles.join("\n")}
            onChange={(e) =>
              onChange({ ...value, hostFiles: e.target.value.split("\n") })
            }
            placeholder={
              "/opt/my-app/compose.yaml\n/opt/my-app/compose.production.yaml"
            }
          />
        </Field>
      ) : (
        <>
          <div className="stack-subheading">
            <h3>Override files</h3>
            <button
              type="button"
              disabled={value.files.length >= 7}
              onClick={() =>
                onChange({
                  ...value,
                  files: [
                    ...value.files,
                    {
                      name: `override-${value.files.length + 1}.yaml`,
                      content: "services: {}\n",
                    },
                  ],
                })
              }
            >
              <Plus size={15} />
              Add file
            </button>
          </div>
          <p className="muted small">
            Files merge after compose.yaml in the order below. Uploads copy YAML
            into the editor.
          </p>
          {value.files.map((file, i) => (
            <div className="stack-override" key={i}>
              <div className="stack-file-heading">
                <Field label={`Override ${i + 1} filename`}>
                  <input
                    value={file.name}
                    onChange={(e) =>
                      onChange({
                        ...value,
                        files: value.files.map((f, n) =>
                          n === i ? { ...f, name: e.target.value } : f,
                        ),
                      })
                    }
                  />
                </Field>
                <div className="stack-file-tools">
                  <button
                    type="button"
                    aria-label={`Move override ${i + 1} up`}
                    disabled={i === 0}
                    onClick={() => move(i, -1)}
                  >
                    <ArrowUp size={15} />
                  </button>
                  <button
                    type="button"
                    aria-label={`Move override ${i + 1} down`}
                    disabled={i === value.files.length - 1}
                    onClick={() => move(i, 1)}
                  >
                    <ArrowDown size={15} />
                  </button>
                  <button
                    type="button"
                    aria-label={`Remove override ${i + 1}`}
                    onClick={() =>
                      onChange({
                        ...value,
                        files: value.files.filter((_, n) => n !== i),
                      })
                    }
                  >
                    <Trash2 size={15} />
                  </button>
                </div>
              </div>
              <textarea
                className="code-editor stack-override-editor"
                aria-label={`Override ${i + 1} YAML`}
                value={file.content}
                onChange={(e) =>
                  onChange({
                    ...value,
                    files: value.files.map((f, n) =>
                      n === i ? { ...f, content: e.target.value } : f,
                    ),
                  })
                }
              />
            </div>
          ))}
        </>
      )}
      <details
        className="stack-settings"
        open={!!value.envFile || Object.keys(value.bindings).length > 0}
      >
        <summary>Environment and shared values</summary>
        <Field
          label="Stack .env contents"
          hint="One KEY=value per line; quotes and comments are supported on a single line. These values are encrypted in storage. Compose/Docker control variables are reserved."
        >
          <textarea
            rows={5}
            className="stack-code"
            value={value.envFile}
            onChange={(e) => onChange({ ...value, envFile: e.target.value })}
            placeholder={"APP_TAG=stable\nAPP_PORT=8080"}
          />
        </Field>
        <Field
          label="Shared value bindings"
          hint="One ENV_NAME=SHARED_NAME per line. Use ${ENV_NAME} in Compose YAML. Bound values override .env values and are resolved when a run is queued."
        >
          <textarea
            rows={3}
            className="stack-code"
            value={bindingText}
            onChange={(e) => {
              setBindingText(e.target.value);
              const bindings: Record<string, string> = {};
              for (const line of e.target.value
                .split("\n")
                .filter((v) => v.trim())) {
                const index = line.indexOf("=");
                bindings[
                  index < 0 ? line.trim() : line.slice(0, index).trim()
                ] = index < 0 ? "" : line.slice(index + 1).trim();
              }
              onChange({ ...value, bindings });
            }}
            placeholder="DATABASE_PASSWORD=PRODUCTION_DB_PASSWORD"
          />
        </Field>
      </details>
      <details className="stack-settings">
        <summary>CLI options and health</summary>
        <p className="muted small">
          One option per line. Global: --profile=name, --parallel=4,
          --compatibility. Deploy: --pull=always, --force-recreate,
          --no-recreate, --no-deps, --wait, --wait-timeout=120, --no-build.
          --build requires host files. Deploy, stop and down accept
          --timeout=30.
        </p>
        {["global", "deploy", "stop", "down"].map((action) => (
          <Field
            key={action}
            label={`${action[0].toUpperCase() + action.slice(1)} arguments`}
          >
            <textarea
              rows={2}
              className="stack-code"
              value={(value.arguments[action] || []).join("\n")}
              onChange={(e) =>
                onChange({
                  ...value,
                  arguments: {
                    ...value.arguments,
                    [action]: e.target.value.split("\n"),
                  },
                })
              }
            />
          </Field>
        ))}
        <Field
          label="Ignore services in health"
          hint="Comma-separated service names. Ignored services remain visible and manageable."
        >
          <input
            value={value.ignoredServices.join(",")}
            onChange={(e) =>
              onChange({ ...value, ignoredServices: e.target.value.split(",") })
            }
          />
        </Field>
      </details>
    </fieldset>
  );
}
type SharedValue = {
  name: string;
  value?: string;
  secret: boolean;
  version: number;
};
export function SharedValues({ close }: { close?: () => void }) {
  const [items, setItems] = useState<SharedValue[]>([]),
    [loaded, setLoaded] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const [name, setName] = useState(""),
    [value, setValue] = useState(""),
    [secret, setSecret] = useState(true),
    [version, setVersion] = useState(0),
    [remove, setRemove] = useState<SharedValue | null>(null);
  async function load() {
    setItems(await api<SharedValue[]>("/shared-values"));
    setLoaded(true);
  }
  useEffect(() => {
    void load().catch((e) => setError(message(e)));
  }, []);
  function edit(v?: SharedValue) {
    setName(v?.name || "");
    setValue(v?.value || "");
    setSecret(v?.secret ?? true);
    setVersion(v?.version || 0);
    setError("");
  }
  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(`/shared-values/${encodeURIComponent(name)}`, "PUT", {
        value: version && secret && value === "" ? undefined : value,
        secret,
        version,
      });
      await load();
      edit();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function deleteValue() {
    if (!remove) return;
    setBusy(true);
    try {
      await api(`/shared-values/${encodeURIComponent(remove.name)}`, "DELETE", {
        version: remove.version,
      });
      setRemove(null);
      await load();
      if (name === remove.name) edit();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const content = (
    <>
      <ErrorBox error={error} />
      <p>
        Workspace values for container environments, Compose interpolation, and
        build configuration. Changes affect future submissions; accepted jobs
        keep their snapshots. Stored secret values are never returned here.
      </p>
      {!loaded ? (
        <p>Loading values…</p>
      ) : items.length === 0 ? (
        <p>No shared values yet.</p>
      ) : (
        <div className="stack-value-list">
          {items.map((v) => (
            <div key={v.name}>
              <div>
                <strong>{v.name}</strong>
                <p>{v.secret ? "Secret · value hidden" : v.value}</p>
              </div>
              <button
                disabled={busy}
                aria-label={`Edit ${v.name}`}
                onClick={() => edit(v)}
              >
                Edit
              </button>
              <button
                disabled={busy}
                aria-label={`Delete ${v.name}`}
                onClick={() => setRemove(v)}
              >
                Delete
              </button>
            </div>
          ))}
        </div>
      )}
      {remove && (
        <div className="notice">
          <p>
            Delete {remove.name}? Future runs referencing it will fail until the
            binding is replaced.
          </p>
          <button
            disabled={busy}
            className="danger"
            onClick={() => void deleteValue()}
          >
            Confirm delete value
          </button>
          <button onClick={() => setRemove(null)}>Keep value</button>
        </div>
      )}
      <form onSubmit={save}>
        <h3>{version ? "Update value" : "New shared value"}</h3>
        <Field label="Shared value name">
          <input
            required
            disabled={!!version || busy}
            value={name}
            onChange={(e) => setName(e.target.value)}
            pattern="[A-Za-z_][A-Za-z0-9_]*"
            maxLength={128}
          />
        </Field>
        <Field label="Value type">
          <select
            value={secret ? "secret" : "variable"}
            onChange={(e) => setSecret(e.target.value === "secret")}
          >
            <option value="secret">Secret (hidden after saving)</option>
            <option value="variable">
              Variable (visible to administrators)
            </option>
          </select>
        </Field>
        <Field
          label="Shared value"
          hint={
            version && secret
              ? "Leave blank to retain the stored secret."
              : undefined
          }
        >
          <textarea
            rows={3}
            maxLength={16384}
            value={value}
            onChange={(e) => setValue(e.target.value)}
            autoComplete="off"
          />
        </Field>
        <div className="form-actions">
          {version > 0 && (
            <button type="button" onClick={() => edit()}>
              New value
            </button>
          )}
          <button className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save shared value"}
          </button>
        </div>
      </form>
    </>
  );
  return close ? (
    <Modal wide title="Shared variables and secrets" onClose={close}>
      {content}
    </Modal>
  ) : (
    <section className="shared-configuration">{content}</section>
  );
}
