import type { Field } from "./types";

// A connection field with guards (plugin API 15) decides what guarded
// actions send, so Core asks for the connection's name typed before it
// saves a change to one, and may hold the change for another
// administrator's approval.

/** changedGuarded lists the labels of guarded fields whose value differs
 * from the saved one. From API 20 a new connection's field left at its
 * default is not a change (pluginkit ChangedFieldGuard). */
export function changedGuarded(
  fields: Field[],
  values: Record<string, unknown>,
  before: Record<string, unknown> | undefined,
  api = 0,
): string[] {
  const text = (v: unknown) =>
    v === undefined || v === null ? "" : String(v).trim();
  const isNew = api >= 20 && Object.keys(before ?? {}).length === 0;
  return fields
    .filter(
      (f) =>
        (f.guards?.length ?? 0) > 0 &&
        text(values[f.id]) !== text(before?.[f.id]) &&
        !(isNew && text(values[f.id]) === text(f.default)),
    )
    .map((f) => f.label);
}

/** heldMessage is what a save answered with 202 says: the change waits
 * for an approval. */
export function heldMessage(res: unknown): string | null {
  const r = res as {
    approval?: { id?: string };
    result?: { message?: string };
  };
  if (!r?.approval?.id) return null;
  return r.result?.message || "Waiting for another administrator's approval";
}
