import { useEffect, useState, type FormEvent } from "react";
import {
  CalendarClock,
  History,
  KeyRound,
  Pencil,
  PlugZap,
  Plus,
  RefreshCw,
  RotateCcw,
  Ruler,
  ShieldCheck,
  Trash2,
  Copy,
} from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  TableWrap,
} from "../../components/ui";
import { useLive } from "../../lib/live";
import { currentEdition, serves, useEdition } from "../../lib/edition";
import Variables, { envOf, rowsOf, type Row } from "./Variables";
import { size } from "./format";
import { JobDialog } from "../jobs/Executions";
import { Bandwidth } from "./Bandwidth";
import { KeysDialog } from "./Keys";
import { ReplicationDialog } from "./Replication";

type CheckSchedule = {
  schedule: string;
  timezone: string;
  mode: string;
  sample: number;
  environmentId: string;
  nextRun?: string | null;
};
type QueuedJob = { id: string; label: string; state: string; reason?: string };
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
  enabled: boolean;
  immutability: string;
  check: Check | null;
  passwordSecret: string;
  sharedEnv: Record<string, string>;
  snapshots: number;
  importedAt: string | null;
  importedBy: string;
  syncedAt: string | null;
  syncError: string;
  verify: {
    status: string;
    mode: string;
    message: string;
    packs: string[];
    server: string;
    at: string;
    guidance: string[];
  } | null;
  verifySchedule: CheckSchedule | null;
  size: {
    bytes: number;
    uncompressed: number;
    snapshots: number;
    at: string;
    server: string;
  } | null;
  active: QueuedJob | null;
  queue: QueuedJob[];
};

// Check is a repository's connection test from a server.
export type Check = {
  state: "ready" | "uninitialized" | "wrong-password" | "unreachable";
  message: string;
  server: string;
  at?: string;
};
const checkLabels: Record<Check["state"], [string, string]> = {
  ready: ["Opens", "good"],
  uninitialized: ["Empty · created by the first backup", "warn"],
  "wrong-password": ["Wrong password", "bad"],
  unreachable: ["Unreachable", "bad"],
};
export function CheckBadge({ check }: { check: Check }) {
  const [label, tone] = checkLabels[check.state] ?? [check.state, "neutral"];
  return (
    <>
      <Badge tone={tone}>{label}</Badge>
      <small>
        from {check.server}
        {check.at ? " · " + new Date(check.at).toLocaleString() : ""}
        {check.message && check.state !== "uninitialized"
          ? " · " + check.message
          : ""}
      </small>
    </>
  );
}

