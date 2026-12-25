// Live Data on Telemetry Storage (administrators): how fresh each ingest
// path is (the time from a sample's timestamp to it being readable), what
// collection intervals cost in samples per second, how often panel reads
// are shared, and the instance's live settings: the default collection
// interval, the fastest refresh people may choose and panel streams.
import { useState } from "react";
import { api, message } from "../../../lib/api";
import { ErrorBox, Field } from "../../../components/ui";
import { Panel, Status } from "../../../components/workspace";
import { HelpTip } from "../../../components/HelpTip";
import { LiveForm, useLiveForm } from "./common";
import { loadLiveSettings } from "../../dashboard/live";
import { differs, SettingScope } from "../../../components/SettingsSection";

export type LiveSettings = {
  defaultIntervalSeconds: number;
  minRefreshSeconds: number;
  streaming: boolean;
};

export type PathAge = {
  path: string;
  p50Seconds: number;
  p95Seconds: number;
  samples: number;
  lastAt?: string;
};

export type SampleRate = {
  intervalSeconds: number;
  samplesPerSecond: number;
  exceeded: boolean;
};

const pathNames: Record<string, string> = {
  agent: "Agents",
  scrape: "Scrape jobs",
  otlp: "OpenTelemetry (OTLP)",
  remote_write: "Remote write",
  import: "Imports",
  core: "Core's own metrics",
};

const secs = (n: number) =>
  n < 10 ? `${n.toFixed(1)} s` : `${Math.round(n).toLocaleString()} s`;

// LiveDataPanel shows freshness, sample rates and shared reads.
export function LiveDataPanel({
  freshness,
  sampleRates,
  samplesPerSecond,
  counters,
}: {
  freshness?: PathAge[];
  sampleRates?: SampleRate[];
  samplesPerSecond?: number;
  counters: Record<string, number>;
}) {
  const hits = counters.queryCacheHits ?? 0;
  const shared = counters.queryCacheShared ?? 0;
  const misses = counters.queryCacheMisses ?? 0;
  const reads = hits + shared + misses;
  return (
    <Panel
      title="Live Data"
      meta={
        <HelpTip as="span" doc="observe">
          How quickly new data can be read, and what faster collection costs
        </HelpTip>
      }
    >
      <h3 className="ox-subhead">Freshness by Ingest Path</h3>
      <p className="help-text">
        The time from a sample&apos;s timestamp until a query can read it, over
        recent writes. Agents and scrape jobs add up to one collection interval
        before they send.
      </p>
      {freshness?.length ? (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Freshness by ingest path"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Path</th>
                <th scope="col" className="num">
                  Typical (p50)
                </th>
                <th scope="col" className="num">
                  Slowest (p95)
                </th>
                <th scope="col" className="num">
                  Samples Measured
                </th>
              </tr>
            </thead>
            <tbody>
              {freshness.map((p) => (
                <tr key={p.path}>
                  <th scope="row">{pathNames[p.path] ?? p.path}</th>
                  <td className="num">{secs(p.p50Seconds)}</td>
                  <td className="num">{secs(p.p95Seconds)}</td>
                  <td className="num">{p.samples.toLocaleString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="muted">
          Nothing has been written since Core started, so there is nothing to
          measure yet.
        </p>
      )}
      <h3 className="ox-subhead">Samples per Second by Collection Interval</h3>
      <p className="help-text">
        Every active series sends one sample per interval. Now:{" "}
        {(samplesPerSecond ?? 0).toLocaleString(undefined, {
          maximumFractionDigits: 0,
        })}{" "}
        samples per second.
      </p>
      {sampleRates?.length ? (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Samples per second by collection interval"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Interval</th>
                <th scope="col" className="num">
                  Samples per Second
                </th>
                <th scope="col">Postgres Store</th>
              </tr>
            </thead>
            <tbody>
              {sampleRates.map((r) => (
                <tr key={r.intervalSeconds}>
                  <th scope="row">Every {r.intervalSeconds} s</th>
                  <td className="num">
                    {r.samplesPerSecond.toLocaleString(undefined, {
                      maximumFractionDigits: 0,
                    })}
                  </td>
                  <td>
                    {r.exceeded ? (
                      <Status tone="warn">Above Comfortable</Status>
                    ) : (
                      <Status tone="good">Comfortable</Status>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      <h3 className="ox-subhead">Shared Panel Reads</h3>
      <p className="help-text">
        Panels that ask the same question at the same moment share one read.
        Since Core started: {reads.toLocaleString()} reads,{" "}
        {(hits + shared).toLocaleString()} answered from a shared read,{" "}
        {(counters.panelStreams ?? 0).toLocaleString()} panel streams open now.
      </p>
    </Panel>
  );
}

// LiveSettingsForm edits the instance's live settings.
export function LiveSettingsForm<
  S extends { live?: LiveSettings; version: number },
>({ settings, onSaved }: { settings: S; onSaved: (s: S) => void }) {
  const init = (x: S): LiveSettings =>
    x.live ?? {
      defaultIntervalSeconds: 15,
      minRefreshSeconds: 5,
      streaming: true,
    };
  const [v, setV] = useState<LiveSettings>(init(settings));
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const live = useLiveForm(settings, {
    values: v,
    init,
    apply: setV,
    version: (x) => x.version,
  });
  const set = (p: Partial<LiveSettings>) => {
    setSaved(false);
    setV({ ...v, ...p });
  };
  return (
    <Panel title="Live Updates">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setError("");
          api<S>("/observe/settings", "PUT", {
            ...(live.base ?? settings),
            live: v,
          })
            .then((x) => {
              onSaved(x);
              setSaved(true);
              void loadLiveSettings(true);
            })
            .catch((err) => setError(message(err)));
        }}
      >
        <SettingScope
          scope="instance"
          changed={differs(v, init(live.base ?? settings))}
        />

        <div className="ox-grid ox-fields">
          <Field
            helpDoc="observe"
            label="Default Collection Interval"
            hint="How often agents collect metrics and scrape jobs read, unless one sets its own"
          >
            <select
              value={v.defaultIntervalSeconds}
              onChange={(e) =>
                set({ defaultIntervalSeconds: Number(e.target.value) })
              }
            >
              {[5, 10, 15, 30, 60, 120, 300].map((s) => (
                <option key={s} value={s}>
                  Every {s} s{s === 15 ? " (recommended)" : ""}
                </option>
              ))}
            </select>
          </Field>
          <Field
            helpDoc="observe"
            label="Fastest Refresh"
            hint="The shortest refresh interval people may choose on dashboards and Explore"
          >
            <select
              value={v.minRefreshSeconds}
              onChange={(e) =>
                set({ minRefreshSeconds: Number(e.target.value) })
              }
            >
              {[5, 10, 15, 30, 60].map((s) => (
                <option key={s} value={s}>
                  Every {s} s
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Panel Streams"
            hint="A refreshing dashboard keeps one connection open and receives only new points"
          >
            <label className="checkbox">
              <input
                type="checkbox"
                checked={v.streaming}
                onChange={(e) => set({ streaming: e.target.checked })}
              />{" "}
              Stream Live Panels
            </label>
          </Field>
        </div>
        {v.defaultIntervalSeconds < 15 && (
          <p className="help-text" role="note">
            <Status tone="warn">More data</Status> A {v.defaultIntervalSeconds}{" "}
            s interval writes {15 / v.defaultIntervalSeconds}× the samples of
            the 15 s default. Check Samples per Second above before saving.
          </p>
        )}
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary">
            Save Live Updates
          </button>
          {saved && <Status tone="good">Saved</Status>}
        </div>
      </form>
    </Panel>
  );
}
