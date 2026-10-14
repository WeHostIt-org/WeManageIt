// The manifest editor: YAML in a code editor, a server-side dry run that
// shows each object's change, then apply. Nothing is sent to the cluster
// for real until Apply, and Apply sends exactly what was previewed.
import { Suspense, lazy, useState, type ReactNode } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { Status } from "../../components/workspace";

const CodeEditor = lazy(() => import("../actions/CodeEditor"));
const DiffView = lazy(() => import("../actions/DiffView"));

export type Change = {
  kind: string;
  name: string;
  namespace?: string;
  action: "create" | "update" | "unchanged";
  before?: string;
  after: string;
};

const actionWords = {
  create: { tone: "good" as const, text: "Created" },
  update: { tone: "warn" as const, text: "Changed" },
  unchanged: { tone: "neutral" as const, text: "Unchanged" },
};

export function ManifestDialog({
  cluster,
  namespace,
  title,
  initial,
  hint,
  onClose,
  onApplied,
}: {
  cluster: string;
  namespace: string;
  title: string;
  initial: string;
  hint?: string;
  onClose: () => void;
  onApplied: (changes: Change[]) => void;
}) {
  const [text, setText] = useState(initial),
    [preview, setPreview] = useState<{
      yaml: string;
      changes: Change[];
    } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const stale = preview !== null && preview.yaml !== text;
  async function run(dryRun: boolean) {
    setBusy(true);
    try {
      const r = await api<{ changes: Change[] }>(
        `/environments/${cluster}/kubernetes/apply`,
        "POST",
        { yaml: text, namespace, dryRun },
      );
      setError("");
      if (dryRun) {
        setPreview({ yaml: text, changes: r.changes });
      } else onApplied(r.changes);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose} wide>
      <p className="muted">
        {hint ??
          `Objects without a namespace go to ${namespace || "default"}. Preview runs a dry run in the cluster, so its admission checks and defaults apply.`}
      </p>
      <div className="kube-editor">
        <Suspense
          fallback={
            <div className="code-editor-host loading">Loading editor…</div>
          }
        >
          <CodeEditor
            value={text}
            onChange={setText}
            declarations=""
            language="yaml"
            label="Kubernetes manifest"
            shortcuts={{ run: () => void run(true) }}
          />
        </Suspense>
      </div>
      {preview && (
        <ChangePreview
          changes={preview.changes}
          stale={stale ? "The manifest changed since this preview" : ""}
        />
      )}
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          disabled={busy || !text.trim()}
          onClick={() => void run(true)}
        >
          Preview changes
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || !preview || stale}
          title={!preview || stale ? "Preview the changes first" : undefined}
          onClick={() => void run(false)}
        >
          Apply
        </button>
      </div>
    </Modal>
  );
}

// ChangePreview lists what a dry run would change, with a diff of the
// selected object.
export function ChangePreview({
  changes,
  stale,
  extra,
}: {
  changes: Change[];
  stale?: string;
  extra?: ReactNode;
}) {
  const [open, setOpen] = useState(
    Math.max(
      0,
      changes.findIndex((c) => c.action !== "unchanged"),
    ),
  );
  const change = changes[open];
  return (
    <section className="kube-preview" aria-label="Preview">
      <h3>Preview {stale && <Status tone="warn">{stale}</Status>}</h3>
      <ul className="kube-change-list">
        {changes.map((c, i) => (
          <li key={i}>
            <button
              type="button"
              className="row-link"
              aria-pressed={i === open}
              onClick={() => setOpen(i)}
            >
              {c.kind} {c.namespace ? `${c.namespace}/` : ""}
              {c.name}
            </button>
            <Status tone={actionWords[c.action].tone}>
              {actionWords[c.action].text}
            </Status>
          </li>
        ))}
      </ul>
      {extra}
      {change && change.action !== "unchanged" && (
        <Suspense fallback={<p className="panel-note">Loading diff…</p>}>
          <DiffView
            original={change.before ?? ""}
            modified={change.after}
            language="yaml"
            label={`Changes to ${change.kind} ${change.name}`}
          />
        </Suspense>
      )}
    </section>
  );
}
