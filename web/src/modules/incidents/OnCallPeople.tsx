import { useCallback, useEffect, useState, type FormEvent } from "react";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { formatDateTime } from "../../lib/datetime";
import type { HandoffNote, Schedule, Shift, Swap, Unavailable } from "./model";

// What people on call do for themselves: say they are unavailable, swap
// shifts, and leave notes for whoever comes next.

const when = (s: string) =>
  formatDateTime(s, {
    weekday: "short",
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  });

export const span = (x: { starts: string; ends: string }) =>
  `${when(x.starts)} – ${when(x.ends)}`;

/** swapLine says what a swap asks, from the reader's side. */
export function swapLine(x: Swap, me: string) {
  const back =
    x.returnStarts && x.returnEnds
      ? `, for ${span({ starts: x.returnStarts, ends: x.returnEnds })}`
      : "";
  return x.toUserId === me
    ? `${x.from} asks you to take ${x.schedule}, ${span(x)}${back}`
    : `You asked ${x.to} to take ${x.schedule}, ${span(x)}${back}`;
}

/** MyAvailability is the I Am Unavailable list and the shift swaps on My
 * On-Call. */
export function MyAvailability({
  me,
  onChange,
}: {
  me: string;
  onChange: () => void;
}) {
  const [away, setAway] = useState<Unavailable[] | null>(null);
  const [swaps, setSwaps] = useState<Swap[] | null>(null);
  const [adding, setAdding] = useState(false);
  const [warnings, setWarnings] = useState<string[]>([]);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api<Unavailable[]>("/me/oncall/unavailable")
      .then(setAway)
      .catch((e) => setError(message(e)));
    api<Swap[]>("/me/oncall/swaps")
      .then(setSwaps)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);
  useLive(["api:/me/oncall", "api:/oncall"], load);
  async function act(path: string, method: "POST" | "DELETE") {
    try {
      await api(path, method);
      setError("");
    } catch (e) {
      setError(message(e));
    }
    load();
    onChange();
  }
  return (
    <>
      <ErrorBox error={error} />
      <Panel
        title="Unavailable"
        action={
          <button type="button" onClick={() => setAdding(true)}>
            I Am Unavailable
          </button>
        }
        flush
      >
        {warnings.map((w) => (
          <p key={w} className="inc-pad">
            <Status tone="warn">{w}</Status>
          </p>
        ))}
        <ul className="inc-list">
          {away?.length === 0 && (
            <li>You can be on call whenever a schedule says so</li>
          )}
          {away?.map((a) => (
            <li key={a.id}>
              {span(a)}
              {a.reason && <small> · {a.reason}</small>}
              <span className="inc-actions">
                <button
                  type="button"
                  className="small"
                  aria-label={`Remove ${span(a)}`}
                  onClick={() =>
                    act(`/me/oncall/unavailable/${a.id}`, "DELETE")
                  }
                >
                  Remove
                </button>
              </span>
            </li>
          ))}
        </ul>
      </Panel>
      {swaps && swaps.length > 0 && (
        <Panel title="Shift Swaps" flush>
          <ul className="inc-list">
            {swaps.map((x) => (
              <li key={x.id}>
                <span>
                  {swapLine(x, me)}
                  {x.note && <small> · {x.note}</small>}
                </span>
                {x.state !== "requested" ? (
                  <Status tone={x.state === "accepted" ? "good" : "neutral"}>
                    {
                      {
                        accepted: "Accepted",
                        declined: "Declined",
                        cancelled: "Cancelled",
                      }[x.state]
                    }
                  </Status>
                ) : (
                  <span className="inc-actions">
                    {x.toUserId === me ? (
                      <>
                        <button
                          type="button"
                          className="small primary"
                          onClick={() =>
                            act(`/oncall/swaps/${x.id}/accept`, "POST")
                          }
                        >
                          Accept
                        </button>
                        <button
                          type="button"
                          className="small"
                          onClick={() =>
                            act(`/oncall/swaps/${x.id}/decline`, "POST")
                          }
                        >
                          Decline
                        </button>
                      </>
                    ) : (
                      <button
                        type="button"
                        className="small"
                        onClick={() =>
                          act(`/oncall/swaps/${x.id}/cancel`, "POST")
                        }
                      >
                        Cancel Request
                      </button>
                    )}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </Panel>
      )}
      {adding && (
        <AddUnavailable
          onClose={() => setAdding(false)}
          onSaved={(w) => {
            setAdding(false);
            setWarnings(w);
            load();
            onChange();
          }}
        />
      )}
    </>
  );
}

function AddUnavailable({
  onClose,
  onSaved,
}: {
  onClose: () => void;
  onSaved: (warnings: string[]) => void;
}) {
  const [starts, setStarts] = useState("");
  const [ends, setEnds] = useState("");
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const r = await api<{ warnings: string[] }>(
        "/me/oncall/unavailable",
        "POST",
        {
          starts: starts ? new Date(starts).toISOString() : undefined,
          ends: new Date(ends).toISOString(),
          reason,
        },
      );
      onSaved(r.warnings);
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="I Am Unavailable" onClose={onClose}>
      <form className="inc-form" onSubmit={save}>
        <ErrorBox error={error} />
        <HelpTip doc="incidents">
          The next person of each rotation covers you, and escalation steps pass
          over you.
        </HelpTip>
        <Field label="From" hint="Empty starts now." helpDoc="incidents">
          <input
            type="datetime-local"
            value={starts}
            onChange={(e) => setStarts(e.target.value)}
          />
        </Field>
        <Field label="Until">
          <input
            type="datetime-local"
            required
            value={ends}
            onChange={(e) => setEnds(e.target.value)}
          />
        </Field>
        <Field label="Reason (only you see it)">
          <input
            maxLength={500}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** swapChoices are the coming shifts someone can give away, and those a
 * colleague can give in return. */
export function swapChoices(shifts: Shift[], user: string, now = new Date()) {
  return shifts.filter((s) => s.userId === user && new Date(s.starts) > now);
}

/** RequestSwap asks a colleague to take one of your shifts. */
export function RequestSwap({
  schedule,
  shifts,
  me,
  onClose,
  onSaved,
}: {
  schedule: Schedule;
  shifts: Shift[];
  me: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const mine = swapChoices(shifts, me);
  const others = [
    ...new Map(
      shifts
        .filter((s) => s.userId && s.userId !== me)
        .map((s) => [s.userId, s.name]),
    ),
  ];
  const [give, setGive] = useState(mine[0]?.starts ?? "");
  const [to, setTo] = useState(others[0]?.[0] ?? "");
  const [take, setTake] = useState("");
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const theirs = swapChoices(shifts, to);
  async function save(e: FormEvent) {
    e.preventDefault();
    const mineShift = mine.find((s) => s.starts === give);
    const back = theirs.find((s) => s.starts === take);
    if (!mineShift) return setError("Choose a shift to give away.");
    try {
      await api(`/oncall/schedules/${schedule.id}/swaps`, "POST", {
        toUserId: to,
        starts: mineShift.starts,
        ends: mineShift.ends,
        returnStarts: back?.starts,
        returnEnds: back?.ends,
        note,
      });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={"Swap a Shift on " + schedule.name} onClose={onClose}>
      {mine.length === 0 || others.length === 0 ? (
        <p>
          You have no coming shift here to swap in the next two weeks, or nobody
          to swap with.
        </p>
      ) : (
        <form className="inc-form" onSubmit={save}>
          <ErrorBox error={error} />
          <Field label="Your shift">
            <select value={give} onChange={(e) => setGive(e.target.value)}>
              {mine.map((s) => (
                <option key={s.starts} value={s.starts}>
                  {span(s)}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Who takes it">
            <select
              value={to}
              onChange={(e) => {
                setTo(e.target.value);
                setTake("");
              }}
            >
              {others.map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="In return you take">
            <select value={take} onChange={(e) => setTake(e.target.value)}>
              <option value="">Nothing</option>
              {theirs.map((s) => (
                <option key={s.starts} value={s.starts}>
                  {span(s)}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Note">
            <input
              maxLength={500}
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          </Field>
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button type="submit" className="primary">
              Ask for the Swap
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

/** HandoffNotes are a schedule's notes for whoever comes on call next. */
export function HandoffNotes({ schedule }: { schedule: Schedule }) {
  const [notes, setNotes] = useState<HandoffNote[] | null>(null);
  const [body, setBody] = useState("");
  const [error, setError] = useState("");
  const load = useCallback(() => {
    // People outside the schedule may not read them: no section then.
    api<HandoffNote[]>(`/oncall/schedules/${schedule.id}/notes`)
      .then(setNotes)
      .catch(() => setNotes(null));
  }, [schedule.id]);
  useEffect(load, [load]);
  if (!notes) return null;
  async function run(what: () => Promise<unknown>) {
    try {
      await what();
      setError("");
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section aria-labelledby="inc-notes">
      <h3 className="inc-sub" id="inc-notes">
        Handoff Notes
      </h3>
      <ErrorBox error={error} />
      <form
        className="inc-form"
        onSubmit={(e) => {
          e.preventDefault();
          void run(async () => {
            await api(`/oncall/schedules/${schedule.id}/notes`, "POST", {
              body,
            });
            setBody("");
          });
        }}
      >
        <Field
          label="For the next person on call"
          hint="They get the latest note when their shift starts."
          helpDoc="incidents"
        >
          <textarea
            rows={2}
            maxLength={4000}
            required
            value={body}
            onChange={(e) => setBody(e.target.value)}
          />
        </Field>
        <div>
          <button type="submit">Add Note</button>
        </div>
      </form>
      <ul className="inc-list">
        {notes.map((n) => (
          <li key={n.id}>
            <p className="inc-pre">{n.body}</p>
            <small>
              {n.by}, <Ago at={n.createdAt} />
            </small>
            <span className="inc-actions">
              <button
                type="button"
                className="small"
                aria-label={`Remove the note by ${n.by}`}
                onClick={() =>
                  run(() =>
                    api(
                      `/oncall/schedules/${schedule.id}/notes/${n.id}`,
                      "DELETE",
                    ),
                  )
                }
              >
                Remove
              </button>
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
