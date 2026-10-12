import { useEffect, useState } from "react";
import { BarChart3 } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field } from "../../components/ui";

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
  useEffect(() => {
    void api<Settings>("/telemetry")
      .then((v) => {
        setS(v);
        setCollector(v.collector);
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function act(fn: () => Promise<Settings>, done: string) {
    setBusy(true);
    try {
      setS(await fn());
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
        Anonymous telemetry
      </h3>
      <p className="muted">
        Off unless you turn it on. Once a week it sends a random installation
        ID, the version, operating system and database version, counts in ranges
        (such as 6–20 servers), agent platforms and which features are used.
        Never names, addresses, credentials, backup contents or vulnerability
        findings. Turning it off forgets the ID.
      </p>
      <ErrorBox error={error || s.error} />
      {notice && <p role="status">{notice}</p>}
      <Field
        label="Collector"
        hint="An https address that receives the report."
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
          disabled={busy}
          onChange={(e) => void save(e.target.checked)}
        />
        Send anonymous telemetry weekly
      </label>
      {s.sentAt && (
        <p className="muted small">
          Last sent {new Date(s.sentAt).toLocaleString()}.
        </p>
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
          Show what is sent
        </button>
        {s.enabled && (
          <button
            disabled={busy}
            onClick={() =>
              void act(() => api<Settings>("/telemetry/send", "POST"), "Sent.")
            }
          >
            Send now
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
