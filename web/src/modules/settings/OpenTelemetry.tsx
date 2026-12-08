import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Waypoints, Plus, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, LiveNotice } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { useFormErrors } from "../../lib/formErrors";
import { Ago, Facts, Status } from "../../components/workspace";
import { HelpTip } from "../../components/HelpTip";

type Stats = {
  spans: number;
  logs: number;
  droppedSpans: number;
  droppedLogs: number;
  lastExport: string | null;
  lastError: string;
};
type Settings = {
  enabled: boolean;
  endpoint: string;
  headers: { name: string; hasValue: boolean }[];
  serviceName: string;
  sampleRatio: number;
  traces: boolean;
  logs: boolean;
  version: number;
  stats: Stats;
};
type HeaderRow = { name: string; value: string; stored: boolean };

// OpenTelemetry sends Core's traces (requests, executions and outbound
// HTTP) and its service logs to an OpenTelemetry collector.
export function OpenTelemetry() {
  const [s, setS] = useState<Settings | null>(null),
    [endpoint, setEndpoint] = useState(""),
    [service, setService] = useState("wemanageit"),
    [ratio, setRatio] = useState(100),
    [traces, setTraces] = useState(true),
    [logs, setLogs] = useState(true),
    [headers, setHeaders] = useState<HeaderRow[]>([]),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  // Errors from Core show under the field they name.
  const errs = useFormErrors({
      endpoint: ["endpoint", "collector"],
      service: ["service name"],
      ratio: ["sample", "ratio"],
      headers: ["header", "headers"],
    }),
    error = errs.error,
    setError = errs.setForm;
  function show(v: Settings) {
    setS(v);
    setEndpoint(v.endpoint);
    setService(v.serviceName);
    setRatio(Math.round(v.sampleRatio * 100));
    setTraces(v.traces);
    setLogs(v.logs);
    setHeaders(
      v.headers.map((h) => ({ name: h.name, value: "", stored: h.hasValue })),
    );
  }
  const load = () => api<Settings>("/opentelemetry").then(show);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  const live = useSettingsCard(
    "opentelemetry",
    ["api:/opentelemetry"],
    load,
    !!s &&
      (endpoint !== s.endpoint ||
        service !== s.serviceName ||
        ratio !== Math.round(s.sampleRatio * 100) ||
        traces !== s.traces ||
        logs !== s.logs ||
        headers.length !== s.headers.length ||
        headers.some((h, i) => h.value !== "" || h.name !== s.headers[i].name)),
  );
  if (!s)
    return (
      <section className="panel" aria-label="OpenTelemetry">
        <h3>
          <Waypoints size={20} />
          OpenTelemetry
        </h3>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" kind="card" />
        )}
      </section>
    );
  async function act(fn: () => Promise<Settings>, done: string) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      show(await fn());
      setNotice(done);
    } catch (e) {
      errs.fail(e);
    } finally {
      setBusy(false);
    }
  }
  const save = (enabled: boolean) =>
    act(
      () =>
        api<Settings>("/opentelemetry", "PUT", {
          enabled,
          endpoint,
          serviceName: service,
          sampleRatio: ratio / 100,
          traces,
          logs,
          headers: headers
            .filter((h) => h.name.trim())
            .map((h) => ({ name: h.name.trim(), value: h.value })),
          version: s.version,
        }),
      enabled
        ? "Export is on. Spans and logs go out every few seconds."
        : "Export is off.",
    );
  function submit(e: FormEvent) {
    e.preventDefault();
    void save(s!.enabled);
  }
  const st = s.stats;
  const dropped = st.droppedSpans + st.droppedLogs;
  return (
    <section className="panel otel-panel" aria-label="OpenTelemetry">
      <h3>
        <Waypoints size={20} />
        OpenTelemetry
      </h3>
      <HelpTip doc="settings.opentelemetry" className="muted">
        Sends traces of API requests, executions and outbound HTTP requests, and
        Core&apos;s service logs, to an OpenTelemetry collector over OTLP/HTTP.
      </HelpTip>
      <p>
        {!s.enabled ? (
          <Status tone="neutral">Off: nothing is sent</Status>
        ) : st.lastError ? (
          <Status tone="bad">Failing: {st.lastError}</Status>
        ) : (
          <Status tone="good">Exporting to {s.endpoint}</Status>
        )}
      </p>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} stay />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {s.enabled && (
        <Facts
          items={[
            ["Spans sent", st.spans.toLocaleString()],
            ["Log records sent", st.logs.toLocaleString()],
            [
              "Dropped",
              dropped
                ? `${dropped.toLocaleString()} (collector refused or buffer full)`
                : "None",
            ],
            [
              "Last export",
              st.lastExport ? <Ago at={st.lastExport} /> : "Not yet",
            ],
          ]}
        />
      )}
      <form ref={errs.formRef} onSubmit={submit}>
        <div className="form-grid">
          <Field
            label="Collector endpoint"
            {...errs.field("endpoint")}
            hint="Its OTLP/HTTP address, such as https://otel.example.org:4318."
          >
            <input
              value={endpoint}
              onChange={(e) => setEndpoint(e.target.value)}
              spellCheck={false}
            />
          </Field>
          <Field
            label="Service name"
            {...errs.field("service")}
            hint="service.name on every span and log."
          >
            <input
              value={service}
              onChange={(e) => setService(e.target.value)}
            />
          </Field>
          <Field
            helpDoc="settings.opentelemetry"
            label="Sample traces (%)"
            {...errs.field("ratio")}
            hint="Of traces Core starts. A caller's sampled trace is always followed."
          >
            <input
              type="number"
              min={0}
              max={100}
              value={ratio}
              onChange={(e) => setRatio(Number(e.target.value))}
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={traces}
            onChange={(e) => setTraces(e.target.checked)}
          />
          Export traces
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={logs}
            onChange={(e) => setLogs(e.target.checked)}
          />
          Export service logs
        </label>
        <fieldset className="otel-headers">
          <legend>Headers</legend>
          <p className="muted small">
            <HelpTip as="span" doc="settings.opentelemetry">
              Sent with every export, such as Authorization.
            </HelpTip>{" "}
            Values are stored encrypted and never shown; leave one empty to keep
            it.
          </p>
          {headers.map((h, i) => (
            <div className="otel-header" key={i}>
              <input
                aria-label={`Header ${i + 1} name`}
                placeholder="Name"
                value={h.name}
                spellCheck={false}
                onChange={(e) =>
                  setHeaders(
                    headers.map((x, j) =>
                      j === i ? { ...x, name: e.target.value } : x,
                    ),
                  )
                }
              />
              <input
                aria-label={`Header ${i + 1} value`}
                type="password"
                placeholder={h.stored ? "Stored" : "Value"}
                value={h.value}
                autoComplete="new-password"
                onChange={(e) =>
                  setHeaders(
                    headers.map((x, j) =>
                      j === i ? { ...x, value: e.target.value } : x,
                    ),
                  )
                }
              />
              <button
                type="button"
                className="icon-button"
                aria-label={`Remove header ${h.name || i + 1}`}
                onClick={() => setHeaders(headers.filter((_, j) => j !== i))}
              >
                <X size={16} />
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setHeaders([...headers, { name: "", value: "", stored: false }])
            }
          >
            <Plus size={16} />
            Add Header
          </button>
        </fieldset>
        <div className="button-row">
          {s.enabled ? (
            <>
              <button type="submit" disabled={busy}>
                Save
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() =>
                  void act(
                    () => api<Settings>("/opentelemetry/test", "POST"),
                    "The collector accepted a test span and log record.",
                  )
                }
              >
                Send a Test
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => void save(false)}
              >
                Turn Export Off
              </button>
            </>
          ) : (
            <button
              type="button"
              disabled={busy || !endpoint}
              onClick={() => void save(true)}
            >
              Turn Export On
            </button>
          )}
        </div>
      </form>
    </section>
  );
}
