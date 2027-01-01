// Business's Companies (#Business%20companies): everyone you work with, and
// one company with its contacts (docs/BUSINESS.md).
import { useDeferredValue, useState } from "react";
import {
  Archive,
  ArrowDown,
  ArrowUp,
  Bookmark,
  CalendarPlus,
  Download,
  FileDown,
  History,
  Link2,
  Phone,
  Play,
  Plus,
  TableProperties,
  Ticket,
  Trash2,
  Upload,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import {
  Empty,
  ErrorBox,
  Field,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  Ago,
  Facts,
  Panel,
  ResourceHeader,
  Tabs,
} from "../../components/workspace";
import BillingPanel from "./Billing";
import { ContractPanel } from "./Contracts";
import DealPanel from "./DealPanel";
import { HealthBadge } from "../inventory/shared";
import { assetHash } from "../inventory/types";
import { FollowUpDialog, FollowUpPanel } from "./FollowUps";
import { InvoicePanel } from "./Invoices";
import { ExportDialog } from "./Export";
import { FieldsDialog, OwnInputs, Value, ownFacts, useFields } from "./Fields";
import FilterBar from "./FilterBar";
import { filtersIn, queryOf, sent, switched } from "./ownfields";
import ImportDialog from "./ImportDialog";
import { BulkDialog, ListDialog, useLists } from "./Lists";
import PastImports from "./PastImports";
import { StartPlaybook } from "./Playbooks";
import {
  AssetTable,
  Count,
  Hidden,
  IncidentTable,
  LinkDialog,
  RequestTable,
  useIncidents,
  useLinks,
  useRequests,
} from "./Related";
import {
  ActivityDialog,
  HealthPanel,
  Mood,
  RaiseForCompany,
  TimelinePanel,
  useHealth,
} from "./Timeline";
import {
  day,
  kindName,
  kinds,
  pageHash,
  partOf,
  telHref,
  type Asset,
  type Company,
  type CompanyInput,
  type CompanyList,
  type CompanyPage,
  type Contact,
  type ContactInput,
  type ImportKind,
  type Kind,
  type Owner,
  type Overview,
} from "./model";
import {
  EditDialog,
  NoRight,
  Text,
  changed,
  maxAge,
  saveFile,
  useAddress,
  useMe,
} from "./parts";
import "./business.css";

const newCompany: CompanyInput = {
  name: "",
  kind: "customer",
  website: "",
  email: "",
  phone: "",
  address: "",
  city: "",
  country: "",
  ownerId: "",
  since: "",
  notes: "",
  fields: {},
  billing: {
    legalName: "",
    taxNumbers: [],
    exempt: false,
    exemptReason: "",
    exemptUntil: "",
    terms: 30,
    orderNumber: false,
    tax: "",
    noReminders: false,
    email: "",
  },
  revision: 0,
};
const newContact: ContactInput = {
  name: "",
  title: "",
  email: "",
  phone: "",
  main: false,
  notes: "",
  fields: {},
  revision: 0,
};
const step = 100;

export default function BusinessCompanies() {
  const at = useAddress("companies"),
    me = useMe(),
    id = at.get("company");
  if (me.data?.customers === "")
    return (
      <>
        <SectionTitle
          helpDoc="business"
          eyebrow="BUSINESS"
          title="Companies"
          description="The companies you work with."
        />
        <NoRight what="Companies" right="Read customers" />
      </>
    );
  return id ? (
    <OneCompany key={id} id={id} me={me.data} at={at} />
  ) : (
    <List me={me.data} at={at} />
  );
}

type Address = ReturnType<typeof useAddress>;

const columns = [
  ["name", "Company"],
  ["", "Kind"],
  ["health", "Health"],
] as const;

function List({ me, at }: { me?: Overview; at: Address }) {
  const [adding, setAdding] = useState(false),
    [open, setOpen] = useState<
      | ImportKind
      | "past"
      | "fields"
      | "export"
      | "list"
      | "edit-list"
      | "bulk"
      | ""
    >(""),
    [chosen, setChosen] = useState<Record<string, Company>>({}),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [limit, setLimit] = useState(step);
  const filters = filtersIn(at.all()),
    query = queryOf(filters),
    asked = useDeferredValue(query);
  const read = useList<CompanyList>(
    `/business/companies?${asked}${asked && "&"}limit=${limit}`,
    { maxAge, keep: "business-companies", isEmpty: (d) => d.total === 0 },
  );
  const health = useHealth(),
    lists = useLists(),
    fields = useFields("company"),
    shown = fields?.filter((f) => f.inTable) ?? [];
  const rows = read.data?.companies ?? [],
    total = read.data?.total ?? 0,
    narrowed = Object.keys(filters).some((k) => k !== "sort"),
    may = me?.customers === "manage",
    picked = Object.values(chosen),
    sort = at.get("sort");
  const active = lists.data?.lists.find((l) => l.id === at.get("list")),
    tab = active ? active.id : at.get("list") === "risk" ? "risk" : "all",
    // What the chosen tab holds, to tell whether the page shows more.
    held = active
      ? queryOf(Object.fromEntries(new URLSearchParams(active.query)))
      : tab === "risk"
        ? "health=risk"
        : "",
    differs = query !== held;
  const narrow = (change: Record<string, string>) => {
    setLimit(step);
    at.set(change);
  };
  const show = (query: string, list: string) => {
    setChosen({});
    narrow(switched(at.all(), query, list));
  };
  const run = async (work: () => Promise<unknown>, said = "") => {
    setError("");
    setNotice("");
    try {
      await work();
      setNotice(said);
    } catch (e) {
      setError(message(e));
    } finally {
      changed();
    }
  };
  const archive = async () => {
    const away = !at.get("archived"),
      n = picked.length;
    if (
      away &&
      !(await confirmAction({
        title: "Archive the Chosen Companies?",
        body: `${picked
          .slice(0, 10)
          .map((c) => c.name)
          .join(
            ", ",
          )}${n > 10 ? ` and ${n - 10} more` : ""}. They leave the list, and everything about them stays. You can restore them.`,
        confirmLabel: "Archive",
      }))
    )
      return;
    await run(
      async () => {
        await api("/business/companies/bulk", "POST", {
          ids: picked.map((c) => c.id),
          field: "archived",
          value: String(away),
          apply: true,
        });
        setChosen({});
      },
      `${n} ${n === 1 ? "company was" : "companies were"} ${away ? "archived" : "restored"}.`,
    );
  };
  const head = (id: string, name: string, num = false) => {
    const on =
        id && (sort === id || sort === "-" + id || (!sort && id === "name")),
      down = sort === "-" + id;
    return (
      <th
        key={id || name}
        scope="col"
        className={num ? "num" : undefined}
        aria-sort={
          id ? (on ? (down ? "descending" : "ascending") : "none") : undefined
        }
      >
        {id ? (
          <button
            type="button"
            className="sort-header"
            onClick={() =>
              narrow({ sort: on && !down ? "-" + id : id === "name" ? "" : id })
            }
          >
            {name}
            {on &&
              (down ? (
                <ArrowDown size={13} aria-hidden="true" />
              ) : (
                <ArrowUp size={13} aria-hidden="true" />
              ))}
          </button>
        ) : (
          name
        )}
      </th>
    );
  };
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Companies"
        description="The companies you work with, their contacts and who looks after them."
        action={
          <div className="bz-actions">
            <RowMenu
              label="More for companies"
              actions={[
                ...(may
                  ? [
                      {
                        label: "Own Fields",
                        icon: TableProperties,
                        onSelect: () => setOpen("fields"),
                      },
                      {
                        label: "Import Companies",
                        icon: Upload,
                        onSelect: () => setOpen("companies"),
                      },
                      {
                        label: "Import Contacts",
                        icon: Upload,
                        onSelect: () => setOpen("contacts"),
                      },
                      {
                        label: "Past Imports",
                        icon: History,
                        onSelect: () => setOpen("past"),
                      },
                    ]
                  : []),
                {
                  label: "Export This List",
                  icon: Download,
                  onSelect: () =>
                    void run(() => saveFile("/business/export", { query })),
                },
                ...(may
                  ? [
                      {
                        label: "Export Everything",
                        icon: FileDown,
                        onSelect: () => setOpen("export"),
                      },
                    ]
                  : []),
              ]}
            />
            {may && (
              <button
                type="button"
                className="primary"
                onClick={() => setAdding(true)}
              >
                <Plus size={16} aria-hidden="true" />
                Add Company
              </button>
            )}
          </div>
        }
      />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ErrorBox error={error} />
      <Tabs
        label="Saved lists"
        active={tab}
        onChange={(id) =>
          id === "all"
            ? show("", "")
            : id === "risk"
              ? show("health=risk", "risk")
              : show(
                  lists.data?.lists.find((l) => l.id === id)?.query ?? "",
                  id,
                )
        }
        tabs={[
          { id: "all", label: "All Companies", badge: lists.data?.all },
          { id: "risk", label: "At Risk", badge: lists.data?.atRisk },
          ...(lists.data?.lists ?? []).map((l) => ({
            id: l.id,
            label: l.name,
            badge: l.total,
          })),
        ]}
      >
        <FilterBar
          at={at}
          me={me}
          fields={fields ?? []}
          narrow={narrow}
          actions={
            <>
              {active?.mine && (
                <button type="button" onClick={() => setOpen("edit-list")}>
                  {differs ? "Save Changes to List" : "Edit List"}
                </button>
              )}
              {differs && query && (
                <button type="button" onClick={() => setOpen("list")}>
                  <Bookmark size={16} aria-hidden="true" />
                  Save This List
                </button>
              )}
            </>
          }
        />
        {picked.length > 0 && (
          <div className="bz-chosen" role="status">
            <b>{picked.length} chosen</b>
            <div className="bz-actions">
              {may && !at.get("archived") && (
                <button type="button" onClick={() => setOpen("bulk")}>
                  Change
                </button>
              )}
              <button
                type="button"
                onClick={() =>
                  void run(() =>
                    saveFile("/business/export", {
                      ids: picked.map((c) => c.id),
                      query: at.get("archived") ? "archived=true" : "",
                    }),
                  )
                }
              >
                Export
              </button>
              {may && (
                <button type="button" onClick={() => void archive()}>
                  {at.get("archived") ? "Restore" : "Archive"}
                </button>
              )}
              <button type="button" onClick={() => setChosen({})}>
                Clear
              </button>
            </div>
          </div>
        )}
        <ListState
          read={read}
          loading="Loading companies…"
          empty={
            narrowed ? (
              <Empty
                title="No Company Matches"
                action={
                  <button type="button" onClick={() => show("", "")}>
                    Show All Companies
                  </button>
                }
              >
                Try another list or filter.
              </Empty>
            ) : (
              <Empty title="No Companies Yet">
                {me?.work
                  ? "Add one, or import a CSV file. Customers' organisations in Work appear here by themselves."
                  : "Add one, or import a CSV file."}
              </Empty>
            )
          }
        >
          <TableWrap label="Companies" className="bz-table">
            <table>
              <thead>
                <tr>
                  <th scope="col" className="bz-tick">
                    <input
                      type="checkbox"
                      aria-label="Choose every company shown"
                      checked={
                        rows.length > 0 && rows.every((c) => chosen[c.id])
                      }
                      onChange={(e) =>
                        setChosen(
                          e.target.checked
                            ? Object.fromEntries(rows.map((c) => [c.id, c]))
                            : {},
                        )
                      }
                    />
                  </th>
                  {columns.map(([id, name]) => head(id, name))}
                  {shown.map((f) =>
                    head("field." + f.id, f.name, f.kind === "number"),
                  )}
                  {head("", "Open Requests", true)}
                  {head("", "Uptime, 30 Days", true)}
                  {head("owner", "Looked After By")}
                </tr>
              </thead>
              <tbody>
                {rows.map((c) => {
                  const h = health.data?.health.find(
                    (x) => x.companyId === c.id,
                  );
                  return (
                    <tr key={c.id}>
                      <td className="bz-tick">
                        <input
                          type="checkbox"
                          aria-label={"Choose " + c.name}
                          checked={!!chosen[c.id]}
                          onChange={(e) =>
                            setChosen((now) => {
                              const { [c.id]: _, ...rest } = now;
                              return e.target.checked
                                ? { ...rest, [c.id]: c }
                                : rest;
                            })
                          }
                        />
                      </td>
                      <th scope="row">
                        <a href={pageHash("companies", { company: c.id })}>
                          {c.name}
                        </a>
                        {c.city && <small>{c.city}</small>}
                      </th>
                      <td>{kindName(c.kind)}</td>
                      <td>{h ? <Mood health={h} /> : "—"}</td>
                      {shown.map((f) => (
                        <td
                          key={f.id}
                          className={f.kind === "number" ? "num" : undefined}
                        >
                          <Value
                            field={f}
                            value={c.fields[f.id]}
                            people={me?.owners ?? []}
                          />
                        </td>
                      ))}
                      <td className="num">
                        {partOf(h, "requests")?.count ?? "—"}
                      </td>
                      <td className="num">
                        {h && partOf(h, "uptime")
                          ? partOf(h, "uptime")!.value + "%"
                          : "—"}
                      </td>
                      <td>{c.owner || "Nobody"}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
          <div className="bz-more">
            <span className="muted small">
              {rows.length < total ? `${rows.length} of ${total}` : total}{" "}
              {total === 1 ? "company" : "companies"}
            </span>
            {rows.length < total && limit < 500 && (
              <button
                type="button"
                onClick={() => setLimit(Math.min(500, limit + step))}
              >
                Show More
              </button>
            )}
          </div>
        </ListState>
      </Tabs>
      {adding && (
        <CompanyDialog
          start={newCompany}
          me={me}
          title="Add Company"
          save={async (v) => {
            const c = await api<Company>("/business/companies", "POST", v);
            at.go({ company: c.id });
          }}
          onClose={() => setAdding(false)}
        />
      )}
      {open === "fields" && (
        <FieldsDialog
          on={[
            "company",
            "contact",
            "deal",
            ...(me?.people === "manage" ? (["person"] as const) : []),
          ]}
          onClose={() => setOpen("")}
        />
      )}
      {open === "export" && (
        <ExportDialog me={me} onDone={setNotice} onClose={() => setOpen("")} />
      )}
      {(open === "list" || open === "edit-list") && (
        <ListDialog
          list={open === "edit-list" ? (active ?? null) : null}
          query={query}
          may={may}
          onSaved={(l) => {
            if (l) narrow({ list: l.id });
            else show("", "");
            setNotice(l ? `${l.name} was saved.` : "The list was deleted.");
          }}
          onClose={() => setOpen("")}
        />
      )}
      {open === "bulk" && (
        <BulkDialog
          chosen={picked}
          fields={fields ?? []}
          me={me}
          onDone={(said) => {
            setNotice(said);
            setChosen({});
          }}
          onClose={() => setOpen("")}
        />
      )}
      {open === "past" && (
        <PastImports
          kinds={["company", "contact"]}
          onDone={setNotice}
          onClose={() => setOpen("")}
        />
      )}
      {(open === "companies" || open === "contacts") && (
        <ImportDialog
          kind={open}
          onDone={setNotice}
          onClose={() => setOpen("")}
        />
      )}
    </>
  );
}

function CompanyDialog({
  title,
  start,
  me,
  org,
  save,
  onClose,
}: {
  title: string;
  start: CompanyInput;
  me?: Overview;
  /** org says the company is an organisation in Work. */
  org?: boolean;
  save: (v: CompanyInput) => Promise<unknown>;
  onClose: () => void;
}) {
  const own = useFields("company");
  return (
    <EditDialog
      title={title}
      start={start}
      // Billing details have a form of their own.
      save={({ billing: _, ...v }) =>
        save({ ...v, fields: sent(own, v.fields) } as CompanyInput)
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
            hint={org ? "Also renames it in Work." : undefined}
          />
          <div className="form-grid">
            <Field label="Kind">
              <select
                value={v.kind}
                onChange={(e) => set({ kind: e.target.value as Kind })}
              >
                {kinds.map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label="Looked After By"
              hint={me?.owners.length ? undefined : "Add people first."}
            >
              <Choice
                value={v.ownerId}
                disabled={!me?.owners.length}
                options={[
                  { value: "", label: "Nobody" },
                  ...(me?.owners ?? []).map((o) => ({
                    value: o.id,
                    label: o.name,
                  })),
                ]}
                onChange={(ownerId) => set({ ownerId })}
              />
            </Field>
            <Text
              label="Website"
              max={300}
              value={v.website}
              placeholder="example.com"
              onChange={(website) => set({ website })}
            />
            <Text
              label="Email"
              type="email"
              max={254}
              value={v.email}
              onChange={(email) => set({ email })}
            />
            <Text
              label="Phone"
              type="tel"
              max={60}
              value={v.phone}
              onChange={(phone) => set({ phone })}
            />
            <Text
              label="Since"
              type="date"
              value={v.since}
              onChange={(since) => set({ since })}
            />
            <Text
              label="City"
              value={v.city}
              onChange={(city) => set({ city })}
            />
            <Text
              label="Country"
              value={v.country}
              onChange={(country) => set({ country })}
            />
          </div>
          <Text
            label="Address"
            rows={2}
            max={500}
            value={v.address}
            onChange={(address) => set({ address })}
          />
          <OwnInputs
            fields={own}
            values={v.fields}
            people={me?.owners ?? []}
            onChange={(fields) => set({ fields })}
          />
          <Text
            label="Notes"
            rows={4}
            max={10000}
            value={v.notes}
            onChange={(notes) => set({ notes })}
          />
        </>
      )}
    </EditDialog>
  );
}

const inputOf = (c: Company): CompanyInput => ({
  name: c.name,
  kind: c.kind,
  website: c.website,
  email: c.email,
  phone: c.phone,
  address: c.address,
  city: c.city,
  country: c.country,
  ownerId: c.ownerId,
  since: c.since,
  notes: c.notes,
  fields: c.fields,
  billing: c.billing,
  revision: c.revision,
});

function OneCompany({
  id,
  me,
  at,
}: {
  id: string;
  me?: Overview;
  at: Address;
}) {
  const read = useList<CompanyPage>("/business/companies/" + id, {
    maxAge,
    isEmpty: () => false,
  });
  const c = read.data,
    may = me?.customers === "manage",
    tab = at.get("tab") || "overview";
  const own = useFields("company");
  const links = useLinks(id),
    requests = useRequests(me?.work && c?.orgId ? c.name : null),
    open = useRequests(me?.work && c?.orgId ? c.name : null, {
      open: true,
      limit: 5,
    }),
    incidents = useIncidents(id);
  const [editing, setEditing] = useState(false),
    [contact, setContact] = useState<Contact | "new" | null>(null),
    [asking, setAsking] = useState<
      "call" | "request" | "link" | "follow-up" | "playbook" | ""
    >(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  const run = async (work: () => Promise<unknown>) => {
    setError("");
    try {
      await work();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      changed();
    }
  };
  return (
    <>
      <ResourceHeader
        crumbs={[
          { label: "Business" },
          { label: "Companies", onClick: () => at.go({}) },
          { label: c?.name ?? "Company" },
        ]}
        title={c?.name ?? "Company"}
        kind={c && kindName(c.kind)}
        meta={
          c && (
            <span className="bz-meta">
              {c.archived && <span>Archived</span>}
              {c.city && <span>{c.city}</span>}
              <span>
                {c.owner
                  ? "Looked after by " + c.owner
                  : "Looked after by nobody"}
              </span>
            </span>
          )
        }
        actions={
          c &&
          may && (
            <>
              <button type="button" onClick={() => setEditing(true)}>
                Edit
              </button>
              {me?.work && (
                <button type="button" onClick={() => setAsking("request")}>
                  <Ticket size={16} aria-hidden="true" />
                  Raise a Request
                </button>
              )}
              <button
                type="button"
                className="primary"
                onClick={() => setAsking("call")}
              >
                <Phone size={16} aria-hidden="true" />
                Log a Call
              </button>
              <RowMenu
                label={"More actions for " + c.name}
                actions={[
                  {
                    label: "Add Contact",
                    icon: Plus,
                    onSelect: () => setContact("new"),
                  },
                  ...(me?.work
                    ? [
                        {
                          label: "Add Follow-Up",
                          icon: CalendarPlus,
                          onSelect: () => setAsking("follow-up"),
                        },
                        {
                          label: "Start Playbook",
                          icon: Play,
                          onSelect: () => setAsking("playbook"),
                        },
                      ]
                    : []),
                  {
                    label: c.archived ? "Restore" : "Archive",
                    icon: Archive,
                    onSelect: () =>
                      run(() =>
                        api(`/business/companies/${id}/archived`, "PUT", {
                          archived: !c.archived,
                        }),
                      ),
                  },
                  {
                    label: "Delete",
                    icon: Trash2,
                    danger: true,
                    disabled: !!c.orgId && !!me?.work,
                    reason:
                      "It is an organisation in Work, with requests that name it. Archive it instead.",
                    showReason: true,
                    onSelect: async () => {
                      if (
                        (await confirmAction({
                          title: "Delete " + c.name + "?",
                          body: "Its contacts and notes are deleted with it. This cannot be undone.",
                          confirmLabel: "Delete Company",
                          danger: true,
                        })) &&
                        (await run(() =>
                          api("/business/companies/" + id, "DELETE"),
                        ))
                      )
                        at.go({});
                    },
                  },
                ]}
              />
            </>
          )
        }
      />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <ErrorBox error={error} />
      <ListState read={read} loading="Loading the company…" empty={null}>
        {c && (
          <Tabs
            label="About this company"
            active={tab}
            onChange={(id) => at.set({ tab: id === "overview" ? "" : id })}
            tabs={[
              { id: "overview", label: "Overview" },
              ...(me?.work && c.orgId
                ? [
                    {
                      id: "requests",
                      label: "Requests",
                      badge: requests.data?.total,
                    },
                  ]
                : []),
              {
                id: "servers",
                label: "Servers",
                badge: links.data
                  ? links.data.assets.length + links.data.hidden
                  : undefined,
              },
              { id: "incidents", label: "Incidents" },
              { id: "contacts", label: "Contacts", badge: c.people.length },
            ]}
          >
            {tab === "requests" ? (
              <ListState
                read={requests}
                loading="Loading requests…"
                empty={
                  <Empty title="No Requests">
                    Requests shared with {c.name} in Work appear here.
                  </Empty>
                }
              >
                <RequestTable list={requests.data?.items ?? []} />
                <Count
                  shown={requests.data?.items.length}
                  total={requests.data?.total}
                />
              </ListState>
            ) : tab === "servers" ? (
              <>
                {may && (
                  <div className="bz-bar">
                    <button type="button" onClick={() => setAsking("link")}>
                      <Link2 size={16} aria-hidden="true" />
                      Link Servers
                    </button>
                  </div>
                )}
                <ListState
                  read={links}
                  loading="Loading servers…"
                  empty={
                    <Empty title="Nothing Linked Yet">
                      Link the servers and monitors you run for {c.name}, for
                      its uptime, incidents and health.
                    </Empty>
                  }
                >
                  {!!links.data?.assets.length && (
                    <AssetTable
                      list={links.data.assets}
                      unlink={
                        may
                          ? (a: Asset) =>
                              void run(() =>
                                api(
                                  `/business/companies/${id}/links/${a.id}`,
                                  "DELETE",
                                ),
                              )
                          : undefined
                      }
                    />
                  )}
                  <Hidden n={links.data?.hidden ?? 0} />
                </ListState>
              </>
            ) : tab === "incidents" ? (
              <ListState
                read={incidents}
                loading="Loading incidents…"
                empty={
                  <Empty title="No Incidents">
                    Nothing went wrong on the servers linked to {c.name}.
                  </Empty>
                }
              >
                <IncidentTable list={incidents.data?.items ?? []} />
              </ListState>
            ) : tab === "contacts" ? (
              <Panel
                title="Contacts"
                meta={c.people.length || undefined}
                flush={c.people.length > 0}
              >
                {c.people.length === 0 ? (
                  <p className="muted">
                    Nobody yet. A contact needs no account.
                  </p>
                ) : (
                  <TableWrap label="Contacts" className="bz-table">
                    <table>
                      <thead>
                        <tr>
                          <th scope="col">Name</th>
                          <th scope="col">Email</th>
                          <th scope="col">Phone</th>
                          <th scope="col">Support Account</th>
                        </tr>
                      </thead>
                      <tbody>
                        {c.people.map((k) => (
                          <tr key={k.id}>
                            <th scope="row">
                              {may ? (
                                <button
                                  type="button"
                                  className="text-button"
                                  onClick={() => setContact(k)}
                                >
                                  {k.name}
                                </button>
                              ) : (
                                k.name
                              )}
                              <small>
                                {[k.main && "Main contact", k.title]
                                  .filter(Boolean)
                                  .join(", ")}
                              </small>
                            </th>
                            <td>
                              {k.email ? (
                                <a href={"mailto:" + k.email}>{k.email}</a>
                              ) : (
                                "—"
                              )}
                            </td>
                            <td>
                              {k.phone ? (
                                <a className="bz-line" href={telHref(k.phone)}>
                                  {k.phone}
                                </a>
                              ) : (
                                "—"
                              )}
                            </td>
                            <td>{k.account || "None"}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </TableWrap>
                )}
              </Panel>
            ) : (
              <div className="bz-two">
                <div className="bz-stack">
                  <TimelinePanel company={c} may={may} work={!!me?.work} />
                  {!!me?.work && !!c.orgId && (
                    <Panel title="Open Requests">
                      <ListState
                        read={open}
                        loading="Loading requests…"
                        empty={<p className="muted">No open requests.</p>}
                      >
                        <RequestTable list={open.data?.items ?? []} />
                        <Count
                          shown={open.data?.items.length}
                          total={open.data?.total}
                        />
                      </ListState>
                    </Panel>
                  )}
                  <Panel title="Notes">
                    {c.notes ? (
                      <p className="bz-notes">{c.notes}</p>
                    ) : (
                      <p className="muted">No notes yet.</p>
                    )}
                  </Panel>
                </div>
                <div className="bz-stack">
                  {c.kind === "customer" && (
                    <HealthPanel company={c.id} may={may} />
                  )}
                  {!!links.data?.assets.length && (
                    <Panel title="Servers">
                      <ul className="bz-parts">
                        {links.data.assets.slice(0, 5).map((a) => (
                          <li key={a.id}>
                            <a href={assetHash(a.id)}>{a.name}</a>
                            <HealthBadge state={a.health} />
                          </li>
                        ))}
                      </ul>
                      {links.data.assets.length > 5 && (
                        <button
                          type="button"
                          className="text-button"
                          onClick={() => at.set({ tab: "servers" })}
                        >
                          Show All {links.data.assets.length}
                        </button>
                      )}
                    </Panel>
                  )}
                  {me?.work && <FollowUpPanel company={c} me={me} />}
                  <DealPanel company={c} me={me} />
                  {!!me?.contracts && <ContractPanel company={c.id} />}
                  {!!me?.money && (
                    <InvoicePanel company={c} may={me.money === "manage"} />
                  )}
                  <BillingPanel company={c} input={inputOf(c)} may={may} />
                  <Panel title="Details">
                    <Facts
                      items={[
                        [
                          "Website",
                          c.website && (
                            <a
                              href={c.website}
                              target="_blank"
                              rel="noreferrer"
                            >
                              {c.website.replace(/^https?:\/\//, "")}
                            </a>
                          ),
                        ],
                        [
                          "Email",
                          c.email && (
                            <a href={"mailto:" + c.email}>{c.email}</a>
                          ),
                        ],
                        [
                          "Phone",
                          c.phone && <a href={telHref(c.phone)}>{c.phone}</a>,
                        ],
                        [
                          "Address",
                          (c.address || c.city || c.country) && (
                            <span className="bz-notes">
                              {[
                                c.address,
                                [c.city, c.country].filter(Boolean).join(", "),
                              ]
                                .filter(Boolean)
                                .join("\n")}
                            </span>
                          ),
                        ],
                        ["Since", day(c.since)],
                        [
                          "In Work",
                          me?.work
                            ? c.orgId
                              ? "Its members share requests"
                              : "No organisation"
                            : undefined,
                        ],
                        ...ownFacts(own, c.fields, me?.owners ?? []),
                        ["Changed", <Ago key="at" at={c.updatedAt} />],
                      ]}
                    />
                  </Panel>
                </div>
              </div>
            )}
          </Tabs>
        )}
      </ListState>
      {editing && c && (
        <CompanyDialog
          title={"Edit " + c.name}
          start={inputOf(c)}
          org={!!c.orgId && me?.work}
          me={
            // Someone who has left still looks after it until it changes.
            me && c.ownerId && !me.owners.some((o) => o.id === c.ownerId)
              ? {
                  ...me,
                  owners: [
                    ...me.owners,
                    { id: c.ownerId, name: c.owner, account: "" },
                  ],
                }
              : me
          }
          save={(v) => api("/business/companies/" + id, "PUT", v)}
          onClose={() => setEditing(false)}
        />
      )}
      {asking === "call" && c && (
        <ActivityDialog
          company={c}
          activity={null}
          kind="call"
          onClose={() => setAsking("")}
        />
      )}
      {asking === "follow-up" && c && (
        <FollowUpDialog company={c} me={me} onClose={() => setAsking("")} />
      )}
      {asking === "playbook" && c && (
        <StartPlaybook
          company={c}
          onDone={setNotice}
          onClose={() => setAsking("")}
        />
      )}
      {asking === "request" && c && (
        <RaiseForCompany company={c} onClose={() => setAsking("")} />
      )}
      {asking === "link" && c && (
        <LinkDialog
          company={c}
          linked={links.data?.assets ?? []}
          onClose={() => setAsking("")}
        />
      )}
      {contact && c && (
        <ContactDialog
          company={c}
          owners={me?.owners ?? []}
          contact={contact === "new" ? null : contact}
          onClose={() => setContact(null)}
        />
      )}
    </>
  );
}

function ContactDialog({
  company,
  contact: k,
  owners,
  onClose,
}: {
  company: Company;
  owners: Owner[];
  contact: Contact | null;
  onClose: () => void;
}) {
  const start: ContactInput = k
    ? {
        name: k.name,
        title: k.title,
        email: k.email,
        phone: k.phone,
        main: k.main,
        notes: k.notes,
        fields: k.fields,
        revision: k.revision,
      }
    : newContact;
  const own = useFields("contact");
  return (
    <EditDialog
      title={k ? "Edit " + k.name : "Add Contact"}
      start={start}
      save={(input) => {
        const v = { ...input, fields: sent(own, input.fields) };
        return k
          ? api("/business/contacts/" + k.id, "PUT", v)
          : api(`/business/companies/${company.id}/contacts`, "POST", v);
      }}
      remove={
        k && !k.member
          ? {
              label: "Delete Contact",
              body: k.account
                ? "Their support account stays."
                : "This cannot be undone.",
              run: () => api("/business/contacts/" + k.id, "DELETE"),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          {k?.account && (
            <p className="muted">
              The name and email address come from their support account,{" "}
              {k.account}.
              {k.member &&
                ` They are a member of ${company.name} in Work, so they stay on this list.`}
            </p>
          )}
          {k?.newsAt && (
            <p className="muted">
              Agreed to news by email on {formatDate(k.newsAt)}.
            </p>
          )}
          <Text
            label="Name"
            required
            disabled={!!k?.account}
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
              label="Phone"
              type="tel"
              max={60}
              value={v.phone}
              onChange={(phone) => set({ phone })}
            />
          </div>
          <Text
            label="Email"
            type="email"
            max={254}
            disabled={!!k?.account && !!k.email}
            value={v.email}
            onChange={(email) => set({ email })}
          />
          <label className="check">
            <input
              type="checkbox"
              checked={v.main}
              onChange={(e) => set({ main: e.target.checked })}
            />
            Main contact, the one to ask first
          </label>
          <OwnInputs
            fields={own}
            values={v.fields}
            people={owners}
            onChange={(fields) => set({ fields })}
          />
          <Text
            label="Notes"
            rows={3}
            max={5000}
            value={v.notes}
            onChange={(notes) => set({ notes })}
          />
        </>
      )}
    </EditDialog>
  );
}
