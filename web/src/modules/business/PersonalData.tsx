// Business's Personal Data (#Business%20personal%20data): requests for a
// copy or for deletion, how long records stay, and holds (docs/BUSINESS.md).
import { useState } from "react";
import { Plus } from "lucide-react";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { Field, Modal, SectionTitle } from "../../components/ui";
import { Facts, Panel, Status } from "../../components/workspace";
import { day, pageHash, type Person } from "./model";
import {
  EditDialog,
  NoRight,
  Text,
  changed,
  maxAge,
  saveFile,
  useMe,
} from "./parts";
import {
  between,
  today,
  type DataRequest,
  type Erased,
  type Keep,
  type PeopleSettings,
  type PersonalData,
} from "./staff";
import {
  Check,
  DocumentStatus,
  PersonField,
  sendTo,
  useAct,
  usePeople,
  usePeopleSettings,
  type Act,
} from "./staffparts";
import "./business.css";

export default function BusinessPersonalData() {
  const me = useMe(),
    hr = !!me.data?.hr,
    read = useList<PersonalData>(hr ? "/business/personal-data" : null, {
      maxAge,
      isEmpty: () => false,
    }),
    settings = usePeopleSettings(hr && !!me.data?.people),
    people = usePeople(hr && !!me.data?.people),
    act = useAct(),
    [dialog, setDialog] = useState<"" | "request" | "hold" | "keep">(""),
    [erasing, setErasing] = useState<DataRequest | null>(null),
    may = me.data?.people === "manage",
    s = settings.data,
    d = read.data;
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Personal Data"
        description="Give people their data, and keep records only as long as you should."
        action={
          hr && (
            <button
              type="button"
              className="primary"
              onClick={() => setDialog("request")}
            >
              <Plus size={16} aria-hidden="true" />
              New Request
            </button>
          )
        }
      />
      {me.data && !hr ? (
        <NoRight what="Personal Data" right="HR records" />
      ) : (
        <>
          {act.says}
          <ListState read={read} loading="Loading personal data…" empty={null}>
            {d && (
              <div className="bz-stack">
                <div className="bz-two even">
                  <Panel title="Requests">
                    {d.requests.length === 0 ? (
                      <p className="muted">
                        Nobody asked for a copy or for deletion.
                      </p>
                    ) : (
                      <ul className="bz-rows">
                        {d.requests.map((q) => (
                          <Request
                            key={q.id}
                            q={q}
                            act={act}
                            onErase={() => setErasing(q)}
                          />
                        ))}
                      </ul>
                    )}
                  </Panel>
                  <Panel title="Documents That End">
                    {d.ending.length === 0 ? (
                      <p className="muted">
                        No document ends in the next 90 days.
                      </p>
                    ) : (
                      <ul className="bz-rows">
                        {d.ending.map((x) => (
                          <li key={x.id}>
                            <div>
                              <a
                                href={pageHash("directory", {
                                  person: x.personId,
                                  tab: "documents",
                                })}
                              >
                                {x.person}
                              </a>
                              <small>{x.name}</small>
                            </div>
                            <DocumentStatus of={x} />
                          </li>
                        ))}
                      </ul>
                    )}
                    {s && (
                      <p className="muted small">
                        {s.remind.length
                          ? `Reminders come ${s.remind.join(", ")} days before.`
                          : "Nobody is reminded."}
                      </p>
                    )}
                  </Panel>
                </div>
                {s && (
                  <Panel
                    title="Rules"
                    action={
                      may && (
                        <button
                          type="button"
                          aria-label="Change the rules"
                          onClick={() => setDialog("keep")}
                        >
                          Change
                        </button>
                      )
                    }
                  >
                    <div className="bz-two even">
                      <div>
                        <h3>Kept After Someone Left</h3>
                        <Facts
                          items={kept.map(([k, name]) => [
                            name,
                            s.keep[k]
                              ? `${s.keep[k]} ${s.keep[k] === 1 ? "year" : "years"}`
                              : "Until someone deletes them",
                          ])}
                        />
                      </div>
                      <div>
                        <h3>What Managers See of Their Team</h3>
                        <Facts
                          items={[
                            [
                              "Leave",
                              s.managers.leaveKind
                                ? "With its kind, except kinds that only show as away"
                                : "Only as away",
                            ],
                            [
                              "Documents",
                              s.managers.documents
                                ? "Names and last days, not the files"
                                : "Nothing",
                            ],
                            ["Pay", s.managers.pay ? "Yes" : "Nothing"],
                          ]}
                        />
                      </div>
                    </div>
                  </Panel>
                )}
                <Panel
                  title="Holds"
                  action={
                    <button type="button" onClick={() => setDialog("hold")}>
                      Add Hold
                    </button>
                  }
                >
                  <p className="muted">
                    Nothing of someone with a hold is deleted, such as during a
                    legal case.
                  </p>
                  {d.holds.length > 0 && (
                    <ul className="bz-rows">
                      {d.holds.map((h) => (
                        <li key={h.personId}>
                          <div>
                            <b>{h.person}</b>
                            <small>
                              {h.reason}, {h.by}, {formatDate(h.at)}
                            </small>
                          </div>
                          <button
                            type="button"
                            disabled={act.busy}
                            aria-label={"End the hold of " + h.person}
                            onClick={async () => {
                              if (
                                await confirmAction({
                                  title: "End the Hold?",
                                  body: `Records of ${h.person} that are past their time are deleted within the hour.`,
                                  confirmLabel: "End Hold",
                                  danger: true,
                                })
                              )
                                void act.run(
                                  () =>
                                    sendTo(
                                      `people/${h.personId}/hold`,
                                      { reason: "" },
                                      "PUT",
                                    ),
                                  `The hold of ${h.person} ended.`,
                                );
                            }}
                          >
                            End Hold
                          </button>
                        </li>
                      ))}
                    </ul>
                  )}
                </Panel>
              </div>
            )}
          </ListState>
        </>
      )}
      {dialog === "request" && (
        <RequestDialog
          people={people.data?.people}
          onClose={() => setDialog("")}
        />
      )}
      {dialog === "hold" && (
        <HoldDialog
          people={people.data?.people}
          onClose={() => setDialog("")}
        />
      )}
      {dialog === "keep" && s && (
        <RulesDialog start={s} onClose={() => setDialog("")} />
      )}
      {erasing && <EraseDialog q={erasing} onClose={() => setErasing(null)} />}
    </>
  );
}

