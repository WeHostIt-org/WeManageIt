// Business's Time Sheets (#Business%20time%20sheets): the hours of a week,
// from the work logs in Work and added by hand (docs/BUSINESS.md).
import { useState } from "react";
import { Download, Plus, Send } from "lucide-react";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { ListState } from "../../components/ListState";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { Moves } from "./Leave";
import { day, type CompanyList, type Overview } from "./model";
import { EditDialog, Text, maxAge, saveFile, useAddress, useMe } from "./parts";
import {
  addDays,
  dayName,
  daysFrom,
  daysText,
  hoursText,
  minutesOf,
  mondayOf,
  sheetState,
  today,
  type Sheet,
} from "./staff";
import { sendTo, useAct, type Act } from "./staffparts";
import "./business.css";

export default function BusinessTimeSheets() {
  const me = useMe(),
    at = useAddress("time sheets"),
    asked = at.get("week"),
    week = mondayOf(/^\d{4}-\d\d-\d\d$/.test(asked) ? asked : today()),
    go = (w: string) => at.set({ week: w === mondayOf(today()) ? "" : w }),
    act = useAct(),
    manage = me.data?.people === "manage",
    team = !!(manage || me.data?.leads),
    own = useList<Sheet>(me.data?.self ? "/business/time?week=" + week : null, {
      keep: "own-sheet",
      maxAge,
      isEmpty: () => false,
    }),
    sheets = useList<{ sheets: Sheet[] }>(
      team ? "/business/time/team?week=" + week : null,
      { keep: "team-sheets", maxAge, isEmpty: (d) => d.sheets.length === 0 },
    ),
    [dialog, setDialog] = useState<"" | "add" | "payroll">(""),
    [returning, setReturning] = useState<Sheet | null>(null),
    mine = own.data;
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Time Sheets"
        description="Hours come from work logs, so most people only check them."
        action={
          manage && (
            <button type="button" onClick={() => setDialog("payroll")}>
              <Download size={16} aria-hidden="true" />
              Export for Payroll
            </button>
          )
        }
      />
      <div className="bz-bar">
        <h2 className="bz-week">Week of {day(week)}</h2>
        <Moves
          what="week"
          onBack={() => go(addDays(week, -7))}
          onNow={() => go(mondayOf(today()))}
          onOn={() => go(addDays(week, 7))}
        />
      </div>
      {act.says}
      <div className="bz-stack">
        {me.data?.self && (
          <Panel
            title="Your Hours"
            action={
              mine && (
                <div className="bz-actions">
                  <SheetState of={mine} />
                  {(mine.state === "" || mine.state === "returned") && (
                    <>
                      <button type="button" onClick={() => setDialog("add")}>
                        <Plus size={16} aria-hidden="true" />
                        Add Hours
                      </button>
                      <button
                        type="button"
                        className="primary"
                        disabled={act.busy}
                        onClick={() =>
                          void act.run(
                            () => sendTo(`time/${week}/send`),
                            "Your hours were sent for approval.",
                          )
                        }
                      >
                        <Send size={16} aria-hidden="true" />
                        Send for Approval
                      </button>
                    </>
                  )}
                </div>
              )
            }
          >
            <ListState read={own} loading="Loading your hours…" empty={null}>
              {mine && <Hours of={mine} act={act} mine />}
            </ListState>
          </Panel>
        )}
        {team && (
          <ListState
            read={sheets}
            loading="Loading the team's hours…"
            empty={
              <Panel title="Your Team">
                <p className="muted">Nobody has a time sheet for this week.</p>
              </Panel>
            }
          >
            {sheets.data?.sheets.map((s) => (
              <Panel
                key={s.personId}
                title={s.person}
                action={
                  <div className="bz-actions">
                    <SheetState of={s} />
                    {s.state === "sent" && (
                      <button
                        type="button"
                        disabled={act.busy}
                        aria-label={`Ask ${s.person} to change their hours`}
                        onClick={() => setReturning(s)}
                      >
                        Ask to Change
                      </button>
                    )}
                    {(s.state !== "approved" || s.approved !== s.total) && (
                      <button
                        type="button"
                        disabled={act.busy}
                        aria-label={"Approve the hours of " + s.person}
                        onClick={() =>
                          void act.run(
                            () =>
                              sendTo(`time/${week}/answer`, {
                                personId: s.personId,
                                approve: true,
                                note: "",
                              }),
                            `The hours of ${s.person} were approved.`,
                          )
                        }
                      >
                        Approve
                      </button>
                    )}
                  </div>
                }
              >
                <Hours of={s} act={act} />
              </Panel>
            ))}
          </ListState>
        )}
        {me.data && !me.data.self && !team && (
          <Empty title="Your Account Is Not in the Directory">
            Ask someone who manages people to add it. Then your hours are here.
          </Empty>
        )}
      </div>
      {dialog === "add" && me.data && (
        <AddHours me={me.data} week={week} onClose={() => setDialog("")} />
      )}
      {dialog === "payroll" && <Payroll onClose={() => setDialog("")} />}
      {returning && (
        <EditDialog
          title={"Ask " + returning.person + " to Change Their Hours"}
          saveLabel="Send Back"
          start={{ note: "" }}
          save={(v) =>
            sendTo(`time/${week}/answer`, {
              personId: returning.personId,
              approve: false,
              note: v.note,
            })
          }
          onClose={() => setReturning(null)}
        >
          {(v, set) => (
            <Text
              label="What Should Change"
              required
              rows={3}
              max={300}
              value={v.note}
              onChange={(note) => set({ note })}
            />
          )}
        </EditDialog>
      )}
    </>
  );
}

