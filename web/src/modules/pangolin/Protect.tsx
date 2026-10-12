import { useEffect, useState, type FormEvent } from "react";
import { Download, ShieldPlus } from "lucide-react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";

type Protection = {
  policy: Record<string, unknown>;
  components: { container: string; role: string; image: string }[];
  warnings: string[];
  notes: string[];
};
type Environment = { id: string; name: string };
type Repository = { id: string; name: string };

// ProtectPangolin plans a backup policy for a self-hosted Pangolin and,
// once reviewed, saves it through the backup policy API.
export function ProtectPangolin({ connectionId }: { connectionId: string }) {
  const [open, setOpen] = useState(false);
  return (
    <section className="panel" aria-label="Self-hosted Pangolin">
      <div className="toolbar">
        <h3>Self-hosted Pangolin</h3>
        <button onClick={() => setOpen(true)}>
          <ShieldPlus size={16} />
          Protect this Pangolin
        </button>
        <a
          className="button"
          href={`/api/pangolin/connections/${connectionId}/export`}
          download
        >
          <Download size={16} />
          Export evidence
        </a>
      </div>
      <p className="muted">
        Back up the installation itself (configuration, database, keys and
        certificates) with backup-gated updates. The export is configuration
        evidence from the Integration API, not a backup.
      </p>
      {open && (
        <ProtectDialog
          connectionId={connectionId}
          onClose={() => setOpen(false)}
        />
      )}
    </section>
  );
}

function ProtectDialog({
  connectionId,
  onClose,
}: {
  connectionId: string;
  onClose: () => void;
}) {
  const [envs, setEnvs] = useState<Environment[]>([]),
    [repos, setRepos] = useState<Repository[]>([]),
    [environmentId, setEnvironmentId] = useState(""),
    [configPath, setConfigPath] = useState("/opt/pangolin/config"),
    [repositoryId, setRepositoryId] = useState(""),
    [database, setDatabase] = useState("sqlite"),
    [recipe, setRecipe] = useState<Protection | null>(null),
    [saved, setSaved] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    void api<Environment[]>("/environments").then((list) => {
      setEnvs(list);
      setEnvironmentId(list[0]?.id ?? "");
    });
    void api<Repository[]>("/backup-repositories")
      .then((list) => {
        setRepos(list);
        setRepositoryId(list[0]?.id ?? "");
      })
      .catch(() => {});
  }, []);
  async function review(e: FormEvent) {
    e.preventDefault();
    try {
      setRecipe(
        await api<Protection>("/pangolin/protection/plan", "POST", {
          environmentId,
          configPath,
          repositoryId,
          database,
          connectionId,
        }),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function create() {
    if (!recipe) return;
    try {
      const res = await api<{ id: string }>(
        "/backup-policies",
        "POST",
        recipe.policy,
      );
      setSaved(res.id);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Protect this Pangolin" onClose={onClose} wide>
      <form onSubmit={review} aria-label="Pangolin protection">
        <ErrorBox error={error} />
        <Field label="Server Pangolin runs on">
          <select
            value={environmentId}
            onChange={(e) => setEnvironmentId(e.target.value)}
          >
            {envs.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Config directory"
          hint="The host directory mounted at /app/config: config.yml, the database, keys and certificates."
        >
          <input
            className="mono"
            value={configPath}
            onChange={(e) => setConfigPath(e.target.value)}
            required
          />
        </Field>
        <Field label="Database">
          <select
            value={database}
            onChange={(e) => setDatabase(e.target.value)}
          >
            <option value="sqlite">SQLite in the config directory</option>
            <option value="postgres">PostgreSQL (set through the API)</option>
          </select>
        </Field>
        <Field label="Backup repository">
          <select
            value={repositoryId}
            onChange={(e) => setRepositoryId(e.target.value)}
          >
            {repos.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit">Review recipe</button>
        </div>
      </form>
      {recipe && (
        <section aria-label="Recipe">
          <h3>Components</h3>
          <ul className="update-events">
            {recipe.components.map((c) => (
              <li key={c.container}>
                <Badge tone="neutral">{c.role}</Badge> {c.container}{" "}
                <span className="mono">{c.image}</span>
              </li>
            ))}
          </ul>
          {recipe.warnings.map((w, i) => (
            <p className="notice" role="note" key={i}>
              {w}
            </p>
          ))}
          <ul>
            {recipe.notes.map((n, i) => (
              <li key={i}>{n}</li>
            ))}
          </ul>
          <details>
            <summary>Backup policy</summary>
            <pre className="log-output">
              {JSON.stringify(recipe.policy, null, 2)}
            </pre>
          </details>
          {saved ? (
            <p role="status">
              Saved as a backup policy; run and test it under Backups.
            </p>
          ) : (
            <button className="primary" onClick={() => void create()}>
              Create backup policy
            </button>
          )}
        </section>
      )}
    </Modal>
  );
}
