// QueueSettings is the execution queue's configuration in a side sheet:
// capacity, routing and history. Pausing is on the page itself, where it
// is needed in a hurry.
import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { X } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";
import type { Configuration } from "./model";

export function QueueSettings({
  config,
  onSaved,
  onClose,
}: {
  config: Configuration;
  onSaved: (c: Configuration, notice: string) => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const heading = useId();
  const [draft, setDraft] = useState(config),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [pruned, setPruned] = useState("");
  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    const d = ref.current;
    d?.showModal();
    return () => {
      d?.close();
      if (opener?.isConnected) opener.focus();
    };
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      // The pause stays as it is now, even if it changed while editing.
      const current = await api<Configuration>("/jobs/settings");
      const saved = await api<Configuration>("/jobs/settings", "PUT", {
        ...draft,
        paused: current.paused,
      });
      onSaved(
        saved,
        "Execution settings saved. Running jobs keep their existing time limit.",
      );
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  async function prune() {
    setBusy(true);
    try {
      const r = await api<{ pruned: number }>("/jobs/prune", "POST");
      setPruned(`Pruned ${r.pruned} finished run(s) past their retention.`);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const number =
    (k: keyof Configuration) => (e: { target: { value: string } }) =>
      setDraft({ ...draft, [k]: Number(e.target.value) });
  const changed = JSON.stringify(draft) !== JSON.stringify(config);
  return (
    <dialog
      ref={ref}
      className="ex-sheet"
      aria-labelledby={heading}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
    >
      <form className="ex-sheet-form" onSubmit={save}>
        <header className="ex-sheet-head">
          <h2 id={heading}>Queue settings</h2>
          <button
            type="button"
            className="icon-button"
            aria-label="Close dialog"
            onClick={onClose}
          >
            <X size={20} />
          </button>
        </header>
        <div className="ex-sheet-body">
          <ErrorBox error={error} />
          <section aria-labelledby={heading + "-capacity"}>
            <h3 id={heading + "-capacity"}>Capacity</h3>
            <Field
              label="Concurrent workers"
              hint="Shared slots, between 1 and 32. Procedure runs, Flow runs and plugin installs have up to four slots each of their own. Operations on the same resource never overlap."
            >
              <input
                type="number"
                min={1}
                max={32}
                required
                value={draft.concurrency}
                onChange={number("concurrency")}
              />
            </Field>
            <Field
              label="Execution timeout (minutes)"
              hint="Between 1 and 1440. Applies when a waiting run starts; running ones keep theirs."
            >
              <input
                type="number"
                min={1}
                max={1440}
                required
                value={draft.timeoutMinutes}
                onChange={number("timeoutMinutes")}
              />
            </Field>
          </section>
          <section aria-labelledby={heading + "-routing"}>
            <h3 id={heading + "-routing"}>Routing</h3>
            <Field
              label="Worker tags Core runs"
              hint="Comma-separated. Empty runs untagged work only; other tagged work waits for a worker group with its tag."
            >
              <input
                value={(draft.coreTags ?? []).filter(Boolean).join(", ")}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    coreTags: e.target.value
                      .split(",")
                      .map((s) => s.trim())
                      .filter(Boolean),
                  })
                }
              />
            </Field>
          </section>
          <section aria-labelledby={heading + "-history"}>
            <h3 id={heading + "-history"}>History</h3>
            <Field
              label="Keep successful runs (days)"
              hint="Runs that succeeded without interruption. Older ones are deleted hourly; 0 keeps them forever."
            >
              <input
                type="number"
                min={0}
                max={3650}
                value={draft.retentionDays ?? 0}
                onChange={number("retentionDays")}
              />
            </Field>
            <Field
              label="Keep failed, cancelled and interrupted runs (days)"
              hint="Warnings and errors, often worth keeping longer; 0 keeps them forever."
            >
              <input
                type="number"
                min={0}
                max={3650}
                value={draft.problemRetentionDays ?? draft.retentionDays ?? 0}
                onChange={number("problemRetentionDays")}
              />
            </Field>
            <div className="ex-inline-actions">
              <button type="button" disabled={busy} onClick={prune}>
                Prune now
              </button>
              <span className="ex-quiet">
                Applies the saved periods at once.
              </span>
            </div>
            {pruned && (
              <p className="success" role="status">
                {pruned}
              </p>
            )}
          </section>
        </div>
        <footer className="ex-sheet-foot">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy || !changed}>
            Save queue settings
          </button>
        </footer>
      </form>
    </dialog>
  );
}
