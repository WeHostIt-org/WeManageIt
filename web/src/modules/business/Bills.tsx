// Purchasing's bills: what suppliers ask, compared with what was ordered.
import { useState } from "react";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, Field, TableWrap } from "../../components/ui";
import { Facts, Status } from "../../components/workspace";
import { day } from "./model";
import {
  billState,
  cash,
  cost,
  plain,
  type Bill,
  type BillInput,
  type FileInput,
} from "./money";
import { FileField, FileList, fileInput } from "./moneyparts";
import { SupplierField, useOrders } from "./Orders";
import { EditDialog, Text, maxAge, useAddress } from "./parts";
import { today } from "./staff";
import { sendTo, useAct, type Act } from "./staffparts";

type BillList = { bills: Bill[]; currency: string };

export function BillsView({
  may,
  adding,
  onAdded,
}: {
  may: boolean;
  adding: boolean;
  onAdded: () => void;
}) {
  const read = useList<BillList>("/business/bills", {
      maxAge,
      isEmpty: (d) => d.bills.length === 0,
    }),
    at = useAddress("purchasing"),
    act = useAct(),
    [edit, setEdit] = useState<Bill | null>(null),
    [open, setOpen] = useState<Bill | null>(null),
    show = at.get("show"),
    d = read.data,
    list = (d?.bills ?? []).filter(
      (b) => !show || (show === "new") === (b.state === "new"),
    );
  return (
    <>
      {act.says}
      <ListState
        read={read}
        loading="Loading bills…"
        empty={
          <Empty title="No Bills Yet">
            Add what suppliers send you. It is compared with the order, and a
            second copy is found.
          </Empty>
        }
      >
        <div className="bz-bar">
          <select
            aria-label="Show"
            value={show}
            onChange={(e) => at.set({ show: e.target.value })}
          >
            <option value="">All Bills</option>
            <option value="new">Wait for an Answer</option>
            <option value="done">Answered</option>
          </select>
        </div>
        {list.length === 0 ? (
          <Empty title="No Matches">Nothing fits what you chose.</Empty>
        ) : (
          <TableWrap label="Bills" className="bz-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">Bill</th>
                  <th scope="col">Supplier</th>
                  <th scope="col">Pay By</th>
                  <th scope="col" className="num">
                    Before Tax
                  </th>
                  <th scope="col">Check</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((b) => {
                  const [tone, words] = billState(b, d!.currency);
                  return (
                    <tr key={b.id}>
                      <th scope="row">
                        {b.number}
                        <small>{b.order || "No order"}</small>
                      </th>
                      <td>
                        {b.supplier}
                        <small>{day(b.billedOn)}</small>
                      </td>
                      <td>{day(b.payBy) || "—"}</td>
                      <td className="num">{cost(b.amount, d!.currency)}</td>
                      <td>
                        <Status tone={tone}>{words}</Status>
                      </td>
                      <td>
                        <button
                          type="button"
                          aria-label={
                            (may && b.state === "new" ? "Review " : "Open ") +
                            b.number
                          }
                          onClick={() => setOpen(b)}
                        >
                          {may && b.state === "new" ? "Review" : "Open"}
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
        <p className="muted small">
          Approving a bill pays nothing. It says that it is right.
        </p>
      </ListState>
      {(adding || edit) && (
        <BillForm
          bill={edit ?? undefined}
          currency={d?.currency ?? ""}
          onClose={() => {
            onAdded();
            setEdit(null);
          }}
        />
      )}
      {open && d && (
        <ReviewDialog
          // What it says follows the list, such as after a file was added.
          bill={d.bills.find((b) => b.id === open.id) ?? open}
          currency={d.currency}
          may={may}
          act={act}
          onEdit={() => {
            setEdit(open);
            setOpen(null);
          }}
          onClose={() => setOpen(null)}
        />
      )}
    </>
  );
}

function BillForm({
  bill: b,
  currency,
  onClose,
}: {
  bill?: Bill;
  currency: string;
  onClose: () => void;
}) {
  const orders = useOrders(),
    start: Omit<BillInput, "file"> & { chosen: File | null } = {
      supplierId: b?.supplierId ?? "",
      orderId: b?.orderId ?? "",
      number: b?.number ?? "",
      amount: b ? plain(b.amount) : "",
      tax: b ? plain(b.tax) : "",
      billedOn: b?.billedOn ?? today(),
      payBy: b?.payBy ?? "",
      revision: b?.revision ?? 0,
      chosen: null,
    };
  return (
    <EditDialog
      title={b ? "Edit Bill " + b.number : "Add Bill"}
      saveLabel={b ? "Save" : "Add Bill"}
      start={start}
      save={async ({ chosen, ...v }) => {
        const file: FileInput | null = await fileInput(chosen);
        return b
          ? sendTo("bills/" + b.id, { ...v, file: null }, "PUT")
          : sendTo("bills", { ...v, file });
      }}
      onClose={onClose}
    >
      {(v, set) => {
        const theirs = (orders.data?.orders ?? []).filter(
          (o) => o.number && (!v.supplierId || o.supplierId === v.supplierId),
        );
        return (
          <>
            {!b && (
              <FileField
                label="File"
                hint="At most 10 MB."
                onChange={(chosen) => set({ chosen })}
              />
            )}
            <div className="form-grid">
              <SupplierField
                required
                value={v.supplierId}
                suppliers={orders.data?.suppliers ?? []}
                onChange={(supplierId) => set({ supplierId, orderId: "" })}
              />
              <Field label="For Order">
                <select
                  value={v.orderId}
                  onChange={(e) => {
                    const o = theirs.find((x) => x.id === e.target.value);
                    set({
                      orderId: e.target.value,
                      ...(o && {
                        supplierId: o.supplierId,
                        amount: v.amount || plain(o.total),
                      }),
                    });
                  }}
                >
                  <option value="">No Order</option>
                  {theirs.map((o) => (
                    <option key={o.id} value={o.id}>
                      {`${o.number}, ${cost(o.total, currency || orders.data!.currency)}`}
                    </option>
                  ))}
                </select>
              </Field>
              <Text
                label="Their Bill Number"
                required
                max={60}
                value={v.number}
                onChange={(number) => set({ number })}
              />
              <Text
                label="Amount Before Tax"
                required
                max={12}
                value={v.amount}
                onChange={(amount) => set({ amount })}
              />
              <Text
                label="Tax"
                max={12}
                placeholder="0"
                value={v.tax}
                onChange={(tax) => set({ tax })}
              />
              <Text
                label="Date of the Bill"
                type="date"
                required
                value={v.billedOn}
                onChange={(billedOn) => set({ billedOn })}
              />
              <Text
                label="Pay By"
                type="date"
                hint="Empty takes the supplier's terms."
                value={v.payBy}
                onChange={(payBy) => set({ payBy })}
              />
            </div>
          </>
        );
      }}
    </EditDialog>
  );
}

function ReviewDialog({
  bill: b,
  currency,
  may,
  act,
  onEdit,
  onClose,
}: {
  bill: Bill;
  currency: string;
  may: boolean;
  act: Act;
  onEdit: () => void;
  onClose: () => void;
}) {
  const [tone, words] = billState(b, currency),
    fresh = b.state === "new",
    copy = b.check === "copy";
  return (
    <EditDialog
      title={`Bill ${b.number} From ${b.supplier}`}
      saveLabel={
        !may
          ? "Close"
          : fresh
            ? copy
              ? "Set Aside"
              : "Save Answer"
            : "Open Again"
      }
      start={{
        state: copy ? "aside" : "approved",
        reason: "",
        file: null as File | null,
      }}
      save={async (v) => {
        if (!may) return;
        const file = await fileInput(v.file);
        if (file) await sendTo(`bills/${b.id}/files`, file);
        await sendTo(`bills/${b.id}/answer`, {
          state: fresh ? v.state : "new",
          reason: fresh ? v.reason : "",
        });
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            <Status tone={tone}>{words}</Status>
          </p>
          {fresh && copy && (
            <p>
              It has the same supplier and number as the bill of {day(b.copyOf)}
              . Paying both pays twice.
            </p>
          )}
          {fresh && b.check === "early" && (
            <p>
              Not everything of {b.order} has arrived. You can wait before you
              approve it.
            </p>
          )}
          <Facts
            items={[
              ["Billed", `${cost(b.amount, currency)} before tax`],
              ["Tax", cash(b.tax) ? cost(b.tax, currency) : undefined],
              [
                b.order ? "Ordered on " + b.order : "Order",
                b.order ? cost(b.ordered, currency) : "None",
              ],
              [
                "Billed Before",
                cash(b.before) ? cost(b.before, currency) : undefined,
              ],
              [
                "More Than Ordered",
                b.more ? cost(b.more, currency) : undefined,
              ],
              ["Dated", day(b.billedOn)],
              ["Pay By", day(b.payBy) || undefined],
              ["Added", `${day(b.addedOn)}, by ${b.addedBy}`],
              ["Answered By", b.decidedBy || undefined],
              ["Reason", b.reason || undefined],
            ]}
          />
          <h3>Files</h3>
          <FileList files={b.files} may={may} act={act} />
          {may && fresh && (
            <>
              <FileField label="Add File" onChange={(file) => set({ file })} />
              {!copy && (
                <Field label="Answer">
                  <select
                    value={v.state}
                    onChange={(e) => set({ state: e.target.value })}
                  >
                    <option value="approved">Approve Bill</option>
                    <option value="rejected">Reject Bill</option>
                  </select>
                </Field>
              )}
              {(v.state === "rejected" || b.check === "more") && !copy && (
                <Text
                  label={
                    v.state === "rejected"
                      ? "Why You Reject It"
                      : "Why You Approve More"
                  }
                  required
                  max={1000}
                  value={v.reason}
                  onChange={(reason) => set({ reason })}
                />
              )}
              <button type="button" className="text-button" onClick={onEdit}>
                Correct What It Says
              </button>
            </>
          )}
        </>
      )}
    </EditDialog>
  );
}
