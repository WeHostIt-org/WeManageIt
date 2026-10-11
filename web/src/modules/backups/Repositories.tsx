import { useEffect, useState, type FormEvent } from "react";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, Empty, ErrorBox, Field, Modal } from "../../components/ui";
import Variables, { envOf, rowsOf, type Row } from "./Variables";

export type Repository = {
  id: string;
  name: string;
  kind: string;
  config: Config;
  url: string;
  hasPassword: boolean;
  envKeys: string[];
  policies: number;
  version: number;
  createdAt: string;
};

export type Config = Record<string, string | boolean>;
// A repository kind's fields; credentials are write-only variables.
type KindField = {
  key: string;
  label: string;
  hint?: string;
  placeholder?: string;
  required?: boolean;
  options?: [string, string][];
  multiline?: boolean;
  checkbox?: boolean;
  suggestions?: string[];
};
type Kind = {
  label: string;
  fields: KindField[];
  // credentials are [variable, label, multiline], depending on the fields.
  credentials: (config: Config) => [string, string, boolean?][];
};
export const repositoryKinds: Record<string, Kind> = {
  local: {
    label: "Directory on the server",
    fields: [
      {
        key: "path",
        label: "Directory",
        hint: "An absolute path on the policy's server, mounted into the agent's container.",
        placeholder: "/srv/backups/restic",
        required: true,
      },
    ],
    credentials: () => [],
  },
  s3: {
    label: "S3-compatible storage",
    fields: [
      {
        key: "provider",
        label: "Service",
        required: true,
        options: [
          ["aws", "Amazon S3"],
          ["minio", "MinIO"],
          ["b2", "Backblaze B2"],
          ["r2", "Cloudflare R2"],
          ["other", "Another S3-compatible service"],
        ],
      },
      {
        key: "endpoint",
        label: "Endpoint",
        hint: "Not needed for Amazon S3. Such as https://s3.us-west-004.backblazeb2.com or https://<account>.r2.cloudflarestorage.com.",
        placeholder: "https://minio.example.org:9000",
      },
      { key: "bucket", label: "Bucket", required: true },
      {
        key: "prefix",
        label: "Prefix",
        hint: "A folder in the bucket, so several repositories share it.",
        placeholder: "servers/storage-01",
      },
      {
        key: "region",
        label: "Region",
        hint: "Such as eu-west-1; R2 uses auto.",
        placeholder: "us-east-1",
      },
    ],
    credentials: () => [
      ["AWS_ACCESS_KEY_ID", "Access key ID"],
      ["AWS_SECRET_ACCESS_KEY", "Secret access key"],
    ],
  },
  sftp: {
    label: "SFTP server",
    fields: [
      {
        key: "host",
        label: "Host",
        required: true,
        placeholder: "nas.example.org",
      },
      { key: "port", label: "Port", placeholder: "22" },
      { key: "user", label: "User", required: true },
      {
        key: "path",
        label: "Directory",
        hint: "The repository's directory on the server.",
        placeholder: "/backups/storage-01",
        required: true,
      },
      {
        key: "auth",
        label: "Sign in with",
        required: true,
        options: [
          ["key", "A private key"],
          ["password", "A password"],
        ],
      },
      {
        key: "hostKey",
        label: "Host key",
        hint: "The server's SSH host key, as ssh-keyscan -t ed25519 host prints it. Connections to a server with another key fail.",
        placeholder: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA…",
        required: true,
        multiline: true,
      },
    ],
    credentials: (c) =>
      c.auth === "password"
        ? [["SFTP_PASSWORD", "Password for the server"]]
        : [["SFTP_PRIVATE_KEY", "Private key", true]],
  },
  rclone: {
    label: "rclone backend",
    fields: [
      {
        key: "backend",
        label: "Backend",
        hint: "Any rclone backend by its name: drive (Google Drive), onedrive, azureblob, dropbox, webdav, b2…",
        placeholder: "drive",
        required: true,
        suggestions: [
          "drive",
          "onedrive",
          "azureblob",
          "dropbox",
          "webdav",
          "b2",
          "gcs",
          "s3",
          "swift",
          "box",
        ],
      },
      {
        key: "path",
        label: "Path",
        hint: "The repository's folder on the backend.",
        placeholder: "backups/storage-01",
      },
      {
        key: "options",
        label: "Options",
        hint: "One per line as key = value, as in rclone.conf. Secret ones (token, client_secret, key) go under More variables, named in lowercase.",
        placeholder: "account = mystorage",
        multiline: true,
      },
    ],
    credentials: () => [],
  },
  rest: {
    label: "REST server",
    fields: [
      {
        key: "url",
        label: "Address",
        hint: "The REST server and the repository's path on it.",
        placeholder: "https://backups.example.org:8000/storage-01",
        required: true,
      },
      {
        key: "ca",
        label: "CA certificate",
        hint: "For a server with a private CA, in PEM format.",
        multiline: true,
      },
      {
        key: "appendOnly",
        label: "Append-only server",
        hint: "rest-server --append-only: snapshots are never forgotten or pruned there.",
        checkbox: true,
      },
    ],
    credentials: () => [
      ["RESTIC_REST_USERNAME", "User"],
      ["RESTIC_REST_PASSWORD", "Password for the server"],
    ],
  },
  restic: {
    label: "Other restic repository",
    fields: [],
    credentials: () => [],
  },
};

