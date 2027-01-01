// Business's Purchasing (#Business%20purchasing): what people ask to buy,
// orders, bills, prices of several suppliers, and suppliers
// (docs/BUSINESS.md).
import { Plus, Settings2 } from "lucide-react";
import { useState } from "react";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, SectionTitle, TableWrap } from "../../components/ui";
import { BillsView } from "./Bills";
import { pageHash } from "./model";
import { cost, plain, type SpendingSettings, type Supplier } from "./money";
import { SeriesFields } from "./moneyparts";
import { OrdersView } from "./Orders";
import { EditDialog, Text, maxAge, useAddress, useMe } from "./parts";
import { PricesView } from "./Prices";
import { PersonField, sendTo, usePeople } from "./staffparts";
import "./business.css";

const views = [
  ["", "Orders"],
  ["bills", "Bills"],
  ["prices", "Price Requests"],
  ["suppliers", "Suppliers"],
] as const;

export default function BusinessPurchasing() {
  const me = useMe(),
    at = useAddress("purchasing"),
    reads = !!me.data?.purchasing,
    may = me.data?.purchasing === "manage",
    view = reads ? (views.find(([k]) => k === at.get("view"))?.[0] ?? "") : "",
    [adding, setAdding] = useState(false),
    [rules, setRules] = useState(false),
    allowed = reads || !!me.data?.self,
    add =
      view === ""
        ? "Request a Purchase"
        : view === "bills" && may
          ? "Add Bill"
          : view === "prices" && may
            ? "Ask for Prices"
            : "";
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Purchasing"
        description="Ask, approve, order and receive."
        action={
          allowed && (
            <div className="bz-actions">
              {may && (
                <button type="button" onClick={() => setRules(true)}>
                  <Settings2 size={16} aria-hidden="true" />
                  Spending Rules
                </button>
              )}
              {add && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setAdding(true)}
                >
                  <Plus size={16} aria-hidden="true" />
                  {add}
                </button>
              )}
            </div>
          )
        }
      />
      {me.data && !allowed ? (
        <Empty title="Your Account Is Not in the Directory">
          Ask someone who manages people to add it. Then you can ask for
          purchases here.
        </Empty>
      ) : (
        me.data && (
          <>
            {reads && (
              <div className="bz-bar">
                <div className="segmented" role="group" aria-label="View">
                  {views.map(([k, label]) => (
                    <button
                      key={k}
                      type="button"
                      aria-pressed={view === k}
                      onClick={() => {
                        setAdding(false);
                        at.go({ view: k });
                      }}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </div>
            )}
            {view === "bills" ? (
              <BillsView
                may={may}
                adding={adding}
                onAdded={() => setAdding(false)}
              />
            ) : view === "prices" ? (
              <PricesView
                may={may}
                adding={adding}
                onAdd={() => setAdding(true)}
                onAdded={() => setAdding(false)}
              />
            ) : view === "suppliers" ? (
              <Suppliers />
            ) : (
              <OrdersView
                me={me.data}
                at={at}
                adding={adding}
                onAdd={() => setAdding(true)}
                onAdded={() => setAdding(false)}
              />
            )}
          </>
        )
      )}
      {rules && <SpendingDialog onClose={() => setRules(false)} />}
    </>
  );
}

function Suppliers() {
  const me = useMe(),
    read = useList<{ suppliers: Supplier[]; currency: string }>(
      "/business/suppliers",
      { maxAge, isEmpty: (d) => d.suppliers.length === 0 },
    );
  return (
    <ListState
      read={read}
      loading="Loading suppliers…"
      empty={
        <Empty title="No Suppliers Yet">
          Add them under Companies, with the kind Supplier.
        </Empty>
      }
    >
      <TableWrap label="Suppliers" className="bz-table">
        <table>
          <thead>
            <tr>
              <th scope="col">Supplier</th>
              <th scope="col">Payment Terms</th>
              <th scope="col">Usual Delivery</th>
              <th scope="col" className="num">
                Orders, 12 Months
              </th>
              <th scope="col" className="num">
                Ordered
              </th>
            </tr>
          </thead>
          <tbody>
            {read.data?.suppliers.map((s) => (
              <tr key={s.id}>
                <th scope="row">
                  {me.data?.customers ? (
                    <a href={pageHash("companies", { company: s.id })}>
                      {s.name}
                    </a>
                  ) : (
                    s.name
                  )}
                  {s.notes && <small>{s.notes.split("\n")[0]}</small>}
                </th>
                <td>{s.terms ? s.terms + " days" : "At once"}</td>
                <td>
                  {s.days
                    ? s.days === 1
                      ? "1 day"
                      : s.days + " days"
                    : "Nothing arrived yet"}
                </td>
                <td className="num">{s.orders}</td>
                <td className="num">{cost(s.ordered, read.data!.currency)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
    </ListState>
  );
}

/** SpendingDialog sets the rules for purchases and expenses. */
export function SpendingDialog({ onClose }: { onClose: () => void }) {
  const read = useList<SpendingSettings>("/business/spending", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    me = useMe(),
    people = usePeople(!!me.data?.people),
    s = read.data;
  if (!s) return null;
  return (
    <EditDialog
      title="Spending Rules"
      saveLabel="Save Rules"
      start={{
        ...s,
        over: plain(s.over),
        receiptFrom: plain(s.receiptFrom),
        limits: s.limits.map((l) => ({ ...l, most: plain(l.most) })),
      }}
      save={(v) => sendTo("spending", v, "PUT")}
      onClose={onClose}
    >
      {(v, set) => {
        const put = (i: number, change: Partial<(typeof v.limits)[number]>) =>
          set({
            limits: v.limits.map((l, n) => (n === i ? { ...l, ...change } : l)),
          });
        return (
          <>
            <div className="form-grid">
              <Text
                label={`Purchases Over, ${v.currency}`}
                max={12}
                hint="They need approval."
                value={v.over}
                onChange={(over) => set({ over })}
              />
              {people.data && (
                <PersonField
                  label="Approved By"
                  people={people.data.people}
                  account
                  none="Whoever They Report To"
                  value={v.approverId}
                  onChange={(approverId) => set({ approverId })}
                />
              )}
            </div>
            <fieldset className="bz-steps">
              <legend>Expense Limits</legend>
              {v.limits.map((l, i) => (
                <div key={i} role="group" aria-label={l.category || "Category"}>
                  <input
                    aria-label={`Category ${i + 1}`}
                    required
                    maxLength={60}
                    value={l.category}
                    onChange={(e) => put(i, { category: e.target.value })}
                  />
                  <label>
                    Limit
                    <input
                      aria-label={"Limit for " + (l.category || "it")}
                      inputMode="decimal"
                      maxLength={12}
                      value={l.most}
                      onChange={(e) => put(i, { most: e.target.value })}
                    />
                  </label>
                  <select
                    aria-label={"What the limit counts for " + l.category}
                    value={l.person ? "person" : "claim"}
                    onChange={(e) =>
                      put(i, { person: e.target.value === "person" })
                    }
                  >
                    <option value="claim">For Each Claim</option>
                    <option value="person">For Each Person</option>
                  </select>
                  <button
                    type="button"
                    aria-label={"Remove " + l.category}
                    disabled={v.limits.length === 1}
                    onClick={() =>
                      set({ limits: v.limits.filter((_, n) => n !== i) })
                    }
                  >
                    Remove
                  </button>
                </div>
              ))}
              <button
                type="button"
                onClick={() =>
                  set({
                    limits: [
                      ...v.limits,
                      { category: "", most: "0", person: false },
                    ],
                  })
                }
              >
                Add Category
              </button>
            </fieldset>
            <p className="muted small">
              0 is no limit. A claim above its limit can be sent, and whoever
              answers sees by how much.
            </p>
            <Text
              label={`A Claim Needs a Receipt From, ${v.currency}`}
              max={12}
              value={v.receiptFrom}
              onChange={(receiptFrom) => set({ receiptFrom })}
            />
            <SeriesFields
              of="Orders"
              value={v.orders}
              least={s.orders.next}
              onChange={(orders) => set({ orders })}
            />
            <SeriesFields
              of="Price Requests"
              value={v.prices}
              least={s.prices.next}
              onChange={(prices) => set({ prices })}
            />
          </>
        );
      }}
    </EditDialog>
  );
}
