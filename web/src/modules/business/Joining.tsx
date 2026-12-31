// Business's Joining and Leaving (#Business%20joining%20and%20leaving): one
// checklist for each person, with steps for people and steps that run by
// themselves (docs/BUSINESS.md).
import { useRef, useState } from "react";
import { Link2, LogOut, Plus, Settings2, UserPlus } from "lucide-react";
import { api } from "../../lib/api";
import { formatDateTime, timeZones } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, Field, Modal, SectionTitle } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { CopyLine } from "./Leads";
import { day, pageHash, type Person } from "./model";
import { EditDialog, Text, useMe } from "./parts";
import {
  addDays,
  phases,
  today,
  type Auto,
  type Checklist,
  type Checklists,
  type PeopleSettings,
  type Phase,
  type Step,
  type StepInput,
} from "./staff";
import {
  Check,
  PersonField,
  sendTo,
  useAct,
  usePeople,
  usePeopleSettings,
  type Act,
} from "./staffparts";
import "./business.css";

type Open =
  | { what: "joining" | "leaving" | "settings" }
  | { what: "edit" | "guest"; of: Checklist };

export default function BusinessJoining() {
  const me = useMe(),
    manage = me.data?.people === "manage",
    read = useList<Checklists>("/business/checklists", {
      maxAge: 0,
      isEmpty: (d) => d.checklists.length === 0,
    }),
    people = usePeople(manage),
    act = useAct(),
    [open, setOpen] = useState<Open | null>(null),
    close = () => setOpen(null);
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Joining and Leaving"
        description="One checklist for paperwork, access and equipment."
        action={
          manage && (
            <div className="bz-actions">
              <button
                type="button"
                onClick={() => setOpen({ what: "settings" })}
              >
                <Settings2 size={16} aria-hidden="true" />
                Usual Steps
              </button>
              <button
                type="button"
                onClick={() => setOpen({ what: "leaving" })}
              >
                <LogOut size={16} aria-hidden="true" />
                Someone Is Leaving
              </button>
              <button
                type="button"
                className="primary"
                onClick={() => setOpen({ what: "joining" })}
              >
                <UserPlus size={16} aria-hidden="true" />
                Someone Is Joining
              </button>
            </div>
          )
        }
      />
      {act.says}
      <ListState
        read={read}
        loading="Loading checklists…"
        empty={
          <Empty title="Nobody Is Joining or Leaving">
            {manage
              ? "Start a checklist when someone does."
              : "Steps for you show here."}
          </Empty>
        }
      >
        <div className="bz-two even">
          {read.data?.checklists.map((c) => (
            <Card
              key={c.id}
              of={c}
              all={read.data!}
              act={act}
              manage={manage}
              hr={!!me.data?.hr}
              onOpen={(what) => setOpen({ what, of: c })}
            />
          ))}
        </div>
      </ListState>
      {open?.what === "joining" && (
        <JoiningDialog people={people.data?.people} onClose={close} />
      )}
      {open?.what === "leaving" && (
        <LeavingDialog people={people.data?.people} onClose={close} />
      )}
      {open?.what === "settings" && (
        <UsualSteps people={people.data?.people} onClose={close} />
      )}
      {open?.what === "edit" && (
        <ChangeDialog
          of={open.of}
          people={people.data?.people}
          onClose={close}
        />
      )}
      {open?.what === "guest" && (
        <GuestDialog person={open.of} act={act} onClose={close} />
      )}
    </>
  );
}

