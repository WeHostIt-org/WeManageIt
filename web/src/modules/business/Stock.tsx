// Business's Stock (#Business%20stock): spare parts, where they are, and
// where they went (docs/BUSINESS.md).
import { useDeferredValue, useState } from "react";
import { ClipboardList, Minus, Plus } from "lucide-react";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Choice, Combobox, SuggestInput } from "../../components/Combobox";
import { ListState } from "../../components/ListState";
import {
  Empty,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { MetricStrip, Status } from "../../components/workspace";
import type { InventoryPage } from "../inventory/types";
import { pageHash } from "./model";
import {
  cost,
  plain,
  type PartInput,
  type PartLog,
  type StockPart,
  type StockParts,
} from "./money";
import { CompanyField } from "./moneyparts";
import { orderHash, SupplierField, useOrders } from "./Orders";
import { EditDialog, NoRight, Text, maxAge, useAddress, useMe } from "./parts";
import { sendTo } from "./staffparts";
import "./business.css";

type Open = "add" | "count" | "use" | { edit: StockPart } | { log: StockPart };

export default function BusinessStock() {
  const me = useMe(),
    at = useAddress("stock"),
    may = me.data?.purchasing === "manage",
    read = useList<StockParts>(me.data?.purchasing ? "/business/parts" : null, {
      maxAge,
      isEmpty: (d) => d.parts.length === 0,
    }),
    [open, setOpen] = useState<Open | null>(null),
    d = read.data,
    search = at.get("q").toLowerCase(),
    list = (d?.parts ?? []).filter((p) =>
      [p.name, p.place, p.supplier].join("\n").toLowerCase().includes(search),
    ),
    some = !!d?.parts.length;
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Stock"
        description="Spare parts, and when to buy more."
        action={
          may && (
            <div className="bz-actions">
              {some && (
                <button type="button" onClick={() => setOpen("count")}>
                  <ClipboardList size={16} aria-hidden="true" />
                  Count Stock
                </button>
              )}
              <button
                type="button"
                className={some ? undefined : "primary"}
                onClick={() => setOpen("add")}
              >
                <Plus size={16} aria-hidden="true" />
                Add Part
              </button>
              {some && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setOpen("use")}
                >
                  <Minus size={16} aria-hidden="true" />
                  Use a Part
                </button>
              )}
            </div>
          )
        }
      />
      {me.data?.purchasing === "" ? (
        <NoRight what="Stock" right="Read purchasing" />
      ) : (
        <ListState
          read={read}
          loading="Loading stock…"
          empty={
            <Empty
              title="No Parts Yet"
              action={
                may && (
                  <button type="button" onClick={() => setOpen("add")}>
                    Add Part
                  </button>
                )
              }
            >
              Add the disks, memory and cables you keep, with how many there
              should be at least.
            </Empty>
          }
        >
          {d && (
            <>
              <MetricStrip
                label="Stock"
                items={[
                  { label: "Parts", value: d.parts.length },
                  {
                    label: "Low",
                    value: d.low,
                    ...(d.low && {
                      level: "warning" as const,
                      note: "Buy more",
                    }),
                  },
                  {
                    label: "Value",
                    value: cost(d.value, d.currency),
                    detail: "Before tax",
                  },
                ]}
              />
              <div className="bz-bar bz-metrics">
                <input
                  type="search"
                  aria-label="Search stock"
                  placeholder="Search part, place or supplier"
                  value={at.get("q")}
                  onChange={(e) => at.set({ q: e.target.value })}
                />
              </div>
              {list.length === 0 ? (
                <Empty title="No Matches">Nothing fits what you wrote.</Empty>
              ) : (
                <TableWrap label="Stock" className="bz-table">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Part</th>
                        <th scope="col">Place</th>
                        <th scope="col" className="num">
                          In Stock
                        </th>
                        <th scope="col" className="num">
                          Keep at Least
                        </th>
                        <th scope="col">State</th>
                        <th scope="col">
                          <span className="sr-only">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {list.map((p) => (
                        <tr key={p.id}>
                          <th scope="row">
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => setOpen({ log: p })}
                            >
                              {p.name}
                            </button>
                            <small>
                              {[p.supplier, cost(p.price, d.currency) + " each"]
                                .filter(Boolean)
                                .join(", ")}
                            </small>
                          </th>
                          <td>{p.place || "—"}</td>
                          <td className="num">{p.count}</td>
                          <td className="num">{p.keep}</td>
                          <td>
                            <Status tone={p.low ? "warn" : "good"}>
                              {p.low ? "Low" : "Enough"}
                            </Status>
                          </td>
                          <td>
                            {p.orderId ? (
                              <a href={orderHash(p.orderId)}>
                                {p.onOrder} on{" "}
                                {p.order || "a purchase not ordered yet"}
                              </a>
                            ) : (
                              p.low && (
                                <button
                                  type="button"
                                  aria-label={"Order more " + p.name}
                                  onClick={() =>
                                    (location.hash = pageHash("purchasing", {
                                      part: p.id,
                                    }))
                                  }
                                >
                                  Order More
                                </button>
                              )
                            )}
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
      {open === "add" ||
      (typeof open === "object" && open && "edit" in open) ? (
        <PartDialog
          part={typeof open === "object" ? open.edit : undefined}
          places={[
            ...new Set((d?.parts ?? []).map((p) => p.place).filter(Boolean)),
          ]}
          onClose={() => setOpen(null)}
        />
      ) : open === "count" && d ? (
        <CountDialog parts={d.parts} onClose={() => setOpen(null)} />
      ) : open === "use" && d ? (
        <UseDialog
          parts={d.parts}
          customers={!!me.data?.customers}
          onClose={() => setOpen(null)}
        />
      ) : (
        typeof open === "object" &&
        open &&
        "log" in open && (
          <LogDialog
            of={open.log}
            onEdit={may ? () => setOpen({ edit: open.log }) : undefined}
            onClose={() => setOpen(null)}
          />
        )
      )}
    </>
  );
}

function PartDialog({
  part: p,
  places,
  onClose,
}: {
  part?: StockPart;
  places: string[];
  onClose: () => void;
}) {
  const orders = useOrders(),
    start: PartInput = {
      name: p?.name ?? "",
      place: p?.place ?? "",
      keep: p?.keep ?? 0,
      price: p ? plain(p.price) : "",
      supplierId: p?.supplierId ?? "",
      count: p?.count ?? 0,
      revision: p?.revision ?? 0,
    };
  return (
    <EditDialog
      title={p ? "Edit " + p.name : "Add Part"}
      saveLabel={p ? "Save" : "Add Part"}
      start={start}
      save={(v) => (p ? sendTo("parts/" + p.id, v, "PUT") : sendTo("parts", v))}
      remove={
        p && {
          label: "Remove Part",
          body: "It leaves the list. What it was used for stays known.",
          run: () => sendTo("parts/" + p.id, undefined, "DELETE"),
        }
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Text
            label="Name"
            required
            max={160}
            placeholder="NVMe disk 3.84 TB"
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <div className="form-grid">
            <Field label="Place">
              <SuggestInput
                value={v.place}
                maxLength={120}
                suggestions={places}
                onChange={(e) => set({ place: e.target.value })}
              />
            </Field>
            {!p && (
              <Field label="In Stock Now">
                <input
                  type="number"
                  min={0}
                  max={1000000}
                  value={v.count}
                  onChange={(e) => set({ count: Number(e.target.value) })}
                />
              </Field>
            )}
            <Field label="Keep at Least">
              <input
                type="number"
                min={0}
                max={1000000}
                value={v.keep}
                onChange={(e) => set({ keep: Number(e.target.value) })}
              />
            </Field>
            <Text
              label="Price of One"
              hint="Receiving an order updates it."
              max={12}
              placeholder="0"
              value={v.price}
              onChange={(price) => set({ price })}
            />
            <SupplierField
              value={v.supplierId}
              suppliers={orders.data?.suppliers ?? []}
              none="None"
              onChange={(supplierId) => set({ supplierId })}
            />
          </div>
        </>
      )}
    </EditDialog>
  );
}

function CountDialog({
  parts,
  onClose,
}: {
  parts: StockPart[];
  onClose: () => void;
}) {
  const places = [...new Set(parts.map((p) => p.place))].sort();
  return (
    <EditDialog
      title="Count Stock"
      saveLabel="Save Count"
      start={{
        place: places.length > 1 ? places[0] : "",
        note: "",
        counts: Object.fromEntries(parts.map((p) => [p.id, String(p.count)])),
      }}
      save={(v) =>
        sendTo("parts/count", {
          note: v.note,
          // Only what differs is a change; the rest was right.
          counts: parts
            .filter((p) => v.counts[p.id] !== "" && +v.counts[p.id] !== p.count)
            .map((p) => ({ id: p.id, was: p.count, count: +v.counts[p.id] })),
        })
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          {places.length > 1 && (
            <Field label="Place">
              <select
                value={v.place}
                onChange={(e) => set({ place: e.target.value })}
              >
                {places.map((p) => (
                  <option key={p} value={p}>
                    {p || "No Place"}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <div className="form-grid">
            {parts
              .filter((p) => places.length < 2 || p.place === v.place)
              .map((p) => (
                <Field
                  key={p.id}
                  label={p.name}
                  hint={`The list says ${p.count}.`}
                >
                  <input
                    type="number"
                    min={0}
                    max={1000000}
                    value={v.counts[p.id]}
                    onChange={(e) =>
                      set({ counts: { ...v.counts, [p.id]: e.target.value } })
                    }
                  />
                </Field>
              ))}
          </div>
          <Text
            label="Note"
            max={300}
            value={v.note}
            onChange={(note) => set({ note })}
          />
        </>
      )}
    </EditDialog>
  );
}

function UseDialog({
  parts,
  customers,
  onClose,
}: {
  parts: StockPart[];
  customers: boolean;
  onClose: () => void;
}) {
  const there = parts.filter((p) => p.count > 0);
  return (
    <EditDialog
      title="Use a Part"
      saveLabel="Take From Stock"
      start={{ part: "", count: 1, assetId: "", companyId: "", note: "" }}
      save={({ part, ...v }) => {
        if (!part) throw new Error("Choose a part.");
        return sendTo(`parts/${part}/use`, v);
      }}
      onClose={onClose}
    >
      {(v, set) => {
        const p = parts.find((x) => x.id === v.part);
        return (
          <>
            <div className="form-grid">
              <Field label="Part" required>
                <Choice
                  value={v.part}
                  options={[
                    { value: "", label: "Choose one" },
                    ...there.map((x) => ({
                      value: x.id,
                      label: x.name,
                      detail: [x.place, x.count + " in stock"]
                        .filter(Boolean)
                        .join(", "),
                    })),
                  ]}
                  onChange={(part) => set({ part })}
                />
              </Field>
              <Field label="How Many">
                <input
                  type="number"
                  required
                  min={1}
                  max={p?.count}
                  value={v.count || ""}
                  onChange={(e) => set({ count: Number(e.target.value) })}
                />
              </Field>
            </div>
            <ServerField onChange={(assetId) => set({ assetId })} />
            {customers && (
              <CompanyField
                label="For Customer"
                none="Whoever the Server Belongs To"
                value={v.companyId}
                onChange={(companyId) => set({ companyId })}
              />
            )}
            <Text
              label="Note"
              max={300}
              required={!v.assetId && !v.companyId}
              value={v.note}
              onChange={(note) => set({ note })}
            />
          </>
        );
      }}
    </EditDialog>
  );
}

/** ServerField finds a server in the inventory by its name. */
function ServerField({ onChange }: { onChange: (id: string) => void }) {
  const [text, setText] = useState(""),
    [picked, setPicked] = useState(""),
    q = useDeferredValue(text),
    read = useList<InventoryPage>(
      "/inventory/assets?" +
        new URLSearchParams([
          ["q", q],
          ["limit", "20"],
          ["kind", "server"],
          ["kind", "cluster"],
        ]),
      { maxAge, keep: "business-part-servers" },
    ),
    list = read.data?.items ?? [];
  return (
    <Field label="For Which Server">
      <Combobox
        text={text}
        placeholder="Type a name"
        selected={picked}
        options={list.map((a) => ({
          value: a.id,
          label: a.name,
          detail: a.location,
        }))}
        onText={(t) => {
          setText(t);
          setPicked("");
          onChange("");
        }}
        onPick={(id) => {
          setText(list.find((a) => a.id === id)?.name ?? "");
          setPicked(id);
          onChange(id);
        }}
      />
    </Field>
  );
}

const did: Record<PartLog["what"], string> = {
  added: "Added",
  received: "Received",
  used: "Used",
  counted: "Counted",
};

function LogDialog({
  of: p,
  onEdit,
  onClose,
}: {
  of: StockPart;
  onEdit?: () => void;
  onClose: () => void;
}) {
  const read = useList<{ log: PartLog[] }>("/business/parts/" + p.id, {
    maxAge: 0,
    isEmpty: (d) => d.log.length === 0,
  });
  return (
    <Modal title={p.name} onClose={onClose} medium>
      <p>
        {p.count} in stock{p.place && " at " + p.place}.
      </p>
      <ListState
        read={read}
        loading="Loading…"
        empty={<p className="muted">Nothing happened to it yet.</p>}
      >
        <ul className="bz-rows">
          {read.data?.log.map((l, i) => (
            <li key={i}>
              <div>
                {did[l.what]}
                {l.order && " with " + l.order}
                {l.asset && " for " + l.asset}
                {l.company && ` (${l.company})`}
                {l.note && ". " + l.note}
                <small>
                  {formatDateTime(l.at, {
                    dateStyle: "medium",
                    timeStyle: "short",
                  })}
                  , by {l.by}
                </small>
              </div>
              <b className="bz-end">
                {l.change > 0 ? "+" : l.change < 0 ? "−" : ""}
                {Math.abs(l.change)}
              </b>
            </li>
          ))}
        </ul>
      </ListState>
      <div className="form-actions">
        {onEdit && (
          <button type="button" onClick={onEdit}>
            Edit Part
          </button>
        )}
        <button type="button" className="primary" onClick={onClose}>
          Done
        </button>
      </div>
    </Modal>
  );
}
