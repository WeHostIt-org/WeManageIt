// The DNS check and the API console.

import { api, Ctx, list, required, Row } from "./lib.ts";

type Answer = { name: string; type: number; data: string };

// resolve asks Cloudflare's DNS-over-HTTPS resolver: handlers may only
// reach declared hosts, so the system resolver is not used.
async function resolve(name: string, type: string): Promise<Answer[]> {
  const res = await fetch(`https://cloudflare-dns.com/dns-query?name=${encodeURIComponent(name)}&type=${type}`, {
    headers: { Accept: "application/dns-json" },
  });
  if (!res.ok) throw new Error(`The DNS resolver answered ${res.status}`);
  const body = (await res.json()) as { Answer?: Answer[] };
  return body.Answer ?? [];
}

const TYPES: Record<string, number> = { A: 1, CNAME: 5, MX: 15, TXT: 16, PTR: 12, SRV: 33, AAAA: 28 };
const strip = (s: string) => s.replace(/\.$/, "").toLowerCase();
const txt = (s: string) => s.replace(/"\s*"/g, "").replace(/^"|"$/g, "");
const squash = (s: string) => s.replace(/[\s"]/g, "").toLowerCase();

async function records(name: string, type: string): Promise<string[]> {
  return (await resolve(name, type)).filter((a) => a.type === TYPES[type]).map((a) => (type === "TXT" ? txt(a.data) : a.data));
}

type Check = { record: string; type: string; status: "OK" | "Check" | "Wrong"; found: string; expected: string; hint: string };

// dnsCheck checks a mail domain's DNS against mailcow: MX, SPF and whether
// it matches the domain's relayhost, mailcow's DKIM key, DMARC,
// autodiscover/autoconfig, the autodiscover SRV record and reverse DNS.
export async function dnsCheck(args: Row, ctx: Ctx): Promise<Check[]> {
  const domain = String(args.domain ?? "").trim().toLowerCase().replace(/\.$/, "");
  if (!domain) return [];
  if (!/^[a-z0-9.-]+\.[a-z]{2,}$/.test(domain)) throw new Error(`${domain} is not a domain`);
  const info = list(await api(ctx, "GET", `get/domain/${encodeURIComponent(domain)}`))[0];
  if (!info?.domain_name) throw new Error(`${domain} is not a domain in mailcow`);
  const host = new URL(String(ctx.connection.url)).hostname.toLowerCase();
  const relay = String(info.relayhost ?? "0");
  const relays = relay !== "0" && relay !== "";
  const out: Check[] = [];
  const add = (c: Omit<Check, "found"> & { found: string[] }) => out.push({ ...c, found: c.found.join("\n") || "—" });
  const hostIPs = (await records(host, "A")).sort();

  const mx = (await records(domain, "MX")).map((m) => {
    const [pref, name] = m.split(/\s+/);
    return `${pref} ${strip(name ?? "")}`;
  });
  add({
    record: domain, type: "MX", expected: host, found: mx,
    status: mx.some((m) => m.endsWith(" " + host)) ? "OK" : "Wrong",
    hint: mx.length ? (mx.some((m) => m.endsWith(" " + host)) ? "" : `Mail for ${domain} goes elsewhere; point MX at ${host}.`) : `Add an MX record pointing at ${host}.`,
  });

  const spf = (await records(domain, "TXT")).filter((t) => t.toLowerCase().startsWith("v=spf1"));
  const s = spf[0] ?? "";
  let spfStatus: Check["status"] = "OK";
  let spfHint = "";
  if (!spf.length) [spfStatus, spfHint] = ["Wrong", "Add an SPF record, such as v=spf1 mx ~all, or include your relay's SPF."];
  else if (spf.length > 1) [spfStatus, spfHint] = ["Wrong", "Keep one SPF record; receivers reject two."];
  else if (s.includes("include:") && !relays && !/\s(mx|a)(\s|$)/.test(s)) {
    [spfStatus, spfHint] = [
      "Wrong",
      "SPF only authorizes an included relay, but this domain has no relayhost in mailcow, so mail goes out directly and fails SPF. Set the domain's relayhost (Domains → Set relayhost), or add mx to SPF.",
    ];
  } else if (relays && !s.includes("include:")) {
    [spfStatus, spfHint] = ["Check", `This domain relays through relayhost ${relay}; include the relay's SPF, such as include:spf.smtp2go.com.`];
  }
  add({ record: domain, type: "TXT (SPF)", expected: "v=spf1 … ~all", found: spf, status: spfStatus, hint: spfHint });

  const key = (await api(ctx, "GET", `get/dkim/${encodeURIComponent(domain)}`).catch(() => ({}))) as Row;
  if (!key || !key.dkim_txt) {
    add({ record: `dkim._domainkey.${domain}`, type: "TXT (DKIM)", expected: "", found: [], status: "Check", hint: "mailcow has no DKIM key for this domain (DKIM tab). A relay may sign instead." });
  } else {
    const name = `${key.dkim_selector}._domainkey.${domain}`;
    const found = await records(name, "TXT");
    const ok = found.some((f) => squash(f) === squash(String(key.dkim_txt)));
    const doubled = found.some((f) => (f.toLowerCase().match(/v=dkim1/g) ?? []).length > 1);
    add({
      record: name, type: "TXT (DKIM)", expected: String(key.dkim_txt), found, status: ok ? "OK" : "Wrong",
      hint: ok ? "" : doubled ? "The record holds mailcow's value inside another one (v=DKIM1 appears twice); replace it with mailcow's value alone." : found.length ? "Publish mailcow's DKIM value exactly, with nothing before it." : `Add a TXT record ${name} with mailcow's DKIM value.`,
    });
  }

  const dmarc = (await records(`_dmarc.${domain}`, "TXT")).filter((t) => squash(t).startsWith("v=dmarc1"));
  add({
    record: `_dmarc.${domain}`, type: "TXT (DMARC)", expected: `v=DMARC1; p=quarantine; rua=mailto:dmarc@${domain}`, found: dmarc,
    status: !dmarc.length ? "Wrong" : squash(dmarc[0]).includes("p=none") ? "Check" : "OK",
    hint: !dmarc.length ? "Add a DMARC record; Gmail and Yahoo require one." : squash(dmarc[0]).includes("p=none") ? "p=none only monitors; move to quarantine once reports are clean." : "",
  });

  for (const sub of ["autodiscover", "autoconfig"]) {
    const name = `${sub}.${domain}`;
    const cname = (await records(name, "CNAME")).map(strip);
    const ips = (await records(name, "A")).sort();
    const ok = cname.includes(host) || (ips.length > 0 && ips.every((ip) => hostIPs.includes(ip)));
    add({
      record: name, type: "CNAME", expected: host, found: [...cname, ...ips], status: ok ? "OK" : ips.length ? "Wrong" : "Check",
      hint: ok ? "" : ips.length ? `${name} resolves somewhere else, often a proxied wildcard record; add an explicit DNS-only CNAME to ${host}.` : `Add a CNAME ${name} → ${host} (DNS only) so mail clients set themselves up.`,
    });
  }

  const srv = (await records(`_autodiscover._tcp.${domain}`, "SRV")).map((r) => r.replace(/\.$/, ""));
  const srvOK = srv.some((r) => r.toLowerCase().endsWith(` 443 ${host}`));
  add({
    record: `_autodiscover._tcp.${domain}`, type: "SRV", expected: `0 1 443 ${host}`, found: srv, status: srvOK ? "OK" : "Check",
    hint: srvOK ? "" : srv.length ? `Point the SRV record at ${host} port 443.` : `Optional: add SRV _autodiscover._tcp → 0 1 443 ${host}.`,
  });

  for (const ip of hostIPs) {
    const ptr = (await records(ip.split(".").reverse().join(".") + ".in-addr.arpa", "PTR")).map(strip);
    const ok = ptr.includes(host);
    add({
      record: ip, type: "PTR", expected: host, found: ptr, status: ok ? "OK" : "Check",
      hint: ok ? "" : `Ask the provider of ${ip} to set its reverse DNS to ${host}; receivers distrust generic names.${relays ? " (Less important while this domain relays.)" : ""}`,
    });
  }
  return out;
}

// apiCall runs one call against mailcow's API, for what has no form here.
export async function apiCall(args: Row, ctx: Ctx) {
  required(args, "path");
  const path = String(args.path).trim().replace(/^\/?(api\/v1\/)?/, "");
  const action = path.split("/")[0];
  if (!["get", "add", "edit", "delete"].includes(action) || /\.\.|[^A-Za-z0-9/._@+%:-]/.test(path)) {
    throw new Error("Enter a path below /api/v1/, such as get/domain/all or edit/mailbox");
  }
  let body: unknown;
  if (action !== "get") {
    try {
      body = JSON.parse(String(args.body ?? ""));
    } catch {
      throw new Error('Changes need a JSON body, such as {"items": ["alice@example.com"], "attr": {"quota": 2048}}');
    }
  }
  const result = await api(ctx, action === "get" ? "GET" : "POST", path, body);
  return { text: JSON.stringify(result, null, 2) };
}
