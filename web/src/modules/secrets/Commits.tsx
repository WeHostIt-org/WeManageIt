// Commits: what looks like a secret in the commits of the platform's Git
// repositories. It names the place and the kind, never the value.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status, type Tone } from "../../components/workspace";
import { Loaded } from "./Loaded";

export type CommitStatus = "open" | "rotated" | "false_positive" | "accepted";
export type CommitFinding = {
  id: string;
  repositoryId: string;
  repository: string;
  path: string;
  line: number;
  kind: string;
  kindLabel: string;
  commit: string;
  commitAt: string | null;
  whole: boolean;
  url: string;
  status: CommitStatus;
  note: string;
  statusBy: string;
  statusAt: string | null;
  foundAt: string;
};
export type CommitRepository = {
  id: string;
  name: string;
  branch: string;
  excluded: boolean;
  head: string;
  commits: number;
  partial: boolean;
  error: string;
  checkedAt: string | null;
  scannedAt: string | null;
  open: number;
};
export type CommitScan = {
  enabled: boolean;
  scanning: boolean;
  items: CommitFinding[];
  repositories: CommitRepository[];
  more: boolean;
};

export const statuses: { value: CommitStatus; label: string; tone: Tone }[] = [
  { value: "open", label: "Open", tone: "bad" },
  { value: "rotated", label: "Rotated", tone: "good" },
  { value: "false_positive", label: "Not a Secret", tone: "neutral" },
  { value: "accepted", label: "Accepted", tone: "neutral" },
];
const statusOf = (s: CommitStatus) =>
  statuses.find((x) => x.value === s) ?? statuses[0];

/** repositoryState words how far a repository was read. */
export function repositoryState(
  r: CommitRepository,
  enabled: boolean,
): { text: string; tone: Tone } {
  if (r.excluded) return { text: "Left out", tone: "neutral" };
  if (r.error) return { text: "Could not be read: " + r.error, tone: "bad" };
  if (!r.scannedAt)
    return {
      text: enabled ? "Waiting for the first scan" : "Not scanned",
      tone: "neutral",
    };
  if (r.partial)
    return {
      text: "Read in part: more had changed than one scan reads",
      tone: "warn",
    };
  return { text: "Up to date", tone: "good" };
}

