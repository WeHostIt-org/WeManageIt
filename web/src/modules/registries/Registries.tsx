import { Button } from "../../components/Button";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Download, PlugZap, Plus, Save, Search, Trash2 } from "lucide-react";
import { api, apiFresh, message, type Environment } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { JobDialog } from "../jobs/Executions";
import { serves, useEdition } from "../../lib/edition";
import { HelpTip } from "../../components/HelpTip";
import SignInHosts from "./SignInHosts";
import { FindingsDialog, ScanBadge, type Scans } from "./Scans";

type Provider =
  | "dockerhub"
  | "ghcr"
  | "gitlab"
  | "quay"
  | "google"
  | "azure"
  | "ecr"
  | "custom";
type Registry = {
  id: string;
  name: string;
  provider: Provider;
  address: string;
  username: string;
  hasSecret: boolean;
  secretFile: string;
  hasCA: boolean;
  environmentIds: string[];
  groupIds: string[];
  version: number;
  updatedAt: string;
  updatedBy: string;
};
type Draft = {
  id?: string;
  version: number;
  name: string;
  provider: Provider;
  address: string;
  username: string;
  secret: string;
  secretFile: string;
  useFile: boolean;
  ca: string;
  hasCA: boolean;
  hasSecret: boolean;
  environmentIds: string[];
  groupIds: string[];
};

// Presets: fixed addresses, placeholders and what each provider calls its credentials.
const providers: Record<
  Provider,
  {
    label: string;
    address: string;
    fixed?: boolean;
    user: string;
    secret: string;
    username?: string;
  }
> = {
  dockerhub: {
    label: "Docker Hub",
    address: "docker.io",
    fixed: true,
    user: "Docker ID",
    secret: "Personal access token",
  },
  ghcr: {
    label: "GitHub Container Registry",
    address: "ghcr.io",
    fixed: true,
    user: "GitHub user name",
    secret: "Personal access token with read:packages",
  },
  gitlab: {
    label: "GitLab",
    address: "registry.gitlab.com",
    user: "User name or deploy token user",
    secret: "Access token or deploy token",
  },
  quay: {
    label: "Quay.io",
    address: "quay.io",
    fixed: true,
    user: "User or robot account",
    secret: "Password or robot token",
  },
  google: {
    label: "Google Artifact Registry",
    address: "europe-docker.pkg.dev",
    user: "User name",
    secret: "Service account JSON key",
    username: "_json_key",
  },
  azure: {
    label: "Azure Container Registry",
    address: "myregistry.azurecr.io",
    user: "Service principal ID or admin user",
    secret: "Password",
  },
  ecr: {
    label: "Amazon ECR",
    address: "123456789012.dkr.ecr.eu-west-1.amazonaws.com",
    user: "Access key ID",
    secret: "Secret access key",
  },
  custom: {
    label: "Other / self-hosted",
    address: "registry.example.com:5000",
    user: "User name",
    secret: "Password or token",
  },
};
const blank = (): Draft => ({
  version: 0,
  name: "",
  provider: "dockerhub",
  address: "docker.io",
  username: "",
  secret: "",
  secretFile: "",
  useFile: false,
  ca: "",
  hasCA: false,
  hasSecret: false,
  environmentIds: [],
  groupIds: [],
});

