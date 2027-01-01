// Business's Margin (#Business%20margin): what is left of each customer and
// project, and what each cost centre costs (docs/BUSINESS.md, Margin).
import { useState } from "react";
import { Plus, Settings2, X } from "lucide-react";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { ListState } from "../../components/ListState";
import {
  Empty,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { MetricStrip, Status } from "../../components/workspace";
import {
  amount,
  latestRates,
  signed,
  type BillingWay,
  type Centre,
  type CentreList,
  type CompanyMargins,
  type Project,
  type ProjectInput,
  type ProjectList,
  type Rates,
} from "./bookkeeping";
import { MonthPick } from "./Invoices";
import { day, pageHash, type Ref } from "./model";
import { plain } from "./money";
import { CompanyField } from "./moneyparts";
import { EditDialog, NoRight, Text, maxAge, useAddress, useMe } from "./parts";
import { monthName } from "./sales";
import { hoursText, today } from "./staff";
import { sendTo } from "./staffparts";
import "./business.css";

const views = [
  ["", "Customers"],
  ["projects", "Projects"],
  ["centres", "Cost Centres"],
] as const;

export default function BusinessMargin() {
  const me = useMe(),
    at = useAddress("margin"),
    reads = !!me.data?.money,
    may = me.data?.money === "manage",
    view = views.find(([k]) => k === at.get("view"))?.[0] ?? "",
    month = /^\d{4}-(0[1-9]|1[0-2])$/.test(at.get("month"))
      ? at.get("month")
      : today().slice(0, 7),
    [open, setOpen] = useState<"" | "rates" | "centre">("");
  if (me.data && !reads)
    return (
      <>
        <SectionTitle
          helpDoc="business"
          eyebrow="BUSINESS"
          title="Margin"
          description=""
        />
        <NoRight what="Margin" right="Read invoices, margin and budgets" />
      </>
    );
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Margin"
        description={
          view === "projects"
            ? "What each project cost, what it bills, and what is left."
            : view === "centres"
              ? "What each part of the company costs."
              : "What each customer brings and costs, and what is left."
        }
        action={
          may && (
            <div className="bz-actions">
              <button type="button" onClick={() => setOpen("rates")}>
                <Settings2 size={16} aria-hidden="true" />
                Rates
              </button>
              {view === "centres" && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setOpen("centre")}
                >
                  <Plus size={16} aria-hidden="true" />
                  Add Cost Centre
                </button>
              )}
            </div>
          )
        }
      />
      <div className="bz-bar">
        <div className="segmented" role="group" aria-label="View">
          {views.map(([k, label]) => (
            <button
              key={k}
              type="button"
              aria-pressed={view === k}
              onClick={() =>
                at.go({
                  view: k,
                  month: k === "projects" ? "" : at.get("month"),
                })
              }
            >
              {label}
            </button>
          ))}
        </div>
        {view !== "projects" && (
          <MonthPick month={month} onChange={(m) => at.set({ month: m })} />
        )}
      </div>
      {reads &&
        (view === "projects" ? (
          <Projects may={may} />
        ) : view === "centres" ? (
          <Centres
            month={month}
            may={may}
            adding={open === "centre"}
            onAdded={() => setOpen("")}
          />
        ) : (
          <Customers month={month} />
        ))}
      {open === "rates" && <RatesDialog onClose={() => setOpen("")} />}
    </>
  );
}

/** Lacking says what the figures leave out. */
export function Lacking({
  rates = true,
  costs = true,
  missing = [],
}: {
  rates?: boolean;
  costs?: boolean;
  missing?: string[];
}) {
  if (rates && costs && !missing.length) return null;
  return (
    <ul className="muted small bz-notes">
      {!rates && <li>Time costs nothing here until rates are set.</li>}
      {!costs && <li>Server costs are left out: Costs is not in use.</li>}
      {missing.length > 0 && (
        <li>
          Costs in {missing.join(", ")} are left out. Set an exchange rate in
          Costs.
        </li>
      )}
    </ul>
  );
}

