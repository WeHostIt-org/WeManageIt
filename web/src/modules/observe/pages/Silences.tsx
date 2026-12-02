// Silences (#observe/silences): stop alerts whose labels match from
// notifying for a while. Create with a matcher editor that previews how
// many current instances it matches; list; edit; expire.
import { useEffect, useMemo, useState } from "react";
import { Plus, X } from "lucide-react";
import { allows, api, message, type User } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import {
  Ago,
  Panel,
  ResourceHeader,
  Status,
  type Tone,
} from "../../../components/workspace";
import { hashParams, loadFolders, type Folder } from "./api";
import { LiveForm, useLiveForm, useLoad } from "./common";
import { stateTone, type Rule } from "./AlertRules";

type Matcher = { name: string; op: string; value: string };
type Silence = {
  id: string;
  matchers: Matcher[];
  startsAt: string;
  endsAt: string;
  comment: string;
  folderId: string;
  createdBy: string;
  createdAt: string;
  expiredAt?: string;
  state: "active" | "pending" | "expired";
};
type Instance = {
  fingerprint: string;
  labels: Record<string, string>;
  state: string;
  rule: string;
};

const silenceTone: Record<Silence["state"], [Tone, string]> = {
  active: ["good", "Active"],
  pending: ["neutral", "Starts later"],
  expired: ["unknown", "Expired"],
};

export function matches(ms: Matcher[], labels: Record<string, string>) {
  return ms.every((m) => {
    const v = labels[m.name] ?? "";
    try {
      switch (m.op) {
        case "=":
          return v === m.value;
        case "!=":
          return v !== m.value;
        case "=~":
          return new RegExp("^(?:" + m.value + ")$").test(v);
        case "!~":
          return !new RegExp("^(?:" + m.value + ")$").test(v);
      }
    } catch {
      return false;
    }
    return false;
  });
}

// useInstances reads the current instances of rules that have any.
function useInstances() {
  const [list, setList] = useState<Instance[] | null>(null);
  const load = () =>
    api<Rule[]>("/observe/rules")
      .then(async (rules) => {
        const busy = rules
          .filter((r) => Object.values(r.state ?? {}).some((n) => n > 0))
          .slice(0, 60);
        const all = await Promise.all(
          busy.map((r) =>
            api<Omit<Instance, "rule">[]>(`/observe/rules/${r.uid}/state`)
              .then((xs) => xs.map((x) => ({ ...x, rule: r.title })))
              .catch(() => [] as Instance[]),
          ),
        );
        setList(all.flat());
      })
      .catch(() => setList([]));
  useEffect(() => {
    void load();
  }, []);
  // Instances come and go as rules evaluate.
  useLive(["api:/observe/rules"], load, { poll: 60_000 });
  return list;
}

