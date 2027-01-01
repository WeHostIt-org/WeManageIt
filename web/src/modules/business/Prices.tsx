// Purchasing's price requests: the same list priced by several suppliers.
import { Fragment, useState } from "react";
import { message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import { Empty, ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { CopyLine } from "./Leads";
import { day } from "./model";
import {
  cost,
  listOf,
  plain,
  type PriceAnswer,
  type PriceLink,
  type PriceRequest,
  type PriceRequests,
} from "./money";
import { orderHash, useOrders } from "./Orders";
import { EditDialog, Text, changed, maxAge } from "./parts";
import { addDays, today } from "./staff";
import { Check, sendTo, useAct } from "./staffparts";

export function PricesView({
  may,
  adding,
  onAdd,
  onAdded,
}: {
  may: boolean;
  adding: boolean;
  onAdd: () => void;
  onAdded: () => void;
}) {
  const read = useList<PriceRequests>("/business/price-requests", {
      maxAge,
      isEmpty: (d) => d.requests.length === 0,
    }),
    act = useAct(),
    [typing, setTyping] = useState<{
      of: PriceRequest;
      from: PriceAnswer;
    } | null>(null),
    d = read.data;
  return (
    <>
      {act.says}
      <ListState
        read={read}
        loading="Loading price requests…"
        empty={
          <Empty
            title="No Price Requests Yet"
            action={
              may && (
                <button type="button" onClick={onAdd}>
                  Ask for Prices
                </button>
              )
            }
          >
            Ask several suppliers for the same list, and compare what they
            answer.
          </Empty>
        }
      >
        <div className="bz-stack">
          {d?.requests.map((x) => {
            const open = x.state === "open",
              n = x.answers.filter((a) => a.answeredAt).length;
            return (
              <Panel
                key={x.id}
                title={x.number}
                detail={x.lines
                  .map((l) => `${l.quantity} ${l.name}`)
                  .join(", ")}
                meta={
                  <Status
                    tone={open && n === x.answers.length ? "good" : "neutral"}
                  >
                    {open
                      ? `${n} of ${x.answers.length} Answered`
                      : x.orderId
                        ? "Ordered"
                        : "Closed"}
                  </Status>
                }
                action={
                  may &&
                  open && (
                    <button
                      type="button"
                      disabled={act.busy}
                      onClick={async () => {
                        if (
                          await confirmAction({
                            title: `Close ${x.number}?`,
                            body: "Suppliers cannot answer it any more.",
                            confirmLabel: "Close Request",
                          })
                        )
                          void act.run(() =>
                            sendTo(`price-requests/${x.id}/close`),
                          );
                      }}
                    >
                      Close
                    </button>
                  )
                }
                flush
              >
                <Compare
                  of={x}
                  currency={d.currency}
                  may={may && open}
                  busy={act.busy}
                  onType={(from) => setTyping({ of: x, from })}
                  onOrder={(a) =>
                    void act.run(async () => {
                      const o = await sendTo<{ id: string }>(
                        `price-requests/${x.id}/order`,
                        { supplierId: a.supplierId },
                      );
                      location.hash = orderHash(o.id);
                    })
                  }
                />
                <p className="muted small bz-under">
                  Asked by {x.by}, {day(x.askedOn)}. Answer by {day(x.answerBy)}
                  .{x.orderId && " "}
                  {x.orderId && (
                    <a href={orderHash(x.orderId)}>Open the Purchase</a>
                  )}
                </p>
              </Panel>
            );
          })}
        </div>
      </ListState>
      {adding && <AskDialog canMail={!!d?.canMail} onClose={onAdded} />}
      {typing && (
        <TypeDialog
          of={typing.of}
          from={typing.from}
          currency={d?.currency ?? ""}
          onClose={() => setTyping(null)}
        />
      )}
    </>
  );
}

function Compare({
  of: x,
  currency,
  may,
  busy,
  onType,
  onOrder,
}: {
  of: PriceRequest;
  currency: string;
  may: boolean;
  busy: boolean;
  onType: (a: PriceAnswer) => void;
  onOrder: (a: PriceAnswer) => void;
}) {
  return (
    <TableWrap label={"Prices for " + x.number} className="bz-table">
      <table>
        <thead>
          <tr>
            <th scope="col">Supplier</th>
            {x.lines.map((l, i) => (
              <th key={i} scope="col" className="num">
                {l.name}
              </th>
            ))}
            <th scope="col" className="num">
              Total
            </th>
            <th scope="col">Delivery</th>
            {may && (
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {x.answers.map((a) => (
            <tr key={a.supplierId}>
              <th scope="row">
                {a.supplier}
                <small>
                  {!a.answeredAt
                    ? "No answer yet"
                    : a.answeredBy
                      ? "Typed in by " + a.answeredBy
                      : "Answered"}
                </small>
                {a.note && <small>{a.note}</small>}
              </th>
              {x.lines.map((_, i) => (
                <td key={i} className="num">
                  {a.prices[i] ? cost(a.prices[i], currency) : "—"}
                </td>
              ))}
              <td className="num">
                {a.total ? <b>{cost(a.total, currency)}</b> : "—"}
                {a.lowest && (
                  <small>
                    <Status tone="good">Lowest</Status>
                  </small>
                )}
              </td>
              <td>
                {a.days === null
                  ? "—"
                  : `${a.days} ${a.days === 1 ? "day" : "days"}`}
                {a.validUntil && <small>Valid until {day(a.validUntil)}</small>}
              </td>
              {may && (
                <td>
                  <div className="bz-actions bz-line">
                    {a.total && (
                      <button
                        type="button"
                        aria-label={"Order from " + a.supplier}
                        disabled={busy}
                        onClick={() => onOrder(a)}
                      >
                        Order Here
                      </button>
                    )}
                    <button
                      type="button"
                      aria-label={`Enter prices of ${a.supplier}`}
                      onClick={() => onType(a)}
                    >
                      {a.answeredAt ? "Change" : "Enter Prices"}
                    </button>
                  </div>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

function TypeDialog({
  of: x,
  from: a,
  currency,
  onClose,
}: {
  of: PriceRequest;
  from: PriceAnswer;
  currency: string;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={"Prices of " + a.supplier}
      saveLabel="Save Prices"
      start={{
        prices: x.lines.map((_, i) => (a.prices[i] ? plain(a.prices[i]) : "")),
        days: a.days === null ? "" : String(a.days),
        validUntil: a.validUntil,
        note: a.note,
      }}
      save={(v) =>
        sendTo(`price-requests/${x.id}/prices`, {
          ...v,
          supplierId: a.supplierId,
          days: v.days === "" ? null : Number(v.days),
        })
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            For one of each, in {currency || "your currency"}, before tax. Leave
            empty what they do not have.
          </p>
          <div className="form-grid">
            {x.lines.map((l, i) => (
              <Fragment key={i}>
                <Text
                  label={l.name}
                  hint={`They were asked for ${l.quantity}.`}
                  max={12}
                  value={v.prices[i]}
                  onChange={(p) =>
                    set({
                      prices: v.prices.map((old, at) => (at === i ? p : old)),
                    })
                  }
                />
              </Fragment>
            ))}
            <Field label="Delivery, Days">
              <input
                type="number"
                min={0}
                max={730}
                value={v.days}
                onChange={(e) => set({ days: e.target.value })}
              />
            </Field>
            <Text
              label="Valid Until"
              type="date"
              value={v.validUntil}
              onChange={(validUntil) => set({ validUntil })}
            />
          </div>
          <Text
            label="Note"
            max={1000}
            value={v.note}
            onChange={(note) => set({ note })}
          />
        </>
      )}
    </EditDialog>
  );
}

function AskDialog({
  canMail,
  onClose,
}: {
  canMail: boolean;
  onClose: () => void;
}) {
  const orders = useOrders(),
    list = orders.data?.suppliers ?? [],
    parts = orders.data?.parts ?? [],
    [links, setLinks] = useState<PriceLink[] | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [v, setV] = useState({
      items: "",
      note: "",
      answerBy: addDays(today(), 7),
      suppliers: [] as string[],
      emails: {} as Record<string, string>,
    });
  if (links)
    return (
      <Modal
        title="The Suppliers Were Asked"
        onClose={onClose}
        medium
        closeOnBackdrop={false}
      >
        <p>
          Each one has a private page for their prices. The addresses are shown
          only once.
        </p>
        {links.map((l) => (
          <div key={l.supplierId}>
            <CopyLine label={l.supplier} value={l.url} />
            <p className="muted small">
              {l.mailed
                ? "The email went out."
                : "No email went out. Send this address yourself."}
            </p>
          </div>
        ))}
        <div className="form-actions">
          <button type="button" className="primary" onClick={onClose}>
            Done
          </button>
        </div>
      </Modal>
    );
  return (
    <Modal title="Ask for Prices" onClose={onClose} medium>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setError("");
          if (!v.suppliers.length)
            return setError("Choose at least one supplier.");
          setBusy(true);
          try {
            const lines = listOf(v.items).map((l) => ({
              ...l,
              partId: parts.find((p) => p.name === l.name)?.id ?? "",
            }));
            const out = await sendTo<{ links: PriceLink[] }>("price-requests", {
              lines,
              note: v.note,
              answerBy: v.answerBy,
              suppliers: v.suppliers,
              emails: Object.fromEntries(
                Object.entries(v.emails).filter(
                  ([id, to]) => to.trim() && v.suppliers.includes(id),
                ),
              ),
            });
            setLinks(out.links);
            changed();
          } catch (x) {
            setError(message(x));
          }
          setBusy(false);
        }}
      >
        <Text
          label="What You Need"
          required
          rows={4}
          max={8000}
          placeholder={"6 NVMe disk 3.84 TB\n6 Drive caddy"}
          hint="One on each line, quantity first."
          value={v.items}
          onChange={(items) => setV({ ...v, items })}
        />
        <fieldset className="bz-share">
          <legend>Suppliers</legend>
          {list.length === 0 && (
            <p className="muted">
              Add companies of the kind Supplier under Companies first.
            </p>
          )}
          {list.map((s) => {
            const on = v.suppliers.includes(s.id);
            return (
              <Fragment key={s.id}>
                <Check
                  label={s.name}
                  checked={on}
                  onChange={(add) =>
                    setV({
                      ...v,
                      suppliers: add
                        ? [...v.suppliers, s.id]
                        : v.suppliers.filter((x) => x !== s.id),
                    })
                  }
                />
                {on && canMail && (
                  <input
                    type="email"
                    aria-label={"Email address of " + s.name}
                    placeholder="Email address, or empty"
                    maxLength={254}
                    value={v.emails[s.id] ?? ""}
                    onChange={(e) =>
                      setV({
                        ...v,
                        emails: { ...v.emails, [s.id]: e.target.value },
                      })
                    }
                  />
                )}
              </Fragment>
            );
          })}
        </fieldset>
        <Text
          label="Answer By"
          type="date"
          required
          value={v.answerBy}
          onChange={(answerBy) => setV({ ...v, answerBy })}
        />
        <Text
          label="Note to Them"
          max={2000}
          rows={2}
          value={v.note}
          onChange={(note) => setV({ ...v, note })}
        />
        <ErrorBox error={error} />
        <div className="form-actions">
          <button
            type="submit"
            className="primary"
            disabled={busy || !list.length}
          >
            Ask Suppliers
          </button>
        </div>
      </form>
    </Modal>
  );
}
