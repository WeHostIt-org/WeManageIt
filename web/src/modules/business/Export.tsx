// Export Everything: the workspace's records in one file.
import { useState } from "react";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Field } from "../../components/ui";
import type { Overview } from "./model";
import { EditDialog, saveFile } from "./parts";

type Counts = {
  companies: number;
  contacts: number;
  activities: number;
  deals: number;
  leads: number;
  followUps: number;
  people: number;
};

const n = (count: number, one: string, many: string) =>
  `${new Intl.NumberFormat().format(count)} ${count === 1 ? one : many}`;

const parts: readonly (readonly [string, string, (c: Counts) => string])[] = [
  [
    "companies",
    "Companies and Their Contacts",
    (c) =>
      `${n(c.companies, "company", "companies")}, ${n(c.contacts, "contact", "contacts")}`,
  ],
  [
    "timeline",
    "Timeline",
    (c) =>
      n(
        c.activities,
        "call, meeting, email or note",
        "calls, meetings, emails and notes",
      ),
  ],
  [
    "deals",
    "Deals and Leads",
    (c) => `${n(c.deals, "deal", "deals")}, ${n(c.leads, "lead", "leads")}`,
  ],
  ["followUps", "Follow-Ups", (c) => n(c.followUps, "follow-up", "follow-ups")],
  [
    "people",
    "People",
    (c) => n(c.people, "person", "people") + ", with who reports to whom",
  ],
];

export function ExportDialog({
  me,
  onDone,
  onClose,
}: {
  me?: Overview;
  onDone: (said: string) => void;
  onClose: () => void;
}) {
  const read = useList<Counts>("/business/export", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    may = parts.filter(
      ([id]) => (id === "people" ? me?.people : me?.customers) === "manage",
    ),
    [format, setFormat] = useState("csv");
  return (
    <EditDialog
      title="Export Everything"
      saveLabel="Download Export"
      start={{ parts: may.map(([id]) => id) }}
      save={async (v) => {
        if (!v.parts.length) throw new Error("Choose at least one part.");
        await saveFile("/business/export", { parts: v.parts, format });
        onDone("The export was downloaded.");
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <ListState read={read} loading="Counting…" empty={null}>
            <fieldset className="bz-share">
              <legend className="sr-only">What to export</legend>
              {may.map(([id, name, count]) => (
                <label key={id}>
                  <input
                    type="checkbox"
                    checked={v.parts.includes(id)}
                    onChange={(e) =>
                      set({
                        parts: e.target.checked
                          ? [...v.parts, id]
                          : v.parts.filter((x) => x !== id),
                      })
                    }
                  />
                  <span>
                    {name}
                    {read.data && <small>{count(read.data)}</small>}
                  </span>
                </label>
              ))}
            </fieldset>
          </ListState>
          <Field
            label="Format"
            hint={
              format === "csv"
                ? "The files of companies, contacts and people can be imported again."
                : undefined
            }
          >
            <select value={format} onChange={(e) => setFormat(e.target.value)}>
              <option value="csv">CSV Files in a ZIP, for Spreadsheets</option>
              <option value="json">JSON, for Another Program</option>
            </select>
          </Field>
          <p className="muted small">
            The file holds personal details, so keep it safe. WeManageIt keeps
            no copy, and the audit trail says who made it.
          </p>
        </>
      )}
    </EditDialog>
  );
}