export default function Registries({
  environments,
}: {
  environments: Environment[];
}) {
  const [registries, setRegistries] = useState<Registry[]>([]),
    [draft, setDraft] = useState<Draft | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [remove, setRemove] = useState(false),
    [groups, setGroups] = useState<{ id: string; name: string }[]>([]);
  async function load() {
    try {
      setRegistries(await api<Registry[]>("/registries"));
    } catch (e) {
      setError(message(e));
    }
  }
  // Server groups belong to Fleets; editions without it (WeSecureIt) scope
  // registries to Servers only.
  const withGroups = serves(useEdition(), "fleets");
  useEffect(() => {
    if (!withGroups) return;
    api<{ id: string; name: string }[]>("/fleets/groups")
      .then(setGroups)
      .catch(() => setGroups([]));
  }, [withGroups]);
  useEffect(() => {
    void load();
  }, []);
  const selected = registries.find((r) => r.id === draft?.id);
  function open(r: Registry) {
    setDraft({
      id: r.id,
      version: r.version,
      name: r.name,
      provider: r.provider,
      address: r.address,
      username: r.username,
      secret: "",
      secretFile: r.secretFile,
      useFile: r.secretFile !== "",
      ca: "",
      hasCA: r.hasCA,
      hasSecret: r.hasSecret,
      environmentIds: r.environmentIds,
      groupIds: r.groupIds ?? [],
    });
    setError("");
    setNotice("");
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!draft) return;
    setBusy(true);
    setNotice("");
    try {
      const body: Record<string, unknown> = {
        name: draft.name,
        provider: draft.provider,
        address: draft.address,
        username: draft.username,
        secretFile: draft.useFile ? draft.secretFile : "",
        environmentIds: draft.environmentIds,
        groupIds: draft.groupIds,
        version: draft.version,
      };
      if (!draft.useFile && draft.secret) body.secret = draft.secret;
      if (draft.ca) body.ca = draft.ca;
      const saved = await api<Registry>(
        draft.id ? "/registries/" + draft.id : "/registries",
        draft.id ? "PUT" : "POST",
        body,
      );
      await load();
      open(saved);
      setNotice("Registry saved.");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function test() {
    if (!draft?.id) return;
    setBusy(true);
    setNotice("");
    setError("");
    try {
      const r = await api<{ message: string }>(
        "/registries/" + draft.id + "/test",
        "POST",
      );
      setNotice(r.message);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function destroy() {
    if (!selected) return;
    try {
      await api("/registries/" + selected.id, "DELETE", {
        version: selected.version,
      });
      setRemove(false);
      setDraft(null);
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  const preset = draft ? providers[draft.provider] : null;
  return (
    <section>
      <SectionTitle
        helpDoc="registries"
        eyebrow="IMAGES"
        title="Registries"
        description="Credentials for private registries, used automatically when containers and Stacks pull images. Browse repositories and pull tags to any environment."
        action={
          <button
            className="primary"
            onClick={() => {
              setDraft(blank());
              setError("");
              setNotice("");
            }}
          >
            <Plus size={18} />
            Add Registry
          </button>
        }
      />
      <ErrorBox error={error} />
      <div className="actions-layout">
        <aside className="actions-list" aria-label="Registries">
          {registries.length === 0 && (
            <p className="muted">No registries yet. Public images need none.</p>
          )}
          {registries.map((r) => (
            <button
              key={r.id}
              className={draft?.id === r.id ? "active" : ""}
              onClick={() => open(r)}
            >
              <strong>{r.name}</strong>
              <small>
                {providers[r.provider].label} · {r.address}
              </small>
              <Badge
                tone={
                  r.environmentIds.length || r.groupIds?.length
                    ? "warn"
                    : "good"
                }
              >
                {r.environmentIds.length || r.groupIds?.length
                  ? [
                      r.environmentIds.length &&
                        `${r.environmentIds.length} environment${r.environmentIds.length > 1 ? "s" : ""}`,
                      r.groupIds?.length &&
                        `${r.groupIds.length} group${r.groupIds.length > 1 ? "s" : ""}`,
                    ]
                      .filter(Boolean)
                      .join(" · ")
                  : "All environments"}
              </Badge>
            </button>
          ))}
        </aside>
        {!draft || !preset ? (
          <Empty
            title="Add a Registry"
            action={
              <button
                type="button"
                onClick={() => {
                  setDraft(blank());
                  setError("");
                  setNotice("");
                }}
              >
                Add Registry
              </button>
            }
          >
            Pulls of matching images use stored credentials automatically.
          </Empty>
        ) : (
          <div className="registry-panel">
            <form
              className="panel actions-editor"
              onSubmit={save}
              aria-label="Registry settings"
            >
              <div className="form-grid">
                <Field label="Provider">
                  <select
                    value={draft.provider}
                    onChange={(e) => {
                      const provider = e.target.value as Provider;
                      const p = providers[provider];
                      setDraft({
                        ...draft,
                        provider,
                        address: p.fixed ? p.address : "",
                        username:
                          p.username ??
                          (draft.username === "_json_key"
                            ? ""
                            : draft.username),
                      });
                    }}
                  >
                    {Object.entries(providers).map(([key, p]) => (
                      <option key={key} value={key}>
                        {p.label}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field label="Name">
                  <input
                    value={draft.name}
                    maxLength={80}
                    required
                    onChange={(e) =>
                      setDraft({ ...draft, name: e.target.value })
                    }
                  />
                </Field>
                <Field
                  helpDoc="registries"
                  label="Registry address"
                  hint="Host name and optional port, as it appears in image names."
                >
                  <input
                    value={draft.address}
                    required
                    disabled={preset.fixed}
                    placeholder={preset.address}
                    onChange={(e) =>
                      setDraft({ ...draft, address: e.target.value })
                    }
                  />
                </Field>
                <Field label={preset.user}>
                  <input
                    value={draft.username}
                    required
                    autoComplete="off"
                    onChange={(e) =>
                      setDraft({ ...draft, username: e.target.value })
                    }
                  />
                </Field>
              </div>
              <fieldset className="terminal-choice">
                <legend>{preset.secret}</legend>
                <label>
                  <input
                    type="radio"
                    checked={!draft.useFile}
                    onChange={() => setDraft({ ...draft, useFile: false })}
                  />
                  Store encrypted
                </label>
                <label>
                  <input
                    type="radio"
                    checked={draft.useFile}
                    onChange={() => setDraft({ ...draft, useFile: true })}
                  />
                  Read from a file on Core
                </label>
              </fieldset>
              {draft.useFile ? (
                <Field
                  helpDoc="registries"
                  label="Secret file"
                  hint="Absolute path on Core, such as a Docker secret."
                >
                  <input
                    value={draft.secretFile}
                    required
                    placeholder="/run/secrets/registry_token"
                    onChange={(e) =>
                      setDraft({ ...draft, secretFile: e.target.value })
                    }
                  />
                </Field>
              ) : (
                <Field
                  helpDoc="registries"
                  label="Password or token"
                  hint={
                    draft.hasSecret
                      ? "Stored. Leave empty to keep it."
                      : "Stored encrypted and never shown again."
                  }
                >
                  {draft.provider === "google" ? (
                    <textarea
                      className="actions-arguments"
                      rows={4}
                      value={draft.secret}
                      required={!draft.hasSecret}
                      onChange={(e) =>
                        setDraft({ ...draft, secret: e.target.value })
                      }
                    />
                  ) : (
                    <input
                      type="password"
                      value={draft.secret}
                      required={!draft.hasSecret}
                      autoComplete="new-password"
                      onChange={(e) =>
                        setDraft({ ...draft, secret: e.target.value })
                      }
                    />
                  )}
                </Field>
              )}
              <fieldset className="registry-scope">
                <legend>Use for</legend>
                {withGroups ? (
                  <HelpTip doc="registries" className="muted">
                    Leave all unchecked to use these credentials everywhere. An
                    environment match takes priority, then a group match.
                  </HelpTip>
                ) : (
                  <HelpTip doc="registries" className="muted">
                    Leave all unchecked to use these credentials everywhere. An
                    environment match takes priority.
                  </HelpTip>
                )}
                {groups.map((g) => (
                  <label key={g.id} className="check">
                    <input
                      type="checkbox"
                      checked={draft.groupIds.includes(g.id)}
                      onChange={(ev) =>
                        setDraft({
                          ...draft,
                          groupIds: ev.target.checked
                            ? [...draft.groupIds, g.id]
                            : draft.groupIds.filter((id) => id !== g.id),
                        })
                      }
                    />
                    {g.name} <span className="muted">(group)</span>
                  </label>
                ))}
                {environments.map((e) => (
                  <label key={e.id} className="check">
                    <input
                      type="checkbox"
                      checked={draft.environmentIds.includes(e.id)}
                      onChange={(ev) =>
                        setDraft({
                          ...draft,
                          environmentIds: ev.target.checked
                            ? [...draft.environmentIds, e.id]
                            : draft.environmentIds.filter((id) => id !== e.id),
                        })
                      }
                    />
                    {e.name}
                  </label>
                ))}
              </fieldset>
              {draft.provider === "custom" && (
                <Field
                  helpDoc="registries"
                  label="CA certificate (optional)"
                  hint={
                    draft.hasCA
                      ? "Stored. Paste a new PEM to replace it. Docker engines must trust it separately."
                      : "PEM, for browsing a registry with a private certificate authority from Core. Docker engines must trust it separately."
                  }
                >
                  <textarea
                    className="actions-arguments"
                    rows={3}
                    value={draft.ca}
                    onChange={(e) => setDraft({ ...draft, ca: e.target.value })}
                  />
                </Field>
              )}
              <div className="form-actions">
                {notice && (
                  <span className="success" role="status">
                    {notice}
                  </span>
                )}
                {draft.id && (
                  <button
                    type="button"
                    className="danger"
                    onClick={() => setRemove(true)}
                  >
                    <Trash2 size={16} />
                    Delete
                  </button>
                )}
                {draft.id && (
                  <button type="button" disabled={busy} onClick={test}>
                    <PlugZap size={16} />
                    Test Connection
                  </button>
                )}
                <button className="primary" disabled={busy}>
                  <Save size={16} />
                  Save
                </button>
              </div>
            </form>
            {selected && (
              <Browser
                key={selected.id}
                registry={selected}
                environments={environments}
              />
            )}
          </div>
        )}
      </div>
      {remove && selected && (
        <Modal
          title={"Delete " + selected.name}
          onClose={() => setRemove(false)}
        >
          <p>
            Later pulls of {selected.address} images go without these
            credentials. Containers already running are not affected.
          </p>
          <div className="form-actions">
            <button onClick={() => setRemove(false)}>Cancel</button>
            <Button
              busyLabel="Deleting…"
              className="danger"
              onClick={() => destroy()}
            >
              Delete Registry
            </Button>
          </div>
        </Modal>
      )}
    </section>
  );
}

function Browser({
  registry,
  environments,
}: {
  registry: Registry;
  environments: Environment[];
}) {
  const [repositories, setRepositories] = useState<string[]>([]),
    [browsable, setBrowsable] = useState(true),
    [hint, setHint] = useState(""),
    [filter, setFilter] = useState(""),
    [repository, setRepository] = useState(""),
    [tags, setTags] = useState<{ image: string; tags: string[] } | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false),
    [scans, setScans] = useState<Scans | null>(null),
    [findings, setFindings] = useState(""),
    [pull, setPull] = useState(""),
    [job, setJob] = useState("");
  // Listing again, or opening a repository again, reads the registry past
  // the cache.
  const [listed, setListed] = useState(false);
  const latest = useRef("");
  async function listRepositories() {
    setLoading(true);
    setError("");
    try {
      const path = "/registries/" + registry.id + "/repositories";
      type Listing = {
        repositories: string[];
        browsable: boolean;
        message?: string;
      };
      const r = listed
        ? await apiFresh<Listing>(path)
        : await api<Listing>(path);
      setListed(true);
      setRepositories(r.repositories);
      setBrowsable(r.browsable);
      setHint(r.message || "");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }
  async function listTags(repo: string) {
    const again = repo === repository;
    setRepository(repo);
    setTags(null);
    setScans(null);
    // Scans come from the registry's own scanner. The tags stand without
    // them, so a failure here only leaves the column out.
    api<Scans>(
      `/registries/${registry.id}/scans?repository=${encodeURIComponent(repo)}`,
    )
      .then((s) => {
        if (latest.current === repo) setScans(s);
      })
      .catch(() => undefined);
    latest.current = repo;
    setError("");
    try {
      const path = `/registries/${registry.id}/tags?repository=${encodeURIComponent(repo)}`;
      setTags(
        again
          ? await apiFresh<{ image: string; tags: string[] }>(path)
          : await api<{ image: string; tags: string[] }>(path),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  const shown = repositories.filter((r) =>
    r.toLowerCase().includes(filter.toLowerCase()),
  );
  return (
    <section className="panel registry-browser" aria-label="Browse images">
      <div className="terminal-toolbar">
        <div>
          <strong>Browse images</strong>
          <small>Repositories and tags in {registry.address}</small>
        </div>
        <button disabled={loading} onClick={() => void listRepositories()}>
          <Search size={16} />
          {loading
            ? "Loading…"
            : listed
              ? "Refresh Repositories"
              : "List Repositories"}
        </button>
      </div>
      <ErrorBox error={error} />
      {hint && <p className="muted">{hint}</p>}
      <form
        className="registry-lookup"
        onSubmit={(e) => {
          e.preventDefault();
          if (filter) void listTags(filter.trim());
        }}
      >
        <input
          aria-label="Repository"
          value={filter}
          placeholder={browsable ? "Filter, or enter a repository" : "team/app"}
          onChange={(e) => setFilter(e.target.value)}
        />
        <button type="submit">Show Tags</button>
      </form>
      {shown.length > 0 && (
        <ul className="registry-repositories">
          {shown.map((r) => (
            <li key={r}>
              <button
                className={
                  r === repository ? "text-button active" : "text-button"
                }
                onClick={() => void listTags(r)}
              >
                {r}
              </button>
            </li>
          ))}
        </ul>
      )}
      {tags && (
        <TableWrap>
          <table aria-label={"Tags of " + repository}>
            <thead>
              <tr>
                <th>Tag</th>
                <th>Image</th>
                {scans?.supported && <th>Vulnerabilities</th>}
                <th aria-label="Pull" />
              </tr>
            </thead>
            <tbody>
              {tags.tags.length === 0 && (
                <tr>
                  <td colSpan={4} className="muted">
                    No tags.
                  </td>
                </tr>
              )}
              {tags.tags.map((tag) => (
                <tr key={tag}>
                  <td>{tag}</td>
                  <td>
                    <code>
                      {tags.image}:{tag}
                    </code>
                  </td>
                  {scans?.supported && (
                    <td>
                      <ScanBadge
                        scan={scans.scans.find((s) => s.tag === tag)}
                        onOpen={() => setFindings(tag)}
                      />
                    </td>
                  )}
                  <td>
                    <button
                      className="text-button"
                      onClick={() => setPull(tags.image + ":" + tag)}
                    >
                      <Download size={14} /> Pull
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {findings && (
        <FindingsDialog
          registryId={registry.id}
          repository={repository}
          tag={findings}
          onClose={() => setFindings("")}
        />
      )}
      {pull && (
        <PullDialog
          image={pull}
          environments={environments.filter(
            (e) =>
              registry.environmentIds.length === 0 ||
              registry.environmentIds.includes(e.id),
          )}
          onClose={() => setPull("")}
          onQueued={(id) => {
            setPull("");
            setJob(id);
          }}
        />
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      <SignInHosts />
    </section>
  );
}

function PullDialog({
  image,
  environments,
  onClose,
  onQueued,
}: {
  image: string;
  environments: Environment[];
  onClose: () => void;
  onQueued: (id: string) => void;
}) {
  const [environmentId, setEnvironmentId] = useState(environments[0]?.id || ""),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const job = await api<{ id: string }>(
        `/environments/${environmentId}/images/pull`,
        "POST",
        { image },
      );
      onQueued(job.id);
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={"Pull " + image} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Environment">
          <select
            value={environmentId}
            required
            onChange={(e) => setEnvironmentId(e.target.value)}
          >
            {environments.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={!environmentId}>
            <Download size={16} />
            Pull Image
          </button>
        </div>
      </form>
    </Modal>
  );
}
