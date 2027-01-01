// The tabs of one person in the Directory: jobs, documents and private
// details (docs/BUSINESS.md).
import { useEffect, useState } from "react";
import { FilePenLine, LockKeyhole, Plus } from "lucide-react";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, Field, TableWrap } from "../../components/ui";
import { Panel } from "../../components/workspace";
import { JobList, PrivateFacts, Views } from "./MyPage";
import { PrivateFields } from "./PrivateForm";
import { below, day, type Person } from "./model";
import { EditDialog, Text, maxAge, saveFile } from "./parts";
import {
  payText,
  privateInput,
  type Job,
  type JobInput,
  type JobKind,
  type Letter,
  type Pay,
  type Private,
  type StaffDocument,
  type View,
} from "./staff";
import {
  base64Of,
  Check,
  DocumentStatus,
  ForFields,
  mostFile,
  PersonField,
  sendTo,
  useAct,
} from "./staffparts";

const jobKinds: [JobKind, string][] = [
  ["change", "Role, Team or Manager"],
  ["second", "A Second Job"],
  ["back", "They Come Back"],
];

export function JobsTab({
  person: p,
  people,
  may,
  hr,
}: {
  person: Person;
  people: Person[];
  may: boolean;
  hr: boolean;
}) {
  const read = useList<{ jobs: Job[] }>(`/business/people/${p.id}/jobs`, {
      maxAge,
      isEmpty: (d) => d.jobs.length === 0,
    }),
    [open, setOpen] = useState<Job | "add" | null>(null);
  return (
    <Panel
      title="Jobs"
      action={
        may && (
          <button type="button" onClick={() => setOpen("add")}>
            <Plus size={16} aria-hidden="true" />
            Add Change
          </button>
        )
      }
    >
      <ListState
        read={read}
        loading="Loading jobs…"
        empty={<p className="muted">No jobs yet.</p>}
      >
        <JobList
          list={read.data?.jobs ?? []}
          action={(j) =>
            may &&
            j.id && (
              <button
                type="button"
                aria-label={`Edit ${j.title || "the job"} from ${day(j.from)}`}
                onClick={() => setOpen(j)}
              >
                Edit
              </button>
            )
          }
        />
      </ListState>
      <p className="muted small">
        A change can lie ahead. On its day the directory, the org chart and
        their manager follow by themselves.
      </p>
      {open && (
        <JobDialog
          person={p}
          people={people}
          job={open === "add" ? undefined : open}
          hr={hr}
          onClose={() => setOpen(null)}
        />
      )}
    </Panel>
  );
}

