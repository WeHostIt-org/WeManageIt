// The panel inspector (i): the data (as tables, downloadable as CSV), query
// stats, the request and the executed queries, the data frames as JSON,
// and the panel JSON, which can be edited and applied.
import { useState } from "react";
import { Download } from "lucide-react";
import { Modal } from "../../../components/ui";
import { Tabs } from "../../../components/workspace";
import type { Frame } from "../lib/frames";
import { download, toCSV } from "../../dashboard/obsapi";
import FramesTable, { frameName } from "./FramesTable";
import { formatDateTime } from "../../../lib/datetime";

export type InspectData = {
  // frames as the queries answered; processed after transformations.
  frames: Frame[];
  processed?: Frame[];
  request?: unknown;
  error?: string;
  status?: number;
  tookMs?: number;
  at?: number;
};

export default function Inspector({
  title,
  data,
  panelJSON,
  onApplyJSON,
  onClose,
  initialTab = "data",
}: {
  title: string;
  data: InspectData;
  panelJSON: unknown;
  // onApplyJSON is given the edited panel; it returns an error to show.
  onApplyJSON?: (
    v: Record<string, unknown>,
  ) => string | void | Promise<string | void>;
  onClose: () => void;
  initialTab?: string;
}) {
  const [tab, setTab] = useState(initialTab);
  const [processed, setProcessed] = useState(true);
  const [text, setText] = useState(() => JSON.stringify(panelJSON, null, 2));
  const [jsonError, setJsonError] = useState("");
  const [note, setNote] = useState("");
  const frames = processed && data.processed ? data.processed : data.frames;
  const rows = data.frames.reduce(
    (n, f) => n + f.fields.reduce((m, x) => Math.max(m, x.values.length), 0),
    0,
  );
  const stats = data.frames.flatMap((f) => f.meta?.stats ?? []);
  const notices = data.frames.flatMap((f) => f.meta?.notices ?? []);
  const executed = data.frames
    .map((f, i) => ({ name: frameName(f, i), q: f.meta?.executedQueryString }))
    .filter((x) => x.q);
  return (
    <Modal title={`Inspect: ${title}`} onClose={onClose} wide>
      <Tabs
        label="Inspector"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "data", label: "Data" },
          { id: "stats", label: "Stats" },
          { id: "query", label: "Query" },
          { id: "frames", label: "Data Frames JSON" },
          { id: "json", label: "Panel JSON" },
        ]}
      >
        {tab === "data" && (
          <div className="oe-inspect">
            <div className="oe-row">
              {data.processed && (
                <label className="check">
                  <input
                    type="checkbox"
                    checked={processed}
                    onChange={(e) => setProcessed(e.target.checked)}
                  />{" "}
                  After transformations and field settings
                </label>
              )}
              <button
                type="button"
                disabled={!frames.length}
                onClick={() => {
                  const csv = frames
                    .map(
                      (f, i) =>
                        (frames.length > 1 ? `# ${frameName(f, i)}\n` : "") +
                        toCSV(f),
                    )
                    .join("\n\n");
                  download(
                    `${title.replace(/[^\w.-]+/g, "-") || "panel"}.csv`,
                    csv,
                    "text/csv",
                  );
                }}
              >
                <Download size={15} aria-hidden="true" /> Download CSV
              </button>
            </div>
            {data.error && (
              <p className="inline-error" role="alert">
                {data.error}
              </p>
            )}
            <FramesTable frames={frames} label="Data" />
          </div>
        )}
        {tab === "stats" && (
          <dl className="oe-stats">
            <dt>Frames</dt>
            <dd>{data.frames.length}</dd>
            <dt>Rows</dt>
            <dd>{rows}</dd>
            {data.tookMs !== undefined && (
              <>
                <dt>Query time</dt>
                <dd>{Math.round(data.tookMs)} ms</dd>
              </>
            )}
            {data.at && (
              <>
                <dt>Read at</dt>
                <dd>{formatDateTime(data.at)}</dd>
              </>
            )}
            <dt>Status</dt>
            <dd>
              {data.error
                ? `Failed: ${data.error}`
                : data.status === 403
                  ? "Not available to you"
                  : "OK"}
            </dd>
            {stats.map((s, i) => (
              <div key={i} className="oe-stat">
                <dt>{s.displayName}</dt>
                <dd>
                  {s.value}
                  {s.unit ? ` ${s.unit}` : ""}
                </dd>
              </div>
            ))}
            {notices.map((n, i) => (
              <div key={"n" + i} className="oe-stat">
                <dt>
                  {n.severity === "error"
                    ? "Error"
                    : n.severity === "warning"
                      ? "Warning"
                      : "Note"}
                </dt>
                <dd>{n.text}</dd>
              </div>
            ))}
          </dl>
        )}
        {tab === "query" && (
          <div className="oe-inspect">
            <h3>Request</h3>
            <pre className="oe-pre" tabIndex={0}>
              {JSON.stringify(data.request ?? null, null, 2)}
            </pre>
            <h3>Executed Queries</h3>
            {executed.length ? (
              <ul>
                {executed.map((x, i) => (
                  <li key={i}>
                    <strong>{x.name}</strong>
                    <pre className="oe-pre">{x.q}</pre>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="dg-note">
                The data sources did not report the queries they ran.
              </p>
            )}
          </div>
        )}
        {tab === "frames" && (
          <pre className="oe-pre" tabIndex={0}>
            {JSON.stringify(data.frames, null, 2).slice(0, 500_000)}
          </pre>
        )}
        {tab === "json" && (
          <form
            className="oe-inspect"
            onSubmit={async (e) => {
              e.preventDefault();
              let v: unknown;
              try {
                v = JSON.parse(text);
              } catch (err) {
                setJsonError(
                  "This is not valid JSON: " + (err as Error).message,
                );
                return;
              }
              if (!v || typeof v !== "object" || Array.isArray(v)) {
                setJsonError("The panel JSON must be an object.");
                return;
              }
              const problem = await onApplyJSON?.(v as Record<string, unknown>);
              if (problem) setJsonError(problem);
              else {
                setJsonError("");
                setNote("Panel JSON applied.");
              }
            }}
          >
            <label htmlFor="oe-panel-json">Panel JSON</label>
            <textarea
              id="oe-panel-json"
              className="oe-json"
              rows={22}
              spellCheck={false}
              value={text}
              readOnly={!onApplyJSON}
              onChange={(e) => setText(e.target.value)}
            />
            {jsonError && (
              <p className="inline-error" role="alert">
                {jsonError}
              </p>
            )}
            <p className="sr-only" aria-live="polite">
              {note}
            </p>
            {onApplyJSON && (
              <div className="form-actions">
                <button
                  type="button"
                  onClick={() => setText(JSON.stringify(panelJSON, null, 2))}
                >
                  Reset
                </button>
                <button type="submit" className="primary">
                  Apply Panel JSON
                </button>
              </div>
            )}
            {note && (
              <p className="dg-note">
                {note} The dashboard checks it when you save.
              </p>
            )}
          </form>
        )}
      </Tabs>
    </Modal>
  );
}
