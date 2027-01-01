// Business's Service Catalogue (#Business%20service%20catalogue): what you
// sell, and how quotes are numbered and approved (docs/BUSINESS.md).
import { useState } from "react";
import { Plus, Settings2 } from "lucide-react";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import {
  billedName,
  billedTexts,
  cash,
  cost,
  plain,
  type Billed,
  type SalesSettings,
  type Service,
  type ServiceInput,
} from "./money";
import { SeriesFields, useServices } from "./moneyparts";
import { EditDialog, NoRight, Text, useMe } from "./parts";
import { Check, PersonField, sendTo, usePeople } from "./staffparts";
import "./business.css";

export default function BusinessServices() {
  const me = useMe(),
    may = me.data?.contracts === "manage",
    read = useServices(!!me.data?.contracts),
    [open, setOpen] = useState<Service | "add" | "settings" | null>(null),
    d = read.data;
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Service Catalogue"
        description="What you sell, with prices and what each costs you."
        action={
          may && (
            <div className="bz-actions">
              <button type="button" onClick={() => setOpen("settings")}>
                <Settings2 size={16} aria-hidden="true" />
                Numbers and Terms
              </button>
              <button
                type="button"
                className="primary"
                onClick={() => setOpen("add")}
              >
                <Plus size={16} aria-hidden="true" />
                Add Service
              </button>
            </div>
          )
        }
      />
      {me.data?.contracts === "" ? (
        <NoRight
          what="the Service Catalogue"
          right="Read contracts and quotes"
        />
      ) : (
        <ListState
          read={read}
          loading="Loading services…"
          empty={
            <Empty
              title="No Services Yet"
              action={
                may && (
                  <button type="button" onClick={() => setOpen("add")}>
                    Add Service
                  </button>
                )
              }
            >
              Add what you sell once. Then quotes and contracts are a matter of
              choosing.
            </Empty>
          }
        >
          {d && (
            <TableWrap label="Services" className="bz-table">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Service</th>
                    <th scope="col">Billed</th>
                    <th scope="col" className="num">
                      Price
                    </th>
                    {d.costs && (
                      <>
                        <th scope="col" className="num">
                          Cost
                        </th>
                        <th scope="col" className="num">
                          Margin
                        </th>
                      </>
                    )}
                    <th scope="col" className="num">
                      In Contracts
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {d.services.map((s) => (
                    <tr key={s.id}>
                      <th scope="row">
                        {may ? (
                          <button
                            type="button"
                            className="text-button"
                            onClick={() => setOpen(s)}
                          >
                            {s.name}
                          </button>
                        ) : (
                          s.name
                        )}
                        {s.description && <small>{s.description}</small>}
                      </th>
                      <td>{billedName(s.billed)}</td>
                      <td className="num">{cost(s.price, d.currency)}</td>
                      {d.costs && (
                        <>
                          <td className="num">{cost(s.cost, d.currency)}</td>
                          <td className="num">{marginOf(s)}</td>
                        </>
                      )}
                      <td className="num">{plain(s.sold)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </ListState>
      )}
      {open === "settings" ? (
        <SettingsDialog onClose={() => setOpen(null)} />
      ) : (
        open && (
          <ServiceDialog
            service={open === "add" ? undefined : open}
            currency={d?.currency ?? ""}
            onClose={() => setOpen(null)}
          />
        )
      )}
    </>
  );
}

const marginOf = (s: Service) => {
  const price = cash(s.price);
  return price
    ? Math.round((Number(price - cash(s.cost)) / Number(price)) * 100) + "%"
    : "—";
};

function ServiceDialog({
  service: s,
  currency,
  onClose,
}: {
  service?: Service;
  currency: string;
  onClose: () => void;
}) {
  const start: ServiceInput = {
    name: s?.name ?? "",
    description: s?.description ?? "",
    billed: s?.billed ?? "month",
    price: s ? plain(s.price) : "",
    cost: s ? plain(s.cost) : "",
    servers: s?.servers ?? false,
    revision: s?.revision ?? 0,
  };
  return (
    <EditDialog
      title={s ? "Edit " + s.name : "Add Service"}
      saveLabel={s ? "Save" : "Add Service"}
      start={start}
      save={(v) =>
        s ? sendTo("services/" + s.id, v, "PUT") : sendTo("services", v)
      }
      remove={
        s && {
          label: "Remove Service",
          body: "It leaves the catalogue. Quotes and contracts that have it keep it.",
          run: () => sendTo("services/" + s.id, undefined, "DELETE"),
        }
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
          />
          <Text
            label="Description"
            rows={2}
            max={1000}
            value={v.description}
            onChange={(description) => set({ description })}
          />
          <div className="form-grid">
            <Text
              label={currency ? `Price in ${currency}` : "Price"}
              max={12}
              placeholder="0"
              value={v.price}
              onChange={(price) => set({ price })}
            />
            <Text
              label="Cost to You"
              hint="Customers never see it."
              max={12}
              placeholder="0"
              value={v.cost}
              onChange={(c) => set({ cost: c })}
            />
            <Field label="Billed">
              <select
                value={v.billed}
                onChange={(e) => set({ billed: e.target.value as Billed })}
              >
                {billedTexts.map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <Check
            label="Each one covers a server"
            detail="Contracts then compare how many are paid for with the servers they cover."
            checked={v.servers}
            onChange={(servers) => set({ servers })}
          />
          {s && (
            <p className="muted small">
              A new price is for new quotes. Contracts keep theirs.
            </p>
          )}
        </>
      )}
    </EditDialog>
  );
}

export function SettingsDialog({ onClose }: { onClose: () => void }) {
  const read = useList<SalesSettings>("/business/quotes/settings", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    me = useMe(),
    people = usePeople(!!me.data?.people),
    s = read.data;
  if (!s) return null;
  return (
    <EditDialog
      title="Numbers and Terms"
      start={{ ...s, mostDiscount: plain(s.mostDiscount) }}
      save={(v) => sendTo("quotes/settings", v, "PUT")}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Text
            label="Quotes and Orders Are From"
            required
            hint="Your company's name."
            value={v.sender}
            onChange={(sender) => set({ sender })}
          />
          <Text
            label="Its Address"
            rows={3}
            max={500}
            value={v.senderAddress}
            onChange={(senderAddress) => set({ senderAddress })}
          />
          <SeriesFields
            of="Quotes"
            value={v.series}
            least={s.series.next}
            onChange={(series) => set({ series })}
          />
          <p className="muted small">
            A quote gets its number when it is sent, so there are no gaps and no
            number is used twice.
          </p>
          <Field
            label="Terms Sent With Quotes"
            hint={
              v.terms.length
                ? undefined
                : "Write them under Policies and News first."
            }
          >
            <select
              value={v.termsId}
              onChange={(e) => set({ termsId: e.target.value })}
            >
              <option value="">None</option>
              {v.terms.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </select>
          </Field>
          <div className="form-grid">
            <Field label="Quotes Are Valid For, Days">
              <input
                type="number"
                required
                min={1}
                max={365}
                value={v.validDays}
                onChange={(e) => set({ validDays: Number(e.target.value) })}
              />
            </Field>
            <Text
              label="Discount That Needs Approval, %"
              max={6}
              hint="Anything above it."
              value={v.mostDiscount}
              onChange={(mostDiscount) => set({ mostDiscount })}
            />
            <Field label="Point Out a Margin Under, %">
              <input
                type="number"
                required
                min={0}
                max={100}
                value={v.leastMargin}
                onChange={(e) => set({ leastMargin: Number(e.target.value) })}
              />
            </Field>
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
        </>
      )}
    </EditDialog>
  );
}
