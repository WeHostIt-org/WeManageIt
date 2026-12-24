// Telemetry storage (#observe/storage, administrators): how much each
// signal holds, the thresholds past which Postgres is not the right store
// (with the recommendation), retention, and the engine per signal: an
// installed add-on or an external address, optionally migrating data.
import { useState } from "react";
import { api, message, type User } from "../../../lib/api";
import { ErrorBox, Field, Modal } from "../../../components/ui";
import {
  bytes,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
} from "../../../components/workspace";
import { LiveForm, Note, useLiveForm, useLoad } from "./common";
import { currentEdition, serves } from "../../../lib/edition";
import { HelpTip } from "../../../components/HelpTip";
import {
  LiveDataPanel,
  LiveSettingsForm,
  type LiveSettings,
  type PathAge,
  type SampleRate,
} from "./LiveData";
import { differs, SettingScope } from "../../../components/SettingsSection";

// Storage engines are Core add-ons or addresses that only the full
// WeManageIt switches to; a standalone app such as WeObserveIt keeps every
// signal in PostgreSQL, and can only move a store back there.
const withEngines = () => serves(currentEdition(), "addons");

type Backend = {
  kind: string;
  addon?: string;
  url?: string;
  allowPrivate: boolean;
  hasToken: boolean;
  migration?: string;
  experimental?: boolean;
};
type Retention = {
  rawDays: number;
  fiveMinDays: number;
  hourDays: number;
  logDays: number;
  traceDays: number;
};
type Settings = {
  enabled: boolean;
  retention: Retention;
  budgets: Record<string, number>;
  backends: Record<Signal, Backend>;
  agentLogs: string;
  grafanaCom: boolean;
  selfMetrics: boolean;
  localTraces: boolean;
  live?: LiveSettings;
  version: number;
};
type Threshold = {
  signal: string;
  measure: string;
  value: number;
  limit: number;
  exceeded: boolean;
  recommendation: string;
};
type Addon = {
  id: string;
  name: string;
  signal: string;
  installed: boolean;
  server: string;
  url: string;
  state: string;
  inUse: boolean;
};
type Storage = {
  usage: {
    activeSeries: number;
    logStreams: number;
    bytes: Record<string, number>;
  };
  counters: Record<string, number>;
  trigram: { available: boolean; reason?: string };
  thresholds: Threshold[];
  addons: Addon[] | null;
  backends: Record<Signal, Backend>;
  retention: Retention;
  /** migrationProgress says how far a running copy has got. */
  migrationProgress?: Partial<Record<Signal, string>>;
  freshness?: PathAge[];
  sampleRates?: SampleRate[];
  samplesPerSecond?: number;
};
type Signal = "metrics" | "logs" | "traces";

const engines: Record<Signal, [string, string][]> = {
  metrics: [
    ["postgres", "Postgres (built in)"],
    ["victoriametrics", "VictoriaMetrics"],
  ],
  logs: [
    ["postgres", "Postgres (built in)"],
    ["victorialogs", "VictoriaLogs"],
  ],
  traces: [
    ["postgres", "Postgres (built in)"],
    ["jaeger", "Jaeger v2"],
    ["victoriatraces", "VictoriaTraces (experimental)"],
  ],
};
const engineName = (s: Signal, k: string) =>
  engines[s].find(([id]) => id === k)?.[1] ?? k;
const migrationWords: Record<string, string> = {
  copying: "Copying data",
  verified: "Copy verified",
  done: "Migrated",
};

