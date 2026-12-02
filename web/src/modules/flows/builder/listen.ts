// Listening for a test event on a Webhook or Form node (POST and GET
// /api/flows/{id}/nodes/{node}/listen, docs/flow-nodes/webhook.md). The
// state lives outside React so it outlasts the node details closing and
// the editor remounting when a new Flow is first saved; the canvas tag and
// the details card both read it. While listening, the state is polled
// every 1.5 s; the item that arrives is handed to whoever pins it.

import { useSyncExternalStore } from "react";
import { api, message } from "../../../lib/api";

export const LISTENING_TYPES = ["trigger.webhook", "trigger.form"];

export type Listen = {
  flowId: string;
  nodeId: string;
  testUrl: string;
  expiresAt: number;
  state: "listening" | "received" | "expired" | "failed";
  error?: string;
  item?: Record<string, unknown>;
};
type Answer = {
  listening: boolean;
  expiresAt: string | null;
  testUrl: string;
  item: Record<string, unknown> | null;
};

const POLL_MS = 1500;
let listens: Record<string, Listen> = {};
const watchers = new Set<() => void>();
const receivers = new Set<(l: Listen) => void>();
const timers = new Map<string, ReturnType<typeof setTimeout>>();

const keyOf = (flowId: string, nodeId: string) => flowId + "/" + nodeId;

function put(l: Listen | null, key: string) {
  const next = { ...listens };
  if (l) next[key] = l;
  else delete next[key];
  listens = next;
  watchers.forEach((w) => w());
}

function path(flowId: string, nodeId: string) {
  return `/flows/${encodeURIComponent(flowId)}/nodes/${encodeURIComponent(nodeId)}/listen`;
}

// absolute makes the server's test address one to copy.
export function absolute(testUrl: string, origin = location.origin) {
  return /^https?:/.test(testUrl) ? testUrl : origin + testUrl;
}

// startListening asks the server to keep the next request for the node,
// and returns the test address.
export async function startListening(
  flowId: string,
  nodeId: string,
): Promise<string> {
  const key = keyOf(flowId, nodeId);
  clearTimeout(timers.get(key));
  const a = await api<Answer>(path(flowId, nodeId), "POST");
  put(
    {
      flowId,
      nodeId,
      testUrl: a.testUrl,
      expiresAt: a.expiresAt ? Date.parse(a.expiresAt) : Date.now() + 120000,
      state: "listening",
    },
    key,
  );
  poll(key);
  return a.testUrl;
}

function poll(key: string) {
  timers.set(
    key,
    setTimeout(async () => {
      const l = listens[key];
      if (!l || l.state !== "listening") return;
      try {
        const a = await api<Answer>(path(l.flowId, l.nodeId));
        const now = listens[key];
        if (!now || now.state !== "listening") return;
        if (a.item) {
          const got: Listen = { ...now, state: "received", item: a.item };
          put(got, key);
          receivers.forEach((r) => r(got));
          return;
        }
        if (!a.listening || Date.now() > now.expiresAt) {
          put({ ...now, state: "expired" }, key);
          return;
        }
      } catch (e) {
        const now = listens[key];
        if (now)
          put(
            {
              ...now,
              state: "failed",
              error: e instanceof Error ? message(e) : String(e),
            },
            key,
          );
        return;
      }
      poll(key);
    }, POLL_MS),
  );
}

// stopListening forgets the listen on this page; the server's lapses.
export function stopListening(flowId: string, nodeId: string) {
  const key = keyOf(flowId, nodeId);
  clearTimeout(timers.get(key));
  put(null, key);
}

// onTestEvent hears each test event that arrives, to pin it.
export function onTestEvent(fn: (l: Listen) => void) {
  receivers.add(fn);
  return () => {
    receivers.delete(fn);
  };
}

function subscribe(fn: () => void) {
  watchers.add(fn);
  return () => {
    watchers.delete(fn);
  };
}

// useListens returns the listens of a Flow by node ID.
export function useListens(flowId?: string): Record<string, Listen> {
  const all = useSyncExternalStore(subscribe, () => listens);
  return flowId ? byFlow(all, flowId) : empty;
}
const empty: Record<string, Listen> = {};
let cache: {
  all: Record<string, Listen>;
  flowId: string;
  out: Record<string, Listen>;
} | null = null;
function byFlow(all: Record<string, Listen>, flowId: string) {
  if (cache && cache.all === all && cache.flowId === flowId) return cache.out;
  const out: Record<string, Listen> = {};
  for (const l of Object.values(all))
    if (l.flowId === flowId) out[l.nodeId] = l;
  cache = { all, flowId, out };
  return out;
}

// left is the time left as m:ss.
export function left(expiresAt: number, now = Date.now()) {
  const s = Math.max(0, Math.round((expiresAt - now) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

// curlFor is a cURL line for a Webhook test address: the method and a JSON
// body, never a token.
export function curlFor(
  url: string,
  method: string,
  auth: string | undefined,
): string {
  const m = (method || "POST").toUpperCase();
  const lines = [`curl -X ${m} "${url.replace(/:([A-Za-z_]\w*)/g, "$1")}"`];
  if (auth === "token")
    lines.push(`  -H "Authorization: Bearer <webhook token>"`);
  if (m !== "GET" && m !== "HEAD")
    lines.push(`  -H "Content-Type: application/json" -d '{}'`);
  return lines.join(" \\\n");
}
