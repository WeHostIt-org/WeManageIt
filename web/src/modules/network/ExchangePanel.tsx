import { useState, type FormEvent } from "react";
import { HelpTip } from "../../components/HelpTip";
import { ErrorBox, Field } from "../../components/ui";
import { api, message } from "../../lib/api";
import type { ImportResult, Kind } from "./model";

const formats = [
  ["wemanageit", "An Export from Here"],
  ["csv", "CSV with These Columns"],
  ["netbox", "NetBox"],
  ["phpipam", "phpIPAM"],
];

// ExchangePanel takes files in, after showing what they would change, and
// gives the plan out.
export default function ExchangePanel({
  kinds,
  write,
}: {
  kinds: Kind[];
  write: boolean;
}) {
  const [format, setFormat] = useState("wemanageit"),
    [kind, setKind] = useState(""),
    [file, setFile] = useState<{ name: string; content: string } | null>(null),
    [result, setResult] = useState<ImportResult | null>(null),
    [out, setOut] = useState("prefixes"),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const change = (fn: () => void) => {
    fn();
    setResult(null);
    setError("");
  };
  async function send(preview: boolean) {
    if (!file) return;
    setBusy(true);
    setError("");
    try {
      setResult(
        await api<ImportResult>("/ipam/import", "POST", {
          format,
          kind,
          content: file.content,
          preview,
        }),
      );
    } catch (e) {
      setResult(null);
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const changes = result ? result.created + result.updated : 0;
  const columns = kinds.find((k) => k.key === kind)?.fields.map((f) => f.key);
  return (
    <>
      {write && (
        <section className="panel" aria-label="Import">
          <div className="panel-heading">
            <h2>Import</h2>
          </div>
          <HelpTip doc="network" section="Import and Export">
            Everything in the file is taken in, or nothing. What exists already
            is changed where the file says something else.
          </HelpTip>
          <form
            className="update-settings"
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              void send(true);
            }}
          >
            <ErrorBox error={error} />
            <Field label="Made By">
              <select
                value={format}
                onChange={(e) => change(() => setFormat(e.target.value))}
              >
                {formats.map(([v, l]) => (
                  <option key={v} value={v}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
            {format !== "wemanageit" && (
              <Field label="The File Lists">
                <select
                  required={format === "csv"}
                  value={kind}
                  onChange={(e) => change(() => setKind(e.target.value))}
                >
                  <option value="">
                    {format === "csv" ? "Choose…" : "Several Kinds (JSON)"}
                  </option>
                  {kinds.map((k) => (
                    <option key={k.key} value={k.key}>
                      {k.label}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {format === "csv" && columns && (
              <p className="muted">
                Columns:{" "}
                <span className="mono">
                  {[...columns, "description", "tags"].join(", ")}
                </span>
              </p>
            )}
            <Field label="File">
              <input
                type="file"
                required
                accept=".csv,.json,text/csv,application/json"
                onChange={async (e) => {
                  const f = e.target.files?.[0];
                  if (!f) return change(() => setFile(null));
                  if (f.size > 12 << 20)
                    return change(() => {
                      setFile(null);
                      setError("The file is larger than 12 MiB.");
                    });
                  const content = await f.text();
                  change(() => setFile({ name: f.name, content }));
                }}
              />
            </Field>
            {result && (
              <div
                className={result.preview ? "notice" : "success"}
                role="status"
              >
                {result.preview ? "It would add" : "Added"} {result.created}
                {result.preview ? " and change " : " and changed "}
                {result.updated}. {result.unchanged} are the same already.
                {result.skipped.length > 0 && (
                  <ul>
                    {result.skipped.map((s) => (
                      <li key={s}>{s}</li>
                    ))}
                  </ul>
                )}
              </div>
            )}
            <div className="button-row">
              {result?.preview && changes > 0 ? (
                <button
                  className="primary"
                  type="button"
                  disabled={busy}
                  onClick={() => void send(false)}
                >
                  Import {changes} {changes === 1 ? "Object" : "Objects"}
                </button>
              ) : (
                <button
                  className="primary"
                  type="submit"
                  disabled={busy || !file}
                >
                  Preview Import
                </button>
              )}
            </div>
          </form>
        </section>
      )}
      <section className="panel" aria-label="Export">
        <div className="panel-heading">
          <h2>Export</h2>
        </div>
        <p>
          <a className="button" href="/api/ipam/export?format=json" download>
            Export Everything as JSON
          </a>
        </p>
        <div className="toolbar">
          <select
            aria-label="Export one kind"
            value={out}
            onChange={(e) => setOut(e.target.value)}
          >
            {kinds.map((k) => (
              <option key={k.key} value={k.key}>
                {k.label}
              </option>
            ))}
          </select>
          <a
            className="button"
            href={`/api/ipam/export?format=csv&kind=${out}`}
            download
          >
            Export as CSV
          </a>
        </div>
      </section>
    </>
  );
}
