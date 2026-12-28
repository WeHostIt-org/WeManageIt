// What the Compose editor holds, as one comparable value: the editor has
// unsaved changes when it differs from what was opened or last saved, so
// undoing a change leaves nothing to save.
import type { StackConfiguration } from "../../lib/api";
import {
  cleanConfiguration,
  normalizeConfiguration,
} from "./StackConfiguration";

export type Held = {
  name: string;
  env: string;
  definition: string;
  configuration: StackConfiguration;
};

// plain drops what says nothing (an empty text, list or set, or a switch
// that is off and one never set) and orders the keys, so two values that
// save the same are the same.
function plain(v: unknown): unknown {
  if (Array.isArray(v)) return v.map((x) => plain(x) ?? null);
  if (v && typeof v === "object") {
    const out = Object.entries(v)
      .map(([k, x]) => [k, plain(x)] as const)
      .filter(([, x]) => x !== undefined)
      .sort(([a], [b]) => (a < b ? -1 : 1));
    return out.length ? Object.fromEntries(out) : undefined;
  }
  return v === "" || v === null || v === false ? undefined : v;
}

/** held is what a save would send. */
export function held({ name, env, definition, configuration }: Held) {
  const c = cleanConfiguration(normalizeConfiguration(configuration));
  return JSON.stringify([
    name,
    env,
    c.source === "editor" ? definition : "",
    plain(c) ?? null,
  ]);
}
