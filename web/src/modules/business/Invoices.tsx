// Business's Invoices (#Business%20invoices): a month's drafts, what was sent,
// and who owes what (docs/BUSINESS.md, Invoices).
import { useState } from "react";
import {
  BellRing,
  ChevronLeft,
  ChevronRight,
  Download,
  Plus,
  RefreshCw,
  Send,
  Settings2,
  X,
} from "lucide-react";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, Modal, SectionTitle, TableWrap } from "../../components/ui";
import { Facts, MetricStrip, Panel, Status } from "../../components/workspace";
import { AccountingDialog, RemindersDialog, useBooks } from "./Accounting";
import {
  ages,
  amount,
  debts,
  draftState,
  exactly,
  linesTotal,
  monthAfter,
  paidState,
  providerName,
  sendable,
  signed,
  type Invoice,
  type InvoiceLine,
  type InvoiceList,
  type Reminder,
} from "./bookkeeping";
import { CopyLine } from "./Leads";
import { day, money, pageHash } from "./model";
import { plain } from "./money";
import {
  EditDialog,
  NoRight,
  Text,
  maxAge,
  saveFile,
  useAddress,
  useMe,
} from "./parts";
import { monthName } from "./sales";
import { hoursText, today } from "./staff";
import { sendTo, useAct, type Act } from "./staffparts";
import "./business.css";

const views = [
  ["", "Drafts"],
  ["sent", "Sent"],
  ["owed", "Who Owes What"],
] as const;

type Open =
  | { what: "accounting" | "reminders" }
  | { what: "draft" | "remind" | "paid" | "page"; of: Invoice };

export default function BusinessInvoices() {
  const me = useMe(),
    at = useAddress("invoices"),
    reads = !!me.data?.money,
    may = me.data?.money === "manage",
    view = views.find(([k]) => k === at.get("view"))?.[0] ?? "",
    month = /^\d{4}-(0[1-9]|1[0-2])$/.test(at.get("month"))
      ? at.get("month")
      : today().slice(0, 7),
    read = useList<InvoiceList>(
      reads
        ? view === ""
          ? "/business/invoices/drafts?month=" + month
          : "/business/invoices" + (view === "owed" ? "?open=true" : "")
        : null,
      { maxAge, isEmpty: (d) => d.invoices.length === 0 },
    ),
    act = useAct(),
    // Coming back from the accounting system opens its settings.
    [open, setOpen] = useState<Open | null>(
      at.get("accounting") ? { what: "accounting" } : null,
    ),
    d = read.data,
    linked = !!d && d.provider !== "file",
    close = () => {
      setOpen(null);
      if (at.get("accounting")) at.set({ accounting: "" });
    };
  if (me.data && !reads)
    return (
      <>
        <SectionTitle
          helpDoc="business"
          eyebrow="BUSINESS"
          title="Invoices"
          description=""
        />
        <NoRight what="Invoices" right="Read invoices, margin and budgets" />
      </>
    );
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Invoices"
        description={
          view === ""
            ? "Worked out from contracts, hours, projects and expenses."
            : linked
              ? `Numbers, dates and payments come from ${providerName(d.provider)}.${d.readAt ? ` Read ${formatDateTime(d.readAt)}.` : ""}`
              : "What went out, and what was paid."
        }
        action={
          may && (
            <div className="bz-actions">
              <button
                type="button"
                onClick={() => setOpen({ what: "accounting" })}
              >
                <Settings2 size={16} aria-hidden="true" />
                Accounting
              </button>
              {view !== "" && linked && (
                <button
                  type="button"
                  disabled={act.busy}
                  onClick={() =>
                    void act.run(
                      () => sendTo("invoices/read"),
                      "Payments were read.",
                    )
                  }
                >
                  <RefreshCw size={16} aria-hidden="true" />
                  Read Again
                </button>
              )}
            </div>
          )
        }
      />
      {act.says}
      {d?.state === "signin" && linked && (
        <div className="notice" role="status">
          {providerName(d.provider)} asks for a new sign-in. Until then nothing
          is sent, and payments are not read.{" "}
          {may && (
            <button
              type="button"
              className="text-button"
              onClick={() => setOpen({ what: "accounting" })}
            >
              Sign In Again
            </button>
          )}
        </div>
      )}
      {d?.state === "connected" && d.message && linked && (
        <div className="notice" role="status">
          {d.message}
        </div>
      )}
      <div className="bz-bar">
        <div className="segmented" role="group" aria-label="View">
          {views.map(([k, label]) => (
            <button
              key={k}
              type="button"
              aria-pressed={view === k}
              onClick={() => at.go({ view: k })}
            >
              {label}
            </button>
          ))}
        </div>
        {view === "" && (
          <MonthPick month={month} onChange={(m) => at.set({ month: m })} />
        )}
      </div>
      {view === "" ? (
        <Drafts
          read={read}
          month={month}
          may={may}
          act={act}
          onOpen={(of) => setOpen({ what: "draft", of })}
        />
      ) : view === "sent" ? (
        <Sent read={read} may={may} act={act} onOpen={setOpen} />
      ) : (
        <Owed read={read} may={may} onOpen={setOpen} />
      )}
      {open?.what === "accounting" && <AccountingDialog onClose={close} />}
      {open?.what === "reminders" && <RemindersDialog onClose={close} />}
      {open?.what === "draft" && d && (
        <DraftDialog invoice={open.of} list={d} may={may} onClose={close} />
      )}
      {open?.what === "remind" && d && (
        <RemindDialog
          invoice={open.of}
          currency={d.currency}
          mail={d.mail}
          onClose={close}
        />
      )}
      {open?.what === "paid" && d && (
        <PaidDialog invoice={open.of} currency={d.currency} onClose={close} />
      )}
      {open?.what === "page" && (
        <PageDialog
          company={{ id: open.of.companyId, name: open.of.company }}
          onClose={close}
        />
      )}
    </>
  );
}

