import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Download, RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { poll } from "../../lib/poll";
import { workPane } from "../../lib/workpane";

type Logs = { logs: string; lines: number; matched: number; limited: boolean };

const tails = [100, 500, 1000, 5000, 10000];
const ranges: [string, string][] = [
  ["", "Any time"],
  ["15m", "Last 15 minutes"],
  ["1h", "Last hour"],
  ["6h", "Last 6 hours"],
  ["24h", "Last 24 hours"],
  ["7d", "Last 7 days"],
];

// highlight marks search matches in a line of log text.
function highlight(
  line: string,
  search: string,
  regex: boolean,
  ignoreCase: boolean,
) {
  if (!search) return line;
  let re: RegExp;
  try {
    re = new RegExp(
      regex ? search : search.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"),
      ignoreCase ? "gi" : "g",
    );
  } catch {
    return line;
  }
  const out: ReactNode[] = [];
  let last = 0;
  for (const m of line.matchAll(re)) {
    if (!m[0]) break;
    out.push(line.slice(last, m.index), <mark key={m.index}>{m[0]}</mark>);
    last = (m.index ?? 0) + m[0].length;
  }
  out.push(line.slice(last));
  return out;
}

// LogViewer shows a container's or a stack's logs with Docker-side tail and
// time range, and server-side search. path is the logs endpoint; extra
// query parameters (such as service) are kept. Without onClose it renders
// in place, for a resource page's Logs tab.
export default function LogViewer({
  title,
  path,
  onClose,
  services,
  service: initialService = "",
  streams = true,
}: {
  title: string;
  path: string;
  onClose?: () => void;
  services?: string[];
  service?: string;
  // streams offers the stdout/stderr choice, which Kubernetes logs lack.
  streams?: boolean;
}) {
  const [tail, setTail] = useState(500),
    [since, setSince] = useState(""),
    [stream, setStream] = useState("both"),
    [search, setSearch] = useState(""),
    [applied, setApplied] = useState(""),
    [regex, setRegex] = useState(false),
    [ignoreCase, setIgnoreCase] = useState(true),
    [invert, setInvert] = useState(false),
    [timestamps, setTimestamps] = useState(true),
    [follow, setFollow] = useState(false),
    [service, setService] = useState(initialService),
    [data, setData] = useState<Logs | null>(null),
    [error, setError] = useState(""),
    [loading, setLoading] = useState(false);
  const query = useMemo(() => {
    const q = new URLSearchParams({
      tail: String(tail),
      stream,
      timestamps: String(timestamps),
    });
    if (since) q.set("since", since);
    if (applied) {
      q.set("q", applied);
      q.set("regex", String(regex));
      q.set("ignoreCase", String(ignoreCase));
      q.set("invert", String(invert));
    }
    if (service) q.set("service", service);
    return q.toString();
  }, [
    tail,
    stream,
    timestamps,
    since,
    applied,
    regex,
    ignoreCase,
    invert,
    service,
  ]);
  async function load() {
    setLoading(true);
    try {
      setData(await api<Logs>(path + (path.includes("?") ? "&" : "?") + query));
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
    if (!follow) return;
    return poll(load, 3000);
  }, [query, follow]);
  // Searching waits for a pause in typing.
  useEffect(() => {
    const timer = setTimeout(() => setApplied(search.trim()), 400);
    return () => clearTimeout(timer);
  }, [search]);
  function download() {
    const blob = new Blob([data?.logs ?? ""], { type: "text/plain" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = title.replace(/[^\w.-]+/g, "-") + ".log";
    a.click();
    URL.revokeObjectURL(a.href);
  }
  const lines = (data?.logs ?? "").replace(/\n$/, "").split("\n");
  const body = (
    <>
      <div className="log-controls">
        <input
          type="search"
          aria-label="Search logs"
          placeholder={regex ? "Regular expression…" : "Search logs…"}
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <label className="check">
          <input
            type="checkbox"
            checked={regex}
            onChange={(e) => setRegex(e.target.checked)}
          />
          Regex
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={ignoreCase}
            onChange={(e) => setIgnoreCase(e.target.checked)}
          />
          Ignore case
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={invert}
            onChange={(e) => setInvert(e.target.checked)}
          />
          Hide matches
        </label>
      </div>
      <div className="log-controls">
        {services && services.length > 0 && (
          <select
            aria-label="Service"
            value={service}
            onChange={(e) => setService(e.target.value)}
          >
            <option value="">All services</option>
            {services.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
        )}
        <select
          aria-label="Lines"
          value={tail}
          onChange={(e) => setTail(Number(e.target.value))}
        >
          {tails.map((n) => (
            <option key={n} value={n}>
              Last {n.toLocaleString()} lines
            </option>
          ))}
        </select>
        <select
          aria-label="Time range"
          value={since}
          onChange={(e) => setSince(e.target.value)}
        >
          {ranges.map(([v, label]) => (
            <option key={v} value={v}>
              {label}
            </option>
          ))}
        </select>
        {streams && (
          <select
            aria-label="Output stream"
            value={stream}
            onChange={(e) => setStream(e.target.value)}
          >
            <option value="both">stdout and stderr</option>
            <option value="stdout">stdout only</option>
            <option value="stderr">stderr only</option>
          </select>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={timestamps}
            onChange={(e) => setTimestamps(e.target.checked)}
          />
          Timestamps
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={follow}
            onChange={(e) => setFollow(e.target.checked)}
          />
          Follow
        </label>
        <button
          className="icon-button"
          aria-label="Refresh logs"
          title="Refresh"
          disabled={loading}
          onClick={load}
        >
          <RefreshCw size={16} />
        </button>
        <button
          className="icon-button"
          aria-label="Download logs"
          title="Download"
          disabled={!data?.logs}
          onClick={download}
        >
          <Download size={16} />
        </button>
      </div>
      <ErrorBox error={error} />
      <pre
        className="log-output"
        tabIndex={0}
        aria-label={title}
        ref={workPane}
      >
        {data === null
          ? "Loading…"
          : data.logs === ""
            ? applied
              ? "No lines match."
              : "No logs in this range."
            : lines.map((l, i) => (
                <span key={i}>
                  {highlight(l, invert ? "" : applied, regex, ignoreCase)}
                  {"\n"}
                </span>
              ))}
      </pre>
      {data && (
        <small className="muted" role="status">
          {applied
            ? `${data.matched.toLocaleString()} of ${data.lines.toLocaleString()} lines match`
            : `${data.lines.toLocaleString()} lines`}
          {data.limited &&
            " · older lines exist; raise the line count to see more"}
          {follow && " · following every 3 seconds"}
        </small>
      )}
    </>
  );
  return onClose ? (
    <Modal title={title} onClose={onClose} wide>
      {body}
    </Modal>
  ) : (
    <div className="log-panel">{body}</div>
  );
}