export default function Silences({ user }: { user: User }) {
  const canWrite = allows(user.role, "operator");
  const silences = useLoad(() => api<Silence[]>("/observe/silences"), [], {
    keys: ["api:/observe/silences"],
  });
  const folders = useLoad(loadFolders, [], {
    keys: ["api:/dashboard-folders"],
  });
  const [editing, setEditing] = useState<Silence | "new" | null>(() =>
    hashParams().get("new") ? "new" : null,
  );
  const [showExpired, setShowExpired] = useState(false);
  const [error, setError] = useState("");
  const expire = (s: Silence) =>
    api(`/observe/silences/${s.id}`, "DELETE")
      .then(() => silences.reload())
      .catch((e) => setError(message(e)));
  const list = (silences.data ?? []).filter(
    (s) => showExpired || s.state !== "expired",
  );
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Silences" }]}
        title="Silences"
        meta="Alerts whose labels match a silence keep their state but do not notify"
        actions={
          canWrite && (
            <button
              type="button"
              className="primary"
              onClick={() => setEditing("new")}
            >
              <Plus size={16} aria-hidden="true" /> New Silence
            </button>
          )
        }
      />
      <ErrorBox error={error || silences.error} />
      <label className="check">
        <input
          type="checkbox"
          checked={showExpired}
          onChange={(e) => setShowExpired(e.target.checked)}
        />
        Show expired silences
      </label>
      {silences.data && list.length === 0 && (
        <Empty
          title="No Silences"
          action={
            canWrite ? (
              <button type="button" onClick={() => setEditing("new")}>
                New Silence
              </button>
            ) : undefined
          }
        >
          Create one to quiet alerts during planned work. Maintenance windows on
          rules do this on a schedule.
        </Empty>
      )}
      {list.length > 0 && (
        <Panel title="Silences" meta={String(list.length)} flush>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Silences"
          >
            <table className="ox-table">
              <thead>
                <tr>
                  <th scope="col">Matchers</th>
                  <th scope="col">State</th>
                  <th scope="col">Window</th>
                  <th scope="col">Comment</th>
                  <th scope="col">Created by</th>
                  {canWrite && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {list.map((s) => {
                  const [tone, word] = silenceTone[s.state] ?? [
                    "neutral",
                    s.state,
                  ];
                  return (
                    <tr key={s.id}>
                      <th scope="row">
                        <code>
                          {s.matchers
                            .map((m) => `${m.name}${m.op}"${m.value}"`)
                            .join(", ")}
                        </code>
                      </th>
                      <td>
                        <Status tone={tone}>{word}</Status>
                      </td>
                      <td>
                        {new Date(s.startsAt).toLocaleString()} to{" "}
                        {new Date(s.endsAt).toLocaleString()}
                        <span className="ox-detail">
                          {s.state === "active" ? (
                            <Ago at={s.endsAt} prefix="Ends " />
                          ) : s.state === "pending" ? (
                            <Ago at={s.startsAt} prefix="Starts " />
                          ) : (
                            ""
                          )}
                        </span>
                      </td>
                      <td>{s.comment}</td>
                      <td>{s.createdBy}</td>
                      {canWrite && (
                        <td>
                          {s.state !== "expired" && (
                            <div className="button-row">
                              <button
                                type="button"
                                onClick={() => setEditing(s)}
                              >
                                Edit
                              </button>
                              <button
                                type="button"
                                onClick={() => void expire(s)}
                              >
                                Expire
                              </button>
                            </div>
                          )}
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {editing && (
        <SilenceForm
          silence={editing === "new" ? null : editing}
          latest={
            editing === "new"
              ? null
              : silences.data?.find((s) => s.id === editing.id)
          }
          folders={folders.data ?? []}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void silences.reload();
          }}
        />
      )}
    </div>
  );
}

const local = (d: Date) => {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
};

export function SilenceForm({
  silence,
  latest = silence,
  folders,
  onClose,
  onSaved,
  initial,
}: {
  silence: Silence | null;
  /** latest is the silence as it is now, undefined once deleted. */
  latest?: Silence | null;
  folders: Folder[];
  onClose: () => void;
  onSaved: () => void;
  initial?: Matcher[];
}) {
  const [matchers, setMatchers] = useState<Matcher[]>(
    silence?.matchers ?? initial ?? [{ name: "alertname", op: "=", value: "" }],
  );
  const [starts, setStarts] = useState(
    local(silence ? new Date(silence.startsAt) : new Date()),
  );
  const [ends, setEnds] = useState(
    local(
      silence ? new Date(silence.endsAt) : new Date(Date.now() + 2 * 3600_000),
    ),
  );
  const [comment, setComment] = useState(silence?.comment ?? "");
  const [folderId, setFolder] = useState(silence?.folderId ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const live = useLiveForm(latest, {
    values: { matchers, starts, ends, comment, folderId },
    init: (s: Silence) => ({
      matchers: s.matchers,
      starts: local(new Date(s.startsAt)),
      ends: local(new Date(s.endsAt)),
      comment: s.comment,
      folderId: s.folderId ?? "",
    }),
    apply: (v) => {
      setMatchers(v.matchers);
      setStarts(v.starts);
      setEnds(v.ends);
      setComment(v.comment);
      setFolder(v.folderId);
    },
    version: (s) => [s.matchers, s.startsAt, s.endsAt, s.comment, s.folderId],
  });
  const instances = useInstances();
  const matched = useMemo(
    () =>
      (instances ?? []).filter(
        (i) =>
          matchers.some((m) => m.name) &&
          matches(
            matchers.filter((m) => m.name),
            { ...i.labels, alertname: i.labels.alertname ?? i.rule },
          ),
      ),
    [instances, matchers],
  );
  const labelNames = useMemo(
    () =>
      [
        ...new Set(
          (instances ?? [])
            .flatMap((i) => Object.keys(i.labels))
            .concat("alertname"),
        ),
      ].sort(),
    [instances],
  );
  const save = () => {
    setBusy(true);
    setError("");
    const body = {
      matchers: matchers.filter((m) => m.name),
      startsAt: new Date(starts).toISOString(),
      endsAt: new Date(ends).toISOString(),
      comment,
      folderId,
    };
    (silence
      ? api(`/observe/silences/${silence.id}`, "PUT", body)
      : api("/observe/silences", "POST", body)
    )
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      title={silence ? "Edit Silence" : "New Silence"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <fieldset className="ox-pairs">
          <legend>Matchers: every one must match</legend>
          <datalist id="silence-labels">
            {labelNames.map((n) => (
              <option key={n} value={n} />
            ))}
          </datalist>
          {matchers.map((m, i) => (
            <div className="ox-pair" key={i}>
              <input
                aria-label={`Label of matcher ${i + 1}`}
                list="silence-labels"
                value={m.name}
                placeholder="label"
                onChange={(e) =>
                  setMatchers(
                    matchers.map((x, j) =>
                      j === i ? { ...x, name: e.target.value } : x,
                    ),
                  )
                }
              />
              <select
                aria-label={`Operator of matcher ${i + 1}`}
                value={m.op}
                onChange={(e) =>
                  setMatchers(
                    matchers.map((x, j) =>
                      j === i ? { ...x, op: e.target.value } : x,
                    ),
                  )
                }
              >
                <option value="=">equals</option>
                <option value="!=">does not equal</option>
                <option value="=~">matches the pattern</option>
                <option value="!~">does not match the pattern</option>
              </select>
              <input
                aria-label={`Value of matcher ${i + 1}`}
                value={m.value}
                onChange={(e) =>
                  setMatchers(
                    matchers.map((x, j) =>
                      j === i ? { ...x, value: e.target.value } : x,
                    ),
                  )
                }
              />
              <button
                type="button"
                className="icon-button"
                aria-label={`Remove matcher ${i + 1}`}
                onClick={() => setMatchers(matchers.filter((_, j) => j !== i))}
              >
                <X size={16} />
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setMatchers([...matchers, { name: "", op: "=", value: "" }])
            }
          >
            <Plus size={16} aria-hidden="true" /> Add a Matcher
          </button>
        </fieldset>
        <p aria-live="polite">
          {instances === null ? (
            <span className="muted">Checking current alert instances…</span>
          ) : matched.length ? (
            <Status tone="warn">
              Matches {matched.length} current{" "}
              {matched.length === 1 ? "instance" : "instances"}
            </Status>
          ) : (
            <Status tone="neutral">Matches no current instance</Status>
          )}
        </p>
        {matched.length > 0 && (
          <ul className="ox-plain ox-small">
            {matched.slice(0, 10).map((i) => (
              <li key={i.fingerprint}>
                {i.rule}:{" "}
                {Object.entries(i.labels)
                  .map(([k, v]) => `${k}=${v}`)
                  .join(", ")}{" "}
                ({stateTone[i.state]?.[1] ?? i.state})
              </li>
            ))}
          </ul>
        )}
        <div className="ox-grid">
          <Field label="Starts">
            <input
              type="datetime-local"
              value={starts}
              onChange={(e) => setStarts(e.target.value)}
              required
            />
          </Field>
          <Field label="Ends">
            <input
              type="datetime-local"
              value={ends}
              onChange={(e) => setEnds(e.target.value)}
              required
            />
          </Field>
          <Field
            label="Folder"
            hint="The silence applies to rules in this folder; General applies everywhere you may silence."
          >
            <select
              value={folderId}
              onChange={(e) => setFolder(e.target.value)}
            >
              <option value="">General</option>
              {folders.map((f) => (
                <option key={f.id} value={f.id}>
                  {f.title}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <div className="button-row">
          {[1, 2, 8, 24].map((h) => (
            <button
              type="button"
              key={h}
              onClick={() =>
                setEnds(
                  local(new Date(new Date(starts).getTime() + h * 3600_000)),
                )
              }
            >
              {h} {h === 1 ? "Hour" : "Hours"}
            </button>
          ))}
        </div>
        <Field label="Comment">
          <textarea
            rows={2}
            value={comment}
            onChange={(e) => setComment(e.target.value)}
            required
          />
        </Field>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button
            type="submit"
            className="primary"
            disabled={busy || !matchers.some((m) => m.name)}
          >
            {busy
              ? "Saving…"
              : silence
                ? "Save the Silence"
                : "Create the Silence"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