const kept: [keyof Keep, string][] = [
  ["hours", "Hours"],
  ["leave", "Leave"],
  ["documents", "Documents"],
  ["private", "Private Details and Pay"],
];

function Request({
  q,
  act,
  onErase,
}: {
  q: DataRequest;
  act: Act;
  onErase: () => void;
}) {
  const left = between(today(), q.dueOn);
  return (
    <li>
      <div>
        <b>{q.name}</b>
        <small>
          {q.kind === "copy" ? "Asked for a copy" : "Asked for deletion"},{" "}
          {day(q.askedOn)}
          {q.note && `. ${q.note}`}
        </small>
        {q.doneAt && (
          <small>
            Done by {q.doneBy}, {formatDate(q.doneAt)}
          </small>
        )}
      </div>
      {q.doneAt ? (
        <Status tone="good">Done</Status>
      ) : (
        <Status tone={left < 0 ? "bad" : left <= 7 ? "warn" : "neutral"}>
          {"Due " + day(q.dueOn)}
        </Status>
      )}
      <div className="bz-actions bz-end">
        {!q.doneAt && q.kind === "copy" && q.personId && (
          <button
            type="button"
            disabled={act.busy}
            aria-label={"Download a copy of the data of " + q.name}
            onClick={() =>
              void act.run(
                () => saveFile(`/business/people/${q.personId}/copy`),
                `The copy for ${q.name} was downloaded. Give it to them, then mark the request as done.`,
              )
            }
          >
            Download Copy
          </button>
        )}
        {!q.doneAt &&
          (q.kind === "copy" || !q.personId ? (
            <button
              type="button"
              disabled={act.busy}
              aria-label={"Mark the request of " + q.name + " as done"}
              onClick={() =>
                void act.run(() =>
                  sendTo(`personal-data/requests/${q.id}/finish`, { name: "" }),
                )
              }
            >
              Done
            </button>
          ) : (
            <button
              type="button"
              className="danger"
              aria-label={"Delete the data of " + q.name}
              onClick={onErase}
            >
              Delete Data
            </button>
          ))}
      </div>
    </li>
  );
}

function RequestDialog({
  people,
  onClose,
}: {
  people?: Person[];
  onClose: () => void;
}) {
  return (
    <EditDialog
      title="New Request"
      saveLabel="Add Request"
      start={{ personId: "", kind: "copy", askedOn: today(), note: "" }}
      save={(v) => {
        if (!v.personId) throw new Error("Choose who asked.");
        return sendTo("personal-data/requests", v);
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <PersonField
            label="Who Asked"
            required
            left
            people={people}
            value={v.personId}
            onChange={(personId) => set({ personId })}
          />
          <Field label="What They Ask For">
            <select
              value={v.kind}
              onChange={(e) => set({ kind: e.target.value })}
            >
              <option value="copy">A Copy of Their Data</option>
              <option value="delete">Deletion</option>
            </select>
          </Field>
          <Text
            label="Asked On"
            type="date"
            required
            hint="It is due 30 days later."
            value={v.askedOn}
            onChange={(askedOn) => set({ askedOn })}
          />
          <Text
            label="Note"
            max={300}
            value={v.note}
            onChange={(note) => set({ note })}
          />
        </>
      )}
    </EditDialog>
  );
}

