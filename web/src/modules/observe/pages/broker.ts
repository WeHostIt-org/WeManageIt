// What a broker subscription is, and how its form reads and writes it
// (Subscriptions.tsx).
export type Kind = "mqtt" | "kafka" | "nats";
export const kinds: [Kind, string][] = [
  ["mqtt", "MQTT"],
  ["kafka", "Kafka"],
  ["nats", "NATS"],
];
export const kindLabel = (k: string) =>
  kinds.find(([id]) => id === k)?.[1] ?? k;

export type MetricMap = {
  name?: string;
  namePath?: string;
  value: string;
  counter?: boolean;
};
export type Mapping = {
  format: string;
  signal: "metrics" | "logs";
  records?: string;
  time?: string;
  timeFormat?: string;
  metrics?: MetricMap[];
  labels?: Record<string, string>;
  body?: string;
  level?: string;
};
export type Broker = {
  workspaceId?: string;
  connectionId?: string;
  connectionName?: string;
  addresses?: string;
  user?: string;
  tls?: boolean;
  sasl?: string;
  allowPrivate?: boolean;
};
export type Subscription = {
  id: string;
  name: string;
  kind: Kind;
  broker: Broker;
  auth: Record<string, boolean>;
  topics: string[];
  config: {
    mapping: Mapping;
    group?: string;
    fromStart?: boolean;
    maxPerSecond?: number;
  };
  relabel: unknown[];
  environmentId: string;
  enabled: boolean;
  status: {
    state: "off" | "connecting" | "connected" | "retrying";
    error?: string;
    nextTry?: string;
    lastMessage?: string;
    perMinute: number;
    messages: number;
    accepted: number;
    rejected: number;
    dropped: number;
    recent?: { line: number; reason: string; text?: string }[];
  };
  version: number;
};
export type Row = {
  metric?: string;
  labels: Record<string, string>;
  value?: number;
  level?: string;
  body?: string;
};
export type Heard = {
  topic: string;
  body: string;
  at: string;
  rows: Row[];
  error?: string;
};

export const newSubscription = (): Subscription => ({
  id: "",
  name: "",
  kind: "mqtt",
  broker: {},
  auth: {},
  topics: [],
  config: {
    mapping: {
      format: "auto",
      signal: "metrics",
      metrics: [{ name: "", value: "" }],
      body: "$",
    },
  },
  relabel: [],
  environmentId: "",
  enabled: true,
  status: {
    state: "connecting",
    perMinute: 0,
    messages: 0,
    accepted: 0,
    rejected: 0,
    dropped: 0,
  },
  version: 0,
});

// A broker as one choice: a Connection, or an address of its own.
export const brokerChoice = (kind: Kind, b: Broker) =>
  b.connectionId ? `${b.workspaceId}/${b.connectionId}` : `own:${kind}`;

export const topicWords: Record<Kind, { label: string; hint: string }> = {
  mqtt: {
    label: "Topics",
    hint: "Write {name} for a part that changes; it becomes a label. # at the end takes everything below.",
  },
  kafka: {
    label: "Topics",
    hint: "One or more, separated by commas. The topic becomes a label.",
  },
  nats: {
    label: "Subjects",
    hint: "Write {name} for a part that changes; it becomes a label. > at the end takes everything below.",
  },
};
export const topicExample: Record<Kind, string> = {
  mqtt: "factory/{line}/{machine}/state",
  kafka: "orders.created, orders.failed",
  nats: "sensors.{site}.temperature",
};

// topicLabels are the labels the topics give.
export const topicLabels = (topics: string[]) => [
  ...new Set(
    topics.flatMap((t) => [...t.matchAll(/\{(\w+)\}/g)].map((m) => m[1])),
  ),
];

// rowText is a stored sample or line as one line of text.
export const rowText = (r: Row) => {
  if (r.metric === undefined) return r.body ?? "";
  const labels = Object.entries(r.labels)
    .map(([k, v]) => `${k}="${v}"`)
    .join(", ");
  return `${r.metric}${labels ? `{${labels}}` : ""} ${r.value}`;
};

// kept is the mapping to send: only what its signal uses, without rows
// left empty.
export function kept(m: Mapping): Mapping {
  const { metrics, body, level, ...rest } = m;
  return m.signal === "metrics"
    ? {
        ...rest,
        metrics: (metrics ?? [])
          .filter((x) => x.name || x.namePath || x.value)
          .map((x) => ({ ...x, value: x.value || "$" })),
      }
    : { ...rest, body: body || "$", level };
}
