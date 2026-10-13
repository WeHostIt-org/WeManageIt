// Mailbox links: a mailbox (the linked one) shown inside another (the
// master). Signing in as the master, IMAP clients and SOGo show the linked
// mailbox's folders under Shared/<linked>/, and with send-as the master can
// send as its address. Each address stays a real mailbox.
//
// mailcow has no such object, so a link is kept on the linked mailbox as
// mailcow custom attributes (wmi_link_master, wmi_link_rights,
// wmi_link_send_as) and applied with IMAP ACLs and the master's sender ACL.
// Applying a link again is harmless and shares folders created since.

import { api, change, Ctx, list, required, Row } from "./lib.ts";
import { Imap, quote, RIGHTS } from "./imap.ts";

const MASTER = "wmi_link_master";
const LEVEL = "wmi_link_rights";
const SEND = "wmi_link_send_as";

type Link = { linked: string; master: string; rights: "full" | "read"; sendAs: boolean };

const address = (v: unknown) => String(v ?? "").trim().toLowerCase();

function attributes(m: Row): Record<string, string> {
  const a = m.custom_attributes;
  return a && typeof a === "object" && !Array.isArray(a) ? (a as Record<string, string>) : {};
}

function linkOf(m: Row): Link | null {
  const a = attributes(m);
  if (!a[MASTER]) return null;
  return { linked: address(m.username), master: address(a[MASTER]), rights: a[LEVEL] === "read" ? "read" : "full", sendAs: a[SEND] !== "0" };
}

async function mailbox(ctx: Ctx, username: string): Promise<Row | null> {
  for (const m of list(await api(ctx, "GET", `get/mailbox/${encodeURIComponent(username)}`))) {
    if (address(m.username) === username) return m;
  }
  return null;
}

async function exists(ctx: Ctx, username: string): Promise<Row> {
  const m = await mailbox(ctx, username);
  if (!m) throw new Error(`${username} is not a mailbox. An alias cannot be linked: delete the alias and create a mailbox with the same address.`);
  return m;
}

// setAttributes writes a mailbox's custom attributes. mailcow replaces the
// whole set, so the others are read and kept.
async function setAttributes(ctx: Ctx, m: Row, values: Record<string, string | null>) {
  const next = { ...attributes(m) };
  for (const [k, v] of Object.entries(values)) {
    if (v === null) delete next[k];
    else next[k] = v;
  }
  await change(ctx, "edit/mailbox/custom-attribute", {
    items: [m.username],
    attr: { attribute: Object.keys(next), value: Object.values(next) },
  });
}

// senders adds and removes addresses in a mailbox's sender ACL. mailcow's
// edit replaces the whole list, so it is read, changed and written back.
async function senders(ctx: Ctx, master: string, add: string[], drop: string[]) {
  const m = await exists(ctx, master);
  if (!Array.isArray(m.sender_acl)) {
    throw new Error(
      `This mailcow release does not report ${master}'s "Allow to send as" list through its API, so it cannot be changed safely. Update mailcow, or set it in mailcow's mailbox settings.`,
    );
  }
  const current = (m.sender_acl as unknown[]).map(String);
  const next = current.filter((s) => !drop.map(address).includes(address(s)));
  for (const a of add) if (!next.map(address).includes(address(a))) next.push(a);
  if (next.length === current.length && next.every((s, i) => s === current[i])) return false;
  await change(ctx, "edit/mailbox", { items: [master], attr: { sender_acl: next } });
  return true;
}

// apply shares every folder of the linked mailbox with the master,
// subscribes the master to them, and adds send-as.
async function apply(ctx: Ctx, l: Link): Promise<string> {
  const owner = await Imap.open(ctx, l.linked);
  let folders: string[];
  try {
    folders = await owner.folders();
    for (const f of folders) await owner.run(`SETACL ${quote(f)} ${quote(l.master)} ${RIGHTS[l.rights]}`);
  } finally {
    await owner.logout();
  }
  const master = await Imap.open(ctx, l.master);
  try {
    for (const f of folders) await master.run(`SUBSCRIBE ${quote(`Shared/${l.linked}/${f}`)}`);
  } finally {
    await master.logout();
  }
  const sendAs = l.sendAs && (await senders(ctx, l.master, [l.linked], []));
  return `Shared ${folders.length} folders of ${l.linked} with ${l.master} (${l.rights === "full" ? "read and change" : "read only"})${sendAs ? `; ${l.master} may now send as ${l.linked}` : ""}.`;
}

async function unshare(ctx: Ctx, l: Link): Promise<string> {
  const owner = await Imap.open(ctx, l.linked);
  let folders: string[];
  try {
    folders = await owner.folders();
    for (const f of folders) await owner.run(`DELETEACL ${quote(f)} ${quote(l.master)}`);
  } finally {
    await owner.logout();
  }
  if (await mailbox(ctx, l.master)) {
    const master = await Imap.open(ctx, l.master);
    try {
      // A subscription to a folder that is gone does no harm.
      for (const f of folders) await master.run(`UNSUBSCRIBE ${quote(`Shared/${l.linked}/${f}`)}`).catch(() => []);
    } finally {
      await master.logout();
    }
    if (l.sendAs) await senders(ctx, l.master, [], [l.linked]);
  }
  return `Stopped sharing ${folders.length} folders of ${l.linked} with ${l.master}${l.sendAs ? " and sending as it" : ""}.`;
}

