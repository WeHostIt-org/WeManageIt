// Purchasing's orders: a purchase from the ask to its delivery.
import { useState } from "react";
import { Check as Tick, Download, X } from "lucide-react";
import { ListState } from "../../components/ListState";
import { useList } from "../../lib/liststate";
import { Choice, SuggestInput } from "../../components/Combobox";
import { confirmAction } from "../../components/ConfirmDialog";
import { Empty, Field, Modal, TableWrap } from "../../components/ui";
import { Facts, Status } from "../../components/workspace";
import { day, money, pageHash, type Overview, type Ref } from "./model";
import {
  cash,
  cost,
  orderState,
  orderStep,
  orderSteps,
  plain,
  type Order,
  type OrderInput,
  type OrderLine,
  type OrderList,
} from "./money";
import { PurposeFields } from "./moneyparts";
import { EditDialog, Text, maxAge, saveFile, type useAddress } from "./parts";
import { sendTo, useAct, type Act } from "./staffparts";

export const useOrders = (on = true) =>
  useList<OrderList>(on ? "/business/orders" : null, {
    maxAge,
    isEmpty: (d) => d.orders.length === 0,
  });

type Open = { what: "edit" | "place" | "receive" | "decline"; of: Order };

const shows: Record<string, (o: Order) => boolean> = {
  "": () => true,
  open: (o) => ["asked", "approved", "ordered"].includes(o.state),
  mine: (o) => o.mine,
  answer: (o) => o.canAnswer,
};

