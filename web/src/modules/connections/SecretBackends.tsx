// SecretBackends lists the secret managers (OpenBao, HashiCorp Vault, Azure
// Key Vault, AWS Secrets Manager) that resources read from with
// $secret:<backend>/<key>; the default OpenBao or Vault backend also serves
// bao://<mount>/<path>#<key> references. Administrators only; credentials
// are sealed on Core and never come back to the browser.
import { useEffect, useState, type FormEvent } from "react";
import { KeyRound, Plus, Trash2, Vault } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import "./connections.css";

type Kind = "openbao" | "vault" | "azure" | "aws";
type Config = {
  address?: string;
  namespace?: string;
  mount?: string;
  roleId?: string;
  caCert?: string;
  vaultUrl?: string;
  tenantId?: string;
  clientId?: string;
  authorityHost?: string;
  region?: string;
  accessKeyId?: string;
  endpoint?: string;
};
type Backend = {
  id: string;
  name: string;
  kind: Kind;
  config: Config;
  hasSecret: boolean;
  workspaces: string[];
  prefixes: Record<string, string> | null;
  default: boolean;
  managed: boolean;
  version: number;
  updatedAt: string;
  updatedBy: string;
};
type Test = { ok: boolean; message: string; milliseconds: number };

const kinds: Record<Kind, string> = {
  openbao: "OpenBao",
  vault: "HashiCorp Vault",
  azure: "Azure Key Vault",
  aws: "AWS Secrets Manager",
};
const vaultLike = (k: Kind) => k === "vault" || k === "openbao";
const where = (b: Backend) =>
  vaultLike(b.kind)
    ? `${b.config.address} · ${b.config.mount}`
    : b.kind === "azure"
      ? (b.config.vaultUrl ?? "")
      : `${b.config.region}${b.config.endpoint ? " · " + b.config.endpoint : ""}`;
const keyHint: Record<Kind, string> = {
  openbao:
    "A path in the mount, optionally with #field (default value): apps/db#password",
  vault:
    "A path in the mount, optionally with #field (default value): apps/db#password",
  azure: "A secret name: db-password",
  aws: "A secret name or ARN, optionally with #field of its JSON: prod/db#password",
};

