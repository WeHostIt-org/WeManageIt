// Business's Follow-Ups (#Business%20follow-ups): what you promised
// customers, and when. Each one is a task in Work.
import { useState } from "react";
import {
  CalendarDays,
  CalendarPlus,
  NotebookPen,
  Phone,
  Plus,
  Settings2,
  type LucideIcon,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { issueHash } from "../work/model";
import { CopyLine } from "./Leads";
import { ProjectField, useProjects } from "./Playbooks";
import {
  day,
  pageHash,
  type CompanyList,
  type FollowUp,
  type FollowUpKind,
  type FollowUpList,
  type Overview,
  type Ref,
  type Settings,
} from "./model";
import {
  EditDialog,
  NoRight,
  Text,
  changed,
  maxAge,
  useAddress,
  useMe,
} from "./parts";
import {
  dayOf,
  followUpGroups,
  groupOf,
  localDay,
  localTime,
  remindAt,
  type Remind,
} from "./sales";
import "./business.css";

const kindsOf: readonly (readonly [FollowUpKind, string, LucideIcon])[] = [
  ["call", "Call", Phone],
  ["meeting", "Meeting", CalendarDays],
  ["task", "Task", NotebookPen],
];

const useFollowUps = (company = "") =>
  useList<FollowUpList>(
    "/business/follow-ups" + (company && "?company=" + company),
    { maxAge, isEmpty: (d) => d.followUps.length === 0 },
  );

/** whenText is a follow-up's day, with its time unless Work moved it. */
const whenText = (f: FollowUp) => {
  const at = new Date(f.at);
  return dayOf(f) !== localDay(at)
    ? day(f.day)
    : localDay(at) === localDay(new Date())
      ? formatDateTime(f.at, { timeStyle: "short" })
      : formatDateTime(f.at, { dateStyle: "medium", timeStyle: "short" });
};

export default function BusinessFollowUps() {
  const me = useMe(),
    at = useAddress("follow-ups"),
    whose = at.get("who"),
    may = me.data?.customers === "manage",
    read = useFollowUps(),
    companies = useList<CompanyList>(
      may ? "/business/companies?limit=500" : null,
      { maxAge },
    ),
    [dialog, setDialog] = useState<"" | "add" | "calendar" | "project">("");
  if (me.data?.customers === "")
    return (
      <>
        <Title />
        <NoRight what="Follow-Ups" right="Read customers" />
      </>
    );
  if (me.data?.work === false)
    return (
      <>
        <Title />
        <Empty title="Work Is Not Part of This Edition">
          Each follow-up is a task in Work.
        </Empty>
      </>
    );
  const all = read.data?.followUps ?? [],
    list = all.filter((f) => !whose || f.account === whose),
    accounts = [
      ...new Map(
        all.filter((f) => f.account).map((f) => [f.account, f.assignee]),
      ),
    ],
    now = new Date();
  return (
    <>
      <Title
        action={
          <div className="bz-actions">
            {may && read.data?.project && (
              <button type="button" onClick={() => setDialog("project")}>
                <Settings2 size={16} aria-hidden="true" />
                Project
              </button>
            )}
            <button type="button" onClick={() => setDialog("calendar")}>
              <CalendarPlus size={16} aria-hidden="true" />
              Add to Your Calendar
            </button>
            {may && (
              <button
                type="button"
                className="primary"
                onClick={() => setDialog("add")}
              >
                <Plus size={16} aria-hidden="true" />
                Add Follow-Up
              </button>
            )}
          </div>
        }
      />
      {(accounts.length > 1 || whose) && (
        <div className="bz-bar">
          <div className="bz-owner">
            <Choice
              aria-label="Whose"
              value={whose}
              options={[
                { value: "", label: "Everyone" },
                ...accounts.map(([value, label]) => ({ value, label })),
              ]}
              onChange={(who) => at.set({ who })}
            />
          </div>
        </div>
      )}
      <ListState
        read={read}
        loading="Loading follow-ups…"
        empty={
          <Empty title="Nothing to Follow Up">
            Add what you promised a customer, with a day and a reminder.
          </Empty>
        }
      >
        {!list.length && <Empty title="Nothing to Follow Up">{null}</Empty>}
        <div className="bz-stack">
          {followUpGroups.map((g) => {
            const part = list
              .filter((f) => groupOf(f, now) === g)
              .sort(
                (a, b) =>
                  dayOf(a).localeCompare(dayOf(b)) ||
                  Date.parse(a.at) - Date.parse(b.at),
              );
            return part.length ? (
              <Panel key={g} title={g} meta={part.length}>
                <Rows list={part} may={may} late={g === "Overdue"} />
              </Panel>
            ) : null;
          })}
        </div>
      </ListState>
      <p className="muted small">Work keeps each follow-up as a task.</p>
      {dialog === "add" && (
        <FollowUpDialog
          me={me.data}
          companies={companies.data?.companies ?? []}
          onClose={() => setDialog("")}
        />
      )}
      {dialog === "calendar" && (
        <CalendarDialog onClose={() => setDialog("")} />
      )}
      {dialog === "project" && <ProjectDialog onClose={() => setDialog("")} />}
    </>
  );
}

const Title = ({ action }: { action?: React.ReactNode }) => (
  <SectionTitle
    helpDoc="business"
    eyebrow="BUSINESS"
    title="Follow-Ups"
    description="What you promised customers, and when."
    action={action}
  />
);

function Rows({
  list,
  may,
  late,
  company,
}: {
  list: FollowUp[];
  may: boolean;
  late?: boolean;
  /** company says the list is on a company's page. */
  company?: boolean;
}) {
  const [busy, setBusy] = useState(""),
    [error, setError] = useState(""),
    [moving, setMoving] = useState<FollowUp | null>(null);
  return (
    <>
      <ErrorBox error={error} />
      <ul className="bz-rows">
        {list.map((f) => {
          const Icon = kindsOf.find(([k]) => k === f.kind)![2],
            time = whenText(f);
          return (
            <li key={f.issue}>
              {may && (
                <label className="check bz-done">
                  <input
                    type="checkbox"
                    aria-label={"Done: " + f.about}
                    checked={busy === f.issue}
                    disabled={!!busy}
                    onChange={async () => {
                      setBusy(f.issue);
                      setError("");
                      try {
                        await api(
                          `/business/follow-ups/${f.issue}/done`,
                          "POST",
                        );
                      } catch (e) {
                        setError(message(e));
                      } finally {
                        setBusy("");
                        changed();
                      }
                    }}
                  />
                </label>
              )}
              <Icon size={16} aria-hidden="true" className="bz-kind" />
              <div>
                <a href={issueHash(f.key)}>{f.about}</a>
                <small>
                  {!company && (
                    <>
                      <a href={pageHash("companies", { company: f.companyId })}>
                        {f.company}
                      </a>
                      ,{" "}
                    </>
                  )}
                  {f.assignee || "nobody"}
                </small>
              </div>
              {late ? (
                <Status tone="bad">{time}</Status>
              ) : (
                <span className="muted">{time}</span>
              )}
              {may && (
                <button
                  type="button"
                  aria-label={"Move " + f.about}
                  onClick={() => setMoving(f)}
                >
                  Move
                </button>
              )}
            </li>
          );
        })}
      </ul>
      {moving && <MoveDialog f={moving} onClose={() => setMoving(null)} />}
    </>
  );
}

/** FollowUpPanel is a company's own follow-ups, on its page. */
export function FollowUpPanel({ company, me }: { company: Ref; me: Overview }) {
  const read = useFollowUps(company.id),
    may = me.customers === "manage",
    [adding, setAdding] = useState(false);
  return (
    <Panel
      title="Follow-Ups"
      action={
        may && (
          <button type="button" onClick={() => setAdding(true)}>
            <Plus size={16} aria-hidden="true" />
            Add Follow-Up
          </button>
        )
      }
    >
      <ListState
        read={read}
        loading="Loading follow-ups…"
        empty={<p className="muted">Nothing to follow up.</p>}
      >
        <Rows list={read.data?.followUps ?? []} may={may} company />
      </ListState>
      {adding && (
        <FollowUpDialog
          company={company}
          me={me}
          onClose={() => setAdding(false)}
        />
      )}
    </Panel>
  );
}

/** nextMorning is 10 o'clock tomorrow. */
function nextMorning() {
  const d = new Date();
  d.setDate(d.getDate() + 1);
  d.setHours(10, 0, 0, 0);
  return localTime(d);
}

const timeOf = (when: string, remind: Remind) => {
  const at = new Date(when);
  return {
    at: at.toISOString(),
    day: when.slice(0, 10),
    remindAt: remindAt(at, remind),
  };
};

function RemindField({
  value,
  keep,
  onChange,
}: {
  value: Remind;
  /** keep is a reminder already set, to leave as it is. */
  keep?: string | null;
  onChange: (remind: Remind) => void;
}) {
  return (
    <Field label="Remind">
      <select
        value={value}
        onChange={(e) => onChange(e.target.value as Remind)}
      >
        {keep && (
          <option value="keep">
            {formatDateTime(keep, { dateStyle: "medium", timeStyle: "short" })}
          </option>
        )}
        <option value="soon">15 Minutes Before</option>
        <option value="morning">The Morning Before</option>
        <option value="none">Not at All</option>
      </select>
    </Field>
  );
}

function MoveDialog({ f, onClose }: { f: FollowUp; onClose: () => void }) {
  const at = new Date(f.at),
    moved = dayOf(f) !== localDay(at),
    start: { when: string; remind: Remind } = {
      when: moved ? f.day + localTime(at).slice(10) : localTime(at),
      remind: !f.remindAt ? "none" : moved ? "soon" : "keep",
    };
  return (
    <EditDialog
      title={"Move " + f.about}
      start={start}
      save={(v) => {
        const to = timeOf(v.when, v.remind);
        return api("/business/follow-ups/" + f.issue, "PUT", {
          ...to,
          remindAt: v.remind === "keep" ? f.remindAt : to.remindAt,
        });
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <div className="form-grid">
          <Text
            label="When"
            type="datetime-local"
            required
            value={v.when}
            onChange={(when) =>
              // A reminder of the old time would come at the wrong moment.
              set({ when, remind: v.remind === "keep" ? "soon" : v.remind })
            }
          />
          <RemindField
            value={v.remind}
            keep={v.when === start.when ? f.remindAt : null}
            onChange={(remind) => set({ remind })}
          />
        </div>
      )}
    </EditDialog>
  );
}

export function FollowUpDialog({
  company,
  companies,
  me,
  onClose,
}: {
  company?: Ref;
  companies?: Ref[];
  me?: Overview;
  onClose: () => void;
}) {
  const settings = useList<Settings>("/business/settings", {
    maxAge: 0,
    isEmpty: () => false,
  });
  if (!settings.data)
    return (
      <Modal title="Add Follow-Up" onClose={onClose} medium>
        <ListState read={settings} loading="Loading…" empty={null}>
          {null}
        </ListState>
      </Modal>
    );
  // The first follow-up asks where they go.
  if (!settings.data.taskProject)
    return <ProjectDialog first onClose={onClose} />;
  return (
    <EditDialog
      title="Add Follow-Up"
      saveLabel="Add Follow-Up"
      start={{
        kind: "call" as FollowUpKind,
        companyId: company?.id ?? "",
        about: "",
        account: "",
        when: nextMorning(),
        remind: "soon" as Remind,
      }}
      save={({ when, remind, ...v }) => {
        if (!v.companyId) throw new Error("Choose a customer.");
        return api("/business/follow-ups", "POST", {
          ...v,
          ...timeOf(when, remind),
        });
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Field label="What">
            <select
              value={v.kind}
              onChange={(e) => set({ kind: e.target.value as FollowUpKind })}
            >
              {kindsOf.map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          {!company && (
            <Field label="Company" required>
              <Choice
                value={v.companyId}
                options={[
                  { value: "", label: "Choose one" },
                  ...(companies ?? []).map((c) => ({
                    value: c.id,
                    label: c.name,
                  })),
                ]}
                onChange={(companyId) => set({ companyId })}
              />
            </Field>
          )}
          <Text
            label="About"
            required
            max={200}
            value={v.about}
            onChange={(about) => set({ about })}
          />
          <div className="form-grid">
            <Text
              label="When"
              type="datetime-local"
              required
              value={v.when}
              onChange={(when) => set({ when })}
            />
            <RemindField
              value={v.remind}
              onChange={(remind) => set({ remind })}
            />
          </div>
          <Field label="Who Does It">
            <Choice
              value={v.account}
              options={[
                { value: "", label: "You" },
                ...(me?.owners ?? [])
                  .filter((o) => o.account)
                  .map((o) => ({ value: o.account, label: o.name })),
              ]}
              onChange={(account) => set({ account })}
            />
          </Field>
        </>
      )}
    </EditDialog>
  );
}

function ProjectDialog({
  first,
  onClose,
}: {
  first?: boolean;
  onClose: () => void;
}) {
  const read = useList<Settings>("/business/settings", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    { projects, error } = useProjects();
  if (!read.data) return null;
  return (
    <EditDialog
      title={first ? "Where Follow-Ups Go" : "Project of Follow-Ups"}
      start={read.data}
      save={(v) => api("/business/settings", "PUT", v)}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <ErrorBox error={error} />
          {first && (
            <p>
              Each follow-up is a task in Work. Choose the project that keeps
              them, once for everyone. Then add your follow-up.
            </p>
          )}
          <ProjectField
            projects={projects}
            by="id"
            value={v.taskProject}
            hint="Only people who can see that project see its follow-ups."
            onChange={(taskProject) => set({ taskProject })}
          />
        </>
      )}
    </EditDialog>
  );
}

type CalendarStatus = { active: boolean; url: string; leaveUrl: string };

/** CalendarDialog makes the reader's private addresses: of their follow-ups,
 * or of their leave. */
export function CalendarDialog({
  leave,
  onClose,
}: {
  leave?: boolean;
  onClose: () => void;
}) {
  const read = useList<CalendarStatus>("/business/calendar", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    what = leave ? "leave" : "follow-ups",
    [url, setUrl] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const active = !!read.data?.active || !!url;
  return (
    <Modal
      title="Add to Your Calendar"
      onClose={onClose}
      medium
      closeOnBackdrop={!url}
    >
      <p>
        Google Calendar, Outlook and Apple Calendar can show your {what}. They
        read them from a private address.
      </p>
      <ErrorBox error={error} />
      <ListState read={read} loading="Loading…" empty={null}>
        {url ? (
          <>
            <CopyLine label="Private Address" value={url} />
            <p className="muted small">
              Copy it now, it is shown only once. Anyone with it can read your{" "}
              {what}.
            </p>
          </>
        ) : (
          active && (
            <p>
              You have an address already. It was shown once, when it was made.
              A new one ends the old one, also for your other calendars from
              Business and Work.
            </p>
          )
        )}
        <p className="muted small">
          Changes made in the other calendar do not come back.
        </p>
        <div className="form-actions">
          <button
            type="button"
            className={active ? "" : "primary"}
            disabled={busy}
            onClick={async () => {
              if (
                active &&
                !(await confirmAction({
                  title: "Make a New Address?",
                  body: "Calendars that use the old one stop showing your follow-ups, your leave and your tasks from Work.",
                  confirmLabel: "Make a New Address",
                  danger: true,
                }))
              )
                return;
              setBusy(true);
              setError("");
              try {
                const made = await api<CalendarStatus>(
                  "/business/calendar",
                  "POST",
                );
                setUrl(leave ? made.leaveUrl : made.url);
              } catch (e) {
                setError(message(e));
              } finally {
                setBusy(false);
              }
            }}
          >
            {active ? "Make a New Address" : "Make an Address"}
          </button>
        </div>
      </ListState>
    </Modal>
  );
}
