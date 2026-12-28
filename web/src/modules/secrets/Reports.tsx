// Reports for auditors, and the sealed file secrets are exported to and
// imported from.
import { useState } from "react";
import { api, message } from "../../lib/api";
import { useList } from "../../lib/liststate";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Facts, Panel, Status } from "../../components/workspace";
import { Loaded } from "./Loaded";
import { ReasonField } from "./Rotation";
import { reasonProblem } from "./model";
import { titleCase } from "../../lib/workspaces";

export type Report = {
  kind: string;
  title: string;
  from: string;
  to: string;
  columns: string[];
  rows: string[][];
  summary: { label: string; value: number }[];
  truncated: boolean;
};

const kinds = [
  ["rotation", "Rotation Compliance"],
  ["access", "Access Review"],
  ["reveals", "Reveals"],
  ["exceptions", "Exceptions"],
] as const;

export function ReportsTab() {
  const [kind, setKind] = useState<string>("rotation"),
    [days, setDays] = useState(90),
    [dialog, setDialog] = useState<"" | "export" | "import">("");
  const query = `/secret-reports/${kind}?days=${days}`;
  const read = useList<Report>(query);
  return (
    <>
      <div className="form-grid">
        <Field label="Report">
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            {kinds.map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Period">
          <select
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          >
            {[30, 90, 365].map((d) => (
              <option key={d} value={d}>
                Last {d} Days
              </option>
            ))}
          </select>
        </Field>
      </div>
      <Loaded read={read} label="Loading the report…">
        {(r) => (
          <Panel
            title={r.title}
            action={
              <a
                className="button"
                href={`/api${query}&format=csv`}
                download={`secrets-${kind}.csv`}
              >
                Download CSV
              </a>
            }
          >
            <div className="secret-message">
              <Facts items={r.summary.map((s) => [s.label, String(s.value)])} />
            </div>
            {r.truncated && (
              <p className="notice warning">
                Only the first 10,000 rows are here. Choose a shorter period.
              </p>
            )}
            {r.rows.length === 0 ? (
              <p>Nothing in this period.</p>
            ) : (
              <div className="table-scroll">
                <table aria-label={r.title}>
                  <thead>
                    <tr>
                      {r.columns.map((c) => (
                        <th key={c}>{titleCase(c)}</th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {r.rows.slice(0, 200).map((row, i) => (
                      <tr key={i}>
                        {row.map((cell, j) => (
                          <td key={j}>{cell}</td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {r.rows.length > 200 && (
              <p>
                200 of {r.rows.length} rows are shown. The CSV has all of them.
              </p>
            )}
          </Panel>
        )}
      </Loaded>
      <Panel title="Move Secrets">
        <p className="help-text">
          An export is one file sealed with a passphrase. Core does not keep the
          passphrase.
        </p>
        <div className="form-actions">
          <button type="button" onClick={() => setDialog("export")}>
            Export
          </button>
          <button type="button" onClick={() => setDialog("import")}>
            Import
          </button>
        </div>
      </Panel>
      {dialog === "export" && <ExportDialog onClose={() => setDialog("")} />}
      {dialog === "import" && <ImportDialog onClose={() => setDialog("")} />}
    </>
  );
}

const shortest = 14;

function save(bundle: unknown) {
  const url = URL.createObjectURL(
    new Blob([JSON.stringify(bundle)], { type: "application/json" }),
  );
  const a = document.createElement("a");
  a.href = url;
  a.download = "secrets-export.json";
  a.click();
  URL.revokeObjectURL(url);
}

function ExportDialog({ onClose }: { onClose: () => void }) {
  const [values, setValues] = useState(false),
    [passphrase, setPassphrase] = useState(""),
    [again, setAgain] = useState(""),
    [reason, setReason] = useState(""),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  const wrong = passphrase.length < shortest || passphrase !== again;
  async function run() {
    setError("");
    setNotice("");
    try {
      const out = await api<{ state: string; bundle: unknown }>(
        "/secrets/export",
        "POST",
        { values, passphrase, reason },
      );
      if (out.state === "waiting") {
        setNotice(
          "Another administrator was asked to approve this. Export again once they did.",
        );
        return;
      }
      save(out.bundle);
      onClose();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Export Secrets" onClose={onClose}>
      <form onSubmit={(e) => e.preventDefault()}>
        <ErrorBox error={error} />
        {notice && (
          <div className="notice" role="status">
            {notice}
          </div>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={values}
            onChange={(e) => setValues(e.target.checked)}
          />{" "}
          Include the Values
        </label>
        {values && (
          <p className="notice warning">
            This counts as revealing every secret. Their owners are told.
          </p>
        )}
        <Field label={`Passphrase (at least ${shortest} characters)`}>
          <input
            type="password"
            autoComplete="new-password"
            value={passphrase}
            onChange={(e) => setPassphrase(e.target.value)}
          />
        </Field>
        <Field label="Repeat the Passphrase">
          <input
            type="password"
            autoComplete="new-password"
            value={again}
            onChange={(e) => setAgain(e.target.value)}
          />
        </Field>
        <ReasonField value={reason} onChange={setReason} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <Button
            type="button"
            className="primary"
            onClick={run}
            disabled={wrong || !!reasonProblem(reason)}
          >
            Export
          </Button>
        </div>
      </form>
    </Modal>
  );
}

type Imported = {
  applied: boolean;
  items: { name: string; action: string; note: string }[];
};
const actions: Record<string, string> = {
  create: "Create",
  replace: "Replace the Value",
  details: "Take Over the Details",
  skip: "Skip",
};

function ImportDialog({ onClose }: { onClose: () => void }) {
  const [bundle, setBundle] = useState<unknown>(null),
    [passphrase, setPassphrase] = useState(""),
    [replace, setReplace] = useState(false),
    [reason, setReason] = useState(""),
    [out, setOut] = useState<Imported | null>(null),
    [error, setError] = useState("");
  async function pick(file?: File) {
    setOut(null);
    setError("");
    setBundle(null);
    if (!file) return;
    try {
      setBundle(JSON.parse(await file.text()));
    } catch {
      setError("This file is not an export of Secrets.");
    }
  }
  async function run(apply: boolean) {
    setError("");
    try {
      setOut(
        await api<Imported>("/secrets/import", "POST", {
          bundle,
          passphrase,
          replace,
          apply,
          reason,
        }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Import Secrets" onClose={onClose} wide>
      <form onSubmit={(e) => e.preventDefault()}>
        <ErrorBox error={error} />
        <Field label="File">
          <input
            type="file"
            accept="application/json,.json"
            onChange={(e) => void pick(e.target.files?.[0])}
          />
        </Field>
        <Field label="Passphrase">
          <input
            type="password"
            autoComplete="off"
            value={passphrase}
            onChange={(e) => {
              setPassphrase(e.target.value);
              setOut(null);
            }}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={replace}
            onChange={(e) => {
              setReplace(e.target.checked);
              setOut(null);
            }}
          />{" "}
          Replace Values That Exist
        </label>
        {out && (
          <div className="table-scroll" role="status">
            <table aria-label="What the import does">
              <thead>
                <tr>
                  <th>Secret</th>
                  <th>{out.applied ? "DONE" : "WILL DO"}</th>
                </tr>
              </thead>
              <tbody>
                {out.items.map((x) => (
                  <tr key={x.name}>
                    <td>{x.name}</td>
                    <td>
                      <Status tone={x.action === "skip" ? "warn" : "neutral"}>
                        {actions[x.action] ?? x.action}
                      </Status>{" "}
                      {x.note}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {out && !out.applied && (
          <ReasonField value={reason} onChange={setReason} />
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            {out?.applied ? "Close" : "Cancel"}
          </button>
          {!out && (
            <Button
              type="button"
              className="primary"
              disabled={!bundle || !passphrase}
              onClick={() => run(false)}
            >
              Preview
            </Button>
          )}
          {out && !out.applied && (
            <Button
              type="button"
              className="primary"
              disabled={!!reasonProblem(reason)}
              onClick={() => run(true)}
            >
              Import
            </Button>
          )}
        </div>
      </form>
    </Modal>
  );
}
