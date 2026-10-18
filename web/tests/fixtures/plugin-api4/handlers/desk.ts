// Fixture Desk: an example plugin API 4 integration. Its "service" is the
// plugin's own storage, one dataset per connection, so it runs offline in
// Core's tests, the browser suite and previews. A real integration (such
// as WHMCS) keeps these handler shapes and calls its service instead.

type Message = { n: number; from: string; text: string; at: string; attached?: boolean };
type Ticket = { id: string; seq: number; subject: string; clientId: string; status: string; opened: string; messages: Message[] };
type Invoice = { id: string; clientId: string; total: number; status: string; due: string; paidAt?: string };
type Client = { id: string; name: string; email: string; since: string; services: string[] };
type Order = { id: string; clientId: string; product: string; quantity: number; total: number; status: string };
type Desk = { clients: Client[]; invoices: Invoice[]; tickets: Ticket[]; orders: Order[]; seq: number };
type Store = {
  get(key: string): Promise<{ value: unknown; version: number } | null>;
  put(key: string, value: unknown, o?: { version?: number }): Promise<{ version: number }>;
};
type Ctx = { connection: Record<string, unknown>; connectionId: string; store: Store };

const HOUR = 3600_000;
const prices: Record<string, number> = { "vps-small": 12, "vps-large": 48 };
const iso = (ms: number) => new Date(ms).toISOString();
const key = (ctx: Ctx) => "desk/" + (ctx.connectionId || "default");

async function load(ctx: Ctx): Promise<{ desk: Desk; version: number }> {
  const item = await ctx.store.get(key(ctx));
  if (!item) return { desk: { clients: [], invoices: [], tickets: [], orders: [], seq: 0 }, version: 0 };
  return { desk: item.value as Desk, version: item.version };
}

// change applies a change with compare-and-set, trying again when another
// handler changed the dataset first.
async function change<T>(ctx: Ctx, fn: (d: Desk) => T): Promise<T> {
  for (let i = 0; ; i++) {
    const { desk, version } = await load(ctx);
    const out = fn(desk);
    try {
      await ctx.store.put(key(ctx), desk, { version });
      return out;
    } catch (e) {
      if (i > 4) throw e;
    }
  }
}

const clientName = (d: Desk, id: string) => d.clients.find((c) => c.id === id)?.name ?? id;

export const status = async (_: unknown, ctx: Ctx) => {
  const { desk } = await load(ctx);
  return { ok: true, instance: ctx.connection.instance, clients: desk.clients.length };
};

// seed loads demo data relative to now: an overdue invoice and a ticket
// waiting three hours for a reply.
export async function seed(_: unknown, ctx: Ctx) {
  const now = Date.now();
  await change(ctx, (d) => {
    d.clients = [
      { id: "c1", name: "Ada Hosting", email: "billing@ada.example", since: iso(now - 400 * 24 * HOUR), services: ["vps-small", "domain ada.example"] },
      { id: "c2", name: "Brook Studio", email: "ops@brook.example", since: iso(now - 90 * 24 * HOUR), services: ["vps-large"] },
    ];
    d.invoices = [];
    for (let m = 5; m >= 0; m--) {
      const month = new Date(now);
      month.setUTCDate(1);
      month.setUTCMonth(month.getUTCMonth() - m);
      d.invoices.push({ id: `inv-${6 - m}`, clientId: m % 2 ? "c1" : "c2", total: 40 + m * 15, status: "Paid", due: month.toISOString(), paidAt: month.toISOString() });
    }
    d.invoices.push({ id: "inv-7", clientId: "c2", total: 48, status: "Unpaid", due: iso(now - 3 * 24 * HOUR) });
    d.tickets = [
      { id: "t1", seq: 1, subject: "Invoice question", clientId: "c1", status: "Answered", opened: iso(now - 30 * HOUR), messages: [
        { n: 1, from: "Ada Hosting", text: "Why did my invoice change?", at: iso(now - 30 * HOUR) },
        { n: 2, from: "Support", text: "The domain renewed this month.", at: iso(now - 29 * HOUR) },
      ] },
      { id: "t2", seq: 2, subject: "Server unreachable", clientId: "c2", status: "Open", opened: iso(now - 3 * HOUR), messages: [
        { n: 1, from: "Brook Studio", text: "Our VPS stopped answering. Log attached.", at: iso(now - 3 * HOUR), attached: true },
      ] },
    ];
    d.orders = [];
    d.seq = 2;
  });
  return { message: "Loaded demo data for " + ctx.connection.instance };
}

export async function clients(_: unknown, ctx: Ctx) {
  const { desk } = await load(ctx);
  return desk.clients.map((c) => {
    const owed = desk.invoices.filter((i) => i.clientId === c.id && i.status !== "Paid");
    const overdue = owed.some((i) => Date.parse(i.due) < Date.now());
    return { id: c.id, name: c.name, email: c.email, status: overdue ? "Overdue" : "Active", balance: owed.reduce((a, i) => a + i.total, 0) };
  });
}

