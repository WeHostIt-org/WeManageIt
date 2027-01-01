// Business's My Page (#Business%20my%20page): what someone's own record
// says, what they still have to do, and their team (docs/BUSINESS.md).
import { useState } from "react";
import { BookOpenCheck, FileSignature, Plus } from "lucide-react";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, SectionTitle } from "../../components/ui";
import {
  Facts,
  Panel,
  ResourceHeader,
  Status,
} from "../../components/workspace";
import { CalendarDialog } from "./FollowUps";
import { LeaveDialog, LeavePanel, LeaveSummary, WaitingPanel } from "./Leave";
import { NewsList, PolicyDialog } from "./Policies";
import { PrivateFields } from "./PrivateForm";
import { day, pageHash, personState, telHref } from "./model";
import { EditDialog, Text, maxAge, saveFile, useAddress, useMe } from "./parts";
import {
  hoursText,
  payText,
  privateInput,
  sheetState,
  type Equipment,
  type Job,
  type Managed,
  type MyPage,
  type Private,
  type Sheet,
  type StaffDocument,
  type View,
} from "./staff";
import { Check, DocumentStatus, sendTo, useAct, type Act } from "./staffparts";
import "./business.css";

export default function BusinessMyPage() {
  const me = useMe(),
    at = useAddress("my page"),
    who = at.get("person"),
    read = useList<MyPage>(me.data?.self ? "/business/me" : null, {
      maxAge,
      isEmpty: () => false,
    }),
    act = useAct(),
    [dialog, setDialog] = useState<"" | "ask" | "feed">(""),
    [policy, setPolicy] = useState(""),
    [signing, setSigning] = useState<StaffDocument | null>(null);
  if (who) return <TeamMember id={who} onBack={() => at.go({})} />;
  const d = read.data,
    toSign = d?.documents.filter((x) => x.signing && !x.signedAt) ?? [];
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="My Page"
        description="Your leave, hours, documents and details."
        action={
          me.data?.self && (
            <button
              type="button"
              className="primary"
              onClick={() => setDialog("ask")}
            >
              <Plus size={16} aria-hidden="true" />
              Request Leave
            </button>
          )
        }
      />
      {act.says}
      {me.data && !me.data.self ? (
        <Empty title="Your Account Is Not in the Directory">
          Ask someone who manages people to add it. Then your page is here.
        </Empty>
      ) : (
        <ListState read={read} loading="Loading your page…" empty={null}>
          {d && me.data && (
            <>
              {(d.policies.length > 0 || toSign.length > 0) && (
                <Panel title="For You to Do">
                  <ul className="bz-rows">
                    {d.policies.map((p) => (
                      <li key={p.id}>
                        <BookOpenCheck
                          size={16}
                          aria-hidden="true"
                          className="bz-kind"
                        />
                        <div>
                          <b>Read {p.title}</b>
                          <small>
                            Version {p.version}
                            {p.dueOn && `, by ${day(p.dueOn)}`}
                          </small>
                        </div>
                        <button
                          type="button"
                          aria-label={"Read " + p.title}
                          onClick={() => setPolicy(p.id)}
                        >
                          Read
                        </button>
                      </li>
                    ))}
                    {toSign.map((x) => (
                      <li key={x.id}>
                        <FileSignature
                          size={16}
                          aria-hidden="true"
                          className="bz-kind"
                        />
                        <div>
                          <b>Sign {x.name}</b>
                          <small>From {x.addedBy}</small>
                        </div>
                        <button
                          type="button"
                          aria-label={"Sign " + x.name}
                          onClick={() => setSigning(x)}
                        >
                          Sign
                        </button>
                      </li>
                    ))}
                  </ul>
                </Panel>
              )}
              <div className="bz-two">
                <div className="bz-stack">
                  {me.data.leads && <WaitingPanel quiet />}
                  <LeaveSummary onFeed={() => setDialog("feed")} />
                  {d.news.length > 0 && (
                    <Panel title="News">
                      <NewsList list={d.news} />
                    </Panel>
                  )}
                  <Documents list={d.documents} act={act} />
                  {d.team.length > 0 && (
                    <Panel title="Your Team" meta={d.team.length}>
                      <ul className="bz-reports">
                        {d.team.map((p) => (
                          <li key={p.id}>
                            <a href={pageHash("my page", { person: p.id })}>
                              {p.name}
                            </a>
                            <small>{p.title}</small>
                          </li>
                        ))}
                      </ul>
                    </Panel>
                  )}
                </div>
                <div className="bz-stack">
                  <MyDetails />
                  <MyHours />
                  <MyEquipment act={act} />
                  <Panel title="Your Jobs">
                    <JobList list={d.jobs} />
                  </Panel>
                  <Views list={d.views} />
                </div>
              </div>
            </>
          )}
        </ListState>
      )}
      {dialog === "ask" && me.data && (
        <LeaveDialog
          me={me.data}
          onDone={act.say}
          onClose={() => setDialog("")}
        />
      )}
      {dialog === "feed" && (
        <CalendarDialog leave onClose={() => setDialog("")} />
      )}
      {policy && (
        <PolicyDialog
          id={policy}
          accept
          onDone={act.say}
          onClose={() => setPolicy("")}
        />
      )}
      {signing && (
        <SignDialog
          of={signing}
          onDone={act.say}
          onClose={() => setSigning(null)}
        />
      )}
    </>
  );
}

