// Calls Cloudflare's API v4 (https://developers.cloudflare.com/api/) with an
// API token.

type Ctx = { connection: { apiToken: string } };
type Row = Record<string, unknown>;

async function cf(ctx: Ctx, method: string, path: string, body?: unknown): Promise<{ result: unknown; info?: Row }> {
  let res: Response;
  try {
    res = await fetch(`https://api.cloudflare.com/client/v4/${path}`, {
      method,
      headers: {
        Authorization: `Bearer ${ctx.connection.apiToken}`,
        Accept: "application/json",
        ...(body === undefined ? {} : { "Content-Type": "application/json" }),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch (e) {
    throw new Error(`Could not reach Cloudflare: ${(e as Error).message}`);
  }
  const data = (await res.json().catch(() => ({}))) as Row;
  if (!res.ok || data.success === false) {
    const errors = Array.isArray(data.errors) ? (data.errors as Row[]).map((e) => e.message).join("; ") : "";
    throw new Error(errors || `Cloudflare answered ${res.status}`);
  }
  return { result: data.result, info: data.result_info as Row | undefined };
}

// all follows Cloudflare's pages, up to 50 of them.
async function all(ctx: Ctx, path: string): Promise<Row[]> {
  const out: Row[] = [];
  for (let page = 1; page <= 50; page++) {
    const sep = path.includes("?") ? "&" : "?";
    const { result, info } = await cf(ctx, "GET", `${path}${sep}per_page=100&page=${page}`);
    out.push(...((result as Row[]) ?? []));
    if (!info || page >= Number(info.total_pages ?? 1)) break;
  }
  return out;
}

async function zoneId(ctx: Ctx, name: unknown): Promise<string> {
  const zone = String(name ?? "").trim().toLowerCase();
  if (!zone) throw new Error("Enter a zone, such as example.com");
  const { result } = await cf(ctx, "GET", `zones?name=${encodeURIComponent(zone)}`);
  const found = (result as Row[])[0];
  if (!found) throw new Error(`The token cannot see a zone named ${zone}`);
  return String(found.id);
}

export async function verify(_: Row, ctx: Ctx) {
  const { result } = await cf(ctx, "GET", "user/tokens/verify");
  const r = result as Row;
  if (r.status !== "active") throw new Error(`The token is ${r.status}`);
  return { token: "Active", expires: r.expires_on ?? "Never" };
}

export async function zones(_: Row, ctx: Ctx) {
  return (await all(ctx, "zones")).map((z) => ({
    id: z.id,
    name: z.name,
    status: z.status === "active" ? "Active" : String(z.status),
    plan: (z.plan as Row | undefined)?.name ?? "",
    nameServers: z.name_servers ?? [],
    paused: z.paused ? "Paused" : "Running",
  }));
}

export async function records(args: Row, ctx: Ctx) {
  const id = await zoneId(ctx, args.zone);
  return (await all(ctx, `zones/${id}/dns_records`)).map((r) => ({
    id: r.id,
    zoneId: id,
    type: r.type,
    name: r.name,
    content: r.content,
    ttl: r.ttl === 1 ? "Auto" : `${r.ttl} s`,
    proxied: r.proxiable ? (r.proxied ? "Proxied" : "DNS only") : "Not proxiable",
  }));
}

export async function addRecord(args: Row, ctx: Ctx) {
  const id = await zoneId(ctx, args.zone);
  for (const k of ["type", "name", "content"]) if (!String(args[k] ?? "").trim()) throw new Error(`${k} is required`);
  await cf(ctx, "POST", `zones/${id}/dns_records`, {
    type: args.type,
    name: String(args.name).trim(),
    content: String(args.content).trim(),
    ttl: Number(args.ttl) || 1,
    proxied: args.proxied === true || args.proxied === "true",
  });
  return { message: `Added ${args.type} ${args.name}` };
}

export async function deleteRecord(args: Row, ctx: Ctx) {
  if (!args.zoneId || !args.id) throw new Error("zoneId and id are required");
  await cf(ctx, "DELETE", `zones/${args.zoneId}/dns_records/${args.id}`);
  return { message: "Deleted the record" };
}

export async function purgeZone(args: Row, ctx: Ctx) {
  if (!args.id) throw new Error("id is required");
  await cf(ctx, "POST", `zones/${args.id}/purge_cache`, { purge_everything: true });
  return { message: `Purged everything cached for ${args.name ?? "the zone"}` };
}

export async function purgeUrls(args: Row, ctx: Ctx) {
  const id = await zoneId(ctx, args.zone);
  const files = String(args.urls ?? "").split(/\s+/).filter(Boolean);
  if (!files.length) throw new Error("Enter at least one address");
  if (files.length > 30) throw new Error("Purge up to 30 addresses at a time");
  await cf(ctx, "POST", `zones/${id}/purge_cache`, { files });
  return { message: `Purged ${files.length} address${files.length === 1 ? "" : "es"}` };
}
