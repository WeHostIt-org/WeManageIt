// Log inputs: pure helpers.

export type LogMapping = Partial<
  Record<
    | "source"
    | "destination"
    | "port"
    | "proto"
    | "action"
    | "rule"
    | "blocked"
    | "allowed",
    string[] | null
  >
>;

export const mappingLists: [keyof LogMapping, string][] = [
  ["source", "Source Address"],
  ["destination", "Destination Address"],
  ["port", "Destination Port"],
  ["proto", "Protocol"],
  ["action", "Action"],
  ["rule", "Rule"],
  ["blocked", "Actions That Mean Blocked"],
  ["allowed", "Actions That Mean Allowed"],
];

/** labelsText writes labels as people type them. */
export const labelsText = (labels: Record<string, string>) =>
  Object.keys(labels)
    .sort()
    .map((k) => `${k}=${labels[k]}`)
    .join(", ");

/** parseLabels reads "host=fw-1, app=panos". A part without a name or a
 * value is an error, as it would match other lines than meant. */
export function parseLabels(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const part of text.split(",").map((p) => p.trim())) {
    if (!part) continue;
    const at = part.indexOf("="),
      name = part.slice(0, at).trim(),
      value = part.slice(at + 1).trim();
    if (at < 1 || !name || !value)
      throw new Error(`Write "${part}" as name=value`);
    out[name] = value;
  }
  return out;
}
