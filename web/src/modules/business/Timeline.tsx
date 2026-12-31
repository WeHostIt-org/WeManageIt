// A company's timeline, its health score, and the request someone raises
// for it.
import { useEffect, useState } from "react";
import {
  Mail,
  NotebookPen,
  Phone,
  Siren,
  Ticket,
  Users,
  type LucideIcon,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { RaiseRequest } from "../work/Customers";
import type { Project } from "../work/model";
import {
  activityKinds,
  mood,
  partName,
  timeline,
  trend,
  why,
  type Activity,
  type ActivityInput,
  type ActivityKind,
  type ActivityList,
  type CompanyPage,
  type Entry,
  type Health,
  type HealthList,
  type PartName,
  type Settings,
} from "./model";
import { EditDialog, Text, maxAge } from "./parts";
import { useIncidents, useRequests } from "./Related";
import { localTime } from "./sales";

/** when is a time without its seconds. */
const when = (at: string) =>
  formatDateTime(at, { dateStyle: "medium", timeStyle: "short" });

const icons: Record<Entry["kind"], LucideIcon> = {
  call: Phone,
  meeting: Users,
  email: Mail,
  note: NotebookPen,
  request: Ticket,
  incident: Siren,
};

export function TimelinePanel({
  company: c,
  may,
  work,
}: {
  company: CompanyPage;
  may: boolean;
  work: boolean;
}) {
  const [limit, setLimit] = useState(50),
    [editing, setEditing] = useState<Activity | "new" | null>(null);
  const read = useList<ActivityList>(
      `/business/companies/${c.id}/activities?limit=${limit}`,
      { maxAge, keep: "business-activities-" + c.id, isEmpty: () => false },
    ),
    requests = useRequests(work && c.orgId ? c.name : null),
    incidents = useIncidents(c.id);
  const logged = read.data?.activities ?? [],
    more = (read.data?.total ?? 0) > logged.length;
  // What is older than the last entry read would leave a gap after it.
  const from = more ? Date.parse(logged[logged.length - 1].at) : 0;
  const entries = timeline(
    logged,
    requests.data?.items ?? [],
    incidents.data?.items ?? [],
  ).filter((e) => Date.parse(e.at) >= from);
  return (
    <Panel
      title="Timeline"
      action={
        may && (
          <button type="button" onClick={() => setEditing("new")}>
            Add Note
          </button>
        )
      }
    >
      <ListState read={read} loading="Loading the timeline…" empty={null}>
        {entries.length === 0 ? (
          <p className="muted">
            Nothing yet. Calls, meetings, emails and notes that you add appear
            here, with requests and incidents.
          </p>
        ) : (
          <ol className="bz-time">
            {entries.map((e) => {
              const Icon = icons[e.kind];
              return (
                <li key={e.id}>
                  <span className="bz-dot">
                    <Icon size={16} aria-hidden="true" />
                  </span>
                  <div>
                    <p className="bz-when">
                      {e.href ? (
                        <a href={e.href}>{e.title}</a>
                      ) : (
                        <b>{e.title}</b>
                      )}
                      <time dateTime={e.at}>{when(e.at)}</time>
                    </p>
                    <p className="bz-notes">{e.text}</p>
                    <p className="muted small">
                      {e.by}
                      {e.activity && may && (
                        <>
                          {" · "}
                          <button
                            type="button"
                            className="text-button"
                            aria-label={`Edit ${e.title}, ${when(e.at)}`}
                            onClick={() => setEditing(e.activity!)}
                          >
                            Edit
                          </button>
                        </>
                      )}
                    </p>
                  </div>
                </li>
              );
            })}
          </ol>
        )}
        {more && limit < 500 && (
          <button
            type="button"
            onClick={() => setLimit(Math.min(500, limit + 100))}
          >
            Show Older
          </button>
        )}
      </ListState>
      {editing && (
        <ActivityDialog
          company={c}
          activity={editing === "new" ? null : editing}
          kind="note"
          onClose={() => setEditing(null)}
        />
      )}
    </Panel>
  );
}

export function ActivityDialog({
  company: c,
  activity: a,
  kind,
  onClose,
}: {
  company: CompanyPage;
  activity: Activity | null;
  kind: ActivityKind;
  onClose: () => void;
}) {
  const [now] = useState(() => localTime(a ? new Date(a.at) : new Date()));
  return (
    <EditDialog
      title={a ? "Edit Entry" : kind === "call" ? "Log a Call" : "Add Note"}
      start={{
        kind: a?.kind ?? kind,
        contactId: a?.contactId ?? "",
        body: a?.body ?? "",
        when: now,
      }}
      save={({ when, ...v }) => {
        const input: ActivityInput = {
          ...v,
          // An untouched time keeps its seconds.
          at: when && when !== now ? new Date(when).toISOString() : null,
          revision: a?.revision ?? 0,
        };
        return a
          ? api("/business/activities/" + a.id, "PUT", input)
          : api(`/business/companies/${c.id}/activities`, "POST", input);
      }}
      remove={
        a
          ? {
              label: "Delete Entry",
              body: "This cannot be undone.",
              run: () => api("/business/activities/" + a.id, "DELETE"),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <div className="form-grid">
            <Field label="Kind">
              <select
                value={v.kind}
                onChange={(e) => set({ kind: e.target.value as ActivityKind })}
              >
                {activityKinds.map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Who You Spoke With">
              <select
                value={v.contactId}
                onChange={(e) => set({ contactId: e.target.value })}
              >
                <option value="">Nobody in particular</option>
                {c.people.map((k) => (
                  <option key={k.id} value={k.id}>
                    {k.name}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <Text
            label="What Was Said"
            required
            rows={5}
            max={10000}
            value={v.body}
            onChange={(body) => set({ body })}
            hint="Everyone here who may read customers can read it. The customer cannot."
          />
          <Text
            label="When"
            type="datetime-local"
            value={v.when}
            onChange={(when) => set({ when })}
          />
        </>
      )}
    </EditDialog>
  );
}

export const useHealth = (company = "") =>
  useList<HealthList>("/business/health" + (company && "?company=" + company), {
    maxAge,
    isEmpty: () => false,
  });

export function Mood({ health }: { health?: Pick<Health, "score"> }) {
  const [tone, word] = mood(health?.score ?? null);
  return (
    <Status tone={tone}>
      {health?.score != null ? `${health.score} ${word}` : word}
    </Status>
  );
}

export function HealthPanel({
  company,
  may,
}: {
  company: string;
  may: boolean;
}) {
  const read = useHealth(company),
    h = read.data?.health[0],
    [asking, setAsking] = useState(false);
  return (
    <Panel
      title="Health"
      action={
        <button type="button" onClick={() => setAsking(true)}>
          How It Is Scored
        </button>
      }
    >
      <ListState read={read} loading="Loading the score…" empty={null}>
        {h && (
          <>
            <div className="bz-score">
              {h.score !== null && <b>{h.score}</b>}
              <span>
                <Status tone={mood(h.score)[0]}>{mood(h.score)[1]}</Status>
                <small>
                  {h.score === null
                    ? "Link servers or monitors, or its organisation in Work."
                    : trend(h) || "out of 100"}
                </small>
              </span>
            </div>
            <ul className="bz-parts">
              {h.parts
                .filter((p) => p.most > 0)
                .map((p) => (
                  <li key={p.part}>
                    <span>{partName[p.part]}</span>
                    <b>{p.measured ? `${p.points} of ${p.most}` : "—"}</b>
                    {p.measured && (
                      <progress
                        value={p.points}
                        max={p.most}
                        aria-label={`${partName[p.part]}: ${p.points} of ${p.most} points`}
                      />
                    )}
                    <small>{why(p)}</small>
                  </li>
                ))}
            </ul>
          </>
        )}
      </ListState>
      {asking && <ScoreDialog may={may} onClose={() => setAsking(false)} />}
    </Panel>
  );
}

const explained: Record<PartName, string> = {
  uptime: "Checks that passed in 30 days. 98% or less gives nothing.",
  slas: "Goals met in 30 days.",
  ratings: "The average rating in 90 days.",
  requests:
    "Fewer points for each request open for over 7 days. Five or more give nothing.",
};

/** ScoreDialog says how a score is made, and changes how much each part
 * counts. */
export function ScoreDialog({
  may,
  onClose,
}: {
  may: boolean;
  onClose: () => void;
}) {
  const read = useList<Settings>("/business/settings", {
    maxAge: 0,
    isEmpty: () => false,
  });
  const parts = Object.keys(partName) as PartName[];
  if (!read.data)
    return (
      <Modal title="How Health Is Scored" onClose={onClose} medium>
        <ListState read={read} loading="Loading…" empty={null}>
          {null}
        </ListState>
      </Modal>
    );
  const text = (
    <p>
      The score is a share of the points of every part that was measured. A part
      with nothing to measure doesn't count. 80 and over is Healthy, and under
      60 is At Risk.
    </p>
  );
  if (!may)
    return (
      <Modal title="How Health Is Scored" onClose={onClose} medium>
        {text}
        <ul className="bz-parts">
          {parts.map((p) => (
            <li key={p}>
              <span>{partName[p]}</span>
              <b>{read.data!.weights[p]} points</b>
              <small>{explained[p]}</small>
            </li>
          ))}
        </ul>
      </Modal>
    );
  return (
    <EditDialog
      title="How Health Is Scored"
      start={read.data}
      save={(v) => api("/business/settings", "PUT", v)}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          {text}
          {parts.map((p) => (
            <Field
              key={p}
              label={partName[p] + ", in Points"}
              hint={explained[p]}
            >
              <input
                type="number"
                required
                min={0}
                max={100}
                value={v.weights[p]}
                onChange={(e) =>
                  set({
                    weights: { ...v.weights, [p]: Number(e.target.value) },
                  })
                }
              />
            </Field>
          ))}
        </>
      )}
    </EditDialog>
  );
}

/** RaiseForCompany asks which service desk, then for the request. */
export function RaiseForCompany({
  company: c,
  onClose,
}: {
  company: CompanyPage;
  onClose: () => void;
}) {
  const [desks, setDesks] = useState<Project[] | null>(null),
    [desk, setDesk] = useState<Project | null>(null),
    [error, setError] = useState("");
  const people = c.people.filter((k) => k.account);
  useEffect(() => {
    api<Project[]>("/work/projects")
      .then((all) => {
        const open = all.filter(
          (p) => p.desk && !p.archivedAt && p.can.includes("create"),
        );
        setDesks(open);
        if (open.length === 1) setDesk(open[0]);
      })
      .catch((e) => setError(message(e)));
  }, []);
  if (desk && people.length)
    return (
      <RaiseRequest
        project={desk}
        orgId={c.orgId}
        customers={people.map((k) => ({ value: k.account, label: k.name }))}
        onClose={onClose}
      />
    );
  return (
    <Modal title="Raise a Request" onClose={onClose} medium>
      <ErrorBox error={error} />
      {!people.length ? (
        <p>
          Nobody at {c.name} has a support account yet. Add a customer to its
          organisation in Work first.
        </p>
      ) : desks?.length === 0 ? (
        <p>There is no service desk that you may use.</p>
      ) : (
        <Field label="Service Desk">
          <select
            value=""
            onChange={(e) =>
              setDesk(desks?.find((p) => p.id === e.target.value) ?? null)
            }
          >
            <option value="">Choose one</option>
            {desks?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
      )}
    </Modal>
  );
}
