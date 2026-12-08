import { useEffect, useState, type FormEvent } from "react";
import { FolderGit2, Plus } from "lucide-react";
import { api, message, type Resource } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";
import {
  Details,
  DetailsEditor,
  useResourceDetails,
} from "../resources/Resources";
import { RunsOn, useBuilders, type Builder } from "../builders/Builders";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

export type Checkout = {
  id: string;
  name: string;
  repositoryId: string;
  repository: string;
  environmentId: string;
  server: string;
  builderId: string;
  builderName: string;
  onClone: string;
  onPull: string;
  command: string;
  env: Record<string, string>;
  version: number;
  lastCommit: string;
  syncedAt: string | null;
};
type Repository = { id: string; name: string; branch: string; commit: string };
type Server = { id: string; name: string; kind: string; revoked: boolean };

const blank = (): Checkout => ({
  id: "",
  name: "",
  repositoryId: "",
  repository: "",
  environmentId: "",
  server: "",
  builderId: "",
  builderName: "",
  onClone: "",
  onPull: "",
  command: "",
  env: {},
  version: 0,
  lastCommit: "",
  syncedAt: null,
});

// Variables are edited as KEY=value lines.
const toLines = (env: Record<string, string>) =>
  Object.entries(env)
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");
function fromLines(text: string) {
  const env: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    const at = line.indexOf("=");
    if (at < 1) throw new Error(`Write variables as NAME=value: ${line}`);
    env[line.slice(0, at).trim()] = line.slice(at + 1);
  }
  return env;
}

