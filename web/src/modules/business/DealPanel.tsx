// A company's deals on its page, and the form every page edits one with.
import { useState } from "react";
import { Plus } from "lucide-react";
import { api } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { ListState } from "../../components/ListState";
import { Field } from "../../components/ui";
import { Panel } from "../../components/workspace";
import {
  cents,
  money,
  pageHash,
  perText,
  stages,
  type Deal,
  type DealInput,
  type DealList,
  type Overview,
  type Per,
  type Ref,
  type Stage,
} from "./model";
import { OwnInputs, useFields } from "./Fields";
import { sent } from "./ownfields";
import { EditDialog, Text, maxAge } from "./parts";

export const useDeals = (company = "", on = true) =>
  useList<DealList>(
    on ? "/business/deals" + (company && "?company=" + company) : null,
    { maxAge, isEmpty: (d) => d.deals.length === 0 },
  );

export const dealWorth = (d: Pick<Deal, "value" | "per">, currency: string) =>
  `${money(cents(d.value), currency)} ${perText[d.per]}`;

/** inputOf is a deal as it is sent back. */
export const inputOf = (d: Deal): DealInput => ({
  companyId: d.companyId,
  name: d.name,
  stage: d.stage,
  value: d.value,
  per: d.per,
  nextStep: d.nextStep,
  expectedOn: d.expectedOn,
  ownerId: d.ownerId,
  notes: d.notes,
  fields: d.fields,
  revision: d.revision,
});

export default function DealPanel({
  company,
  me,
}: {
  company: Ref;
  me?: Overview;
}) {
  const read = useDeals(company.id),
    may = me?.customers === "manage",
    [editing, setEditing] = useState<Deal | "new" | null>(null);
  return (
    <Panel
      title="Deals"
      action={
        may && (
          <button type="button" onClick={() => setEditing("new")}>
            <Plus size={16} aria-hidden="true" />
            Add Deal
          </button>
        )
      }
    >
      <ListState
        read={read}
        loading="Loading deals…"
        empty={<p className="muted">No open deals.</p>}
      >
        <ul className="bz-parts">
          {read.data?.deals.map((d) => (
            <li key={d.id}>
              <span>
                {may ? (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => setEditing(d)}
                  >
                    {d.name}
                  </button>
                ) : (
                  d.name
                )}
              </span>
              <b>{stages.find(([s]) => s === d.stage)?.[1]}</b>
              <small>
                {[dealWorth(d, read.data!.currency), d.nextStep]
                  .filter(Boolean)
                  .join(". ")}
              </small>
            </li>
          ))}
        </ul>
      </ListState>
      <p className="muted small">
        <a href={pageHash("deals")}>All Deals</a>
      </p>
      {editing && (
        <DealDialog
          deal={editing === "new" ? null : editing}
          company={company}
          currency={read.data?.currency ?? ""}
          me={me}
          onClose={() => setEditing(null)}
        />
      )}
    </Panel>
  );
}

export function DealDialog({
  deal: d,
  company,
  companies,
  currency,
  me,
  onClose,
}: {
  deal: Deal | null;
  company?: Ref;
  /** companies are those to choose from, when none is given. */
  companies?: Ref[];
  currency: string;
  me?: Overview;
  onClose: () => void;
}) {
  // Someone who has left, and an archived company, stay until they change.
  const keep = (list: Ref[], id = "", name = "") =>
    !id || list.some((x) => x.id === id) ? list : [...list, { id, name }];
  const own = useFields("deal"),
    owners = keep(me?.owners ?? [], d?.ownerId, d?.owner);
  return (
    <EditDialog<DealInput>
      title={d ? "Edit " + d.name : "Add Deal"}
      start={
        d
          ? inputOf(d)
          : {
              companyId: company?.id ?? "",
              name: "",
              stage: "new",
              value: "",
              per: "month",
              nextStep: "",
              expectedOn: "",
              ownerId: "",
              notes: "",
              fields: {},
              revision: 0,
            }
      }
      save={(input) => {
        const v = { ...input, fields: sent(own, input.fields) };
        return d
          ? api("/business/deals/" + d.id, "PUT", v)
          : api("/business/deals", "POST", v);
      }}
      remove={
        d
          ? {
              label: "Delete Deal",
              body: "To keep it for later, choose Lost instead.",
              run: () => api("/business/deals/" + d.id, "DELETE"),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Text
            label="What They Want"
            required
            value={v.name}
            onChange={(name) => set({ name })}
          />
          {!company && (
            <Field label="Company" required>
              <Choice
                value={v.companyId}
                options={[
                  { value: "", label: "Choose one" },
                  ...keep(companies ?? [], d?.companyId, d?.company).map(
                    (c) => ({ value: c.id, label: c.name }),
                  ),
                ]}
                onChange={(companyId) => set({ companyId })}
              />
            </Field>
          )}
          <div className="form-grid">
            <Text
              label={currency ? `Value in ${currency}` : "Value"}
              value={v.value}
              placeholder="0"
              max={15}
              onChange={(value) => set({ value })}
            />
            <Field label="Paid">
              <select
                value={v.per}
                onChange={(e) => set({ per: e.target.value as Per })}
              >
                <option value="month">Every Month</option>
                <option value="year">Every Year</option>
                <option value="once">Once</option>
              </select>
            </Field>
            <Field
              label="Stage"
              hint={
                v.stage === "agreed"
                  ? "A prospect becomes a customer."
                  : undefined
              }
            >
              <select
                value={v.stage}
                onChange={(e) => set({ stage: e.target.value as Stage })}
              >
                {stages.map(([s, label]) => (
                  <option key={s} value={s}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label="Looked After By"
              hint={owners.length ? undefined : "Add people first."}
            >
              <Choice
                value={v.ownerId}
                disabled={!owners.length}
                options={[
                  { value: "", label: "Nobody" },
                  ...owners.map((o) => ({ value: o.id, label: o.name })),
                ]}
                onChange={(ownerId) => set({ ownerId })}
              />
            </Field>
          </div>
          <Text
            label="Next Step"
            max={200}
            placeholder="Call on Jan 6"
            value={v.nextStep}
            onChange={(nextStep) => set({ nextStep })}
          />
          <Text
            label="May Be Agreed On"
            type="date"
            value={v.expectedOn}
            onChange={(expectedOn) => set({ expectedOn })}
            hint="The month it counts for in the forecast."
          />
          <OwnInputs
            fields={own}
            values={v.fields}
            people={owners}
            onChange={(fields) => set({ fields })}
          />
          <Text
            label="Notes"
            rows={3}
            max={10000}
            value={v.notes}
            onChange={(notes) => set({ notes })}
          />
        </>
      )}
    </EditDialog>
  );
}
