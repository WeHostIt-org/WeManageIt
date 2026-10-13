// Calls mailcow's API (https://mailcow.github.io/mailcow-dockerized-docs/third_party/third_party-api/)
// with the connection's address and read-write API key.

export type Ctx = { connection: { url: string; apiKey: string } };
export type Row = Record<string, unknown>;

export async function api(ctx: Ctx, method: string, path: string, body?: unknown): Promise<unknown> {
  const base = String(ctx.connection.url).replace(/\/+$/, "");
  let res: Response;
  try {
    res = await fetch(`${base}/api/v1/${path}`, {
      method,
      headers: {
        "X-API-Key": ctx.connection.apiKey,
        Accept: "application/json",
        ...(body === undefined ? {} : { "Content-Type": "application/json" }),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch (e) {
    throw new Error(`Could not reach mailcow at ${base}: ${(e as Error).message}`);
  }
  const text = await res.text();
  if (res.status === 401 || res.status === 403) {
    throw new Error(
      "mailcow refused the API key. Check that it is a read-write key and that Core's address is in the key's allowed IPs.",
    );
  }
  if (!res.ok) throw new Error(`mailcow answered ${res.status} ${res.statusText}`);
  let data: unknown;
  try {
    data = text.trim() === "" ? [] : JSON.parse(text);
  } catch {
    throw new Error("mailcow did not answer with JSON. Check the address: it is the mailcow UI's address, such as https://mail.example.com.");
  }
  const one = data as Row;
  if (one && !Array.isArray(data) && (one.type === "error" || one.type === "danger")) throw new Error(message(one));
  return data;
}

// list turns mailcow's "all" answers into rows: an array, one object, or
// an empty object when there is nothing.
export function list(data: unknown): Row[] {
  if (Array.isArray(data)) return data.filter((x) => x && typeof x === "object") as Row[];
  if (data && typeof data === "object" && Object.keys(data as object).length) return [data as Row];
  return [];
}

function message(r: Row): string {
  const msg = r.msg;
  if (Array.isArray(msg)) return msg.map(String).join(" ");
  return String(msg ?? r.type ?? "mailcow reported an error");
}

// change posts a change and fails unless mailcow reports success for all
// of it. It returns mailcow's messages.
export async function change(ctx: Ctx, path: string, body: unknown): Promise<string> {
  const replies = list(await api(ctx, "POST", path, body));
  const bad = replies.filter((r) => r.type && r.type !== "success");
  if (bad.length) throw new Error(bad.map(message).join("; "));
  return replies.map(message).join("; ") || "Done";
}

export const active = (v: unknown) => (String(v) === "1" ? "Active" : "Disabled");

// date turns mailcow's Unix seconds or date strings into ISO dates.
export function date(v: unknown): string | null {
  if (v === null || v === undefined || v === "" || v === 0 || v === "0") return null;
  const n = Number(v);
  const d = Number.isFinite(n) && String(v).trim() !== "" ? new Date(n < 1e12 ? n * 1000 : n) : new Date(String(v).replace(" ", "T"));
  return isNaN(d.getTime()) ? String(v) : d.toISOString();
}


export function required(args: Row, ...names: string[]) {
  for (const n of names) {
    if (args[n] === undefined || args[n] === null || String(args[n]).trim() === "") throw new Error(`${n} is required`);
  }
}
