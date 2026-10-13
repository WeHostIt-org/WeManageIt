// Routing (relayhosts, transport, TLS policy, BCC and recipient maps),
// alias domains, allow and block lists, and who may send as a mailbox.

import { active, api, change, Ctx, list, required, Row } from "./lib.ts";
import { senders } from "./links.ts";

const text = (v: unknown) => String(v ?? "").trim();
const flag = (v: unknown) => (v === true || v === "1" || v === 1 || v === "true" ? "1" : "0");

export async function relayhosts(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/relayhost/all")).map((r) => ({
    id: String(r.id),
    hostname: r.hostname,
    username: r.username ?? "",
    domains: r.used_by_domains ?? "",
    mailboxes: r.used_by_mailboxes ?? "",
    status: active(r.active),
  }));
}

export async function addRelayhost(args: Row, ctx: Ctx) {
  required(args, "hostname");
  await change(ctx, "add/relayhost", { hostname: text(args.hostname), username: text(args.username), password: String(args.password ?? "") });
  return { message: `Added ${args.hostname}. Set it as a domain's relayhost on the Domains tab to use it.` };
}

export async function deleteRelayhost(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/relayhost", [String(args.id)]);
  return { message: `Deleted relayhost ${args.id}` };
}

// setRelayhost picks the transport a domain's outgoing mail uses; 0
// delivers directly, and must then pass SPF from mailcow's own address.
export async function setRelayhost(args: Row, ctx: Ctx) {
  required(args, "domain");
  const id = String(Number(args.relayhost) || 0);
  await change(ctx, "edit/domain", { items: [args.domain], attr: { relayhost: id } });
  return { message: id === "0" ? `${args.domain} now delivers directly` : `${args.domain} now relays through relayhost ${id}` };
}

export async function transports(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/transport/all")).map((t) => ({
    id: String(t.id),
    destination: t.destination,
    nexthop: t.nexthop,
    username: t.username ?? "",
    status: active(t.active),
  }));
}

export async function addTransport(args: Row, ctx: Ctx) {
  required(args, "destination", "nexthop");
  await change(ctx, "add/transport", {
    destination: text(args.destination),
    nexthop: text(args.nexthop),
    username: text(args.username),
    password: String(args.password ?? ""),
    is_mx_based: flag(args.mxBased),
    active: "1",
  });
  return { message: `Mail for ${args.destination} now goes through ${args.nexthop}` };
}

export async function deleteTransport(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/transport", [String(args.id)]);
  return { message: `Deleted transport ${args.id}` };
}

export async function tlsPolicies(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/tls-policy-map/all")).map((t) => ({
    id: String(t.id),
    destination: t.dest,
    policy: t.policy,
    parameters: t.parameters ?? "",
    status: active(t.active),
  }));
}

export async function addTlsPolicy(args: Row, ctx: Ctx) {
  required(args, "destination", "policy");
  await change(ctx, "add/tls-policy-map", { dest: text(args.destination), policy: text(args.policy), parameters: text(args.parameters), active: "1" });
  return { message: `Mail to ${args.destination} now uses TLS policy ${args.policy}` };
}

export async function deleteTlsPolicy(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/tls-policy-map", [String(args.id)]);
  return { message: `Deleted TLS policy ${args.id}` };
}

export async function bccMaps(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/bcc/all")).map((b) => ({
    id: String(b.id),
    address: b.local_dest,
    copyTo: b.bcc_dest,
    when: b.type === "rcpt" ? "Received" : "Sent",
    status: active(b.active),
  }));
}

export async function addBcc(args: Row, ctx: Ctx) {
  required(args, "address", "copyTo");
  await change(ctx, "add/bcc", { local_dest: text(args.address), bcc_dest: text(args.copyTo), type: args.when === "rcpt" ? "rcpt" : "sender", active: "1" });
  return { message: `Mail ${args.when === "rcpt" ? "to" : "from"} ${args.address} is now copied to ${args.copyTo}` };
}

export async function deleteBcc(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/bcc", [String(args.id)]);
  return { message: `Deleted BCC map ${args.id}` };
}

