// Business's Expenses (#Business%20expenses): claims with their receipts,
// the answer, and what is still to be paid (docs/BUSINESS.md).
import { useState } from "react";
import { Check as Tick, Download, Receipt, Settings2 } from "lucide-react";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import { MetricStrip, Status } from "../../components/workspace";
import { day, money } from "./model";
import {
  cash,
  cost,
  expenseStates,
  overLimit,
  plain,
  type Expense,
  type ExpenseList,
} from "./money";
import {
  CompanyField,
  FileField,
  PurposeFields,
  fileInput,
} from "./moneyparts";
import { EditDialog, Text, maxAge, saveFile, useAddress, useMe } from "./parts";
import { SpendingDialog } from "./Purchasing";
import { today } from "./staff";
import { sendTo, useAct } from "./staffparts";
import "./business.css";

type Open = "add" | "rules" | "pay" | { edit: Expense } | { decline: Expense };

const shows: Record<string, (e: Expense) => boolean> = {
  "": () => true,
  answer: (e) => e.canAnswer,
  pay: (e) => e.state === "approved",
  mine: (e) => e.mine,
};

export default function BusinessExpenses() {
  const me = useMe(),
    at = useAddress("expenses"),
    may = me.data?.purchasing === "manage",
    allowed = !!me.data?.purchasing || !!me.data?.self,
    read = useList<ExpenseList>(allowed ? "/business/expenses" : null, {
      maxAge,
      isEmpty: (d) => d.expenses.length === 0,
    }),
    act = useAct(),
    [open, setOpen] = useState<Open | null>(null),
    show = at.get("show") in shows ? at.get("show") : "",
    d = read.data,
    all = d?.expenses ?? [],
    waiting = all.filter((e) => e.state === "asked"),
    named = at.get("expense"),
    list = all.filter(shows[show]).filter((e) => !named || e.id === named);
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Expenses"
        description="What people paid for work, and get back."
        action={
          allowed && (
            <div className="bz-actions">
              {may && (
                <>
                  <button type="button" onClick={() => setOpen("rules")}>
                    <Settings2 size={16} aria-hidden="true" />
                    Spending Rules
                  </button>
                  {!!d && cash(d.toPay) > 0n && (
                    <>
                      <button
                        type="button"
                        disabled={act.busy}
                        onClick={() =>
                          void act.run(() => saveFile("/business/expenses.csv"))
                        }
                      >
                        <Download size={16} aria-hidden="true" />
                        Download for Payroll
                      </button>
                      <button type="button" onClick={() => setOpen("pay")}>
                        Mark as Paid
                      </button>
                    </>
                  )}
                </>
              )}
              {d?.claims && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setOpen("add")}
                >
                  <Receipt size={16} aria-hidden="true" />
                  Claim an Expense
                </button>
              )}
            </div>
          )
        }
      />
      {act.says}
      {me.data && !allowed ? (
        <Empty title="Your Account Is Not in the Directory">
          Ask someone who manages people to add it. Then you can claim expenses
          here.
        </Empty>
      ) : (
        <ListState
          read={read}
          loading="Loading expenses…"
          empty={
            <Empty
              title="No Expenses Yet"
              action={
                d?.claims && (
                  <button type="button" onClick={() => setOpen("add")}>
                    Claim an Expense
                  </button>
                )
              }
            >
              Claim what you paid yourself, with its receipt.
            </Empty>
          }
        >
          {d && (
            <>
              <MetricStrip
                label="Expenses"
                items={[
                  {
                    label: "Waiting",
                    value: waiting.length,
                    detail: cost(sum(waiting), d.currency),
                  },
                  {
                    label: "To Be Paid",
                    value: cost(d.toPay, d.currency),
                  },
                ]}
              />
              <div className="bz-bar bz-metrics">
                <select
                  aria-label="Show"
                  value={show}
                  onChange={(e) =>
                    at.set({ show: e.target.value, expense: "" })
                  }
                >
                  <option value="">All Expenses</option>
                  <option value="answer">Wait for Your Answer</option>
                  <option value="pay">To Be Paid</option>
                  <option value="mine">Your Own</option>
                </select>
                {named && (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => at.set({ expense: "" })}
                  >
                    Show All
                  </button>
                )}
              </div>
              {list.length === 0 ? (
                <Empty title="No Matches">Nothing fits what you chose.</Empty>
              ) : (
                <TableWrap label="Expenses" className="bz-table">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Expense</th>
                        <th scope="col">Person</th>
                        <th scope="col">Receipt</th>
                        <th scope="col" className="num">
                          Amount
                        </th>
                        <th scope="col">State</th>
                        <th scope="col">
                          <span className="sr-only">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {list.map((e) => (
                        <tr key={e.id}>
                          <th scope="row">
                            {e.about}
                            <small>
                              {e.category}, {day(e.spentOn)}
                              {e.people > 1 && `, ${e.people} people`}
                              {e.company && ". Charge to " + e.company}
                            </small>
                          </th>
                          <td>{e.person || "Someone who was deleted"}</td>
                          <td>
                            {e.files.length
                              ? e.files.map((f) => (
                                  <button
                                    key={f.id}
                                    type="button"
                                    className="text-button"
                                    aria-label={"Receipt of " + e.about}
                                    onClick={() =>
                                      void act.run(() =>
                                        saveFile("/business/files/" + f.id),
                                      )
                                    }
                                  >
                                    Receipt
                                  </button>
                                ))
                              : "None"}
                          </td>
                          <td className="num">{cost(e.amount, d.currency)}</td>
                          <td>
                            <State of={e} />
                            {cash(e.over) > 0n && (
                              <small>
                                <Status tone="warn">
                                  {cost(e.over, d.currency) + " Over the Limit"}
                                </Status>
                              </small>
                            )}
                            {e.answer && <small>{e.answer}</small>}
                          </td>
                          <td>
                            <div className="bz-actions bz-line">
                              {e.canAnswer && (
                                <>
                                  <button
                                    type="button"
                                    aria-label={"Decline " + e.about}
                                    onClick={() => setOpen({ decline: e })}
                                  >
                                    Decline
                                  </button>
                                  <button
                                    type="button"
                                    aria-label={"Approve " + e.about}
                                    disabled={act.busy}
                                    onClick={() =>
                                      void act.run(
                                        () =>
                                          sendTo(`expenses/${e.id}/answer`, {
                                            approve: true,
                                            note: "",
                                          }),
                                        "The expense is approved.",
                                      )
                                    }
                                  >
                                    <Tick size={16} aria-hidden="true" />
                                    Approve
                                  </button>
                                </>
                              )}
                              {e.mine &&
                                (e.state === "asked" ||
                                  e.state === "declined") && (
                                  <RowMenu
                                    label={e.about}
                                    actions={[
                                      {
                                        label: "Edit",
                                        onSelect: () => setOpen({ edit: e }),
                                      },
                                      {
                                        label: "Take Back",
                                        danger: true,
                                        onSelect: async () => {
                                          if (
                                            await confirmAction({
                                              title: "Take This Claim Back?",
                                              body: "It is deleted with its receipt.",
                                              confirmLabel: "Take Back",
                                              danger: true,
                                            })
                                          )
                                            void act.run(() =>
                                              sendTo(
                                                "expenses/" + e.id,
                                                undefined,
                                                "DELETE",
                                              ),
                                            );
                                        },
                                      },
                                    ]}
                                  />
                                )}
                            </div>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              )}
            </>
          )}
        </ListState>
      )}
      {open === "rules" ? (
        <SpendingDialog onClose={() => setOpen(null)} />
      ) : open === "pay" ? (
        <PayDialog
          list={all.filter(shows.pay)}
          currency={d?.currency ?? ""}
          onClose={() => setOpen(null)}
        />
      ) : open && typeof open === "object" && "decline" in open ? (
        <EditDialog
          title="Decline Expense"
          saveLabel="Decline"
          start={{ approve: false, note: "" }}
          save={(v) => sendTo(`expenses/${open.decline.id}/answer`, v)}
          onClose={() => setOpen(null)}
        >
          {(v, set) => (
            <Text
              label="Why"
              required
              rows={3}
              max={1000}
              hint={open.decline.person + " reads it."}
              value={v.note}
              onChange={(note) => set({ note })}
            />
          )}
        </EditDialog>
      ) : (
        open &&
        d && (
          <ClaimDialog
            expense={typeof open === "object" ? open.edit : undefined}
            rules={d}
            customers={!!me.data?.customers}
            onClose={() => setOpen(null)}
          />
        )
      )}
    </>
  );
}

