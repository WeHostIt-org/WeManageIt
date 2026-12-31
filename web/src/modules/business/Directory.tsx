// Business's Directory (#Business%20directory): everyone who works here, as
// a list, as an org chart, and one person (docs/BUSINESS.md).
import { useState } from "react";
import {
  FileDown,
  History,
  Plus,
  TableProperties,
  Upload,
  UserPlus,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Choice, SuggestInput } from "../../components/Combobox";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  Facts,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { ExportDialog } from "./Export";
import { FieldsDialog, OwnInputs, Value, ownFacts, useFields } from "./Fields";
import { sent } from "./ownfields";
import { EquipmentPanel } from "./Equipment";
import { LeavePanel } from "./Leave";
import { LeavingDialog } from "./Joining";
import { DocumentsTab, JobsTab, PrivateTab } from "./PersonTabs";
import ImportDialog from "./ImportDialog";
import PastImports from "./PastImports";
import {
  below,
  day,
  matches,
  orgTree,
  pageHash,
  personState,
  telHref,
  type Account,
  type Branch,
  type Person,
  type PersonInput,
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
import "./business.css";

const newPerson: PersonInput = {
  name: "",
  title: "",
  team: "",
  managerId: "",
  location: "",
  email: "",
  phone: "",
  startedOn: "",
  leftOn: "",
  userId: "",
  fields: {},
  revision: 0,
};

const personHash = (id: string) => pageHash("directory", { person: id });

function State({ person }: { person: Person }) {
  const [tone, words] = personState(person);
  return <Status tone={tone}>{words}</Status>;
}

export default function BusinessDirectory() {
  const at = useAddress("directory"),
    me = useMe(),
    may = me.data?.people === "manage",
    fields = useFields("person");
  const read = useList<{ people: Person[] }>(
    me.data?.people === "" ? null : "/business/people",
    { maxAge, isEmpty: (d) => d.people.length === 0 },
  );
  const [dialog, setDialog] = useState<
      "" | "add" | "accounts" | "import" | "past" | "fields" | "export"
    >(""),
    [notice, setNotice] = useState("");
  const people = read.data?.people ?? [],
    columns = fields?.filter((f) => f.inTable) ?? [],
    chart = at.get("view") === "chart",
    search = at.get("q"),
    team = at.get("team"),
    left = at.get("left") === "true",
    teams = [...new Set(people.map((p) => p.team).filter(Boolean))].sort(
      (a, b) => a.localeCompare(b),
    ),
    shown = people.filter(
      (p) =>
        (left || p.state !== "left") &&
        (!team || p.team === team) &&
        matches(p, search),
    ),
    one = at.get("person");
  if (one && me.data?.people !== "")
    return (
      <ListState read={read} loading="Loading the person…" empty={<Gone />}>
        {people.some((p) => p.id === one) ? (
          <OnePerson
            key={one}
            person={people.find((p) => p.id === one)!}
            people={people}
            may={may}
            hr={!!me.data?.hr}
            tab={at.get("tab")}
            onTab={(tab) => at.set({ tab })}
            onList={() => at.go({})}
          />
        ) : (
          <Gone />
        )}
      </ListState>
    );
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Directory"
        description="Everyone who works here, and who they report to."
        action={
          may && (
            <div className="bz-actions">
              <RowMenu
                label="More for people"
                actions={[
                  {
                    label: "Own Fields",
                    icon: TableProperties,
                    onSelect: () => setDialog("fields"),
                  },
                  {
                    label: "Add from Accounts",
                    icon: UserPlus,
                    onSelect: () => setDialog("accounts"),
                  },
                  {
                    label: "Import People",
                    icon: Upload,
                    onSelect: () => setDialog("import"),
                  },
                  {
                    label: "Past Imports",
                    icon: History,
                    onSelect: () => setDialog("past"),
                  },
                  {
                    label: "Export Everything",
                    icon: FileDown,
                    onSelect: () => setDialog("export"),
                  },
                ]}
              />
              <button
                type="button"
                className="primary"
                onClick={() => setDialog("add")}
              >
                <Plus size={16} aria-hidden="true" />
                Add Person
              </button>
            </div>
          )
        }
      />
      {me.data?.people === "" ? (
        <NoRight what="the Directory" right="Read the people directory" />
      ) : (
        <>
          {notice && (
            <div className="success" role="status">
              {notice}
            </div>
          )}
          <div className="bz-bar">
            <div className="segmented" role="group" aria-label="View">
              <button
                type="button"
                aria-pressed={!chart}
                onClick={() => at.set({ view: "" })}
              >
                List
              </button>
              <button
                type="button"
                aria-pressed={chart}
                onClick={() => at.set({ view: "chart" })}
              >
                Org Chart
              </button>
            </div>
            {!chart && (
              <>
                <input
                  type="search"
                  aria-label="Search people"
                  placeholder="Search name, role or team"
                  value={search}
                  onChange={(e) => at.set({ q: e.target.value })}
                />
                {teams.length > 0 && (
                  <select
                    aria-label="Team"
                    value={team}
                    onChange={(e) => at.set({ team: e.target.value })}
                  >
                    <option value="">All Teams</option>
                    {teams.map((t) => (
                      <option key={t}>{t}</option>
                    ))}
                  </select>
                )}
                {people.some((p) => p.state === "left") && (
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={left}
                      onChange={(e) =>
                        at.set({ left: e.target.checked ? "true" : "" })
                      }
                    />
                    People who left
                  </label>
                )}
              </>
            )}
          </div>
          <ListState
            read={read}
            loading="Loading the directory…"
            empty={
              <Empty
                title="Nobody Here Yet"
                action={
                  may && (
                    <button type="button" onClick={() => setDialog("accounts")}>
                      Add from Accounts
                    </button>
                  )
                }
              >
                A person can be here without an account: before their first day,
                or after their last.
              </Empty>
            }
          >
            {chart ? (
              <Panel title="Org Chart">
                <Branches list={orgTree(people)} />
              </Panel>
            ) : shown.length === 0 ? (
              <Empty
                title="No Matches"
                action={
                  <button
                    type="button"
                    onClick={() => at.set({ q: "", team: "" })}
                  >
                    Clear Filters
                  </button>
                }
              >
                Nobody fits what you chose.
              </Empty>
            ) : (
              <TableWrap label="People" className="bz-table">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Name</th>
                      <th scope="col">Team</th>
                      <th scope="col">Reports To</th>
                      <th scope="col">Location</th>
                      {columns.map((f) => (
                        <th
                          key={f.id}
                          scope="col"
                          className={f.kind === "number" ? "num" : undefined}
                        >
                          {f.name}
                        </th>
                      ))}
                      <th scope="col">State</th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((p) => (
                      <tr key={p.id}>
                        <th scope="row">
                          <a href={personHash(p.id)}>{p.name}</a>
                          <small>{p.title}</small>
                        </th>
                        <td>{p.team || "—"}</td>
                        <td>{p.manager || "Nobody"}</td>
                        <td>{p.location || "—"}</td>
                        {columns.map((f) => (
                          <td
                            key={f.id}
                            className={f.kind === "number" ? "num" : undefined}
                          >
                            <Value
                              field={f}
                              value={p.fields[f.id]}
                              people={people}
                            />
                          </td>
                        ))}
                        <td>
                          <State person={p} />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </ListState>
        </>
      )}
      {dialog === "add" && (
        <PersonDialog people={people} onClose={() => setDialog("")} />
      )}
      {dialog === "accounts" && (
        <AccountsDialog onDone={setNotice} onClose={() => setDialog("")} />
      )}
      {dialog === "fields" && (
        <FieldsDialog on={["person"]} onClose={() => setDialog("")} />
      )}
      {dialog === "export" && (
        <ExportDialog
          me={me.data}
          onDone={setNotice}
          onClose={() => setDialog("")}
        />
      )}
      {dialog === "past" && (
        <PastImports
          kinds={["person"]}
          onDone={setNotice}
          onClose={() => setDialog("")}
        />
      )}
      {dialog === "import" && (
        <ImportDialog
          kind="people"
          onDone={setNotice}
          onClose={() => setDialog("")}
        />
      )}
    </>
  );
}

function Gone() {
  return (
    <Empty
      title="Not in the Directory"
      action={<a href={pageHash("directory")}>Open the Directory</a>}
    >
      This person was removed, or the address is wrong.
    </Empty>
  );
}

function Branches({ list }: { list: Branch[] }) {
  return (
    <ul className="bz-org">
      {list.map(({ person: p, reports }) => (
        <li key={p.id}>
          <a className="bz-person" href={personHash(p.id)}>
            <b>{p.name}</b>
            <small>{p.title || p.team || "No role yet"}</small>
            {p.state !== "working" && <State person={p} />}
          </a>
          {reports.length > 0 && <Branches list={reports} />}
        </li>
      ))}
    </ul>
  );
}

function OnePerson({
  person: p,
  people,
  may,
  hr,
  tab,
  onTab,
  onList,
}: {
  person: Person;
  people: Person[];
  may: boolean;
  hr: boolean;
  tab: string;
  onTab: (tab: string) => void;
  onList: () => void;
}) {
  const own = useFields("person"),
    [editing, setEditing] = useState(false),
    [leaving, setLeaving] = useState(false),
    [year, setYear] = useState("");
  const tabs = [
      { id: "overview", label: "Overview" },
      { id: "jobs", label: "Jobs" },
      ...(hr
        ? [
            { id: "documents", label: "Documents" },
            { id: "private", label: "Private Details" },
          ]
        : []),
    ],
    active = tabs.find((t) => t.id === tab)?.id ?? "overview";
  const reports = people.filter(
    (x) => x.managerId === p.id && x.state !== "left",
  );
  return (
    <>
      <ResourceHeader
        crumbs={[
          { label: "Business" },
          { label: "Directory", onClick: onList },
          { label: p.name },
        ]}
        title={p.name}
        kind={p.team || "Person"}
        meta={
          <span className="bz-meta">
            {p.title && <span>{p.title}</span>}
            <State person={p} />
          </span>
        }
        actions={
          may && (
            <>
              {p.state !== "left" && (
                <button type="button" onClick={() => setLeaving(true)}>
                  Start Leaving
                </button>
              )}
              <button type="button" onClick={() => setEditing(true)}>
                Edit
              </button>
            </>
          )
        }
      />
      <Tabs
        label={"About " + p.name}
        tabs={tabs}
        active={active}
        onChange={(t) => onTab(t === "overview" ? "" : t)}
      >
        {active === "jobs" && (
          <JobsTab person={p} people={people} may={may} hr={hr} />
        )}
        {active === "documents" && <DocumentsTab person={p} />}
        {active === "private" && <PrivateTab person={p} />}
        {active === "overview" && (
          <div className="bz-stack">
            <div className="bz-two even">
              <Panel title="Work">
                <Facts
                  items={[
                    [
                      "Reports To",
                      p.managerId ? (
                        <a href={personHash(p.managerId)}>{p.manager}</a>
                      ) : (
                        "Nobody"
                      ),
                    ],
                    ["Location", p.location],
                    [
                      "Email",
                      p.email && <a href={"mailto:" + p.email}>{p.email}</a>,
                    ],
                    [
                      "Phone",
                      p.phone && <a href={telHref(p.phone)}>{p.phone}</a>,
                    ],
                    ["First Day", day(p.startedOn)],
                    ["Last Day", p.leftOn ? day(p.leftOn) : undefined],
                    ["WeManageIt Account", p.account || "None"],
                    ...ownFacts(own, p.fields, people),
                  ]}
                />
              </Panel>
              <Panel title="Reports" meta={reports.length || undefined}>
                {reports.length === 0 ? (
                  <p className="muted">Nobody reports to {p.name}.</p>
                ) : (
                  <ul className="bz-reports">
                    {reports.map((x) => (
                      <li key={x.id}>
                        <a href={personHash(x.id)}>{x.name}</a>
                        <small>{x.title}</small>
                      </li>
                    ))}
                  </ul>
                )}
              </Panel>
            </div>
            {may && (
              <div className="bz-two">
                <LeavePanel person={p} year={year} onYear={setYear} />
                <EquipmentPanel person={p} />
              </div>
            )}
          </div>
        )}
      </Tabs>
      {leaving && (
        <LeavingDialog
          who={p}
          people={people}
          onClose={() => setLeaving(false)}
        />
      )}
      {editing && (
        <PersonDialog
          person={p}
          people={people}
          onGone={onList}
          onClose={() => setEditing(false)}
        />
      )}
    </>
  );
}

function PersonDialog({
  person: p,
  people,
  onGone,
  onClose,
}: {
  person?: Person;
  people: Person[];
  onGone?: () => void;
  onClose: () => void;
}) {
  const accounts = useList<Account[]>("/business/people/accounts", { maxAge });
  const start: PersonInput = p
    ? {
        name: p.name,
        title: p.title,
        team: p.team,
        managerId: p.managerId,
        location: p.location,
        email: p.email,
        phone: p.phone,
        startedOn: p.startedOn,
        leftOn: p.leftOn,
        userId: p.userId,
        fields: p.fields,
        revision: p.revision,
      }
    : newPerson;
  const own = useFields("person");
  const under = p ? below(people, p.id) : new Set<string>(),
    bosses = people.filter(
      (x) => !under.has(x.id) && (x.state !== "left" || x.id === p?.managerId),
    ),
    seen = (pick: (x: Person) => string) => [
      ...new Set(people.map(pick).filter(Boolean)),
    ];
  return (
    <EditDialog
      title={p ? "Edit " + p.name : "Add Person"}
      start={start}
      save={(input) => {
        const v = { ...input, fields: sent(own, input.fields) };
        return p
          ? api("/business/people/" + p.id, "PUT", v)
          : api("/business/people", "POST", v);
      }}
      remove={
        p && {
          label: "Delete Person",
          body: "For someone who left, set their last day instead: that keeps the record. Their account stays, and people who reported to them report to nobody.",
          run: async () => {
            await api("/business/people/" + p.id, "DELETE");
            onGone?.();
          },
        }
      }
      onClose={onClose}
    >
      {(v, set) => (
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
            <Field label="Team">
              <SuggestInput
                value={v.team}
                maxLength={120}
                suggestions={seen((x) => x.team)}
                onChange={(e) => set({ team: e.target.value })}
              />
            </Field>
            <Field label="Reports To">
              <Choice
                value={v.managerId}
                options={[
                  { value: "", label: "Nobody" },
                  ...bosses.map((x) => ({
                    value: x.id,
                    label: x.name,
                    detail: x.title,
                  })),
                ]}
                onChange={(managerId) => set({ managerId })}
              />
            </Field>
            <Field label="Location">
              <SuggestInput
                value={v.location}
                maxLength={120}
                suggestions={seen((x) => x.location)}
                onChange={(e) => set({ location: e.target.value })}
              />
            </Field>
            <Text
              label="Work Email"
              type="email"
              max={254}
              value={v.email}
              onChange={(email) => set({ email })}
            />
            <Text
              label="Work Phone"
              type="tel"
              max={60}
              value={v.phone}
              onChange={(phone) => set({ phone })}
            />
            <Text
              label="First Day"
              type="date"
              value={v.startedOn}
              onChange={(startedOn) => set({ startedOn })}
            />
            <Text
              label="Last Day"
              type="date"
              value={v.leftOn}
              onChange={(leftOn) => set({ leftOn })}
            />
          </div>
          <Field
            label="WeManageIt Account"
            hint="Changes no access: the account's rights stay as they are."
          >
            <Choice
              value={v.userId}
              options={[
                { value: "", label: "None" },
                ...(p?.userId ? [{ value: p.userId, label: p.account }] : []),
                ...(accounts.data ?? []).map((a) => ({
                  value: a.id,
                  label: a.username,
                  detail: a.name,
                })),
              ]}
              onChange={(userId) => set({ userId })}
            />
          </Field>
          <OwnInputs
            fields={own}
            values={v.fields}
            people={people}
            onChange={(fields) => set({ fields })}
          />
          <ErrorBox error={accounts.error ? message(accounts.error) : ""} />
        </>
      )}
    </EditDialog>
  );
}

function AccountsDialog({
  onDone,
  onClose,
}: {
  onDone: (said: string) => void;
  onClose: () => void;
}) {
  const read = useList<Account[]>("/business/people/accounts", { maxAge: 0 });
  const [off, setOff] = useState<string[]>([]),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const list = read.data ?? [],
    ids = list.map((a) => a.id).filter((id) => !off.includes(id));
  const add = async () => {
    setBusy(true);
    setError("");
    try {
      const { added } = await api<{ added: number }>(
        "/business/people/accounts",
        "POST",
        { ids },
      );
      changed();
      onDone(`${added} ${added === 1 ? "person" : "people"} added.`);
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  };
  return (
    <Modal title="Add from Accounts" onClose={onClose} medium>
      <p>
        These people can sign in and are not in the directory yet. Add their
        roles and managers afterwards.
      </p>
      <ListState
        read={read}
        loading="Loading accounts…"
        empty={
          <Empty title="Everyone Is Here">
            Every account already belongs to someone in the directory.
          </Empty>
        }
      >
        <ul className="bz-pick">
          {list.map((a) => (
            <li key={a.id}>
              <label className="check">
                <input
                  type="checkbox"
                  checked={!off.includes(a.id)}
                  onChange={(e) =>
                    setOff(
                      e.target.checked
                        ? off.filter((x) => x !== a.id)
                        : [...off, a.id],
                    )
                  }
                />
                <span>
                  {a.name || a.username}
                  <small>
                    {[a.name && a.username, a.email].filter(Boolean).join(", ")}
                  </small>
                </span>
              </label>
            </li>
          ))}
        </ul>
      </ListState>
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || ids.length === 0}
          onClick={() => void add()}
        >
          {ids.length === 1 ? "Add 1 Person" : `Add ${ids.length} People`}
        </button>
      </div>
    </Modal>
  );
}
