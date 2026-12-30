import { useEffect, useState, type FormEvent } from "react";
import { Play } from "lucide-react";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Modal } from "../../components/ui";
import { api, message } from "../../lib/api";
import { JobDialog, type Job } from "../jobs/Executions";
import SchemaForm, {
  defaults,
  hasInputs,
  missing,
  type InputSchema,
  type Values,
} from "./SchemaForm";

type Loaded = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  version: number;
  arguments: Values | null;
  schema: InputSchema | null;
};

/** RunAction runs an Action's deployed version from another page: it asks
 * for the inputs, starts the run as the person, and shows it. */
export default function RunAction({
  action,
  onClose,
}: {
  action: { id: string; name: string };
  onClose: () => void;
}) {
  const [loaded, setLoaded] = useState<Loaded | null>(null),
    [values, setValues] = useState<Values>({}),
    [started, setStarted] = useState<{ id: string; job: boolean } | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const path = "/actions/" + encodeURIComponent(action.id);
  useEffect(() => {
    let live = true;
    api<Loaded>(path).then(
      (a) => {
        if (!live) return;
        setLoaded(a);
        setValues(defaults(a.schema, a.arguments ?? {}));
      },
      (e) => live && setError(message(e)),
    );
    return () => {
      live = false;
    };
  }, [path]);
  async function run(e: FormEvent) {
    e.preventDefault();
    if (!loaded) return;
    setBusy(true);
    setError("");
    try {
      const r = await api<Job>(path + "/run", "POST", {
        version: loaded.version,
        arguments: values,
      });
      // A run on servers of its own has no execution to show here.
      setStarted({ id: r.id, job: !!r.kind });
    } catch (x) {
      setError(message(x));
    } finally {
      setBusy(false);
    }
  }
  if (started?.job) return <JobDialog id={started.id} onClose={onClose} />;
  const page = `#Actions?workspace=${encodeURIComponent(loaded?.workspaceId ?? "")}&script=${encodeURIComponent(action.id)}`;
  return (
    <Modal title={"Run " + action.name} onClose={onClose}>
      {started ? (
        <>
          <p role="status">
            The run started on its servers. Follow it on the Action&apos;s page.
          </p>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Close
            </button>
            <a className="button primary" href={page}>
              Open Action
            </a>
          </div>
        </>
      ) : !loaded ? (
        error ? (
          <ErrorBox error={error} stay />
        ) : (
          <LoadingPlaceholder kind="dialog" label="Loading the Action…" />
        )
      ) : (
        <form onSubmit={run}>
          <ErrorBox error={error} />
          {loaded.description && <p>{loaded.description}</p>}
          <p className="help-text">
            Runs version {loaded.version}, with your own access.
          </p>
          {hasInputs(loaded.schema) && (
            <SchemaForm
              schema={loaded.schema}
              value={values}
              onChange={setValues}
            />
          )}
          <div className="form-actions">
            <button type="button" disabled={busy} onClick={onClose}>
              Cancel
            </button>
            <button
              className="primary"
              disabled={busy || missing(loaded.schema, values).length > 0}
            >
              <Play size={16} aria-hidden="true" />
              {busy ? "Starting…" : "Run"}
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}
