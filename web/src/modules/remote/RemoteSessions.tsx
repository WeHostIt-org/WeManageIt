import { lazy, Suspense, useEffect, useState } from "react";
import { Eye, Film, Power, RefreshCw, X } from "lucide-react";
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
import type { ConnectionState } from "../terminals/TerminalView";
import {
  loadSessions,
  terminateSession,
  watchPath,
  type RemoteSession,
} from "./recordings-api";
import { formatTime } from "./replay";
import "./remote.css";

const TerminalView = lazy(() => import("../terminals/TerminalView"));

type Filter = "" | "live" | "ended";

/** RemoteSessions lists Remote Access sessions, live and ended. People
 * with Watch access can watch a live session (read only); administrators
 * can end one. */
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
    [ending, setEnding] = useState<RemoteSession | null>(null);
  async function load() {
    try {
      setList(await loadSessions(filter));
      setError("");
    } catch (e) {
      setError(message(e));
    }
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
                    </span>
                    {s.endReason && !s.live && (
                      <small className="remote-sub">{s.endReason}</small>
                    )}
                    {s.elsewhere && s.note && (
                      <small className="remote-sub help-text">{s.note}</small>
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
                          aria-label={"Watch " + s.name + " Live"}
                        >
                          <Eye size={16} aria-hidden="true" />
                          Watch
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
              {watchState === "connected" && "Watching, read only"}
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
            <TerminalView
              id={watching.terminalId}
              attempt={0}
              path={watchPath(watching.id)}
              readOnly
              onState={(state) => setWatchState(state)}
            />
          </Suspense>
        </section>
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