function Documents({ list, act }: { list: StaffDocument[]; act: Act }) {
  return (
    <Panel title="Your Documents">
      {list.length === 0 ? (
        <p className="muted">Nothing is shared with you yet.</p>
      ) : (
        <ul className="bz-rows">
          {list.map((d) => (
            <li key={d.id}>
              <div>
                <b>{d.name}</b>
                <small>
                  {d.signedAt
                    ? `Signed by ${d.signedName}, ${formatDateTime(d.signedAt)}`
                    : `Added by ${d.addedBy}, ${formatDateTime(d.addedAt)}`}
                </small>
              </div>
              <DocumentStatus of={d} />
              <button
                type="button"
                disabled={act.busy}
                aria-label={"Download " + d.name}
                onClick={() =>
                  void act.run(() =>
                    saveFile(`/business/documents/${d.id}/file`),
                  )
                }
              >
                Download
              </button>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

/** SignDialog signs by typing one's name, after opening the file. */
function SignDialog({
  of: d,
  onDone,
  onClose,
}: {
  of: StaffDocument;
  onDone: (said: string) => void;
  onClose: () => void;
}) {
  const [read, setRead] = useState(false),
    act = useAct();
  return (
    <EditDialog
      title={"Sign " + d.name}
      saveLabel="Sign"
      start={{ name: "", yes: false }}
      save={async (v) => {
        if (!read) throw new Error("Open the document first.");
        if (!v.yes) throw new Error("Say that you agree to it.");
        await sendTo(`documents/${d.id}/sign`, {
          name: v.name,
          digest: d.digest,
        });
        onDone(`You signed ${d.name}.`);
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>Read the document, then sign it with your name.</p>
          <button
            type="button"
            disabled={act.busy}
            onClick={() =>
              void act.run(async () => {
                await saveFile(`/business/documents/${d.id}/file`);
                setRead(true);
              })
            }
          >
            Download {d.fileName}
          </button>
          {act.says}
          <Text
            label="Your Full Name"
            required
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <Check
            label="I have read this document and agree to it"
            checked={v.yes}
            onChange={(yes) => set({ yes })}
          />
          <p className="muted small">
            Your name, the time, the address you signed from and a fingerprint
            of the file are kept with it.
          </p>
        </>
      )}
    </EditDialog>
  );
}

function MyDetails() {
  const read = useList<Private>("/business/me/private", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    [editing, setEditing] = useState(false),
    d = read.data;
  return (
    <Panel
      title="Your Details"
      action={
        d && (
          <button
            type="button"
            aria-label="Edit your details"
            onClick={() => setEditing(true)}
          >
            Edit
          </button>
        )
      }
    >
      <ListState read={read} loading="Loading your details…" empty={null}>
        {d && <PrivateFacts of={d} />}
        <p className="muted small">
          Only you and people who keep HR records can see these.
        </p>
      </ListState>
      {editing && d && (
        <EditDialog
          title="Edit Your Details"
          start={privateInput(d, true)}
          save={(v) => sendTo("me/private", v, "PUT")}
          onClose={() => setEditing(false)}
        >
          {(v, set) => <PrivateFields v={v} set={set} />}
        </EditDialog>
      )}
    </Panel>
  );
}

const accountText = (b: Private["bank"]) =>
  [b.name, b.number].filter(Boolean).join(", ");

export function PrivateFacts({ of: d }: { of: Private }) {
  return (
    <Facts
      items={[
        [
          "Home Address",
          d.address && <span className="bz-notes">{d.address}</span>,
        ],
        ["Private Email", d.email],
        ["Private Phone", d.phone && <a href={telHref(d.phone)}>{d.phone}</a>],
        ["Birthday", day(d.birthday)],
        ["Social Insurance or Tax Number", d.idNumber],
        [
          "In an Emergency",
          [d.emergencyName, d.emergencyRelation, d.emergencyPhone]
            .filter(Boolean)
            .join(", "),
        ],
        ["Bank Account", accountText(d.bank)],
        [
          "New Bank Account",
          d.newBank ? (
            <>
              {accountText(d.newBank)}
              <Status tone="warn">Being Checked</Status>
            </>
          ) : undefined,
        ],
        [
          "Notes",
          d.notes ? <span className="bz-notes">{d.notes}</span> : undefined,
        ],
      ]}
    />
  );
}

function MyHours() {
  const read = useList<Sheet>("/business/time", {
      maxAge,
      isEmpty: () => false,
    }),
    d = read.data;
  return (
    <Panel
      title="Your Hours"
      action={<a href={pageHash("time sheets")}>Time Sheet</a>}
    >
      <ListState read={read} loading="Loading your hours…" empty={null}>
        {d && (
          <Facts
            items={[
              [
                "This Week",
                `${hoursText(d.total)} of ${hoursText(d.expected)} hours`,
              ],
              [
                "State",
                <Status key="s" tone={sheetState[d.state][0]}>
                  {sheetState[d.state][1]}
                </Status>,
              ],
            ]}
          />
        )}
      </ListState>
    </Panel>
  );
}

export function MyEquipment({ act }: { act: Act }) {
  const read = useList<{ items: Equipment[] }>(
    "/business/equipment?person=me",
    { maxAge, isEmpty: (d) => d.items.length === 0 },
  );
  return (
    <Panel title="Your Equipment">
      <ListState
        read={read}
        loading="Loading equipment…"
        empty={<p className="muted">Nothing was handed to you.</p>}
      >
        <ul className="bz-rows">
          {read.data?.items.map((e) => (
            <li key={e.id}>
              <div>
                <b>{e.name}</b>
                <small>
                  {[e.tag, e.dueOn && "back by " + day(e.dueOn)]
                    .filter(Boolean)
                    .join(", ")}
                </small>
              </div>
              {e.confirming && !e.confirmedAt && (
                <button
                  type="button"
                  disabled={act.busy}
                  aria-label={"I have " + e.name}
                  onClick={() =>
                    void act.run(
                      () => sendTo(`equipment/${e.id}/confirm`),
                      `You confirmed that you have ${e.name}.`,
                    )
                  }
                >
                  I Have It
                </button>
              )}
            </li>
          ))}
        </ul>
      </ListState>
    </Panel>
  );
}

export function Views({ list }: { list: View[] }) {
  return (
    <Panel title="Who Opened Private Details">
      {list.length === 0 ? (
        <p className="muted">Nobody has.</p>
      ) : (
        <ul className="bz-reports bz-scroll">
          {list.map((v, i) => (
            <li key={i}>
              {v.by}
              <small>
                {v.reason}, {formatDateTime(v.at)}
              </small>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

const jobState = {
  before: ["neutral", "Before"],
  now: ["good", "Now"],
  planned: ["warn", "Planned"],
} as const;

/** JobList is someone's jobs, newest first. */
export function JobList({
  list,
  pay = {},
  action,
}: {
  list: Job[];
  pay?: Managed["pay"];
  action?: (j: Job) => React.ReactNode;
}) {
  return (
    <ul className="bz-rows">
      {list.map((j) => (
        <li key={j.id || j.from}>
          <div>
            <b>{j.title || "No role yet"}</b>
            <small>
              {[
                j.kind === "second" && "A second job",
                j.kind === "back" && "Came back",
                j.team,
                j.manager && "reports to " + j.manager,
                j.location,
              ]
                .filter(Boolean)
                .join(", ")}
            </small>
            <small>
              {j.from ? "From " + day(j.from) : "Since the first day"}
              {j.until && " until " + day(j.until)}
              {j.probation && `. Probation until ${day(j.probation)}`}
              {j.note && `. ${j.note}`}
            </small>
            {pay[j.id] && <small>{payText(pay[j.id])}</small>}
          </div>
          <Status tone={jobState[j.state][0]}>{jobState[j.state][1]}</Status>
          {action?.(j)}
        </li>
      ))}
    </ul>
  );
}

/** TeamMember is what a manager sees of someone below them. */
function TeamMember({ id, onBack }: { id: string; onBack: () => void }) {
  const read = useList<Managed>("/business/me/team/" + id, {
      maxAge,
      isEmpty: () => false,
    }),
    [year, setYear] = useState(""),
    d = read.data;
  return (
    <ListState read={read} loading="Loading the person…" empty={null}>
      {d && (
        <>
          <ResourceHeader
            crumbs={[
              { label: "Business" },
              { label: "My Page", onClick: onBack },
              { label: d.person.name },
            ]}
            title={d.person.name}
            kind={d.person.team || "Person"}
            meta={
              <span className="bz-meta">
                {d.person.title && <span>{d.person.title}</span>}
                <Status tone={personState(d.person)[0]}>
                  {personState(d.person)[1]}
                </Status>
              </span>
            }
          />
          <div className="bz-two">
            <div className="bz-stack">
              <LeavePanel person={d.person} year={year} onYear={setYear} />
              <Panel title="Jobs">
                <JobList list={d.jobs} pay={d.pay} />
              </Panel>
            </div>
            <div className="bz-stack">
              <Panel title="Work">
                <Facts
                  items={[
                    ["Location", d.person.location],
                    ["Email", d.person.email],
                    ["Phone", d.person.phone],
                    ["First Day", day(d.person.startedOn)],
                    [
                      "Last Day",
                      d.person.leftOn ? day(d.person.leftOn) : undefined,
                    ],
                  ]}
                />
              </Panel>
              {d.seesDocuments && (
                <Panel title="Documents">
                  {d.documents.length === 0 ? (
                    <p className="muted">None are shared with them.</p>
                  ) : (
                    <ul className="bz-rows">
                      {d.documents.map((x) => (
                        <li key={x.id}>
                          <div>
                            <b>{x.name}</b>
                            <small>Only HR can open it.</small>
                          </div>
                          <DocumentStatus of={x} />
                        </li>
                      ))}
                    </ul>
                  )}
                </Panel>
              )}
            </div>
          </div>
        </>
      )}
    </ListState>
  );
}
