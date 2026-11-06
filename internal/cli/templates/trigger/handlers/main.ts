// Handlers that register a webhook trigger's URL with the service. Types
// are in wmi-plugin.d.ts, next to this file.
import type { NodeContext, SubscribeInput, UnsubscribeInput } from "./wmi-plugin.d.ts";

const api = "https://api.example.com/v1";

// subscribe runs when the Flow is saved with the trigger. What it returns
// is given back to unsubscribe.
export async function subscribe(input: SubscribeInput, _ctx: NodeContext) {
  const r = await fetch(`${api}/webhooks`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ url: input.url, secret: input.secret, events: ["record.changed"] }),
  });
  if (!r.ok) throw new Error(`The service answered ${r.status}`);
  const hook = (await r.json()) as { id: string };
  return { id: hook.id };
}

// unsubscribe runs when the trigger is removed from the Flow.
export async function unsubscribe(input: UnsubscribeInput<Record<string, unknown>, { id: string }>, _ctx: NodeContext) {
  if (!input.subscription?.id) return {};
  const r = await fetch(`${api}/webhooks/${encodeURIComponent(input.subscription.id)}`, { method: "DELETE" });
  if (!r.ok && r.status !== 404) throw new Error(`The service answered ${r.status}`);
  return {};
}
