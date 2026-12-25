import { lazy, Suspense, useEffect, useState, type FormEvent } from "react";
import {
  Film,
  Link2,
  Search,
  Settings2,
  ShieldAlert,
  ShieldCheck,
} from "lucide-react";
import { message } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import RowMenu from "../../components/RowMenu";
import { OpenView } from "../../lib/pagewidth";
import { confirmAction } from "../../components/ConfirmDialog";
import { usePrincipals } from "../kubernetes/Namespaces";
import {
  fetchCast,
  holdRecording,
  linkedRecording,
  loadRecording,
  loadRecordings,
  loadRecordingSettings,
  loadShares,
  recordingLink,
  removeRecording,
  saveRecordingSettings,
  shareRecording,
  stateLabel,
  unshareRecording,
  verifyRecording,
  type Integrity,
  integrityLabel,
  type RecordingSettings,
  type RecordingShare,
  type SessionRecording,
} from "./recordings-api";
import { formatBytes, formatTime, parseCast, type Cast } from "./replay";
import "./remote.css";
import { SettingScope } from "../../components/SettingsSection";

const ReplayPlayer = lazy(() => import("./ReplayPlayer"));
const GraphicalReplay = lazy(() => import("./GraphicalReplay"));

/** SessionRecordings lists the recordings the person may watch and plays
 * them. Watching is a right of its own (Watch access); every replay and
 * export is audited. */
