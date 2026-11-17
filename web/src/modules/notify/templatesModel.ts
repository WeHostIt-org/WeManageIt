// Templates model (docs/NOTIFICATIONS.md#templates): the shapes the API
// returns and the words the Templates page shows for them.

export type Format =
  "text" | "markdown" | "html" | "discord" | "slack" | "webhook" | "inbox";
export type Template = {
  id: string;
  eventType: string;
  format: Format;
  subject: string;
  body: string;
  version: number;
  updatedAt: string;
  deletedAt: string | null;
};
export type ChannelUse = {
  id: string;
  name: string;
  kind: string;
  enabled: boolean;
};
export type FormatUse = { format: Format; channels: ChannelUse[] };
export type Preview = {
  source: "step" | "input" | "template" | "standard";
  templateId?: string;
  title: string;
  body: string;
  characters: number;
  smsSegments: number;
  warnings: string[];
  error: string;
};

/** formats are the editor's tabs, in order. */
export const formats: { key: Format; label: string }[] = [
  { key: "text", label: "Text" },
  { key: "markdown", label: "Markdown" },
  { key: "html", label: "Email" },
  { key: "discord", label: "Discord" },
  { key: "slack", label: "Slack" },
  { key: "webhook", label: "Webhook" },
  { key: "inbox", label: "Inbox" },
];
export const formatLabel = (f: string) =>
  formats.find((x) => x.key === f)?.label ?? f;
export const isFormat = (f: string): f is Format =>
  formats.some((x) => x.key === f);

/** limits are the lengths providers cut at, as Core warns about them. */
const limits: Partial<Record<Format, [number, string]>> = {
  discord: [2000, "Discord's"],
  markdown: [4096, "Telegram's"],
  slack: [3000, "a Slack block's"],
};

/** counter says how long a preview is, against its provider's limit. */
export function counter(format: Format, characters: number, segments: number) {
  if (format === "text")
    return `${characters} characters · ${segments} SMS ${segments === 1 ? "segment" : "segments"}`;
  const l = limits[format];
  return l
    ? `${characters} characters of ${l[1]} ${l[0]}`
    : `${characters} characters`;
}

export type TypeRow = { eventType: string; formats: Format[] };

/** typeRows groups templates by event type, keeping added types that have
 * none saved yet, in event type order. */
export function typeRows(list: Template[], extra: string[] = []): TypeRow[] {
  const by = new Map<string, Format[]>();
  for (const t of list)
    by.set(t.eventType, [...(by.get(t.eventType) ?? []), t.format]);
  for (const e of extra) if (!by.has(e)) by.set(e, []);
  const order = formats.map((f) => f.key);
  return [...by.entries()]
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([eventType, fs]) => ({
      eventType,
      formats: fs.sort((a, b) => order.indexOf(a) - order.indexOf(b)),
    }));
}

/** usedBy says which Channels receive a format. */
export function usedBy(format: Format, uses: FormatUse[]) {
  const list = uses.find((u) => u.format === format)?.channels ?? [];
  const label = formatLabel(format);
  if (format === "inbox") return "The in-app inbox uses this format.";
  if (!list.length) return `${label} Channels use this format: none yet.`;
  return `${label} Channels use this format: ${list.map((c) => c.name).join(", ")}.`;
}

/** applies says where a preview's text came from. */
export function applies(
  p: Pick<Preview, "source" | "templateId">,
  list: Template[],
  editing: boolean,
) {
  if (p.source === "input") return editing ? "Your edits" : "This template";
  if (p.source === "template") {
    const t = list.find((x) => x.id === p.templateId);
    return t
      ? `The ${t.eventType} ${formatLabel(t.format)} template`
      : "A saved template";
  }
  return "The standard text, as today";
}

/** fieldTokens are what Insert Field offers for an event. */
export function fieldTokens(fields: Record<string, string> = {}) {
  const out = [".title", ".body", ".severity", ".link"];
  for (const k of Object.keys(fields).sort())
    out.push(
      /^[A-Za-z_][A-Za-z0-9_]*$/.test(k)
        ? `.fields.${k}`
        : `index .fields ${JSON.stringify(k)}`,
    );
  return out;
}

/** insertAt puts {{token}} in place of the selection, giving the caret. */
export function insertAt(
  text: string,
  start: number,
  end: number,
  token: string,
) {
  const add = `{{${token}}}`;
  const s = Math.max(0, Math.min(start, text.length)),
    e = Math.max(s, Math.min(end, text.length));
  return {
    text: text.slice(0, s) + add + text.slice(e),
    caret: s + add.length,
  };
}

export type Piece =
  | { kind: "text"; text: string }
  | { kind: "bold"; text: string }
  | { kind: "link"; text: string; href: string };

/** pieces reads the little Markdown chat previews show: **bold** and
 * [label](https://…). Everything else stays text; links must be http(s). */
export function pieces(text: string): Piece[] {
  const out: Piece[] = [];
  const re = /\*\*([^*\n]+)\*\*|\[([^\]\n]+)\]\((https?:\/\/[^)\s]+)\)/g;
  let at = 0;
  for (let m = re.exec(text); m; m = re.exec(text)) {
    if (m.index > at) out.push({ kind: "text", text: text.slice(at, m.index) });
    if (m[1] !== undefined) out.push({ kind: "bold", text: m[1] });
    else out.push({ kind: "link", text: m[2], href: m[3] });
    at = m.index + m[0].length;
  }
  if (at < text.length) out.push({ kind: "text", text: text.slice(at) });
  return out;
}

/** previewTypeFilter is the Events type filter that finds events for an
 * event type or prefix glob, or "" when only all events will do. */
export function previewTypeFilter(eventType: string) {
  if (!eventType.includes("*")) return eventType;
  if (/^[^*?[\]]+\.\*$/.test(eventType)) return eventType;
  return "";
}