export async function client(args: { clientId: string }, ctx: Ctx) {
  const { desk } = await load(ctx);
  const c = desk.clients.find((x) => x.id === args.clientId);
  if (!c) throw new Error("There is no client " + args.clientId);
  return c;
}

export async function invoices(args: { clientId?: string }, ctx: Ctx) {
  const { desk } = await load(ctx);
  return desk.invoices.filter((i) => !args.clientId || i.clientId === args.clientId).map((i) => ({
    ...i,
    status: i.status !== "Paid" && Date.parse(i.due) < Date.now() ? "Overdue" : i.status,
  }));
}

// invoicePdf returns a file as bytes; Core sends it to the browser as a
// download.
export async function invoicePdf(args: { invoiceId: string }, ctx: Ctx) {
  const { desk } = await load(ctx);
  const i = desk.invoices.find((x) => x.id === args.invoiceId);
  if (!i) throw new Error("There is no invoice " + args.invoiceId);
  const text = `%PDF-1.4\n% Fixture invoice ${i.id}: ${i.total} USD for ${clientName(desk, i.clientId)}\n%%EOF\n`;
  return { file: { name: `${i.id}.pdf`, type: "application/pdf", bytes: new TextEncoder().encode(text) } };
}

// clientOptions gives the Tickets filter its choices (optionsFrom).
export async function clientOptions(_: unknown, ctx: Ctx) {
  const { desk } = await load(ctx);
  return desk.clients.map((c) => ({ value: c.id, label: c.name }));
}

export async function tickets(args: { status?: string; clientId?: string }, ctx: Ctx) {
  const { desk } = await load(ctx);
  return desk.tickets.filter((t) => (!args.status || t.status === args.status) && (!args.clientId || t.clientId === args.clientId)).map((t) => ({
    id: t.id,
    subject: t.subject,
    client: clientName(desk, t.clientId),
    status: t.status,
    updated: t.messages[t.messages.length - 1]?.at ?? t.opened,
  }));
}

async function findTicket(ctx: Ctx, id: string) {
  const { desk } = await load(ctx);
  const t = desk.tickets.find((x) => x.id === id);
  if (!t) throw new Error("There is no ticket " + id);
  return { desk, t };
}

export async function ticket(args: { ticketId: string }, ctx: Ctx) {
  const { desk, t } = await findTicket(ctx, args.ticketId);
  return { subject: t.subject, client: clientName(desk, t.clientId), status: t.status, opened: t.opened };
}

export async function thread(args: { ticketId: string }, ctx: Ctx) {
  const { t } = await findTicket(ctx, args.ticketId);
  return t.messages.map((m) => ({ ...m, attached: m.attached ? "true" : "false" }));
}

// attachment returns a text file.
export async function attachment(args: { ticketId: string; n: number }, ctx: Ctx) {
  const { t } = await findTicket(ctx, args.ticketId);
  const m = t.messages.find((x) => x.n === Number(args.n) && x.attached);
  if (!m) throw new Error("That message has no attachment");
  return { file: { name: `${t.id}-${m.n}.log`, type: "text/plain", text: `${m.at} ${m.from}: connection refused on port 22\n` } };
}

export async function reply(args: { ticketId: string; message: string }, ctx: Ctx) {
  const text = String(args.message ?? "").trim();
  if (!text) throw new Error("Write the reply");
  await change(ctx, (d) => {
    const t = d.tickets.find((x) => x.id === args.ticketId);
    if (!t) throw new Error("There is no ticket " + args.ticketId);
    t.messages.push({ n: t.messages.length + 1, from: "Support", text, at: iso(Date.now()) });
    t.status = "Answered";
  });
  return { message: "Reply sent" };
}

// income is a time series for a line chart: x is a date.
export async function income(_: unknown, ctx: Ctx) {
  const { desk } = await load(ctx);
  const months = new Map<string, { month: string; paid: number; unpaid: number }>();
  for (const i of desk.invoices) {
    const d = new Date(i.due);
    const month = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1)).toISOString();
    const row = months.get(month) ?? { month, paid: 0, unpaid: 0 };
    if (i.status === "Paid") row.paid += i.total;
    else row.unpaid += i.total;
    months.set(month, row);
  }
  return [...months.values()].sort((a, b) => a.month.localeCompare(b.month));
}

// ticketCounts is a bar chart: x is a category.
export async function ticketCounts(_: unknown, ctx: Ctx) {
  const { desk } = await load(ctx);
  return ["Open", "Answered", "Closed"].map((status) => ({ status, count: desk.tickets.filter((t) => t.status === status).length }));
}

