// Business's Companies (#Business%20companies): everyone you work with, and
// one company with its contacts (docs/BUSINESS.md).
import { useDeferredValue, useState } from "react";
import { Archive, Plus, Trash2, Upload } from "lucide-react";
import { api, message } from "../../lib/api";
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
import { Ago, Facts, Panel, ResourceHeader } from "../../components/workspace";
import ImportDialog from "./ImportDialog";
import {
  day,
  kindName,
  kinds,
  pageHash,
  telHref,
  type Company,
  type CompanyInput,
  type CompanyList,
  type CompanyPage,
  type Contact,
  type ContactInput,
  type ImportKind,
  type Kind,
  type Overview,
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
  revision: 0,
};
const newContact: ContactInput = {
  name: "",
  title: "",
  email: "",
  phone: "",
  main: false,
  notes: "",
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

function List({ me, at }: { me?: Overview; at: Address }) {
  const [adding, setAdding] = useState(false),
    [importing, setImporting] = useState<ImportKind | "">(""),
    [notice, setNotice] = useState(""),
    [limit, setLimit] = useState(step);
  const search = at.get("q"),
    kind = at.get("kind"),
    owner = at.get("owner"),
    archived = at.get("archived") === "true",
    q = useDeferredValue(search);
  const read = useList<CompanyList>(
    "/business/companies?" +
      new URLSearchParams({
        q,
        kind,
        owner,
        archived: String(archived),
        limit: String(limit),
      }),
    { maxAge, keep: "business-companies", isEmpty: (d) => d.total === 0 },
  );
  const list = read.data?.companies ?? [],
    total = read.data?.total ?? 0,
    narrowed = !!(search || kind || owner || archived),
    may = me?.customers === "manage";
  const narrow = (change: Record<string, string>) => {
    setLimit(step);
    at.set(change);
  };
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Companies"
        description="The companies you work with, their contacts and who looks after them."
        action={
          may && (
            <div className="bz-actions">
              <RowMenu
                label="Import companies or contacts"
                actions={[
                  {
                    label: "Import Companies",
                    icon: Upload,
                    onSelect: () => setImporting("companies"),
                  },
                  {
                    label: "Import Contacts",
                    icon: Upload,
                    onSelect: () => setImporting("contacts"),
                  },
                ]}
              />
              <button
                type="button"
                className="primary"
                onClick={() => setAdding(true)}
              >
                <Plus size={16} aria-hidden="true" />
                Add Company
              </button>
            </div>
          )
        }
      />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      <div className="bz-bar">
        <input
          type="search"
          aria-label="Search companies"
          placeholder="Search name, city or contact"
          value={search}
          onChange={(e) => narrow({ q: e.target.value })}
        />
        <select
          aria-label="Kind"
          value={kind}
          onChange={(e) => narrow({ kind: e.target.value })}
        >
          <option value="">All Kinds</option>
          {kinds.map(([k, label]) => (
            <option key={k} value={k}>
              {label}
            </option>
          ))}
        </select>
        {(me?.owners.length ?? 0) > 0 && (
          <div className="bz-owner">
            <Choice
              aria-label="Looked after by"
              value={owner}
              options={[
                { value: "", label: "Looked After by Anyone" },
                ...me!.owners.map((o) => ({ value: o.id, label: o.name })),
              ]}
              onChange={(v) => narrow({ owner: v })}
            />
          </div>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={archived}
            onChange={(e) =>
              narrow({ archived: e.target.checked ? "true" : "" })
            }
          />
          Archived
        </label>
      </div>
      <ListState
        read={read}
        loading="Loading companies…"
        empty={
          narrowed ? (
            <Empty
              title="No Matches"
              action={
                <button
                  type="button"
                  onClick={() =>
                    narrow({ q: "", kind: "", owner: "", archived: "" })
                  }
                >
                  Clear Filters
                </button>
              }
            >
              No company fits what you chose.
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
                <th scope="col">Company</th>
                <th scope="col">Kind</th>
                <th scope="col">City</th>
                <th scope="col">Looked After By</th>
                <th scope="col" className="num">
                  Contacts
                </th>
                <th scope="col">Since</th>
              </tr>
            </thead>
            <tbody>
              {list.map((c) => (
                <tr key={c.id}>
                  <th scope="row">
                    <a href={pageHash("companies", { company: c.id })}>
                      {c.name}
                    </a>
                  </th>
                  <td>{kindName(c.kind)}</td>
                  <td>{c.city || "—"}</td>
                  <td>{c.owner || "Nobody"}</td>
                  <td className="num">{c.contacts}</td>
                  <td>{day(c.since) || "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
        <div className="bz-more">
          <span className="muted small">
            {list.length < total ? `${list.length} of ${total}` : total}{" "}
            {total === 1 ? "company" : "companies"}
          </span>
          {list.length < total && limit < 500 && (
            <button
              type="button"
              onClick={() => setLimit(Math.min(500, limit + step))}
            >
              Show More
            </button>
          )}
        </div>
      </ListState>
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
      {importing && (
        <ImportDialog
          kind={importing}
          onDone={setNotice}
          onClose={() => setImporting("")}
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
  return (
    <EditDialog title={title} start={start} save={save} onClose={onClose}>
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
    may = me?.customers === "manage";
  const [editing, setEditing] = useState(false),
    [contact, setContact] = useState<Contact | "new" | null>(null),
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
              <button
                type="button"
                className="primary"
                onClick={() => setContact("new")}
              >
                <Plus size={16} aria-hidden="true" />
                Add Contact
              </button>
              <RowMenu
                label={"More actions for " + c.name}
                actions={[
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
      <ErrorBox error={error} />
      <ListState read={read} loading="Loading the company…" empty={null}>
        {c && (
          <div className="bz-two">
            <div className="bz-stack">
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
              <Panel title="Notes">
                {c.notes ? (
                  <p className="bz-notes">{c.notes}</p>
                ) : (
                  <p className="muted">No notes yet.</p>
                )}
              </Panel>
            </div>
            <Panel title="Details">
              <Facts
                items={[
                  [
                    "Website",
                    c.website && (
                      <a href={c.website} target="_blank" rel="noreferrer">
                        {c.website.replace(/^https?:\/\//, "")}
                      </a>
                    ),
                  ],
                  [
                    "Email",
                    c.email && <a href={"mailto:" + c.email}>{c.email}</a>,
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
                  ["Changed", <Ago key="at" at={c.updatedAt} />],
                ]}
              />
            </Panel>
          </div>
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
                  owners: [...me.owners, { id: c.ownerId, name: c.owner }],
                }
              : me
          }
          save={(v) => api("/business/companies/" + id, "PUT", v)}
          onClose={() => setEditing(false)}
        />
      )}
      {contact && c && (
        <ContactDialog
          company={c}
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
  onClose,
}: {
  company: Company;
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
        revision: k.revision,
      }
    : newContact;
  return (
    <EditDialog
      title={k ? "Edit " + k.name : "Add Contact"}
      start={start}
      save={(v) =>
        k
          ? api("/business/contacts/" + k.id, "PUT", v)
          : api(`/business/companies/${company.id}/contacts`, "POST", v)
      }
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
