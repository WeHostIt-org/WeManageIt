import { active, api, change, Ctx, date, list, required, Row } from "./lib.ts";

export async function mailboxes(_: Row, ctx: Ctx) {
  return list(await api(ctx, "GET", "get/mailbox/all")).map((m) => ({
    username: m.username,
    name: m.name ?? "",
    domain: m.domain,
    used: Number(m.quota_used ?? 0),
    quota: Number(m.quota ?? 0),
    percent: m.percent_in_use === "- " || m.percent_in_use === undefined ? null : Number(m.percent_in_use),
    messages: Number(m.messages ?? 0),
    lastLogin: date(m.last_imap_login),
    sendAs: Array.isArray(m.sender_acl) ? m.sender_acl : [],
    status: active(m.active),
  }));
}

function split(address: unknown): [string, string] {
  const [local, domain] = String(address ?? "").trim().toLowerCase().split("@");
  if (!local || !domain) throw new Error(`${address} is not an email address`);
  return [local, domain];
}

async function add(ctx: Ctx, address: string, name: string, password: string, quotaMiB: number) {
  const [local_part, domain] = split(address);
  if (password.length < 8) throw new Error(`The password for ${address} must have at least 8 characters`);
  return change(ctx, "add/mailbox", {
    local_part,
    domain,
    name,
    quota: quotaMiB || 3072,
    password,
    password2: password,
    active: "1",
    force_pw_update: "0",
    tls_enforce_in: "1",
    tls_enforce_out: "1",
  });
}

export async function addMailbox(args: Row, ctx: Ctx) {
  required(args, "address", "password");
  await add(ctx, String(args.address), String(args.name ?? ""), String(args.password), Number(args.quotaMiB));
  return { message: `Created ${args.address}` };
}

export async function setQuota(args: Row, ctx: Ctx) {
  required(args, "username", "quotaMiB");
  await change(ctx, "edit/mailbox", { items: [args.username], attr: { quota: Number(args.quotaMiB) } });
  return { message: `${args.username} now has ${args.quotaMiB} MiB` };
}

export async function setPassword(args: Row, ctx: Ctx) {
  required(args, "username", "password");
  if (String(args.password).length < 8) throw new Error("Use at least 8 characters");
  await change(ctx, "edit/mailbox", { items: [args.username], attr: { password: args.password, password2: args.password } });
  return { message: `Changed the password of ${args.username}` };
}

export async function setMailbox(args: Row, ctx: Ctx) {
  required(args, "username");
  const on = args.active === true || args.active === "1";
  await change(ctx, "edit/mailbox", { items: [args.username], attr: { active: on ? "1" : "0" } });
  return { message: `${args.username} is ${on ? "active" : "disabled"}` };
}

export async function deleteMailbox(args: Row, ctx: Ctx) {
  required(args, "username");
  await change(ctx, "delete/mailbox", [args.username]);
  return { message: `Deleted ${args.username} and its mail` };
}

// importCsv creates mailboxes from lines of address,name,password,quotaMiB
// and reports each line, so one bad line does not stop the rest.
export async function importCsv(args: Row, ctx: Ctx) {
  required(args, "csv");
  const lines = String(args.csv)
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith("#") && !/^address\s*,/i.test(l));
  if (!lines.length) throw new Error("Add at least one line: address,name,password,quotaMiB");
  if (lines.length > 500) throw new Error("Import up to 500 mailboxes at a time");
  const report: string[] = [];
  let created = 0;
  for (const line of lines) {
    const [address, name = "", password = "", quota = ""] = line.split(",").map((c) => c.trim());
    try {
      await add(ctx, address, name, password, Number(quota));
      created++;
      report.push(`Created ${address}`);
    } catch (e) {
      report.push(`Skipped ${address || line}: ${(e as Error).message}`);
    }
  }
  return { message: `Created ${created} of ${lines.length} mailboxes.\n${report.join("\n")}` };
}

// exportCsv lists mailboxes as CSV, optionally for one domain.
export async function exportCsv(args: Row, ctx: Ctx) {
  const domain = String(args.domain ?? "").trim().toLowerCase();
  const rows = list(await api(ctx, "GET", "get/mailbox/all")).filter((m) => !domain || m.domain === domain);
  const cell = (v: unknown) => {
    const s = String(v ?? "");
    return /[",\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
  };
  const out = ["address,name,quotaMiB,usedMiB,messages,active"];
  for (const m of rows) {
    out.push(
      [m.username, m.name, Math.round(Number(m.quota ?? 0) / 1048576), Math.round(Number(m.quota_used ?? 0) / 1048576), m.messages ?? 0, active(m.active)]
        .map(cell)
        .join(","),
    );
  }
  return { text: out.join("\n") };
}

// bulkQuota sets one quota for every mailbox in a domain.
export async function bulkQuota(args: Row, ctx: Ctx) {
  required(args, "domain", "quotaMiB");
  const domain = String(args.domain).trim().toLowerCase();
  const users = list(await api(ctx, "GET", "get/mailbox/all"))
    .filter((m) => m.domain === domain)
    .map((m) => m.username);
  if (!users.length) throw new Error(`${domain} has no mailboxes`);
  await change(ctx, "edit/mailbox", { items: users, attr: { quota: Number(args.quotaMiB) } });
  return { message: `Set ${args.quotaMiB} MiB on ${users.length} mailboxes in ${domain}` };
}