function HoldDialog({
  people,
  onClose,
}: {
  people?: Person[];
  onClose: () => void;
}) {
  return (
    <EditDialog
      title="Add Hold"
      saveLabel="Add Hold"
      start={{ personId: "", reason: "" }}
      save={(v) => {
        if (!v.personId) throw new Error("Choose a person.");
        return sendTo(`people/${v.personId}/hold`, { reason: v.reason }, "PUT");
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <PersonField
            label="Whose Records"
            required
            left
            people={people}
            value={v.personId}
            onChange={(personId) => set({ personId })}
          />
          <Text
            label="Why"
            required
            max={300}
            value={v.reason}
            onChange={(reason) => set({ reason })}
          />
        </>
      )}
    </EditDialog>
  );
}

/** EraseDialog deletes what may go now, and then says what stays. */
function EraseDialog({ q, onClose }: { q: DataRequest; onClose: () => void }) {
  const [name, setName] = useState(""),
    [done, setDone] = useState<Erased | null>(null),
    act = useAct();
  return (
    <Modal title={"Delete the Data of " + q.name} onClose={onClose} medium>
      {done ? (
        <>
          <p>
            {done.removed.length
              ? `Deleted: ${done.removed.join(", ")}.`
              : "There was nothing that may be deleted now."}
          </p>
          {done.kept.length > 0 && (
            <>
              <p>These stay, and are deleted by themselves later:</p>
              <ul className="bz-reports">
                {done.kept.map((k) => (
                  <li key={k.what}>
                    {k.what}
                    <small>
                      {k.until
                        ? "Until " + day(k.until)
                        : "As long as the hold is on"}
                    </small>
                  </li>
                ))}
              </ul>
            </>
          )}
        </>
      ) : (
        <>
          <p>
            This deletes their private details, documents, leave and hours,
            except for what your rules keep longer. It cannot be undone.
          </p>
          <Text
            label={`Type ${q.name} to Confirm`}
            value={name}
            onChange={setName}
          />
        </>
      )}
      {act.says}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          {done ? "Close" : "Cancel"}
        </button>
        {!done && (
          <button
            type="button"
            className="danger"
            disabled={act.busy || name.trim() !== q.name}
            onClick={() =>
              void act.run(async () => {
                setDone(
                  await sendTo<Erased>(
                    `personal-data/requests/${q.id}/finish`,
                    { name: name.trim() },
                  ),
                );
                changed();
              })
            }
          >
            Delete Data
          </button>
        )}
      </div>
    </Modal>
  );
}

function RulesDialog({
  start,
  onClose,
}: {
  start: PeopleSettings;
  onClose: () => void;
}) {
  const [remind, setRemind] = useState(start.remind.join(", "));
  return (
    <EditDialog
      title="Rules for Personal Data"
      saveLabel="Save Rules"
      start={start}
      save={(v) => {
        const days = remind
          .split(/[\s,]+/)
          .filter(Boolean)
          .map(Number);
        if (days.some((n) => !Number.isInteger(n) || n < 0))
          throw new Error("Write the days as 60, 30, 7.");
        return sendTo("people/settings", { ...v, remind: days }, "PUT");
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <fieldset className="bz-steps">
            <legend>Years Kept After Someone Left</legend>
            <div>
              {kept.map(([k, name]) => (
                <label key={k}>
                  <input
                    type="number"
                    min={0}
                    max={99}
                    value={v.keep[k]}
                    onChange={(e) =>
                      set({ keep: { ...v.keep, [k]: Number(e.target.value) } })
                    }
                  />
                  {name}
                </label>
              ))}
            </div>
            <p className="muted small">
              With 0, nothing is deleted by itself. With a number, records are
              deleted for good once the years are over. Check what the law asks
              of you first.
            </p>
          </fieldset>
          <fieldset className="bz-steps">
            <legend>What Managers See of Their Team</legend>
            <Check
              label="The kind of leave"
              detail="Kinds such as sick leave still only show as away."
              checked={v.managers.leaveKind}
              onChange={(leaveKind) =>
                set({ managers: { ...v.managers, leaveKind } })
              }
            />
            <Check
              label="Names and last days of documents"
              checked={v.managers.documents}
              onChange={(documents) =>
                set({ managers: { ...v.managers, documents } })
              }
            />
            <Check
              label="Pay"
              checked={v.managers.pay}
              onChange={(pay) => set({ managers: { ...v.managers, pay } })}
            />
          </fieldset>
          <Text
            label="Remind This Many Days Before a Document Ends"
            hint="Such as 60, 30, 7. Empty reminds nobody."
            value={remind}
            onChange={setRemind}
          />
          <div className="form-grid">
            <Text
              label="Company Name in Letters"
              value={v.company}
              onChange={(company) => set({ company })}
            />
            <Field label="Hours of a Working Day">
              <input
                type="number"
                min={0.5}
                max={24}
                step={0.25}
                value={v.hours}
                onChange={(e) => set({ hours: Number(e.target.value) })}
              />
            </Field>
          </div>
        </>
      )}
    </EditDialog>
  );
}
