// The Work calendar (WK7): due dates, sprints and releases by month, and
// a subscription for calendar apps through the Change Calendar's secret
// address (one address serves both feeds).
import {
  useEffect,
  useMemo,
  useState,
  type DragEvent,
  type KeyboardEvent,
} from "react";
import { Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  addDays,
  can,
  dayLabel,
  isoDate,
  issueHash,
  planApi,
  searchApi,
  workApi,
  type CalendarEntry,
  type Issue,
  type IssuePage,
  type Project,
  type WorkCalendar as Calendar,
} from "./model";
import { useWide } from "./IssueGrid";
import { CreateIssue } from "./Issues";
import { TypeMark } from "./marks";
import { TabHead, useCatalog } from "./ui";
import { quoteWQL } from "./wql";
import "./work.css";

const kindLabels: Record<CalendarEntry["kind"], string> = {
  due: "Due",
  start: "Starts",
  sprint: "Sprint",
  release: "Release",
};

type TokenStatus = { active: boolean };

/** WorkFeedDialog explains and makes the calendar app address. */
function WorkFeedDialog({
  project,
  onClose,
}: {
  project: string;
  onClose: () => void;
}) {
  const [status, setStatus] = useState<TokenStatus | null>(null);
  const [address, setAddress] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    api<TokenStatus>("/work/ical-token")
      .then(setStatus)
      .catch((e) => setError(message(e)));
  }, []);
  // The server gives the address on its configured public URL.
  const feed = (url: string) =>
    url + (project ? `&projects=${encodeURIComponent(project)}` : "");
  return (
    <Modal title="Subscribe to the Work Calendar" onClose={onClose}>
      <p className="help-text">
        Calendar apps read the Work calendar with your secret calendar address,
        the same one the Change Calendar uses. It shows what you may browse when
        the app reads it, leaves out service desk requests unless a desk adds
        them, and works without signing in, so keep it private.
      </p>
      {status?.active && !address && (
        <p className="work-note">
          You already have an address. It is shown only when made: make a new
          one to see it, and give it to every calendar app that uses the old
          one, Change Calendar included.
        </p>
      )}
      {address && (
        <Field label="Calendar Address">
          <input readOnly value={address} onFocus={(e) => e.target.select()} />
        </Field>
      )}
      <ErrorBox error={error} />
      <div className="work-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
        <Button
          className="primary"
          onClick={async () => {
            setError("");
            if (
              status?.active &&
              !(await confirmAction({
                title: "Make a New Calendar Address?",
                body: "Calendar apps using the current address, for the Change Calendar or the Work calendar, stop updating until you give them the new one.",
                confirmLabel: "Make New Address",
                danger: true,
              }))
            )
              return;
            try {
              const made = await api<{ token: string; url: string }>(
                "/work/ical-token",
                "POST",
              );
              setAddress(feed(made.url));
            } catch (e) {
              setError(message(e));
            }
          }}
        >
          {status?.active ? "Make a New Address" : "Make an Address"}
        </Button>
      </div>
    </Modal>
  );
}

/** shownADay is how many entries a day shows before More. */
const shownADay = 4;

const weekday = (day: string) => new Date(day + "T12:00:00").getDay();

/** WorkCalendar is a project's due dates, sprints and releases by month;
 * Project widens it to every project the person may browse. */