function JobDialog({
  person: p,
  people,
  job: j,
  hr,
  onClose,
}: {
  person: Person;
  people: Person[];
  job?: Job;
  hr: boolean;
  onClose: () => void;
}) {
  const under = below(people, p.id),
    start: Omit<JobInput, "pay"> & Pay = {
      kind: j?.kind ?? (p.state === "left" ? "back" : "change"),
      from: j?.from ?? "",
      until: j?.until ?? "",
      title: j?.title ?? p.title,
      team: j?.team ?? p.team,
      managerId: j?.managerId ?? p.managerId,
      location: j?.location ?? p.location,
      probation: j?.probation ?? "",
      note: j?.note ?? "",
      amount: "",
      currency: "CAD",
      per: "year",
    };
  return (
    <EditDialog
      title={j ? "Edit Job" : "Add Change for " + p.name}
      saveLabel="Save Change"
      start={start}
      save={({ amount, currency, per, ...v }) => {
        const body: JobInput = {
          ...v,
          until: v.kind === "second" ? v.until : "",
          pay: amount.trim()
            ? {
                amount: amount.trim().replace(",", "."),
                currency: currency.trim().toUpperCase(),
                per,
              }
            : null,
        };
        return j
          ? sendTo("jobs/" + j.id, body, "PUT")
          : sendTo(`people/${p.id}/jobs`, body);
      }}
      remove={
        j && {
          label: "Delete Job",
          body: "Its pay is deleted too. The directory then shows the job before it.",
          run: () => sendTo("jobs/" + j.id, undefined, "DELETE"),
        }
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Field label="What Changes">
            <select
              value={v.kind}
              onChange={(e) => set({ kind: e.target.value as JobKind })}
            >
              {jobKinds.map(([k, name]) => (
                <option key={k} value={k}>
                  {name}
                </option>
              ))}
            </select>
          </Field>
          <div className="form-grid">
            <Text
              label="From"
              type="date"
              required
              value={v.from}
              onChange={(from) => set({ from })}
            />
            {v.kind === "second" && (
              <Text
                label="Until"
                type="date"
                hint="Empty has no end."
                value={v.until}
                onChange={(until) => set({ until })}
              />
            )}
          </div>
          <Text
            label="Role"
            value={v.title}
            onChange={(title) => set({ title })}
          />
          <ForFields value={v} people={people} onChange={set} plain />
          <PersonField
            label="Reports To"
            none="Nobody"
            people={people.filter((x) => !under.has(x.id))}
            value={v.managerId}
            onChange={(managerId) => set({ managerId })}
          />
          <Text
            label="Probation Until"
            type="date"
            value={v.probation}
            onChange={(probation) => set({ probation })}
          />
          {hr && (
            <>
              <div className="form-grid">
                <Text
                  label="Pay"
                  placeholder={j?.hasPay ? "Leave empty to keep it" : "72000"}
                  value={v.amount}
                  onChange={(amount) => set({ amount })}
                />
                <Text
                  label="Currency"
                  max={3}
                  value={v.currency}
                  onChange={(currency) => set({ currency })}
                />
                <Field label="Per">
                  <select
                    value={v.per}
                    onChange={(e) => set({ per: e.target.value as Pay["per"] })}
                  >
                    <option value="year">Year</option>
                    <option value="month">Month</option>
                    <option value="hour">Hour</option>
                  </select>
                </Field>
              </div>
              <p className="muted small">
                Pay is encrypted and shows only with the private details.
              </p>
            </>
          )}
          <Text
            label="Note"
            max={500}
            hint="They do not see it on their own page."
            value={v.note}
            onChange={(note) => set({ note })}
          />
        </>
      )}
    </EditDialog>
  );
}

