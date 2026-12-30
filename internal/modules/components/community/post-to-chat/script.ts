// Posts to an incoming webhook. Keep its address in Shared configuration or
// a Credential, and pass it in from the Flow that calls this script.
export async function main(webhook: string, message: string, sender = "") {
  if (!/^https:\/\//.test(webhook)) {
    throw new Error("Give the webhook's https address");
  }
  const discord = /(^|\.)discord(app)?\.com$/.test(new URL(webhook).hostname);
  const body = discord
    ? {
        content: message,
        username: sender || undefined,
        allowed_mentions: { parse: [] },
      }
    : { text: message, username: sender || undefined };
  const res = await fetch(webhook, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    throw new Error(`The channel answered ${res.status}: ${(await res.text()).slice(0, 200)}`);
  }
  return { sent: true };
}
