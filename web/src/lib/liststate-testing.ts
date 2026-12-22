// Helpers for tests of pages that use the list states (lib/liststate.ts).
import { listState, type Read } from "./liststate";
import type { Snapshot } from "./pagecache";

/** readOf is a read in a given state, such as { error } or { data }. */
export function readOf<T>(
  snap: Partial<Snapshot<T>> = {},
  isEmpty?: (data: T) => boolean,
): Read<T> {
  const full: Snapshot<T> = {
    data: undefined,
    error: null,
    waiting: false,
    loading: false,
    fetchedAt: snap.data === undefined ? 0 : 1_000_000,
    state: null,
    ...snap,
  };
  return { ...full, ...listState(full, { isEmpty }), retry: async () => {} };
}

/** answer is a reply of the fake API: data with status 200, an Error's
 * message with 500, or a function that decides (and may wait). */
export type Answer = unknown | Error | (() => unknown | Promise<unknown>);

/** fakeAPI answers fetch() for /api paths (with their query) until the
 * returned function puts the real one back. */
export function fakeAPI(answers: Record<string, Answer>) {
  const real = globalThis.fetch;
  const calls: string[] = [];
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const path = String(input).replace(/^\/api/, "");
    calls.push(path);
    let a = answers[path];
    if (typeof a === "function") a = await a();
    const failed = a instanceof Error || a === undefined;
    return new Response(
      JSON.stringify(
        failed ? { error: (a as Error)?.message ?? "not found" } : a,
      ),
      { status: a === undefined ? 404 : failed ? 500 : 200 },
    );
  }) as typeof fetch;
  return { calls, restore: () => void (globalThis.fetch = real) };
}
