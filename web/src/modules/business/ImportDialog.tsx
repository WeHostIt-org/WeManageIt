// Import from CSV: choose a file, see what every row would do, then import.
import { useState } from "react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal, TableWrap } from "../../components/ui";
import { Status, type Tone } from "../../components/workspace";
import { download } from "../observe/pages/api";
import type { ImportKind, ImportResult } from "./model";
import { changed } from "./parts";

const about: Record<ImportKind, { title: string; hint: string; head: string }> =
  {
    companies: {
      title: "Import Companies",
      hint: "One company a row. A row with a name you already have changes that company. Columns named like your own fields fill them.",
      head: "Name,Kind,Website,Email,Phone,Address,City,Country,Owner,Since,Notes",
    },
    contacts: {
      title: "Import Contacts",
      hint: "One contact a row, with the name of their company. Import the companies first.",
      head: "Name,Company,Title,Email,Phone,Main,Notes",
    },
    people: {
      title: "Import People",
      hint: "One person a row. Manager is a name or an email address, of anyone in the file or the directory.",
      head: "Name,Title,Team,Manager,Location,Email,Phone,First Day,Last Day",
    },
  };
const says: Record<ImportResult["rows"][number]["action"], [Tone, string]> = {
  create: ["good", "Add"],
  update: ["good", "Change"],
  same: ["neutral", "No Change"],
  error: ["bad", "Leave Out"],
};
const most = 2_000_000,
  shown = 200;

export default function ImportDialog({
  kind,
  onClose,
  onDone,
}: {
  kind: ImportKind;
  onClose: () => void;
  onDone: (said: string) => void;
}) {
  const [csv, setCsv] = useState(""),
    [name, setName] = useState(""),
    [plan, setPlan] = useState<ImportResult | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const send = async (text: string, name: string, apply: boolean) => {
    setBusy(true);
    setError("");
    try {
      const out = await api<ImportResult>(`/business/${kind}/import`, "POST", {
        csv: text,
        name,
        apply,
      });
      if (!apply) return setPlan(out);
      changed();
      onDone(
        `Imported: ${out.create} added, ${out.update} changed${out.errors ? `, ${out.errors} left out` : ""}.`,
      );
      onClose();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };
  const choose = async (file?: File) => {
    setPlan(null);
    setError("");
    if (!file) return;
    if (file.size > most)
      return setError("The file is over 2 MB. Split it into smaller ones.");
    const text = await file.text();
    setCsv(text);
    setName(file.name);
    await send(text, file.name, false);
  };
  // Rows that need a look come first.
  const rows = plan
      ? [...plan.rows].sort((a, b) => Number(!a.message) - Number(!b.message))
      : [],
    ignored = plan?.columns.filter((c) => !c.field).map((c) => c.header) ?? [],
    does = (plan?.create ?? 0) + (plan?.update ?? 0);
  return (
    <Modal title={about[kind].title} onClose={onClose} medium>
      <p>{about[kind].hint} Empty cells change nothing.</p>
      <div className="bz-file">
        <Field label="CSV File">
          <input
            type="file"
            accept=".csv,.tsv,.txt,text/csv"
            disabled={busy}
            onChange={(e) => void choose(e.target.files?.[0])}
          />
        </Field>
        <button
          type="button"
          onClick={() => download(`${kind}.csv`, about[kind].head + "\n")}
        >
          Download Empty File
        </button>
      </div>
      <ErrorBox error={error} />
      <div role="status">
        {busy && !plan && <p className="muted">Checking the file…</p>}
        {plan && (
          <p>
            <b>
              {plan.create} to add, {plan.update} to change
            </b>
            , {plan.same} without a change, {plan.errors} left out.
            {ignored.length > 0 &&
              ` Columns not used: ${ignored.filter(Boolean).join(", ") || "one without a name"}.`}
          </p>
        )}
      </div>
      {plan && (
        <TableWrap label="What each row does" className="bz-plan">
          <table>
            <thead>
              <tr>
                <th scope="col">Line</th>
                <th scope="col">Name</th>
                <th scope="col">What Happens</th>
              </tr>
            </thead>
            <tbody>
              {rows.slice(0, shown).map((r) => (
                <tr key={r.line}>
                  <td>{r.line}</td>
                  <th scope="row">{r.name || "No name"}</th>
                  <td>
                    <Status
                      tone={
                        r.message && r.action !== "error"
                          ? "warn"
                          : says[r.action][0]
                      }
                    >
                      {says[r.action][1]}
                    </Status>
                    {r.message && <small>{r.message}.</small>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {rows.length > shown && (
        <p className="muted small">The first {shown} rows are shown.</p>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          disabled={busy || !does}
          onClick={() => void send(csv, name, true)}
        >
          {does ? `Import ${does} ${does === 1 ? "Row" : "Rows"}` : "Import"}
        </button>
      </div>
    </Modal>
  );
}