export async function recipientMaps(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/recipient_map/all")).map((r) => ({
    id: String(r.id),
    from: r.recipient_map_old,
    to: r.recipient_map_new,
    status: active(r.active),
  }));
}

export async function addRecipientMap(args: Row, ctx: Ctx) {
  required(args, "from", "to");
  await change(ctx, "add/recipient_map", { recipient_map_old: text(args.from), recipient_map_new: text(args.to), active: "1" });
  return { message: `Mail to ${args.from} now goes to ${args.to}` };
}

export async function deleteRecipientMap(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/recipient_map", [String(args.id)]);
  return { message: `Deleted recipient map ${args.id}` };
}

export async function aliasDomains(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/alias-domain/all")).map((d) => ({
    aliasDomain: d.alias_domain,
    target: d.target_domain,
    status: active(d.active),
  }));
}

export async function addAliasDomain(args: Row, ctx: Ctx) {
  required(args, "aliasDomain", "target");
  await change(ctx, "add/alias-domain", { alias_domain: text(args.aliasDomain).toLowerCase(), target_domain: text(args.target).toLowerCase(), active: "1" });
  return { message: `Mail for every address at ${args.aliasDomain} now goes to the same address at ${args.target}` };
}

export async function deleteAliasDomain(args: Row, ctx: Ctx) {
  required(args, "aliasDomain");
  await change(ctx, "delete/alias-domain", [args.aliasDomain]);
  return { message: `Deleted alias domain ${args.aliasDomain}` };
}

// policies lists a domain's allow and block lists.
export async function policies(args: Row, ctx: Ctx) {
  const domain = text(args.domain).toLowerCase();
  if (!domain) return [];
  const [allow, block] = await Promise.all([
    api(ctx, "GET", `get/policy_wl_domain/${encodeURIComponent(domain)}`),
    api(ctx, "GET", `get/policy_bl_domain/${encodeURIComponent(domain)}`),
  ]);
  const rows = (data: unknown, kind: string) =>
    list(data).map((p) => ({ id: String(p.prefid), sender: p.value, domain: p.object ?? domain, list: kind }));
  return [...rows(allow, "Allowed"), ...rows(block, "Blocked")];
}

export async function addPolicy(args: Row, ctx: Ctx) {
  required(args, "domain", "sender");
  const wl = args.list !== "bl";
  await change(ctx, "add/domain-policy", { domain: text(args.domain).toLowerCase(), object_from: text(args.sender), object_list: wl ? "wl" : "bl" });
  return { message: `${args.sender} is now ${wl ? "allowed" : "blocked"} for ${args.domain}` };
}

export async function deletePolicy(args: Row, ctx: Ctx) {
  required(args, "id");
  await change(ctx, "delete/domain-policy", [String(args.id)]);
  return { message: "Removed the entry" };
}

// setSenders replaces who a mailbox may send as (its sender ACL), keeping
// the addresses linked to it with send-as.
export async function setSenders(args: Row, ctx: Ctx) {
  required(args, "username");
  const username = text(args.username).toLowerCase();
  const wanted = String(args.senders ?? "")
    .split(/[\s,;]+/)
    .map((s) => s.trim())
    .filter(Boolean);
  const boxes = list(await api(ctx, "GET", "get/mailbox/all"));
  const box = boxes.find((m) => text(m.username).toLowerCase() === username);
  if (!box) throw new Error(`${username} is not a mailbox`);
  const linked = boxes
    .filter((m) => {
      const a = m.custom_attributes as Record<string, string> | undefined;
      return a && !Array.isArray(a) && text(a.wmi_link_master).toLowerCase() === username && a.wmi_link_send_as !== "0";
    })
    .map((m) => text(m.username));
  const current = Array.isArray(box.sender_acl) ? (box.sender_acl as unknown[]).map(String) : [];
  const keep = [...new Set([...wanted, ...linked])];
  await senders(ctx, username, keep, current.filter((c) => !keep.map((k) => k.toLowerCase()).includes(c.toLowerCase())));
  return { message: `${username} may send as ${keep.length ? keep.join(", ") : "only itself"}${linked.length ? ` (linked: ${linked.join(", ")})` : ""}` };
}
