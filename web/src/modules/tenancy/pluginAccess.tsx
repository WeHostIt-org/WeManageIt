// Which installed plugins a tenant uses (docs/PLUGINS.md, "Plugins inside
// tenants"), under its quotas on the platform's page for the tenant. The
// plugin's publisher says how tenants use it; an administrator turns it on.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox } from "../../components/ui";
import { Status } from "../../components/workspace";
import { Dialog } from "./roles";

type Scope = {
  connection: string;
  connectionName: string;
  scope: string;
  name: string;
  given: boolean;
  taken: boolean;
};
type Access = {
  id: string;
  name: string;
  mode: "" | "instanced" | "scoped";
  on: boolean;
  connections: number;
  scopeLabel?: string;
  scopes: Scope[];
};

const uses = {
  "": "Platform only",
  instanced: "Each tenant has its own settings",
  scoped: "Shared: tenants see their own rows",
};
const refOf = (s: Scope) => s.connection + "/" + s.scope;

export function PluginsPanel({
  base,
  tenant,
  readOnly,
}: {
  base: string;
  tenant: string;
  readOnly: boolean;
}) {
  const [list, setList] = useState<Access[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(""),
    [choosing, setChoosing] = useState<Access | null>(null);
  useEffect(() => {
    api<Access[]>(base + "/plugins")
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [base]);
  async function put(p: Access, on: boolean, scopes: Scope[] = []) {
    setList(
      await api<Access[]>(
        `${base}/plugins/${encodeURIComponent(p.id)}`,
        "PUT",
        {
          on,
          scopes: scopes.map(({ connection, scope }) => ({
            connection,
            scope,
          })),
        },
      ),
    );
    setError("");
  }
  async function turn(p: Access) {
    setBusy(p.id);
    try {
      await put(p, !p.on);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <section className="panel tenancy-panel" aria-labelledby="plugins-title">
      <h2 id="plugins-title">Plugins</h2>
      <ErrorBox error={error} />
      {!list ? (
        !error && <p aria-busy="true">Loading…</p>
      ) : list.length === 0 ? (
        <p>No plugin is installed.</p>
      ) : (
        <div className="table-scroll">
          <table aria-label="Plugins">
            <thead>
              <tr>
                <th scope="col">Plugin</th>
                <th scope="col">How Tenants Use It</th>
                <th scope="col">{tenant}</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((p) => (
                <tr key={p.id}>
                  <th scope="row">{p.name}</th>
                  <td>{uses[p.mode]}</td>
                  <td>
                    <Status tone={p.on ? "good" : "neutral"}>
                      {!p.mode ? "Never" : p.on ? "On" : "Off"}
                    </Status>
                    {p.on && (
                      <span className="muted">
                        {p.mode === "scoped"
                          ? ` ${p.connections} given`
                          : ` ${p.connections} connection${p.connections === 1 ? "" : "s"}`}
                      </span>
                    )}
                  </td>
                  <td>
                    <div className="tenancy-plugin-actions">
                      {p.mode === "scoped" && !readOnly && (
                        <button
                          type="button"
                          disabled={busy !== ""}
                          onClick={() => setChoosing(p)}
                          aria-label={`Choose what ${tenant} gets of ${p.name}`}
                        >
                          Choose
                        </button>
                      )}
                      {p.mode && !readOnly && (p.on || p.mode !== "scoped") && (
                        <button
                          type="button"
                          disabled={busy !== ""}
                          onClick={() => void turn(p)}
                          aria-label={`Turn ${p.on ? "off" : "on"} ${p.name}`}
                        >
                          {p.on ? "Turn Off" : "Turn On"}
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="muted">
        A plugin&apos;s publisher says how tenants use it. Turning one off keeps
        what the tenant set up, and nothing of it runs.
      </p>
      {choosing && (
        <ScopesDialog
          plugin={choosing}
          tenant={tenant}
          onClose={() => setChoosing(null)}
          onSave={async (scopes) => {
            await put(choosing, true, scopes);
            setChoosing(null);
          }}
        />
      )}
    </section>
  );
}

function ScopesDialog({
  plugin,
  tenant,
  onClose,
  onSave,
}: {
  plugin: Access;
  tenant: string;
  onClose: () => void;
  onSave: (scopes: Scope[]) => Promise<void>;
}) {
  const [chosen, setChosen] = useState(
    () => new Set(plugin.scopes.filter((s) => s.given).map(refOf)),
  );
  const label = plugin.scopeLabel || "Scopes";
  return (
    <Dialog
      title={`${plugin.name}: ${label} for ${tenant}`}
      submit="Save"
      onClose={onClose}
      onSubmit={() => onSave(plugin.scopes.filter((s) => chosen.has(refOf(s))))}
    >
      {plugin.scopes.length === 0 ? (
        <p>
          {plugin.name} has none yet. Connect it under Integrations and refresh
          its list there first.
        </p>
      ) : (
        <fieldset>
          <legend>{label}</legend>
          {plugin.scopes.map((s) => (
            <label className="check" key={refOf(s)}>
              <input
                type="checkbox"
                checked={chosen.has(refOf(s))}
                disabled={s.taken}
                onChange={(e) => {
                  const next = new Set(chosen);
                  if (e.target.checked) next.add(refOf(s));
                  else next.delete(refOf(s));
                  setChosen(next);
                }}
              />{" "}
              {s.name || s.scope}
              <span className="muted">
                {" "}
                {s.connectionName}
                {s.taken && ", in use by another tenant or a workspace"}
              </span>
            </label>
          ))}
        </fieldset>
      )}
      <p className="muted">
        {tenant} sees and changes only what you choose here. Each one belongs to
        one tenant or one workspace.
      </p>
    </Dialog>
  );
}
