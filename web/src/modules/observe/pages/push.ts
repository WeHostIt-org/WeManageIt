// Push sources (Observe › Ingestion › Push Sources): the protocols beyond
// OTLP and remote write, their copy-ready client snippets and the words
// for their reports. The page is PushSources.tsx; Core's side is
// internal/modules/observability/sources.go and push.go.

export type Protocol =
  "loki" | "influx" | "elastic" | "datadog" | "http" | "statsd" | "graphite";

export const protocols: {
  id: Protocol;
  label: string;
  signal: "logs" | "metrics" | "either";
  // gateway: received by the Alloy Gateway add-on, not by Core.
  gateway?: boolean;
}[] = [
  { id: "loki", label: "Loki Push", signal: "logs" },
  { id: "influx", label: "InfluxDB Line Protocol", signal: "metrics" },
  { id: "elastic", label: "Elasticsearch Bulk", signal: "logs" },
  { id: "datadog", label: "Datadog Agent", signal: "either" },
  { id: "http", label: "HTTP Endpoint", signal: "either" },
  { id: "statsd", label: "StatsD Listener", signal: "metrics", gateway: true },
  {
    id: "graphite",
    label: "Graphite Listener",
    signal: "metrics",
    gateway: true,
  },
];

export const protocolLabel = (p: string) =>
  protocols.find((x) => x.id === p)?.label ?? p;

export type Rejection = { line: number; reason: string; text?: string };
export type PushReport = {
  accepted: number;
  rejected: number;
  rejections: Rejection[];
  dropped?: Record<string, number>;
};

/** summary is a report in words: "3 accepted, 1 rejected, 2 dropped". */
export function summary(r: PushReport): string {
  const dropped = Object.values(r.dropped ?? {}).reduce((a, b) => a + b, 0);
  const parts = [`${r.accepted.toLocaleString()} accepted`];
  parts.push(`${r.rejected.toLocaleString()} rejected`);
  if (dropped) parts.push(`${dropped.toLocaleString()} dropped`);
  return parts.join(", ");
}

/** droppedWords lists why values were left out: "1 string field". */
export const droppedWords = (d: Record<string, number> | undefined) =>
  Object.entries(d ?? {})
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, n]) => `${n.toLocaleString()} ${k}${n === 1 ? "" : "s"}`)
    .join(", ");

export type Snippet = { client: string; language: string; text: string };

/** hostPort splits Core's address for clients that want them apart. */
export function hostPort(core: string): {
  host: string;
  port: string;
  tls: boolean;
} {
  try {
    const u = new URL(core);
    const tls = u.protocol === "https:";
    return { host: u.hostname, port: u.port || (tls ? "443" : "80"), tls };
  } catch {
    return { host: "<core host>", port: "443", tls: true };
  }
}

const TOKEN = "<ingest token>";

/** snippets are copy-ready client configurations for a protocol, using
 * Core's address (or the gateway's host for listeners). */