export function DocumentsTab({ person: p }: { person: Person }) {
  const read = useList<{ documents: StaffDocument[] }>(
      `/business/people/${p.id}/documents`,
      { maxAge, isEmpty: (d) => d.documents.length === 0 },
    ),
    act = useAct(),
    [open, setOpen] = useState<StaffDocument | "add" | "letter" | null>(null);
  return (
    <Panel
      title="Documents"
      flush={!!read.data?.documents.length}
      action={
        <div className="bz-actions">
          <button type="button" onClick={() => setOpen("letter")}>
            <FilePenLine size={16} aria-hidden="true" />
            Write a Letter
          </button>
          <button type="button" onClick={() => setOpen("add")}>
            <Plus size={16} aria-hidden="true" />
            Add Document
          </button>
        </div>
      }
    >
      {act.says}
      <ListState
        read={read}
        loading="Loading documents…"
        empty={<p className="muted">No documents yet.</p>}
      >
        <TableWrap label="Documents" className="bz-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Document</th>
                <th scope="col">Added</th>
                <th scope="col">State</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {read.data?.documents.map((d) => (
                <tr key={d.id}>
                  <th scope="row">
                    {d.name}
                    <small>
                      {d.fileName}
                      {!d.visible && ", hidden from them"}
                    </small>
                  </th>
                  <td>
                    {formatDateTime(d.addedAt)}
                    <small>{d.addedBy}</small>
                  </td>
                  <td>
                    <DocumentStatus of={d} />
                    {d.signedAt && (
                      <small>
                        {d.signedName}, {formatDateTime(d.signedAt)}
                      </small>
                    )}
                  </td>
                  <td>
                    <div className="bz-actions bz-line">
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
                      <RowMenu
                        label={d.name}
                        actions={[
                          { label: "Edit", onSelect: () => setOpen(d) },
                        ]}
                      />
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      {open === "letter" ? (
        <LetterDialog person={p} onClose={() => setOpen(null)} />
      ) : (
        open && (
          <DocumentDialog
            person={p}
            document={open === "add" ? undefined : open}
            onClose={() => setOpen(null)}
          />
        )
      )}
    </Panel>
  );
}

function DocumentDialog({
  person: p,
  document: d,
  onClose,
}: {
  person: Person;
  document?: StaffDocument;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={d ? "Edit " + d.name : "Add Document"}
      saveLabel={d ? "Save" : "Add Document"}
      start={{
        name: d?.name ?? "",
        endsOn: d?.endsOn ?? "",
        visible: d?.visible ?? true,
        signing: d?.signing ?? false,
        file: null as File | null,
      }}
      save={async ({ file, ...v }) => {
        if (!d && !file) throw new Error("Choose a file.");
        if (file && file.size > mostFile)
          throw new Error("A file is at most 10 MB.");
        const body = {
          ...v,
          visible: v.visible || v.signing,
          ...(file && {
            fileName: file.name,
            fileType: file.type,
            file: await base64Of(file),
          }),
        };
        return d
          ? sendTo("documents/" + d.id, body, "PUT")
          : sendTo(`people/${p.id}/documents`, body);
      }}
      remove={
        d && {
          label: "Delete Document",
          body: "The file and any signature on it are deleted for good.",
          run: () => sendTo("documents/" + d.id, undefined, "DELETE"),
        }
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          {!d && (
            <Field label="File" required>
              <input
                type="file"
                onChange={(e) => {
                  const file = e.target.files?.[0] ?? null;
                  set({
                    file,
                    name: v.name || (file?.name.replace(/\.[^.]+$/, "") ?? ""),
                  });
                }}
              />
            </Field>
          )}
          <Text
            label="Name"
            required
            max={160}
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <Text
            label="Ends On"
            type="date"
            hint="They, their manager and HR are reminded before that day."
            value={v.endsOn}
            onChange={(endsOn) => set({ endsOn })}
          />
          <Check
            label="They can see it on their own page"
            checked={v.visible || v.signing}
            disabled={v.signing}
            onChange={(visible) => set({ visible })}
          />
          <Check
            label="Ask them to sign it"
            checked={v.signing}
            disabled={!!d?.signedAt}
            onChange={(signing) => set({ signing })}
          />
        </>
      )}
    </EditDialog>
  );
}

function LetterDialog({
  person: p,
  onClose,
}: {
  person: Person;
  onClose: () => void;
}) {
  const read = useList<{ letters: Letter[] }>("/business/letters", {
      maxAge,
      isEmpty: (d) => d.letters.length === 0,
    }),
    act = useAct();
  return (
    <EditDialog
      title={"Write a Letter for " + p.name}
      saveLabel="Add to Documents"
      start={{
        letterId: "",
        name: "",
        body: "",
        visible: true,
        signing: false,
        empty: [] as string[],
      }}
      save={({ empty: _, ...v }) => sendTo(`people/${p.id}/letters`, v)}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Field label="Template" hint="Fills in what is known of them.">
            <select
              value={v.letterId}
              onChange={(e) => {
                const letterId = e.target.value;
                set({ letterId });
                if (letterId)
                  void act.run(async () => {
                    const t = await sendTo<{
                      name: string;
                      body: string;
                      empty: string[];
                    }>(`people/${p.id}/letters/${letterId}/preview`);
                    set({ name: t.name, body: t.body, empty: t.empty });
                  });
              }}
            >
              <option value="">None</option>
              {read.data?.letters.map((l) => (
                <option key={l.id} value={l.id}>
                  {l.name}
                </option>
              ))}
            </select>
          </Field>
          {act.says}
          {v.empty.length > 0 && (
            <p role="status">
              Nothing is known for: {v.empty.join(", ")}. Fill in the lines in
              the text.
            </p>
          )}
          <Text
            label="Name"
            required
            max={160}
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <Text
            label="Text"
            required
            rows={12}
            max={50_000}
            value={v.body}
            onChange={(body) => set({ body })}
          />
          <Check
            label="They can see it on their own page"
            checked={v.visible || v.signing}
            disabled={v.signing}
            onChange={(visible) => set({ visible })}
          />
          <Check
            label="Ask them to sign it"
            checked={v.signing}
            onChange={(signing) => set({ signing })}
          />
        </>
      )}
    </EditDialog>
  );
}

const reasons = ["Payroll", "Update their details", "An emergency"];
/** openFor is how long private details stay on the screen. */
const openFor = 5 * 60_000;

