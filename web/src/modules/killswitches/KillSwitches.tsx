// Kill Switches (docs/KILL-SWITCHES.md): Kill All, every kill switch, what
// a stop could not end, and the log. Administrators only.
import { useCallback, useEffect, useRef, useState } from "react";
import { OctagonX } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";
import { pageHash, type Page } from "../../lib/workspaces";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { killSwitchesChanged } from "./KillSwitchBanner";
import {
  eventText,
  headline,
  tally,
  type Switch,
  type View,
  type Work,
} from "./model";
import "./killswitches.css";

// armedFor is how long the first press of Kill All waits for the second.
const armedFor = 5000;

export default function KillSwitches() {
  const [v, setV] = useState<View | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [resuming, setResuming] = useState<string[] | null>(null);
  const load = useCallback(async () => {
    try {
      setV(await api<View>("/kill-switches"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => void load(), [load]);
  useLive(["api:/kill-switches", "api:/ai", "api:/cloud"], load);
  // While work is ending the page follows it closely; otherwise the counts
  // of what runs are refreshed now and then.
  const ending = !!v?.current?.work.length;
  useEffect(
    () => poll(() => void load(), ending ? 2000 : 15000),
    [load, ending],
  );

  async function send(path: string, method: "POST" | "PUT", body: unknown) {
    setV(await api<View>("/kill-switches" + path, method, body));
    setError("");
    killSwitchesChanged();
  }
  async function stop(body: { all: true } | { switches: string[] }) {
    setBusy("all" in body ? "all" : body.switches[0]);
    try {
      await send("/stop", "POST", body);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function stopAnyway(w: Work) {
    if (
      !(await confirmAction({
        title: `Stop “${w.label}” Anyway?`,
        body: w.why || "It stops where it is now.",
        confirmLabel: "Stop Anyway",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/jobs/${w.jobId}/cancel`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }

  const main = v?.switches.filter((s) => s.inAll) ?? [];
  const other = v?.switches.filter((s) => !s.inAll) ?? [];
  const table = (list: Switch[]) => (
    <SwitchTable
      list={list}
      busy={busy}
      onStop={(id) => void stop({ switches: [id] })}
      onResume={(id) => setResuming([id])}
    />
  );
  return (
    <section className="page kill-switches">
      <SectionTitle
        helpDoc="kill-switches"
        eyebrow="Security & Access"
        title="Kill Switches"
        description="Stop things fast when something is wrong. Monitoring, alerts and sign-in always keep working."
      />
      <ErrorBox error={error} />
      {v && (
        <>
          {!v.allStopped && (
            <KillAll
              counts={main}
              busy={busy === "all"}
              onKill={() => void stop({ all: true })}
            />
          )}
          {v.current && (
            <CurrentStop
              v={v}
              current={v.current}
              onResume={() =>
                setResuming(main.filter((s) => s.stopped).map((s) => s.id))
              }
              onReason={async (reason) =>
                send(`/events/${v.current!.id}/reason`, "PUT", { reason })
              }
            />
          )}
          {!!v.current?.work.length && (
            <Panel title="Needs Your Eyes" flush>
              <TableWrap label="Work that has not stopped">
                <table className="kill-table" data-cards>
                  <thead>
                    <tr>
                      <th scope="col">Work</th>
                      <th scope="col">State</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {v.current.work.map((w) => (
                      <tr key={w.jobId}>
                        <th scope="row" data-primary>
                          {w.label}
                          <small>
                            Started by {w.actor}
                            {w.startedAt && (
                              <>
                                {" "}
                                <Ago at={w.startedAt} />
                              </>
                            )}
                          </small>
                        </th>
                        <td data-label="State">
                          <WorkState w={w} />
                        </td>
                        <td data-actions="row" className="kill-actions">
                          <a href={`#Executions?job=${w.jobId}`}>
                            Open Execution
                          </a>
                          {w.canStop && (
                            <button
                              type="button"
                              className="danger"
                              onClick={() => void stopAnyway(w)}
                            >
                              {w.state === "finishing"
                                ? "Stop Anyway…"
                                : "Stop Again…"}
                            </button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </Panel>
          )}
          <Panel
            title="Stopped by Kill All"
            meta="Each also works on its own"
            flush
          >
            {table(main)}
          </Panel>
          {other.length > 0 && (
            <Panel
              title="Other Switches"
              meta="Kill All leaves these alone"
              flush
            >
              {table(other)}
            </Panel>
          )}
          <Log
            v={v}
            onReason={(id, reason) =>
              send(`/events/${id}/reason`, "PUT", { reason })
            }
          />
        </>
      )}
      {v && resuming && (
        <Resume
          list={v.switches.filter((s) => s.stopped)}
          picked={resuming}
          onClose={() => setResuming(null)}
          onResume={async (switches, reason) => {
            await send("/resume", "POST", { switches, reason });
            setResuming(null);
          }}
        />
      )}
    </section>
  );
}

/** KillAll is pressed twice: the first press arms it for five seconds. */
function KillAll({
  counts,
  busy,
  onKill,
}: {
  counts: Switch[];
  busy: boolean;
  onKill: () => void;
}) {
  const [armed, setArmed] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  function press() {
    clearTimeout(timer.current);
    if (armed) {
      setArmed(false);
      onKill();
      return;
    }
    setArmed(true);
    timer.current = setTimeout(() => setArmed(false), armedFor);
  }
  return (
    <section className="rpanel kill-all" aria-labelledby="kill-all-title">
      <div className="kill-all-text">
        <h2 id="kill-all-title">Stop Everything</h2>
        <p>
          Blocks new AI, automation and agent work at once, and tells what is
          running to stop. You give the reason afterwards.
        </p>
        <dl className="kill-counts">
          {counts.map((s) => (
            <div key={s.id}>
              <dt>{s.id === "ai" ? "AI Replies" : s.title}</dt>
              <dd>{s.running}</dd>
            </div>
          ))}
        </dl>
      </div>
      <button
        type="button"
        className={armed ? "kill-button armed" : "kill-button"}
        disabled={busy}
        onClick={press}
      >
        <b>
          <OctagonX size={28} aria-hidden="true" />
          {busy ? "Stopping…" : armed ? "Press Again" : "Kill All"}
        </b>
        <span aria-live="polite">
          {armed
            ? "Stops everything. Resets in 5 seconds."
            : "Press twice to stop everything"}
        </span>
      </button>
    </section>
  );
}

function CurrentStop({
  v,
  current,
  onResume,
  onReason,
}: {
  v: View;
  current: NonNullable<View["current"]>;
  onResume: () => void;
  onReason: (reason: string) => Promise<void>;
}) {
  const t = tally(current);
  return (
    <section
      className="rpanel kill-all kill-on state-surface state-bad"
      aria-labelledby="kill-on-title"
    >
      <div className="kill-all-text">
        <h2 id="kill-on-title" aria-live="polite">
          {headline(v)}
        </h2>
        <p>
          {current.actor} used {current.whole ? "Kill All" : "a kill switch"} on{" "}
          {formatDateTime(current.at)}. New work was blocked in the same second.
        </p>
        <dl className="kill-counts">
          <div>
            <dt>Stopped</dt>
            <dd>{t.stopped}</dd>
          </div>
          <div>
            <dt>{t.stopping > 0 ? "Stopping" : "Finishing"}</dt>
            <dd>{t.stopping > 0 ? t.stopping : t.finishing}</dd>
          </div>
          <div>
            <dt>Could Not Stop</dt>
            <dd>{t.unstopped}</dd>
          </div>
        </dl>
        <div className="kill-row">
          <button type="button" onClick={onResume}>
            Turn Back On…
          </button>
          <a href={pageHash("Executions")}>Open Executions</a>
        </div>
      </div>
      <Reason
        key={current.id + current.reason}
        value={current.reason}
        onSave={onReason}
      />
    </section>
  );
}

/** Reason asks what happened, or shows what was said. */
function Reason({
  value,
  onSave,
}: {
  value: string;
  onSave: (reason: string) => Promise<void>;
}) {
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  if (value)
    return (
      <div className="kill-reason">
        <h3>What Happened</h3>
        <p>{value}</p>
        <Status tone="good">Reason Saved</Status>
      </div>
    );
  return (
    <form
      className="kill-reason"
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        try {
          await onSave(text.trim());
        } catch (err) {
          setError(message(err));
        } finally {
          setBusy(false);
        }
      }}
    >
      <ErrorBox error={error} />
      <Field label="What Happened?">
        <textarea
          rows={3}
          maxLength={300}
          value={text}
          placeholder="For example: an AI client restarted containers it should not have"
          onChange={(e) => setText(e.target.value)}
        />
      </Field>
      <div className="kill-row">
        <button
          type="submit"
          className="primary"
          disabled={busy || !text.trim()}
        >
          Save Reason
        </button>
        <span>Or later. The log shows Reason Needed until then.</span>
      </div>
    </form>
  );
}

function WorkState({ w }: { w: Work }) {
  return (
    <>
      {w.state === "finishing" ? (
        <Status tone="warn">Finishing</Status>
      ) : w.state === "stopping" ? (
        <Status tone="warn">Stopping</Status>
      ) : (
        <Status tone="bad">Could Not Stop</Status>
      )}
      {w.why && <small>{w.why}</small>}
    </>
  );
}

function SwitchTable({
  list,
  busy,
  onStop,
  onResume,
}: {
  list: Switch[];
  busy: string;
  onStop: (id: string) => void;
  onResume: (id: string) => void;
}) {
  return (
    <TableWrap label="Kill switches">
      <table className="kill-table" data-cards>
        <thead>
          <tr>
            <th scope="col">Switch</th>
            <th scope="col">State</th>
            <th scope="col">Running Now</th>
            <th scope="col">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {list.map((s) => (
            <tr key={s.id}>
              <th scope="row" data-primary>
                {s.page ? (
                  <a href={pageHash(s.page as Page)}>{s.title}</a>
                ) : (
                  s.title
                )}
                <small>{s.description}</small>
              </th>
              <td data-label="State">
                <Status tone={s.stopped ? "bad" : "good"}>
                  {s.stopped ? "Stopped" : "Running"}
                </Status>
                {s.stopped && s.stoppedBy && s.stoppedAt && (
                  <small>
                    {s.stoppedBy}, {formatDateTime(s.stoppedAt)}
                  </small>
                )}
              </td>
              <td data-label="Running Now">{s.running || "None"}</td>
              <td data-actions="row" className="kill-actions">
                {s.stopped ? (
                  <button
                    type="button"
                    aria-label={`Turn ${s.title} Back On`}
                    onClick={() => onResume(s.id)}
                  >
                    Turn Back On…
                  </button>
                ) : (
                  <button
                    type="button"
                    disabled={!!busy}
                    onClick={() => onStop(s.id)}
                  >
                    {busy === s.id ? "Stopping…" : `Stop ${s.title}`}
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

function Log({
  v,
  onReason,
}: {
  v: View;
  onReason: (id: string, reason: string) => Promise<void>;
}) {
  const [asking, setAsking] = useState("");
  return (
    <Panel
      title="Log"
      flush
      action={
        v.log.length > 0 && (
          <a href="/api/kill-switches/log.csv" download>
            Export CSV
          </a>
        )
      }
    >
      {v.log.length === 0 ? (
        <p className="kill-empty">No kill switch has been used yet.</p>
      ) : (
        <TableWrap label="Kill switch log">
          <table className="kill-table" data-cards>
            <thead>
              <tr>
                <th scope="col">When</th>
                <th scope="col">Who</th>
                <th scope="col">What</th>
                <th scope="col">Reason</th>
              </tr>
            </thead>
            <tbody>
              {v.log.map((e) => (
                <tr key={e.id}>
                  <td data-label="When">{formatDateTime(e.at)}</td>
                  <td data-label="Who">{e.actor}</td>
                  <th scope="row" data-primary>
                    {eventText(e)}
                  </th>
                  <td data-label="Reason">
                    {e.reason ||
                      (e.stop && (
                        <span className="kill-row">
                          <Status tone="warn">Reason Needed</Status>
                          <button type="button" onClick={() => setAsking(e.id)}>
                            Add Reason…
                          </button>
                        </span>
                      ))}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {asking && (
        <Modal title="What Happened?" onClose={() => setAsking("")}>
          <Reason
            value=""
            onSave={async (reason) => {
              await onReason(asking, reason);
              setAsking("");
            }}
          />
        </Modal>
      )}
    </Panel>
  );
}

function Resume({
  list,
  picked,
  onClose,
  onResume,
}: {
  list: Switch[];
  picked: string[];
  onClose: () => void;
  onResume: (switches: string[], reason: string) => Promise<void>;
}) {
  const [chosen, setChosen] = useState(picked);
  // A reason given with the stop is offered again: it can say what was fixed.
  const [reason, setReason] = useState(
    list.find((s) => picked.includes(s.id) && s.reason)?.reason ?? "",
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <Modal title="Turn These Back On?" onClose={onClose}>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            await onResume(chosen, reason.trim());
          } catch (err) {
            setError(message(err));
            setBusy(false);
          }
        }}
      >
        <ErrorBox error={error} />
        <fieldset className="kill-picks">
          <legend className="sr-only">Switches</legend>
          {list.map((s) => (
            <label key={s.id} className="check">
              <input
                type="checkbox"
                checked={chosen.includes(s.id)}
                onChange={(e) =>
                  setChosen(
                    e.target.checked
                      ? [...chosen, s.id]
                      : chosen.filter((id) => id !== s.id),
                  )
                }
              />
              <span>
                {s.title}
                <small>{s.description}</small>
              </span>
            </label>
          ))}
        </fieldset>
        <p>
          Work that was stopped stays stopped. Schedules go on from their next
          planned time; missed runs are not made up.
        </p>
        <Field label="What Happened?" required>
          <textarea
            rows={3}
            maxLength={300}
            required
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <p>You confirm it’s you next, as for other sensitive changes.</p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Keep Stopped
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !chosen.length || !reason.trim()}
          >
            Turn {chosen.length} Back On
          </button>
        </div>
      </form>
    </Modal>
  );
}
