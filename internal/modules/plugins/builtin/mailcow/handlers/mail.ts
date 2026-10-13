import { active, api, change, Ctx, date, list, required, Row } from "./lib.ts";

export async function aliases(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/alias/all")).map((a) => ({
    id: a.id,
    address: a.address,
    goto: String(a.goto ?? "").split(",").filter(Boolean),
    domain: a.domain,
    status: active(a.active),
  }));
}

export async function addAlias(args: Row, ctx: Ctx) {
  required(args, "address", "goto");
  const goto = String(args.goto).split(/[\s,]+/).filter(Boolean).join(",");
  await change(ctx, "add/alias", { address: String(args.address).trim().toLowerCase(), goto, active: "1" });
  return { message: `${args.address} now forwards to ${goto}` };
}

export async function setAlias(args: Row, ctx: Ctx) {
  required(args, "id");
  const on = args.active === true || args.active === "1";
  await change(ctx, "edit/alias", { items: [String(args.id)], attr: { active: on ? "1" : "0" } });
  return { message: `The alias is ${on ? "active" : "disabled"}` };
}

export async function deleteAlias(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/alias", [String(args.id)]);
  return { message: "Deleted the alias" };
}

export async function quarantine(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/quarantine/all")).map((q) => ({
    id: q.id,
    subject: q.subject ?? "",
    sender: q.sender ?? "",
    recipient: q.rcpt ?? "",
    score: q.score ?? "",
    action: q.action ?? "",
    received: date(q.created),
  }));
}

export async function releaseItem(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "edit/qitems", { items: [String(args.id)], attr: { action: "release" } });
  return { message: "Released the message to its recipient" };
}

export async function deleteItem(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/qitems", [String(args.id)]);
  return { message: "Deleted the message from quarantine" };
}

export async function queue(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/mailq/all")).map((q) => ({
    id: q.queue_id,
    queue: q.queue_name ?? "",
    sender: q.sender ?? "",
    recipients: Array.isArray(q.recipients)
      ? (q.recipients as unknown[]).map((r) => (typeof r === "object" && r ? String((r as Row).address ?? "") : String(r)))
      : [],
    size: Number(q.message_size ?? 0),
    arrived: date(q.arrival_time),
  }));
}

export async function flushQueue(_: Row, ctx: Ctx) {
  await change(ctx, "edit/mailq", { action: "flush" });
  return { message: "Asked Postfix to retry every queued message now" };
}

export async function deleteQueued(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/mailq", { items: [String(args.id)] });
  return { message: `Deleted queued message ${args.id}` };
}

export async function syncjobs(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/syncjobs/all/no_log")).map((s) => ({
    id: s.id,
    mailbox: s.user2,
    remote: `${s.user1}@${s.host1}`,
    interval: s.mins_interval ? `${s.mins_interval} min` : "",
    lastRun: date(s.last_run),
    result: s.exit_status ? String(s.exit_status) : s.last_run ? "Unknown" : "Not run yet",
    status: active(s.active),
  }));
}

export async function addSyncjob(args: Row, ctx: Ctx) {
  required(args, "mailbox", "host", "user", "password");
  await change(ctx, "add/syncjob", {
    username: args.mailbox,
    host1: args.host,
    port1: Number(args.port) || 993,
    user1: args.user,
    password1: args.password,
    enc1: args.encryption || "SSL",
    mins_interval: Number(args.interval) || 20,
    subfolder2: "",
    maxage: 0,
    maxbytespersecond: 0,
    timeout1: 600,
    timeout2: 600,
    exclude: "(?i)spam|(?i)junk",
    delete2duplicates: "1",
    automap: "1",
    active: "1",
  });
  return { message: `Added a sync job into ${args.mailbox}` };
}

export async function setSyncjob(args: Row, ctx: Ctx) {
  required(args, "id");
  const on = args.active === true || args.active === "1";
  await change(ctx, "edit/syncjob", { items: [String(args.id)], attr: { active: on ? "1" : "0" } });
  return { message: `The sync job is ${on ? "active" : "disabled"}` };
}

export async function deleteSyncjob(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/syncjob", [String(args.id)]);
  return { message: "Deleted the sync job" };
}
