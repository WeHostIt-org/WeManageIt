import { active, api, change, Ctx, list, required, Row } from "./lib.ts";

export async function domains(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/domain/all")).map((d) => ({
    domain: d.domain_name,
    description: d.description ?? "",
    mailboxes: `${d.mboxes_in_domain ?? 0} of ${d.max_num_mboxes_for_domain ?? "?"}`,
    aliases: `${d.aliases_in_domain ?? 0} of ${d.max_num_aliases_for_domain ?? "?"}`,
    used: Number(d.quota_used_in_domain ?? d.bytes_total ?? 0),
    quota: Number(d.max_quota_for_domain ?? 0),
    relayhost: String(d.relayhost ?? "0") === "0" ? "Direct" : String(d.relayhost),
    status: active(d.active),
  }));
}

export async function addDomain(args: Row, ctx: Ctx) {
  required(args, "domain");
  const mailboxes = Number(args.mailboxes) || 10;
  const quota = Number(args.quotaMiB) || 10240;
  const message = await change(ctx, "add/domain", {
    domain: String(args.domain).trim().toLowerCase(),
    description: args.description ?? "",
    aliases: Number(args.aliases) || 400,
    mailboxes,
    defquota: Number(args.defaultQuotaMiB) || 3072,
    maxquota: Number(args.maxQuotaMiB) || quota,
    quota,
    active: "1",
    restart_sogo: "10",
  });
  return { message: `Added ${args.domain}. ${message}` };
}

export async function setDomain(args: Row, ctx: Ctx) {
  required(args, "domain");
  const on = args.active === true || args.active === "1";
  await change(ctx, "edit/domain", { items: [args.domain], attr: { active: on ? "1" : "0" } });
  return { message: `${args.domain} is ${on ? "active" : "disabled"}` };
}

export async function deleteDomain(args: Row, ctx: Ctx) {
  required(args, "domain");
  await change(ctx, "delete/domain", [args.domain]);
  return { message: `Deleted ${args.domain}` };
}

// dkim lists every domain's DKIM key and the TXT record to publish.
export async function dkim(_: Row, ctx: Ctx) {
  const names = list(await api(ctx, "GET", "get/domain/all")).map((d) => String(d.domain_name));
  return Promise.all(
    names.map(async (domain) => {
      const k = (await api(ctx, "GET", `get/dkim/${encodeURIComponent(domain)}`).catch(() => ({}))) as Row;
      const has = k && typeof k === "object" && k.dkim_txt;
      return {
        domain,
        selector: has ? k.dkim_selector : "",
        length: has ? k.length : "",
        record: has ? `${k.dkim_selector}._domainkey.${domain} TXT "${k.dkim_txt}"` : "",
        status: has ? "Key present" : "No key",
      };
    }),
  );
}

export async function addDkim(args: Row, ctx: Ctx) {
  required(args, "domain");
  await change(ctx, "add/dkim", {
    domains: args.domain,
    dkim_selector: args.selector || "dkim",
    key_size: Number(args.keySize) || 2048,
  });
  return { message: `Generated a DKIM key for ${args.domain}. Publish its TXT record in DNS.` };
}