// summary is a view: blocks, including a chart block with its own rows.
export async function summary(_: unknown, ctx: Ctx) {
  const { desk } = await load(ctx);
  const open = desk.tickets.filter((t) => t.status === "Open").length;
  return {
    blocks: [
      { type: "facts", items: [
        { label: "Clients", value: desk.clients.length, format: "number" },
        { label: "Open tickets", value: open, format: "number", tone: open ? "warn" : "good" },
        { label: "Orders", value: desk.orders.length, format: "number" },
      ] },
      { type: "chart", title: "Orders by product", chart: "bar", x: "product", series: [{ key: "orders", label: "Orders" }],
        rows: Object.keys(prices).map((product) => ({ product, orders: desk.orders.filter((o) => o.product === product).length })) },
    ],
  };
}

// pollTickets is a polling event source: Core gives it the cursor it
// returned last and records the events it returns. Event IDs make events
// that repeat on every poll (a ticket still waiting) count once.
export async function pollTickets(args: { cursor?: number }, ctx: Ctx) {
  const { desk } = await load(ctx);
  const cursor = Number(args.cursor ?? 0);
  const events = [];
  for (const t of desk.tickets) {
    if (t.seq > cursor) {
      events.push({ type: "ticketOpened", id: "opened-" + t.id, key: t.id, title: `New ticket: ${t.subject}`,
        data: { ticketId: t.id, subject: t.subject, client: clientName(desk, t.clientId) } });
    }
    const last = t.messages[t.messages.length - 1];
    const waiting = last && last.from !== "Support" && t.status === "Open" ? Date.now() - Date.parse(last.at) : 0;
    if (waiting > 2 * HOUR) {
      events.push({ type: "ticketAwaitingReply", id: `awaiting-${t.id}-${last.n}`, key: t.id, title: `${t.subject} is waiting for a reply`,
        message: `${clientName(desk, t.clientId)} has waited ${Math.round(waiting / 60000)} minutes.`, data: { ticketId: t.id, waitingMinutes: Math.round(waiting / 60000) } });
    } else if (last && last.from === "Support") {
      events.push({ type: "ticketAwaitingReply", id: `answered-${t.id}-${last.n}`, key: t.id, resolve: true, message: "Answered" });
    }
  }
  for (const i of desk.invoices) {
    if (i.status !== "Paid" && Date.parse(i.due) < Date.now()) {
      events.push({ type: "invoiceOverdue", id: "overdue-" + i.id, key: i.id, title: `Invoice ${i.id} is overdue`,
        message: `${i.total} USD from ${clientName(desk, i.clientId)}`, data: { invoiceId: i.id, total: i.total } });
    }
  }
  return { events, cursor: desk.seq };
}

// webhook is an event source Core authenticates (HMAC-SHA256 of the body
// in X-Signature) before it runs: the handler only turns the service's
// payload into events.
export function webhook(args: { body: string; headers: Record<string, string> }) {
  const p = JSON.parse(args.body);
  switch (p.event) {
    case "OrderAccepted":
      return { events: [{ type: "orderAccepted", id: "order-" + p.orderId, key: p.orderId, title: `Order ${p.orderId} accepted`,
        data: { orderId: p.orderId, product: p.product, clientId: p.clientId } }] };
    case "AfterModuleCreateFailed":
      return { events: [{ type: "moduleCreateFailed", key: p.serviceId, title: `Creating service ${p.serviceId} failed`, message: p.error,
        environmentId: p.environmentId, data: { serviceId: p.serviceId, error: p.error } }] };
    case "AfterModuleCreate":
      return { events: [{ type: "moduleCreateFailed", key: p.serviceId, resolve: true, message: "Created" }] };
  }
  return { events: [], status: 202, body: { ignored: p.event ?? null } };
}

// createOrder is a Flow step: Core checks its inputs against the declared
// fields and its result against the declared outputs.
export async function createOrder(args: { clientId: string; product: string; quantity?: number }, ctx: Ctx) {
  const quantity = Number(args.quantity ?? 1);
  return await change(ctx, (d) => {
    if (!d.clients.some((c) => c.id === args.clientId)) throw new Error("There is no client " + args.clientId);
    const order = { id: "o" + (d.orders.length + 1), clientId: args.clientId, product: args.product, quantity, total: prices[args.product] * quantity, status: "Pending" };
    d.orders.push(order);
    return { orderId: order.id, total: order.total, instance: ctx.connection.instance };
  });
}

export async function acceptOrder(args: { orderId: string }, ctx: Ctx) {
  return await change(ctx, (d) => {
    const o = d.orders.find((x) => x.id === args.orderId);
    if (!o) throw new Error("There is no order " + args.orderId);
    o.status = "Accepted";
    return { orderId: o.id, status: o.status };
  });
}
