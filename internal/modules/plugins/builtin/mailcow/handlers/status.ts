import { api, Ctx, date, list, Row } from "./lib.ts";
import { imapCheck } from "./links.ts";

// status is the connection test and the Overview: version, containers,
// mail storage and, when it is set up, the Dovecot master login that
// mailbox links use.
export async function status(_: Row, ctx: Ctx) {
  const [version, containers, vmail] = await Promise.all([
    api(ctx, "GET", "get/status/version"),
    api(ctx, "GET", "get/status/containers"),
    api(ctx, "GET", "get/status/vmail").catch(() => ({})),
  ]);
  const all = Object.values((containers ?? {}) as Record<string, Row>);
  const running = all.filter((c) => c.state === "running").length;
  const v = vmail as Row;
  return {
    version: (version as Row).version ?? "Unknown",
    containers: `${running} of ${all.length} running`,
    storage: v.used && v.total ? `${v.used} of ${v.total} used (${v.used_percent ?? "?"})` : "Unknown",
    links: await links(ctx),
  };
}

async function links(ctx: Ctx): Promise<string> {
  const c = ctx.connection as Record<string, unknown>;
  if (!c.masterUser || !c.masterPassword) return "Not set up (needed for mailbox links)";
  const first = list(await api(ctx, "GET", "get/mailbox/all").catch(() => []))[0];
  return first ? imapCheck(ctx, String(first.username)) : "No mailbox to sign in to yet";
}

export async function containers(_: Row, ctx: Ctx) {
  const data = (await api(ctx, "GET", "get/status/containers")) as Record<string, Row>;
  return Object.entries(data ?? {})
    .map(([key, c]) => ({
      name: String(c.container ?? key),
      state: String(c.state ?? "Unknown").replace(/^./, (x) => x.toUpperCase()),
      image: c.image ?? "",
      started: date(c.started_at),
    }))
    .sort((a, b) => a.name.localeCompare(b.name));
}

export async function logs(args: Row, ctx: Ctx) {
  const kinds = ["postfix", "dovecot", "sogo", "netfilter", "api", "acme", "watchdog", "autodiscover", "ratelimited", "rspamd-history"];
  const kind = kinds.includes(String(args.kind)) ? String(args.kind) : "postfix";
  const count = Math.min(Math.max(Number(args.count) || 100, 1), 1000);
  return list(await api(ctx, "GET", `get/logs/${kind}/${count}`)).map((l) => ({
    time: date(l.time ?? l.unix_time ?? l.datetime),
    priority: l.priority ?? l.action ?? "",
    message: l.message ?? l.subject ?? JSON.stringify(l),
  }));
}

export async function fail2ban(_: Row, ctx: Ctx) {
  const f = (await api(ctx, "GET", "get/fail2ban")) as Row;
  return {
    banTime: f.ban_time ? `${f.ban_time} seconds` : "Unknown",
    maxAttempts: f.max_attempts ?? "Unknown",
    retryWindow: f.retry_window ? `${f.retry_window} seconds` : "Unknown",
    activeBans: Array.isArray(f.active_bans) ? f.active_bans.length : 0,
    whitelist: f.whitelist ?? "",
  };
}

export async function bans(_: Row, ctx: Ctx) {
  const f = (await api(ctx, "GET", "get/fail2ban")) as Row;
  const active = Array.isArray(f.active_bans) ? (f.active_bans as Row[]) : [];
  const perm = Array.isArray(f.perm_bans) ? (f.perm_bans as Row[]) : [];
  return [
    ...active.map((b) => ({ network: b.network ?? b.ip, kind: "Temporary", until: date(b.banned_until) })),
    ...perm.map((b) => ({ network: b.network ?? b.ip ?? b, kind: "Permanent", until: null })),
  ];
}
