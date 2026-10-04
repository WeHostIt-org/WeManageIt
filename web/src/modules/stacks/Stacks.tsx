import { JobDialog, type Job } from "../jobs/Executions";
import { useEffect, useState } from "react";
import {
  Plus,
  Layers3,
  Play,
  Square,
  Check,
  Upload,
  Trash2,
} from "lucide-react";
import { api, message, type Environment, type Stack } from "../../lib/api";
import {
  SectionTitle,
  Empty,
  Field,
  ErrorBox,
  Modal,
} from "../../components/ui";
const example =
  'services:\n  web:\n    image: nginx:alpine\n    ports:\n      - "127.0.0.1:8081:80"\n    restart: unless-stopped\n';
export default function Stacks({
  environments,
}: {
  environments: Environment[];
}) {
  const [stacks, setStacks] = useState<Stack[]>([]),
    [selected, setSelected] = useState(""),
    [name, setName] = useState(""),
    [env, setEnv] = useState(environments[0]?.id || ""),
    [definition, setDefinition] = useState(example),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [jobId, setJobId] = useState(""),
    [output, setOutput] = useState(""),
    [confirm, setConfirm] = useState(""),
    [dirty, setDirty] = useState(false);
  async function load() {
    try {
      setStacks(await api<Stack[]>("/stacks"));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  function choose(s?: Stack) {
    setSelected(s?.id || "");
    setName(s?.name || "");
    setEnv(s?.environmentId || environments[0]?.id || "");
    setDefinition(s?.definition || example);
    setOutput("");
    setError("");
    setDirty(false);
  }
  async function save() {
    setBusy(true);
    setError("");
    try {
      const result = await api<{ id: string }>(
        selected ? "/stacks/" + selected : "/stacks",
        selected ? "PUT" : "POST",
        { environmentId: env, name, definition },
      );
      setSelected(result.id);
      setDirty(false);
      await load();
      setOutput("Definition saved. Validate it before deploying.");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function run(action: string) {
    setBusy(true);
    setError("");
    setOutput("");
    setConfirm("");
    try {
      if (action === "forget") {
        await api("/stacks/" + selected, "DELETE");
        choose();
        await load();
      } else {
        const result = await api<Job>(
          "/stacks/" + selected + "/" + action,
          "POST",
        );
        setOutput("Execution queued. Progress is available in Executions.");
        setJobId(result.id);
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      {jobId && <JobDialog id={jobId} onClose={() => setJobId("")} />}
      <SectionTitle
        eyebrow="APPLICATIONS"
        title="Compose stacks"
        description="A definition, a few services, and a home on your infrastructure."
        action={
          <button
            className="primary"
            disabled={dirty || busy}
            onClick={() => choose()}
          >
            <Plus size={18} />
            New stack
          </button>
        }
      />
      {environments.length === 0 ? (
        <Empty title="An environment comes first">
          Connect a Docker engine before creating a stack.
        </Empty>
      ) : (
        <div className="stack-layout">
          <aside className="stack-list">
            <div className="eyebrow">
              SAVED STACKS <span>{stacks.length}</span>
            </div>
            {stacks.map((s) => (
              <button
                disabled={dirty || busy}
                className={
                  selected === s.id ? "stack-item active" : "stack-item"
                }
                key={s.id}
                onClick={() => choose(s)}
              >
                <Layers3 size={19} />
                <span>
                  <strong>{s.name}</strong>
                  <small>
                    {environments.find((e) => e.id === s.environmentId)?.name ||
                      "Unknown environment"}
                  </small>
                </span>
              </button>
            ))}
            {stacks.length === 0 && (
              <p className="muted">Saved definitions will appear here.</p>
            )}
            {dirty && (
              <p className="notice">
                Save your changes before switching stacks.
              </p>
            )}
          </aside>
          <section className="editor-panel">
            <ErrorBox error={error} />
            <div className="form-grid">
              <Field label="Project name">
                <input
                  required
                  value={name}
                  disabled={!!selected || busy}
                  placeholder="my-application"
                  onChange={(e) => {
                    setName(e.target.value);
                    setDirty(true);
                  }}
                />
              </Field>
              <Field label="Environment">
                <select
                  value={env}
                  disabled={!!selected || busy}
                  onChange={(e) => {
                    setEnv(e.target.value);
                    setDirty(true);
                  }}
                >
                  {environments.map((e) => (
                    <option key={e.id} value={e.id}>
                      {e.name}
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            <div className="editor-title">
              <span>compose.yaml</span>
              <span>
                {dirty
                  ? "Unsaved changes"
                  : selected
                    ? "Saved definition"
                    : "NEW DEFINITION"}
              </span>
            </div>
            <textarea
              className="code-editor"
              aria-label="Compose YAML"
              spellCheck={false}
              value={definition}
              disabled={busy}
              onChange={(e) => {
                setDefinition(e.target.value);
                setDirty(true);
              }}
            />
            <p className="muted small">
              Use image-based services and named volumes. Relative files and
              build contexts are not supported yet. Deploying adopts this
              Compose project name on the engine.
            </p>
            <div className="editor-actions">
              <button
                className="primary"
                disabled={busy || !name || !env}
                onClick={save}
              >
                {busy ? "Working…" : "Save definition"}
              </button>
              <button
                disabled={busy || !selected || dirty}
                onClick={() => run("validate")}
              >
                <Check size={16} />
                Validate
              </button>
              <button
                disabled={busy || !selected || dirty}
                onClick={() => setConfirm("deploy")}
              >
                <Upload size={16} />
                Deploy
              </button>
              <button
                title="Start existing services"
                aria-label="Start stack"
                disabled={busy || !selected || dirty}
                onClick={() => setConfirm("start")}
              >
                <Play size={16} />
              </button>
              <button
                title="Stop services"
                aria-label="Stop stack"
                disabled={busy || !selected || dirty}
                onClick={() => setConfirm("stop")}
              >
                <Square size={16} />
              </button>
              <button
                disabled={busy || !selected || dirty}
                onClick={() => setConfirm("down")}
              >
                Tear down
              </button>
              <button
                title="Forget saved definition"
                aria-label="Forget stack"
                disabled={busy || !selected || dirty}
                onClick={() => setConfirm("forget")}
              >
                <Trash2 size={16} />
              </button>
            </div>
            {output && (
              <pre className="log-output" role="status">
                {output}
              </pre>
            )}
          </section>
        </div>
      )}
      {confirm && (
        <Modal
          title={
            confirm === "forget"
              ? "Forget saved definition?"
              : "Run Compose " + confirm + "?"
          }
          onClose={() => setConfirm("")}
        >
          <p>
            {confirm === "forget"
              ? "This removes the saved definition only. Deployed services remain running. Accepted executions keep their saved configuration; cancel them in Executions first if you do not want them to run."
              : confirm === "down"
                ? "This removes this project’s containers and networks. Named volumes are preserved."
                : confirm === "deploy"
                  ? "This applies the saved definition, pulls missing images, and may recreate services or remove orphan containers in this project."
                  : "This changes the state of the existing services in this project."}
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm("")}>Cancel</button>
            <button
              className={
                confirm === "down" || confirm === "forget"
                  ? "danger"
                  : "primary"
              }
              onClick={() => run(confirm)}
            >
              Confirm {confirm}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
