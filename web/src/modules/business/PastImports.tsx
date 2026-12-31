// Past imports, and undoing one of the last 14 days.
import { useState } from "react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { ErrorBox, Modal } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import type { PastImport, UndoResult } from "./model";
import { changed } from "./parts";

const named: Record<PastImport["kind"], readonly [string, string]> = {
  company: ["company", "companies"],
  contact: ["contact", "contacts"],
  person: ["person", "people"],
};
const count = (n: number, kind: PastImport["kind"]) =>
  `${n} ${named[kind][n === 1 ? 0 : 1]}`;

export default function PastImports({
  kinds,
  onClose,
  onDone,
}: {
  kinds: PastImport["kind"][];
  onClose: () => void;
  onDone: (said: string) => void;
}) {
  const read = useList<{ imports: PastImport[] }>("/business/imports", {
      maxAge: 0,
      isEmpty: (d) => !d.imports.some((x) => kinds.includes(x.kind)),
    }),
    [plan, setPlan] = useState<UndoResult | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const run = async (work: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await work();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  if (plan)
    return (
      <Modal title="Undo This Import?" onClose={onClose} medium>
        <p>
          <b>{plan.name || "File without a name"}</b>
        </p>
        <ul>
          <li>It removes {count(plan.removed, plan.kind)} that it added.</li>
          <li>
            It changes {count(plan.restored, plan.kind)} back to how{" "}
            {plan.restored === 1 ? "it was" : "they were"}.
          </li>
          {plan.kept.length > 0 && (
            <li>
              It keeps {count(plan.kept.length, plan.kind)} that someone has
              worked on since:{" "}
              {plan.kept
                .slice(0, 20)
                .map((k) => k.name)
                .join(", ")}
              {plan.kept.length > 20 && ` and ${plan.kept.length - 20} more`}.
            </li>
          )}
        </ul>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={() => setPlan(null)}>
            Keep It
          </button>
          <button
            type="button"
            className="danger"
            disabled={busy || !(plan.removed + plan.restored)}
            onClick={() =>
              void run(async () => {
                const did = await api<UndoResult>(
                  `/business/imports/${plan.id}/undo`,
                  "POST",
                );
                changed();
                onDone(
                  `The import was undone: ${did.removed} removed, ${did.restored} changed back, ${did.kept.length} kept.`,
                );
                onClose();
              })
            }
          >
            Undo Import
          </button>
        </div>
      </Modal>
    );
  return (
    <Modal title="Past Imports" onClose={onClose} medium>
      <ErrorBox error={error} />
      <ListState
        read={read}
        loading="Loading imports…"
        empty={<p className="muted">Nothing was imported yet.</p>}
      >
        <ul className="bz-rows">
          {read.data?.imports
            .filter((x) => kinds.includes(x.kind))
            .map((x) => (
              <li key={x.id}>
                <div>
                  <b>{x.name || "File without a name"}</b>
                  <small>
                    <Ago at={x.at} />, by {x.by}. {count(x.created, x.kind)}{" "}
                    added, {x.updated} changed.
                  </small>
                </div>
                {x.undoneAt ? (
                  <Status tone="neutral">Undone</Status>
                ) : x.undoable ? (
                  <button
                    type="button"
                    disabled={busy}
                    aria-label={"Undo " + (x.name || "this import")}
                    onClick={() =>
                      void run(async () =>
                        setPlan(
                          await api<UndoResult>("/business/imports/" + x.id),
                        ),
                      )
                    }
                  >
                    Undo
                  </button>
                ) : (
                  <span className="muted small">Too old to undo</span>
                )}
              </li>
            ))}
        </ul>
      </ListState>
      <p className="muted small">An import can be undone for 14 days.</p>
    </Modal>
  );
}
