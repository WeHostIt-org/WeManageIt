// Handlers for the browser suite's fixture plugin. They call the
// in-process stand-in that web/tests/plugins.mjs serves.
type Ctx = {
  connection: { url: string; apiKey: string };
  wmi: { listEnvironments: () => Promise<unknown[]> };
};
type Row = Record<string, unknown>;

async function call(ctx: Ctx, method: string, path: string, body?: unknown) {
  const res = await fetch(`${ctx.connection.url}/${path}`, {
    method,
    headers: {
      "X-API-Key": ctx.connection.apiKey,
      "Content-Type": "application/json",
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 401) throw new Error("The service refused the API key");
  if (!res.ok) throw new Error(`The service answered ${res.status}`);
  return await res.json();
}

// status also counts WeManageIt's servers through the operation the
// manifest declares.
export async function status(_: Row, ctx: Ctx) {
  const servers = (await ctx.wmi.listEnvironments()).length;
  return {
    ...(await call(ctx, "GET", "status")),
    servers: `${servers} server${servers === 1 ? "" : "s"}`,
  };
}

export async function mailboxes(_: Row, ctx: Ctx) {
  return ((await call(ctx, "GET", "mailboxes")) as Row[]).map((m) => ({
    username: m.username,
    name: m.name,
    status: m.active ? "Active" : "Disabled",
  }));
}

export async function setMailbox(args: Row, ctx: Ctx) {
  const on = args.active === "1";
  await call(ctx, "POST", "mailboxes/active", {
    username: args.username,
    active: on,
  });
  return { message: `${args.username} is ${on ? "active" : "disabled"}` };
}

export async function deleteMailbox(args: Row, ctx: Ctx) {
  await call(ctx, "POST", "mailboxes/delete", { username: args.username });
  return { message: `Deleted ${args.username}` };
}

export async function exportCsv(args: Row, ctx: Ctx) {
  const domain = String(args.domain ?? "");
  const rows = ((await call(ctx, "GET", "mailboxes")) as Row[]).filter(
    (m) => !domain || String(m.username).endsWith("@" + domain),
  );
  return {
    text: ["address,name", ...rows.map((m) => `${m.username},${m.name}`)].join(
      "\n",
    ),
  };
}
