// Collectors (Observe › Ingestion › Collectors, administrators): the Alloy
// Gateway Core add-on, whose configuration WeManageIt writes, with its
// state, throughput and memory from its own metrics; and configuration for
// a collector you run yourself (Grafana Alloy or the OpenTelemetry
// Collector).
import { useEffect, useState } from "react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import { Ago, Panel, Status, type Tone } from "../../../components/workspace";
import { CopyButton, Note, useLoad } from "./common";

type Flow = {
  accepted: number | null;
  refused: number | null;
  failed: number | null;
};
type Collector = {
  id: string;
  name: string;
  server: string;
  status: string;
  detail?: string;
  grpcUrl?: string;
  httpUrl?: string;
  configHash: string;
  reportedHash?: string;
  configLoaded: boolean | null;
  version?: string;
  memoryBytes: number | null;
  memoryLimit?: string;
  settings: Record<string, string>;
  tokenPrefix?: string;
  lastSeen: string | null;
  flows: Record<string, Flow>;
};
type Collectors = { core: string; grpc: boolean; collectors: Collector[] };

const statusTone: Record<string, Tone> = {
  running: "good",
  installing: "neutral",
  pending: "neutral",
  unhealthy: "bad",
  installed: "warn",
};
const statusWords: Record<string, string> = {
  running: "Running",
  installing: "Installing",
  pending: "Awaiting approval",
  unhealthy: "Unhealthy",
  installed: "Not running",
};
const signals: [string, string][] = [
  ["metrics", "Metrics"],
  ["logs", "Logs"],
  ["traces", "Traces"],
];

// limitBytes reads a Compose memory limit such as 512m or 1g.
function limitBytes(limit?: string) {
  const m = /^(\d+)([mg])$/.exec(limit ?? "");
  return m ? Number(m[1]) * (m[2] === "g" ? 1 << 30 : 1 << 20) : 0;
}

function mib(bytes: number) {
  return `${Math.round(bytes / (1 << 20))} MiB`;
}

function rate(v: number | null | undefined) {
  if (v == null) return "–";
  return v >= 100 ? `${Math.round(v)}/s` : `${v.toFixed(1)}/s`;
}

export function CollectorsTab() {
  const list = useLoad(() => api<Collectors>("/observe/collectors"));
  const [config, setConfig] = useState<Collector | null>(null);
  // Installs and removals change the list; throughput changes all the time.
  useLive(
    ["api:/addons*", "api:/observe/collectors*", "api:/observe/ingest-tokens*"],
    list.reload,
  );
  useEffect(() => {
    const t = setInterval(() => {
      if (document.visibilityState === "visible") void list.reload();
    }, 30_000);
    return () => clearInterval(t);
  }, [list.reload]);
  const data = list.data;
  return (
    <>
      <ErrorBox error={list.error} />
      <p className="muted">
        The Alloy Gateway is a Core add-on that receives OpenTelemetry over gRPC
        and HTTP, and syslog, and forwards it to Core. WeManageIt writes its
        configuration and issues its token. Each application's data keeps its
        own ingest token, so it stays scoped to that token's Server and
        workspace.
      </p>
      {data && (
        <Note>
          {data.grpc
            ? `OTLP over gRPC is accepted at Core's own address (${data.core || location.origin}) and passed to the gateway. Senders still need an ingest token.`
            : "OTLP over gRPC needs a running Alloy Gateway. OTLP over HTTP works without one."}
        </Note>
      )}
      {data && data.collectors.length === 0 && (
        <Empty title="No Collectors">
          Install the Alloy Gateway from Integrations › Marketplace › Core
          Add-Ons. It then appears here with its state and throughput.
        </Empty>
      )}
      {data?.collectors.map((c) => (
        <CollectorPanel key={c.id} c={c} onConfig={() => setConfig(c)} />
      ))}
      <OwnCollector />
      {config && (
        <ConfigDialog collector={config} onClose={() => setConfig(null)} />
      )}
    </>
  );
}