const sum = (list: Expense[]) => {
  const n = list.reduce((a, e) => a + cash(e.amount), 0n);
  return `${n / 100n}.${String(n % 100n).padStart(2, "0")}`;
};

function State({ of: e }: { of: Expense }) {
  const [tone, words] = expenseStates[e.state];
  return (
    <>
      <Status tone={tone}>{words}</Status>
      {e.decidedBy && (
        <small>
          By {e.decidedBy}
          {e.decidedFor && ` for ${e.decidedFor}`}
          {e.paidOn && ". Paid " + day(e.paidOn)}
        </small>
      )}
    </>
  );
}

function PayDialog({
  list,
  currency,
  onClose,
}: {
  list: Expense[];
  currency: string;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title="Mark as Paid"
      saveLabel="Mark as Paid"
      start={{ ids: list.map((e) => e.id), paidOn: today() }}
      save={(v) => {
        if (!v.ids.length) throw new Error("Choose at least one.");
        return sendTo("expenses/paid", v);
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>This only records it. WeManageIt pays nothing.</p>
          <fieldset className="bz-share">
            <legend>Paid</legend>
            {list.map((e) => (
              <label key={e.id}>
                <input
                  type="checkbox"
                  checked={v.ids.includes(e.id)}
                  onChange={(x) =>
                    set({
                      ids: x.target.checked
                        ? [...v.ids, e.id]
                        : v.ids.filter((id) => id !== e.id),
                    })
                  }
                />
                <span>
                  {e.person}, {cost(e.amount, currency)}
                  <small>{e.about}</small>
                </span>
              </label>
            ))}
          </fieldset>
          <Text
            label="Paid On"
            type="date"
            required
            value={v.paidOn}
            onChange={(paidOn) => set({ paidOn })}
          />
        </>
      )}
    </EditDialog>
  );
}

