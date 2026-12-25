import { useEffect, useState } from "react";
import { BarChart3 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, LiveNotice } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Settings = {
  enabled: boolean;
  collector: string;
  sentAt: string | null;
  lastReport: unknown;
  error: string;
  version: number;
};

// Telemetry is optional, anonymous deployment telemetry: off until an
// administrator turns it on, with exactly what it sends shown first.
export function Telemetry() {
  const [s, setS] = useState<Settings | null>(null),
    [collector, setCollector] = useState(""),
    [preview, setPreview] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  function show(v: Settings) {
    setS(v);
    setCollector(v.collector);
  }
  const load = () => api<Settings>("/telemetry").then(show);
  useEffect(() => {
    load().catch((e) => setError(message(e)));
  }, []);
  const live = useSettingsCard(
    "telemetry",
    ["api:/telemetry"],
    load,
    !!s && collector !== s.collector,
  );
  async function act(fn: () => Promise<Settings>, done: string) {
    setBusy(true);
    try {
      show(await fn());
      setNotice(done);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!s) return <ErrorBox error={error} />;
  const save = (enabled: boolean) =>
    act(
      () =>
        api<Settings>("/telemetry", "PUT", {
          enabled,
          collector,
          version: s.version,
        }),
      enabled
        ? "Telemetry is on."
        : "Telemetry is off; its installation ID is forgotten.",
    );
  return (
    <section className="panel" aria-label="Telemetry">
      <h3>
        <BarChart3 size={20} />
        Anonymous Telemetry
      </h3>
      <p className="muted">
        WeManageIt never sends anything to its makers. This report goes only to
        a collector you run: once a week, a random installation ID, versions,
        counts in ranges and which features are used. Never names, addresses,
        credentials, backup contents or vulnerability findings.{" "}
        <HelpTip as="span" doc="settings.telemetry">
          Turning it off forgets the ID.
        </HelpTip>
      </p>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error || s.error} />
      {notice && <p role="status">{notice}</p>}
      <Field
        label="Collector"
        hint="An https address of your own that receives the report."
      >
        <input
          value={collector}
          onChange={(e) => setCollector(e.target.value)}
        />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={s.enabled}
          disabled={busy || (!s.enabled && !collector.trim())}
          onChange={(e) => void save(e.target.checked)}
        />
        Send anonymous telemetry weekly
      </label>
      {s.sentAt && (
        <p className="muted small">Last sent {formatDateTime(s.sentAt)}.</p>
      )}
      <div className="button-row">
        <button
          disabled={busy}
          onClick={() =>
            void api("/telemetry/preview")
              .then((r) => setPreview(JSON.stringify(r, null, 2)))
              .catch((e) => setError(message(e)))
          }
        >
          Show What Is Sent
        </button>
        {s.enabled && (
          <button
            disabled={busy}
            onClick={() =>
              void act(() => api<Settings>("/telemetry/send", "POST"), "Sent.")
            }
          >
            Send Now
          </button>
        )}
      </div>
      {preview && (
        <pre className="mono" aria-label="Telemetry report">
          {preview}
        </pre>
      )}
    </section>
  );
}