function Customers({ month }: { month: string }) {
  const read = useList<CompanyMargins>("/business/margin?month=" + month, {
      maxAge,
      isEmpty: (d) => d.companies.length === 0,
    }),
    d = read.data,
    show = (s: string) => amount(s, d?.currency ?? "USD"),
    some = (s: string) => signed(s) !== 0n && show(s);
  return (
    <ListState
      read={read}
      loading="Adding it up…"
      empty={
        <Empty title="Nothing to Compare">
          No customer had income or costs in {monthName(month)}.
        </Empty>
      }
    >
      {d && (
        <>
          <MetricStrip
            label={monthName(month)}
            items={[
              { label: "Income", value: show(d.income) },
              { label: "Costs", value: show(d.cost) },
              {
                label: "Left",
                value: show(d.left),
                ...(signed(d.left) < 0n
                  ? { level: "critical" as const, note: "Below nothing" }
                  : {}),
              },
              ...(signed(d.unlinked) !== 0n
                ? [
                    {
                      label: "Servers of Nobody",
                      value: show(d.unlinked),
                      detail: "Linked to no customer, and not in the costs",
                    },
                  ]
                : []),
            ]}
          />
          <TableWrap label="Margin by customer" className="bz-table bz-metrics">
            <table>
              <thead>
                <tr>
                  <th scope="col">Customer</th>
                  {[
                    "Income",
                    "Servers",
                    "Services",
                    "Time",
                    "Other",
                    "Left",
                  ].map((h) => (
                    <th key={h} scope="col" className="num">
                      {h}
                    </th>
                  ))}
                  <th scope="col">State</th>
                </tr>
              </thead>
              <tbody>
                {d.companies.map((c) => (
                  <tr key={c.companyId}>
                    <th scope="row">
                      <a href={pageHash("companies", { company: c.companyId })}>
                        {c.company}
                      </a>
                    </th>
                    <td className="num">{show(c.income)}</td>
                    <td className="num">{some(c.servers)}</td>
                    <td className="num">{some(c.services)}</td>
                    <td className="num">
                      {some(c.staff)}
                      {c.minutes > 0 && (
                        <small>{hoursText(c.minutes)} hours</small>
                      )}
                    </td>
                    <td className="num">{some(c.other)}</td>
                    <td className="num">
                      <b>{show(c.left)}</b>
                    </td>
                    <td>
                      <Left left={c.left} percent={c.percent} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          <p className="muted small">
            A yearly price counts for a twelfth each month. A server of several
            customers is shared between them. Services are what the catalogue
            says they cost.
          </p>
          <Lacking rates={d.rates} costs={d.costs} missing={d.missing} />
        </>
      )}
    </ListState>
  );
}

function Left({ left, percent }: { left: string; percent: number | null }) {
  if (signed(left) < 0n) return <Status tone="bad">Loses Money</Status>;
  if (percent === null) return <Status tone="neutral">No Income</Status>;
  return (
    <Status tone={percent < 20 ? "warn" : "good"}>{percent + "% Left"}</Status>
  );
}

const ways: readonly (readonly [BillingWay, string])[] = [
  ["none", "Not Billed"],
  ["hours", "By the Hour"],
  ["fixed", "Fixed Price"],
];

function Projects({ may }: { may: boolean }) {
  const read = useList<ProjectList>("/business/projects", {
      maxAge,
      isEmpty: () => false,
    }),
    [open, setOpen] = useState<{ of: Ref & Partial<Project> } | null>(null),
    d = read.data,
    show = (s: string) => amount(s, d?.currency ?? "USD");
  return (
    <>
      <ListState read={read} loading="Adding up projects…" empty={null}>
        {d && (
          <>
            {d.projects.length ? (
              <TableWrap label="Margin by project" className="bz-table">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Project</th>
                      <th scope="col">Billed</th>
                      {["Bills", "Time", "Purchases and Expenses", "Left"].map(
                        (h) => (
                          <th key={h} scope="col" className="num">
                            {h}
                          </th>
                        ),
                      )}
                      <th scope="col">State</th>
                    </tr>
                  </thead>
                  <tbody>
                    {d.projects.map((p) => (
                      <tr key={p.id}>
                        <th scope="row">
                          {may ? (
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => setOpen({ of: p })}
                            >
                              {p.name}
                            </button>
                          ) : (
                            p.name
                          )}
                          <small>
                            {[p.company, p.done && "Done"]
                              .filter(Boolean)
                              .join(", ")}
                          </small>
                        </th>
                        <td>
                          {ways.find(([k]) => k === p.billing)?.[1]}
                          {p.billing === "fixed" && p.billOn && (
                            <small>On {day(p.billOn)}</small>
                          )}
                        </td>
                        <td className="num">
                          {p.billing !== "none" && show(p.bills)}
                        </td>
                        <td className="num">
                          {show(p.time)}
                          {p.minutes > 0 && (
                            <small>{hoursText(p.minutes)} hours</small>
                          )}
                        </td>
                        <td className="num">{show(p.purchases)}</td>
                        <td className="num">
                          <b>{show(p.left)}</b>
                        </td>
                        <td>
                          {p.billing === "none" ? (
                            <Status tone="neutral">Costs Only</Status>
                          ) : (
                            <Left left={p.left} percent={p.percent} />
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            ) : (
              <Empty title="No Projects Yet">
                Projects with a customer, hours or purchases show here.
              </Empty>
            )}
            {may && d.others.length > 0 && (
              <div className="bz-metrics bz-more">
                <Field label="Add a Project From Work">
                  <Choice
                    value=""
                    placeholder="Choose a project"
                    options={d.others.map((p) => ({
                      value: p.id,
                      label: p.name,
                    }))}
                    onChange={(id) => {
                      const p = d.others.find((x) => x.id === id);
                      if (p) setOpen({ of: p });
                    }}
                  />
                </Field>
              </div>
            )}
            <p className="muted small">
              Hours are the ones logged in Work. Purchases count when they are
              ordered, and expenses once they are approved.
            </p>
            <Lacking rates={d.rates} />
          </>
        )}
      </ListState>
      {open && d && (
        <ProjectDialog
          project={open.of}
          currency={d.currency}
          onClose={() => setOpen(null)}
        />
      )}
    </>
  );
}

function ProjectDialog({
  project: p,
  currency,
  onClose,
}: {
  project: Ref & Partial<Project>;
  currency: string;
  onClose: () => void;
}) {
  return (
    <EditDialog<ProjectInput>
      title={p.name}
      start={{
        companyId: p.companyId ?? "",
        billing: p.billing ?? "none",
        price: p.price ? plain(p.price) : "",
        billOn: p.billOn ?? "",
        done: p.done ?? false,
        revision: p.revision ?? 0,
      }}
      save={(v) =>
        sendTo(
          "projects/" + encodeURIComponent(p.id),
          v.billing === "fixed" ? v : { ...v, price: "0", billOn: "" },
          "PUT",
        )
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <CompanyField
            label="Customer"
            none="Nobody, it is our own"
            value={v.companyId}
            keep={{ id: p.companyId ?? "", name: p.company ?? "" }}
            onChange={(companyId) =>
              set(companyId ? { companyId } : { companyId, billing: "none" })
            }
          />
          <Field
            label="Billed"
            hint={v.companyId ? undefined : "Choose a customer to bill it."}
          >
            <select
              value={v.billing}
              disabled={!v.companyId}
              onChange={(e) => set({ billing: e.target.value as BillingWay })}
            >
              {ways.map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
          {v.billing === "hours" && (
            <p className="muted small">
              Its hours go on the invoice of the month they were logged in, at
              the price of whoever did the work.
            </p>
          )}
          {v.billing === "fixed" && (
            <div className="form-grid">
              <Text
                label={"Price in " + currency}
                required
                max={12}
                hint="Before tax."
                value={v.price}
                onChange={(price) => set({ price })}
              />
              <Text
                label="Bill It On"
                type="date"
                hint="It goes on that month’s invoice."
                value={v.billOn}
                onChange={(billOn) => set({ billOn })}
              />
            </div>
          )}
          <label className="check">
            <input
              type="checkbox"
              checked={v.done}
              onChange={(e) => set({ done: e.target.checked })}
            />
            This project is done
          </label>
        </>
      )}
    </EditDialog>
  );
}

function Centres({
  month,
  may,
  adding,
  onAdded,
}: {
  month: string;
  may: boolean;
  adding: boolean;
  onAdded: () => void;
}) {
  const read = useList<CentreList>("/business/centres?month=" + month, {
      maxAge,
      isEmpty: () => false,
    }),
    [open, setOpen] = useState<Centre | null>(null),
    d = read.data,
    show = (s: string) => amount(s, d?.currency ?? "USD");
  return (
    <>
      <ListState read={read} loading="Adding up cost centres…" empty={null}>
        {d && (
          <>
            {d.centres.some((c) => c.id) ? (
              <TableWrap label="Cost centres" className="bz-table">
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Cost Centre</th>
                      <th scope="col">Answers for It</th>
                      {["People", "Staff Cost", "Other Cost", "Total"].map(
                        (h) => (
                          <th key={h} scope="col" className="num">
                            {h}
                          </th>
                        ),
                      )}
                    </tr>
                  </thead>
                  <tbody>
                    {d.centres.map((c) => (
                      <tr key={c.id}>
                        <th scope="row">
                          {!c.id ? (
                            "No Cost Centre"
                          ) : may ? (
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => setOpen(c)}
                            >
                              {c.name}
                            </button>
                          ) : (
                            c.name
                          )}
                          {c.number && <small>{c.number}</small>}
                        </th>
                        <td>{c.person}</td>
                        <td className="num">{c.id && c.people}</td>
                        <td className="num">{show(c.staff)}</td>
                        <td className="num">{show(c.other)}</td>
                        <td className="num">
                          <b>{show(c.total)}</b>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            ) : (
              <Empty title="No Cost Centres Yet">
                A cost centre is a part of the company with its own costs, such
                as hosting or support.
              </Empty>
            )}
            <p className="muted small">
              Someone can count for several cost centres, by share. A purchase
              or an expense without one counts for the cost centre of whoever
              asked.
            </p>
            <Lacking rates={d.rates} missing={d.missing} />
          </>
        )}
      </ListState>
      {d && (open || adding) && (
        <CentreDialog
          centre={open ?? undefined}
          list={d}
          onClose={() => {
            setOpen(null);
            onAdded();
          }}
        />
      )}
    </>
  );
}

/** WhoChoice picks a team or a person who is not on a list yet. */
function WhoChoice({
  label,
  teams,
  people,
  has,
  onChoose,
}: {
  label: string;
  teams: string[];
  people: Ref[];
  has: { team: string; personId: string }[];
  onChoose: (w: { team: string; personId: string }) => void;
}) {
  return (
    <Field label={label}>
      <Choice
        value=""
        placeholder="Choose a team or a person"
        options={[
          ...teams
            .filter((t) => !has.some((h) => h.team === t))
            .map((t) => ({ value: "team/" + t, label: t, detail: "Team" })),
          ...people
            .filter((p) => !has.some((h) => h.personId === p.id))
            .map((p) => ({ value: "person/" + p.id, label: p.name })),
        ]}
        onChange={(v) => {
          const i = v.indexOf("/"),
            id = v.slice(i + 1);
          if (id)
            onChoose(
              v.startsWith("team/")
                ? { team: id, personId: "" }
                : { team: "", personId: id },
            );
        }}
      />
    </Field>
  );
}

const whoName = (w: { team: string; personId: string }, people: Ref[]) =>
  w.personId
    ? (people.find((p) => p.id === w.personId)?.name ?? "Someone who left")
    : w.team || "Everyone Else";

function CentreDialog({
  centre: c,
  list,
  onClose,
}: {
  centre?: Centre;
  list: CentreList;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={c ? "Cost Centre" : "Add Cost Centre"}
      start={{
        name: c?.name ?? "",
        number: c?.number ?? "",
        personId: c?.personId ?? "",
        shares: c?.shares ?? [],
        revision: c?.revision ?? 0,
      }}
      save={(v) =>
        c ? sendTo("centres/" + c.id, v, "PUT") : sendTo("centres", v)
      }
      remove={
        c && {
          label: "Remove Cost Centre",
          body: "What counted for it then counts for no cost centre.",
          run: () => sendTo("centres/" + c.id, undefined, "DELETE"),
        }
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <div className="form-grid">
            <Text
              label="Name"
              required
              value={v.name}
              onChange={(name) => set({ name })}
            />
            <Text
              label="Number"
              max={40}
              hint="The one your accounting uses."
              value={v.number}
              onChange={(number) => set({ number })}
            />
          </div>
          <RefField
            label="Answers for It"
            none="Nobody"
            list={list.people}
            keep={{ id: c?.personId ?? "", name: c?.person ?? "" }}
            value={v.personId}
            onChange={(personId) => set({ personId })}
          />
          <fieldset className="bz-steps">
            <legend>Who Counts for It</legend>
            {v.shares.map((s, i) => {
              const name = s.person || whoName(s, list.people);
              return (
                <div key={s.team + "/" + s.personId}>
                  <span className="bz-who">{name}</span>
                  <label>
                    Share, %
                    <input
                      type="number"
                      aria-label={"Share of " + name}
                      required
                      min={1}
                      max={100}
                      value={s.percent || ""}
                      onChange={(e) =>
                        set({
                          shares: v.shares.map((x, at) =>
                            at === i
                              ? { ...x, percent: Number(e.target.value) }
                              : x,
                          ),
                        })
                      }
                    />
                  </label>
                  <button
                    type="button"
                    className="icon"
                    aria-label={"Remove " + name}
                    title="Remove"
                    onClick={() =>
                      set({ shares: v.shares.filter((_, at) => at !== i) })
                    }
                  >
                    <X size={16} aria-hidden="true" />
                  </button>
                </div>
              );
            })}
            <WhoChoice
              label="Add Team or Person"
              teams={list.teams}
              people={list.people}
              has={v.shares}
              onChoose={(w) =>
                set({
                  shares: [
                    ...v.shares,
                    {
                      ...w,
                      person: w.personId ? whoName(w, list.people) : "",
                      percent: 100,
                    },
                  ],
                })
              }
            />
          </fieldset>
          <p className="muted small">
            A person&rsquo;s own share wins over the one of their team. A server
            counts for the cost centre its inventory names, by name or number.
          </p>
        </>
      )}
    </EditDialog>
  );
}

/** RefField picks one of a list, and keeps one that left it. */
export function RefField({
  label,
  none,
  list,
  keep,
  value,
  required,
  hint,
  onChange,
}: {
  label: string;
  none: string;
  list: Ref[];
  keep?: Ref;
  value: string;
  required?: boolean;
  hint?: string;
  onChange: (id: string) => void;
}) {
  return (
    <Field label={label} required={required} hint={hint}>
      <Choice
        value={value}
        options={[
          { value: "", label: none },
          ...(keep?.id && !list.some((x) => x.id === keep.id) ? [keep] : [])
            .concat(list)
            .map((x) => ({ value: x.id, label: x.name })),
        ]}
        onChange={onChange}
      />
    </Field>
  );
}

function RatesDialog({ onClose }: { onClose: () => void }) {
  const read = useList<Rates>("/business/rates", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    d = read.data;
  if (!d)
    return (
      <Modal title="Rates" onClose={onClose} medium>
        <ListState read={read} loading="Loading rates…" empty={null}>
          {null}
        </ListState>
      </Modal>
    );
  const had = latestRates(d.rates),
    everyone = { team: "", personId: "" },
    start = had.map((r) => ({
      ...r,
      cost: plain(r.cost),
      price: plain(r.price),
    }));
  if (!start.some((r) => !r.team && !r.personId))
    start.unshift({ ...everyone, cost: "", price: "", from: "" });
  start.sort((a, b) => rank(a) - rank(b));
  return (
    <EditDialog
      title="Rates"
      saveLabel="Save Rates"
      start={{ rates: start, from: d.rates.length ? today() : "" }}
      save={(v) =>
        sendTo(
          "rates",
          {
            from: v.from,
            // Only what changed starts anew; the others go on.
            rates: v.rates
              .filter((r) => {
                const old = start.find((x) => same(x, r));
                return (
                  (r.cost !== "" || r.price !== "") &&
                  (!old || old.cost !== r.cost || old.price !== r.price)
                );
              })
              .map((r) => ({
                ...r,
                cost: r.cost || "0",
                price: r.price || "0",
                from: v.from,
              })),
          },
          "PUT",
        )
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <fieldset className="bz-steps">
            <legend>An Hour of Work, in {d.currency}</legend>
            {v.rates.map((r, i) => {
              const name = whoName(r, d.people),
                put = (change: Partial<typeof r>) =>
                  set({
                    rates: v.rates.map((x, at) =>
                      at === i ? { ...x, ...change } : x,
                    ),
                  }),
                fresh = !start.some((x) => same(x, r));
              return (
                <div key={r.team + "/" + r.personId}>
                  <span className="bz-who">
                    {name}
                    {r.from > today() && <small>From {day(r.from)}</small>}
                  </span>
                  <label>
                    Costs
                    <input
                      inputMode="decimal"
                      aria-label={"Cost of " + name}
                      maxLength={12}
                      value={r.cost}
                      onChange={(e) => put({ cost: e.target.value })}
                    />
                  </label>
                  <label>
                    Billed at
                    <input
                      inputMode="decimal"
                      aria-label={"Price of " + name}
                      maxLength={12}
                      value={r.price}
                      onChange={(e) => put({ price: e.target.value })}
                    />
                  </label>
                  {fresh && (
                    <button
                      type="button"
                      className="icon"
                      aria-label={"Remove " + name}
                      title="Remove"
                      onClick={() =>
                        set({ rates: v.rates.filter((_, at) => at !== i) })
                      }
                    >
                      <X size={16} aria-hidden="true" />
                    </button>
                  )}
                </div>
              );
            })}
            <WhoChoice
              label="Add Team or Person"
              teams={d.teams}
              people={d.people}
              has={v.rates}
              onChoose={(w) =>
                set({
                  rates: [...v.rates, { ...w, cost: "", price: "", from: "" }],
                })
              }
            />
          </fieldset>
          <Text
            label="Used From"
            type="date"
            hint="Hours before this day keep the old rates. Empty is always."
            value={v.from}
            onChange={(from) => set({ from })}
          />
          <p className="muted small">
            A person&rsquo;s rate wins over their team&rsquo;s. Rates never come
            from anyone&rsquo;s pay.
          </p>
        </>
      )}
    </EditDialog>
  );
}

type Who = { team: string; personId: string };
const same = (a: Who, b: Who) => a.team === b.team && a.personId === b.personId;
const rank = (r: Who) => (r.personId ? 2 : r.team ? 1 : 0);