function ClaimDialog({
  expense: e,
  rules,
  customers,
  onClose,
}: {
  expense?: Expense;
  rules: ExpenseList;
  customers: boolean;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={e ? "Edit Claim" : "Claim an Expense"}
      saveLabel={e ? "Save" : "Send Claim"}
      start={{
        category: e?.category ?? rules.limits[0]?.category ?? "",
        about: e?.about ?? "",
        amount: e ? plain(e.amount) : "",
        spentOn: e?.spentOn ?? today(),
        people: e?.people ?? 1,
        companyId: e?.companyId ?? "",
        projectId: e?.projectId ?? "",
        centreId: e?.centreId ?? "",
        revision: e?.revision ?? 0,
        file: null as File | null,
      }}
      save={async ({ file, ...v }) => {
        const body = { ...v, receipt: await fileInput(file) };
        return e
          ? sendTo("expenses/" + e.id, body, "PUT")
          : sendTo("expenses", body);
      }}
      onClose={onClose}
    >
      {(v, set) => {
        const limit = rules.limits.find((l) => l.category === v.category),
          over = overLimit(rules.limits, v),
          needs = cash(rules.receiptFrom) <= cash(v.amount) && !e?.files.length;
        return (
          <>
            <FileField
              label={e?.files.length ? "Another Receipt" : "Receipt"}
              required={needs && cash(v.amount) > 0n}
              hint="A picture or a PDF."
              onChange={(file) => set({ file })}
            />
            <Text
              label="What It Was For"
              required
              max={300}
              value={v.about}
              onChange={(about) => set({ about })}
            />
            <div className="form-grid">
              <Text
                label={`Amount in ${rules.currency}`}
                required
                hint="With tax."
                max={12}
                value={v.amount}
                onChange={(amount) => set({ amount })}
              />
              <Text
                label="Paid On"
                type="date"
                required
                value={v.spentOn}
                onChange={(spentOn) => set({ spentOn })}
              />
              <Field label="Category">
                <select
                  value={v.category}
                  onChange={(x) => set({ category: x.target.value })}
                >
                  {!limit && v.category && <option>{v.category}</option>}
                  {rules.limits.map((l) => (
                    <option key={l.category}>{l.category}</option>
                  ))}
                </select>
              </Field>
              {limit?.person && (
                <Field label="For How Many People">
                  <input
                    type="number"
                    required
                    min={1}
                    max={1000}
                    value={v.people || ""}
                    onChange={(x) => set({ people: Number(x.target.value) })}
                  />
                </Field>
              )}
            </div>
            {customers && (
              <CompanyField
                label="Charge to a Customer"
                none="No"
                value={v.companyId}
                keep={e && { id: e.companyId, name: e.company }}
                onChange={(companyId) => set({ companyId })}
              />
            )}
            <PurposeFields value={v} list={rules} onChange={set} />
            {over > 0n && (
              <p role="status">
                <Status tone="warn">
                  {`${money(over, rules.currency)} Over the Limit for ${v.category}`}
                </Status>
              </p>
            )}
            <p className="muted small">
              {rules.approver
                ? `It goes to ${rules.approver}.`
                : "Nobody else has to approve it."}{" "}
              {over > 0n && "You can send it anyway. Say why it cost more."}
            </p>
          </>
        );
      }}
    </EditDialog>
  );
}