function Card({
  of: c,
  all,
  act,
  manage,
  hr,
  onOpen,
}: {
  of: Checklist;
  all: Checklists;
  act: Act;
  manage: boolean;
  hr: boolean;
  onOpen: (what: "edit" | "guest") => void;
}) {
  const done = c.steps.filter((s) => s.doneAt).length;
  return (
    <Panel
      title={c.person}
      meta={`${done} of ${c.steps.length} done`}
      action={
        manage && (
          <RowMenu
            label={c.person}
            actions={[
              { label: "Change Steps", onSelect: () => onOpen("edit") },
              ...(hr && c.kind === "joining"
                ? [
                    {
                      label: "Page Without an Account",
                      icon: Link2,
                      onSelect: () => onOpen("guest"),
                    },
                  ]
                : []),
              {
                label: "Close Checklist",
                danger: done < c.steps.length,
                onSelect: async () => {
                  if (
                    done === c.steps.length ||
                    (await confirmAction({
                      title: "Close the Checklist?",
                      body: `${c.steps.length - done} of its steps are not done. Steps that run by themselves will not run any more.`,
                      confirmLabel: "Close Checklist",
                      danger: true,
                    }))
                  )
                    void act.run(
                      () => sendTo("checklists/" + c.id, undefined, "DELETE"),
                      `The checklist of ${c.person} was closed.`,
                    );
                },
              },
            ]}
          />
        )
      }
    >
      <p>
        {c.title && c.title + ", "}
        {c.kind === "joining" ? "starts " : "last day "}
        {day(c.day)}
      </p>
      {phases(c.kind).map(([phase, name]) => {
        const steps = c.steps.filter((s) => s.phase === phase);
        return (
          steps.length > 0 && (
            <div key={phase}>
              <h3>{name}</h3>
              <ul className="bz-rows">
                {steps.map((s) => (
                  <StepRow key={s.id} s={s} c={c} all={all} act={act} />
                ))}
              </ul>
            </div>
          )
        );
      })}
      {c.kind === "leaving" && (
        <>
          <p>
            {c.heir
              ? `What their account owns goes to ${c.heir}.`
              : "Nobody is chosen yet to get what their account owns."}
          </p>
          {!!c.equipment?.length && (
            <p>
              To bring back:{" "}
              {c.equipment
                .map((e) => e.name + (e.tag && ` (${e.tag})`))
                .join(", ")}
              . <a href={pageHash("equipment")}>Equipment</a>
            </p>
          )}
        </>
      )}
    </Panel>
  );
}

function StepRow({
  s,
  c,
  all,
  act,
}: {
  s: Step;
  c: Checklist;
  all: Checklists;
  act: Act;
}) {
  const answer = (body: { done: boolean; let: boolean }, said = "") =>
      act.run(() => sendTo(`checklists/${c.id}/steps/${s.id}`, body), said),
    at = `${day(c.day)} at ${s.auto === "accountOff" ? all.leaveAt : all.joinAt} (${all.zone.replace(/_/g, " ")})`;
  return (
    <li>
      <div>
        <Check
          label={s.title}
          checked={!!s.doneAt}
          disabled={!s.mine || act.busy}
          onChange={(done) => void answer({ done, let: false })}
        />
        <small>
          {s.doneAt
            ? `${s.doneBy}, ${formatDateTime(s.doneAt)}`
            : s.auto && s.letBy && !s.problem
              ? `Runs by itself on ${at}. ${s.letBy} let it.`
              : s.auto
                ? c.account
                  ? "Can run by itself once an administrator lets it."
                  : "They have no account in the directory yet."
                : s.name}
        </small>
        {s.problem && <Status tone="bad">{"Did not run: " + s.problem}</Status>}
      </div>
      {s.auto && !s.doneAt && all.accounts && c.account && (
        <>
          {s.letBy && !s.problem ? (
            <button
              type="button"
              disabled={act.busy}
              aria-label={"Do not run: " + s.title}
              onClick={() => void answer({ done: false, let: false })}
            >
              Do Not Run
            </button>
          ) : (
            <button
              type="button"
              disabled={act.busy}
              aria-label={"Let it run: " + s.title}
              onClick={async () => {
                if (
                  await confirmAction({
                    title: "Let It Run?",
                    body:
                      s.auto === "accountOff"
                        ? `On ${at}, the account of ${c.person} is ended: their sessions and API keys stop, and what it owns goes to ${c.heir || "nobody, because no one is chosen"}.`
                        : `On ${at}, the account of ${c.person} is switched on.`,
                    confirmLabel: "Let It Run",
                    danger: s.auto === "accountOff",
                  })
                )
                  void answer({ done: false, let: true });
              }}
            >
              Let It Run
            </button>
          )}
        </>
      )}
    </li>
  );
}

