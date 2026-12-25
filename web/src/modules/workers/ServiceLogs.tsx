import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw, Search } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { LogArchive } from "./LogArchive";
import { ErrorSummary } from "../../components/ErrorSummary";
import type { Explanation } from "../../lib/errorSummary";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";
import { SettingScope } from "../../components/SettingsSection";

type Line = {
  id: number;
  at: string;
  source: string;
  level: string;
  message: string;
  explained?: Explanation;
};
type Filters = {
  source: string;
  level: string;
  q: string;
  from: string;
  to: string;
};
const none: Filters = { source: "", level: "", q: "", from: "", to: "" };

/** Core's and workers' own logs, searchable, with their retention. */
export default function ServiceLogs() {
  const [lines, setLines] = useState<Line[]>([]),
    [sources, setSources] = useState<string[]>([]),
    [filters, setFilters] = useState<Filters>(none),
    [draft, setDraft] = useState<Filters>(none),
    [before, setBefore] = useState(0),
    [retention, setRetention] = useState(7),
    [kept, setKept] = useState(7),
    [saved, setSaved] = useState(""),
    [live, setLive] = useState(true),
    [error, setError] = useState("");
  async function load() {
    try {
      const q = new URLSearchParams();
      for (const [k, v] of Object.entries(filters))
        if (v)
          q.set(k, k === "from" || k === "to" ? new Date(v).toISOString() : v);
      if (before) q.set("before", String(before));
      setLines(await api<Line[]>("/service-logs?" + q.toString()));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    if (!live || before) return;
    return poll(load, 3000);
  }, [filters, before, live]);
  useEffect(() => {
    void api<string[]>("/service-logs/sources")
      .then(setSources)
      .catch(() => {});
    void api<{ retentionDays: number }>("/service-logs/settings")
      .then((s) => {
        setRetention(s.retentionDays);
        setKept(s.retentionDays);
      })
      .catch(() => {});
  }, []);
  async function saveRetention(e: FormEvent) {
    e.preventDefault();
    try {
      const s = await api<{ retentionDays: number }>(
        "/service-logs/settings",
        "PUT",
        { retentionDays: retention },
      );
      setRetention(s.retentionDays);
      setKept(s.retentionDays);
      setSaved("Saved");
    } catch (e) {
      setError(message(e));
    }
  }
  const set = (k: keyof Filters, v: string) => setDraft({ ...draft, [k]: v });
  return (
    <>
      <SectionTitle
        helpDoc="workers"
        eyebrow="OPERATIONS"
        title="Service Logs"
        description="What Core and its workers logged: startups, failures, scaling and connections."
        action={
          <button onClick={load}>
            <RefreshCw size={17} />
            Refresh
          </button>
        }
      />
      <ErrorBox error={error} />
      <form
        className="toolbar"
        aria-label="Filter service logs"
        onSubmit={(e) => {
          e.preventDefault();
          setBefore(0);
          setFilters(draft);
        }}
      >
        <select
          aria-label="Source"
          value={draft.source}
          onChange={(e) => set("source", e.target.value)}
        >
          <option value="">All sources</option>
          {sources.map((s) => (
            <option key={s}>{s}</option>
          ))}
        </select>
        <select
          aria-label="Level"
          value={draft.level}
          onChange={(e) => set("level", e.target.value)}
        >
          <option value="">All levels</option>
          {["error", "warn", "info"].map((l) => (
            <option key={l}>{l}</option>
          ))}
        </select>
        <input
          aria-label="Search logs"
          placeholder="Text"
          value={draft.q}
          onChange={(e) => set("q", e.target.value)}
        />
        <label className="inline-label">
          From
          <input
            type="datetime-local"
            aria-label="From"
            value={draft.from}
            onChange={(e) => set("from", e.target.value)}
          />
        </label>
        <label className="inline-label">
          To
          <input
            type="datetime-local"
            aria-label="To"
            value={draft.to}
            onChange={(e) => set("to", e.target.value)}
          />
        </label>
        <button className="primary">
          <Search size={16} />
          Apply
        </button>
        <label className="check">
          <input
            type="checkbox"
            checked={live}
            onChange={(e) => setLive(e.target.checked)}
          />
          Follow New Lines
        </label>
      </form>
      <TableWrap workPane={lines.length > 0 ? "fill" : undefined}>
        <table className="log-table">
          <thead>
            <tr>
              <th>TIME</th>
              <th>SOURCE</th>
              <th>LEVEL</th>
              <th>MESSAGE</th>
            </tr>
          </thead>
          <tbody>
            {lines.map((l) => (
              <tr key={l.id}>
                <td>
                  <small>{formatDateTime(l.at)}</small>
                </td>
                <td>{l.source}</td>
                <td>
                  <Badge
                    tone={
                      l.level === "error"
                        ? "bad"
                        : l.level === "warn"
                          ? "warn"
                          : "neutral"
                    }
                  >
                    {l.level}
                  </Badge>
                </td>
                <td>
                  {l.explained ? (
                    <ErrorSummary text={l.message} explained={l.explained} />
                  ) : (
                    <code className="log-line">{l.message}</code>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {lines.length === 0 && (
          <Empty
            title="No Log Lines"
            action={
              Object.values(filters).some(Boolean) ? (
                <button
                  type="button"
                  onClick={() => {
                    setBefore(0);
                    setDraft(none);
                    setFilters(none);
                  }}
                >
                  Clear Filters
                </button>
              ) : undefined
            }
          >
            {Object.values(filters).some(Boolean)
              ? "Nothing matches these filters."
              : "Nothing was logged in the retention period."}
          </Empty>
        )}
      </TableWrap>
      <div className="table-footer">
        <button disabled={!before} onClick={() => setBefore(0)}>
          Newest
        </button>
        <span>200 lines per page</span>
        <button
          disabled={lines.length < 200}
          onClick={() => setBefore(lines[lines.length - 1].id)}
        >
          Older
        </button>
      </div>
      <form
        className="panel inline-form"
        onSubmit={saveRetention}
        aria-label="Service log retention"
      >
        <SettingScope scope="instance" changed={retention !== kept} />

        <Field
          label="Keep service logs (days)"
          hint="1–365. Older lines are deleted hourly."
        >
          <input
            type="number"
            min={1}
            max={365}
            value={retention}
            onChange={(e) => setRetention(Number(e.target.value))}
          />
        </Field>
        <button className="primary">Save</button>
        {saved && (
          <span className="success" role="status">
            {saved}
          </span>
        )}
      </form>
      <LogArchive />
    </>
  );
}