export function snippets(
  protocol: Protocol,
  core: string,
  opts: { slug?: string; gatewayHost?: string; port?: string } = {},
): Snippet[] {
  const base = core.replace(/\/+$/, "");
  const { host, port, tls } = hostPort(base);
  const onOff = tls ? "On" : "Off";
  switch (protocol) {
    case "loki":
      return [
        {
          client: "Promtail",
          language: "yaml",
          text: `clients:\n  - url: ${base}/loki/api/v1/push\n    bearer_token: ${TOKEN}`,
        },
        {
          client: "Grafana Alloy",
          language: "alloy",
          text: `loki.write "wemanageit" {\n  endpoint {\n    url          = "${base}/loki/api/v1/push"\n    bearer_token = "${TOKEN}"\n  }\n}`,
        },
        {
          client: "Fluent Bit",
          language: "ini",
          text: `[OUTPUT]\n    Name         loki\n    Match        *\n    Host         ${host}\n    Port         ${port}\n    Tls          ${onOff}\n    Uri          /loki/api/v1/push\n    Bearer_Token ${TOKEN}\n    Labels       job=fluent-bit`,
        },
        {
          client: "Vector",
          language: "toml",
          text: `[sinks.wemanageit]\ntype = "loki"\ninputs = ["<your source>"]\nendpoint = "${base}"\nencoding.codec = "text"\nlabels.job = "vector"\nauth.strategy = "bearer"\nauth.token = "${TOKEN}"`,
        },
        {
          client: "Docker",
          language: "shell",
          text: `docker plugin install grafana/loki-docker-driver:latest --alias loki --grant-all-permissions\ndocker run --log-driver=loki \\\n  --log-opt loki-url="${tls ? "https" : "http"}://wmi:${TOKEN}@${host}${port === "443" || port === "80" ? "" : ":" + port}/loki/api/v1/push" <image>`,
        },
      ];
    case "influx":
      return [
        {
          client: "Telegraf (InfluxDB 2 output)",
          language: "toml",
          text: `[[outputs.influxdb_v2]]\n  urls = ["${base}/ingest/influx"]\n  token = "${TOKEN}"\n  organization = "wemanageit"\n  bucket = "telegraf"`,
        },
        {
          client: "Telegraf (InfluxDB 1 output)",
          language: "toml",
          text: `[[outputs.influxdb]]\n  urls = ["${base}/ingest/influx"]\n  database = "telegraf"\n  skip_database_creation = true\n  username = "wmi"\n  password = "${TOKEN}"`,
        },
        {
          client: "curl",
          language: "shell",
          text: `curl -sS -X POST "${base}/ingest/influx/api/v2/write?precision=s" \\\n  -H "Authorization: Token ${TOKEN}" \\\n  --data-binary "weather,site=roof temperature=4.1 $(date +%s)"`,
        },
      ];
    case "elastic":
      return [
        {
          client: "Fluent Bit",
          language: "ini",
          text: `[OUTPUT]\n    Name               es\n    Match              *\n    Host               ${host}\n    Port               ${port}\n    Tls                ${onOff}\n    Path               /ingest/elastic\n    HTTP_User          wmi\n    HTTP_Passwd        ${TOKEN}\n    Suppress_Type_Name On`,
        },
        {
          client: "curl",
          language: "shell",
          text: `printf '%s\\n' '{"index":{"_index":"app"}}' '{"message":"hello","log.level":"info"}' | \\\n  curl -sS -X POST "${base}/ingest/elastic/_bulk" \\\n  -H "Authorization: Bearer ${TOKEN}" -H "Content-Type: application/x-ndjson" --data-binary @-`,
        },
      ];
    case "datadog": {
      const url = `${base}/ingest/datadog`;
      return [
        {
          client: "datadog.yaml",
          language: "yaml",
          // expected_tags_duration puts the host's own tags on everything;
          // Datadog adds them on its side instead.
          text: `api_key: ${TOKEN}\ndd_url: ${url}\nlogs_enabled: true\nlogs_config:\n  logs_dd_url: ${url}\n  force_use_http: true\nexpected_tags_duration: 87600h\n# Not kept here, so not sent to Datadog either:\napm_config:\n  enabled: false\nagent_telemetry:\n  enabled: false\nremote_configuration:\n  enabled: false`,
        },
        {
          client: "Docker",
          language: "shell",
          text: `docker run -d --name datadog-agent \\\n  -v /var/run/docker.sock:/var/run/docker.sock:ro \\\n  -v /proc/:/host/proc/:ro -v /sys/fs/cgroup/:/host/sys/fs/cgroup:ro \\\n  -e DD_API_KEY=${TOKEN} \\\n  -e DD_DD_URL=${url} \\\n  -e DD_LOGS_ENABLED=true \\\n  -e DD_LOGS_CONFIG_LOGS_DD_URL=${url} \\\n  -e DD_LOGS_CONFIG_FORCE_USE_HTTP=true \\\n  -e DD_EXPECTED_TAGS_DURATION=87600h \\\n  -e DD_APM_ENABLED=false \\\n  -e DD_AGENT_TELEMETRY_ENABLED=false \\\n  -e DD_REMOTE_CONFIGURATION_ENABLED=false \\\n  datadog/agent:7`,
        },
        {
          client: "curl",
          language: "shell",
          text: `curl -sS -X POST "${url}/api/v1/series" \\\n  -H "DD-API-KEY: ${TOKEN}" -H "Content-Type: application/json" \\\n  --data-binary "{\\"series\\":[{\\"metric\\":\\"shop.orders\\",\\"type\\":\\"count\\",\\"points\\":[[$(date +%s),1]]}]}"`,
        },
      ];
    }
    case "http": {
      const url = `${base}/ingest/v1/http/${opts.slug || "<path>"}`;
      return [
        {
          client: "curl",
          language: "shell",
          text: `curl -sS -X POST "${url}" \\\n  -H "Authorization: Bearer ${TOKEN}" \\\n  -H "Content-Type: application/json" \\\n  --data-binary @sample.json`,
        },
        {
          client: "Webhook",
          language: "text",
          text: `URL: ${url}\nHeader: Authorization: Bearer ${TOKEN}\n(or X-Gitlab-Token: ${TOKEN}, or a signing secret for X-Hub-Signature-256)`,
        },
      ];
    }
    case "statsd": {
      const gw = opts.gatewayHost || "<gateway host>";
      const p = opts.port || "8125";
      return [
        {
          client: "Shell",
          language: "shell",
          text: `echo "deploys:1|c|#app:web" | nc -u -w1 ${gw} ${p}`,
        },
        {
          client: "Application",
          language: "text",
          text: `StatsD host: ${gw}\nStatsD port: ${p} (UDP or TCP)\nTags: DogStatsD style, |#name:value`,
        },
      ];
    }
    case "graphite": {
      const gw = opts.gatewayHost || "<gateway host>";
      const p = opts.port || "2003";
      return [
        {
          client: "Shell",
          language: "shell",
          text: `echo "servers.web1.cpu.0 12.5 $(date +%s)" | nc -w1 ${gw} ${p}`,
        },
        {
          client: "Carbon Relay",
          language: "text",
          text: `destinations = ${gw}:${p}\nProtocol: plaintext (the pickle protocol is not accepted)`,
        },
      ];
    }
  }
}

