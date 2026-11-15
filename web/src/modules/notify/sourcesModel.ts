// Sources model (docs/NOTIFICATIONS.md#sources): the shapes the API returns
// and the words the Sources screens show for them.

export type Verification = {
  method: "hmac" | "token" | "bearer" | "basic" | "path";
  header?: string;
  prefix?: string;
  encoding?: string;
  timestampHeader?: string;
  toleranceSeconds?: number;
  deliveryHeader?: string;
  username?: string;
};
export type Mapping = {
  type: string;
  title?: string;
  body?: string;
  severity?: string;
  link?: string;
  subjectKind?: string;
  subjectId?: string;
  subjectName?: string;
  dedupKey?: string;
  resolveWhen?: string;
  dropWhen?: string;
  fieldsFrom?: string;
  fields?: Record<string, string>;
};
export type Source = {
  id: string;
  slug: string;
  name: string;
  description: string;
  kind: string;
  mode: "webhook" | "poll" | "internal";
  enabled: boolean;
  verification: Verification;
  mapping: Mapping;
  allowCidrs: string[];
  ratePerMin: number;
  endpoint: string;
  hasSecret: boolean;
  previousSecretUntil: string | null;
  lastEventAt: string | null;
  lastError: string;
  rejectedCount: number;
  events24h: number;
  version: number;
  createdAt: string;
  updatedAt: string;
  deletedAt: string | null;
};

export const methods: [Verification["method"], string][] = [
  ["hmac", "Signature (HMAC SHA-256)"],
  ["token", "Token Header"],
  ["bearer", "Bearer Token"],
  ["basic", "Basic Auth"],
  ["path", "Secret in Address"],
];

// describeVerification says how a sender proves itself, in a line.
export function describeVerification(v: Verification) {
  switch (v.method) {
    case "hmac":
      return (
        `Signature (HMAC SHA-256) in ${v.header || "X-Signature"}` +
        (v.timestampHeader ? `, timestamp in ${v.timestampHeader}` : "")
      );
    case "token":
      return `Token in ${v.header || "X-Webhook-Token"}`;
    case "bearer":
      return "Bearer token in Authorization";
    case "basic":
      return `Basic Auth as ${v.username ?? ""}`;
    case "path":
      return "Secret in the address";
  }
  return v.method;
}

// replayGuard says what stops a request being replayed.
export function replayGuard(v: Verification) {
  const parts: string[] = [];
  if (v.timestampHeader)
    parts.push(
      `refuse timestamps more than ${v.toleranceSeconds || 300} seconds off`,
    );
  if (v.deliveryHeader)
    parts.push(`refuse a repeated ${v.deliveryHeader} for 24 h`);
  if (parts.length === 0) return "None";
  const s = parts.join(", and ");
  return s[0].toUpperCase() + s.slice(1);
}

export type SourceState =
  "Receiving" | "Idle" | "Rejecting" | "Paused" | "In Trash";
// sourceState is what the list's State column shows. A source is Rejecting
// while its last request was refused, Receiving with an event in the last
// 24 hours, and Idle otherwise.
export function sourceState(s: Source, now = Date.now()): SourceState {
  if (s.deletedAt) return "In Trash";
  if (!s.enabled) return "Paused";
  if (s.lastError.startsWith("Rejected")) return "Rejecting";
  if (s.lastEventAt && now - Date.parse(s.lastEventAt) < 24 * 3600 * 1000)
    return "Receiving";
  return "Idle";
}

// slugFrom makes an address from a name: lowercase letters, digits and
// hyphens.
export function slugFrom(name: string) {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 63)
    .replace(/-+$/, "");
}
