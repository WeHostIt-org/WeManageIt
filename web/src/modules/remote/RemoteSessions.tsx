import { lazy, Suspense, useEffect, useState } from "react";
import {
  ExternalLink,
  Eye,
  Film,
  Keyboard,
  Power,
  RefreshCw,
  Users,
  X,
} from "lucide-react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { poll } from "../../lib/poll";
import { OpenView } from "../../lib/pagewidth";
import { usePrincipals } from "../kubernetes/Namespaces";
import type { ConnectionState } from "../terminals/TerminalView";
import {
  addTypist,
  loadSessions,
  loadTeleportSessions,
  removeTypist,
  teleportLink,
  terminateSession,
  watchPath,
  type RemoteSession,
  type TeleportSession,
} from "./recordings-api";
import { formatTime } from "./replay";
import "./remote.css";

const TerminalView = lazy(() => import("../terminals/TerminalView"));
const GraphicalView = lazy(() => import("./GraphicalView"));

type Filter = "" | "live" | "ended";

/** RemoteSessions lists Remote Access sessions, live and ended. People
 * with Watch access can watch a live session (read only, unless its owner
 * lets them type); owners choose who may type; administrators can end one.
 * Platform administrators also see Teleport sessions. */
export default function RemoteSessions({
  onReplay,
}: {
  onReplay: (recording: string) => void;
}) {
  const [list, setList] = useState<RemoteSession[] | null>(null),
    [error, setError] = useState(""),
    [filter, setFilter] = useState<Filter>(""),
    [watching, setWatching] = useState<RemoteSession | null>(null),
    [watchState, setWatchState] = useState<ConnectionState>("connecting"),
    [ending, setEnding] = useState<RemoteSession | null>(null),
    [sharing, setSharing] = useState<RemoteSession | null>(null),
    [teleport, setTeleport] = useState<TeleportSession[] | null>(null);
  async function load() {
    try {
      setList(await loadSessions(filter));
      setError("");
    } catch (e) {
      setError(message(e));
    }
    // Teleport sessions show to platform administrators only; anyone else
    // gets 404 and the section stays hidden.
    loadTeleportSessions(filter === "live")
      .then((t) =>
        setTeleport(filter === "ended" ? t.filter((x) => x.endedAt) : t),
      )
      .catch(() => setTeleport(null));
  }
  useEffect(() => {
    void load();
    return poll(load, 15000);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [filter]);

  return (
    <section className="remote-page">
      <SectionTitle
        helpDoc="remote-access"
        eyebrow="REMOTE ACCESS"
        title="Remote Sessions"
        description="Sessions opened from Remote Connections, and other terminals that were recorded."
        action={
          <button onClick={() => void load()}>
            <RefreshCw size={16} />
            Refresh
          </button>
        }
      />
      <ErrorBox error={error} />
      <div className="remote-filters" role="group" aria-label="Show">
        {(
          [
            ["", "All Sessions"],
            ["live", "Live"],
            ["ended", "Ended"],
          ] as [Filter, string][]
        ).map(([id, label]) => (
          <button
            key={id || "all"}
            className={filter === id ? "primary" : ""}
            aria-pressed={filter === id}
            onClick={() => setFilter(id)}
          >
            {label}
          </button>
        ))}
      </div>
      {list === null ? (
        !error && <p className="muted">Loading sessions…</p>
      ) : list.length === 0 ? (
        <Empty title="No Sessions">
          Sessions appear here when someone opens a Remote Connection.
        </Empty>
      ) : (
        <TableWrap label="Sessions">
          <table className="remote-table">
            <thead>
              <tr>
                <th scope="col">Connection</th>
                <th scope="col">Person</th>
                <th scope="col">Started</th>
                <th scope="col">State</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((s) => (
                <tr key={s.id}>
                  <td>
                    <strong className="remote-name">{s.name}</strong>
                    <small className="remote-sub">{s.target}</small>
                  </td>
                  <td>{s.username}</td>
                  <td>
                    <time dateTime={s.startedAt}>
                      {formatDateTime(s.startedAt)}
                    </time>
                  </td>
                  <td>
                    <span className="remote-tags">
                      {s.live ? (
                        <Badge tone="good">Live</Badge>
                      ) : (
                        <Badge tone="neutral">
                          {s.endedAt
                            ? "Ended after " +
                              formatTime(
                                (Date.parse(s.endedAt) -
                                  Date.parse(s.startedAt)) /
                                  1000,
                              )
                            : "Ended"}
                        </Badge>
                      )}
                      {s.recorded && <Badge tone="warn">Recorded</Badge>}
                      {s.typists && s.typists.length > 0 && (
                        <Badge tone="warn">
                          Others Typing:{" "}
                          {s.typists.map((t) => t.name).join(", ")}
                        </Badge>
                      )}
                    </span>
                    {s.endReason && !s.live && (
                      <small className="remote-sub">{s.endReason}</small>
                    )}
                    {s.elsewhere && s.note && (
                      <small className="remote-sub">{s.note}</small>
                    )}
                  </td>
                  <td className="remote-actions">
                    <div className="remote-actions-row">
                      {s.canWatch && s.live && (
                        <button
                          onClick={() => {
                            setWatchState("connecting");
                            setWatching(s);
                          }}
                          aria-label={
                            s.canType
                              ? "Join " + s.name + " And Type"
                              : "Watch " + s.name + " Live"
                          }
                        >
                          {s.canType ? (
                            <Keyboard size={16} aria-hidden="true" />
                          ) : (
                            <Eye size={16} aria-hidden="true" />
                          )}
                          {s.canType ? "Join And Type" : "Watch"}
                        </button>
                      )}
                      {s.canShare && s.live && (
                        <button
                          onClick={() => setSharing(s)}
                          aria-label={"Share Typing in " + s.name}
                        >
                          <Users size={16} aria-hidden="true" />
                          Share Typing
                        </button>
                      )}
                      {s.recordingId && (
                        <button
                          onClick={() => onReplay(s.recordingId!)}
                          aria-label={"Replay " + s.name}
                        >
                          <Film size={16} aria-hidden="true" />
                          Replay
                        </button>
                      )}
                      {s.canTerminate && (
                        <button
                          className="danger"
                          onClick={() => setEnding(s)}
                          aria-label={"End Session on " + s.name}
                        >
                          <Power size={16} aria-hidden="true" />
                          End Session
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {watching && <OpenView name="Remote sessions/Watch" />}
      {watching && (
        <section
          className="panel terminal-panel remote-watch"
          aria-label={"Watching " + watching.name}
        >
          <div className="terminal-toolbar">
            <div>
              <strong>{watching.name}</strong>
              <small>
                {watching.username} · {watching.target}
              </small>
            </div>
            <span className="terminal-status" role="status">
              {watchState === "connected" &&
                (watching.canType
                  ? "Joined: you may type, and everyone sees who does"
                  : "Watching, read only")}
              {watchState === "connecting" && "Connecting…"}
              {watchState === "ended" && "Session ended"}
              {watchState === "closed" && "Disconnected"}
            </span>
            <button onClick={() => setWatching(null)}>
              <X size={16} />
              Stop Watching
            </button>
          </div>
          <Suspense fallback={<p className="muted">Loading terminal…</p>}>
            {watching.protocol === "rdp" || watching.protocol === "vnc" ? (
              <GraphicalView
                id={watching.terminalId}
                name={watching.name}
                path={watchPath(watching.id)}
                readOnly
                onState={(state) => setWatchState(state)}
              />
            ) : (
              <TerminalView
                id={watching.terminalId}
                attempt={0}
                path={watchPath(watching.id)}
                readOnly={!watching.canType}
                onState={(state) => setWatchState(state)}
              />
            )}
          </Suspense>
        </section>
      )}
      {teleport && teleport.length > 0 && <TeleportSessions list={teleport} />}
      {sharing && (
        <ShareTyping
          session={sharing}
          onClose={() => {
            setSharing(null);
            void load();
          }}
        />
      )}
      {ending && (
        <EndSession
          session={ending}
          onClose={() => setEnding(null)}
          onDone={() => {
            setEnding(null);
            void load();
          }}
        />
      )}
    </section>
  );
}

function EndSession({
  session,
  onClose,
  onDone,
}: {
  session: RemoteSession;
  onClose: () => void;
  onDone: () => void;
}) {
  const [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <Modal title="End Session" onClose={onClose}>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          try {
            await terminateSession(session.id, reason);
            onDone();
          } catch (err) {
            setError(message(err));
            setBusy(false);
          }
        }}
      >
        <p>
          This ends {session.username}&rsquo;s session on {session.name} now.
          Anything running in it stops.
        </p>
        <Field label="Reason">
          <input
            value={reason}
            maxLength={500}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="danger" disabled={busy}>
            End Session
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** ShareTyping lets the owner of a live terminal session choose who else
 * may type in it, and take it back at once. */
function ShareTyping({
  session,
  onClose,
}: {
  session: RemoteSession;
  onClose: () => void;
}) {
  const people = usePrincipals().people;
  const [typists, setTypists] = useState(session.typists ?? []),
    [user, setUser] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const nameOf = (value: string) =>
    people.find((p) => p.value === value)?.label ?? value.replace(/^user:/, "");
  return (
    <Modal title="Share Typing" onClose={onClose}>
      <p className="help-text">
        The person types in this session through its watch view, as long as they
        have Watch access to {session.name}, may open it now, and every access
        policy allows shared typing. Everyone in the session sees who may type,
        and the recording marks who typed. Up to three people.
      </p>
      {typists.length > 0 ? (
        <ul className="remote-typists" aria-label="People Who May Type">
          {typists.map((t) => (
            <li key={t.id}>
              <span>{t.name}</span>
              <button
                className="danger"
                disabled={busy}
                onClick={async () => {
                  setBusy(true);
                  try {
                    await removeTypist(session.id, t.id);
                    setTypists((list) => list.filter((x) => x.id !== t.id));
                    setError("");
                  } catch (err) {
                    setError(message(err));
                  } finally {
                    setBusy(false);
                  }
                }}
                aria-label={"Stop " + t.name + " Typing"}
              >
                <X size={16} aria-hidden="true" />
                Stop Typing
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="muted">Only you type in this session.</p>
      )}
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          const id = user.trim().replace(/^user:/, "");
          if (!id) return;
          setBusy(true);
          try {
            await addTypist(session.id, id);
            setTypists((list) => [...list, { id, name: nameOf(user) }]);
            setUser("");
            setError("");
          } catch (err) {
            setError(message(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <Field label="Person" required>
          {people.length > 0 ? (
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
          ) : (
            <input
              value={user}
              required
              placeholder="The person's user ID"
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => setUser(e.target.value)}
            />
          )}
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Done
          </button>
          <button className="primary" disabled={busy || typists.length >= 3}>
            Let Them Type
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** TeleportSessions lists the sessions of connected Teleport clusters.
 * They run under Teleport's own controls and replay in Teleport. */
function TeleportSessions({ list }: { list: TeleportSession[] }) {
  return (
    <section aria-label="Teleport Sessions" className="remote-main">
      <h3>Teleport Sessions</h3>
      <p className="help-text">
        From the audit logs of connected Teleport clusters. Teleport applies its
        own access, recording and limits to them; they replay in Teleport.
      </p>
      <TableWrap label="Teleport Sessions">
        <table className="remote-table">
          <thead>
            <tr>
              <th scope="col">Target</th>
              <th scope="col">Person</th>
              <th scope="col">Started</th>
              <th scope="col">State</th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {list.map((s) => {
              const link = teleportLink(s.recordingUrl);
              return (
                <tr key={s.connection + s.id}>
                  <td>
                    <strong className="remote-name">
                      {s.login}@{s.node}
                    </strong>
                    <small className="remote-sub">{s.connectionName}</small>
                  </td>
                  <td>
                    {s.user}
                    {s.impersonator && (
                      <small className="remote-sub">As {s.impersonator}</small>
                    )}
                  </td>
                  <td>
                    <time dateTime={s.startedAt}>
                      {formatDateTime(s.startedAt)}
                    </time>
                  </td>
                  <td>
                    {s.endedAt ? (
                      <Badge tone="neutral">Ended</Badge>
                    ) : (
                      <Badge tone="good">Live</Badge>
                    )}
                  </td>
                  <td className="remote-actions">
                    {link && (
                      <a
                        className="button"
                        href={link}
                        target="_blank"
                        rel="noopener noreferrer"
                        aria-label={
                          "Open " + s.login + "@" + s.node + " In Teleport"
                        }
                      >
                        <ExternalLink size={16} aria-hidden="true" />
                        Open In Teleport
                      </a>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
    </section>
  );
}
