// A tenant's Compose Stacks (docs/TENANTS.md "Stacks"): inline Compose
// files only, on the servers offered to the tenant. The server checks every
// file against the workload policy before anything is saved or run.
import { PanelTitle } from "./title";
import { useEffect, useState, type FormEvent } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { useFormErrors } from "../../lib/formErrors";
import { formatDateTime } from "../../lib/datetime";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { VersionsDialog } from "./versions";
import { AppDialog, type TenantApp } from "./apps";
import {
  RemoveDialog,
  removedNotice,
  type TenantServer,
  type WorkResult,
} from "./workloads";

export type TenantStack = {
  id: string;
  serverId: string;
  serverName: string;
  name: string;
  updated: string;
  version: number;
  services: string[];
  definition?: string;
};

const stackActions = {
  deploy: "Deploy",
  start: "Start",
  stop: "Stop",
  restart: "Restart",
} as const;

type Dialog =
  | { kind: "new" }
  | { kind: "app" }
  | { kind: "open"; stack: TenantStack }
  | { kind: "remove"; stack: TenantStack }
  | { kind: "versions"; stack: TenantStack }
  | null;

/** StacksPanel lists the tenant's Stacks. canWrite shows the actions
 * (Operators and up, not suspended, not support access). */
export function StacksPanel({ canWrite = false }: { canWrite?: boolean }) {
  const [stacks, setStacks] = useState<TenantStack[] | null>(null),
    [servers, setServers] = useState<TenantServer[]>([]),
    [apps, setApps] = useState<TenantApp[]>([]),
    [registries, setRegistries] = useState<string[]>([]),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [dialog, setDialog] = useState<Dialog>(null);
  async function load() {
    setBusy(true);
    try {
      setStacks(await api<TenantStack[]>("/tenant/stacks"));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void load();
    api<TenantServer[]>("/tenant/servers")
      .then(setServers)
      .catch(() => setServers([]));
    api<{ registries: string[] }>("/tenant/registries")
      .then((r) => setRegistries(r.registries))
      .catch(() => setRegistries([]));
    api<TenantApp[]>("/tenant/apps")
      .then(setApps)
      .catch(() => setApps([]));
  }, []);
  async function act(s: TenantStack, action: keyof typeof stackActions) {
    setBusy(true);
    setNotice("");
    try {
      const r = await api<WorkResult>(
        `/tenant/stacks/${encodeURIComponent(s.id)}/${action}`,
        "POST",
      );
      if (r.error) setError(r.error);
      else setNotice(`${stackActions[action]}: ${s.name} done.`);
      await load();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const ready = servers.filter((s) => s.ready && s.canChange);
  // Someone whose group opens some servers changes Stacks there only.
  const may = (s: TenantStack) =>
    canWrite && !!servers.find((x) => x.id === s.serverId)?.canChange;
  return (
    <section className="panel tenancy-panel" aria-labelledby="stacks-title">
      <div className="tenancy-panel-head">
        <PanelTitle id="stacks-title">Stacks</PanelTitle>
        <div className="tenancy-row-actions">
          {canWrite && (
            <button
              type="button"
              className="primary"
              disabled={ready.length === 0}
              onClick={() => setDialog({ kind: "new" })}
            >
              <Plus size={15} aria-hidden="true" /> New Stack
            </button>
          )}
          {canWrite && apps.length > 0 && (
            <button
              type="button"
              disabled={ready.length === 0}
              onClick={() => setDialog({ kind: "app" })}
            >
              Install App
            </button>
          )}
          <button type="button" disabled={busy} onClick={() => void load()}>
            <RefreshCw size={15} aria-hidden="true" /> Refresh
          </button>
        </div>
      </div>
      <p className="help-text">
        Compose Stacks your tenant runs on the servers offered to it. Every
        service needs memory, CPU and process limits, and an image that is on
        the server or that your provider lets you pull.
      </p>
      {registries.length > 0 && (
        <p className="muted">
          Images are pulled for you from:{" "}
          <span className="mono">{registries.join(", ")}</span>
        </p>
      )}
      <ErrorBox error={error} />
      {notice && (
        <p className="help-text" role="status">
          {notice}
        </p>
      )}
      {!stacks ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : stacks.length === 0 ? (
        <Empty title="No Stacks">
          {canWrite
            ? "Your tenant has no Stacks yet. Select New Stack to add one."
            : "Your tenant has no Stacks yet."}
        </Empty>
      ) : (
        <TableWrap label="Stacks">
          <table>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Server</th>
                <th scope="col">Services</th>
                <th scope="col">Updated</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {stacks.map((s) => (
                <tr key={s.id}>
                  <th scope="row" className="mono">
                    {s.name}
                  </th>
                  <td>{s.serverName}</td>
                  <td className="mono">{s.services.join(", ") || "None"}</td>
                  <td>{formatDateTime(s.updated)}</td>
                  <td>
                    <div className="tenancy-row-actions">
                      <button
                        type="button"
                        onClick={() => setDialog({ kind: "open", stack: s })}
                      >
                        {may(s) ? "Edit" : "View"}
                        <span className="sr-only"> {s.name}</span>
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          setDialog({ kind: "versions", stack: s })
                        }
                      >
                        Versions<span className="sr-only"> of {s.name}</span>
                      </button>
                      {may(s) &&
                        (
                          Object.keys(
                            stackActions,
                          ) as (keyof typeof stackActions)[]
                        ).map((a) => (
                          <button
                            key={a}
                            type="button"
                            disabled={busy}
                            onClick={() => void act(s, a)}
                          >
                            {stackActions[a]}
                            <span className="sr-only"> {s.name}</span>
                          </button>
                        ))}
                      {may(s) && (
                        <button
                          type="button"
                          className="danger"
                          disabled={busy}
                          onClick={() =>
                            setDialog({ kind: "remove", stack: s })
                          }
                        >
                          Remove<span className="sr-only"> {s.name}</span>
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {dialog?.kind === "versions" && (
        <VersionsDialog
          stack={dialog.stack}
          canWrite={may(dialog.stack)}
          onClose={() => setDialog(null)}
          onDone={(text) => {
            setDialog(null);
            setNotice(text);
            void load();
          }}
        />
      )}
      {dialog?.kind === "new" && (
        <StackDialog
          servers={ready}
          canWrite
          onClose={() => setDialog(null)}
          onDone={(text) => {
            setDialog(null);
            setNotice(text);
            void load();
          }}
        />
      )}
      {dialog?.kind === "app" && (
        <AppDialog
          apps={apps}
          servers={ready}
          onClose={() => setDialog(null)}
          onDone={(text) => {
            setDialog(null);
            setNotice(text);
            void load();
          }}
        />
      )}
      {dialog?.kind === "open" && (
        <StackDialog
          stack={dialog.stack}
          servers={servers}
          canWrite={may(dialog.stack)}
          onClose={() => setDialog(null)}
          onDone={(text) => {
            setDialog(null);
            setNotice(text);
            void load();
          }}
        />
      )}
      {dialog?.kind === "remove" && (
        <RemoveDialog
          kind="Stack"
          name={dialog.stack.name}
          path={`/tenant/stacks/${encodeURIComponent(dialog.stack.id)}`}
          onClose={() => setDialog(null)}
          onDone={(r) => {
            const name = dialog.stack.name;
            setDialog(null);
            setNotice(removedNotice(name, r));
            void load();
          }}
        />
      )}
    </section>
  );
}

const example = `services:
  web:
    image: nginx:1.27
    mem_limit: 256m
    cpus: 0.5
    pids_limit: 100
    ports:
      - "8080:80"
`;

/** StackDialog creates a Stack, or shows (and for writers edits) one. */
function StackDialog({
  stack,
  servers,
  canWrite,
  onClose,
  onDone,
}: {
  stack?: TenantStack;
  servers: TenantServer[];
  canWrite: boolean;
  onClose: () => void;
  onDone: (notice: string) => void;
}) {
  const errs = useFormErrors();
  const [busy, setBusy] = useState(false),
    [loaded, setLoaded] = useState<TenantStack | null>(null);
  useEffect(() => {
    if (!stack) return;
    api<TenantStack>(`/tenant/stacks/${encodeURIComponent(stack.id)}`)
      .then(setLoaded)
      .catch((e) => errs.fail(e, {}));
  }, []);
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    setBusy(true);
    try {
      const r = stack
        ? await api<WorkResult>(
            `/tenant/stacks/${encodeURIComponent(stack.id)}`,
            "PUT",
            { definition: f.get("definition"), version: loaded!.version },
          )
        : await api<WorkResult>("/tenant/stacks", "POST", {
            serverId: f.get("server"),
            name: f.get("name"),
            definition: f.get("definition"),
          });
      const name = stack ? stack.name : String(f.get("name"));
      onDone(
        r.deployed
          ? `Saved and deployed ${name}.`
          : `Saved ${name}, but it did not deploy: ${r.error ?? "unknown error"}`,
      );
    } catch (err) {
      errs.fail(err, {
        name: ["name"],
        server: ["server"],
        definition: ["compose", "service", "not allowed", "limit"],
      });
      setBusy(false);
    }
  }
  const title = !stack
    ? "New Stack"
    : canWrite
      ? `Edit Stack “${stack.name}”`
      : `Stack “${stack.name}”`;
  return (
    <Modal title={title} onClose={onClose} wide>
      <form onSubmit={submit}>
        <ErrorBox error={errs.error} stay />
        {!stack && (
          <div className="form-grid">
            <Field label="Server" {...errs.field("server")}>
              <select name="server" required>
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Name" {...errs.field("name")}>
              <input
                name="name"
                required
                maxLength={41}
                pattern="[a-z0-9][a-z0-9_\-]*"
                autoComplete="off"
                className="mono"
              />
            </Field>
          </div>
        )}
        {stack && !loaded && !errs.error && <p aria-busy="true">Loading…</p>}
        {(!stack || loaded) && (
          <Field label="Compose File" {...errs.field("definition")}>
            <textarea
              name="definition"
              rows={16}
              required
              spellCheck={false}
              className="mono"
              readOnly={!canWrite}
              defaultValue={loaded?.definition ?? example}
            />
          </Field>
        )}
        {canWrite && (
          <p className="help-text">
            Not allowed: host paths and the Docker socket, privileged services,
            added capabilities, devices, host networking, ports below 1024,
            external networks and volumes, extends, include, build, env_file,
            secrets, configs, YAML anchors and variables (write $$ for a dollar
            sign). Saving deploys the Stack.
          </p>
        )}
        {stack && loaded && (
          <p className="help-text">
            On {stack.serverName}, version {loaded.version}, updated{" "}
            {formatDateTime(loaded.updated)}.
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            {canWrite ? "Cancel" : "Close"}
          </button>
          {canWrite && (
            <button className="primary" disabled={busy || (!!stack && !loaded)}>
              {stack ? "Save and Deploy" : "Create Stack"}
            </button>
          )}
        </div>
      </form>
    </Modal>
  );
}