export function PrivateTab({ person: p }: { person: Person }) {
  const [data, setData] = useState<Private | null>(null),
    [asking, setAsking] = useState(false),
    [editing, setEditing] = useState(false),
    act = useAct(),
    views = useList<{ views: View[] }>(
      `/business/people/${p.id}/private/views`,
      { maxAge: 0, isEmpty: () => false },
    ),
    jobs = useList<{ jobs: Job[] }>(
      data ? `/business/people/${p.id}/jobs` : null,
      { maxAge, isEmpty: () => false },
    );
  useEffect(() => {
    if (!data || editing) return;
    const hide = setTimeout(() => setData(null), openFor);
    return () => clearTimeout(hide);
  }, [data, editing]);
  const answer = (accept: boolean) =>
    void act.run(
      async () => {
        await sendTo(`people/${p.id}/private/bank`, { accept });
        setData(
          (d) =>
            d && {
              ...d,
              bank: accept && d.newBank ? d.newBank : d.bank,
              newBank: null,
              revision: d.revision + 1,
            },
        );
      },
      accept
        ? "The new bank account counts from now on."
        : "The new bank account was refused.",
    );
  return (
    <div className="bz-two">
      <Panel
        title="Pay and Private Details"
        action={
          data && (
            <div className="bz-actions">
              <button type="button" onClick={() => setEditing(true)}>
                Edit
              </button>
              <button type="button" onClick={() => setData(null)}>
                Hide
              </button>
            </div>
          )
        }
      >
        {act.says}
        {!data ? (
          <Empty
            title="Sealed"
            action={
              <button type="button" onClick={() => setAsking(true)}>
                <LockKeyhole size={16} aria-hidden="true" />
                Show Details
              </button>
            }
          >
            Every time someone opens these, their name and reason are written
            down, and {p.name} can see it.
          </Empty>
        ) : (
          <div className="bz-stack">
            <PrivateFacts of={data} />
            {data.newBank && (
              <div className="bz-actions">
                <span>
                  New account from {data.bankBy}. Ask {p.name} in person or by
                  phone if it is right.
                </span>
                <button
                  type="button"
                  disabled={act.busy}
                  onClick={() => answer(false)}
                >
                  Refuse
                </button>
                <button
                  type="button"
                  disabled={act.busy}
                  onClick={() => answer(true)}
                >
                  It Is Right
                </button>
              </div>
            )}
            <div>
              <h3>Pay</h3>
              {(jobs.data?.jobs ?? []).some((j) => data.pay[j.id]) ? (
                <ul className="bz-reports">
                  {jobs.data?.jobs
                    .filter((j) => data.pay[j.id])
                    .map((j) => (
                      <li key={j.id}>
                        {payText(data.pay[j.id])}
                        <small>
                          {j.title || "No role"}, from {day(j.from)}
                        </small>
                      </li>
                    ))}
                </ul>
              ) : (
                <p className="muted">No pay is kept with their jobs.</p>
              )}
            </div>
            <p className="muted small">
              These hide by themselves after 5 minutes.
            </p>
          </div>
        )}
      </Panel>
      {views.data && <Views list={views.data.views} />}
      {asking && (
        <EditDialog
          title={"Show Private Details of " + p.name}
          saveLabel="Show for 5 Minutes"
          start={{ why: reasons[0], more: "" }}
          save={async (v) =>
            setData(
              await sendTo<Private>(`people/${p.id}/private/open`, {
                reason: v.why || v.more,
              }),
            )
          }
          onClose={() => setAsking(false)}
        >
          {(v, set) => (
            <>
              <Field
                label="Why You Need Them"
                hint="They can read your name, the time and this reason."
                keepHint
              >
                <select
                  value={v.why}
                  onChange={(e) => set({ why: e.target.value })}
                >
                  {reasons.map((r) => (
                    <option key={r}>{r}</option>
                  ))}
                  <option value="">Something Else</option>
                </select>
              </Field>
              {!v.why && (
                <Text
                  label="Reason"
                  required
                  max={200}
                  value={v.more}
                  onChange={(more) => set({ more })}
                />
              )}
            </>
          )}
        </EditDialog>
      )}
      {editing && data && (
        <EditDialog
          title={"Edit Private Details of " + p.name}
          start={privateInput(data, false)}
          save={async (v) =>
            setData(await sendTo<Private>(`people/${p.id}/private`, v, "PUT"))
          }
          onClose={() => setEditing(false)}
        >
          {(v, set) => <PrivateFields v={v} set={set} hr />}
        </EditDialog>
      )}
    </div>
  );
}
