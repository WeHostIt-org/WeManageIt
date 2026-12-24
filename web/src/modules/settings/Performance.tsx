import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Gauge } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, LiveNotice, TableWrap } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { Ago, Facts, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";
import { poll } from "../../lib/poll";
import {
  clearTimes,
  formatMs,
  pageRows,
  readTimes,
} from "../../lib/pagetiming";
import {
  allKinds,
  answerKinds,
  computedKinds,
  limitFields,
  maxLifetime,
  formatBytes,
  memoryShare,
  sameSettings,
  type PerformanceSettings,
  type PerformanceStatus,
} from "./performance-model";

// Performance is the performance layer on Valkey: how long answers from
// other systems are kept, how often batched writes reach PostgreSQL,
// whether live state comes from Valkey, and the cache's share of
// Valkey's memory, with what the layer does now (docs/PERFORMANCE.md).
export function Performance() {
  const [saved, setSaved] = useState<PerformanceSettings | null>(null),
    [form, setForm] = useState<PerformanceSettings | null>(null),
    [status, setStatus] = useState<PerformanceStatus | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  function load(v: PerformanceSettings) {
    setSaved(v);
    setForm(v);
  }
  const reload = () =>
    api<PerformanceSettings>("/performance/settings").then(load);
  useEffect(() => {
    reload().catch((e) => setError(message(e)));
    let live = true;
    const read = () =>
      api<PerformanceStatus>("/performance/status")
        .then((s) => live && setStatus(s))
        .catch(() => undefined);
    void read();
    const stop = poll(read, 10000);
    return () => {
      live = false;
      stop();
    };
  }, []);
  const dirty = !!saved && !!form && !sameSettings(saved, form);
  const live = useSettingsCard(
    "performance",
    ["api:/performance"],
    reload,
    dirty,
  );
  if (!saved || !form)
    return (
      <section className="panel" aria-label="Performance">
        <h3>
          <Gauge size={20} />
          Performance
        </h3>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" kind="card" />
        )}
      </section>
    );
  const set = (p: Partial<PerformanceSettings>) => setForm({ ...form, ...p });
  const seconds = (v: string) => Math.max(0, Math.round(Number(v) || 0));
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setNotice("");
    try {
      load(
        await api<PerformanceSettings>("/performance/settings", "PUT", form),
      );
      setNotice("Performance settings saved.");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const conn = status?.connection;
  const mem = status?.memory;
  return (
    <section className="panel performance-panel" aria-label="Performance">
      <h3>
        <Gauge size={20} />
        Performance
      </h3>
      <HelpTip doc="settings.performance" className="muted">
        Core keeps answers from other systems, agents&apos; last-seen times,
        usage samples, live Server state and results it computes (people&apos;s
        permissions, summary pages, search) in Valkey, so pages answer at once
        and PostgreSQL takes fewer writes. PostgreSQL stays the source of truth;
        without Valkey, Core reads and writes there directly.
      </HelpTip>
      {conn && !conn.configured && (
        <p role="status">
          <Status tone="neutral">
            Valkey is not configured: these settings have no effect
          </Status>
        </p>
      )}
      {conn?.configured && !conn.password && (
        <p role="alert">
          <Status tone="warn">
            Core&apos;s Valkey has no password. Anyone who reaches it can delete
            cached state, which makes Core read live and Servers look offline.
            Give it a password.
          </Status>
        </p>
      )}
      {mem?.over && (
        <p role="alert">
          <Status tone="warn">
            The cache is at its share of Valkey&apos;s memory, so Core caches
            nothing new until it falls below. Raise Valkey&apos;s memory limit
            or this share.
          </Status>
        </p>
      )}
      {status?.stats.pendingBumps && (
        <p role="alert">
          <Status tone="warn">
            A change could not be announced to Valkey yet, so this Core computes
            every result afresh until it can.
          </Status>
        </p>
      )}
      {status?.stats.down && (
        <p role="alert">
          <Status tone="warn">
            Valkey does not answer. Core reads and writes PostgreSQL directly
            until it does.
          </Status>
        </p>
      )}
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <form onSubmit={submit}>
        <label className="check">
          <input
            type="checkbox"
            checked={form.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          Use the Performance Layer
        </label>
        <fieldset disabled={!form.enabled} className="performance-fields">
          <legend>Answer Lifetimes (Seconds)</legend>
          <p className="help-text muted small">
            How long an answer from another system is kept for pages. 0 reads
            live every time. Refresh buttons always read live, and background
            checks and alerts never use the cache.
          </p>
          <div className="form-grid performance-grid">
            {answerKinds.map((k) => (
              <Field key={k.kind} label={k.label}>
                <input
                  type="number"
                  min={0}
                  max={maxLifetime(k.kind)}
                  value={form.lifetimes[k.kind] ?? 0}
                  onChange={(e) =>
                    set({
                      lifetimes: {
                        ...form.lifetimes,
                        [k.kind]: seconds(e.target.value),
                      },
                    })
                  }
                />
              </Field>
            ))}
          </div>
        </fieldset>
        <fieldset disabled={!form.enabled} className="performance-fields">
          <legend>Kept Results (Seconds)</legend>
          <p className="help-text muted small">
            Results Core computes from its own data, kept per person and tenant
            until something they show changes, and at most this long. Any change
            to groups, rights, roles or permissions ends every kept permission
            at once. 0 computes them on every request.
          </p>
          <div className="form-grid performance-grid">
            {computedKinds.map((k) => (
              <Field
                key={k.kind}
                label={k.label}
                keepHint
                hint={`0 to ${maxLifetime(k.kind)}.`}
              >
                <input
                  type="number"
                  min={0}
                  max={maxLifetime(k.kind)}
                  value={form.lifetimes[k.kind] ?? 0}
                  onChange={(e) =>
                    set({
                      lifetimes: {
                        ...form.lifetimes,
                        [k.kind]: Math.min(
                          maxLifetime(k.kind),
                          seconds(e.target.value),
                        ),
                      },
                    })
                  }
                />
              </Field>
            ))}
          </div>
        </fieldset>
        <fieldset disabled={!form.enabled} className="performance-fields">
          <legend>Batched Writes</legend>
          <div className="form-grid performance-grid">
            <Field
              label="Last-Seen Times Every (Seconds)"
              keepHint
              hint="0 to 15. 0 writes each one at once."
            >
              <input
                type="number"
                min={0}
                max={15}
                value={form.seenBatchSeconds}
                onChange={(e) =>
                  set({ seenBatchSeconds: seconds(e.target.value) })
                }
              />
            </Field>
            <Field
              label="Usage Samples Every (Seconds)"
              keepHint
              hint="0 to 60. 0 writes each one at once."
            >
              <input
                type="number"
                min={0}
                max={60}
                value={form.sampleBatchSeconds}
                onChange={(e) =>
                  set({ sampleBatchSeconds: seconds(e.target.value) })
                }
              />
            </Field>
          </div>
          <p className="muted small">
            A restart of Valkey loses what was not written yet: at most these
            few seconds of last-seen times and samples. Alerts are decided at
            once and never wait for a batch.
          </p>
        </fieldset>
        <fieldset className="performance-fields">
          <legend>Shared Limits and Duplicates</legend>
          <div className="form-grid performance-grid">
            {limitFields.map((f) => (
              <Field key={f.key} label={f.label} keepHint hint={f.hint}>
                <input
                  type="number"
                  min={f.min}
                  max={f.max}
                  value={form[f.key]}
                  onChange={(e) => set({ [f.key]: seconds(e.target.value) })}
                />
              </Field>
            ))}
          </div>
          <p className="help-text muted small">
            With Valkey, every Core counts against the same limits and knows the
            last delivery each Core received. Without it, with the performance
            layer off, or while Valkey does not answer, each Core counts and
            remembers on its own. Repeated alert events within the window are
            answered without being queued again; a change, such as resolving,
            always is.
          </p>
        </fieldset>
        <fieldset disabled={!form.enabled} className="performance-fields">
          <legend>Live State and Memory</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={form.liveState}
              onChange={(e) => set({ liveState: e.target.checked })}
            />
            Serve Live Server State From Valkey
          </label>
          <Field
            label="Cache Share of Valkey Memory (%)"
            keepHint
            hint="10 to 90. Above it, Core stops caching so rate limits and batched writes always fit."
          >
            <input
              type="number"
              min={10}
              max={90}
              value={form.cacheMemoryPercent}
              onChange={(e) =>
                set({ cacheMemoryPercent: seconds(e.target.value) })
              }
            />
          </Field>
        </fieldset>
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy || !dirty}>
            Save Performance Settings
          </button>
          {dirty && (
            <button type="button" disabled={busy} onClick={() => load(saved)}>
              Discard Changes
            </button>
          )}
        </div>
      </form>
      {status && (
        <>
          <h4>Now</h4>
          <Facts
            items={[
              [
                "Valkey",
                !conn?.configured
                  ? "Not configured"
                  : [
                      conn.password ? "Password" : "No password",
                      conn.tls ? "TLS" : "No TLS",
                      conn.separate
                        ? `Separate cache instance (${conn.cachePassword ? "password" : "no password"}, ${conn.cacheTLS ? "TLS" : "no TLS"})`
                        : "Cache shares it",
                    ].join(" · "),
              ],
              [
                "Cache Memory",
                mem
                  ? `${formatBytes(mem.used)} of ${mem.limit ? formatBytes(mem.limit) : "no limit"} (${memoryShare(mem)}), policy ${mem.policy || "unknown"}`
                  : "Unknown",
              ],
              [
                "Batched Writes",
                status.seenBatching || status.sampleBatching ? (
                  <>
                    On
                    {status.lastFlush && (
                      <>
                        , last written <Ago at={status.lastFlush} />
                      </>
                    )}
                  </>
                ) : (
                  "Written at once"
                ),
              ],
              [
                "Live State",
                status.liveState ? "From Valkey" : "From PostgreSQL",
              ],
            ]}
          />
          <TableWrap>
            <table aria-label="Cached answers">
              <thead>
                <tr>
                  <th>ANSWERS</th>
                  <th>FROM CACHE</th>
                  <th>READ LIVE</th>
                </tr>
              </thead>
              <tbody>
                {allKinds.map((k) => {
                  const s = status.stats.kinds.find((x) => x.kind === k.kind);
                  return (
                    <tr key={k.kind}>
                      <td>{k.label}</td>
                      <td>{s?.hits ?? 0}</td>
                      <td>{s?.misses ?? 0}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
          <p className="help-text muted small">
            Counted by this Core since it started. Last-seen times kept{" "}
            {status.stats.seenBuffered}, written at once{" "}
            {status.stats.seenDirect}; samples kept{" "}
            {status.stats.sampleBuffered}, written at once{" "}
            {status.stats.sampleDirect}; tenants' last-seen writes that failed
            and were tried again {status.stats.seenFailed}; samples the database
            refused and dropped {status.stats.sampleDropped}. Requests over a
            shared limit {status.stats.limited}; repeated deliveries answered
            without work {status.stats.duplicates}.
          </p>
          {status.stats.lastError && (
            <p className="muted small">
              Last Valkey error: {status.stats.lastError}
            </p>
          )}
        </>
      )}
      <PageTiming />
    </section>
  );
}

// PageTiming shows how long pages took to show their data in this browser
// (lib/pagetiming.ts).
export function PageTiming() {
  const [rows, setRows] = useState(() => pageRows(readTimes()));
  return (
    <>
      <h4>Time to Usable Data</h4>
      <p className="help-text muted small">
        Measured in this browser, from opening a page until its data shows. A
        first visit is the first since the app was opened or reloaded. The last
        100 visits of each kind are kept in this browser and never sent
        anywhere.
      </p>
      {rows.length === 0 ? (
        <p className="muted">No pages measured yet.</p>
      ) : (
        <>
          <TableWrap>
            <table aria-label="Time to usable data by page">
              <thead>
                <tr>
                  <th scope="col">PAGE</th>
                  <th scope="col">FIRST VISITS</th>
                  <th scope="col">FIRST P50</th>
                  <th scope="col">FIRST P95</th>
                  <th scope="col">REPEAT VISITS</th>
                  <th scope="col">REPEAT P50</th>
                  <th scope="col">REPEAT P95</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.page}>
                    <th scope="row">{r.page}</th>
                    <td>{r.first.count}</td>
                    <td>{formatMs(r.first.p50)}</td>
                    <td>{formatMs(r.first.p95)}</td>
                    <td>{r.repeat.count}</td>
                    <td>{formatMs(r.repeat.p50)}</td>
                    <td>{formatMs(r.repeat.p95)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          <div className="button-row">
            <button
              type="button"
              onClick={() => setRows(pageRows(readTimes()))}
            >
              Refresh Times
            </button>
            <button
              type="button"
              onClick={() => {
                clearTimes();
                setRows([]);
              }}
            >
              Clear Times
            </button>
          </div>
        </>
      )}
    </>
  );
}