function BackendForm({
  backend,
  workspaces,
  onClose,
  onSaved,
}: {
  backend: Backend | null;
  workspaces: { id: string; name: string }[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(backend?.name ?? ""),
    [kind, setKind] = useState<Kind>(backend?.kind ?? "vault"),
    [config, setConfig] = useState<Config>(backend?.config ?? {}),
    [secret, setSecret] = useState(""),
    [allowed, setAllowed] = useState<string[]>(backend?.workspaces ?? []),
    [prefixes, setPrefixes] = useState<Record<string, string>>(
      backend?.prefixes ?? {},
    ),
    [isDefault, setDefault] = useState(backend?.default ?? false),
    [error, setError] = useState("");
  // The OpenBao add-on's backend belongs to Core: only who may use it and
  // whether it is the default can change here.
  const managed = !!backend?.managed;
  const set = (k: keyof Config) => (e: { target: { value: string } }) =>
    setConfig({ ...config, [k]: e.target.value });
  const text = (
    k: keyof Config,
    label: string,
    hint?: string,
    required = false,
  ) => (
    <Field label={label} hint={hint}>
      <input
        value={config[k] ?? ""}
        required={required}
        disabled={managed}
        onChange={set(k)}
      />
    </Field>
  );
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(
        "/secret-backends" + (backend ? "/" + backend.id : ""),
        backend ? "PUT" : "POST",
        {
          name,
          kind,
          config,
          secret,
          workspaces: allowed,
          prefixes: Object.fromEntries(
            Object.entries(prefixes).filter(
              ([w, p]) => allowed.includes(w) && p.trim(),
            ),
          ),
          default: vaultLike(kind) && isDefault,
          version: backend?.version ?? 0,
        },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
    }
  }
  const secretLabel = vaultLike(kind)
    ? config.roleId
      ? "AppRole secret ID"
      : kind === "openbao"
        ? "OpenBao token"
        : "Vault token"
    : kind === "azure"
      ? "Client secret"
      : "Secret access key";
  return (
    <Modal
      title={backend ? `Edit ${backend.name}` : "Add a Secret Backend"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save} className="cn-form">
        <ErrorBox error={error} />
        <div className="cn-row">
          <Field label="Name" hint="Resources refer to $secret:<name>/<key>.">
            <input
              value={name}
              required
              pattern="[a-z][a-z0-9\-]*"
              maxLength={40}
              disabled={managed}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Kind">
            <select
              value={kind}
              disabled={!!backend}
              onChange={(e) => setKind(e.target.value as Kind)}
            >
              {Object.entries(kinds).map(([k, l]) => (
                <option key={k} value={k}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
        </div>
        {managed && (
          <p className="muted small">
            Core created this backend for the OpenBao add-on and keeps its
            address, certificate and AppRole up to date. Manage the add-on in
            Integrations › Marketplace › Core Add-Ons › OpenBao.
          </p>
        )}
        {vaultLike(kind) && (
          <>
            <div className="cn-row">
              {text(
                "address",
                "Address",
                kind === "openbao"
                  ? "https://bao.example:8200"
                  : "https://vault.example:8200",
                true,
              )}
              {text("mount", "KV version 2 mount", "secret when empty")}
              {text(
                "namespace",
                "Namespace",
                kind === "openbao" ? undefined : "Vault Enterprise only",
              )}
              {text(
                "roleId",
                "AppRole role ID",
                "Leave empty to sign in with a token",
              )}
            </div>
            <Field
              label="CA certificate"
              hint="PEM. Core trusts only this certificate for the server; leave empty to use the system's CAs."
            >
              <textarea
                rows={managed ? 2 : 4}
                spellCheck={false}
                value={config.caCert ?? ""}
                disabled={managed}
                placeholder="-----BEGIN CERTIFICATE-----"
                onChange={set("caCert")}
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={isDefault}
                onChange={(e) => setDefault(e.target.checked)}
              />
              Default backend for bao:// references
            </label>
          </>
        )}
        {kind === "azure" && (
          <div className="cn-row">
            {text(
              "vaultUrl",
              "Vault URL",
              "https://<name>.vault.azure.net",
              true,
            )}
            {text("tenantId", "Tenant ID", undefined, true)}
            {text(
              "clientId",
              "Client ID",
              "Needs the Get secret permission",
              true,
            )}
            {text(
              "authorityHost",
              "Authority host",
              "For sovereign clouds; https://login.microsoftonline.com when empty",
            )}
          </div>
        )}
        {kind === "aws" && (
          <div className="cn-row">
            {text("region", "Region", "eu-west-1", true)}
            {text(
              "accessKeyId",
              "Access key ID",
              "Needs secretsmanager:GetSecretValue",
              true,
            )}
            {text(
              "endpoint",
              "Endpoint",
              "Only for LocalStack or a VPC endpoint",
            )}
          </div>
        )}
        <div className="field cn-secret" hidden={managed}>
          <label>
            <span className="field-label">
              <KeyRound size={14} aria-hidden="true" />
              {secretLabel}
            </span>
            <input
              type="password"
              autoComplete="new-password"
              value={secret}
              required={!backend}
              placeholder={
                backend?.hasSecret ? "Stored · leave empty to keep" : ""
              }
              onChange={(e) => setSecret(e.target.value)}
            />
          </label>
        </div>
        <fieldset className="cn-typed">
          <legend>Workspaces that may use it</legend>
          <p className="muted small">
            Members of these workspaces may refer to this backend in their
            resources. Administrators' resources may always.
            {vaultLike(kind) &&
              " A path prefix limits a workspace's bao:// references to one folder."}
          </p>
          {workspaces.map((w) => (
            <div className="cn-workspace-row" key={w.id}>
              <label className="check">
                <input
                  type="checkbox"
                  checked={allowed.includes(w.id)}
                  onChange={(e) =>
                    setAllowed(
                      e.target.checked
                        ? [...allowed, w.id]
                        : allowed.filter((a) => a !== w.id),
                    )
                  }
                />
                {w.name}
              </label>
              {vaultLike(kind) && allowed.includes(w.id) && (
                <input
                  aria-label={`Path prefix for ${w.name}`}
                  placeholder="Any path · or secret/team-a"
                  pattern="[A-Za-z0-9_\-]+(/[A-Za-z0-9_.@+=\-]+)*"
                  value={prefixes[w.id] ?? ""}
                  onChange={(e) =>
                    setPrefixes({ ...prefixes, [w.id]: e.target.value })
                  }
                />
              )}
            </div>
          ))}
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">
            {backend ? "Save Backend" : "Add Backend"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function TestRow({ backend }: { backend: Backend }) {
  const [key, setKey] = useState(""),
    [result, setResult] = useState<Test | "testing" | null>(null);
  return (
    <form
      className="cn-backend-test"
      aria-live="polite"
      onSubmit={(e) => {
        e.preventDefault();
        setResult("testing");
        api<Test>(`/secret-backends/${backend.id}/test`, "POST", { key })
          .then(setResult)
          .catch((e) =>
            setResult({ ok: false, message: message(e), milliseconds: 0 }),
          );
      }}
    >
      <input
        aria-label={`Key to read from ${backend.name}`}
        placeholder={keyHint[backend.kind]}
        value={key}
        required
        onChange={(e) => setKey(e.target.value)}
      />
      <button disabled={result === "testing"}>
        {result === "testing" ? "Reading…" : "Test Read"}
      </button>
      {result && result !== "testing" && (
        <Status tone={result.ok ? "good" : "bad"}>
          {result.ok
            ? `${result.message} in ${result.milliseconds} ms`
            : result.message}
        </Status>
      )}
    </form>
  );
}

export default function SecretBackends() {
  const [list, setList] = useState<Backend[] | null>(null),
    [workspaces, setWorkspaces] = useState<{ id: string; name: string }[]>([]),
    [editing, setEditing] = useState<Backend | null | undefined>(undefined),
    [removing, setRemoving] = useState<Backend | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      const [b, w] = await Promise.all([
        api<Backend[]>("/secret-backends"),
        api<{ id: string; name: string }[]>("/workspaces"),
      ]);
      setList(b);
      setWorkspaces(w);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  useLive(["api:/secret-backends"], load);
  const names = (ids: string[]) =>
    ids.map((id) => workspaces.find((w) => w.id === id)?.name ?? id).join(", ");
  return (
    <Panel
      title="Secret Backends"
      className="cn-backends-panel"
      meta="Resources read these with $secret:<backend>/<key>; the default backend serves bao:// references"
      action={
        <button onClick={() => setEditing(null)}>
          <Plus size={16} />
          Add Backend
        </button>
      }
      flush
    >
      <ErrorBox error={error} />
      {list?.length === 0 && (
        <Empty
          title="No Secret Backends"
          action={
            <button type="button" onClick={() => setEditing(null)}>
              Add Backend
            </button>
          }
        >
          Add OpenBao, HashiCorp Vault, Azure Key Vault or AWS Secrets Manager
          to keep secrets where they already live; connection resources read
          them for each run and never store them.
        </Empty>
      )}
      {list && list.length > 0 && (
        <TableWrap className="flush">
          <table aria-label="Secret backends" className="cn-backends">
            <thead>
              <tr>
                <th>Backend</th>
                <th>Where</th>
                <th>Workspaces</th>
                <th>Changed</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {list.map((b) => (
                <tr key={b.id}>
                  <th scope="row">
                    <button
                      className="text-button row-link"
                      onClick={() => setEditing(b)}
                    >
                      <Vault size={16} aria-hidden="true" /> {b.name}
                    </button>
                    <small className="muted">
                      {kinds[b.kind]}
                      {b.default && " · Default for bao://"}
                      {b.managed && " · Managed by the OpenBao add-on"}
                    </small>
                    <TestRow backend={b} />
                  </th>
                  <td>
                    <code>{where(b)}</code>
                  </td>
                  <td>
                    {b.workspaces.length
                      ? names(b.workspaces)
                      : "Administrators only"}
                  </td>
                  <td>
                    <Ago at={b.updatedAt} />
                  </td>
                  <td>
                    {!b.managed && (
                      <button
                        className="icon-button"
                        aria-label={"Delete " + b.name}
                        onClick={() => setRemoving(b)}
                      >
                        <Trash2 size={16} />
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {removing && (
        <Modal
          title={`Delete ${removing.name}?`}
          onClose={() => setRemoving(null)}
        >
          <p>
            Resources that refer to $secret:{removing.name}/… fail at their next
            run. The secrets themselves stay in the backend.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemoving(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(`/secret-backends/${removing.id}`, "DELETE")
                  .then(() => {
                    setRemoving(null);
                    void load();
                  })
                  .catch((e) => {
                    setRemoving(null);
                    setError(message(e));
                  })
              }
            >
              Delete Backend
            </button>
          </div>
        </Modal>
      )}
      {editing !== undefined && (
        <BackendForm
          backend={editing}
          workspaces={workspaces}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined);
            void load();
          }}
        />
      )}
    </Panel>
  );
}
