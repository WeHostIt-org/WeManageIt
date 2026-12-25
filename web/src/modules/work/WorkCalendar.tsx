// The Work calendar (WK7): due dates, sprints and releases by month, and
// a subscription for calendar apps through the Change Calendar's secret
// address (one address serves both feeds).
import { useEffect, useMemo, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  addDays,
  dayLabel,
  isoDate,
  issueHash,
  planApi,
  workApi,
  type CalendarEntry,
  type Project,
  type WorkCalendar as Calendar,
} from "./model";
import { TabHead } from "./ui";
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
  const [error, setError] = useState("");
  const [y, m] = month.split("-").map(Number);
  const last = isoDate(new Date(y, m, 0));
  useEffect(() => {
    workApi
      .projects()
      .then(setProjects)
      .catch(() => {});
  }, []);
  useEffect(() => {
    setData(null);
    planApi
      .calendar(month, last, project)
      .then(setData)
      .catch((e) => setError(message(e)));
  }, [month, project]);
  const days = useMemo(() => {
    const out: { day: string; entries: CalendarEntry[] }[] = [];
    for (let d = month; d <= last; d = addDays(d, 1)) {
      const entries = (data?.entries ?? []).filter((e) =>
        e.kind === "sprint" ? e.start === d || e.end === d : e.start === d,
      );
      if (entries.length) out.push({ day: d, entries });
    }
    return out;
  }, [data, month, last]);
  const shift = (n: number) => setMonth(isoDate(new Date(y, m - 1 + n, 1)));
  return (
    <div className="work-page">
      <TabHead title="Calendar">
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
      {!data ? (
        !error && <LoadingPlaceholder label="Loading the calendar" />
      ) : days.length === 0 ? (
        <p className="work-note">Nothing falls in this month.</p>
      ) : (
        <ol className="work-agenda">
          {data.note && <li className="work-note">{data.note}</li>}
          {days.map((d) => (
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
                    <span className="work-cal-kind">
                      {e.kind === "sprint"
                        ? e.start === d.day
                          ? "Sprint Starts"
                          : "Sprint Ends"
                        : kindLabels[e.kind]}
                    </span>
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
      {subscribing && (
        <WorkFeedDialog
          project={project}
          onClose={() => setSubscribing(false)}
        />
      )}
    </div>
  );
}