function CheckoutForm({
  checkout,
  repositories,
  servers,
  builders,
  onClose,
  onSaved,
}: {
  checkout: Checkout;
  repositories: Repository[];
  servers: Server[];
  builders: Builder[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState({
      ...checkout,
      repositoryId: checkout.repositoryId || repositories[0]?.id || "",
      environmentId: checkout.builderId
        ? ""
        : checkout.environmentId || servers[0]?.id || "",
    }),
    [variables, setVariables] = useState(toLines(checkout.env)),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (patch: Partial<Checkout>) => setForm({ ...form, ...patch });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = { ...form, env: fromLines(variables) };
      await api(
        checkout.id ? "/checkouts/" + checkout.id : "/checkouts",
        checkout.id ? "PUT" : "POST",
        body,
      );
      onSaved();
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const moved =
    checkout.id &&
    (form.name !== checkout.name ||
      form.environmentId !== checkout.environmentId);
  return (
    <Modal
      title={checkout.id ? "Edit Checkout" : "New Checkout"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field
            label="Name"
            keepHint
            hint="Lowercase letters, digits, - and _. Also the directory name on the Server."
          >
            <input
              required
              pattern="[a-z0-9][a-z0-9_\-]{0,62}"
              value={form.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field label="Git repository">
            <select
              value={form.repositoryId}
              onChange={(e) => set({ repositoryId: e.target.value })}
            >
              {repositories.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name} ·{" "}
                  {r.commit ? "pinned " + r.commit.slice(0, 12) : r.branch}
                </option>
              ))}
            </select>
          </Field>
          <RunsOn
            label="Runs on"
            hint={
              form.builderId
                ? "Each pull or run takes a Server from the Build Runner, clones afresh and removes the directory afterwards."
                : "A Server running the agent with -checkouts enabled, or a Build Runner."
            }
            environments={servers}
            builders={builders}
            environmentId={form.environmentId}
            builderId={form.builderId}
            onChange={(environmentId, builderId) =>
              set({ environmentId, builderId })
            }
          />
        </div>
        {moved && (
          <p className="notice">
            The copy at the old name or Server stays where it is; the next pull
            clones afresh. Remove it from the Server first if you no longer need
            it.
          </p>
        )}
        <Field
          helpDoc="checkouts"
          label="On-clone script"
          hint="Runs with sh in the checkout after the first pull."
        >
          <textarea
            className="mono"
            rows={3}
            value={form.onClone}
            onChange={(e) => set({ onClone: e.target.value })}
            placeholder="./scripts/install.sh"
          />
        </Field>
        <Field
          helpDoc="checkouts"
          label="On-pull script"
          hint="Runs after every later pull. Files you build are kept."
        >
          <textarea
            className="mono"
            rows={3}
            value={form.onPull}
            onChange={(e) => set({ onPull: e.target.value })}
            placeholder="make build"
          />
        </Field>
        <Field
          helpDoc="checkouts"
          label="Saved command"
          hint="Run on demand and by Procedures, such as a build or a maintenance script."
        >
          <textarea
            className="mono"
            rows={2}
            value={form.command}
            onChange={(e) => set({ command: e.target.value })}
            placeholder="./scripts/backup.sh --verify"
          />
        </Field>
        <Field
          label="Variables"
          hint="NAME=value, one per line. Stored encrypted."
        >
          <textarea
            className="mono"
            rows={3}
            value={variables}
            onChange={(e) => setVariables(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Checkout
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Checkouts keeps repositories checked out on servers, with scripts that run
// after each pull and commands run on demand.
export default function Checkouts() {
  const [checkouts, setCheckouts] = useState<Checkout[]>([]),
    [repositories, setRepositories] = useState<Repository[]>([]),
    [servers, setServers] = useState<Server[]>([]),
    [editing, setEditing] = useState<Checkout | null>(null),
    [running, setRunning] = useState<Checkout | null>(null),
    [command, setCommand] = useState(""),
    [confirm, setConfirm] = useState<{
      kind: "remove" | "delete";
      checkout: Checkout;
    } | null>(null),
    [describing, setDescribing] = useState<Resource | null>(null),
    [job, setJob] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const builders = useBuilders();
  const { details, reload } = useResourceDetails(
    "checkout",
    checkouts.map((c) => c.id).join(),
  );
  async function load() {
    try {
      const [c, r, s] = await Promise.all([
        api<Checkout[]>("/checkouts"),
        api<Repository[]>("/git/repositories"),
        api<Server[]>("/agents"),
      ]);
      setCheckouts(c);
      setRepositories(r);
      setServers(s.filter((s) => s.kind !== "kubernetes" && !s.revoked));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function queue(c: Checkout, action: string, body?: unknown) {
    setBusy(true);
    try {
      const j = await api<Job>(`/checkouts/${c.id}/${action}`, "POST", body);
      setJob(j.id);
      setRunning(null);
      setConfirm(null);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function forget(c: Checkout) {
    setBusy(true);
    try {
      await api("/checkouts/" + c.id, "DELETE");
      setConfirm(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const ready =
    repositories.length > 0 && (servers.length > 0 || builders.length > 0);
  return (
    <>
      <SectionTitle
        helpDoc="checkouts"
        eyebrow="REPOSITORIES ON SERVERS"
        title="Checkouts"
        description="Keep a repository's scripts and tools on a Server, run them after every pull and whenever you need them."
        action={
          <button
            className="primary"
            disabled={!ready}
            onClick={() => setEditing(blank())}
          >
            <Plus size={18} />
            New Checkout
          </button>
        }
      />
      <ErrorBox error={error} />
      {checkouts.length === 0 ? (
        <Empty
          title="Nothing Checked Out Yet"
          action={
            ready ? (
              <button type="button" onClick={() => setEditing(blank())}>
                New Checkout
              </button>
            ) : undefined
          }
        >
          {ready ? (
            <HelpTip as="span" doc="checkouts">
              Core fetches each commit and sends it to the Server, so the Server
              needs neither Git nor the credentials.
            </HelpTip>
          ) : (
            "Add a Git repository and enroll a Server first. Start the Server's agent with -checkouts to let it hold checkouts and run their scripts."
          )}
        </Empty>
      ) : (
        <div className="git-grid">
          {checkouts.map((c) => (
            <article className="git-card" key={c.id} aria-label={c.name}>
              <div className="git-card-heading">
                <FolderGit2 size={23} />
                <div>
                  <h2>{c.name}</h2>
                  <small>
                    {c.repository} →{" "}
                    {c.builderId ? "Build Runner " + c.builderName : c.server}
                  </small>
                </div>
                <Badge tone={c.lastCommit ? "good" : "neutral"}>
                  {c.builderId
                    ? c.lastCommit
                      ? "Last run " + c.lastCommit.slice(0, 7)
                      : "Not run"
                    : c.lastCommit
                      ? "Checked out"
                      : "Not pulled"}
                </Badge>
              </div>
              <Details
                resource={details[c.id]}
                onEdit={
                  details[c.id] ? () => setDescribing(details[c.id]) : undefined
                }
              />
              <dl>
                <dt>Commit</dt>
                <dd className="mono">
                  {c.lastCommit ? c.lastCommit.slice(0, 12) : "—"}
                </dd>
                <dt>Pulled</dt>
                <dd>{c.syncedAt ? formatDateTime(c.syncedAt) : "—"}</dd>
                <dt>Scripts</dt>
                <dd>
                  {[
                    c.onClone && "on clone",
                    c.onPull && "on pull",
                    c.command && "saved command",
                  ]
                    .filter(Boolean)
                    .join(" · ") || "None"}
                </dd>
              </dl>
              <div className="button-row">
                <button
                  className="primary"
                  disabled={busy}
                  onClick={() => void queue(c, "pull")}
                >
                  {c.builderId ? "Clone" : c.lastCommit ? "Pull" : "Clone"}
                </button>
                <button
                  disabled={busy}
                  onClick={() => {
                    setRunning(c);
                    setCommand(c.command);
                  }}
                >
                  Run…
                </button>
                <button onClick={() => setEditing(c)}>Edit</button>
                {!c.builderId && (
                  <button
                    onClick={() => setConfirm({ kind: "remove", checkout: c })}
                  >
                    Remove From Server
                  </button>
                )}
                <button
                  onClick={() => setConfirm({ kind: "delete", checkout: c })}
                >
                  Delete
                </button>
              </div>
            </article>
          ))}
        </div>
      )}
      {editing && (
        <CheckoutForm
          checkout={editing}
          repositories={repositories}
          servers={servers}
          builders={builders}
          onClose={() => setEditing(null)}
          onSaved={() => void load()}
        />
      )}
      {running && (
        <Modal
          title={`Run in ${running.name}`}
          onClose={() => setRunning(null)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void queue(running, "run", { command });
            }}
          >
            <Field
              helpDoc="checkouts"
              label="Command"
              hint={
                running.builderId
                  ? `Clones afresh on a Server from Build Runner ${running.builderName}, then runs with sh in the checkout.`
                  : `Runs with sh in the checkout on ${running.server}, as the agent's user.`
              }
            >
              <textarea
                className="mono"
                rows={4}
                required
                value={command}
                onChange={(e) => setCommand(e.target.value)}
              />
            </Field>
            <div className="form-actions">
              <button type="button" onClick={() => setRunning(null)}>
                Cancel
              </button>
              <button className="primary" disabled={busy}>
                Run Command
              </button>
            </div>
          </form>
        </Modal>
      )}
      {confirm && (
        <Modal
          title={
            confirm.kind === "remove"
              ? `Remove ${confirm.checkout.name} From ${confirm.checkout.server}?`
              : `Delete ${confirm.checkout.name}?`
          }
          onClose={() => setConfirm(null)}
        >
          <p>
            {confirm.kind === "remove"
              ? "This deletes the checkout's directory on the Server, including anything its scripts built there. The next pull clones it again."
              : "This forgets the checkout in WeManageIt. Its files stay on the Server; remove them first if you no longer need them."}
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm(null)}>Cancel</button>
            <button
              className="danger"
              disabled={busy}
              onClick={() =>
                confirm.kind === "remove"
                  ? void queue(confirm.checkout, "remove")
                  : void forget(confirm.checkout)
              }
            >
              {confirm.kind === "remove" ? "Remove From Server" : "Delete"}
            </button>
          </div>
        </Modal>
      )}
      {describing && (
        <DetailsEditor
          resource={describing}
          onClose={() => setDescribing(null)}
          onSaved={() => void reload()}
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
    </>
  );
}