/** sampleFor is the sample a new source's preview starts with. */
export function sampleFor(protocol: Protocol, now = new Date()): string {
  const ns = `${now.getTime()}000000`;
  const s = Math.floor(now.getTime() / 1000);
  switch (protocol) {
    case "loki":
      return JSON.stringify(
        {
          streams: [
            {
              stream: { app: "web" },
              values: [
                [ns, 'level=error msg="payment failed"'],
                [ns, "GET /health 200"],
              ],
            },
          ],
        },
        null,
        1,
      );
    case "influx":
      return `cpu,host=web1 usage_idle=97.5,usage_user=1.2 ${ns}\nsystem,host=web1 uptime=86400i,uptime_format="1 day" ${ns}`;
    case "elastic":
      return `{"index":{"_index":"app"}}\n{"@timestamp":"${now.toISOString()}","message":"ERROR db down","host":{"name":"web1"}}`;
    case "datadog":
      return JSON.stringify(
        {
          series: [
            {
              metric: "shop.orders",
              type: "count",
              points: [[s, 3]],
              tags: ["env:prod"],
              host: "web1",
            },
            {
              metric: "system.cpu.idle",
              type: "gauge",
              points: [[s, 97.5]],
              host: "web1",
            },
          ],
        },
        null,
        1,
      );
    case "statsd":
      return "app.web.requests:1|c|#env:prod\napp.web.latency:320|ms\nqueue.depth:12|g";
    case "graphite":
      return `servers.web1.cpu.0 12.5 ${s}\nservers.web1.memory 3.2 ${s}`;
    case "http":
      return "";
  }
}

/** defaultConfig is a new source's protocol settings. */
export function defaultConfig(protocol: Protocol): Record<string, unknown> {
  switch (protocol) {
    case "influx":
      return { counters: [], boolAsNumber: false };
    case "statsd":
      return { templates: [], flushSeconds: 15, quantiles: [0.5, 0.9, 0.99] };
    case "graphite":
      return { templates: [], flushSeconds: 15 };
    case "elastic":
      return { index: "" };
    default:
      return {};
  }
}

/** slugFrom turns a name into an endpoint path: "Build Events" is
 * build-events. */
export const slugFrom = (name: string) =>
  name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 63);