export default function WorkCalendar({ project: open }: { project: Project }) {
  const [month, setMonth] = useState(() => {
    const d = new Date();
    return isoDate(new Date(d.getFullYear(), d.getMonth(), 1));
  });
  const [project, setProject] = useState(open.key);
  const [projects, setProjects] = useState<Project[]>([]);
  const [data, setData] = useState<Calendar | null>(null);
  const [subscribing, setSubscribing] = useState(false);
  const [creating, setCreating] = useState("");
  // undated are the open issues without a due date, while they are shown.
  const [asked, setAsked] = useState(false);
  const [undated, setUndated] = useState<IssuePage | null>(null);
  const [dragged, setDragged] = useState("");
  const [over, setOver] = useState("");
  const [said, setSaid] = useState("");
  const [again, setAgain] = useState(0);
  // opened are the days that show all they hold.
  const [opened, setOpened] = useState<string[]>([]);
  const catalog = useCatalog();
  const wide = useWide("(min-width: 900px)");
  const [error, setError] = useState("");
  const [y, m] = month.split("-").map(Number);
  const last = isoDate(new Date(y, m, 0));
  useEffect(() => {
    workApi
      .projects()
      .then(setProjects)
      .catch(() => {});
  }, []);
  // The grid is whole weeks, so it reaches into the months beside.
  const first = addDays(month, -((weekday(month) + 6) % 7));
  const end = addDays(last, (7 - weekday(last)) % 7);
  useEffect(() => setData(null), [month, project]);
  useEffect(() => {
    let live = true;
    planApi
      .calendar(first, end, project)
      .then((c) => live && setData(c))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [month, project, again]);
  useEffect(() => {
    if (!asked) return;
    let live = true;
    searchApi
      .search(
        (project ? `project = ${quoteWQL(project)} AND ` : "") +
          "due IS EMPTY AND statusCategory != Done ORDER BY priority, key",
        0,
        50,
      )
      .then((p) => live && setUndated(p))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [asked, project, again]);
  /** put gives an issue a due date, or takes it away. */
  async function put(key: string, day: string) {
    setError("");
    try {
      const path = "/work/issues/" + encodeURIComponent(key);
      const issue = await api<Issue>(path);
      if ((issue.dueDate ?? "") === day) return;
      await api(path, "PUT", { revision: issue.revision, dueDate: day });
      setSaid(
        day ? `${key} is now due ${day}.` : `${key} has no due date now.`,
      );
      setAgain((n) => n + 1);
    } catch (e) {
      setError(`${key} was not moved. ${message(e)}`);
    }
  }
  const drag = (key: string) => ({
    draggable: true,
    onDragStart: (e: DragEvent) => {
      // Firefox drags nothing without data.
      e.dataTransfer.setData("text/plain", key);
      e.dataTransfer.effectAllowed = "move";
      setDragged(key);
    },
    onDragEnd: () => {
      setDragged("");
      setOver("");
    },
  });
  /** drop takes an issue on a day; none takes its due date away. */
  const drop = (day: string) => ({
    onDragOver: (e: DragEvent) => {
      if (!dragged) return;
      e.preventDefault();
      setOver(day || "none");
    },
    onDrop: (e: DragEvent) => {
      if (!dragged) return;
      e.preventDefault();
      setDragged("");
      setOver("");
      void put(dragged, day);
    },
  });
  /** keys moves an issue by days and weeks, as dragging does. */
  const keys = (key: string, day: string) => (e: KeyboardEvent) => {
    const by = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 }[
      e.key
    ];
    if (!by || !e.shiftKey) return;
    e.preventDefault();
    void put(key, addDays(day, by)).then(() =>
      // The issue is drawn again on its new day; the focus goes with it.
      setTimeout(
        () =>
          document
            .querySelector<HTMLElement>(`[data-entry="${CSS.escape(key)}"]`)
            ?.focus(),
        400,
      ),
    );
  };
  const creatable = projects.filter(
    (p) => can(p, "create") && !p.archivedAt && (!project || p.key === project),
  );
  const days = useMemo(() => {
    const out: { day: string; entries: CalendarEntry[] }[] = [];
    for (let d = first; d <= end; d = addDays(d, 1)) {
      const entries = (data?.entries ?? []).filter((e) =>
        e.kind === "sprint" ? e.start === d || e.end === d : e.start === d,
      );
      out.push({ day: d, entries });
    }
    return out;
  }, [data, month]);
  /** listed are the month's days with something in them, for a narrow page. */
  const listed = days.filter(
    (d) => d.day >= month && d.day <= last && d.entries.length > 0,
  );
  const today = isoDate(new Date());
  const kind = (e: CalendarEntry, day: string) =>
    e.kind === "sprint"
      ? e.start === day
        ? "Sprint Starts"
        : "Sprint Ends"
      : kindLabels[e.kind];
  const shift = (n: number) => setMonth(isoDate(new Date(y, m - 1 + n, 1)));
  return (
    <div className="work-page">
      <TabHead title="Calendar">
        <button
          type="button"
          className="work-toggle"
          aria-pressed={asked}
          onClick={() => setAsked(!asked)}
        >
          Undated Issues
        </button>
        <Button onClick={() => setSubscribing(true)}>Subscribe</Button>
      </TabHead>
      <div className="work-toolbar">
        <div className="work-actions">
          <button type="button" onClick={() => shift(-1)}>
            Previous Month
          </button>
          <strong className="work-month">
            {dayLabel(month, { month: "long", year: "numeric" })}
          </strong>
          <button type="button" onClick={() => shift(1)}>
            Next Month
          </button>
        </div>
        <Field label="Project">
          <select value={project} onChange={(e) => setProject(e.target.value)}>
            <option value="">All Projects</option>
            {projects.map((p) => (
              <option key={p.key} value={p.key}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <ErrorBox error={error} />
      {said && (
        <p className="work-note" role="status">
          {said}
        </p>
      )}
      {!data ? (
        !error && <LoadingPlaceholder label="Loading the calendar" />
      ) : (
        <div className="work-cal" data-undated={asked || undefined}>
          {wide ? (
            <div className="work-cal-month">
              {data.note && <p className="work-note">{data.note}</p>}
              <ol
                className="work-cal-grid"
                aria-label={dayLabel(month, { month: "long", year: "numeric" })}
              >
                {days.slice(0, 7).map((d) => (
                  <li
                    key={"head" + d.day}
                    className="work-cal-head"
                    aria-hidden="true"
                  >
                    {dayLabel(d.day, { weekday: "short" })}
                  </li>
                ))}
                {days.map((d) => (
                  <li
                    key={d.day}
                    className={
                      "work-cal-day" +
                      (d.day < month || d.day > last ? " outside" : "") +
                      (d.day === today ? " today" : "") +
                      (over === d.day ? " over" : "")
                    }
                    {...drop(d.day)}
                  >
                    <div className="work-cal-top">
                      <time
                        dateTime={d.day}
                        aria-current={d.day === today ? "date" : undefined}
                        aria-label={dayLabel(d.day, {
                          weekday: "long",
                          day: "numeric",
                          month: "long",
                        })}
                      >
                        {Number(d.day.slice(8))}
                      </time>
                      {creatable.length > 0 && (
                        <button
                          type="button"
                          className="icon-button"
                          aria-label={`Create Issue Due ${dayLabel(d.day, { day: "numeric", month: "long" })}`}
                          title="Create Issue"
                          onClick={() => setCreating(d.day)}
                        >
                          <Plus size={14} aria-hidden="true" />
                        </button>
                      )}
                    </div>
                    <ul>
                      {(d.entries.length > shownADay && !opened.includes(d.day)
                        ? d.entries.slice(0, shownADay - 1)
                        : d.entries
                      ).map((e) => (
                        <li key={e.kind + e.id}>
                          {e.key ? (
                            <a
                              className={
                                "work-cal-entry" + (e.done ? " done" : "")
                              }
                              href={issueHash(e.key)}
                              data-entry={e.key}
                              title={`${e.key} ${e.title}`}
                              aria-keyshortcuts="Shift+ArrowLeft Shift+ArrowRight Shift+ArrowUp Shift+ArrowDown"
                              onKeyDown={keys(e.key, d.day)}
                              {...drag(e.key)}
                            >
                              <span className="sr-only">{e.key} </span>
                              {e.title}
                              {e.done && (
                                <span className="sr-only">, done</span>
                              )}
                            </a>
                          ) : (
                            <span
                              className="work-cal-entry other"
                              title={`${kind(e, d.day)}: ${e.projectKey} ${e.title}`}
                            >
                              {kind(e, d.day)}: {e.title}
                            </span>
                          )}
                        </li>
                      ))}
                    </ul>
                    {d.entries.length > shownADay &&
                      !opened.includes(d.day) && (
                        <button
                          type="button"
                          className="work-quiet"
                          onClick={() => setOpened([...opened, d.day])}
                        >
                          {d.entries.length - shownADay + 1} More
                        </button>
                      )}
                  </li>
                ))}
              </ol>
            </div>
          ) : listed.length === 0 ? (
            <p className="work-note">Nothing falls in this month.</p>
          ) : (
            <ol className="work-agenda">
              {data.note && <li className="work-note">{data.note}</li>}
              {listed.map((d) => (
                <li key={d.day}>
                  <h3 className="work-small-title">
                    {dayLabel(d.day, {
                      weekday: "short",
                      day: "numeric",
                      month: "short",
                    })}
                  </h3>
                  <ul className="work-list">
                    {d.entries.map((e) => (
                      <li key={e.kind + e.id + d.day}>
                        <span className="work-cal-kind">{kind(e, d.day)}</span>
                        {e.key ? (
                          <a href={issueHash(e.key)}>
                            {e.key} {e.title}
                          </a>
                        ) : (
                          <span>
                            {e.projectKey} {e.title}
                          </span>
                        )}
                        {e.done && <span className="work-muted">done</span>}
                      </li>
                    ))}
                  </ul>
                </li>
              ))}
            </ol>
          )}
          {asked && (
            <section
              className={"work-cal-undated" + (over === "none" ? " over" : "")}
              aria-label="Undated Issues"
              {...drop("")}
            >
              <h3 className="work-small-title">
                Undated Issues{undated ? ` (${undated.total})` : ""}
              </h3>
              <p className="help-text">
                Drag an issue to a day to give it a due date, or an issue here
                to take its due date away.
              </p>
              {!undated ? (
                <LoadingPlaceholder label="Loading the undated issues" />
              ) : undated.items.length === 0 ? (
                <p className="work-note">Every open issue has a due date.</p>
              ) : (
                <ul className="work-lines">
                  {undated.items.map((r) => (
                    <li key={r.id} {...drag(r.key)}>
                      <TypeMark icon={r.typeIcon} name={r.typeName} />
                      <span className="work-line-main">
                        <span>{r.summary}</span>
                        <a className="work-key" href={issueHash(r.key)}>
                          {r.key}
                        </a>
                      </span>
                      <input
                        type="date"
                        aria-label={`Due Date of ${r.key}`}
                        onBlur={(e) =>
                          e.target.value && void put(r.key, e.target.value)
                        }
                        onKeyDown={(e) => {
                          if (e.key === "Enter") e.currentTarget.blur();
                        }}
                      />
                    </li>
                  ))}
                </ul>
              )}
              {undated && undated.total > undated.items.length && (
                <p className="work-note">
                  The first {undated.items.length} are shown.
                </p>
              )}
            </section>
          )}
        </div>
      )}
      {creating && (
        <CreateIssue
          projects={creatable}
          types={catalog.types}
          fields={catalog.fields}
          project={project || open.key}
          dueDate={creating}
          onClose={() => setCreating("")}
          onCreated={(i) => {
            setCreating("");
            setSaid(`Created ${i.key}.`);
            setAgain((n) => n + 1);
          }}
        />
      )}
      {subscribing && (
        <WorkFeedDialog
          project={project}
          onClose={() => setSubscribing(false)}
        />
      )}
    </div>
  );
}
