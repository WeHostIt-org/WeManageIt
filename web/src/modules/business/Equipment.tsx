// Business's Equipment (#Business%20equipment): who has what, and what has
// to come back (docs/BUSINESS.md).
import { useState } from "react";
import { PackagePlus } from "lucide-react";
import { formatDateTime } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { Choice, SuggestInput } from "../../components/Combobox";
import { ListState } from "../../components/ListState";
import RowMenu from "../../components/RowMenu";
import {
  Empty,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { MetricStrip, Panel, Status } from "../../components/workspace";
import { MyEquipment } from "./MyPage";
import { day, pageHash, type Person } from "./model";
import { EditDialog, Text, maxAge, useAddress, useMe } from "./parts";
import {
  today,
  type Equipment,
  type EquipmentInput,
  type EquipmentLog,
} from "./staff";
import { Check, PersonField, sendTo, useAct, usePeople } from "./staffparts";
import "./business.css";

type Device = {
  id: string;
  name: string;
  kind: string;
  tag: string;
  warrantyOn: string;
};
type Open = { what: "edit" | "hand" | "back" | "log"; of: Equipment };

export default function BusinessEquipment() {
  const me = useMe(),
    manage = me.data?.people === "manage",
    at = useAddress("equipment"),
    show = at.get("show"),
    search = at.get("q").toLowerCase(),
    read = useList<{ items: Equipment[] }>(
      manage ? "/business/equipment" : null,
      { maxAge, isEmpty: (d) => d.items.length === 0 },
    ),
    people = usePeople(manage),
    act = useAct(),
    [adding, setAdding] = useState(false),
    [open, setOpen] = useState<Open | null>(null),
    now = today(),
    all = read.data?.items ?? [],
    here = all.filter((e) => !e.retiredOn),
    late = here.filter((e) => e.personId && e.dueOn && e.dueOn < now),
    list = (
      show === "retired"
        ? all.filter((e) => e.retiredOn)
        : show === "shelf"
          ? here.filter((e) => !e.personId)
          : show === "out"
            ? here.filter((e) => e.personId)
            : here
    ).filter((e) =>
      [e.name, e.tag, e.kind, e.serial, e.person]
        .join("\n")
        .toLowerCase()
        .includes(search),
    );
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Equipment"
        description="Who has what, and what has to come back."
        action={
          manage && (
            <button
              type="button"
              className="primary"
              onClick={() => setAdding(true)}
            >
              <PackagePlus size={16} aria-hidden="true" />
              Add Item
            </button>
          )
        }
      />
      {act.says}
      {me.data && !manage && me.data.self && <MyEquipment act={act} />}
      {me.data && !manage && !me.data.self && (
        <Empty title="Your Account Is Not in the Directory">
          Ask someone who manages people to add it. Then your equipment is here.
        </Empty>
      )}
      {manage && (
        <ListState
          read={read}
          loading="Loading equipment…"
          empty={
            <Empty
              title="No Equipment Yet"
              action={
                <button type="button" onClick={() => setAdding(true)}>
                  Add Item
                </button>
              }
            >
              Add laptops, phones and keys, or take them from the inventory.
            </Empty>
          }
        >
          <MetricStrip
            label="Equipment"
            items={[
              { label: "Items", value: here.length },
              {
                label: "Handed Out",
                value: here.filter((e) => e.personId).length,
              },
              {
                label: "On the Shelf",
                value: here.filter((e) => !e.personId).length,
              },
              {
                label: "Should Be Back",
                value: late.length,
                ...(late.length && {
                  level: "warning" as const,
                  note: "Late",
                }),
              },
            ]}
          />
          <div className="bz-bar bz-metrics">
            <input
              type="search"
              aria-label="Search equipment"
              placeholder="Search name, tag or person"
              value={at.get("q")}
              onChange={(e) => at.set({ q: e.target.value })}
            />
            <select
              aria-label="Show"
              value={show}
              onChange={(e) => at.set({ show: e.target.value })}
            >
              <option value="">In Use and on the Shelf</option>
              <option value="out">Handed Out</option>
              <option value="shelf">On the Shelf</option>
              <option value="retired">Retired</option>
            </select>
          </div>
          {list.length === 0 ? (
            <Empty title="No Matches">Nothing fits what you chose.</Empty>
          ) : (
            <TableWrap label="Equipment" className="bz-table">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Item</th>
                    <th scope="col">Tag</th>
                    <th scope="col">With</th>
                    <th scope="col">Warranty Ends</th>
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {list.map((e) => (
                    <tr key={e.id}>
                      <th scope="row">
                        {e.name}
                        <small>
                          {[e.kind, e.serial].filter(Boolean).join(", ")}
                        </small>
                      </th>
                      <td>{e.tag || "—"}</td>
                      <td>
                        <With of={e} now={now} />
                      </td>
                      <td>
                        {e.warrantyOn ? (
                          e.warrantyOn < now ? (
                            <Status tone="warn">
                              {"Ended " + day(e.warrantyOn)}
                            </Status>
                          ) : (
                            day(e.warrantyOn)
                          )
                        ) : (
                          "—"
                        )}
                      </td>
                      <td>
                        <div className="bz-actions bz-line">
                          {!e.retiredOn && (
                            <button
                              type="button"
                              aria-label={
                                (e.personId ? "Take back " : "Hand out ") +
                                e.name
                              }
                              onClick={() =>
                                setOpen({
                                  what: e.personId ? "back" : "hand",
                                  of: e,
                                })
                              }
                            >
                              {e.personId ? "Take Back" : "Hand Out"}
                            </button>
                          )}
                          <RowMenu
                            label={e.name}
                            actions={[
                              {
                                label: "Edit",
                                onSelect: () =>
                                  setOpen({ what: "edit", of: e }),
                              },
                              {
                                label: "Who Had It",
                                onSelect: () => setOpen({ what: "log", of: e }),
                              },
                            ]}
                          />
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </ListState>
      )}
      {(adding || open?.what === "edit") && (
        <ItemDialog
          item={open?.of}
          kinds={[...new Set(all.map((e) => e.kind).filter(Boolean))]}
          onClose={() => {
            setAdding(false);
            setOpen(null);
          }}
        />
      )}
      {open?.what === "hand" && (
        <HandDialog
          item={open.of}
          people={people.data?.people}
          onClose={() => setOpen(null)}
        />
      )}
      {open?.what === "back" && (
        <BackDialog item={open.of} onClose={() => setOpen(null)} />
      )}
      {open?.what === "log" && (
        <LogDialog item={open.of} onClose={() => setOpen(null)} />
      )}
    </>
  );
}

function With({ of: e, now }: { of: Equipment; now: string }) {
  if (e.retiredOn)
    return <Status tone="neutral">{"Retired " + day(e.retiredOn)}</Status>;
  if (!e.personId) return <Status tone="good">On the Shelf</Status>;
  return (
    <>
      <a href={pageHash("directory", { person: e.personId })}>{e.person}</a>
      {e.dueOn &&
        (e.dueOn < now ? (
          <small>
            <Status tone="bad">{"Should be back since " + day(e.dueOn)}</Status>
          </small>
        ) : (
          <small>Back by {day(e.dueOn)}</small>
        ))}
      {e.confirming && !e.confirmedAt && <small>Not confirmed yet</small>}
    </>
  );
}

function ItemDialog({
  item: e,
  kinds,
  onClose,
}: {
  item?: Equipment;
  kinds: string[];
  onClose: () => void;
}) {
  const devices = useList<{ devices: Device[] }>(
      "/business/equipment/devices",
      { maxAge, isEmpty: () => false },
    ),
    start: EquipmentInput = {
      tag: e?.tag ?? "",
      kind: e?.kind ?? "",
      name: e?.name ?? "",
      serial: e?.serial ?? "",
      warrantyOn: e?.warrantyOn ?? "",
      notes: e?.notes ?? "",
      assetId: e?.assetId ?? "",
      retiredOn: e?.retiredOn ?? "",
      revision: e?.revision ?? 0,
    };
  return (
    <EditDialog
      title={e ? "Edit " + e.name : "Add Item"}
      start={start}
      save={(v) =>
        e ? sendTo("equipment/" + e.id, v, "PUT") : sendTo("equipment", v)
      }
      remove={
        e && {
          label: "Delete Item",
          body: "This also deletes who had it. For something thrown away or sold, set the day it was retired instead.",
          run: () => sendTo("equipment/" + e.id, undefined, "DELETE"),
        }
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          {(devices.data?.devices.length ?? 0) > 0 && (
            <Field
              label="From the Inventory"
              hint="Fills in what the inventory knows, and keeps a link to it."
            >
              <Choice
                value={v.assetId}
                options={[
                  { value: "", label: "None" },
                  ...(devices.data?.devices ?? []).map((d) => ({
                    value: d.id,
                    label: d.name,
                    detail: [d.kind, d.tag].filter(Boolean).join(", "),
                  })),
                ]}
                onChange={(assetId) => {
                  const d = devices.data?.devices.find((x) => x.id === assetId);
                  set({
                    assetId,
                    ...(d && {
                      name: v.name || d.name,
                      kind: v.kind || d.kind,
                      tag: v.tag || d.tag,
                      warrantyOn: v.warrantyOn || d.warrantyOn,
                    }),
                  });
                }}
              />
            </Field>
          )}
          <Text
            label="Name"
            required
            value={v.name}
            onChange={(name) => set({ name })}
          />
          <div className="form-grid">
            <Field label="Kind">
              <SuggestInput
                value={v.kind}
                maxLength={60}
                suggestions={[
                  ...new Set([...kinds, "Laptop", "Phone", "Screen", "Key"]),
                ]}
                onChange={(x) => set({ kind: x.target.value })}
              />
            </Field>
            <Text
              label="Tag"
              max={60}
              hint="The label on it."
              value={v.tag}
              onChange={(tag) => set({ tag })}
            />
            <Text
              label="Serial Number"
              value={v.serial}
              onChange={(serial) => set({ serial })}
            />
            <Text
              label="Warranty Ends"
              type="date"
              value={v.warrantyOn}
              onChange={(warrantyOn) => set({ warrantyOn })}
            />
          </div>
          <Text
            label="Notes"
            rows={3}
            max={2000}
            value={v.notes}
            onChange={(notes) => set({ notes })}
          />
          {e && !e.personId && (
            <Text
              label="Retired On"
              type="date"
              hint="The day it was thrown away or sold."
              value={v.retiredOn}
              onChange={(retiredOn) => set({ retiredOn })}
            />
          )}
        </>
      )}
    </EditDialog>
  );
}

function HandDialog({
  item: e,
  people,
  onClose,
}: {
  item: Equipment;
  people?: Person[];
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={"Hand Out " + e.name}
      saveLabel="Hand Out"
      start={{ personId: "", dueOn: "", confirm: true, note: "" }}
      save={(v) => {
        if (!v.personId) throw new Error("Choose who gets it.");
        return sendTo(`equipment/${e.id}/hand`, v);
      }}
      onClose={onClose}
    >
      {(v, set) => {
        const to = people?.find((p) => p.id === v.personId);
        return (
          <>
            <PersonField
              label="To"
              required
              people={people}
              value={v.personId}
              onChange={(personId) => set({ personId })}
            />
            <Text
              label="Comes Back On"
              type="date"
              hint="Empty is their last day here."
              value={v.dueOn}
              onChange={(dueOn) => set({ dueOn })}
            />
            {(!to || to.userId) && (
              <Check
                label="Ask them to confirm that they received it"
                checked={v.confirm}
                onChange={(confirm) => set({ confirm })}
              />
            )}
            <Text
              label="Note"
              max={300}
              value={v.note}
              onChange={(note) => set({ note })}
            />
          </>
        );
      }}
    </EditDialog>
  );
}

function BackDialog({
  item: e,
  onClose,
}: {
  item: Equipment;
  onClose: () => void;
}) {
  return (
    <EditDialog
      title={"Take Back " + e.name}
      saveLabel="Take Back"
      start={{ note: "" }}
      save={(v) => sendTo(`equipment/${e.id}/return`, v)}
      onClose={onClose}
    >
      {(v, set) => (
        <Text
          label="How It Came Back"
          max={300}
          placeholder="With its charger"
          value={v.note}
          onChange={(note) => set({ note })}
        />
      )}
    </EditDialog>
  );
}

const did = {
  handed: "Got it",
  confirmed: "Confirmed",
  returned: "Returned it",
};

function LogDialog({
  item: e,
  onClose,
}: {
  item: Equipment;
  onClose: () => void;
}) {
  const read = useList<{ log: EquipmentLog[] }>("/business/equipment/" + e.id, {
    maxAge: 0,
    isEmpty: (d) => d.log.length === 0,
  });
  return (
    <Modal title={"Who Had " + e.name} onClose={onClose} medium>
      <ListState
        read={read}
        loading="Loading…"
        empty={<p className="muted">Nobody had it yet.</p>}
      >
        <ul className="bz-reports">
          {read.data?.log.map((l, i) => (
            <li key={i}>
              {l.person || "Someone who was deleted"}: {did[l.what]}
              <small>
                {formatDateTime(l.at)}, by {l.by}
                {l.note && `. ${l.note}`}
              </small>
            </li>
          ))}
        </ul>
      </ListState>
    </Modal>
  );
}

/** EquipmentPanel is what someone has, on their page. */
export function EquipmentPanel({ person }: { person: Person }) {
  const read = useList<{ items: Equipment[] }>(
    "/business/equipment?person=" + person.id,
    { maxAge, isEmpty: (d) => d.items.length === 0 },
  );
  return (
    <Panel
      title="Equipment"
      action={<a href={pageHash("equipment", { show: "shelf" })}>Hand Out</a>}
    >
      <ListState
        read={read}
        loading="Loading equipment…"
        empty={<p className="muted">Nothing was handed to them.</p>}
      >
        <ul className="bz-reports">
          {read.data?.items.map((e) => (
            <li key={e.id}>
              {e.name}
              <small>
                {[e.tag, e.dueOn && "back by " + day(e.dueOn)]
                  .filter(Boolean)
                  .join(", ")}
              </small>
            </li>
          ))}
        </ul>
      </ListState>
    </Panel>
  );
}
