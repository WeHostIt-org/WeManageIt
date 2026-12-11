// LogPatterns groups a log query's newest lines into patterns (the
// built-in logs source's "patterns" query type) and offers to show only, or
// hide, the lines of a pattern by adding a pattern line filter.
import { useEffect, useState } from "react";
import { EyeOff, Filter } from "lucide-react";
import { message } from "../../../lib/api";
import { ErrorBox } from "../../../components/ui";
import { Ago, Status } from "../../../components/workspace";
import { LoadingPlaceholder } from "../../../components/Skeleton";
import { fieldOf, framesOf, runQuery, type Frame, type Range } from "./api";

export type Pattern = {
  pattern: string;
  count: number;
  share: number;
  level: string;
  lastSeen: number;
  sample: string;
};

export function patternsOf(f: Frame | undefined): Pattern[] {
  if (!f) return [];
  const col = (n: string) => fieldOf(f, n)?.values ?? [];
  const p = col("pattern");
  return p.map((_, i) => ({
    pattern: String(p[i] ?? ""),
    count: Number(col("count")[i] ?? 0),
    share: Number(col("share")[i] ?? 0),
    level: String(col("level")[i] ?? ""),
    lastSeen: Number(col("lastSeen")[i] ?? 0),
    sample: String(col("sample")[i] ?? ""),
  }));
}

// patternFilter writes a pattern line filter: |> `…` (or !> to hide).
export function patternFilter(pattern: string, hide: boolean): string {
  const op = hide ? "!>" : "|>";
  if (!pattern.includes("`")) return `${op} \`${pattern}\``;
  return `${op} ${JSON.stringify(pattern)}`;
}

// withFilter adds a line filter to a log query, after its selector and the
// filters already there (before the first parser stage is fine for LogQL).
export function withFilter(expr: string, filter: string): string {
  return expr.trimEnd() + " " + filter;
}

const levelTone = (l: string) =>
  /err|crit|fatal|emerg|alert/i.test(l)
    ? "bad"
    : /warn/i.test(l)
      ? "warn"
      : "neutral";

export function LogPatterns({
  uid,
  expr,
  range,
  run,
  onFilter,
}: {
  uid: string;
  expr: string;
  range: Range;
  run: number;
  onFilter: (filter: string) => void;
}) {
  const [frame, setFrame] = useState<Frame | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!expr.trim()) return;
    const ctl = new AbortController();
    setBusy(true);
    setError("");
    runQuery(
      {
        from: range.from,
        to: range.to,
        queries: [
          {
            refId: "patterns",
            datasource: { uid },
            expr,
            queryType: "patterns",
          },
        ],
      },
      ctl.signal,
    )
      .then((r) => {
        const errs = Object.values(r.results ?? {})
          .map((x) => x.error)
          .filter(Boolean);
        if (errs.length) setError(errs.join("; "));
        setFrame(framesOf(r)[0] ?? null);
      })
      .catch((e) => {
        if ((e as Error).name !== "AbortError") setError(message(e));
      })
      .finally(() => setBusy(false));
    return () => ctl.abort();
  }, [uid, expr, range.from, range.to, run]);
  const list = patternsOf(frame ?? undefined);
  const read = Number(frame?.meta?.custom?.linesRead ?? 0);
  return (
    <section className="ox-patterns" aria-label="Log patterns">
      <ErrorBox error={error} />
      {busy && !frame && <LoadingPlaceholder label="Finding patterns…" />}
      {(frame?.meta?.notices ?? []).map((n, i) => (
        <p className="help-text" key={i}>
          {n.text}
        </p>
      ))}
      {frame && list.length === 0 && (
        <p className="muted">No lines in this time range to group.</p>
      )}
      {list.length > 0 && (
        <>
          <p className="help-text" role="status">
            {list.length} {list.length === 1 ? "pattern" : "patterns"} in{" "}
            {read.toLocaleString()} lines. Each <code>&lt;_&gt;</code> stands
            for a part that varies between lines.
          </p>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Patterns"
          >
            <table className="ox-table">
              <thead>
                <tr>
                  <th scope="col">Pattern</th>
                  <th scope="col">Lines</th>
                  <th scope="col">Share</th>
                  <th scope="col">Level</th>
                  <th scope="col">Newest</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {list.map((p) => (
                  <tr key={p.pattern}>
                    <th scope="row">
                      <code>{p.pattern}</code>
                      <span className="ox-detail">{p.sample}</span>
                    </th>
                    <td>{p.count.toLocaleString()}</td>
                    <td>
                      <span className="ox-share">
                        <span className="ox-share-bar" aria-hidden="true">
                          <span
                            style={{ width: `${Math.max(1, p.share * 100)}%` }}
                          />
                        </span>
                        <span>
                          {(p.share * 100).toFixed(p.share < 0.1 ? 1 : 0)}%
                        </span>
                      </span>
                    </td>
                    <td>
                      {p.level ? (
                        <Status tone={levelTone(p.level)}>{p.level}</Status>
                      ) : (
                        <span className="muted">None</span>
                      )}
                    </td>
                    <td>{p.lastSeen ? <Ago at={p.lastSeen} /> : ""}</td>
                    <td>
                      <div className="button-row ox-row-actions">
                        <button
                          type="button"
                          aria-label={`Show only lines like ${p.pattern}`}
                          onClick={() =>
                            onFilter(patternFilter(p.pattern, false))
                          }
                        >
                          <Filter size={16} aria-hidden="true" /> Show Only
                        </button>
                        <button
                          type="button"
                          aria-label={`Hide lines like ${p.pattern}`}
                          onClick={() =>
                            onFilter(patternFilter(p.pattern, true))
                          }
                        >
                          <EyeOff size={16} aria-hidden="true" /> Hide
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </section>
  );
}