export default function TelemetryStorage(_props: { user: User }) {
  // Measuring is slow, so this follows changes (a switch, a copy's
  // progress, add-ons) rather than polling often.
  const storage = useLoad(() => api<Storage>("/observe/storage"), [], {
    keys: ["api:/observe/storage", "api:/observe/settings", "api:/addons"],
    poll: 60_000,
  });
  const settings = useLoad(() => api<Settings>("/observe/settings"), [], {
    keys: ["api:/observe/settings"],
  });
  const [switching, setSwitching] = useState<Signal | null>(null);
  const s = storage.data;
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Telemetry Storage" }]}
        title="Telemetry Storage"
      />
      <ErrorBox error={storage.error || settings.error} />
      {storage.loading && !s && <p role="status">Measuring the store…</p>}
      {s && (
        <>
          {!s.trigram.available && (
            <p className="ox-note" role="note">
              <Status tone="warn">Fast text search is unavailable</Status> The
              pg_trgm extension could not be created
              {s.trigram.reason ? ` (${s.trigram.reason})` : ""}. Log search
              falls back to slower scans; ask your database administrator to
              allow it.
            </p>
          )}
          <MetricStrip
            label="Usage"
            items={[
              {
                label: "Active series",
                value: s.usage.activeSeries.toLocaleString(),
                detail: "seen in the last hour",
              },
              {
                label: "Metric storage",
                value: bytes(s.usage.bytes.metrics ?? -1),
              },
              {
                label: "Log streams",
                value: s.usage.logStreams.toLocaleString(),
                detail: bytes(s.usage.bytes.logs ?? -1),
              },
              {
                label: "Trace storage",
                value: bytes(s.usage.bytes.traces ?? -1),
              },
            ]}
          />
          <Panel
            title="Thresholds"
            meta={
              <HelpTip as="span" doc="observe">
                Past these, an engine serves better than Postgres
              </HelpTip>
            }
            flush
          >
            <div
              className="table-scroll"
              tabIndex={0}
              role="region"
              aria-label="Thresholds"
            >
              <table className="ox-table">
                <thead>
                  <tr>
                    <th scope="col">Measure</th>
                    <th scope="col">Signal</th>
                    <th scope="col" className="num">
                      Now
                    </th>
                    <th scope="col" className="num">
                      Comfortable up to
                    </th>
                    <th scope="col">State</th>
                  </tr>
                </thead>
                <tbody>
                  {s.thresholds.map((t) => (
                    <tr key={t.measure}>
                      <th scope="row">{t.measure}</th>
                      <td>{t.signal}</td>
                      <td className="num">
                        {t.value.toLocaleString(undefined, {
                          maximumFractionDigits: 2,
                        })}
                      </td>
                      <td className="num">{t.limit.toLocaleString()}</td>
                      <td>
                        {t.exceeded ? (
                          <Status tone="warn">Above</Status>
                        ) : (
                          <Status tone="good">Within</Status>
                        )}
                        {t.recommendation && (
                          <span className="ox-detail">{t.recommendation}</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Panel>
          <LiveDataPanel
            freshness={s.freshness}
            sampleRates={s.sampleRates}
            samplesPerSecond={s.samplesPerSecond}
            counters={s.counters ?? {}}
          />
          <Panel title="Engines" meta="The store per signal" flush>
            <div
              className="table-scroll"
              tabIndex={0}
              role="region"
              aria-label="Engines"
            >
              <table className="ox-table">
                <thead>
                  <tr>
                    <th scope="col">Signal</th>
                    <th scope="col">Engine</th>
                    <th scope="col">Where</th>
                    <th scope="col">Migration</th>
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {(["metrics", "logs", "traces"] as Signal[]).map((sig) => {
                    const b = s.backends[sig] ?? { kind: "postgres" };
                    return (
                      <tr key={sig}>
                        <th scope="row">
                          {sig[0].toUpperCase() + sig.slice(1)}
                        </th>
                        <td>
                          {engineName(sig, b.kind)}
                          {b.experimental && (
                            <span className="ox-detail">Experimental</span>
                          )}
                        </td>
                        <td>
                          {b.kind === "postgres"
                            ? `${currentEdition().product}'s database`
                            : b.addon
                              ? `Add-on ${s.addons?.find((a) => a.id === b.addon)?.name ?? b.addon}`
                              : b.url || "Unknown"}
                        </td>
                        <td>
                          {b.migration ? (
                            <Status
                              tone={b.migration === "done" ? "good" : "warn"}
                            >
                              {migrationWords[b.migration] ?? b.migration}
                            </Status>
                          ) : (
                            "None"
                          )}
                          {s.migrationProgress?.[sig] && (
                            <span className="ox-detail" aria-live="polite">
                              {s.migrationProgress[sig]}
                            </span>
                          )}
                        </td>
                        <td>
                          {(withEngines() || b.kind !== "postgres") && (
                            <button
                              type="button"
                              onClick={() => setSwitching(sig)}
                            >
                              Change
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </Panel>
          {withEngines() && (
            <Panel title="Installed Add-Ons" flush>
              {(s.addons ?? []).length === 0 ? (
                <p className="muted ox-pad">
                  No storage add-ons are installed.{" "}
                  <HelpTip as="span" doc="observe">
                    Install VictoriaMetrics, VictoriaLogs or Jaeger as Core
                    add-ons, or use an external address.
                  </HelpTip>
                </p>
              ) : (
                <div
                  className="table-scroll"
                  tabIndex={0}
                  role="region"
                  aria-label="Add-ons"
                >
                  <table className="ox-table">
                    <thead>
                      <tr>
                        <th scope="col">Add-on</th>
                        <th scope="col">For</th>
                        <th scope="col">State</th>
                        <th scope="col">Server</th>
                        <th scope="col">
                          <span className="sr-only">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {(s.addons ?? []).map((a) => (
                        <tr key={a.id}>
                          <th scope="row">{a.name}</th>
                          <td>{a.signal}</td>
                          <td>
                            <Status
                              tone={
                                a.state === "running"
                                  ? "good"
                                  : a.installed
                                    ? "warn"
                                    : "neutral"
                              }
                            >
                              {a.state ||
                                (a.installed ? "Installed" : "Not installed")}
                            </Status>
                            {a.inUse && (
                              <span className="ox-detail">In use</span>
                            )}
                          </td>
                          <td>{a.server}</td>
                          <td>
                            {!a.inUse && a.installed && (
                              <button
                                type="button"
                                onClick={() => setSwitching(a.signal as Signal)}
                              >
                                Use as {a.signal} Store
                              </button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </Panel>
          )}
        </>
      )}
      {settings.data && (
        <LiveSettingsForm
          settings={settings.data}
          onSaved={(x) => settings.setData(x)}
        />
      )}
      {settings.data && (
        <RetentionForm
          settings={settings.data}
          onSaved={(x) => settings.setData(x)}
        />
      )}
      {switching && s && (
        <BackendForm
          signal={switching}
          current={s.backends[switching]}
          addons={(s.addons ?? []).filter(
            (a) => a.signal === switching && a.installed,
          )}
          onClose={() => setSwitching(null)}
          onSaved={() => {
            setSwitching(null);
            void storage.reload();
          }}
        />
      )}
    </div>
  );
}

function RetentionForm({
  settings,
  onSaved,
}: {
  settings: Settings;
  onSaved: (s: Settings) => void;
}) {
  const [r, setR] = useState(settings.retention);
  const [agentLogs, setAgentLogs] = useState(settings.agentLogs);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const live = useLiveForm(settings, {
    values: { r, agentLogs },
    init: (x: Settings) => ({ r: x.retention, agentLogs: x.agentLogs }),
    apply: (v) => {
      setR(v.r);
      setAgentLogs(v.agentLogs);
    },
    version: (x) => x.version,
  });
  const field = (k: keyof Retention, label: string, hint?: string) => (
    <Field helpDoc="observe" label={label} hint={hint}>
      <input
        type="number"
        min={1}
        value={r[k]}
        onChange={(e) => {
          setSaved(false);
          setR({ ...r, [k]: Number(e.target.value) });
        }}
      />
    </Field>
  );
  return (
    <Panel title="Retention">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setError("");
          api<Settings>("/observe/settings", "PUT", {
            ...(live.base ?? settings),
            retention: r,
            agentLogs,
          })
            .then((x) => {
              onSaved(x);
              setSaved(true);
            })
            .catch((err) => setError(message(err)));
        }}
      >
        <SettingScope
          scope="instance"
          changed={
            differs(r, (live.base ?? settings).retention) ||
            agentLogs !== (live.base ?? settings).agentLogs
          }
        />

        <div className="ox-grid ox-fields">
          {field("rawDays", "Raw Metric Samples (Days)", "Up to 400")}
          {field(
            "fiveMinDays",
            "5-Minute Rollups (Days)",
            "At least the raw days",
          )}
          {field(
            "hourDays",
            "Hourly Rollups (Days)",
            "At least the 5-minute days",
          )}
          {field("logDays", "Logs (Days)", "Up to 400")}
          {field("traceDays", "Traces (Days)", "Up to 90")}
          <Field label="Default Agent Log Collection">
            <select
              value={agentLogs}
              onChange={(e) => setAgentLogs(e.target.value)}
            >
              <option value="errors">Warnings and errors</option>
              <option value="all">Everything</option>
              <option value="off">Off</option>
            </select>
          </Field>
        </div>
        <HelpTip doc="observe" className="muted ox-small">
          Retention applies to the Postgres store; engines keep their own
          retention.
        </HelpTip>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary">
            Save Retention
          </button>
          {saved && <Status tone="good">Saved</Status>}
        </div>
      </form>
    </Panel>
  );
}

function BackendForm({
  signal,
  current,
  addons,
  onClose,
  onSaved,
}: {
  signal: Signal;
  current: Backend;
  addons: Addon[];
  onClose: () => void;
  onSaved: () => void;
}) {
  // Without engines the only choice is to move back to Postgres.
  const choices = withEngines()
    ? engines[signal]
    : engines[signal].filter(([id]) => id === "postgres");
  const [kind, setKind] = useState(
    withEngines() ? (current?.kind ?? "postgres") : "postgres",
  );
  const [where, setWhere] = useState<"addon" | "url">(
    addons.length ? "addon" : "url",
  );
  const [addon, setAddon] = useState(current?.addon || addons[0]?.id || "");
  const [url, setUrl] = useState(current?.url ?? "");
  const [token, setToken] = useState("");
  const [allowPrivate, setAllowPrivate] = useState(
    current?.allowPrivate ?? false,
  );
  const [migrate, setMigrate] = useState(true);
  const [experimental, setExperimental] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // Someone else may switch this store while the dialog is open.
  const live = useLiveForm(current, {
    values: { kind, addon, url, allowPrivate },
    init: (b: Backend) => ({
      kind: b.kind ?? "postgres",
      addon: b.addon || addons[0]?.id || "",
      url: b.url ?? "",
      allowPrivate: b.allowPrivate ?? false,
    }),
    apply: (v) => {
      setKind(v.kind);
      setAddon(v.addon);
      setUrl(v.url);
      setAllowPrivate(v.allowPrivate);
    },
    version: (b) => [b.kind, b.addon, b.url, b.allowPrivate, b.hasToken],
  });
  const needsExperimental = kind === "victoriatraces";
  const save = () => {
    setBusy(true);
    setError("");
    const body =
      kind === "postgres"
        ? { kind, migrate }
        : {
            kind,
            addon: where === "addon" ? addon : "",
            url: where === "url" ? url : "",
            allowPrivate: where === "addon" ? true : allowPrivate,
            token,
            experimental,
            migrate,
          };
    api(`/observe/storage/backends/${signal}`, "POST", body)
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal title={`Store for ${signal}`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <Note help>
          Changing a store asks you to confirm your sign-in. Queries keep
          working while data is copied.
        </Note>
        <Field label="Engine">
          <select value={kind} onChange={(e) => setKind(e.target.value)}>
            {choices.map(([id, name]) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </select>
        </Field>
        {kind !== "postgres" && (
          <>
            <fieldset className="segmented">
              <legend>Where it runs</legend>
              <label>
                <input
                  type="radio"
                  name="where"
                  checked={where === "addon"}
                  disabled={!addons.length}
                  onChange={() => setWhere("addon")}
                />
                An installed add-on
              </label>
              <label>
                <input
                  type="radio"
                  name="where"
                  checked={where === "url"}
                  onChange={() => setWhere("url")}
                />
                An external address
              </label>
            </fieldset>
            {where === "addon" ? (
              <Field label="Add-on">
                <select
                  value={addon}
                  onChange={(e) => setAddon(e.target.value)}
                >
                  {addons.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name} on {a.server}
                    </option>
                  ))}
                </select>
              </Field>
            ) : (
              <>
                <Field label="Address">
                  <input
                    type="url"
                    value={url}
                    onChange={(e) => setUrl(e.target.value)}
                    required
                    placeholder="https://victoria.example.com:8428"
                  />
                </Field>
                <Field
                  label={
                    current?.hasToken
                      ? "Bearer token (stored; leave empty to keep)"
                      : "Bearer token (optional)"
                  }
                >
                  <input
                    type="password"
                    autoComplete="new-password"
                    value={token}
                    onChange={(e) => setToken(e.target.value)}
                  />
                </Field>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={allowPrivate}
                    onChange={(e) => setAllowPrivate(e.target.checked)}
                  />
                  Allow a private network address
                </label>
              </>
            )}
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={migrate}
            onChange={(e) => setMigrate(e.target.checked)}
          />
          Copy existing data to the new store
        </label>
        {needsExperimental && (
          <label className="check">
            <input
              type="checkbox"
              checked={experimental}
              onChange={(e) => setExperimental(e.target.checked)}
            />
            I understand VictoriaTraces is experimental and its data may need to
            be discarded later
          </label>
        )}
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button
            type="submit"
            className="primary"
            disabled={busy || (needsExperimental && !experimental)}
          >
            {busy ? "Switching…" : "Switch the Store"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
