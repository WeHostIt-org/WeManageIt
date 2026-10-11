import { useEffect, useState, type FormEvent } from "react";
import { Plus, Save, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, SectionTitle } from "../../components/ui";
import type { Ecosystem } from "./DependenciesTab";

type Registry = {
  url: string;
  credential?: string;
  scope?: string;
  exclusive?: boolean;
};
type S3 = {
  endpoint: string;
  region?: string;
  bucket: string;
  prefix?: string;
  accessKey: string;
  secretKey: string;
  pathStyle?: boolean;
};
type Settings = {
  registries: Record<string, Registry>;
  cache: { retentionDays: number; s3?: S3 | null };
  ecosystems: Ecosystem[];
};
type DependencySet = {
  id?: string;
  workspaceId?: string;
  name: string;
  ecosystem: string;
  content: string;
  default: boolean;
  updatedAt?: string;
  updatedBy?: string;
};
type Cache = {
  environmentId: string;
  environment: string;
  key: string;
  volume: string;
  installer: string;
  image: string;
  packages: number;
  fromS3: boolean;
  usedAt: string;
};

const emptyS3: S3 = {
  endpoint: "",
  bucket: "",
  accessKey: "",
  secretKey: "",
  pathStyle: true,
};

// DependencySettings manages what Actions install: the workspace's
// dependency sets, private registries, and the dependency cache.
export default function DependencySettings({
  workspace,
}: {
  workspace?: string;
}) {
  const [settings, setSettings] = useState<Settings | null>(null),
    [sets, setSets] = useState<DependencySet[]>([]),
    [editing, setEditing] = useState<DependencySet | null>(null),
    [caches, setCaches] = useState<Cache[]>([]),
    [secrets, setSecrets] = useState<string[]>([]),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const query = workspace ? "?workspace=" + workspace : "";
  async function load() {
    try {
      const [s, list, c, values] = await Promise.all([
        api<Settings>("/action-dependencies/settings"),
        api<DependencySet[]>("/action-dependency-sets" + query),
        api<Cache[]>("/action-dependencies/caches"),
        api<{ name: string }[]>("/stack-values"),
      ]);
      setSettings(s);
      setSets(list);
      setCaches(c);
      setSecrets(values.map((v) => v.name));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setEditing(null);
    void load();
  }, [workspace]);
  async function act(work: () => Promise<unknown>, done: string) {
    try {
      await work();
      setNotice(done);
      setError("");
      await load();
    } catch (e) {
      setNotice("");
      setError(message(e));
    }
  }
  function saveSet(e: FormEvent) {
    e.preventDefault();
    if (!editing) return;
    void act(async () => {
      await api(
        "/action-dependency-sets" + (editing.id ? "/" + editing.id : ""),
        editing.id ? "PUT" : "POST",
        { ...editing, workspaceId: workspace },
      );
      setEditing(null);
    }, `Saved the dependency set ${editing.name}.`);
  }
  function saveSettings(e: FormEvent) {
    e.preventDefault();
    if (!settings) return;
    const s3 = settings.cache.s3;
    void act(
      () =>
        api("/action-dependencies/settings", "PUT", {
          registries: settings.registries,
          cache: {
            retentionDays: settings.cache.retentionDays,
            s3: s3 && (s3.endpoint || s3.bucket) ? s3 : null,
          },
        }),
      "Dependency settings saved.",
    );
  }
  const registry = (id: string) => settings?.registries[id] ?? { url: "" };
  const setRegistry = (id: string, patch: Partial<Registry>) =>
    settings &&
    setSettings({
      ...settings,
      registries: {
        ...settings.registries,
        [id]: { ...registry(id), ...patch },
      },
    });
  const s3 = settings?.cache.s3 ?? emptyS3;
  const setS3 = (patch: Partial<S3>) =>
    settings &&
    setSettings({
      ...settings,
      cache: { ...settings.cache, s3: { ...s3, ...patch } },
    });
  const ecosystems = settings?.ecosystems ?? [];
  const label = (id: string) =>
    ecosystems.find((e) => e.id === id)?.label ?? id;
  const secretSelect = (
    value: string | undefined,
    onChange: (v: string) => void,
    aria: string,
    none = "None",
  ) => (
    <select
      aria-label={aria}
      value={value ?? ""}
      onChange={(e) => onChange(e.target.value)}
    >
      <option value="">{none}</option>
      {secrets.map((s) => (
        <option key={s} value={s}>
          {s}
        </option>
      ))}
    </select>
  );
  return (
    <>
      <SectionTitle
        eyebrow="AUTOMATION"
        title="Dependencies"
        description="Packages Actions install: shared sets for this workspace, private registries and the dependency cache."
      />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <div className="dependency-settings">
        <section className="panel" aria-label="Dependency sets">
          <h3>Dependency sets</h3>
          <p className="muted small">
            A default set applies to every Action of its language in this
            workspace without a requirements block: its packages are installed
            and its versions pin the packages scripts import. Other sets are
            named from a requirements block with <code>@name</code>.
          </p>
          {sets.length === 0 ? (
            <p className="muted">No dependency sets in this workspace.</p>
          ) : (
            <ul className="dependency-sets">
              {sets.map((s) => (
                <li key={s.id}>
                  <button
                    type="button"
                    className="link-button"
                    onClick={() => setEditing(s)}
                  >
                    {s.name}
                  </button>{" "}
                  <span className="muted">{label(s.ecosystem)}</span>{" "}
                  {s.default && <Badge tone="good">default</Badge>}
                  <small className="muted">
                    {" "}
                    · {
                      s.content.split("\n").filter((l) => l.trim()).length
                    }{" "}
                    lines, {s.updatedBy}
                  </small>
                </li>
              ))}
            </ul>
          )}
          {editing ? (
            <form onSubmit={saveSet} aria-label="Dependency set">
              <div className="form-grid">
                <Field label="Set name">
                  <input
                    value={editing.name}
                    required
                    maxLength={64}
                    onChange={(e) =>
                      setEditing({ ...editing, name: e.target.value })
                    }
                  />
                </Field>
                <Field label="Ecosystem">
                  <select
                    value={editing.ecosystem}
                    onChange={(e) =>
                      setEditing({ ...editing, ecosystem: e.target.value })
                    }
                  >
                    {ecosystems.map((e) => (
                      <option key={e.id} value={e.id}>
                        {e.label}
                      </option>
                    ))}
                  </select>
                </Field>
              </div>
              <Field
                label="Packages"
                hint={`One per line, such as ${ecosystems.find((e) => e.id === editing.ecosystem)?.syntax ?? "name@version"}; # starts a comment.`}
              >
                <textarea
                  className="actions-arguments"
                  rows={8}
                  value={editing.content}
                  onChange={(e) =>
                    setEditing({ ...editing, content: e.target.value })
                  }
                />
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={editing.default}
                  onChange={(e) =>
                    setEditing({ ...editing, default: e.target.checked })
                  }
                />
                Default for this ecosystem in the workspace
              </label>
              <div className="form-actions">
                {editing.id && (
                  <button
                    type="button"
                    className="danger"
                    onClick={() =>
                      void act(async () => {
                        await api(
                          "/action-dependency-sets/" + editing.id,
                          "DELETE",
                        );
                        setEditing(null);
                      }, `Deleted the dependency set ${editing.name}.`)
                    }
                  >
                    <Trash2 size={16} />
                    Delete set
                  </button>
                )}
                <button type="button" onClick={() => setEditing(null)}>
                  Cancel
                </button>
                <button className="primary">
                  <Save size={16} />
                  Save set
                </button>
              </div>
            </form>
          ) : (
            <div className="form-actions">
              <button
                type="button"
                onClick={() =>
                  setEditing({
                    name: "",
                    ecosystem: ecosystems[0]?.id ?? "python",
                    content: "",
                    default: false,
                  })
                }
              >
                <Plus size={16} />
                New set
              </button>
            </div>
          )}
        </section>
        {settings && (
          <form
            className="panel"
            onSubmit={saveSettings}
            aria-label="Registries and cache"
          >
            <h3>Private registries</h3>
            <p className="muted small">
              For every workspace. Credentials come from a shared secret holding{" "}
              <code>user:password</code> or a token; they reach only the
              containers that resolve and install packages, never the Action.
            </p>
            <div className="table-wrap">
              <table aria-label="Private registries">
                <thead>
                  <tr>
                    <th>ECOSYSTEM</th>
                    <th>REGISTRY URL</th>
                    <th>CREDENTIAL</th>
                    <th>SCOPE</th>
                    <th>REPLACES PUBLIC</th>
                  </tr>
                </thead>
                <tbody>
                  {ecosystems.map((e) => (
                    <tr key={e.id}>
                      <td>{e.label}</td>
                      <td>
                        <input
                          aria-label={`${e.label} registry URL`}
                          placeholder="https://…"
                          value={registry(e.id).url}
                          onChange={(x) =>
                            setRegistry(e.id, { url: x.target.value })
                          }
                        />
                      </td>
                      <td>
                        {secretSelect(
                          registry(e.id).credential,
                          (v) => setRegistry(e.id, { credential: v }),
                          `${e.label} credential`,
                        )}
                      </td>
                      <td>
                        {e.id === "npm" || e.id === "go" ? (
                          <input
                            aria-label={`${e.label} scope`}
                            placeholder={
                              e.id === "npm" ? "@acme" : "git.example.com/*"
                            }
                            value={registry(e.id).scope ?? ""}
                            onChange={(x) =>
                              setRegistry(e.id, { scope: x.target.value })
                            }
                          />
                        ) : (
                          <span className="muted">—</span>
                        )}
                      </td>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`${e.label} registry replaces the public one`}
                          checked={!!registry(e.id).exclusive}
                          onChange={(x) =>
                            setRegistry(e.id, { exclusive: x.target.checked })
                          }
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <h3>Dependency cache</h3>
            <p className="muted small">
              Each server keeps installed packages in a cache volume per lock.
              With an S3 bucket, a server copies a cache there after installing,
              and other servers start from that copy.
            </p>
            <div className="form-grid">
              <Field
                label="Remove caches unused for (days)"
                hint="Checked whenever a server installs packages."
              >
                <input
                  type="number"
                  min={1}
                  max={3650}
                  value={settings.cache.retentionDays}
                  onChange={(e) =>
                    setSettings({
                      ...settings,
                      cache: {
                        ...settings.cache,
                        retentionDays: Number(e.target.value),
                      },
                    })
                  }
                />
              </Field>
              <Field label="S3 endpoint">
                <input
                  placeholder="https://s3.eu-west-1.amazonaws.com"
                  value={s3.endpoint}
                  onChange={(e) => setS3({ endpoint: e.target.value })}
                />
              </Field>
              <Field label="Bucket">
                <input
                  value={s3.bucket}
                  onChange={(e) => setS3({ bucket: e.target.value })}
                />
              </Field>
              <Field label="Region">
                <input
                  placeholder="us-east-1"
                  value={s3.region ?? ""}
                  onChange={(e) => setS3({ region: e.target.value })}
                />
              </Field>
              <Field label="Key prefix">
                <input
                  value={s3.prefix ?? ""}
                  onChange={(e) => setS3({ prefix: e.target.value })}
                />
              </Field>
              <Field label="Access key (shared secret)">
                {secretSelect(
                  s3.accessKey,
                  (v) => setS3({ accessKey: v }),
                  "S3 access key",
                  "Choose…",
                )}
              </Field>
              <Field label="Secret key (shared secret)">
                {secretSelect(
                  s3.secretKey,
                  (v) => setS3({ secretKey: v }),
                  "S3 secret key",
                  "Choose…",
                )}
              </Field>
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={!!s3.pathStyle}
                onChange={(e) => setS3({ pathStyle: e.target.checked })}
              />
              Path-style addressing (MinIO and most self-hosted services)
            </label>
            <div className="form-actions">
              <button className="primary">
                <Save size={16} />
                Save settings
              </button>
            </div>
          </form>
        )}
        <section className="panel" aria-label="Dependency caches">
          <h3>Caches on servers</h3>
          {caches.length === 0 ? (
            <p className="muted">No server has installed packages yet.</p>
          ) : (
            <div className="table-wrap">
              <table aria-label="Caches">
                <thead>
                  <tr>
                    <th>SERVER</th>
                    <th>INSTALLER</th>
                    <th>PACKAGES</th>
                    <th>LAST USED</th>
                    <th aria-label="Actions" />
                  </tr>
                </thead>
                <tbody>
                  {caches.map((c) => (
                    <tr key={c.environmentId + c.key}>
                      <td>{c.environment || c.environmentId}</td>
                      <td>
                        {c.installer} <small className="muted">{c.image}</small>{" "}
                        {c.fromS3 && <Badge>from S3</Badge>}
                      </td>
                      <td>{c.packages}</td>
                      <td>{new Date(c.usedAt).toLocaleString()}</td>
                      <td>
                        <button
                          type="button"
                          aria-label={`Remove ${c.volume}`}
                          onClick={() =>
                            void act(
                              () =>
                                api(
                                  `/action-dependencies/caches/${c.environmentId}/${c.key}`,
                                  "DELETE",
                                ),
                              `Removed ${c.volume}.`,
                            )
                          }
                        >
                          <Trash2 size={16} />
                          Remove
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>
    </>
  );
}
