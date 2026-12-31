// Business's Contracts (#Business%20contracts): what each customer pays for,
// and until when (docs/BUSINESS.md).
import { useState } from "react";
import { FilePenLine, Plus, Trash2, Upload } from "lucide-react";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import {
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../components/workspace";
import { HealthBadge } from "../inventory/shared";
import { assetHash } from "../inventory/types";
import { day, money, pageHash, type Overview } from "./model";
import {
  cash,
  contractState,
  cost,
  plain,
  untilText,
  type Contract,
  type ContractInput,
  type ContractPage,
  type SoldLine,
} from "./money";
import {
  CompanyField,
  FileField,
  FileList,
  LinesEditor,
  fileInput,
  useServices,
} from "./moneyparts";
import { EditDialog, NoRight, Text, maxAge, useAddress, useMe } from "./parts";
import { Hidden, useLinks } from "./Related";
import { newQuote } from "./Quotes";
import { hoursText, today } from "./staff";
import { Check, sendTo, useAct } from "./staffparts";
import { SoldTable } from "./SoldTable";
import "./business.css";

type ContractList = { contracts: Contract[]; currency: string };
export const useContracts = (query = "", on = true) =>
  useList<ContractList>(on ? "/business/contracts" + query : null, {
    maxAge,
    isEmpty: (d) => d.contracts.length === 0,
  });

export const inputOf = (c: Contract): ContractInput => ({
  companyId: c.companyId,
  name: c.name,
  startsOn: c.startsOn,
  endsOn: c.endsOn,
  lines: c.lines.map(short),
  discount: plain(c.discount),
  hours: c.hours,
  uptime: c.uptime,
  replyUrgent: c.replyUrgent,
  replyNormal: c.replyNormal,
  covered: c.covered,
  notes: c.notes,
  revision: c.revision,
});
/** short writes a line's numbers the way people do. */
export const short = (l: SoldLine): SoldLine => ({
  ...l,
  quantity: plain(l.quantity),
  price: plain(l.price),
  cost: plain(l.cost),
});

export default function BusinessContracts() {
  const me = useMe(),
    at = useAddress("contracts"),
    id = at.get("contract");
  if (me.data?.contracts === "")
    return (
      <>
        <Head />
        <NoRight what="Contracts" right="Read contracts and quotes" />
      </>
    );
  return id && me.data ? (
    <OneContract key={id} id={id} me={me.data} at={at} />
  ) : (
    <List me={me.data} at={at} />
  );
}

const Head = ({ action }: { action?: React.ReactNode }) => (
  <SectionTitle
    helpDoc="business"
    eyebrow="BUSINESS"
    title="Contracts"
    description="What each customer pays for, and until when."
    action={action}
  />
);

type Address = ReturnType<typeof useAddress>;

function List({ me, at }: { me?: Overview; at: Address }) {
  const may = me?.contracts === "manage",
    ended = at.get("ended") === "yes",
    search = at.get("q").toLowerCase(),
    read = useContracts(ended ? "?ended=true" : "", !!me),
    [adding, setAdding] = useState(false),
    d = read.data,
    all = d?.contracts ?? [],
    due = all.filter((c) => c.state === "renewal"),
    live = all.filter((c) => c.state === "active" || c.state === "renewal"),
    list = all.filter((c) =>
      (c.name + "\n" + c.company).toLowerCase().includes(search),
    ),
    now = today();
  return (
    <>
      <Head
        action={
          may && (
            <button
              type="button"
              className="primary"
              onClick={() => setAdding(true)}
            >
              <Plus size={16} aria-hidden="true" />
              Add Contract
            </button>
          )
        }
      />
      {d && all.length > 0 && (
        <MetricStrip
          label="Contracts"
          items={[
            { label: "Running", value: live.length },
            {
              label: "Each Month",
              value: money(
                live.reduce((n, c) => n + cash(c.monthly), 0n),
                d.currency,
              ),
              detail: "Before tax",
            },
            {
              label: "Renewal Due",
              value: due.length,
              ...(due.length && {
                level: "warning" as const,
                note: "Within 60 days",
              }),
            },
          ]}
        />
      )}
      <div className="bz-bar bz-metrics">
        <input
          type="search"
          aria-label="Search contracts"
          placeholder="Search customer or contract"
          value={at.get("q")}
          onChange={(e) => at.set({ q: e.target.value })}
        />
        <Check
          label="Ended"
          checked={ended}
          onChange={(on) => at.set({ ended: on ? "yes" : "" })}
        />
      </div>
      <ListState
        read={read}
        loading="Loading contracts…"
        empty={
          <Empty
            title="No Contracts Yet"
            action={
              may && (
                <button
                  type="button"
                  onClick={() => (location.hash = pageHash("quotes"))}
                >
                  Go to Quotes
                </button>
              )
            }
          >
            A quote that a customer accepts makes one by itself. You can also
            add those you already have.
          </Empty>
        }
      >
        {list.length === 0 ? (
          <Empty title="No Matches">Nothing fits what you wrote.</Empty>
        ) : (
          <TableWrap label="Contracts" className="bz-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">Contract</th>
                  <th scope="col">Ends</th>
                  <th scope="col">Hours This Month</th>
                  <th scope="col" className="num">
                    A Month
                  </th>
                  <th scope="col">State</th>
                </tr>
              </thead>
              <tbody>
                {list.map((c) => {
                  const [tone, words] = contractState(c);
                  return (
                    <tr key={c.id}>
                      <th scope="row">
                        <a href={pageHash("contracts", { contract: c.id })}>
                          {c.company}
                        </a>
                        <small>{c.name}</small>
                      </th>
                      <td>
                        {c.endsOn ? (
                          <>
                            {day(c.endsOn)}
                            <small>{untilText(c.endsOn, now)}</small>
                          </>
                        ) : (
                          "Until Ended"
                        )}
                      </td>
                      <td>
                        <Hours of={c} />
                      </td>
                      <td className="num">{cost(c.monthly, d!.currency)}</td>
                      <td>
                        <Status tone={tone}>{words}</Status>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
      </ListState>
      {adding && (
        <ContractDialog
          onSaved={(c) => at.go({ contract: c.id })}
          onClose={() => setAdding(false)}
        />
      )}
    </>
  );
}

const overHours = (c: Contract) =>
  Math.max(0, (c.usedMinutes ?? 0) - c.hours * 60);

function Hours({ of: c }: { of: Contract }) {
  if (c.usedMinutes === null) return <>{c.hours || "—"}</>;
  if (!c.hours) return <>{hoursText(c.usedMinutes)} h</>;
  const over = overHours(c);
  return (
    <>
      {hoursText(c.usedMinutes)} of {c.hours} h
      {over > 0 && (
        <small>
          <Status tone="warn">{hoursText(over)} h over</Status>
        </small>
      )}
    </>
  );
}

function OneContract({
  id,
  me,
  at,
}: {
  id: string;
  me: Overview;
  at: Address;
}) {
  const read = useList<ContractPage>("/business/contracts/" + id, {
      maxAge,
      isEmpty: () => false,
    }),
    act = useAct(),
    c = read.data,
    may = me.contracts === "manage",
    tab = at.get("tab") || "terms",
    [open, setOpen] = useState<"edit" | "cover" | "file" | "">(""),
    now = today(),
    state = c && contractState(c);
  return (
    <>
      <ResourceHeader
        crumbs={[
          { label: "Business" },
          { label: "Contracts", onClick: () => at.go({}) },
          { label: c?.company ?? "Contract" },
        ]}
        title={c?.company ?? "Contract"}
        kind={c?.name}
        meta={
          c && (
            <span className="bz-meta">
              <span>
                {c.endsOn
                  ? `From ${day(c.startsOn)} until ${day(c.endsOn)}`
                  : `Since ${day(c.startsOn)}, until someone ends it`}
              </span>
              {state && <Status tone={state[0]}>{state[1]}</Status>}
            </span>
          )
        }
        actions={
          c && (
            <>
              {me.customers && (
                <button
                  type="button"
                  onClick={() =>
                    (location.hash = pageHash("companies", {
                      company: c.companyId,
                    }))
                  }
                >
                  Open Customer
                </button>
              )}
              {may && (
                <>
                  <button type="button" onClick={() => setOpen("edit")}>
                    Edit
                  </button>
                  {!c.next && c.endsOn && (
                    <button
                      type="button"
                      className="primary"
                      disabled={act.busy}
                      onClick={() =>
                        void act.run(() =>
                          newQuote({
                            companyId: c.companyId,
                            name: "Renewal of " + c.name,
                            renewsId: c.id,
                            lines: c.lines,
                            discount: c.discount,
                            hours: c.hours,
                            months: 12,
                            startsOn: dayAfter(c.endsOn),
                          }),
                        )
                      }
                    >
                      <FilePenLine size={16} aria-hidden="true" />
                      Quote the Renewal
                    </button>
                  )}
                  <RowMenu
                    label={"More actions for " + c.name}
                    actions={[
                      {
                        label: "Delete",
                        icon: Trash2,
                        danger: true,
                        disabled: !!c.quoteId,
                        reason:
                          "A customer accepted it. Set its last day instead.",
                        showReason: true,
                        onSelect: async () => {
                          if (
                            await confirmAction({
                              title: "Delete " + c.name + "?",
                              body: "Its files are deleted with it. This cannot be undone.",
                              confirmLabel: "Delete Contract",
                              danger: true,
                            })
                          )
                            void act.run(async () => {
                              await sendTo(
                                "contracts/" + id,
                                undefined,
                                "DELETE",
                              );
                              at.go({});
                            });
                        },
                      },
                    ]}
                  />
                </>
              )}
            </>
          )
        }
      />
      {act.says}
      <ListState read={read} loading="Loading the contract…" empty={null}>
        {c && (
          <>
            <MetricStrip
              label="This contract"
              items={[
                {
                  label: "A Month",
                  value: cost(c.monthly, c.currency),
                  detail: "Before tax",
                },
                {
                  label: "Ends",
                  value: c.endsOn ? untilText(c.endsOn, now) : "Open",
                  ...(c.next
                    ? { detail: "Renewed" }
                    : c.state === "renewal" && {
                        level: "warning" as const,
                        note: "Renewal due",
                      }),
                },
                {
                  label: "Hours This Month",
                  value:
                    c.usedMinutes === null
                      ? "Unknown"
                      : hoursText(c.usedMinutes) + " h",
                  detail: c.hours
                    ? `Of ${c.hours} h included`
                    : "None included",
                  ...(c.hours > 0 &&
                    overHours(c) > 0 && {
                      level: "warning" as const,
                      note: hoursText(overHours(c)) + " h over",
                    }),
                },
                ...(c.sums.margin
                  ? [
                      {
                        label: "Margin",
                        value: Math.round(Number(c.sums.margin)) + "%",
                        detail: "Services only",
                      },
                    ]
                  : []),
              ]}
            />
            <div className="bz-metrics">
              <Tabs
                label="About this contract"
                active={tab}
                onChange={(t) => at.set({ tab: t === "terms" ? "" : t })}
                tabs={[
                  { id: "terms", label: "What They Pay For" },
                  { id: "cover", label: "Covered Servers" },
                  { id: "levels", label: "Service Levels" },
                  { id: "files", label: "Documents", badge: c.files.length },
                ]}
              >
                {tab === "cover" ? (
                  me.customers ? (
                    <Covered
                      of={c}
                      onEdit={may ? () => setOpen("cover") : undefined}
                    />
                  ) : (
                    <NoRight what="Their Servers" right="Read customers" />
                  )
                ) : tab === "levels" ? (
                  <Levels of={c} />
                ) : tab === "files" ? (
                  <Panel
                    title="Documents"
                    action={
                      may && (
                        <button type="button" onClick={() => setOpen("file")}>
                          <Upload size={16} aria-hidden="true" />
                          Add File
                        </button>
                      )
                    }
                  >
                    <FileList files={c.files} may={may} act={act} />
                    {c.quoteId && (
                      <p className="muted small">
                        It comes from{" "}
                        <a href={pageHash("quotes", { quote: c.quoteId })}>
                          quote {c.quote}
                        </a>
                        .
                      </p>
                    )}
                  </Panel>
                ) : (
                  <div className="bz-stack">
                    <SoldTable
                      label="What they pay for"
                      lines={c.lines}
                      discount={c.discount}
                      sums={c.sums}
                      currency={c.currency}
                    />
                    {(c.notes || c.renewsId || c.next) && (
                      <Panel title="Notes">
                        {c.notes && <p className="bz-notes">{c.notes}</p>}
                        {c.renewsId && (
                          <p>
                            It renews{" "}
                            <a
                              href={pageHash("contracts", {
                                contract: c.renewsId,
                              })}
                            >
                              the contract before it
                            </a>
                            .
                          </p>
                        )}
                        {c.next && (
                          <p>
                            <a
                              href={pageHash("contracts", { contract: c.next })}
                            >
                              The next contract
                            </a>{" "}
                            follows it.
                          </p>
                        )}
                      </Panel>
                    )}
                  </div>
                )}
              </Tabs>
            </div>
          </>
        )}
      </ListState>
      {c && open === "edit" && (
        <ContractDialog contract={c} onClose={() => setOpen("")} />
      )}
      {c && open === "cover" && (
        <CoverDialog of={c} onClose={() => setOpen("")} />
      )}
      {c && open === "file" && (
        <EditDialog
          title="Add File"
          saveLabel="Add File"
          start={{ file: null as File | null }}
          save={async (v) => {
            const file = await fileInput(v.file);
            if (!file) throw new Error("Choose a file.");
            return sendTo(`contracts/${id}/files`, file);
          }}
          onClose={() => setOpen("")}
        >
          {(_, set) => (
            <FileField
              label="File"
              required
              hint="At most 10 MB."
              onChange={(file) => set({ file })}
            />
          )}
        </EditDialog>
      )}
    </>
  );
}

const dayAfter = (d: string) => {
  const at = new Date(d + "T00:00:00Z");
  at.setUTCDate(at.getUTCDate() + 1);
  return at.toISOString().slice(0, 10);
};

function Covered({ of: c, onEdit }: { of: ContractPage; onEdit?: () => void }) {
  const links = useLinks(c.companyId),
    all = links.data?.assets ?? [],
    paid = cash(c.paid),
    n = BigInt(c.covered.length) * 100n,
    left = all.filter((a) => !c.covered.includes(a.id));
  return (
    <Panel
      title={`${c.covered.length} Covered, ${plain(c.paid)} Paid For`}
      meta={
        n > paid ? (
          <Status tone="warn">More Covered Than Paid For</Status>
        ) : left.length ? (
          <Status tone="warn">{left.length} Not Covered</Status>
        ) : c.covered.length ? (
          <Status tone="good">All Covered</Status>
        ) : undefined
      }
      action={
        onEdit && (
          <button type="button" onClick={onEdit}>
            Choose Servers
          </button>
        )
      }
      flush={all.length > 0}
    >
      <ListState
        read={links}
        loading="Loading servers…"
        empty={
          <p className="muted">
            No servers are linked to {c.company}. Link them on its page.
          </p>
        }
      >
        {all.length > 0 && (
          <TableWrap label="Servers" className="bz-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">Server</th>
                  <th scope="col">Health</th>
                  <th scope="col">Contract</th>
                </tr>
              </thead>
              <tbody>
                {[...left, ...all.filter((a) => !left.includes(a))].map((a) => (
                  <tr key={a.id}>
                    <th scope="row">
                      <a href={assetHash(a.id)}>{a.name}</a>
                      {a.location && <small>{a.location}</small>}
                    </th>
                    <td>
                      <HealthBadge state={a.health} />
                    </td>
                    <td>
                      {left.includes(a) ? (
                        <Status tone="warn">Not Covered</Status>
                      ) : (
                        <Status tone="good">Covered</Status>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
        <Hidden n={links.data?.hidden ?? 0} />
      </ListState>
    </Panel>
  );
}

function CoverDialog({
  of: c,
  onClose,
}: {
  of: ContractPage;
  onClose: () => void;
}) {
  const links = useLinks(c.companyId),
    all = links.data?.assets ?? [];
  return (
    <EditDialog
      title="Covered Servers"
      start={{ covered: c.covered }}
      save={(v) =>
        sendTo(
          "contracts/" + c.id,
          { ...inputOf(c), covered: v.covered },
          "PUT",
        )
      }
      onClose={onClose}
    >
      {(v, set) => (
        <div className="bz-share" role="group" aria-label="Servers">
          {all.length === 0 && (
            <p className="muted">
              No servers are linked to {c.company}. Link them on its page.
            </p>
          )}
          {all.map((a) => (
            <Check
              key={a.id}
              label={a.name}
              detail={a.location}
              checked={v.covered.includes(a.id)}
              onChange={(on) =>
                set({
                  covered: on
                    ? [...v.covered, a.id]
                    : v.covered.filter((x) => x !== a.id),
                })
              }
            />
          ))}
        </div>
      )}
    </EditDialog>
  );
}

function Levels({ of: c }: { of: ContractPage }) {
  const kept = Number(c.measured) >= Number(c.uptime),
    replies = c.met + c.missed;
  return (
    <Panel title="Service Levels">
      <Facts
        items={[
          ["Uptime Promised", c.uptime ? c.uptime + "%" : "Nothing"],
          [
            "Uptime, 30 Days",
            c.measured ? (
              c.uptime ? (
                <Status tone={kept ? "good" : "bad"}>
                  {plain(c.measured)}%
                </Status>
              ) : (
                plain(c.measured) + "%"
              )
            ) : (
              "Not measured"
            ),
          ],
          ["First Reply, Urgent", c.replyUrgent || "Nothing promised"],
          ["First Reply, Normal", c.replyNormal || "Nothing promised"],
          [
            "Goals Met, 30 Days",
            replies ? `${c.met} of ${replies}` : "No requests with a goal",
          ],
          ["Hours Included", c.hours ? c.hours + " a month" : "None"],
        ]}
      />
    </Panel>
  );
}

function ContractDialog({
  contract: c,
  onSaved,
  onClose,
}: {
  contract?: ContractPage;
  onSaved?: (c: ContractPage) => void;
  onClose: () => void;
}) {
  const services = useServices(),
    currency = c?.currency ?? services.data?.currency ?? "",
    start: ContractInput = c
      ? inputOf(c)
      : {
          companyId: "",
          name: "",
          startsOn: today(),
          endsOn: "",
          lines: [],
          discount: "0",
          hours: 0,
          uptime: "",
          replyUrgent: "",
          replyNormal: "",
          covered: [],
          notes: "",
          revision: 0,
        };
  return (
    <EditDialog
      title={c ? "Edit " + c.name : "Add Contract"}
      saveLabel={c ? "Save" : "Add Contract"}
      start={start}
      save={async (v) => {
        const saved = await sendTo<ContractPage>(
          c ? "contracts/" + c.id : "contracts",
          v,
          c ? "PUT" : "POST",
        );
        onSaved?.(saved);
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <CompanyField
            label="Customer"
            required
            value={v.companyId}
            keep={c && { id: c.companyId, name: c.company }}
            onChange={(companyId) => set({ companyId, covered: [] })}
          />
          <Text
            label="Name"
            required
            placeholder="Managed Hosting Agreement"
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <div className="form-grid">
            <Text
              label="First Day"
              type="date"
              required
              value={v.startsOn}
              onChange={(startsOn) => set({ startsOn })}
            />
            <Text
              label="Last Day"
              type="date"
              hint="Empty is until someone ends it."
              value={v.endsOn}
              onChange={(endsOn) => set({ endsOn })}
            />
          </div>
          <h3>What They Pay For</h3>
          <LinesEditor
            lines={v.lines}
            currency={currency}
            onChange={(lines) => set({ lines })}
          />
          <div className="form-grid">
            <Text
              label="Discount, %"
              max={6}
              value={v.discount}
              onChange={(discount) => set({ discount })}
            />
            <Field label="Hours Included a Month">
              <input
                type="number"
                min={0}
                max={10000}
                value={v.hours}
                onChange={(e) => set({ hours: Number(e.target.value) })}
              />
            </Field>
            <Text
              label="Uptime Promised, %"
              max={7}
              placeholder="99.9"
              value={v.uptime}
              onChange={(uptime) => set({ uptime })}
            />
            <Text
              label="First Reply, Urgent"
              max={60}
              placeholder="1 hour"
              value={v.replyUrgent}
              onChange={(replyUrgent) => set({ replyUrgent })}
            />
            <Text
              label="First Reply, Normal"
              max={60}
              placeholder="8 working hours"
              value={v.replyNormal}
              onChange={(replyNormal) => set({ replyNormal })}
            />
          </div>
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

/** ContractPanel is what a company pays for, on its page. */
export function ContractPanel({ company }: { company: string }) {
  const read = useContracts("?company=" + company);
  return (
    <Panel
      title="Contracts"
      action={<a href={pageHash("contracts")}>All Contracts</a>}
    >
      <ListState
        read={read}
        loading="Loading contracts…"
        empty={<p className="muted">No contract that runs.</p>}
      >
        <ul className="bz-parts">
          {read.data?.contracts.map((c) => {
            const [tone, words] = contractState(c);
            return (
              <li key={c.id}>
                <a href={pageHash("contracts", { contract: c.id })}>{c.name}</a>
                <Status tone={tone}>{words}</Status>
                <small>
                  {cost(c.monthly, read.data!.currency)} a month
                  {c.endsOn && ", until " + day(c.endsOn)}
                </small>
              </li>
            );
          })}
        </ul>
      </ListState>
    </Panel>
  );
}
