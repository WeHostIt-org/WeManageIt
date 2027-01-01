// Saved lists of companies, and changing many companies at once.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Choice } from "../../components/Combobox";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Status } from "../../components/workspace";
import { kindName, kinds, day, type Company, type Overview } from "./model";
import { EditDialog, Text, changed, maxAge } from "./parts";
import { ValueInput } from "./Fields";
import {
  termsText,
  valueText,
  type OwnField,
  type SavedList,
  type SavedListInput,
  type SavedLists,
} from "./ownfields";

export const useLists = (on = true) =>
  useList<SavedLists>(on ? "/business/lists" : null, {
    maxAge,
    isEmpty: () => false,
  });

/** ListDialog saves the filters and the order that are on the page. */
export function ListDialog({
  list,
  query,
  may,
  onSaved,
  onClose,
}: {
  /** list is the one to change, or null for a new one. */
  list: SavedList | null;
  query: string;
  may: boolean;
  onSaved: (list: SavedList | null) => void;
  onClose: () => void;
}) {
  return (
    <EditDialog<SavedListInput>
      title={list ? "Edit " + list.name : "Save This List"}
      saveLabel={list ? "Save" : "Save List"}
      start={{
        name: list?.name ?? "",
        shared: list?.shared ?? false,
        revision: list?.revision ?? 0,
        query,
      }}
      save={async (v) =>
        onSaved(
          await (list
            ? api<SavedList>("/business/lists/" + list.id, "PUT", v)
            : api<SavedList>("/business/lists", "POST", v)),
        )
      }
      remove={
        list
          ? {
              label: "Delete List",
              body: "The companies stay.",
              run: async () => {
                await api("/business/lists/" + list.id, "DELETE");
                onSaved(null);
              },
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            {list
              ? "It takes the filters and the order that are on the page now."
              : "It keeps the filters and the order, not the companies. New ones that fit appear by themselves."}
          </p>
          <Text
            label="Name"
            required
            max={60}
            value={v.name}
            onChange={(name) => set({ name })}
          />
          {may && (
            <Field label="Who Sees It">
              <select
                value={v.shared ? "all" : "me"}
                onChange={(e) => set({ shared: e.target.value === "all" })}
              >
                <option value="me">Only You</option>
                <option value="all">Everyone Who Sees Companies</option>
              </select>
            </Field>
          )}
        </>
      )}
    </EditDialog>
  );
}

type BulkRow = {
  id: string;
  name: string;
  before: string;
  after: string;
  action: "change" | "same" | "error";
  message: string;
};
type BulkResult = { rows: BulkRow[]; change: number; same: number };

/** BulkDialog changes one thing of the chosen companies, and says first
 * what that does to each. */
export function BulkDialog({
  chosen,
  fields,
  me,
  onDone,
  onClose,
}: {
  chosen: Company[];
  fields: OwnField[];
  me?: Overview;
  onDone: (said: string) => void;
  onClose: () => void;
}) {
  const owners = me?.owners ?? [],
    [what, setWhat] = useState("owner"),
    [value, setValue] = useState(""),
    [plan, setPlan] = useState<BulkResult | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    own = fields.find((f) => f.id === what),
    ids = chosen.map((c) => c.id),
    several = own?.kind === "many";
  const show = (v: string) =>
    own
      ? valueText(own, v, owners) || "Not filled in"
      : what === "owner"
        ? (owners.find((o) => o.id === v)?.name ??
          chosen.find((c) => c.ownerId === v && v)?.owner ??
          "Nobody")
        : what === "kind"
          ? kindName(v as Company["kind"])
          : what === "terms"
            ? termsText(Number(v))
            : day(v) || "No day";
  // What it would do is asked again once the person stops writing.
  const key = ids.join();
  useEffect(() => {
    setPlan(null);
    setError("");
    let on = true;
    const wait = setTimeout(() => {
      api<BulkResult>("/business/companies/bulk", "POST", {
        ids: key.split(","),
        field: what,
        value,
        apply: false,
      }).then(
        (r) => on && setPlan(r),
        (e) => on && setError(message(e)),
      );
    }, 300);
    return () => {
      on = false;
      clearTimeout(wait);
    };
  }, [key, what, value]);
  const apply = async () => {
    setBusy(true);
    try {
      const did = await api<BulkResult>("/business/companies/bulk", "POST", {
        ids,
        field: what,
        value,
        apply: true,
      });
      changed();
      onDone(
        `${did.change} ${did.change === 1 ? "company was" : "companies were"} changed. You can undo it for 14 days under Past Imports.`,
      );
      onClose();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  };
  const n = plan?.change ?? 0;
  return (
    <Modal
      title={`Change ${chosen.length} ${chosen.length === 1 ? "Company" : "Companies"}`}
      onClose={onClose}
      medium
    >
      <div className="form-grid">
        <Field label="Field">
          <select
            value={what}
            onChange={(e) => {
              setWhat(e.target.value);
              setValue({ kind: "customer", terms: "30" }[e.target.value] ?? "");
            }}
          >
            <option value="owner">Looked After By</option>
            <option value="kind">Kind</option>
            <option value="since">Since</option>
            <option value="terms">Payment Terms</option>
            {fields.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </Field>
        {!several && (
          <Field
            label="New Value"
            hint={what === "terms" ? "Days to pay an invoice." : undefined}
          >
            {own ? (
              <ValueInput
                field={own}
                value={value}
                people={owners}
                onChange={setValue}
              />
            ) : what === "owner" ? (
              <Choice
                value={value}
                options={[
                  { value: "", label: "Nobody" },
                  ...owners.map((o) => ({ value: o.id, label: o.name })),
                ]}
                onChange={setValue}
              />
            ) : what === "kind" ? (
              <select value={value} onChange={(e) => setValue(e.target.value)}>
                {kinds.map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            ) : (
              <input
                type={what === "since" ? "date" : "number"}
                min={what === "terms" ? 0 : undefined}
                max={what === "terms" ? 365 : undefined}
                value={value}
                onChange={(e) => setValue(e.target.value)}
              />
            )}
          </Field>
        )}
      </div>
      {several && own && (
        <fieldset className="bz-share bz-many">
          <legend>New Value</legend>
          {own.choices.map((c) => {
            const now = value.split(",").filter(Boolean);
            return (
              <label key={c.id}>
                <input
                  type="checkbox"
                  checked={now.includes(c.id)}
                  onChange={(e) =>
                    setValue(
                      (e.target.checked
                        ? [...now, c.id]
                        : now.filter((x) => x !== c.id)
                      ).join(","),
                    )
                  }
                />
                {c.name}
              </label>
            );
          })}
        </fieldset>
      )}
      <ErrorBox error={error} />
      {plan ? (
        <ul className="bz-rows bz-scroll">
          {plan.rows.map((r) => (
            <li key={r.id}>
              <div>
                <b>{r.name}</b>
                <small>
                  {r.action === "same"
                    ? `${show(r.before)}, stays the same`
                    : `${show(r.before)} becomes ${show(r.after)}`}
                </small>
              </div>
              <Status tone={r.action === "same" ? "neutral" : "good"}>
                {r.action === "same" ? "No Change" : "Changes"}
              </Status>
            </li>
          ))}
        </ul>
      ) : (
        !error && <p className="muted">Checking what it does…</p>
      )}
      <p className="muted small">
        You can undo it for 14 days under Past Imports.
      </p>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || !n}
          onClick={() => void apply()}
        >
          {n
            ? `Change ${n} ${n === 1 ? "Company" : "Companies"}`
            : "Nothing to Change"}
        </button>
      </div>
    </Modal>
  );
}
