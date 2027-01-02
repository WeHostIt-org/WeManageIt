// The quiet times of a plugin connection (plugin API 26): when its service
// asks for Servers to be left alone, which Servers that is about, and what
// waits. Core makes a freeze window of each (internal/modules/changes/quiet.go).
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, message } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { Empty, ErrorBox, Field } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import {
  addDays,
  quietBars,
  startOfDay,
  untilWords,
  type QuietRule,
  type QuietState,
} from "./model";
import "./changes.css";

type Named = { id: string; name: string };

const leads: [number, string][] = [
  [0, "When It Starts"],
  [30, "30 Minutes"],
  [120, "2 Hours"],
  [1440, "1 Day"],
];
const shownDays = 30;

export function QuietTimes({
  plugin,
  connection,
  name,
  tells,
}: {
  plugin: string;
  connection: string;
  name: string;
  // tells says that the plugin may read how the chosen Servers are doing.
  tells?: boolean;
}) {
  const [state, setState] = useState<QuietState | null>(null),
    [error, setError] = useState(""),
    [servers, setServers] = useState<Named[]>([]);
  const load = useCallback(async () => {
    try {
      setState(
        await api<QuietState>(
          "/changes/quiet?" + new URLSearchParams({ plugin, connection }),
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [plugin, connection]);
  useEffect(() => {
    void load();
    api<Named[]>("/environments")
      .then(setServers)
      .catch(() => {});
    const t = setInterval(() => {
      if (!document.hidden) void load();
    }, 60000);
    return () => clearInterval(t);
  }, [load]);
  if (!state)
    return error ? <ErrorBox error={error} /> : <p role="status">Loading…</p>;
  const { rule, times, waiting } = state,
    serverName = (id: string) =>
      servers.find((s) => s.id === id)?.name ?? "A Server",
    from = startOfDay(new Date()),
    on = times.filter((t) => t.on);
  return (
    <>
      <ErrorBox error={error} />
      <Panel
        title="Quiet Times"
        detail={`${name} says when, and you say which Servers are left alone. The times also show in the change calendar.`}
        action={
          !rule.enabled ? (
            <Status tone="neutral">Off</Status>
          ) : on.length > 0 ? (
            <Status tone="warn">
              On {untilWords(on[on.length - 1].current?.to)}
            </Status>
          ) : (
            <Status tone="good">Nothing On Now</Status>
          )
        }
      >
        {state.problem && (
          <p className="quiet-problem" role="status">
            {name} did not say when to be quiet: {state.problem}.{" "}
            {state.readAt && (
              <>
                It last answered <Ago at={state.readAt} />, and these times stay
                until they end.
              </>
            )}
          </p>
        )}
        {!rule.enabled ? (
          <Empty title="Quiet Times Are Off">
            Turn them on below, and choose the Servers to leave alone.
          </Empty>
        ) : !times.length ? (
          <Empty title="No Quiet Times Ahead">
            {name} has nothing coming up.
          </Empty>
        ) : (
          <>
            <div className="quiet-line" aria-hidden="true">
              <span />
              <div className="quiet-days">
                <span>{formatDate(from)}</span>
                <span>{formatDate(addDays(from, shownDays))}</span>
              </div>
              {rule.servers.map((id) => (
                <QuietRow
                  key={id}
                  name={serverName(id)}
                  bars={quietBars(times, id, from, shownDays)}
                />
              ))}
            </div>
            <div className="table-scroll">
              <table className="table">
                <thead>
                  <tr>
                    <th>Title</th>
                    <th>From</th>
                    <th>Until</th>
                    <th>Now</th>
                  </tr>
                </thead>
                <tbody>
                  {times.map((t) => (
                    <tr key={t.id}>
                      <td>
                        <strong>{t.title}</strong>
                      </td>
                      <td>
                        {t.schedule.starts && formatDateTime(t.schedule.starts)}
                      </td>
                      <td>
                        {t.schedule.ends && formatDateTime(t.schedule.ends)}
                      </td>
                      <td>
                        {t.on ? (
                          <Status tone="warn">On</Status>
                        ) : (
                          <span className="muted">Planned</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}
      </Panel>
      {rule.enabled && (
        <Panel title="Waiting Until It Ends">
          {!waiting.length ? (
            <p className="muted">No planned change is held back.</p>
          ) : (
            <div className="table-scroll">
              <table className="table">
                <thead>
                  <tr>
                    <th>Change</th>
                    <th>Server</th>
                    <th>Planned For</th>
                    <th>Waits</th>
                  </tr>
                </thead>
                <tbody>
                  {waiting.map((w) => (
                    <tr key={w.id}>
                      <td>
                        <a href={w.link}>{w.label}</a>
                      </td>
                      <td>{w.servers.map(serverName).join(", ")}</td>
                      <td>{formatDateTime(w.at)}</td>
                      <td>
                        {w.conflict === "skip"
                          ? "Skipped"
                          : untilWords(
                              w.freezes
                                ?.map((f) => f.until ?? "")
                                .sort()
                                .pop(),
                            )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Panel>
      )}
      <Rules
        key={rule.version}
        rule={rule}
        name={name}
        servers={servers}
        canChange={state.canChange}
        tells={tells}
        onSaved={setState}
      />
    </>
  );
}

function QuietRow({
  name,
  bars,
}: {
  name: string;
  bars: ReturnType<typeof quietBars>;
}) {
  return (
    <>
      <span className="quiet-server">{name}</span>
      <div className="quiet-track">
        {bars.map((b) => (
          <i
            key={b.time.id}
            className={b.time.on ? "on" : undefined}
            title={b.time.title}
            style={{ left: b.left + "%", width: b.width + "%" }}
          />
        ))}
      </div>
    </>
  );
}

function Rules({
  rule,
  name,
  servers,
  canChange,
  tells,
  onSaved,
}: {
  rule: QuietRule;
  name: string;
  servers: Named[];
  canChange: boolean;
  tells?: boolean;
  onSaved: (s: QuietState) => void;
}) {
  const [r, setR] = useState(rule),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const set = (patch: Partial<QuietRule>) => setR((x) => ({ ...x, ...patch }));
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      onSaved(await api<QuietState>("/changes/quiet", "PUT", r));
    } catch (err) {
      setError(message(err));
    }
    setBusy(false);
  }
  const lead = leads.some(([m]) => m === r.leadMinutes)
    ? leads
    : [...leads, [r.leadMinutes, `${r.leadMinutes} Minutes`] as const];
  return (
    <Panel title="Rules">
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <fieldset className="quiet-rules" disabled={!canChange || busy}>
          <label className="check">
            <input
              type="checkbox"
              checked={r.enabled}
              onChange={(e) => set({ enabled: e.target.checked })}
            />
            Leave Servers Alone When {name} Asks
          </label>
          <fieldset className="change-fieldset">
            <legend>Servers</legend>
            {tells && (
              <p className="muted">
                {name} may also learn how these Servers are doing: load, disk,
                open alerts and the last backup.
              </p>
            )}
            {servers.map((s) => (
              <label key={s.id} className="check">
                <input
                  type="checkbox"
                  checked={r.servers.includes(s.id)}
                  onChange={(e) =>
                    set({
                      servers: e.target.checked
                        ? [...r.servers, s.id]
                        : r.servers.filter((x) => x !== s.id),
                    })
                  }
                />
                {s.name}
              </label>
            ))}
          </fieldset>
          <div className="form-grid">
            <Field label="Start Before The Event">
              <select
                value={r.leadMinutes}
                onChange={(e) => set({ leadMinutes: Number(e.target.value) })}
              >
                {lead.map(([m, l]) => (
                  <option key={m} value={m}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Holds Back">
              <select
                value={r.appliesTo}
                onChange={(e) =>
                  set({ appliesTo: e.target.value as QuietRule["appliesTo"] })
                }
              >
                <option value="all">Every Change</option>
                <option value="automatic">Automatic Changes Only</option>
              </select>
            </Field>
            <Field
              label="Hours Without An Answer"
              hint={`If ${name} cannot be reached, a quiet time that is on ends by itself this long after the last answer, but not before its planned end.`}
            >
              <input
                type="number"
                min={1}
                max={72}
                required
                value={r.holdHours}
                onChange={(e) => set({ holdHours: Number(e.target.value) })}
              />
            </Field>
          </div>
          <label className="check">
            <input
              type="checkbox"
              checked={r.allowOverride}
              onChange={(e) => set({ allowOverride: e.target.checked })}
            />
            Let Someone Override It With A Reason
          </label>
          {!r.allowOverride && (
            <p className="muted">
              {r.appliesTo === "all"
                ? "Restarts and fixes by hand are blocked too while it is on. Restores never are."
                : "Restores are never held back."}
            </p>
          )}
          {canChange && (
            <button className="primary" type="submit" disabled={busy}>
              Save Rules
            </button>
          )}
        </fieldset>
      </form>
    </Panel>
  );
}