function CollectorPanel({
  c,
  onConfig,
}: {
  c: Collector;
  onConfig: () => void;
}) {
  const limit = limitBytes(c.memoryLimit);
  const matches = c.reportedHash ? c.reportedHash === c.configHash : null;
  return (
    <Panel
      title={c.name}
      meta={
        <Status tone={statusTone[c.status] ?? "unknown"}>
          {statusWords[c.status] ?? c.status}
        </Status>
      }
      action={
        <button type="button" onClick={onConfig}>
          View Configuration
        </button>
      }
    >
      <dl className="facts">
        <dt>Server</dt>
        <dd>{c.server}</dd>
        {c.detail && (
          <>
            <dt>Detail</dt>
            <dd>{c.detail}</dd>
          </>
        )}
        <dt>Version</dt>
        <dd>{c.version || "Not reported yet"}</dd>
        <dt>Configuration</dt>
        <dd>
          {c.configLoaded === false ? (
            <Status tone="bad">The last configuration failed to load</Status>
          ) : matches === false ? (
            <Status tone="warn">
              Runs a different configuration from the one WeManageIt wrote
            </Status>
          ) : matches ? (
            <Status tone="good">Runs the configuration WeManageIt wrote</Status>
          ) : (
            "Not reported yet"
          )}
        </dd>
        <dt>Memory</dt>
        <dd>
          {c.memoryBytes == null
            ? "Not reported yet"
            : limit
              ? `${mib(c.memoryBytes)} of ${mib(limit)} (${Math.round((c.memoryBytes / limit) * 100)} %)`
              : mib(c.memoryBytes)}
        </dd>
        <dt>Last sent</dt>
        <dd>{c.lastSeen ? <Ago at={c.lastSeen} /> : "Not yet"}</dd>
        {c.grpcUrl && (
          <>
            <dt>OTLP/gRPC</dt>
            <dd>
              <code>{c.grpcUrl.replace(/^http:\/\//, "")}</code>
            </dd>
          </>
        )}
        {c.httpUrl && (
          <>
            <dt>OTLP/HTTP</dt>
            <dd>
              <code>{c.httpUrl}</code>
            </dd>
          </>
        )}
        {c.settings.SYSLOG && c.settings.SYSLOG !== "off" && (
          <>
            <dt>Syslog</dt>
            <dd>
              {c.settings.SYSLOG.toUpperCase()} on port {c.settings.SYSLOG_PORT}
              , TCP and UDP
            </dd>
          </>
        )}
      </dl>
      <div
        className="table-scroll"
        tabIndex={0}
        role="region"
        aria-label={`${c.name} throughput`}
      >
        <table className="ox-table">
          <caption className="sr-only">
            Throughput over the last five minutes
          </caption>
          <thead>
            <tr>
              <th scope="col">Signal</th>
              <th scope="col" className="num">
                Received
              </th>
              <th scope="col" className="num">
                Refused
              </th>
              <th scope="col" className="num">
                Failed to send
              </th>
            </tr>
          </thead>
          <tbody>
            {signals.map(([id, label]) => {
              const f = c.flows[id];
              return (
                <tr key={id}>
                  <th scope="row">{label}</th>
                  <td className="num">{rate(f?.accepted)}</td>
                  <td className="num">{rate(f?.refused)}</td>
                  <td className="num">
                    {f?.failed ? (
                      <Status tone="bad">{rate(f.failed)}</Status>
                    ) : (
                      rate(f?.failed)
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </Panel>
  );
}

function ConfigDialog({
  collector,
  onClose,
}: {
  collector: Collector;
  onClose: () => void;
}) {
  const cfg = useLoad(
    () =>
      api<{ config: string; hash: string }>(
        `/observe/collectors/${collector.id}/config`,
      ),
    [collector.id],
  );
  return (
    <Modal title={`${collector.name} Configuration`} onClose={onClose} wide>
      <ErrorBox error={cfg.error} />
      <p className="muted">
        WeManageIt wrote this Alloy configuration when the gateway was
        installed. It holds no secrets: the token and Core's certificate
        authority come from the container's environment.
      </p>
      {cfg.data && (
        <>
          <div className="button-row">
            <CopyButton text={cfg.data.config} label="Copy the configuration" />
          </div>
          <pre className="ox-pre">{cfg.data.config}</pre>
          <p className="muted ox-hash">
            SHA-256 <code>{cfg.data.hash}</code>
          </p>
        </>
      )}
    </Modal>
  );
}

// OwnCollector renders configuration for a collector you run yourself.
export function OwnCollector() {
  const [format, setFormat] = useState<"alloy" | "otelcol">("alloy");
  const [chosen, setChosen] = useState<string[]>(["metrics", "logs", "traces"]);
  const [syslog, setSyslog] = useState("");
  const [out, setOut] = useState<{ config: string; ca: boolean } | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    if (!chosen.length && !syslog) {
      setOut(null);
      setError("Choose at least one signal.");
      return;
    }
    api<{ config: string; ca: boolean }>("/observe/collectors/render", "POST", {
      format,
      signals: chosen,
      syslog,
    })
      .then((r) => {
        if (!live) return;
        setOut(r);
        setError("");
      })
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [format, chosen, syslog]);
  const toggle = (s: string) =>
    setChosen(
      chosen.includes(s) ? chosen.filter((x) => x !== s) : [...chosen, s],
    );
  return (
    <Panel
      title="Your Own Collector"
      action={
        out && <CopyButton text={out.config} label="Copy the configuration" />
      }
    >
      <p className="muted">
        Configuration for a collector you run yourself. Create an ingest token
        on the Tokens tab and set it as WMI_INGEST_TOKEN in the collector's
        environment.
        {out?.ca &&
          " Core's certificate is not publicly trusted, so the configuration also trusts Core's own authority."}
      </p>
      <div className="ox-grid ox-collector-options">
        <fieldset className="ox-checks">
          <legend>Collector</legend>
          <label className="check">
            <input
              type="radio"
              name="collector-format"
              checked={format === "alloy"}
              onChange={() => setFormat("alloy")}
            />
            Grafana Alloy
          </label>
          <label className="check">
            <input
              type="radio"
              name="collector-format"
              checked={format === "otelcol"}
              onChange={() => setFormat("otelcol")}
            />
            OpenTelemetry Collector
          </label>
        </fieldset>
        <fieldset className="ox-checks">
          <legend>Signals</legend>
          {signals.map(([id, label]) => (
            <label className="check" key={id}>
              <input
                type="checkbox"
                checked={chosen.includes(id)}
                onChange={() => toggle(id)}
              />
              {label}
            </label>
          ))}
        </fieldset>
        <Field label="Syslog">
          <select value={syslog} onChange={(e) => setSyslog(e.target.value)}>
            <option value="">Off</option>
            <option value="rfc5424">RFC 5424</option>
            <option value="rfc3164">RFC 3164 (BSD)</option>
          </select>
        </Field>
      </div>
      <ErrorBox error={error} />
      {out && <pre className="ox-pre">{out.config}</pre>}
    </Panel>
  );
}
