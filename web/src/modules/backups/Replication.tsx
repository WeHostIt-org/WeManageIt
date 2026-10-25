import { useEffect, useState, type FormEvent } from "react";
import { api, message, type Environment } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Status } from "../../components/workspace";
import type { Repository } from "./Repositories";

type Replication = {
  from: string;
  fromName?: string;
  environmentId: string;
  status?: string;
  message?: string;
  copiedAt?: string;
};

// ReplicationDialog sets which repository this one copies snapshots from,
// through which server, and copies now. A copy adds what is missing and
// never deletes.
export function ReplicationDialog({
  repository,
  repositories,
  servers,
  onClose,
  onQueued,
}: {
  repository: Repository;
  repositories: Repository[];
  servers: Environment[];
  onClose: () => void;
  onQueued: (job: string) => void;
}) {
  const [current, setCurrent] = useState<Replication | null>(null),
    [from, setFrom] = useState(""),
    [server, setServer] = useState(servers[0]?.id ?? ""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<Replication>(`/backup-repositories/${repository.id}/replication`)
      .then((r) => {
        setCurrent(r);
        setFrom(r.from);
        if (r.environmentId) setServer(r.environmentId);
      })
      .catch((e) => setError(message(e)));
  }, [repository.id]);
  const sources = repositories.filter((r) => r.id !== repository.id);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      setCurrent(
        await api<Replication>(
          `/backup-repositories/${repository.id}/replication`,
          "PUT",
          {
            from,
            environmentId: from ? server : "",
          },
        ),
      );
      setError("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function copyNow() {
    setBusy(true);
    try {
      const j = await api<{ id: string }>(
        `/backup-repositories/${repository.id}/copy`,
        "POST",
        {},
      );
      onQueued(j.id);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={"Replication into " + repository.name} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <p className="muted">
          Copies the snapshots of another repository into {repository.name} with
          restic copy, so a second location holds the same recovery points. A
          copy adds what is missing and never deletes: snapshots forgotten in
          the source stay here until this repository's own retention or a person
          removes them.
        </p>
        {current?.copiedAt && (
          <p>
            <Status tone={current.status === "succeeded" ? "good" : "bad"}>
              {current.message}
            </Status>{" "}
            <small className="muted">
              <Ago at={current.copiedAt} />
            </small>
          </p>
        )}
        <Field label="Copy from">
          <select value={from} onChange={(e) => setFrom(e.target.value)}>
            <option value="">Nothing: not replicated</option>
            {sources.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        </Field>
        {from && (
          <Field
            label="Through Server"
            hint="Its agent reaches both repositories. Repositories that need different values of the same backend variable cannot be copied by one restic."
          >
            <select value={server} onChange={(e) => setServer(e.target.value)}>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        <p className="muted small">
          To copy on a schedule, add the step "Copy snapshots into a backup
          repository" to a scheduled Procedure.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Close
          </button>
          {current?.from && (
            <button
              type="button"
              disabled={busy}
              onClick={() => void copyNow()}
            >
              Copy now
            </button>
          )}
          <button className="primary" disabled={busy}>
            Save replication
          </button>
        </div>
      </form>
    </Modal>
  );
}