export default function SessionRecordings({ admin }: { admin: boolean }) {
  const [list, setList] = useState<SessionRecording[] | null>(null),
    [error, setError] = useState(""),
    [query, setQuery] = useState(""),
    [open, setOpen] = useState<SessionRecording | null>(null),
    [settings, setSettings] = useState(false),
    [holding, setHolding] = useState<SessionRecording | null>(null),
    [sharing, setSharing] = useState<SessionRecording | null>(null);
  async function load(q = query) {
    try {
      setList(await loadRecordings(q));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load("");
    const linked = linkedRecording(location.hash);
    if (linked)
      loadRecording(linked)
        .then(setOpen)
        .catch(() => setError("That recording is not available to you."));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function exportCast(r: SessionRecording) {
    try {
      const text = await fetchCast(r.id, true);
      const url = URL.createObjectURL(
        new Blob([text], { type: "application/x-asciicast" }),
      );
      const a = document.createElement("a");
      a.href = url;
      a.download = `recording-${r.id}.cast`;
      a.click();
      URL.revokeObjectURL(url);
    } catch (e) {
      setError(message(e));
    }
  }
  async function remove(r: SessionRecording) {
    if (
      !(await confirmAction({
        title: "Remove Recording?",
        body: `The recording of ${r.username}'s session on ${r.name} is removed for good. The audit trail keeps a note of it.`,
        confirmLabel: "Remove Recording",
        danger: true,
      }))
    )
      return;
    try {
      await removeRecording(r.id);
      if (open?.id === r.id) setOpen(null);
      void load();
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <section className="remote-page">
      <SectionTitle
        helpDoc="remote-access"
        eyebrow="REMOTE ACCESS"
        title="Session Recordings"
        description="Recorded sessions you may watch. Every replay and download is recorded in the audit trail."
        action={
          admin ? (
            <button onClick={() => setSettings(true)}>
              <Settings2 size={16} />
              Recording Settings
            </button>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      <form
        className="remote-filters"
        role="search"
        onSubmit={(e) => {
          e.preventDefault();
          void load();
        }}
      >
        <label className="remote-search">
          <Search size={16} aria-hidden="true" />
          <span className="sr-only">Search Recordings</span>
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search by connection, target or person"
          />
        </label>
        <button>Search</button>
      </form>
      {open && (
        <Player
          recording={open}
          onClose={() => {
            setOpen(null);
            history.replaceState(null, "", "#Session%20recordings");
          }}
          onError={setError}
        />
      )}
      {list === null ? (
        !error && <p className="muted">Loading recordings…</p>
      ) : list.length === 0 ? (
        <Empty title="No Recordings">
          {admin
            ? "Turn recording on in Recording Settings, or require it on a connection."
            : "Recordings you may watch appear here."}
        </Empty>
      ) : (
        <TableWrap label="Recordings">
          <table className="remote-table">
            <thead>
              <tr>
                <th scope="col">Session</th>
                <th scope="col">Person</th>
                <th scope="col">Recorded</th>
                <th scope="col">Length</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((r) => (
                <tr key={r.id} className={open?.id === r.id ? "highlight" : ""}>
                  <td>
                    <strong className="remote-name">{r.name}</strong>
                    <small className="remote-sub">{r.target}</small>
                    <span className="remote-tags">
                      <Badge tone={r.state === "complete" ? "neutral" : "warn"}>
                        {stateLabel[r.state] ?? r.state}
                      </Badge>
                      {r.legalHold && <Badge tone="warn">Legal Hold</Badge>}
                      {r.inputRecorded && (
                        <Badge tone="neutral">Input Recorded</Badge>
                      )}
                      {r.sharedUntil && (
                        <Badge tone="neutral">
                          Shared until {formatDateTime(r.sharedUntil)}
                        </Badge>
                      )}
                    </span>
                  </td>
                  <td>{r.username}</td>
                  <td>
                    <time dateTime={r.createdAt}>
                      {formatDateTime(r.createdAt)}
                    </time>
                    {r.expiresAt && (
                      <small className="remote-sub">
                        Kept until {formatDate(r.expiresAt)}
                      </small>
                    )}
                  </td>
                  <td>
                    {formatTime(r.durationMs / 1000)}
                    <small className="remote-sub">{formatBytes(r.bytes)}</small>
                  </td>
                  <td className="remote-actions">
                    <div className="remote-actions-row">
                      <button
                        onClick={() => setOpen(r)}
                        aria-label={"Replay " + r.name}
                      >
                        <Film size={16} aria-hidden="true" />
                        Replay
                      </button>
                      <RowMenu
                        label={"More actions for " + r.name}
                        actions={[
                          {
                            label: "Download",
                            onSelect: () => void exportCast(r),
                          },
                          {
                            label: "Copy Link",
                            onSelect: () =>
                              void navigator.clipboard?.writeText(
                                recordingLink(r.id),
                              ),
                          },
                          ...(r.manage
                            ? [
                                {
                                  label: "Share",
                                  onSelect: () => setSharing(r),
                                },
                                {
                                  label: r.legalHold
                                    ? "Clear Legal Hold"
                                    : "Place Legal Hold",
                                  onSelect: () => setHolding(r),
                                },
                                {
                                  label: "Remove Recording",
                                  danger: true,
                                  disabled:
                                    r.legalHold || r.state === "recording",
                                  reason: r.legalHold
                                    ? "Clear the legal hold first"
                                    : "Still recording",
                                  onSelect: () => void remove(r),
                                },
                              ]
                            : []),
                        ]}
                      />
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {settings && <SettingsDialog onClose={() => setSettings(false)} />}
      {holding && (
        <HoldDialog
          recording={holding}
          onClose={() => setHolding(null)}
          onDone={() => {
            setHolding(null);
            void load();
          }}
        />
      )}
      {sharing && (
        <ShareDialog recording={sharing} onClose={() => setSharing(null)} />
      )}
    </section>
  );
}

function Player({
  recording,
  onClose,
  onError,
}: {
  recording: SessionRecording;
  onClose: () => void;
  onError: (e: string) => void;
}) {
  const [cast, setCast] = useState<Cast | null>(null),
    [integrity, setIntegrity] = useState<Integrity | null>(null),
    [failed, setFailed] = useState(""),
    [part, setPart] = useState(0);
  const parts = Math.max(1, recording.parts || 1);
  useEffect(() => {
    let live = true;
    verifyRecording(recording.id)
      .then((i) => live && setIntegrity(i))
      .catch((e) => live && onError(message(e)));
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [recording.id]);
  useEffect(() => {
    let live = true;
    setCast(null);
    setFailed("");
    // Long recordings load one part at a time.
    fetchCast(recording.id, false, parts > 1 ? part : undefined)
      .then((text) => live && setCast(parseCast(text)))
      .catch((e) => live && setFailed(message(e)));
    return () => {
      live = false;
    };
  }, [recording.id, part, parts]);
  return (
    <section
      className="panel terminal-panel remote-replay"
      aria-label={"Replay of " + recording.name}
    >
      <OpenView name="Session recordings/Replay" />
      <div className="terminal-toolbar">
        <div>
          <strong>{recording.name}</strong>
          <small>
            {recording.username} · {recording.target} ·{" "}
            {formatDateTime(recording.createdAt)}
          </small>
        </div>
        {integrity && (
          <span className="terminal-status" role="status">
            {integrity.status === "verified" ? (
              <ShieldCheck size={16} aria-hidden="true" />
            ) : (
              <ShieldAlert size={16} aria-hidden="true" />
            )}{" "}
            {integrityLabel[integrity.status] ?? "Does Not Match"}
          </span>
        )}
        <button onClick={onClose}>Close</button>
      </div>
      {integrity && integrity.status === "mismatch" && (
        <p className="remote-warning" role="alert">
          {integrity.problem}. The recording may have been changed after it was
          made.
        </p>
      )}
      {integrity && integrity.status === "unverified" && (
        <p className="muted" role="status">
          {integrity.problem ||
            "The session is still open. The recording is verified once it ends."}
        </p>
      )}
      {parts > 1 && (
        <div className="remote-parts">
          <label>
            Part{" "}
            <select
              value={part}
              onChange={(e) => setPart(Number(e.target.value))}
            >
              {Array.from({ length: parts }, (_, i) => (
                <option key={i} value={i}>
                  {i + 1} of {parts}
                </option>
              ))}
            </select>
          </label>
          <span className="help-text">
            This recording is long, so it plays one part at a time.
          </span>
        </div>
      )}
      {failed ? (
        <ErrorBox error={failed} stay />
      ) : !cast ? (
        <p className="muted">Loading recording…</p>
      ) : (
        <Suspense fallback={<p className="muted">Loading player…</p>}>
          {recording.protocol === "rdp" || recording.protocol === "vnc" ? (
            <GraphicalReplay cast={cast} />
          ) : (
            <ReplayPlayer cast={cast} />
          )}
        </Suspense>
      )}
    </section>
  );
}

function SettingsDialog({ onClose }: { onClose: () => void }) {
  const [s, setS] = useState<RecordingSettings | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    loadRecordingSettings()
      .then(setS)
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!s) return;
    setBusy(true);
    try {
      await saveRecordingSettings(s);
      onClose();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const num = (
    key: "retentionDays" | "maxSizeMb" | "maxHours" | "storageGb",
    label: string,
    min: number,
    maxValue: number,
  ) =>
    s && (
      <Field label={label}>
        <input
          type="number"
          min={min}
          max={maxValue}
          required
          value={s[key]}
          onChange={(e) => setS({ ...s, [key]: Number(e.target.value) })}
        />
      </Field>
    );
  return (
    <Modal title="Recording Settings" onClose={onClose}>
      {!s ? (
        error ? (
          <ErrorBox error={error} />
        ) : (
          <p className="muted">Loading…</p>
        )
      ) : (
        <form onSubmit={save}>
          <SettingScope scope="workspace" value={s} />
          <Field label="Record Sessions">
            <select
              value={s.mode}
              onChange={(e) =>
                setS({
                  ...s,
                  mode: e.target.value as RecordingSettings["mode"],
                })
              }
            >
              <option value="off">Off</option>
              <option value="on">On</option>
              <option value="required">Required</option>
            </select>
          </Field>
          <p className="help-text">
            Required refuses a session that cannot be recorded and ends one
            whose recording stops. A connection can also require recording on
            its own.
          </p>
          <label className="check">
            <input
              type="checkbox"
              checked={s.allTerminals}
              onChange={(e) => setS({ ...s, allTerminals: e.target.checked })}
            />
            Apply To Every Terminal
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={s.recordInput}
              onChange={(e) => setS({ ...s, recordInput: e.target.checked })}
            />
            Record Typed Input
          </label>
          {s.recordInput && (
            <p className="remote-warning">
              Typed input can hold passwords. Known Credential values and
              recognised secrets are masked, but a password typed at a prompt
              may be stored.
            </p>
          )}
          {num("retentionDays", "Keep For (Days)", 1, 3650)}
          {num("maxSizeMb", "Largest Recording (MB)", 1, 1024)}
          {num("maxHours", "Longest Recording (Hours)", 1, 72)}
          {num("storageGb", "Storage For All Recordings (GB)", 1, 4096)}
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button className="primary" disabled={busy}>
              Save Settings
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

function HoldDialog({
  recording,
  onClose,
  onDone,
}: {
  recording: SessionRecording;
  onClose: () => void;
  onDone: () => void;
}) {
  const placing = !recording.legalHold;
  const [reason, setReason] = useState(""),
    [error, setError] = useState("");
  return (
    <Modal
      title={placing ? "Place Legal Hold" : "Clear Legal Hold"}
      onClose={onClose}
    >
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          try {
            await holdRecording(recording.id, placing, reason);
            onDone();
          } catch (err) {
            setError(message(err));
          }
        }}
      >
        <p>
          {placing
            ? "A held recording is kept past retention and cannot be removed."
            : `Held because: ${recording.holdReason}. Once cleared, retention applies again.`}
        </p>
        {placing && (
          <Field label="Reason" required>
            <input
              value={reason}
              required
              maxLength={500}
              onChange={(e) => setReason(e.target.value)}
            />
          </Field>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary">
            {placing ? "Place Hold" : "Clear Hold"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ShareDialog({
  recording,
  onClose,
}: {
  recording: SessionRecording;
  onClose: () => void;
}) {
  const principals = usePrincipals();
  const people = principals.people;
  const [shares, setShares] = useState<RecordingShare[]>([]),
    [user, setUser] = useState(""),
    [hours, setHours] = useState(24),
    [error, setError] = useState("");
  const load = () =>
    loadShares(recording.id)
      .then(setShares)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [recording.id]);
  return (
    <Modal title="Share Recording" onClose={onClose}>
      <p className="help-text">
        The person can watch this recording through its link until the share
        ends, without Watch access. Viewing still needs them to sign in.
      </p>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          try {
            await shareRecording(
              recording.id,
              user.replace(/^user:/, ""),
              hours,
            );
            setUser("");
            setError("");
            void load();
          } catch (err) {
            setError(message(err));
          }
        }}
      >
        <Field label="Person" required>
          <select
            value={user}
            required
            onChange={(e) => setUser(e.target.value)}
          >
            <option value="">Choose a Person</option>
            {people.map((p) => (
              <option key={p.value} value={p.value}>
                {p.label}
              </option>
            ))}
          </select>
        </Field>
        <Field label="For (Hours)" required>
          <input
            type="number"
            min={1}
            max={168}
            required
            value={hours}
            onChange={(e) => setHours(Number(e.target.value))}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button
            type="button"
            onClick={() =>
              void navigator.clipboard?.writeText(recordingLink(recording.id))
            }
          >
            <Link2 size={16} />
            Copy Link
          </button>
          <button className="primary">Share</button>
        </div>
      </form>
      {shares.length > 0 && (
        <ul className="remote-share-list" aria-label="Shared with">
          {shares.map((s) => (
            <li key={s.id}>
              <span>
                {s.username || s.userId} until {formatDateTime(s.expiresAt)}
              </span>
              <button
                onClick={() =>
                  void unshareRecording(recording.id, s.id).then(load)
                }
                aria-label={"Stop sharing with " + (s.username || s.userId)}
              >
                Stop Sharing
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="form-actions">
        <button onClick={onClose}>Done</button>
      </div>
    </Modal>
  );
}