function JoiningDialog({
  people,
  onClose,
}: {
  people?: Person[];
  onClose: () => void;
}) {
  // Someone new is added once, also when their checklist has to be sent
  // again.
  const added = useRef("");
  return (
    <EditDialog
      title="Someone Is Joining"
      saveLabel="Start Checklist"
      start={{
        personId: "",
        name: "",
        title: "",
        team: "",
        managerId: "",
        email: "",
        day: "",
      }}
      save={async (v) => {
        let id = v.personId || added.current;
        if (!id) {
          const made = await api<Person>("/business/people", "POST", {
            name: v.name,
            title: v.title,
            team: v.team,
            managerId: v.managerId,
            location: "",
            email: v.email,
            phone: "",
            startedOn: v.day,
            leftOn: "",
            userId: "",
            fields: {},
            revision: 0,
          });
          id = added.current = made.id;
        }
        await sendTo("checklists", {
          personId: id,
          kind: "joining",
          day: v.day,
          heirId: "",
        });
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <PersonField
            label="Who"
            none="Someone New"
            people={people}
            value={v.personId}
            onChange={(personId) =>
              set({
                personId,
                day: people?.find((p) => p.id === personId)?.startedOn || v.day,
              })
            }
          />
          {!v.personId && (
            <>
              <Text
                label="Name"
                required
                value={v.name}
                onChange={(name) => set({ name })}
              />
              <div className="form-grid">
                <Text
                  label="Role"
                  value={v.title}
                  onChange={(title) => set({ title })}
                />
                <Text
                  label="Team"
                  value={v.team}
                  onChange={(team) => set({ team })}
                />
              </div>
              <Text
                label="Work Email"
                type="email"
                max={254}
                value={v.email}
                onChange={(email) => set({ email })}
              />
              <PersonField
                label="Reports To"
                none="Nobody"
                people={people}
                value={v.managerId}
                onChange={(managerId) => set({ managerId })}
              />
            </>
          )}
          <Text
            label="First Day"
            type="date"
            required
            value={v.day}
            onChange={(d) => set({ day: d })}
          />
        </>
      )}
    </EditDialog>
  );
}

export function LeavingDialog({
  who,
  people,
  onClose,
}: {
  who?: Person;
  people?: Person[];
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={who ? who.name + " Is Leaving" : "Someone Is Leaving"}
      saveLabel="Start Checklist"
      start={{
        personId: who?.id ?? "",
        kind: "leaving",
        day: who?.leftOn ?? "",
        heirId: "",
      }}
      save={(v) => {
        if (!v.personId) throw new Error("Choose who is leaving.");
        return sendTo("checklists", v);
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          {!who && (
            <PersonField
              label="Who"
              required
              people={people}
              value={v.personId}
              onChange={(personId) =>
                set({
                  personId,
                  day: people?.find((p) => p.id === personId)?.leftOn || v.day,
                })
              }
            />
          )}
          <Text
            label="Last Day"
            type="date"
            required
            value={v.day}
            onChange={(d) => set({ day: d })}
          />
          <PersonField
            label="What Their Account Owns Goes To"
            hint="Such as repositories, Flows and schedules. It moves when the account ends."
            none="Choose later"
            people={people}
            but={v.personId}
            account
            value={v.heirId}
            onChange={(heirId) => set({ heirId })}
          />
        </>
      )}
    </EditDialog>
  );
}

const newStep: StepInput = { title: "", phase: "before", who: "hr", auto: "" };

/** Steps are the steps of a checklist, to change. */
function Steps<T extends StepInput>({
  kind,
  steps,
  people,
  fresh,
  onChange,
}: {
  kind: Checklist["kind"];
  steps: T[];
  people?: Person[];
  fresh: T;
  onChange: (steps: T[]) => void;
}) {
  const put = (i: number, change: Partial<StepInput>) =>
      onChange(steps.map((s, n) => (n === i ? { ...s, ...change } : s))),
    auto: Auto = kind === "joining" ? "accountOn" : "accountOff";
  return (
    <fieldset className="bz-steps">
      <legend>{kind === "joining" ? "Joining" : "Leaving"}</legend>
      {steps.map((s, i) => (
        <div key={i} className="bz-rule">
          <input
            aria-label={`Step ${i + 1}`}
            required
            maxLength={200}
            value={s.title}
            onChange={(e) => put(i, { title: e.target.value })}
          />
          <select
            aria-label={`When step ${i + 1} is`}
            value={s.phase}
            onChange={(e) => put(i, { phase: e.target.value as Phase })}
          >
            {phases(kind).map(([k, name]) => (
              <option key={k} value={k}>
                {name}
              </option>
            ))}
          </select>
          <select
            aria-label={`Who does step ${i + 1}`}
            value={s.auto ? "auto" : s.who}
            onChange={(e) =>
              put(
                i,
                e.target.value === "auto"
                  ? { auto, who: "hr", phase: "day" }
                  : { auto: "", who: e.target.value },
              )
            }
          >
            <option value="hr">HR</option>
            <option value="manager">Their Manager</option>
            <option value="self">They Themselves</option>
            <option value="auto">
              {kind === "joining"
                ? "Switches the Account On"
                : "Ends the Account"}
            </option>
            {(people ?? [])
              .filter((p) => p.state !== "left" || p.id === s.who)
              .map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
          </select>
          <button
            type="button"
            aria-label={`Remove step ${i + 1}`}
            onClick={() => onChange(steps.filter((_, n) => n !== i))}
          >
            Remove
          </button>
        </div>
      ))}
      <button type="button" onClick={() => onChange([...steps, fresh])}>
        <Plus size={16} aria-hidden="true" />
        Add Step
      </button>
    </fieldset>
  );
}

function ChangeDialog({
  of: c,
  people,
  onClose,
}: {
  of: Checklist;
  people?: Person[];
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={"Checklist of " + c.person}
      start={{
        steps: c.steps.map(({ id, title, phase, who, auto }) => ({
          id,
          title,
          phase,
          who,
          auto,
        })),
        heirId: c.heirId,
        revision: c.revision,
      }}
      save={(v) => sendTo("checklists/" + c.id, v, "PUT")}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Steps
            kind={c.kind}
            steps={v.steps}
            people={people}
            fresh={{ ...newStep, id: "" }}
            onChange={(steps) => set({ steps })}
          />
          {c.kind === "leaving" && (
            <PersonField
              label="What Their Account Owns Goes To"
              hint="After a change, an administrator has to let the account end again."
              none="Choose later"
              people={people}
              but={c.personId}
              account
              value={v.heirId}
              onChange={(heirId) => set({ heirId })}
            />
          )}
        </>
      )}
    </EditDialog>
  );
}