export function OrdersView({
  me,
  at,
  adding,
  onAdd,
  onAdded,
}: {
  me: Overview;
  at: ReturnType<typeof useAddress>;
  adding: boolean;
  onAdd: () => void;
  onAdded: () => void;
}) {
  const read = useOrders(),
    act = useAct(),
    may = me.purchasing === "manage",
    [open, setOpen] = useState<Open | null>(null),
    show = at.get("show") in shows ? at.get("show") : "",
    d = read.data,
    list = (d?.orders ?? []).filter(shows[show]),
    seen = d?.orders.find((o) => o.id === at.get("order")),
    part = at.get("part");
  return (
    <>
      {act.says}
      <ListState
        read={read}
        loading="Loading purchases…"
        empty={
          <Empty
            title="No Purchases Yet"
            action={
              <button type="button" onClick={onAdd}>
                Request a Purchase
              </button>
            }
          >
            Say what you need and why. It then goes to whoever approves it.
          </Empty>
        }
      >
        <div className="bz-bar">
          <select
            aria-label="Show"
            value={show}
            onChange={(e) => at.set({ show: e.target.value })}
          >
            <option value="">All Purchases</option>
            <option value="open">Still Open</option>
            <option value="answer">Wait for Your Answer</option>
            <option value="mine">Your Own</option>
          </select>
        </div>
        {list.length === 0 ? (
          <Empty title="No Matches">Nothing fits what you chose.</Empty>
        ) : (
          <TableWrap label="Purchases" className="bz-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">Purchase</th>
                  <th scope="col">Supplier</th>
                  <th scope="col" className="num">
                    Total
                  </th>
                  <th scope="col">Progress</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((o) => (
                  <tr key={o.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => at.set({ order: o.id })}
                      >
                        {o.number || o.why}
                      </button>
                      <small>
                        {o.number ? o.why + ". " : ""}Asked by {o.by},{" "}
                        {day(o.askedOn)}
                      </small>
                    </th>
                    <td>{o.supplier || "Not chosen yet"}</td>
                    <td className="num">{cost(o.total, d!.currency)}</td>
                    <td>
                      <Progress of={o} />
                    </td>
                    <td>
                      <NextStep
                        of={o}
                        may={may}
                        onOpen={setOpen}
                        onReview={() => at.set({ order: o.id })}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </ListState>
      {seen && d && !open && (
        <OrderDialog
          order={seen}
          may={may}
          reads={!!me.purchasing}
          currency={d.currency}
          act={act}
          onOpen={setOpen}
          onClose={() => at.set({ order: "" })}
        />
      )}
      {(adding || part || open?.what === "edit") && d && (
        <OrderForm
          order={open?.of}
          list={d}
          part={part}
          onClose={() => {
            onAdded();
            setOpen(null);
            if (part) at.set({ part: "" });
          }}
        />
      )}
      {open?.what === "place" && d && (
        <PlaceDialog
          of={open.of}
          suppliers={d.suppliers}
          onClose={() => setOpen(null)}
        />
      )}
      {open?.what === "receive" && (
        <ReceiveDialog of={open.of} onClose={() => setOpen(null)} />
      )}
      {open?.what === "decline" && (
        <EditDialog
          title={"Decline " + (open.of.number || "This Purchase")}
          saveLabel="Decline"
          start={{ approve: false, note: "" }}
          save={(v) => sendTo(`orders/${open.of.id}/answer`, v)}
          onClose={() => setOpen(null)}
        >
          {(v, set) => (
            <Text
              label="Why"
              required
              rows={3}
              max={1000}
              hint={open.of.by + " reads it."}
              value={v.note}
              onChange={(note) => set({ note })}
            />
          )}
        </EditDialog>
      )}
    </>
  );
}

function NextStep({
  of: o,
  may,
  onOpen,
  onReview,
}: {
  of: Order;
  may: boolean;
  onOpen: (o: Open) => void;
  onReview: () => void;
}) {
  const name = o.number || o.why;
  if (o.canAnswer)
    return (
      <button type="button" aria-label={"Review " + name} onClick={onReview}>
        Review
      </button>
    );
  if (may && o.state === "approved")
    return (
      <button
        type="button"
        aria-label={"Mark ordered " + name}
        onClick={() => onOpen({ what: "place", of: o })}
      >
        Mark Ordered
      </button>
    );
  if (may && o.state === "ordered")
    return (
      <button
        type="button"
        aria-label={"Receive " + name}
        onClick={() => onOpen({ what: "receive", of: o })}
      >
        Receive
      </button>
    );
  return null;
}

/** Progress shows the four steps of a purchase, with where it is in words. */
function Progress({ of: o }: { of: Order }) {
  const [tone, words] = orderState(o),
    at = orderStep(o.state);
  return (
    <>
      <Status tone={tone}>{words}</Status>
      {at >= 0 && (
        <span className="bz-progress" aria-hidden="true">
          {orderSteps.map((s, i) => (
            <i key={s} data-done={i <= at || undefined} />
          ))}
        </span>
      )}
      {o.state === "ordered" && o.expectedOn && (
        <small>Expected {day(o.expectedOn)}</small>
      )}
    </>
  );
}

function OrderDialog({
  order: o,
  may,
  reads,
  currency,
  act,
  onOpen,
  onClose,
}: {
  order: Order;
  may: boolean;
  reads: boolean;
  currency: string;
  act: Act;
  onOpen: (o: Open) => void;
  onClose: () => void;
}) {
  const [tone, words] = orderState(o),
    arrived = o.lines.some((l) => l.received > 0),
    early = o.state === "asked" || o.state === "approved",
    ours = o.mine || may,
    change = ours && (early || o.state === "declined"),
    cancel = (ours && early) || (may && o.state === "ordered" && !arrived);
  return (
    <Modal title={o.number || "Purchase"} onClose={onClose} medium>
      <p>
        <Status tone={tone}>{words}</Status>
      </p>
      {act.says}
      <p>{o.why}</p>
      <TableWrap label="What to buy" className="bz-table">
        <table>
          <thead>
            <tr>
              <th scope="col">Item</th>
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
            {o.lines.map((l, i) => (
              <tr key={i}>
                <th scope="row">
                  {l.name}
                  {(o.state === "ordered" || o.state === "received") && (
                    <small>
                      {l.received} of {l.quantity} arrived
                    </small>
                  )}
                </th>
                <td className="num">{l.quantity}</td>
                <td className="num">{cost(l.price, currency)}</td>
                <td className="num">
                  {money(cash(l.price) * BigInt(l.quantity), currency)}
                </td>
              </tr>
            ))}
          </tbody>
          <tfoot>
            <tr>
              <th scope="row" colSpan={3}>
                Total, Before Tax
              </th>
              <td className="num">{cost(o.total, currency)}</td>
            </tr>
          </tfoot>
        </table>
      </TableWrap>
      {o.canAnswer && !!o.overBudget?.length && (
        <p role="status">
          <Status tone="warn">
            {"Goes Over the Budget " + o.overBudget.join(", ")}
          </Status>
        </p>
      )}
      <div className="bz-metrics">
        <Facts
          items={[
            ["Asked By", `${o.by}, ${day(o.askedOn)}`],
            ["Supplier", o.supplier || "Not chosen yet"],
            [
              o.state === "declined" ? "Declined By" : "Approved By",
              o.decidedBy || undefined,
            ],
            ["Answer", o.answer || undefined],
            ["Ordered", day(o.orderedOn) || undefined],
            ["Expected", day(o.expectedOn) || undefined],
            ["Received", day(o.receivedOn) || undefined],
            [
              "Bill",
              o.bill === "none"
                ? undefined
                : o.bill === "new"
                  ? "Waits for a check"
                  : "Approved",
            ],
          ]}
        />
      </div>
      <div className="form-actions">
        {cancel && (
          <button
            type="button"
            className="danger"
            disabled={act.busy}
            onClick={async () => {
              if (
                await confirmAction({
                  title: "Cancel This Purchase?",
                  body: o.number
                    ? "Tell the supplier too: WeManageIt sends them nothing. Its number stays used."
                    : "Nobody has to answer it any more.",
                  confirmLabel: "Cancel Purchase",
                  danger: true,
                })
              )
                void act.run(() => sendTo(`orders/${o.id}/cancel`));
            }}
          >
            Cancel Purchase
          </button>
        )}
        {change && (
          <button type="button" onClick={() => onOpen({ what: "edit", of: o })}>
            Edit
          </button>
        )}
        {reads && o.number && (
          <button
            type="button"
            onClick={() =>
              void act.run(() => saveFile(`/business/orders/${o.id}/pdf`))
            }
          >
            <Download size={16} aria-hidden="true" />
            Download PDF
          </button>
        )}
        {o.canAnswer && (
          <>
            <button
              type="button"
              onClick={() => onOpen({ what: "decline", of: o })}
            >
              Decline
            </button>
            <button
              type="button"
              className="primary"
              disabled={act.busy}
              onClick={() =>
                void act.run(
                  () =>
                    sendTo(`orders/${o.id}/answer`, {
                      approve: true,
                      note: "",
                    }),
                  "The purchase is approved.",
                )
              }
            >
              <Tick size={16} aria-hidden="true" />
              Approve
            </button>
          </>
        )}
        {may && o.state === "approved" && (
          <button
            type="button"
            className="primary"
            onClick={() => onOpen({ what: "place", of: o })}
          >
            Mark Ordered
          </button>
        )}
        {may && o.state === "ordered" && (
          <button
            type="button"
            className="primary"
            onClick={() => onOpen({ what: "receive", of: o })}
          >
            Receive
          </button>
        )}
      </div>
    </Modal>
  );
}

const empty: OrderLine = {
  partId: "",
  name: "",
  quantity: 1,
  price: "",
  received: 0,
};

function OrderForm({
  order: o,
  list,
  part,
  onClose,
}: {
  order?: Order;
  list: OrderList;
  /** part is what to order more of. */
  part: string;
  onClose: () => void;
}) {
  const first = list.parts.find((p) => p.id === part),
    start: OrderInput = o
      ? {
          supplierId: o.supplierId,
          why: o.why,
          lines: o.lines.map((l) => ({ ...l, price: plain(l.price) })),
          projectId: o.projectId,
          centreId: o.centreId,
          revision: o.revision,
        }
      : {
          supplierId: "",
          why: first ? "Stock is low" : "",
          lines: [
            first ? { ...empty, partId: first.id, name: first.name } : empty,
          ],
          projectId: "",
          centreId: "",
          revision: 0,
        };
  return (
    <EditDialog
      title={o ? "Edit Purchase" : "Request a Purchase"}
      saveLabel={o ? "Save" : "Send Request"}
      start={start}
      save={(v) =>
        o ? sendTo("orders/" + o.id, v, "PUT") : sendTo("orders", v)
      }
      onClose={onClose}
    >
      {(v, set) => {
        const total = v.lines.reduce(
            (n, l) => n + cash(l.price) * BigInt(Math.max(0, l.quantity || 0)),
            0n,
          ),
          put = (i: number, change: Partial<OrderLine>) =>
            set({
              lines: v.lines.map((l, n) => (n === i ? { ...l, ...change } : l)),
            });
        return (
          <>
            <fieldset className="bz-steps">
              <legend>What You Need</legend>
              {v.lines.map((l, i) => {
                const name = l.name || "item " + (i + 1);
                return (
                  <div key={i} role="group" aria-label={name}>
                    <SuggestInput
                      aria-label={`Item ${i + 1}`}
                      required
                      maxLength={160}
                      placeholder="NVMe disk 3.84 TB"
                      value={l.name}
                      suggestions={list.parts.map((p) => p.name)}
                      onChange={(e) => {
                        const text = e.target.value;
                        put(i, {
                          name: text,
                          partId:
                            list.parts.find((p) => p.name === text)?.id ?? "",
                        });
                      }}
                    />
                    <label>
                      Quantity
                      <input
                        type="number"
                        aria-label={"Quantity of " + name}
                        required
                        min={1}
                        max={100000}
                        value={l.quantity || ""}
                        onChange={(e) =>
                          put(i, { quantity: Number(e.target.value) })
                        }
                      />
                    </label>
                    <label>
                      Price of One
                      <input
                        inputMode="decimal"
                        aria-label={"Price of " + name}
                        maxLength={12}
                        placeholder="0"
                        value={l.price}
                        onChange={(e) => put(i, { price: e.target.value })}
                      />
                    </label>
                    {v.lines.length > 1 && (
                      <button
                        type="button"
                        className="icon"
                        aria-label={"Remove " + name}
                        title="Remove"
                        onClick={() =>
                          set({ lines: v.lines.filter((_, n) => n !== i) })
                        }
                      >
                        <X size={16} aria-hidden="true" />
                      </button>
                    )}
                  </div>
                );
              })}
              <button
                type="button"
                onClick={() => set({ lines: [...v.lines, empty] })}
              >
                Add Item
              </button>
            </fieldset>
            <Text
              label="Why"
              required
              max={2000}
              value={v.why}
              onChange={(why) => set({ why })}
            />
            <SupplierField
              value={v.supplierId}
              suppliers={list.suppliers}
              none="Choose Later"
              onChange={(supplierId) => set({ supplierId })}
            />
            <PurposeFields value={v} list={list} onChange={set} />
            <p>
              <b>{money(total, list.currency)}</b> before tax.{" "}
              {total > cash(list.over)
                ? list.approver
                  ? `It needs approval from ${list.approver}.`
                  : "Nobody else has to approve it."
                : `Up to ${cost(list.over, list.currency)} needs no approval.`}
            </p>
          </>
        );
      }}
    </EditDialog>
  );
}

export function SupplierField({
  value,
  suppliers,
  none = "Choose one",
  required,
  onChange,
}: {
  value: string;
  suppliers: Ref[];
  none?: string;
  required?: boolean;
  onChange: (id: string) => void;
}) {
  return (
    <Field
      label="Supplier"
      required={required}
      hint={
        suppliers.length ? undefined : "Add a company of the kind Supplier."
      }
    >
      <Choice
        value={value}
        options={[
          { value: "", label: none },
          ...suppliers.map((s) => ({ value: s.id, label: s.name })),
        ]}
        onChange={onChange}
      />
    </Field>
  );
}

function PlaceDialog({
  of: o,
  suppliers,
  onClose,
}: {
  of: Order;
  suppliers: Ref[];
  onClose: () => void;
}) {
  return (
    <EditDialog
      title="Mark Ordered"
      saveLabel="Mark Ordered"
      start={{ supplierId: o.supplierId, expectedOn: "" }}
      save={(v) => {
        if (!v.supplierId) throw new Error("Choose the supplier.");
        return sendTo(`orders/${o.id}/place`, v);
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            It gets its number now. WeManageIt sends nothing to the supplier:
            order in their shop, or download the PDF afterwards and send it.
          </p>
          <SupplierField
            required
            value={v.supplierId}
            suppliers={suppliers}
            onChange={(supplierId) => set({ supplierId })}
          />
          <Text
            label="Expected On"
            type="date"
            value={v.expectedOn}
            onChange={(expectedOn) => set({ expectedOn })}
          />
        </>
      )}
    </EditDialog>
  );
}

function ReceiveDialog({ of: o, onClose }: { of: Order; onClose: () => void }) {
  return (
    <EditDialog
      title={"Receive " + o.number}
      saveLabel="Receive"
      start={{ received: o.lines.map((l) => l.quantity - l.received) }}
      save={(v) => sendTo(`orders/${o.id}/receive`, v)}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>How many arrived now? Parts you keep go into stock.</p>
          <div className="form-grid">
            {o.lines.map((l, i) => (
              <Field
                key={i}
                label={l.name}
                hint={`${l.quantity - l.received} of ${l.quantity} to come.`}
              >
                <input
                  type="number"
                  required
                  min={0}
                  max={l.quantity - l.received}
                  value={v.received[i]}
                  onChange={(e) =>
                    set({
                      received: v.received.map((n, at) =>
                        at === i ? Number(e.target.value) : n,
                      ),
                    })
                  }
                />
              </Field>
            ))}
          </div>
        </>
      )}
    </EditDialog>
  );
}

export const orderHash = (id: string) => pageHash("purchasing", { order: id });