function Editor({
  repository,
  onClose,
  onSaved,
}: {
  repository: Repository | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(repository?.name ?? ""),
    [kind, setKind] = useState(repository?.kind ?? "s3"),
    [config, setConfig] = useState<Config>(
      repository?.config ?? { provider: "aws" },
    ),
    [url, setUrl] = useState(repository?.url ?? ""),
    [password, setPassword] = useState(""),
    [secrets, setSecrets] = useState<Record<string, string>>({}),
    [rows, setRows] = useState<Row[]>(
      rowsOf(
        (repository?.envKeys ?? []).filter(
          (k) =>
            !(
              repositoryKinds[repository?.kind ?? ""]?.credentials(
                repository?.config ?? {},
              ) ?? []
            ).some(([c]) => c === k),
        ),
      ),
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = {
        name,
        kind,
        config: kind === "restic" ? {} : config,
        url: kind === "restic" ? url : "",
        password,
        env: { ...envOf(rows), ...secrets },
        version: repository?.version ?? 0,
      };
      if (repository)
        await api(`/backup-repositories/${repository.id}`, "PUT", body);
      else await api("/backup-repositories", "POST", body);
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={repository ? "Edit " + repository.name : "Add repository"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field label="Kind">
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            {Object.entries(repositoryKinds).map(([k, v]) => (
              <option key={k} value={k}>
                {v.label}
              </option>
            ))}
          </select>
        </Field>
        {kind === "restic" && (
          <Field
            label="Repository"
            hint="Where restic keeps the backups: an absolute path on the policy's server (mounted into the agent's container), or s3:, sftp:, rest:, rclone:, b2:, azure:, gs: or swift: followed by its address. It is created by the first backup."
          >
            <input
              className="mono"
              value={url}
              placeholder="s3:https://s3.amazonaws.com/bucket/server-01"
              onChange={(e) => setUrl(e.target.value)}
              required
            />
          </Field>
        )}
        {repositoryKinds[kind]?.fields
          .filter((field) => field.suggestions)
          .map((field) => (
            <datalist key={field.key} id={"kind-" + field.key}>
              {field.suggestions!.map((s) => (
                <option key={s} value={s} />
              ))}
            </datalist>
          ))}
        {kind !== "restic" && (
          <div className="form-grid">
            {repositoryKinds[kind].fields.map((field) =>
              field.checkbox ? (
                <label className="check" key={field.key}>
                  <input
                    type="checkbox"
                    checked={config[field.key] === true}
                    onChange={(e) =>
                      setConfig({ ...config, [field.key]: e.target.checked })
                    }
                  />
                  {field.label}
                  {field.hint && <small className="muted"> {field.hint}</small>}
                </label>
              ) : (
                <Field key={field.key} label={field.label} hint={field.hint}>
                  {field.options ? (
                    <select
                      value={String(config[field.key] ?? "")}
                      onChange={(e) =>
                        setConfig({ ...config, [field.key]: e.target.value })
                      }
                    >
                      {field.options.map(([v, label]) => (
                        <option key={v} value={v}>
                          {label}
                        </option>
                      ))}
                    </select>
                  ) : field.multiline ? (
                    <textarea
                      className="mono"
                      rows={3}
                      value={String(config[field.key] ?? "")}
                      placeholder={field.placeholder}
                      required={field.required}
                      onChange={(e) =>
                        setConfig({ ...config, [field.key]: e.target.value })
                      }
                    />
                  ) : (
                    <input
                      className="mono"
                      value={String(config[field.key] ?? "")}
                      placeholder={field.placeholder}
                      required={field.required}
                      list={field.suggestions ? "kind-" + field.key : undefined}
                      onChange={(e) =>
                        setConfig({ ...config, [field.key]: e.target.value })
                      }
                    />
                  )}
                </Field>
              ),
            )}
            {repositoryKinds[kind]
              .credentials(config)
              .map(([key, label, multiline]) => {
                const saved = repository?.envKeys.includes(key);
                const props = {
                  value: secrets[key] ?? "",
                  placeholder: saved ? "Saved · leave empty to keep" : "",
                  required: !saved,
                  autoComplete: "off",
                  onChange: (
                    e: React.ChangeEvent<
                      HTMLInputElement | HTMLTextAreaElement
                    >,
                  ) => setSecrets({ ...secrets, [key]: e.target.value }),
                };
                return (
                  <Field key={key} label={label}>
                    {multiline ? (
                      <textarea className="mono" rows={4} {...props} />
                    ) : (
                      <input type="password" {...props} />
                    )}
                  </Field>
                );
              })}
          </div>
        )}
        <Field
          label="Password"
          hint="restic encrypts the repository with it on the server. Keep a copy elsewhere: restoring needs it, also without WeManageIt."
        >
          <input
            type="password"
            autoComplete="new-password"
            value={password}
            placeholder={
              repository?.hasPassword ? "Saved · leave empty to keep" : ""
            }
            onChange={(e) => setPassword(e.target.value)}
            required={!repository}
          />
        </Field>
        <Variables
          label={kind === "restic" ? "Backend credentials" : "More variables"}
          hint={
            kind === "rclone"
              ? "Secret rclone options, named in lowercase as in rclone.conf (such as token from rclone authorize, client_secret or key); write-only."
              : "Environment variables only restic receives, such as AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, B2_ACCOUNT_ID or RESTIC_REST_PASSWORD."
          }
          rows={rows}
          onChange={setRows}
        />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save repository
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Repositories lists the restic repositories policies save to.
export default function Repositories() {
  const [items, setItems] = useState<Repository[] | null>(null),
    [editing, setEditing] = useState<Repository | null | undefined>(undefined),
    [remove, setRemove] = useState<Repository | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setItems(await api<Repository[]>("/backup-repositories"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  return (
    <>
      <div className="toolbar">
        <span className="muted">
          Encrypted restic repositories. Several policies can share one.
        </span>
        <button className="primary" onClick={() => setEditing(null)}>
          <Plus size={17} />
          Add repository
        </button>
      </div>
      <ErrorBox error={error} />
      {items?.length === 0 && (
        <Empty title="No repositories yet">
          Add a repository for backup policies to save to: a directory on the
          server, S3-compatible storage, SFTP, a REST server or rclone.
        </Empty>
      )}
      {items && items.length > 0 && (
        <div className="table-wrap">
          <table aria-label="Repositories">
            <thead>
              <tr>
                <th>NAME</th>
                <th>REPOSITORY</th>
                <th>POLICIES</th>
                <th>CREDENTIALS</th>
                <th>ACTIONS</th>
              </tr>
            </thead>
            <tbody>
              {items.map((r) => (
                <tr key={r.id}>
                  <td>
                    <strong>{r.name}</strong>
                  </td>
                  <td>
                    <span className="mono">{r.url}</span>
                    <small>{repositoryKinds[r.kind]?.label ?? r.kind}</small>
                  </td>
                  <td>{r.policies}</td>
                  <td>
                    <Badge tone={r.hasPassword ? "good" : "warn"}>
                      {r.hasPassword ? "Password set" : "No password"}
                    </Badge>
                    {r.envKeys.length > 0 && (
                      <small className="mono">{r.envKeys.join(", ")}</small>
                    )}
                  </td>
                  <td>
                    <div className="button-row">
                      <button
                        className="icon-button"
                        aria-label={"Edit " + r.name}
                        title="Edit"
                        onClick={() => setEditing(r)}
                      >
                        <Pencil size={16} />
                      </button>
                      <button
                        className="icon-button destructive"
                        aria-label={"Delete " + r.name}
                        title="Delete"
                        onClick={() => setRemove(r)}
                      >
                        <Trash2 size={16} />
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing !== undefined && (
        <Editor
          repository={editing}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined);
            void load();
          }}
        />
      )}
      {remove && (
        <Modal title="Delete repository?" onClose={() => setRemove(null)}>
          <p>
            <strong>{remove.name}</strong> is removed from WeManageIt. Its
            backups stay where they are and can still be restored with restic
            and the repository password.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(null)}>Cancel</button>
            <button
              className="danger"
              onClick={() =>
                void api(`/backup-repositories/${remove.id}`, "DELETE")
                  .then(() => {
                    setRemove(null);
                    void load();
                  })
                  .catch((e) => {
                    setRemove(null);
                    setError(message(e));
                  })
              }
            >
              Delete repository
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