function SheetState({ of: s }: { of: Sheet }) {
  const [tone, words] = sheetState[s.state];
  return s.state === "approved" && s.approved !== s.total ? (
    <Status tone="warn">Changed Since Approval</Status>
  ) : (
    <Status tone={tone}>{words}</Status>
  );
}

function Hours({ of: s, act, mine }: { of: Sheet; act: Act; mine?: boolean }) {
  const days = daysFrom(s.week, 7),
    open = mine && (s.state === "" || s.state === "returned");
  return (
    <>
      {s.note && s.state === "returned" && (
        <p>
          {s.decidedBy} asks for a change: “{s.note}”
        </p>
      )}
      {s.lines.length === 0 ? (
        <p className="muted">
          No hours yet. {hoursText(s.expected)} are expected.
        </p>
      ) : (
        <TableWrap grid label={"Hours of " + s.person} className="bz-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Worked On</th>
                {days.map((d) => (
                  <th key={d} scope="col" className="num">
                    {dayName(d)}
                  </th>
                ))}
                <th scope="col" className="num">
                  Total
                </th>
                {open && (
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {s.lines.map((l, n) => (
                <tr key={l.id || n}>
                  <th scope="row">
                    {l.about}
                    {l.company && <small>{l.company}</small>}
                  </th>
                  {l.minutes.map((m, i) => (
                    <td key={i} className="num">
                      {m ? hoursText(m) : ""}
                    </td>
                  ))}
                  <td className="num">{hoursText(l.total)}</td>
                  {open && (
                    <td>
                      {l.id && (
                        <button
                          type="button"
                          disabled={act.busy}
                          aria-label={"Remove " + l.about}
                          onClick={() =>
                            void act.run(() =>
                              sendTo("time/hours/" + l.id, undefined, "DELETE"),
                            )
                          }
                        >
                          Remove
                        </button>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
            <tfoot>
              <tr>
                <th scope="row">Total</th>
                {days.map((d, i) => (
                  <td key={d} className="num">
                    {hoursText(s.lines.reduce((n, l) => n + l.minutes[i], 0))}
                  </td>
                ))}
                <td className="num">{hoursText(s.total)}</td>
                {open && <td />}
              </tr>
            </tfoot>
          </table>
        </TableWrap>
      )}
      <p className="muted small">
        {hoursText(s.total)} of {hoursText(s.expected)} hours
        {s.leave > 0 && `, ${daysText(s.leave)} of leave`}
        {s.state === "approved" &&
          `. Approved by ${s.decidedBy}${s.decidedFor ? " for " + s.decidedFor : ""}: ${hoursText(s.approved)} hours`}
        .
      </p>
    </>
  );
}

function AddHours({
  me,
  week,
  onClose,
}: {
  me: Overview;
  week: string;
  onClose: () => void;
}) {
  const companies = useList<CompanyList>(
      me.customers ? "/business/companies?limit=500" : null,
      { maxAge },
    ),
    days = daysFrom(week, 7);
  return (
    <EditDialog
      title="Add Hours"
      saveLabel="Add Hours"
      start={{
        day: days.includes(today()) ? today() : week,
        hours: "",
        about: "",
        companyId: "",
      }}
      save={({ hours, ...v }) => {
        const minutes = minutesOf(hours);
        if (!minutes) throw new Error("Write the hours as 1.5 or 1:30.");
        return sendTo("time/hours", { ...v, minutes });
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            Time on a task belongs in its work log, which shows here by itself.
            Add the rest.
          </p>
          <div className="form-grid">
            <Field label="Day">
              <select
                value={v.day}
                onChange={(e) => set({ day: e.target.value })}
              >
                {days.map((d) => (
                  <option key={d} value={d}>
                    {dayName(d)}
                  </option>
                ))}
              </select>
            </Field>
            <Text
              label="Hours"
              required
              placeholder="1.5 or 1:30"
              value={v.hours}
              onChange={(hours) => set({ hours })}
            />
          </div>
          <Text
            label="What You Did"
            required
            max={200}
            value={v.about}
            onChange={(about) => set({ about })}
          />
          {me.customers && (
            <Field label="Customer">
              <Choice
                value={v.companyId}
                options={[
                  { value: "", label: "None" },
                  ...(companies.data?.companies ?? []).map((c) => ({
                    value: c.id,
                    label: c.name,
                  })),
                ]}
                onChange={(companyId) => set({ companyId })}
              />
            </Field>
          )}
        </>
      )}
    </EditDialog>
  );
}

/** lastHalf is the half month before today, as many are paid. */
export function lastHalf(now: string) {
  const month = now.slice(0, 8);
  if (now.slice(8) > "15") return { from: month + "01", until: month + "15" };
  const until = addDays(month + "01", -1);
  return { from: until.slice(0, 8) + "16", until };
}

function Payroll({ onClose }: { onClose: () => void }) {
  return (
    <EditDialog
      title="Export for Payroll"
      saveLabel="Download CSV"
      start={lastHalf(today())}
      save={(v) =>
        saveFile("/business/time/payroll.csv?" + new URLSearchParams(v))
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            Hours and days of leave for each person, for your payroll system.
            Hours that nobody approved have their own column.
          </p>
          <div className="form-grid">
            <Text
              label="First Day"
              type="date"
              required
              value={v.from}
              onChange={(from) => set({ from })}
            />
            <Text
              label="Last Day"
              type="date"
              required
              value={v.until}
              onChange={(until) => set({ until })}
            />
          </div>
          <p className="muted small">
            WeManageIt does not calculate pay or tax.
          </p>
        </>
      )}
    </EditDialog>
  );
}
