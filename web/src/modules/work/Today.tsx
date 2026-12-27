import { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { formatDateTime, formatTime } from "../../lib/datetime";
import type { Schedule } from "../incidents/model";
import type { Calendar } from "../changes/model";
import { isoDate, issueHash, planApi, type IssueRow } from "./model";
import { workHash } from "../../lib/workroute";

type Entry = {
  id: string;
  /** at is empty for something that takes the whole day. */
  at: string;
  title: string;
  detail: string;
  href: string;
};

/** Today is the person's day: what is due, the sprints and releases that
 * begin or end, planned changes and their on-call shifts. */
export function Today({
  assigned,
  user,
  pages,
}: {
  assigned: IssueRow[];
  user: string;
  pages: readonly string[];
}) {
  const [dates, setDates] = useState<Entry[]>([]);
  const [timed, setTimed] = useState<Entry[]>([]);
  const [partial, setPartial] = useState(false);
  const [ready, setReady] = useState(false);
  const today = isoDate(new Date());
  const onCall = pages.includes("On-call");
  const changes = pages.includes("Change calendar");
  useEffect(() => {
    let live = true;
    const start = new Date();
    start.setHours(0, 0, 0, 0);
    const end = new Date(start);
    end.setDate(end.getDate() + 1);
    const span = new URLSearchParams({
      from: start.toISOString(),
      to: end.toISOString(),
    });
    void Promise.allSettled([
      planApi.calendar(today, today),
      onCall ? api<Schedule[]>("/oncall/schedules") : [],
      changes ? api<Calendar>("/changes/calendar?" + span) : null,
    ]).then(([work, shifts, planned]) => {
      if (!live) return;
      setPartial([work, shifts, planned].some((x) => x.status === "rejected"));
      setReady(true);
      if (work.status === "fulfilled")
        setDates(
          work.value.entries.flatMap((e): Entry[] => {
            const starts = e.start === today,
              ends = (e.end || e.start) === today;
            if (e.kind === "release" && ends && !e.done)
              return [
                {
                  id: e.kind + e.id,
                  at: "",
                  title: `${e.title} is due out`,
                  detail: e.projectKey,
                  href: workHash(e.projectKey, "timeline"),
                },
              ];
            if (e.kind === "sprint" && (starts || ends))
              return [
                {
                  id: e.kind + e.id,
                  at: "",
                  title: `${e.title} ${ends ? "ends" : "starts"}`,
                  detail: e.projectKey,
                  href: workHash(e.projectKey, "board"),
                },
              ];
            return [];
          }),
        );
      const list: Entry[] = [];
      if (shifts.status === "fulfilled")
        for (const s of shifts.value) {
          if (s.onCall?.id === user)
            list.push({
              id: "on" + s.id,
              at: "",
              title: "You are on call",
              detail:
                s.name +
                (s.onCall.until
                  ? `, until ${formatDateTime(s.onCall.until)}`
                  : ""),
              href: "#On-call",
            });
          else if (s.next?.userId === user && new Date(s.next.starts) < end)
            list.push({
              id: "next" + s.id,
              at: s.next.starts,
              title: "Your on-call shift starts",
              detail: `${s.name}, until ${formatDateTime(s.next.ends)}`,
              href: "#On-call",
            });
        }
      if (planned.status === "fulfilled" && planned.value)
        for (const c of planned.value.planned)
          // What repeats on its own would bury the changes people planned.
          if (!c.automatic)
            list.push({
              id: "c" + c.id + c.at,
              at: c.at,
              title: c.label,
              detail: c.until
                ? `Planned change, until ${formatTime(c.until)}`
                : "Planned change",
              href: c.link || "#Change calendar",
            });
      setTimed(list);
    });
    return () => {
      live = false;
    };
  }, [today, user, onCall, changes]);
  const due = assigned
    .filter((i) => i.dueDate?.slice(0, 10) === today)
    .map((i): Entry => ({
      id: "due" + i.id,
      at: "",
      title: `${i.key} is due`,
      detail: i.summary,
      href: issueHash(i.key),
    }));
  const all = [...due, ...dates, ...timed].sort((a, b) =>
    a.at.localeCompare(b.at),
  );
  return (
    <section className="work-today" aria-labelledby="work-today">
      <h2 id="work-today">Today</h2>
      {all.length === 0 ? (
        ready && <p className="work-muted">Nothing is planned for today.</p>
      ) : (
        <ol>
          {all.slice(0, 12).map((e) => (
            <li key={e.id}>
              <span className="work-today-at">
                {e.at ? formatTime(e.at) : "All day"}
              </span>
              <span>
                <a href={e.href}>{e.title}</a>
                <small className="work-muted">{e.detail}</small>
              </span>
            </li>
          ))}
        </ol>
      )}
      {partial && (
        <p className="work-muted">Some of today could not be loaded.</p>
      )}
    </section>
  );
}
