// What a plugin's read handlers last did: Core's record of them
// (internal/modules/plugins/reads.go) with what this page has read since.
import { useSyncExternalStore } from "react";
import type {
  ConnectionRecord,
  PartHealth,
} from "../../components/ConnectionStatus";
import type { HandlerRead, Installed, NamedConnection, View } from "./types";

type Live = { okAt?: number; failedAt?: number; error?: string };

// By plugin and connection, then handler.
const live = new Map<string, Record<string, Live>>();
const watchers = new Set<() => void>();
const keyOf = (plugin: string, connection: string) =>
  plugin + "\n" + connection;
const tell = () => watchers.forEach((w) => w());
const none: Record<string, Live> = {};

/** noteRead keeps the outcome of a handler this page called. */
export function noteRead(
  plugin: string,
  connection: string,
  handler: string,
  error = "",
  now = Date.now(),
) {
  const key = keyOf(plugin, connection),
    all = live.get(key) ?? none;
  live.set(key, {
    ...all,
    [handler]: error
      ? { ...all[handler], failedAt: now, error }
      : { ...all[handler], okAt: now },
  });
  tell();
}

/** forgetReads drops what a connection's earlier settings read. */
export function forgetReads(plugin: string, connection: string) {
  if (live.delete(keyOf(plugin, connection))) tell();
}

/** useLiveReads follows what this page has read over a connection. */
export function useLiveReads(plugin: string, connection: string) {
  const get = () => live.get(keyOf(plugin, connection)) ?? none;
  return useSyncExternalStore(
    (fn) => {
      watchers.add(fn);
      return () => watchers.delete(fn);
    },
    get,
    get,
  );
}

const at = (t: string | null | undefined) => (t ? new Date(t).getTime() : 0);

/** merged joins Core's record with this page's, by handler. Only read
 * handlers count: a write or a job says nothing about reading. */
export function merged(
  plugin: Installed,
  reads: HandlerRead[] | undefined,
  page: Record<string, Live>,
): Record<string, Live> {
  const out: Record<string, Live> = {};
  for (const r of reads ?? [])
    out[r.handler] = {
      okAt: at(r.okAt) || undefined,
      failedAt: at(r.failedAt) || undefined,
      error: r.error,
    };
  for (const [handler, p] of Object.entries(page)) {
    if (plugin.manifest.handlers[handler]?.mode !== "read") continue;
    const r = out[handler] ?? {};
    out[handler] = {
      okAt: Math.max(r.okAt ?? 0, p.okAt ?? 0) || undefined,
      failedAt: Math.max(r.failedAt ?? 0, p.failedAt ?? 0) || undefined,
      error: (p.failedAt ?? 0) >= (r.failedAt ?? 0) ? p.error : r.error,
    };
  }
  return out;
}

const newest = (all: Live[], key: "okAt" | "failedAt") =>
  all.reduce((n, r) => Math.max(n, r[key] ?? 0), 0) || undefined;

/** connectionRecord is what the shared status component needs of a
 * plugin's connection. */
export function connectionRecord(
  state: Installed | NamedConnection | undefined,
  reads: Record<string, Live>,
): ConnectionRecord {
  const all = Object.values(reads),
    readAt = Math.max(newest(all, "okAt") ?? 0, at(state?.lastReadAt)),
    failedAt = newest(all, "failedAt");
  return {
    configured: !!state?.configured,
    testedAt: state?.testedAt,
    testOk: state?.testOk,
    testError: state?.testError,
    readAt: readAt || undefined,
    readFailedAt: failedAt,
    readError: all.find((r) => r.failedAt === failedAt)?.error,
  };
}

/** sectionSource is the read handler a section shows. */
const sectionSource = (v: View) => (v as { source?: string }).source;

/** partsOf is the health of each tab of the plugin's page, from the
 * handlers its sections read. A tab with a failing section fails. */
export function partsOf(
  plugin: Installed,
  tabs: { id: string; label: string; sections: View[] }[],
  reads: Record<string, Live>,
): PartHealth[] {
  return tabs.flatMap((t) => {
    const handlers = [
      ...new Set(
        t.sections
          .map(sectionSource)
          .filter(
            (h): h is string =>
              !!h && plugin.manifest.handlers[h]?.mode === "read",
          ),
      ),
    ];
    if (!handlers.length) return [];
    const known = handlers.map((h) => reads[h] ?? {}),
      failing = known.filter((r) => (r.failedAt ?? 0) > (r.okAt ?? 0));
    return [
      {
        id: t.id,
        label: t.label,
        okAt: failing.length ? undefined : newest(known, "okAt"),
        failedAt: newest(failing, "failedAt"),
        error: failing[0]?.error,
      },
    ];
  });
}
