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
  // Plugin sources (plugin API 8): settings without secrets, the secret
  // settings that are set, when a poll source was last checked, and
  // whether its plugin is missing.
  settings?: Record<string, string>;
  secretSettings?: string[];
  polledAt?: string;
  pluginMissing?: boolean;
};

// PluginSetting is a setting a plugin's kind of source or Channel asks for.
export type PluginSetting = {
  name: string;
  label: string;
  type:
    "text" | "url" | "secret" | "number" | "select" | "boolean" | "textarea";
  required?: boolean;
  hint?: string;
  placeholder?: string;
  options?: string[];
  default?: string;
  egress?: boolean;
};

// settingHint is a plugin setting's hint, with what an egress setting
// allows.
export function settingHint(s: PluginSetting, egress: string) {
  return [s.hint, s.egress ? egress : ""].filter(Boolean).join(" ");
}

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
  | "Receiving"
  | "Idle"
  | "Rejecting"
  | "Failing"
  | "Plugin Not Installed"
  | "Paused"
  | "In Trash";
// sourceState is what the list's State column shows. A source is Rejecting
// while its last request was refused, Receiving with an event in the last
// 24 hours, and Idle otherwise. A poll source whose last check failed is
// Failing, and a plugin source without its plugin Plugin Not Installed.
export function sourceState(s: Source, now = Date.now()): SourceState {
  if (s.deletedAt) return "In Trash";
  if (!s.enabled) return "Paused";
  if (s.pluginMissing) return "Plugin Not Installed";
  if (s.lastError.startsWith("Rejected")) return "Rejecting";
  if (s.mode === "poll" && s.lastError) return "Failing";
  if (s.lastEventAt && now - Date.parse(s.lastEventAt) < 24 * 3600 * 1000)
    return "Receiving";
  return "Idle";
}

// presetOf is the preset a source was made from. A webhook source whose
// built-in preset no longer exists keeps its own verification and mapping,
// so it is shown and edited as a Generic Webhook source. A plugin source
// without its plugin has none.
export function presetOf<P extends { key: string }>(
  s: Pick<Source, "kind" | "mode">,
  presets: P[],
): P | undefined {
  const p = presets.find((p) => p.key === s.kind);
  if (p || s.mode !== "webhook" || s.kind.startsWith("plugin:")) return p;
  return presets.find((p) => p.key === "generic");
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