function UsualSteps({
  people,
  onClose,
}: {
  people?: Person[];
  onClose: () => void;
}) {
  const read = usePeopleSettings();
  if (!read.data)
    return (
      <Modal title="Usual Steps" onClose={onClose} medium>
        <ListState read={read} loading="Loading…" empty={null}>
          {null}
        </ListState>
      </Modal>
    );
  return (
    <EditDialog<PeopleSettings>
      title="Usual Steps"
      start={read.data}
      save={(v) => sendTo("people/settings", v, "PUT")}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>New checklists begin with these. Open ones stay as they are.</p>
          {(["joining", "leaving"] as const).map((kind) => (
            <Steps
              key={kind}
              kind={kind}
              steps={v[kind]}
              people={people}
              fresh={newStep}
              onChange={(steps) => set({ [kind]: steps })}
            />
          ))}
          <div className="form-grid">
            <Text
              label="Accounts Start At"
              type="time"
              required
              value={v.joinAt}
              onChange={(joinAt) => set({ joinAt })}
            />
            <Text
              label="Accounts End At"
              type="time"
              required
              value={v.leaveAt}
              onChange={(leaveAt) => set({ leaveAt })}
            />
            <Field label="Time Zone">
              <select
                value={v.zone}
                onChange={(e) => set({ zone: e.target.value })}
              >
                {[...new Set([v.zone, "UTC", ...timeZones()])].map((z) => (
                  <option key={z} value={z}>
                    {z.replace(/_/g, " ")}
                  </option>
                ))}
              </select>
            </Field>
          </div>
        </>
      )}
    </EditDialog>
  );
}

/** GuestDialog makes the page of a new starter, who has no account yet. */
export function GuestDialog({
  person: c,
  act,
  onClose,
}: {
  person: { personId: string; person: string };
  act: Act;
  onClose: () => void;
}) {
  const [until, setUntil] = useState(addDays(today(), 14)),
    [url, setUrl] = useState(""),
    now = useAct();
  return (
    <Modal
      title={"A Page for " + c.person}
      onClose={onClose}
      medium
      closeOnBackdrop={!url}
    >
      <p>
        {c.person} can sign documents, fill in their details and read policies
        before the first day, without an account. Send them the address
        yourself.
      </p>
      {url ? (
        <>
          <CopyLine label="Private Address" value={url} />
          <p className="muted small">
            Copy it now, it is shown only once. It works until {day(until)}.
          </p>
        </>
      ) : (
        <Text
          label="Works Until"
          type="date"
          required
          hint="At most 90 days. A new address ends the one before."
          value={until}
          onChange={setUntil}
        />
      )}
      {now.says}
      <div className="form-actions">
        <button
          type="button"
          className="danger"
          disabled={now.busy}
          onClick={() =>
            void now.run(async () => {
              await sendTo(`people/${c.personId}/guest`, undefined, "DELETE");
              act.say(`The page of ${c.person} no longer opens.`);
              onClose();
            })
          }
        >
          End Their Page
        </button>
        {!url && (
          <button
            type="button"
            className="primary"
            disabled={now.busy || !until}
            onClick={() =>
              void now.run(async () => {
                const made = await sendTo<{ url: string }>(
                  `people/${c.personId}/guest`,
                  { untilOn: until },
                );
                setUrl(made.url);
              })
            }
          >
            Make an Address
          </button>
        )}
      </div>
    </Modal>
  );
}