// agentServers are the servers policies (and tests) run on.
export const agentServers = (environments: Environment[]) =>
  environments.filter(
    (e) => e.kind === "docker" && e.endpoint.startsWith("agent://"),
  );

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
    label: "Directory on the Server",
    fields: [
      {
        key: "path",
        label: "Directory",
        hint: "An absolute path on the policy's Server, mounted into the agent's container.",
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
  servers,
  onClose,
  onSaved,
}: {
  repository: Repository | null;
  servers: Environment[];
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
    [enabled, setEnabled] = useState(repository?.enabled ?? true),
    [immutability, setImmutability] = useState(repository?.immutability ?? ""),
    [passwordSecret, setPasswordSecret] = useState(
      repository?.passwordSecret ?? "",
    ),
    [shared, setShared] = useState<Record<string, string>>(
      repository?.sharedEnv ?? {},
    ),
    [values, setValues] = useState<string[]>([]),
    [server, setServer] = useState(servers[0]?.id ?? ""),
    [tested, setTested] = useState<Check | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  // Shared values belong to Shared configuration, which a standalone app
  // such as WeRecoverIt leaves out: there a repository keeps the shared
  // values it already uses and takes no new ones (docs/EDITIONS.md).
  const edition = useEdition();
  useEffect(() => {
    if (!serves(edition, "stacks")) {
      setValues([
        ...new Set(
          [
            repository?.passwordSecret ?? "",
            ...Object.values(repository?.sharedEnv ?? {}),
          ].filter(Boolean),
        ),
      ]);
      return;
    }
    void api<{ name: string }[]>("/stack-values")
      .then((v) => setValues(v.map((x) => x.name)))
      .catch(() => {});
  }, [edition]);
  // An append-only REST server refuses deletions whatever is chosen.
  const appendOnlyServer = kind === "rest" && config.appendOnly === true;
  const body = () => ({
    name,
    kind,
    config: kind === "restic" ? {} : config,
    url: kind === "restic" ? url : "",
    password: passwordSecret ? "" : password,
    passwordSecret,
    sharedEnv: shared,
    env: Object.fromEntries(
      Object.entries({ ...envOf(rows), ...secrets }).filter(
        ([k]) => !shared[k],
      ),
    ),
    enabled,
    immutability: appendOnlyServer ? "" : immutability,
    version: repository?.version ?? 0,
  });
  // source picks where a credential comes from: typed here, or a shared value.
  const source = (key: string, label: string) => (
    <select
      aria-label={label + " from"}
      value={shared[key] ?? ""}
      onChange={(e) => {
        const next = { ...shared };
        if (e.target.value) next[key] = e.target.value;
        else delete next[key];
        setShared(next);
      }}
    >
      <option value="">Typed here</option>
      {values.map((v) => (
        <option key={v} value={v}>
          Shared value {v}
        </option>
      ))}
    </select>
  );
  async function test() {
    setBusy(true);
    setTested(null);
    try {
      setTested(
        await api<Check>("/backup-repositories/test", "POST", {
          environmentId: server,
          id: repository?.id ?? "",
          repository: body(),
        }),
      );
      setError("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      if (repository)
        await api(`/backup-repositories/${repository.id}`, "PUT", body());
      else await api("/backup-repositories", "POST", body());
      onSaved();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={repository ? "Edit " + repository.name : "Add Repository"}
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
            hint="Where restic keeps the backups: an absolute path on the policy's Server (mounted into the agent's container), or s3:, sftp:, rest:, rclone:, b2:, azure:, gs: or swift: followed by its address. It is created by the first backup."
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
                  id: "credential-" + key,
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
                  <div className="field" key={key}>
                    <label htmlFor={"credential-" + key}>{label}</label>
                    <div className="credential">
                      {source(key, label)}
                      {!shared[key] &&
                        (multiline ? (
                          <textarea className="mono" rows={4} {...props} />
                        ) : (
                          <input type="password" {...props} />
                        ))}
                    </div>
                  </div>
                );
              })}
          </div>
        )}
        <div className="field">
          <label htmlFor="repository-password">Password</label>
          <div className="credential">
            <select
              aria-label="Password from"
              value={passwordSecret}
              onChange={(e) => setPasswordSecret(e.target.value)}
            >
              <option value="">Typed here</option>
              {values.map((v) => (
                <option key={v} value={v}>
                  Shared value {v}
                </option>
              ))}
            </select>
            {!passwordSecret && (
              <input
                id="repository-password"
                type="password"
                autoComplete="new-password"
                value={password}
                placeholder={
                  repository?.hasPassword ? "Saved · leave empty to keep" : ""
                }
                onChange={(e) => setPassword(e.target.value)}
                required={!repository?.hasPassword}
              />
            )}
          </div>
          <small>
            restic encrypts the repository with it on the server. Keep a copy
            elsewhere: restoring needs it, also without {edition.product}.
          </small>
        </div>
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
        <Field
          label="Deletions"
          hint={`Describes the storage; it does not configure it. ${edition.product} never forgets or prunes snapshots in storage that refuses deletions.`}
        >
          <select
            value={appendOnlyServer ? "append-only" : immutability}
            disabled={appendOnlyServer}
            onChange={(e) => setImmutability(e.target.value)}
          >
            <option value="">Allowed: retention forgets and prunes</option>
            <option value="append-only">
              Append-only: the storage refuses deletions
            </option>
            <option value="object-lock">
              Object lock (WORM): objects are kept for the bucket's retention
            </option>
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />
          Enabled: policies save to it (disabled repositories are left out of
          their runs)
        </label>
        {servers.length > 0 && (
          <div className="field" role="group" aria-label="Test the repository">
            <label htmlFor="repository-test-from">Test from</label>
            <div className="credential">
              <select
                id="repository-test-from"
                aria-describedby="repository-test-from-hint"
                value={server}
                onChange={(e) => setServer(e.target.value)}
              >
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
              <button type="button" disabled={busy} onClick={test}>
                <PlugZap size={16} />
                Test Connection
              </button>
              {tested && <CheckBadge check={tested} />}
            </div>
            <small id="repository-test-from-hint">
              Opens the repository from this Server without changing it.
            </small>
          </div>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Repository
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Repositories lists the restic repositories policies save to.
export default function Repositories({
  environments,
}: {
  environments: Environment[];
}) {
  const [items, setItems] = useState<Repository[] | null>(null),
    [editing, setEditing] = useState<Repository | null | undefined>(undefined),
    [remove, setRemove] = useState<Repository | null>(null),
    [testing, setTesting] = useState<Repository | null>(null),
    [importing, setImporting] = useState<Repository | null>(null),
    [measuring, setMeasuring] = useState<{
      repository: Repository;
      action: Maintenance;
    } | null>(null),
    [notice, setNotice] = useState(""),
    [restoring, setRestoring] = useState<Repository | null>(null),
    [scheduling, setScheduling] = useState<Repository | null>(null),
    [keying, setKeying] = useState<Repository | null>(null),
    [replicating, setReplicating] = useState<Repository | null>(null),
    [job, setJob] = useState(""),
    [error, setError] = useState("");
  const servers = agentServers(environments);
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
  useLive(["api:/backup-repositories"], load);
  return (
    <>
      <div className="toolbar">
        <span className="muted">
          Encrypted restic repositories. Several policies can share one.
        </span>
        <button
          disabled={!items?.length}
          title="Make the snapshot catalog match every enabled repository"
          onClick={async () => {
            try {
              const res = await api<{
                queued: string[];
                skipped: { name: string; reason: string }[];
              }>("/backup-repositories/sync", "POST");
              setNotice(
                [
                  res.queued.length
                    ? "Synchronizing " + res.queued.join(", ") + "."
                    : "Nothing to synchronize.",
                  ...res.skipped.map((s) => s.name + ": " + s.reason),
                ].join(" "),
              );
              void load();
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          <RefreshCw size={16} />
          Sync All
        </button>
        <button className="primary" onClick={() => setEditing(null)}>
          <Plus size={17} />
          Add Repository
        </button>
      </div>
      <ErrorBox error={error} />
      {notice && (
        <p className="notice" role="status">
          {notice}
        </p>
      )}
      {items?.length === 0 && (
        <Empty
          title="No Repositories Yet"
          action={
            <button type="button" onClick={() => setEditing(null)}>
              Add Repository
            </button>
          }
        >
          Add a repository for backup policies to save to: a directory on the
          Server, S3-compatible storage, SFTP, a REST server or rclone.
        </Empty>
      )}
      {items && items.length > 0 && (
        <TableWrap>
          <table aria-label="Repositories">
            <thead>
              <tr>
                <th>NAME</th>
                <th>REPOSITORY</th>
                <th>POLICIES</th>
                <th>SNAPSHOTS</th>
                <th>CREDENTIALS</th>
                <th>STORED</th>
                <th>STATUS</th>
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
                    {r.snapshots}
                    {r.importedAt && (
                      <small>
                        imported by {r.importedBy}{" "}
                        {new Date(r.importedAt).toLocaleDateString()}
                      </small>
                    )}
                    {r.syncError ? (
                      <small className="error-text">
                        Not synchronized: {r.syncError}
                      </small>
                    ) : (
                      r.syncedAt && (
                        <small>
                          synchronized {new Date(r.syncedAt).toLocaleString()}
                        </small>
                      )
                    )}
                  </td>
                  <td>
                    <Badge tone={r.hasPassword ? "good" : "warn"}>
                      {r.hasPassword ? "Password set" : "No password"}
                    </Badge>
                    {r.envKeys.length > 0 && (
                      <small className="mono">{r.envKeys.join(", ")}</small>
                    )}
                  </td>
                  <td>
                    {r.size ? (
                      <>
                        {size(r.size.bytes)}
                        <small>
                          measured {new Date(r.size.at).toLocaleString()} from{" "}
                          {r.size.server}
                        </small>
                      </>
                    ) : (
                      <small className="muted">Not measured</small>
                    )}
                  </td>
                  <td>
                    {r.active && (
                      <button
                        className="text-button"
                        onClick={() => setJob(r.active!.id)}
                      >
                        <Badge tone="warn">
                          {r.active.label} · {r.active.state}
                        </Badge>
                      </button>
                    )}
                    {r.queue.length > 0 && (
                      <small>
                        Waiting:{" "}
                        {r.queue.map((q, i) => (
                          <span key={q.id}>
                            {i > 0 && ", "}
                            <button
                              className="text-button"
                              title={q.reason ?? q.state}
                              onClick={() => setJob(q.id)}
                            >
                              {q.label}
                            </button>
                          </span>
                        ))}
                      </small>
                    )}
                    {!r.enabled && <Badge tone="neutral">Disabled</Badge>}
                    {r.immutability && (
                      <Badge tone="info">
                        {r.immutability === "object-lock"
                          ? "Object lock"
                          : "Append-only"}
                      </Badge>
                    )}
                    {r.check ? (
                      <CheckBadge check={r.check} />
                    ) : (
                      r.enabled && <small className="muted">Not tested</small>
                    )}
                    <VerifyResult repository={r} />
                  </td>
                  <td>
                    <div className="button-row">
                      <button
                        className="icon-button"
                        aria-label={"Measure " + r.name}
                        title="Measure the stored size"
                        disabled={servers.length === 0 || !!r.active}
                        onClick={() =>
                          setMeasuring({ repository: r, action: "measure" })
                        }
                      >
                        <Ruler size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Sync catalog of " + r.name}
                        title="Make the snapshot catalog match the repository"
                        disabled={servers.length === 0}
                        onClick={() =>
                          setMeasuring({ repository: r, action: "sync" })
                        }
                      >
                        <RefreshCw size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Check integrity of " + r.name}
                        title="Check the repository's integrity"
                        disabled={servers.length === 0 || !!r.active}
                        onClick={() =>
                          setMeasuring({ repository: r, action: "verify" })
                        }
                      >
                        <ShieldCheck size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Check schedule of " + r.name}
                        title="Check the integrity on a schedule"
                        disabled={servers.length === 0}
                        onClick={() => setScheduling(r)}
                      >
                        <CalendarClock size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Restore from " + r.name}
                        title="Restore a snapshot"
                        disabled={servers.length === 0 || !!r.active}
                        onClick={() => setRestoring(r)}
                      >
                        <RotateCcw size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Keys of " + r.name}
                        title="Rotate, revoke or reveal the repository's key"
                        disabled={servers.length === 0}
                        onClick={() => setKeying(r)}
                      >
                        <KeyRound size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Replication into " + r.name}
                        title="Copy another repository's snapshots into this one"
                        disabled={
                          servers.length === 0 || (items?.length ?? 0) < 2
                        }
                        onClick={() => setReplicating(r)}
                      >
                        <Copy size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Import history of " + r.name}
                        title="Import its snapshots into the catalog"
                        disabled={servers.length === 0}
                        onClick={() => setImporting(r)}
                      >
                        <History size={16} />
                      </button>
                      <button
                        className="icon-button"
                        aria-label={"Test " + r.name}
                        title="Test the connection"
                        disabled={servers.length === 0}
                        onClick={() => setTesting(r)}
                      >
                        <PlugZap size={16} />
                      </button>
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
        </TableWrap>
      )}
      <QueueSettings />
      <Bandwidth />
      {editing !== undefined && (
        <Editor
          repository={editing}
          servers={servers}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined);
            void load();
          }}
        />
      )}
      {measuring && (
        <MeasureDialog
          repository={measuring.repository}
          action={measuring.action}
          servers={servers}
          onClose={() => setMeasuring(null)}
          onQueued={(id) => {
            setMeasuring(null);
            setJob(id);
            void load();
          }}
        />
      )}
      {replicating && (
        <ReplicationDialog
          repository={replicating}
          repositories={items ?? []}
          servers={servers}
          onClose={() => {
            setReplicating(null);
            void load();
          }}
          onQueued={(id) => {
            setReplicating(null);
            setJob(id);
          }}
        />
      )}
      {keying && (
        <KeysDialog
          repository={keying}
          servers={servers}
          onClose={() => {
            setKeying(null);
            void load();
          }}
        />
      )}
      {scheduling && (
        <CheckScheduleDialog
          repository={scheduling}
          servers={servers}
          onClose={() => setScheduling(null)}
          onSaved={() => {
            setScheduling(null);
            void load();
          }}
        />
      )}
      {restoring && (
        <RestoreDialog
          repository={restoring}
          servers={servers}
          onClose={() => setRestoring(null)}
          onQueued={(id) => {
            setRestoring(null);
            setJob(id);
            void load();
          }}
        />
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
      {importing && (
        <ImportDialog
          repository={importing}
          servers={servers}
          onClose={() => {
            setImporting(null);
            void load();
          }}
        />
      )}
      {testing && (
        <TestDialog
          repository={testing}
          servers={servers}
          onClose={() => {
            setTesting(null);
            void load();
          }}
        />
      )}
      {remove && (
        <Modal title="Delete Repository?" onClose={() => setRemove(null)}>
          <p>
            <strong>{remove.name}</strong> is removed from{" "}
            {currentEdition().product}. Its backups stay where they are and can
            still be restored with restic and the repository password.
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
              Delete Repository
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}

// TestDialog tests a saved repository from a server.
function TestDialog({
  repository,
  servers,
  onClose,
}: {
  repository: Repository;
  servers: Environment[];
  onClose: () => void;
}) {
  const [server, setServer] = useState(servers[0]?.id ?? ""),
    [result, setResult] = useState<Check | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function test() {
    setBusy(true);
    setResult(null);
    try {
      setResult(
        await api<Check>("/backup-repositories/test", "POST", {
          environmentId: server,
          id: repository.id,
        }),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={"Test " + repository.name} onClose={onClose}>
      <ErrorBox error={error} />
      <p className="muted">
        Opens the repository from a Server with its password, without changing
        anything. An empty repository is created by the first backup.
      </p>
      <Field label="From">
        <select value={server} onChange={(e) => setServer(e.target.value)}>
          {servers.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
      </Field>
      {result && (
        <p role="status">
          <CheckBadge check={result} />
        </p>
      )}
      <div className="form-actions">
        <button onClick={onClose}>Close</button>
        <button className="primary" disabled={busy || !server} onClick={test}>
          <PlugZap size={16} />
          {busy ? "Testing…" : "Test Connection"}
        </button>
      </div>
    </Modal>
  );
}

type ImportResult = {
  snapshots: number;
  added: number;
  hosts: string[];
  policies: string[];
};

// ImportDialog reads a repository's existing snapshots into the catalog,
// from any server that can reach it.
function ImportDialog({
  repository,
  servers,
  onClose,
}: {
  repository: Repository;
  servers: Environment[];
  onClose: () => void;
}) {
  const [server, setServer] = useState(servers[0]?.id ?? ""),
    [result, setResult] = useState<ImportResult | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function run() {
    setBusy(true);
    try {
      setResult(
        await api<ImportResult>(
          `/backup-repositories/${repository.id}/import`,
          "POST",
          { environmentId: server },
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={"Import the history of " + repository.name} onClose={onClose}>
      <ErrorBox error={error} />
      <p className="muted">
        Lists the repository's snapshots from a Server that can reach it, and
        adds them to the catalog as imported, whatever made them. Nothing in the
        repository changes; its policy and its original Server are not needed.
      </p>
      <Field label="From">
        <select value={server} onChange={(e) => setServer(e.target.value)}>
          {servers.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
      </Field>
      {result && (
        <p role="status">
          {result.snapshots} snapshots, {result.added} new
          {result.hosts.length > 0 && " · from " + result.hosts.join(", ")}
        </p>
      )}
      <div className="form-actions">
        <button onClick={onClose}>Close</button>
        <button className="primary" disabled={busy || !server} onClick={run}>
          <History size={16} />
          {busy ? "Importing…" : "Import Snapshots"}
        </button>
      </div>
    </Modal>
  );
}

type Maintenance = "measure" | "verify" | "sync";
const maintenance: Record<
  Maintenance,
  { title: string; about: string; button: string }
> = {
  measure: {
    title: "Measure ",
    about:
      "Reads what the repository stores, after deduplication and compression, from a Server that can reach it.",
    button: "Measure",
  },
  verify: {
    title: "Check Integrity of ",
    about:
      "Checks the repository's structure and metadata (restic check) from a Server that can reach it, without reading every file's data.",
    button: "Check",
  },
  sync: {
    title: "Sync Catalog of ",
    about:
      "Lists the repository's snapshots from a Server that can reach it: snapshots made elsewhere are added to the catalog, and records of snapshots no longer there are removed. Nothing in the repository changes.",
    button: "Sync",
  },
};

// MeasureDialog queues maintenance of a repository from a server:
// measuring it, checking its integrity or synchronizing its catalog.
function MeasureDialog({
  repository,
  action,
  servers,
  onClose,
  onQueued,
}: {
  repository: Repository;
  action: Maintenance;
  servers: Environment[];
  onClose: () => void;
  onQueued: (job: string) => void;
}) {
  const [server, setServer] = useState(servers[0]?.id ?? ""),
    [mode, setMode] = useState("metadata"),
    [sample, setSample] = useState(10),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function run() {
    setBusy(true);
    try {
      const j = await api<{ id: string }>(
        `/backup-repositories/${repository.id}/${action}`,
        "POST",
        action === "verify"
          ? { environmentId: server, mode, sample }
          : { environmentId: server },
      );
      onQueued(j.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={maintenance[action].title + repository.name}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      <p className="muted">
        {maintenance[action].about} It runs as maintenance of the repository,
        one at a time.
      </p>
      <Field label="From">
        <select value={server} onChange={(e) => setServer(e.target.value)}>
          {servers.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name}
            </option>
          ))}
        </select>
      </Field>
      {action === "verify" && (
        <CheckMode
          mode={mode}
          sample={sample}
          onMode={setMode}
          onSample={setSample}
        />
      )}
      <div className="form-actions">
        <button onClick={onClose}>Cancel</button>
        <button className="primary" disabled={busy || !server} onClick={run}>
          {action === "measure" ? (
            <Ruler size={16} />
          ) : action === "verify" ? (
            <ShieldCheck size={16} />
          ) : (
            <RefreshCw size={16} />
          )}
          {maintenance[action].button}
        </button>
      </div>
    </Modal>
  );
}

// RestoreDialog queues restoring a snapshot into an empty directory on a
// server.
export function RestoreDialog({
  repository,
  servers,
  snapshot: initial,
  host,
  paths,
  path: initialPath,
  onClose,
  onQueued,
}: {
  repository: { id: string; name: string };
  servers: Environment[];
  // snapshot, host and paths come from a catalog snapshot: its ID, the
  // server that made it and its paths.
  snapshot?: string;
  host?: string;
  paths?: string[];
  // path is the directory in the snapshot to restore, to start with.
  path?: string;
  onClose: () => void;
  onQueued: (job: string) => void;
}) {
  const origin = servers.find((s) => s.name === host);
  const [server, setServer] = useState(origin?.id ?? servers[0]?.id ?? ""),
    [snapshot, setSnapshot] = useState(initial ?? "latest"),
    [path, setPath] = useState(initialPath ?? ""),
    [target, setTarget] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function run(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const j = await api<{ id: string }>(
        `/backup-repositories/${repository.id}/restore`,
        "POST",
        { environmentId: server, snapshot, path, target },
      );
      onQueued(j.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Restore from " + repository.name} onClose={onClose}>
      {paths && paths.length > 0 && (
        <datalist id="snapshot-paths">
          {paths.map((p) => (
            <option key={p} value={p} />
          ))}
        </datalist>
      )}
      <form onSubmit={run}>
        <ErrorBox error={error} />
        <p className="muted">
          Restores into an empty or new directory on the Server, never over
          existing files. The Server's agent must be allowed to write there.
        </p>
        <Field label="Server">
          <select value={server} onChange={(e) => setServer(e.target.value)}>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        {host && !origin && (
          <p className="notice" role="note">
            {host}, which made this snapshot, is not a Server here any more.
            Restore it through another Server that can reach {repository.name}.
          </p>
        )}
        <Field label="Snapshot" hint="Its ID, or latest.">
          <input
            className="mono"
            value={snapshot}
            onChange={(e) => setSnapshot(e.target.value)}
            required
          />
        </Field>
        <Field
          label="Directory in the snapshot"
          hint="Restore only this directory's contents, such as /srv/app. Empty: the whole snapshot, under its full paths."
        >
          <input
            className="mono"
            value={path}
            list={paths?.length ? "snapshot-paths" : undefined}
            onChange={(e) => setPath(e.target.value)}
          />
        </Field>
        <Field
          label="Restore into"
          hint="An absolute directory on the Server, empty or new, such as /srv/restore."
        >
          <input
            className="mono"
            value={target}
            onChange={(e) => setTarget(e.target.value)}
            required
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || !server || !target}
            type="submit"
          >
            <RotateCcw size={16} />
            Restore
          </button>
        </div>
      </form>
    </Modal>
  );
}

type QueueSettingsData = {
  deadlineSeconds: number;
  syncHours: number;
  syncError: string;
  version: number;
};

// QueueSettings sets how long work waits for a busy repository, and how
// often catalogs are synchronized.
function QueueSettings() {
  const [settings, setSettings] = useState<QueueSettingsData | null>(null),
    [minutes, setMinutes] = useState(""),
    [hours, setHours] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  function show(s: QueueSettingsData) {
    setSettings(s);
    setMinutes(String(Math.round(s.deadlineSeconds / 60)));
    setHours(String(s.syncHours));
  }
  async function load() {
    try {
      show(await api<QueueSettingsData>("/backup-repositories/settings"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  // A change saved elsewhere reloads, unless it would replace unsaved input.
  const live = useLive(["api:/backup-repositories/settings"], load, {
    dirty: () =>
      !!settings &&
      (minutes !== String(Math.round(settings.deadlineSeconds / 60)) ||
        hours !== String(settings.syncHours)),
  });
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!settings) return;
    try {
      const saved = await api<QueueSettingsData>(
        "/backup-repositories/settings",
        "PUT",
        {
          deadlineSeconds: Math.round(Number(minutes) * 60),
          syncHours: Number(hours),
          version: settings.version,
        },
      );
      show(saved);
      setError("");
      setNotice("Saved. Work already waiting keeps its deadline.");
      // Nothing is unsaved now: clear any "Updated elsewhere" offer.
      void live.reload();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section className="panel" aria-label="Queue and catalog sync">
      <h3>Queue and Catalog Sync</h3>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      {!settings && <ErrorBox error={error} />}
      {settings && (
        <form aria-label="Repository queue" onSubmit={save}>
          <ErrorBox error={error} />
          {settings.syncError && (
            <p className="error-text">{settings.syncError}</p>
          )}
          {notice && <p role="status">{notice}</p>}
          <div className="form-grid">
            <Field
              label="Wait for a busy repository (minutes)"
              hint="Backups, retention, checks, measurements and restores of one repository run one at a time. Work waiting longer than this fails, and says what held the repository."
            >
              <input
                type="number"
                min={1}
                max={10080}
                value={minutes}
                onChange={(e) => setMinutes(e.target.value)}
                required
              />
            </Field>
            <Field
              label="Sync catalogs every (hours)"
              hint="Synchronizes the catalog of every enabled repository, from a Server of a policy using it, as you. 0: only after backups and when asked."
            >
              <input
                type="number"
                min={0}
                max={168}
                value={hours}
                onChange={(e) => setHours(e.target.value)}
                required
              />
            </Field>
          </div>
          <div className="form-actions">
            <button className="primary" type="submit">
              Save
            </button>
          </div>
        </form>
      )}
    </section>
  );
}

// CheckMode chooses how deeply an integrity check reads the repository.
function CheckMode({
  mode,
  sample,
  onMode,
  onSample,
}: {
  mode: string;
  sample: number;
  onMode: (m: string) => void;
  onSample: (n: number) => void;
}) {
  return (
    <>
      <Field
        label="Check"
        hint="Reading data finds damaged files the structure check cannot, and takes longer: it downloads what it reads."
      >
        <select value={mode} onChange={(e) => onMode(e.target.value)}>
          <option value="metadata">Structure and metadata only</option>
          <option value="sampled">Also read a sample of the data</option>
          <option value="full">Also read all of the data</option>
        </select>
      </Field>
      {mode === "sampled" && (
        <Field label="Sample (%)">
          <input
            type="number"
            min={1}
            max={100}
            value={sample}
            onChange={(e) => onSample(Number(e.target.value))}
          />
        </Field>
      )}
    </>
  );
}

// VerifyResult shows a repository's last integrity check and its check
// schedule; a damaged repository's packs and repair steps open below it.
function VerifyResult({ repository: r }: { repository: Repository }) {
  const v = r.verify;
  return (
    <>
      {v &&
        (v.status === "ok" ? (
          <small>
            <Badge tone="good">Intact</Badge> {v.mode} checked{" "}
            {new Date(v.at).toLocaleString()}
          </small>
        ) : (
          <details className="verify-result">
            <summary>
              <Badge tone={v.status === "damaged" ? "bad" : "warn"}>
                {v.status === "damaged" ? "Damaged" : "Check failed"}
              </Badge>{" "}
              <small>
                {v.mode} checked {new Date(v.at).toLocaleString()} from{" "}
                {v.server}
              </small>
            </summary>
            {v.message && <p>{v.message}</p>}
            {v.packs.length > 0 && (
              <p>
                Affected packs:{" "}
                <span className="mono">{v.packs.join(", ")}</span>
              </p>
            )}
            <ol aria-label={"Repair steps for " + r.name}>
              {v.guidance.map((g) => (
                <li key={g}>{g}</li>
              ))}
            </ol>
          </details>
        ))}
      {r.verifySchedule && (
        <small>
          Checked on schedule{" "}
          <span className="mono">{r.verifySchedule.schedule}</span>
          {r.verifySchedule.nextRun &&
            ", next " + new Date(r.verifySchedule.nextRun).toLocaleString()}
        </small>
      )}
    </>
  );
}

// CheckScheduleDialog sets when a repository's integrity is checked, how
// deeply and from which server; it runs as a managed Procedure and Schedule.
function CheckScheduleDialog({
  repository,
  servers,
  onClose,
  onSaved,
}: {
  repository: Repository;
  servers: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const current = repository.verifySchedule;
  const [schedule, setSchedule] = useState(current?.schedule ?? "0 4 * * 0"),
    [timezone, setTimezone] = useState(
      current?.timezone ??
        Intl.DateTimeFormat().resolvedOptions().timeZone ??
        "UTC",
    ),
    [mode, setMode] = useState(current?.mode ?? "sampled"),
    [sample, setSample] = useState(current?.sample || 10),
    [server, setServer] = useState(
      current?.environmentId || servers[0]?.id || "",
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(off: boolean) {
    setBusy(true);
    try {
      await api(
        `/backup-repositories/${repository.id}/verify-schedule`,
        "PUT",
        off
          ? { schedule: "" }
          : { schedule, timezone, mode, sample, environmentId: server },
      );
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Check schedule of " + repository.name} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save(false);
        }}
      >
        <ErrorBox error={error} />
        <p className="muted">
          Checks the repository's integrity on a schedule of its own, separate
          from the policies that save to it. It runs as the Procedure
          "Repository check: {repository.name}" and its Schedule.
        </p>
        <Field
          label="Cron schedule"
          hint="Five fields: minute hour day month weekday, such as 0 4 * * 0 for Sundays at 04:00."
        >
          <input
            className="mono"
            value={schedule}
            onChange={(e) => setSchedule(e.target.value)}
            required
          />
        </Field>
        <Field label="Timezone">
          <input
            value={timezone}
            onChange={(e) => setTimezone(e.target.value)}
          />
        </Field>
        <CheckMode
          mode={mode}
          sample={sample}
          onMode={setMode}
          onSample={setSample}
        />
        <Field label="From">
          <select value={server} onChange={(e) => setServer(e.target.value)}>
            {servers.map((sv) => (
              <option key={sv.id} value={sv.id}>
                {sv.name}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          {current && (
            <button
              type="button"
              disabled={busy}
              onClick={() => void save(true)}
            >
              Turn Off
            </button>
          )}
          <button className="primary" type="submit" disabled={busy || !server}>
            <CalendarClock size={16} />
            Save Schedule
          </button>
        </div>
      </form>
    </Modal>
  );
}
