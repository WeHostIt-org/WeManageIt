// What the widgets with a picture show: servers' meters and the month.
import { Ago } from "../../components/workspace";
import {
  firstDayOfWeek,
  formatDate,
  formatDateTime,
  inWeekOrder,
  shownZone,
} from "../../lib/datetime";
import { Meter } from "../monitoring/Monitoring";
import { comingUp, monthOf, type CalendarEvent } from "./month";
import type { ServerMeters } from "./types";

export function Gauges({ servers }: { servers: ServerMeters[] }) {
  return (
    <ul className="start-gauges">
      {servers.map((s) => (
        <li key={s.name}>
          <b>{s.name}</b>
          <div>
            {s.meters.map((m) => (
              <Meter
                key={m.label}
                label={m.label}
                name={`${m.label} of ${s.name}`}
                value={m.value}
                warning={m.warning}
                critical={m.critical}
              />
            ))}
          </div>
        </li>
      ))}
    </ul>
  );
}

// 1 to 7 March 2026 are a Sunday to Saturday; only their names are used.
const weekdays = Array.from({ length: 7 }, (_, i) =>
  new Date(Date.UTC(2026, 2, 1 + i, 12)).toISOString(),
);

export function Month({ events, at }: { events: CalendarEvent[]; at: string }) {
  const now = Date.parse(at);
  const { first, weeks } = monthOf(events, now, shownZone(), firstDayOfWeek());
  const words = (d: (typeof weeks)[number][number]) =>
    [
      d.today && "today",
      d.freeze && "change freeze",
      d.changes > 0 && `${d.changes} planned`,
    ]
      .filter(Boolean)
      .join(", ");
  const name = (iso: string, weekday: "long" | "short") =>
    formatDate(iso, { weekday, timeZone: "UTC" });
  return (
    <>
      <table className="start-month">
        <caption>
          {formatDate(first + "T12:00:00Z", {
            month: "long",
            year: "numeric",
            timeZone: "UTC",
          })}
        </caption>
        <thead>
          <tr>
            {inWeekOrder(weekdays, 0).map(([d]) => (
              <th key={d} scope="col" abbr={name(d, "long")}>
                {name(d, "short")}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {weeks.map((w) => (
            <tr key={w[0].key}>
              {w.map((d) => (
                <td
                  key={d.key}
                  className={[
                    d.inMonth ? "" : "other",
                    d.today ? "today" : "",
                    d.freeze ? "freeze" : "",
                  ]
                    .join(" ")
                    .trim()}
                >
                  <span>{d.day}</span>
                  {d.changes > 0 && <i aria-hidden="true" />}
                  {words(d) && <span className="sr-only">, {words(d)}</span>}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
      {events.length > 0 && (
        <p className="start-month-key start-note">
          <span>
            <i className="change" aria-hidden="true" /> Planned change
          </span>
          <span>
            <i className="freeze" aria-hidden="true" /> Change freeze
          </span>
        </p>
      )}
      <ul className="start-lines">
        {comingUp(events, now, 4).map((e, i) => (
          <li key={i}>
            <span>{e.label}</span>
            <span className="start-note">
              {e.freeze && "Change freeze, "}
              {Date.parse(e.from) <= now ? (
                <>until {formatDateTime(e.to)}</>
              ) : (
                <Ago at={e.from} />
              )}
            </span>
          </li>
        ))}
      </ul>
    </>
  );
}
