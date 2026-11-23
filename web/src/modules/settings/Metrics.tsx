import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Activity } from "lucide-react";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, LiveNotice } from "../../components/ui";
import { useSettingsCard } from "./shell";
import { Facts, Status, Ago } from "../../components/workspace";

type Settings = {
  enabled: boolean;
  loopback: boolean;
  networks: string[];
  hasToken: boolean;
  issuedAt: string | null;
  lastScrape: string | null;
  lastScrapeFrom: string;
  version: number;
};

// Metrics turns Core's Prometheus endpoint on and decides who may scrape
// it: a scrape token shown once, this machine without one, and the
// networks scrapes may come from.
export function Metrics() {
  const [s, setS] = useState<Settings | null>(null),
    [networks, setNetworks] = useState(""),
    [loopback, setLoopback] = useState(false),
    [token, setToken] = useState(""),
    [preview, setPreview] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  function load(v: Settings) {
    setS(v);
    setNetworks(v.networks.join("\n"));
    setLoopback(v.loopback);
  }
  const reload = () => api<Settings>("/metrics/settings").then(load);
  useEffect(() => {
    reload().catch((e) => setError(message(e)));
  }, []);
  const live = useSettingsCard(
    "metrics",
    ["api:/metrics"],
    reload,
    !!s && (networks !== s.networks.join("\n") || loopback !== s.loopback),
  );
  async function act(fn: () => Promise<Settings>, done: string) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      load(await fn());
      setNotice(done);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!s)
    return (
      <section className="panel" aria-label="Prometheus metrics">
        <h3>
          <Activity size={20} />
          Prometheus Metrics
        </h3>
        {error ? (
          <ErrorBox error={error} />
        ) : (
          <LoadingPlaceholder label="Loading…" kind="card" />
        )}
      </section>
    );
  const save = (enabled: boolean) =>
    act(
      () =>
        api<Settings>("/metrics/settings", "PUT", {
          enabled,
          loopback,
          networks: networks.split(/[\s,]+/).filter(Boolean),
          version: s.version,
        }),
      enabled
        ? "Metrics are on. Scrapers can read /metrics."
        : "Metrics are off. /metrics answers 404.",
    );
  function submit(e: FormEvent) {
    e.preventDefault();
    void save(s!.enabled);
  }
  const endpoint = location.origin + "/metrics";
  return (
    <section className="panel metrics-panel" aria-label="Prometheus metrics">
      <h3>
        <Activity size={20} />
        Prometheus Metrics
      </h3>
      <p className="muted">
        Core serves request rates and latencies, executions, agents, workers,
        backup outcomes, its database pool and its own runtime in the Prometheus
        text format. Nothing is served until you turn it on.
      </p>
      <p>
        {s.enabled ? (
          <Status tone="good">Serving {endpoint}</Status>
        ) : (
          <Status tone="neutral">Off: /metrics answers 404</Status>
        )}
      </p>
      <LiveNotice stale={live.stale} onReload={live.reload} />
      <ErrorBox error={error} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      <Facts
        items={[
          [
            "Scrape token",
            s.hasToken && s.issuedAt ? (
              <Ago at={s.issuedAt} prefix="Issued " />
            ) : (
              "None issued"
            ),
          ],
          [
            "Last scrape",
            s.lastScrape ? (
              <>
                <Ago at={s.lastScrape} /> from {s.lastScrapeFrom}
              </>
            ) : (
              "Not scraped since Core started"
            ),
          ],
        ]}
      />
      {token && (
        <div className="metrics-token" role="status">
          <Field
            label="New scrape token"
            hint="Shown once. Configure your scraper with it as a bearer token (authorization: credentials in a Prometheus scrape_config). Issuing another replaces it."
          >
            <textarea
              readOnly
              rows={2}
              value={token}
              spellCheck={false}
              onFocus={(e) => e.currentTarget.select()}
            />
          </Field>
          <button type="button" onClick={() => setToken("")}>
            I Saved the Token
          </button>
        </div>
      )}
      <form onSubmit={submit}>
        <label className="check">
          <input
            type="checkbox"
            checked={loopback}
            onChange={(e) => setLoopback(e.target.checked)}
          />
          Allow scrapes from this machine without the token
        </label>
        <p className="muted small">
          For a scraper on Core&apos;s own host (127.0.0.1 or ::1). Requests a
          reverse proxy forwards never count as local.
        </p>
        <Field
          label="Allowed networks"
          hint="One address or CIDR range per line, such as 10.0.0.0/8. Leave empty to accept scrapes from anywhere that has the token."
        >
          <textarea
            rows={3}
            value={networks}
            spellCheck={false}
            onChange={(e) => setNetworks(e.target.value)}
          />
        </Field>
        <div className="button-row">
          <button type="submit" disabled={busy}>
            Save Access
          </button>
          {s.enabled ? (
            <button
              type="button"
              disabled={busy}
              onClick={() => void save(false)}
            >
              Turn Metrics Off
            </button>
          ) : (
            <button
              type="button"
              className="primary"
              disabled={busy || (!s.hasToken && !loopback)}
              title={
                !s.hasToken && !loopback
                  ? "Issue a scrape token or allow scrapes from this machine first"
                  : undefined
              }
              onClick={() => void save(true)}
            >
              Turn Metrics On
            </button>
          )}
        </div>
      </form>
      <div className="button-row">
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            setBusy(true);
            setError("");
            void api<{ token: string; settings: Settings }>(
              "/metrics/token",
              "POST",
            )
              .then((r) => {
                load(r.settings);
                setToken(r.token);
                setNotice("");
              })
              .catch((e) => setError(message(e)))
              .finally(() => setBusy(false));
          }}
        >
          {s.hasToken ? "Replace Scrape Token" : "Issue Scrape Token"}
        </button>
        {s.hasToken && (
          <button
            type="button"
            className="danger"
            disabled={busy}
            onClick={() =>
              void act(
                () => api<Settings>("/metrics/token", "DELETE"),
                "Scrape token revoked.",
              )
            }
          >
            Revoke Token
          </button>
        )}
        <button
          type="button"
          disabled={busy}
          onClick={() =>
            void fetch("/api/metrics/preview", { credentials: "same-origin" })
              .then(async (r) => {
                if (!r.ok) throw new Error("Could not read the metrics");
                setPreview(await r.text());
              })
              .catch((e) => setError(message(e)))
          }
        >
          Show What Is Served
        </button>
      </div>
      {preview && (
        <pre className="mono metrics-preview" aria-label="Metrics preview">
          {preview}
        </pre>
      )}
    </section>
  );
}