export async function links(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/mailbox/all"))
    .map(linkOf)
    .filter((l): l is Link => l !== null)
    .map((l) => ({
      linked: l.linked,
      master: l.master,
      access: l.rights === "full" ? "Read and change" : "Read only",
      sendAs: l.sendAs ? "Yes" : "No",
    }))
    .sort((a, b) => a.master.localeCompare(b.master) || a.linked.localeCompare(b.linked));
}

export async function linkMailbox(args: Row, ctx: Ctx) {
  required(args, "master", "linked");
  const l: Link = {
    master: address(args.master),
    linked: address(args.linked),
    rights: args.rights === "read" ? "read" : "full",
    sendAs: args.sendAs !== false && args.sendAs !== "false" && args.sendAs !== "0",
  };
  if (l.master === l.linked) throw new Error("A mailbox cannot be linked to itself");
  const master = await exists(ctx, l.master);
  const linked = await exists(ctx, l.linked);
  if (linkOf(master)?.master === l.linked) throw new Error(`${l.master} is already linked to ${l.linked}; links go one way`);
  const before = linkOf(linked);
  if (before && before.master !== l.master) {
    throw new Error(`${l.linked} is already linked to ${before.master}. Unlink it first.`);
  }
  await setAttributes(ctx, linked, { [MASTER]: l.master, [LEVEL]: l.rights, [SEND]: l.sendAs ? "1" : "0" });
  if (before?.sendAs && !l.sendAs) await senders(ctx, l.master, [], [l.linked]);
  return { message: await apply(ctx, l) };
}

export async function unlinkMailbox(args: Row, ctx: Ctx) {
  required(args, "linked");
  const linked = await exists(ctx, address(args.linked));
  const l = linkOf(linked);
  if (!l) throw new Error(`${args.linked} is not linked`);
  const message = await unshare(ctx, l);
  await setAttributes(ctx, linked, { [MASTER]: null, [LEVEL]: null, [SEND]: null });
  return { message };
}

// reconcileLinks applies every link again: folders created since are
// shared, and rights changed in SOGo are restored.
export async function reconcileLinks(_: Row, ctx: Ctx) {
  const all = list(await api(ctx, "GET", "get/mailbox/all"))
    .map(linkOf)
    .filter((l): l is Link => l !== null);
  if (!all.length) return { message: "No mailboxes are linked." };
  const report: string[] = [];
  let failed = 0;
  for (const l of all) {
    try {
      report.push(await apply(ctx, l));
    } catch (e) {
      failed++;
      report.push(`Could not apply ${l.linked} → ${l.master}: ${(e as Error).message}`);
    }
  }
  const summary = `Applied ${all.length - failed} of ${all.length} links.`;
  if (failed) throw new Error(`${summary}\n${report.join("\n")}`);
  return { message: `${summary}\n${report.join("\n")}` };
}

// checkLink reads, from Dovecot, what the master has on each folder and
// whether it is subscribed.
export async function checkLink(args: Row, ctx: Ctx) {
  required(args, "linked");
  const l = linkOf(await exists(ctx, address(args.linked)));
  if (!l) throw new Error(`${args.linked} is not linked`);
  const owner = await Imap.open(ctx, l.linked);
  const rows: [string, string][] = [];
  try {
    for (const f of await owner.folders()) rows.push([f, await owner.rights(f, l.master)]);
  } finally {
    await owner.logout();
  }
  const master = await Imap.open(ctx, l.master);
  let subscribed: string[];
  try {
    subscribed = await master.subscriptions(`Shared/${l.linked}/`);
  } finally {
    await master.logout();
  }
  const want = RIGHTS[l.rights];
  let missing = 0;
  const lines = rows.map(([f, r]) => {
    const ok = [...want].every((c) => r.includes(c)) && subscribed.includes(`Shared/${l.linked}/${f}`);
    if (!ok) missing++;
    return `${ok ? "OK" : "Needs reconcile"} · ${f} · rights ${r || "none"} · ${subscribed.includes(`Shared/${l.linked}/${f}`) ? "subscribed" : "not subscribed"}`;
  });
  const head = missing
    ? `${missing} of ${rows.length} folders are not fully shared with ${l.master}; Reconcile links applies them again.`
    : `All ${rows.length} folders of ${l.linked} are shared with ${l.master} and subscribed.`;
  return { message: `${head}\n${lines.join("\n")}` };
}

// imapCheck signs in through the master user, for the connection test.
export async function imapCheck(ctx: Ctx, any: string): Promise<string> {
  const c = ctx.connection as Record<string, unknown>;
  if (!c.masterUser || !c.masterPassword) return "Not set up (needed for mailbox links)";
  try {
    const imap = await Imap.open(ctx, any);
    await imap.logout();
    return "Master login works";
  } catch (e) {
    return (e as Error).message;
  }
}

export { senders };
