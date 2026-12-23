// Apps a tenant may install as Stacks of its own (docs/APP-CATALOG.md
// "Tenants"): the platform chooses them, and the server checks the result
// like a Compose file the tenant wrote.
import { useState, type FormEvent } from "react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { api, message } from "../../lib/api";
import { defaults, Signed, VariableFields } from "../appcatalog/fields";
import type { Card, Variable } from "../appcatalog/types";
import type { TenantServer, WorkResult } from "./workloads";

export type TenantApp = Card & {
  description: string;
  notes: string;
  variables: Variable[];
  images: string[];
  /** sha256 is the app's that is shown; an install of another is refused. */
  sha256: string;
};

export function AppDialog({
  apps,
  servers,
  onClose,
  onDone,
}: {
  apps: TenantApp[];
  servers: TenantServer[];
  onClose: () => void;
  onDone: (notice: string) => void;
}) {
  const key = (a: TenantApp) => a.source + "/" + a.id;
  const [pick, setPick] = useState(key(apps[0])),
    [server, setServer] = useState(servers[0]?.id ?? ""),
    [name, setName] = useState(apps[0].id),
    [address, setAddress] = useState(""),
    [values, setValues] = useState(() => defaults(apps[0].variables)),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const app = apps.find((a) => key(a) === pick) ?? apps[0];
  async function install(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const r = await api<WorkResult>(
        `/tenant/apps/${encodeURIComponent(app.source)}/${encodeURIComponent(app.id)}/install`,
        "POST",
        { serverId: server, name, address, values, sha256: app.sha256 },
      );
      onDone(
        r.error
          ? `${name} was saved but did not start: ${r.error}`
          : `Installed ${app.name} as ${name}.`,
      );
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title="Install App" onClose={onClose} wide>
      <form className="fleet-form" onSubmit={install}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="App">
            <select
              value={pick}
              onChange={(e) => {
                const next = apps.find((a) => key(a) === e.target.value);
                if (!next) return;
                setPick(e.target.value);
                setName(next.id);
                setValues(defaults(next.variables));
              }}
            >
              {apps.map((a) => (
                <option key={key(a)} value={key(a)}>
                  {a.name} {a.version}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Server">
            <select value={server} onChange={(e) => setServer(e.target.value)}>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Name">
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Server Address">
            <input
              placeholder="apps.example.com"
              value={address}
              onChange={(e) => setAddress(e.target.value)}
            />
          </Field>
        </div>
        <p>{app.description || app.summary}</p>
        <p className="help-text">
          <Signed signed={app.signed} />
        </p>
        <p className="help-text">
          The server needs these images already: {app.images.join(", ")}
        </p>
        {app.variables.length > 0 && (
          <fieldset className="fleet-rules">
            <legend>Settings</legend>
            <VariableFields
              list={app.variables}
              values={values}
              onChange={setValues}
            />
          </fieldset>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !server}>
            {busy ? "Installing…" : "Install"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