export function CommitTable({
  items,
  onMark,
}: {
  items: CommitFinding[];
  onMark: (x: CommitFinding) => void;
}) {
  return (
    <div className="table-scroll">
      <table aria-label="Secrets in commits">
        <thead>
          <tr>
            <th>Looks Like</th>
            <th>Place</th>
            <th>Commit</th>
            <th>Status</th>
            <th>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {items.map((x) => (
            <tr key={x.id}>
              <td>{x.kindLabel}</td>
              <td>
                {x.repository}
                <div className="muted">
                  {x.path}:{x.line}
                </div>
              </td>
              <td>
                {/^https:\/\//.test(x.url) ? (
                  <a href={x.url} target="_blank" rel="noreferrer">
                    {x.commit.slice(0, 10)}
                  </a>
                ) : (
                  x.commit.slice(0, 10)
                )}
                <div className="muted">
                  {x.whole
                    ? "There since this commit or before"
                    : x.commitAt && formatDateTime(x.commitAt)}
                </div>
              </td>
              <td>
                <Status tone={statusOf(x.status).tone}>
                  {statusOf(x.status).label}
                </Status>
                {x.statusBy && (
                  <div className="muted">
                    {x.statusBy}
                    {x.note && ": " + x.note}
                  </div>
                )}
              </td>
              <td>
                <Button
                  type="button"
                  onClick={() => onMark(x)}
                  aria-label={`Mark ${x.kindLabel} in ${x.path}`}
                >
                  Mark
                </Button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function MarkDialog({
  finding,
  onClose,
  onDone,
}: {
  finding: CommitFinding;
  onClose: () => void;
  onDone: () => void;
}) {
  const [status, setStatus] = useState<CommitStatus>(
    finding.status === "open" ? "rotated" : finding.status,
  );
  const [note, setNote] = useState(finding.note);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  async function save() {
    setSaving(true);
    try {
      await api(`/secret-commits/${finding.id}/status`, "POST", {
        status,
        note,
      });
      onDone();
    } catch (e) {
      setError(message(e));
      setSaving(false);
    }
  }
  return (
    <Modal title="Mark Finding" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <ErrorBox error={error} />
        <p>
          {finding.kindLabel} in {finding.repository}, {finding.path}:
          {finding.line}
        </p>
        <Field
          label="Status"
          hint="Removing a value from the file is not enough: it stays in the history until you rotate it."
        >
          <select
            value={status}
            onChange={(e) => setStatus(e.target.value as CommitStatus)}
          >
            {statuses.map((s) => (
              <option key={s.value} value={s.value}>
                {s.label}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Note"
          hint={
            status === "accepted"
              ? "Say why this may stay, in at least 5 characters."
              : "Optional. Do not write the value here."
          }
        >
          <textarea
            rows={2}
            maxLength={500}
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={
              saving || (status === "accepted" && note.trim().length < 5)
            }
          >
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function Commits() {
  const read = useList<CommitScan>("/secret-commits");
  const [error, setError] = useState("");
  const [started, setStarted] = useState(false);
  const [all, setAll] = useState(false);
  const [mark, setMark] = useState<CommitFinding | null>(null);
  const { reload } = read;
  const waiting = started || !!read.data?.scanning;
  useEffect(() => {
    if (!waiting) return;
    const t = setInterval(() => {
      setStarted(false);
      void reload();
    }, 3000);
    return () => clearInterval(t);
  }, [waiting, reload]);
  async function run(work: () => Promise<unknown>) {
    setError("");
    try {
      await work();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    }
  }
  const scan = async (repositoryId: string, again: boolean) => {
    if (
      await run(() =>
        api("/secret-commits/scan", "POST", { repositoryId, again }),
      )
    )
      setStarted(true);
  };
  const exclude = async (r: CommitRepository) => {
    if (
      await run(() =>
        api(`/secret-commits/repositories/${r.id}`, "PUT", {
          excluded: !r.excluded,
        }),
      )
    )
      void reload();
  };
  return (
    <Panel title="Secrets in Commits">
      <p className="help-text">
        What new commits add that looks like a secret, also one that is not in
        the inventory. Rotate it, then mark it.
      </p>
      <Loaded read={read} label="Loading commits…">
        {(data) => {
          const shown = data.items.filter((x) => all || x.status === "open");
          return (
            <>
              <ErrorBox error={error} />
              {!data.enabled && (
                <p className="notice" role="status">
                  Commits are not scanned. Turn on{" "}
                  <strong>Scan New Commits for Secrets</strong> under Settings.
                </p>
              )}
              {(data.enabled || data.items.length > 0) && (
                <>
                  <div className="form-actions">
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={all}
                        onChange={(e) => setAll(e.target.checked)}
                      />{" "}
                      Show Marked Findings
                    </label>
                    {data.enabled && (
                      <Button
                        type="button"
                        onClick={() => void scan("", false)}
                        disabled={waiting}
                      >
                        {waiting ? "Scanning" : "Scan Now"}
                      </Button>
                    )}
                  </div>
                  {shown.length === 0 ? (
                    <Status tone="good">None Found</Status>
                  ) : (
                    <CommitTable items={shown} onMark={setMark} />
                  )}
                  {data.more && (
                    <p className="help-text">
                      There are more. Mark some of these to see the rest.
                    </p>
                  )}
                </>
              )}
              {data.enabled && data.repositories.length > 0 && (
                <div className="table-scroll">
                  <table aria-label="Scanned repositories">
                    <thead>
                      <tr>
                        <th>Repository</th>
                        <th>State</th>
                        <th>Open</th>
                        <th>Last Checked</th>
                        <th>
                          <span className="sr-only">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {data.repositories.map((r) => {
                        const state = repositoryState(r, data.enabled);
                        return (
                          <tr key={r.id}>
                            <td>
                              {r.name}
                              <div className="muted">{r.branch}</div>
                            </td>
                            <td>
                              <Status tone={state.tone}>{state.text}</Status>
                            </td>
                            <td>{r.open}</td>
                            <td>
                              {r.checkedAt ? formatDateTime(r.checkedAt) : "–"}
                            </td>
                            <td>
                              {!r.excluded && (
                                <Button
                                  type="button"
                                  disabled={waiting}
                                  onClick={() => void scan(r.id, true)}
                                  aria-label={`Read ${r.name} again`}
                                >
                                  Read Again
                                </Button>
                              )}{" "}
                              <Button
                                type="button"
                                onClick={() => void exclude(r)}
                                aria-label={
                                  r.excluded
                                    ? `Scan ${r.name}`
                                    : `Leave out ${r.name}`
                                }
                              >
                                {r.excluded ? "Scan" : "Leave Out"}
                              </Button>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          );
        }}
      </Loaded>
      {mark && (
        <MarkDialog
          finding={mark}
          onClose={() => setMark(null)}
          onDone={() => {
            setMark(null);
            void reload();
          }}
        />
      )}
    </Panel>
  );
}