/** MonthPick goes a month back or on. */
export function MonthPick({
  month,
  onChange,
}: {
  month: string;
  onChange: (month: string) => void;
}) {
  return (
    <div className="bz-month">
      <button
        type="button"
        className="icon"
        aria-label="Month Before"
        title="Month Before"
        onClick={() => onChange(monthAfter(month, -1))}
      >
        <ChevronLeft size={16} aria-hidden="true" />
      </button>
      <b aria-live="polite">{monthName(month)}</b>
      <button
        type="button"
        className="icon"
        aria-label="Month After"
        title="Month After"
        onClick={() => onChange(monthAfter(month, 1))}
      >
        <ChevronRight size={16} aria-hidden="true" />
      </button>
    </div>
  );
}

type Read = ReturnType<typeof useList<InvoiceList>>;

function Drafts({
  read,
  month,
  may,
  act,
  onOpen,
}: {
  read: Read;
  month: string;
  may: boolean;
  act: Act;
  onOpen: (x: Invoice) => void;
}) {
  const d = read.data,
    // Chosen by what was read: a draft that changed has to be chosen again.
    [out, setOut] = useState<Record<string, boolean>>({}),
    key = (x: Invoice) => `${x.month}/${x.companyId}/${x.digest}`,
    // One that needs a look waits until someone chooses it.
    chosen = (x: Invoice) => sendable(x) && (out[key(x)] ?? x.check === ""),
    list = (d?.invoices ?? []).filter(chosen),
    linked = !!d && d.provider !== "file",
    count = (n: number) => `${n} ${n === 1 ? "Invoice" : "Invoices"}`,
    total = (l: Invoice[]) =>
      money(
        l.reduce((n, x) => n + signed(x.total), 0n),
        d?.currency ?? "USD",
      ),
    left = (d?.invoices ?? []).filter(
      (x) => x.state === "draft" || x.state === "failed",
    ),
    sent = (d?.invoices ?? []).filter((x) => x.state === "sent");
  const send = async () => {
    if (!d || !list.length) return;
    if (
      !(await confirmAction({
        title: linked
          ? `Send ${count(list.length)} to ${providerName(d.provider)}?`
          : `Approve ${count(list.length)}?`,
        body: linked
          ? `They come to ${total(list)} before tax. They arrive as drafts, and customers get them when you send them from there.`
          : `They come to ${total(list)} before tax. Their lines stay as they are now, and you can download them. Nothing is sent to customers.`,
        confirmLabel: linked ? "Send" : "Approve",
      }))
    )
      return;
    void act.run(
      async () => {
        const failed: Invoice[] = [];
        for (let i = 0; i < list.length; i += 20) {
          const r = await sendTo<{ invoices: Invoice[] }>("invoices/send", {
            month,
            invoices: list
              .slice(i, i + 20)
              .map((x) => ({ companyId: x.companyId, digest: x.digest })),
          });
          failed.push(...r.invoices.filter((x) => x.state === "failed"));
        }
        if (failed.length)
          throw new Error(
            `${count(failed.length)} did not go out: ` +
              failed.map((x) => `${x.company} (${x.message})`).join("; "),
          );
      },
      `${count(list.length)} ${linked ? "went to " + providerName(d.provider) : "approved"}.`,
    );
  };
  return (
    <ListState
      read={read}
      loading="Working out invoices…"
      empty={
        <Empty title="Nothing to Bill">
          No contract runs in {monthName(month)}, and nothing else is to be
          billed.
        </Empty>
      }
    >
      {d && (
        <>
          <MetricStrip
            label="Drafts"
            items={[
              {
                label: "To Go Out",
                value: total(left),
                detail: count(left.length) + ", before tax",
              },
              {
                label: linked ? "Sent" : "Approved",
                value: total(sent),
                detail: count(sent.length),
              },
            ]}
          />
          <TableWrap label="Invoice drafts" className="bz-table bz-metrics">
            <table>
              <thead>
                <tr>
                  {may && (
                    <th scope="col" className="bz-tick">
                      <span className="sr-only">Choose</span>
                    </th>
                  )}
                  <th scope="col">Customer</th>
                  <th scope="col" className="num">
                    Services
                  </th>
                  <th scope="col" className="num">
                    Extra
                  </th>
                  <th scope="col" className="num">
                    Total, Before Tax
                  </th>
                  <th scope="col">State</th>
                </tr>
              </thead>
              <tbody>
                {d.invoices.map((x) => {
                  const [tone, words] = draftState(x);
                  return (
                    <tr key={x.companyId + x.id}>
                      {may && (
                        <td className="bz-tick">
                          {sendable(x) && (
                            <input
                              type="checkbox"
                              aria-label={"Choose " + x.company}
                              checked={chosen(x)}
                              onChange={(e) =>
                                setOut({ ...out, [key(x)]: e.target.checked })
                              }
                            />
                          )}
                        </td>
                      )}
                      <th scope="row">
                        <button
                          type="button"
                          className="text-button"
                          onClick={() => onOpen(x)}
                        >
                          {x.company}
                        </button>
                        {(x.included > 0 || x.used > 0) && (
                          <small>
                            {hoursText(x.used)}
                            {x.included > 0 &&
                              ` of ${hoursText(x.included)}`}{" "}
                            hours used
                          </small>
                        )}
                      </th>
                      <td className="num">{amount(x.services, d.currency)}</td>
                      <td className="num">
                        {signed(x.extra) !== 0n && amount(x.extra, d.currency)}
                      </td>
                      <td className="num">
                        <b>{amount(x.total, d.currency)}</b>
                      </td>
                      <td>
                        <Status tone={tone}>{words}</Status>
                        {x.state === "failed" && <small>{x.message}</small>}
                        {x.state === "sent" && x.number && (
                          <small>{x.number}</small>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
          <div className="form-actions">
            {!linked && sent.length > 0 && (
              <button
                type="button"
                disabled={act.busy}
                onClick={() =>
                  void act.run(() =>
                    saveFile("/business/invoices.csv?month=" + month),
                  )
                }
              >
                <Download size={16} aria-hidden="true" />
                Download as CSV
              </button>
            )}
            {may && (
              <button
                type="button"
                className="primary"
                disabled={act.busy || !list.length}
                onClick={() => void send()}
              >
                <Send size={16} aria-hidden="true" />
                {linked
                  ? `Send ${count(list.length)}`
                  : `Approve ${count(list.length)}`}
              </button>
            )}
          </div>
        </>
      )}
    </ListState>
  );
}

function DraftDialog({
  invoice: x,
  list,
  may,
  onClose,
}: {
  invoice: Invoice;
  list: InvoiceList;
  may: boolean;
  onClose: () => void;
}) {
  const currency = list.currency,
    [tone, words] = draftState(x),
    fixed = !may || (x.state !== "draft" && x.state !== "skipped");
  if (fixed)
    return (
      <Modal title={x.company} onClose={onClose} medium>
        <p>
          <Status tone={tone}>{words}</Status>
        </p>
        {x.message && <p>{x.message}</p>}
        <Lines lines={x.lines} currency={currency} total={x.total} />
        <Facts
          items={[
            ["Month", monthName(x.month)],
            [x.taxName || "Tax", plain(x.tax) + "%"],
            ["With Tax", amount(x.withTax, currency)],
            ["Order Number", x.orderNumber || undefined],
            ["Invoice", x.number || undefined],
          ]}
        />
        {may && x.state === "failed" && <Reset invoice={x} onClose={onClose} />}
      </Modal>
    );
  return (
    <EditDialog
      title={x.company}
      start={{
        lines: x.lines.map((l) => ({
          ...l,
          quantity: plain(l.quantity),
          price: plain(l.price),
        })),
        orderNumber: x.orderNumber,
        skip: x.state === "skipped",
      }}
      save={(v) =>
        sendTo(
          "invoices/drafts",
          {
            companyId: x.companyId,
            month: x.month,
            ...v,
            revision: x.revision,
          },
          "PUT",
        )
      }
      remove={
        x.id
          ? {
              label: "Work It Out Again",
              body: "Your changes are forgotten, and the draft follows contracts, hours and expenses again.",
              run: () => sendTo("invoices/" + x.id, undefined, "DELETE"),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => {
        const put = (i: number, change: Partial<InvoiceLine>) =>
          set({
            lines: v.lines.map((l, at) => (at === i ? { ...l, ...change } : l)),
          });
        return (
          <>
            <p className="muted">
              {monthName(x.month)}.{" "}
              {x.id
                ? "Someone changed this draft, so it no longer follows contracts and hours."
                : "It follows contracts, hours and expenses until you change it."}
            </p>
            <div className="bz-lines bz-bill-lines">
              {v.lines.map((l, i) => {
                const name = l.name || "line " + (i + 1);
                return (
                  <div key={i} role="group" aria-label={name}>
                    <label className="bz-line-name">
                      Text
                      <input
                        aria-label={`Text of line ${i + 1}`}
                        required
                        maxLength={300}
                        value={l.name}
                        onChange={(e) => put(i, { name: e.target.value })}
                      />
                    </label>
                    <label>
                      Quantity
                      <input
                        inputMode="decimal"
                        aria-label={"Quantity of " + name}
                        required
                        maxLength={9}
                        value={l.quantity}
                        onChange={(e) => put(i, { quantity: e.target.value })}
                      />
                    </label>
                    <label>
                      Price
                      <input
                        inputMode="decimal"
                        aria-label={"Price of " + name}
                        required
                        maxLength={13}
                        value={l.price}
                        onChange={(e) => put(i, { price: e.target.value })}
                      />
                    </label>
                    <b>{amount(exactly(linesTotal([l])), currency)}</b>
                    <button
                      type="button"
                      className="icon"
                      aria-label={"Remove " + name}
                      title="Remove"
                      onClick={() =>
                        set({ lines: v.lines.filter((_, at) => at !== i) })
                      }
                    >
                      <X size={16} aria-hidden="true" />
                    </button>
                  </div>
                );
              })}
              <div className="bz-line-add">
                <button
                  type="button"
                  onClick={() =>
                    set({
                      lines: [
                        ...v.lines,
                        {
                          kind: "other",
                          name: "",
                          quantity: "1",
                          price: "",
                          amount: "",
                        },
                      ],
                    })
                  }
                >
                  <Plus size={16} aria-hidden="true" />
                  Add Line
                </button>
              </div>
            </div>
            <p>
              <b>{money(linesTotal(v.lines), currency)}</b> before tax.
              {x.taxName && ` ${x.taxName} of ${plain(x.tax)}% comes on top.`}
            </p>
            <Text
              label="The Customer’s Order Number"
              max={60}
              hint={
                x.check === "order"
                  ? "This customer needs one on every invoice."
                  : undefined
              }
              value={v.orderNumber}
              onChange={(orderNumber) => set({ orderNumber })}
            />
            <label className="check">
              <input
                type="checkbox"
                checked={v.skip}
                onChange={(e) => set({ skip: e.target.checked })}
              />
              Bill nothing this month
            </label>
          </>
        );
      }}
    </EditDialog>
  );
}

/** Reset lets an invoice go that the accounting system did not take. */
function Reset({
  invoice: x,
  onClose,
}: {
  invoice: Invoice;
  onClose: () => void;
}) {
  const act = useAct();
  return (
    <>
      {act.says}
      <p className="muted small">
        Put right what is wrong and send it again, or work it out again to
        change it.
      </p>
      <div className="form-actions">
        <button
          type="button"
          disabled={act.busy}
          onClick={() =>
            void act.run(async () => {
              await sendTo("invoices/" + x.id, undefined, "DELETE");
              onClose();
            })
          }
        >
          Work It Out Again
        </button>
      </div>
    </>
  );
}

function Lines({
  lines,
  currency,
  total,
}: {
  lines: InvoiceLine[];
  currency: string;
  total: string;
}) {
  return (
    <TableWrap label="Lines" className="bz-table bz-sold">
      <table>
        <thead>
          <tr>
            <th scope="col">Line</th>
            <th scope="col" className="num">
              Quantity
            </th>
            <th scope="col" className="num">
              Price
            </th>
            <th scope="col" className="num">
              Amount
            </th>
          </tr>
        </thead>
        <tbody>
          {lines.map((l, i) => (
            <tr key={i}>
              <th scope="row">{l.name}</th>
              <td className="num">{plain(l.quantity)}</td>
              <td className="num">{amount(l.price, currency)}</td>
              <td className="num">{amount(l.amount, currency)}</td>
            </tr>
          ))}
        </tbody>
        <tfoot>
          <tr>
            <th scope="row" colSpan={3}>
              Total, Before Tax
            </th>
            <td className="num">{amount(total, currency)}</td>
          </tr>
        </tfoot>
      </table>
    </TableWrap>
  );
}

function Sent({
  read,
  may,
  act,
  onOpen,
}: {
  read: Read;
  may: boolean;
  act: Act;
  onOpen: (o: Open) => void;
}) {
  const d = read.data;
  return (
    <ListState
      read={read}
      loading="Loading invoices…"
      empty={
        <Empty title="Nothing Sent Yet">
          Invoices show here once you send a month’s drafts.
        </Empty>
      }
    >
      {d && (
        <TableWrap label="Sent invoices" className="bz-table">
          <table>
            <thead>
              <tr>
                <th scope="col">Invoice</th>
                <th scope="col">Customer</th>
                <th scope="col">Pay By</th>
                <th scope="col" className="num">
                  Total
                </th>
                <th scope="col" className="num">
                  Left to Pay
                </th>
                <th scope="col">State</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {d.invoices.map((x) => {
                const [tone, words] = paidState(x),
                  open = x.state === "sent" && signed(x.open) > 0n,
                  hand = x.provider === "file" && x.state === "sent";
                return (
                  <tr key={x.id}>
                    <th scope="row">
                      {x.url ? (
                        <a href={x.url} target="_blank" rel="noreferrer">
                          {x.number || monthName(x.month)}
                        </a>
                      ) : (
                        x.number || monthName(x.month)
                      )}
                      <small>
                        {x.number && monthName(x.month) + ". "}
                        Sent {day(x.billedOn)}
                      </small>
                    </th>
                    <td>
                      <a href={pageHash("companies", { company: x.companyId })}>
                        {x.company}
                      </a>
                    </td>
                    <td>{day(x.payBy)}</td>
                    <td className="num">{amount(x.amount, d.currency)}</td>
                    <td className="num">
                      {open && amount(x.open, d.currency)}
                    </td>
                    <td>
                      <Status tone={tone}>{words}</Status>
                      {x.paidOn && <small>{day(x.paidOn)}</small>}
                      {x.message && <small>{x.message}</small>}
                    </td>
                    <td>
                      {may && (
                        <div className="bz-actions bz-line">
                          {open && x.late > 0 && (
                            <button
                              type="button"
                              aria-label={"Remind " + x.company}
                              onClick={() => onOpen({ what: "remind", of: x })}
                            >
                              Remind
                            </button>
                          )}
                          <RowMenu
                            label={`${x.company}, ${x.number || monthName(x.month)}`}
                            actions={[
                              ...(hand
                                ? [
                                    {
                                      label: "Note a Payment",
                                      onSelect: () =>
                                        onOpen({ what: "paid", of: x }),
                                    },
                                  ]
                                : []),
                              {
                                label: "Private Page",
                                onSelect: () => onOpen({ what: "page", of: x }),
                              },
                              ...(hand && x.open === x.amount
                                ? [
                                    {
                                      label: "Take It Back",
                                      danger: true,
                                      onSelect: async () => {
                                        if (
                                          await confirmAction({
                                            title: "Take This Invoice Back?",
                                            body: "Its month is drafted again. Tell the customer if they have it already.",
                                            confirmLabel: "Take It Back",
                                            danger: true,
                                          })
                                        )
                                          void act.run(() =>
                                            sendTo(
                                              "invoices/" + x.id,
                                              undefined,
                                              "DELETE",
                                            ),
                                          );
                                      },
                                    },
                                  ]
                                : []),
                            ]}
                          />
                        </div>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
    </ListState>
  );
}

function Owed({
  read,
  may,
  onOpen,
}: {
  read: Read;
  may: boolean;
  onOpen: (o: Open) => void;
}) {
  const d = read.data,
    books = useBooks(may),
    s = books.data?.settings,
    list = debts(d?.invoices ?? []);
  return (
    <>
      <ListState
        read={read}
        loading="Loading what is open…"
        empty={
          <Empty title="Nobody Owes Anything">
            Every invoice that was sent is paid.
          </Empty>
        }
      >
        {d && (
          <>
            <MetricStrip
              label="Open by how late it is"
              items={ages.map(([label], i) => {
                const n = list.reduce((sum, x) => sum + x.by[i], 0n);
                return {
                  label,
                  value: money(n, d.currency),
                  ...(i > 1 && n > 0n
                    ? {
                        level: (i > 2 ? "critical" : "warning") as
                          "critical" | "warning",
                        note: "Late",
                      }
                    : {}),
                };
              })}
            />
            <TableWrap label="Who owes what" className="bz-table bz-metrics">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Customer</th>
                    {ages.map(([label]) => (
                      <th key={label} scope="col" className="num">
                        {label}
                      </th>
                    ))}
                    <th scope="col" className="num">
                      Total
                    </th>
                    {may && (
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    )}
                  </tr>
                </thead>
                <tbody>
                  {list.map((x) => (
                    <tr key={x.companyId}>
                      <th scope="row">
                        <a
                          href={pageHash("companies", { company: x.companyId })}
                        >
                          {x.company}
                        </a>
                        <small>
                          {x.invoices
                            .map((i) => i.number || monthName(i.month))
                            .join(", ")}
                          {x.worst.remindedOn &&
                            `. Reminded ${day(x.worst.remindedOn)}`}
                        </small>
                      </th>
                      {x.by.map((n, i) => (
                        <td key={i} className="num">
                          {n > 0n && money(n, d.currency)}
                        </td>
                      ))}
                      <td className="num">
                        <b>{money(x.sum, d.currency)}</b>
                      </td>
                      {may && (
                        <td>
                          <div className="bz-actions bz-line">
                            {x.worst.late > 0 && (
                              <button
                                type="button"
                                aria-label={"Remind " + x.company}
                                onClick={() =>
                                  onOpen({ what: "remind", of: x.worst })
                                }
                              >
                                Remind
                              </button>
                            )}
                            <RowMenu
                              label={x.company}
                              actions={[
                                {
                                  label: "Private Page",
                                  onSelect: () =>
                                    onOpen({ what: "page", of: x.worst }),
                                },
                              ]}
                            />
                          </div>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          </>
        )}
      </ListState>
      {may && s && (
        <div className="bz-metrics">
          <Panel
            title="Reminders"
            action={
              <button
                type="button"
                onClick={() => onOpen({ what: "reminders" })}
              >
                <BellRing size={16} aria-hidden="true" />
                Change Reminders
              </button>
            }
          >
            <p>
              {s.remind && s.reminders.length
                ? `They go out by themselves ${listed(s.reminders.map((r) => r.days))} days after the date to pay, on working days.`
                : "They are off. You can still remind a customer by hand."}
            </p>
          </Panel>
        </div>
      )}
    </>
  );
}

const listed = (n: number[]) =>
  n.length < 2 ? String(n[0]) : n.slice(0, -1).join(", ") + " and " + n.at(-1);

function RemindDialog({
  invoice: x,
  currency,
  mail,
  onClose,
}: {
  invoice: Invoice;
  currency: string;
  mail: boolean;
  onClose: () => void;
}) {
  const read = useList<Reminder>(`/business/invoices/${x.id}/reminder`, {
    maxAge: 0,
    isEmpty: () => false,
  });
  if (!read.data)
    return (
      <Modal title={"Remind " + x.company} onClose={onClose} medium>
        <ListState read={read} loading="Writing the reminder…" empty={null}>
          {null}
        </ListState>
      </Modal>
    );
  return (
    <EditDialog<Reminder>
      title={"Remind " + x.company}
      saveLabel="Send Reminder"
      start={read.data}
      save={(v) => sendTo(`invoices/${x.id}/reminder`, v)}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <div className="bz-facts">
            <Facts
              items={[
                ["Invoice", x.number || monthName(x.month)],
                ["Left to Pay", amount(x.open, currency)],
                ["Late", x.late + (x.late === 1 ? " day" : " days")],
                [
                  "Reminded Before",
                  x.reminders
                    ? `${x.reminders} times, last on ${day(x.remindedOn)}`
                    : "No",
                ],
              ]}
            />
          </div>
          {!mail && (
            <p>
              <Status tone="warn">Email Is Not Set Up</Status> An administrator
              sets it up in Settings.
            </p>
          )}
          <Text
            label="Email Address"
            type="email"
            required
            max={254}
            value={v.to}
            onChange={(to) => set({ to })}
          />
          <Text
            label="Subject"
            required
            max={200}
            value={v.subject}
            onChange={(subject) => set({ subject })}
          />
          <Text
            label="Message"
            required
            rows={8}
            max={4000}
            hint="The link to their private page is added, if they have one."
            value={v.body}
            onChange={(body) => set({ body })}
          />
        </>
      )}
    </EditDialog>
  );
}

function PaidDialog({
  invoice: x,
  currency,
  onClose,
}: {
  invoice: Invoice;
  currency: string;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={"Note a Payment, " + x.company}
      start={{
        number: x.number,
        payBy: x.payBy,
        amount: plain(x.amount),
        open: "0",
        paidOn: x.paidOn || today(),
        revision: x.revision,
      }}
      save={(v) => sendTo(`invoices/${x.id}/paid`, v, "PUT")}
      onClose={onClose}
    >
      {(v, set) => (
        <div className="form-grid">
          <Text
            label="Invoice Number"
            max={60}
            hint="The one your accounting gave it."
            value={v.number}
            onChange={(number) => set({ number })}
          />
          <Text
            label="Pay By"
            type="date"
            required
            value={v.payBy}
            onChange={(payBy) => set({ payBy })}
          />
          <Text
            label={"Total in " + currency}
            required
            max={12}
            hint="With tax."
            value={v.amount}
            onChange={(amount) => set({ amount })}
          />
          <Text
            label={"Left to Pay in " + currency}
            required
            max={12}
            hint="0 when all of it was paid."
            value={v.open}
            onChange={(open) => set({ open })}
          />
          {signed(v.open) === 0n && (
            <Text
              label="Paid On"
              type="date"
              required
              value={v.paidOn}
              onChange={(paidOn) => set({ paidOn })}
            />
          )}
        </div>
      )}
    </EditDialog>
  );
}

/** PageDialog makes and ends a customer's private page of invoices. */
export function PageDialog({
  company: c,
  onClose,
}: {
  company: { id: string; name: string };
  onClose: () => void;
}) {
  const path = `companies/${c.id}/invoice-page`,
    read = useList<{ url: string; openedAt: string | null }>(
      "/business/" + path,
      { maxAge: 0, isEmpty: () => false },
    ),
    act = useAct(),
    d = read.data;
  return (
    <Modal title={"Private Page of " + c.name} onClose={onClose} medium>
      <p>
        It shows this customer what they have to pay and what they paid. It
        needs no account: whoever has the link can open it.
      </p>
      {act.says}
      <ListState read={read} loading="Loading the page…" empty={null}>
        {d && (
          <>
            {d.url && (
              <>
                <CopyLine label="Link" value={d.url} />
                <p className="muted small">
                  {d.openedAt
                    ? `First opened ${formatDateTime(d.openedAt)}.`
                    : "Nobody opened it yet."}{" "}
                  Reminders carry the link.
                </p>
              </>
            )}
            <div className="form-actions">
              {d.url && (
                <button
                  type="button"
                  className="danger"
                  disabled={act.busy}
                  onClick={async () => {
                    if (
                      await confirmAction({
                        title: "End This Page?",
                        body: "The link stops working at once.",
                        confirmLabel: "End Page",
                        danger: true,
                      })
                    )
                      void act.run(async () => {
                        await sendTo(path, undefined, "DELETE");
                        await read.reload();
                      });
                  }}
                >
                  End Page
                </button>
              )}
              <button
                type="button"
                className={d.url ? "" : "primary"}
                disabled={act.busy}
                onClick={async () => {
                  if (
                    !d.url ||
                    (await confirmAction({
                      title: "Make a New Link?",
                      body: "The link they have stops working.",
                      confirmLabel: "Make New Link",
                    }))
                  )
                    void act.run(async () => {
                      await sendTo(path);
                      await read.reload();
                    });
                }}
              >
                {d.url ? "New Link" : "Make the Page"}
              </button>
            </div>
          </>
        )}
      </ListState>
    </Modal>
  );
}

/** InvoicePanel is what a customer was sent, on their page. */
export function InvoicePanel({
  company: c,
  may,
}: {
  company: { id: string; name: string };
  may: boolean;
}) {
  const read = useList<InvoiceList>("/business/invoices?company=" + c.id, {
      maxAge,
      isEmpty: (d) => d.invoices.length === 0,
    }),
    [page, setPage] = useState(false),
    d = read.data;
  return (
    <Panel
      title="Invoices"
      action={
        may ? (
          <button type="button" onClick={() => setPage(true)}>
            Private Page
          </button>
        ) : undefined
      }
    >
      <ListState
        read={read}
        loading="Loading invoices…"
        empty={<p className="muted">No invoice was sent yet.</p>}
      >
        {d && (
          <>
            <ul className="bz-parts">
              {d.invoices.slice(0, 5).map((x) => {
                const [tone, words] = paidState(x);
                return (
                  <li key={x.id}>
                    <span>{x.number || monthName(x.month)}</span>
                    <Status tone={tone}>{words}</Status>
                    <small>
                      {amount(x.amount, d.currency)}, pay by {day(x.payBy)}
                    </small>
                  </li>
                );
              })}
            </ul>
            <p>
              <a href={pageHash("invoices", { view: "sent" })}>All Invoices</a>
            </p>
          </>
        )}
      </ListState>
      {page && <PageDialog company={c} onClose={() => setPage(false)} />}
    </Panel>
  );
}
