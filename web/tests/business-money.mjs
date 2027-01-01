// The Operations pages of the Business workspace (docs/BUSINESS.md) in a real
// browser with Core's API mocked: every page at desktop and phone width, and
// what the forms send.
//
//   npm run build && npm run test:business
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

const pad = (n) => String(n).padStart(2, "0");
const day = (days) => {
  const d = new Date();
  d.setDate(d.getDate() + days);
  return [d.getFullYear(), pad(d.getMonth() + 1), pad(d.getDate())].join("-");
};
const ago = (days) =>
  new Date(Date.now() - days * 86_400_000).toISOString().slice(0, 19) + "Z";
const service = (id, name, billed, price, cost, sold, servers = false) => ({
  id,
  name,
  description: "",
  billed,
  price,
  cost,
  servers,
  sold,
  archived: false,
  revision: 1,
});
const services = [
  service("s1", "Managed Server", "month", "149.00", "61.00", "42.00", true),
  service("s2", "Offsite Backups, 1 TB", "month", "38.50", "11.00", "57.00"),
  service("s3", "Engineering Hour", "hour", "120.00", "55.00", "0.00"),
  service("s4", "Setup of a Server", "once", "240.00", "90.00", "0.00"),
];
const line = (s, quantity) => ({
  serviceId: s.id,
  name: s.name,
  billed: s.billed,
  quantity,
  price: s.price,
  cost: s.cost,
  servers: s.servers,
});
const lines = [
  line(services[0], "9.00"),
  line(services[1], "12.00"),
  line(services[3], "1.00"),
];
const sums = {
  month: "1658.76",
  year: "0.00",
  once: "220.80",
  monthCost: "681.00",
  yearCost: "0.00",
  onceCost: "90.00",
  margin: "58.95",
};
const file = (id, name) => ({
  id,
  name,
  type: "application/pdf",
  size: 48213,
  digest: "9f2c",
  by: "dana",
  at: ago(4),
});
const contract = (id, company, endsOn, state, more = {}) => ({
  id,
  companyId: "c-" + id,
  company,
  name: "Managed Hosting Agreement",
  startsOn: day(-320),
  endsOn,
  lines,
  discount: "8.00",
  hours: 20,
  uptime: "99.9",
  replyUrgent: "1 hour",
  replyNormal: "8 working hours",
  covered: ["a1"],
  notes: "They pay by bank transfer.",
  revision: 3,
  sums,
  monthly: "1658.76",
  state,
  usedMinutes: 1410,
  quoteId: "",
  quote: "",
  renewsId: "",
  paid: "9.00",
  ...more,
});
const contracts = [
  contract("k1", "Tallpine Outfitters", day(45), "renewal"),
  contract("k2", "Kestrel Robotics", "", "active", {
    usedMinutes: 300,
    quoteId: "q3",
    quote: "Q-1039",
  }),
];
const quote = (id, number, name, state, more = {}) => ({
  id,
  number,
  companyId: "c-k1",
  contactId: "",
  dealId: "",
  renewsId: "",
  name,
  intro: "Thank you for another good year.",
  lines,
  discount: "8.00",
  startsOn: day(46),
  months: 12,
  hours: 20,
  validUntil: day(30),
  revision: 2,
  company: "Tallpine Outfitters",
  contact: "Riley Stone",
  email: "riley@example.com",
  sums,
  state,
  correctsId: "",
  corrects: "",
  over: false,
  approver: "",
  approvedBy: "",
  approvedAt: null,
  approvalNote: "",
  digest: "",
  sentAt: null,
  sentBy: "",
  sentTo: "",
  openedAt: null,
  closedAt: null,
  answeredBy: "",
  answeredFrom: "",
  orderNumber: "",
  answerNote: "",
  contractId: "",
  asking: false,
  createdBy: "dana",
  createdAt: ago(3),
  ...more,
});
const quotes = [
  quote("q1", "", "Renewal of managed hosting", "draft"),
  quote("q2", "Q-1041", "Two more servers", "sent", {
    sentAt: ago(2),
    sentBy: "dana",
    sentTo: "riley@example.com",
    openedAt: ago(1),
    asking: true,
    digest: "5be1c0a97d3f42ab88",
  }),
  quote("q3", "Q-1039", "Managed hosting for 12 months", "accepted", {
    company: "Kestrel Robotics",
    sentAt: ago(40),
    sentBy: "dana",
    closedAt: ago(38),
    answeredBy: "Noor Haddad",
    contractId: "k2",
  }),
];
const page = (q) => ({
  ...q,
  paper: {
    number: q.number,
    name: q.name,
    sender: "Cedar Loop Hosting",
    senderAddress: "18 Harbour Street\nToronto, Canada",
    company: q.company,
    legalName: "",
    address: "",
    contact: q.contact,
    date: day(0),
    validUntil: q.validUntil,
    intro: q.intro,
    startsOn: q.startsOn,
    months: q.months,
    hours: q.hours,
    lines: lines.map((l) => ({ ...l, total: "" })),
    discount: q.discount,
    month: sums.month,
    year: sums.year,
    once: sums.once,
    currency: "CAD",
    terms: "Managed Hosting Terms, Version 4",
    termsBody: "",
    replaces: "",
  },
  talk: q.asking
    ? [
        {
          ours: false,
          name: "Riley Stone",
          body: "Can we start two weeks later?",
          at: ago(1),
        },
      ]
    : [],
  canAnswer: false,
  canMail: true,
  costs: true,
  leastMargin: 40,
  mostDiscount: "10.00",
});
const item = (name, quantity, price, received = 0, partId = "") => ({
  partId,
  name,
  quantity,
  price,
  received,
});
const order = (id, number, why, state, more = {}) => ({
  id,
  number,
  supplierId: "v1",
  supplier: "Northgate Hardware",
  why,
  lines: [item("NVMe Disk 3.84 TB", 6, "412.00"), item("Drive Caddy", 6, "18")],
  revision: 1,
  total: "2580.00",
  state,
  personId: "p3",
  by: "Sam Okafor",
  approver: "",
  decidedBy: "",
  answer: "",
  askedOn: day(-4),
  orderedOn: "",
  expectedOn: "",
  receivedOn: "",
  mine: false,
  canAnswer: false,
  bill: "none",
  ...more,
});
const orders = [
  order("o1", "", "Two hosts are out of space", "asked", {
    approver: "Dana Whitfield",
    canAnswer: true,
  }),
  order("o2", "", "Spare switches", "approved", {
    decidedBy: "Dana Whitfield",
  }),
  order("o3", "PO-315", "Replacement disks", "ordered", {
    orderedOn: day(-2),
    expectedOn: day(3),
    lines: [
      item("NVMe Disk 3.84 TB", 6, "412.00", 2),
      item("Drive Caddy", 6, "18"),
    ],
  }),
];
const bill = (id, number, check, more = {}) => ({
  id,
  number,
  supplierId: "v1",
  supplier: "Northgate Hardware",
  orderId: "o3",
  order: "PO-315",
  amount: "2580.00",
  tax: "335.40",
  billedOn: day(-1),
  payBy: day(29),
  revision: 1,
  file: null,
  state: "new",
  check,
  ordered: "2580.00",
  before: "0.00",
  more: "",
  copyOf: "",
  reason: "",
  decidedBy: "",
  files: [file("f1", "invoice.pdf")],
  addedOn: day(0),
  addedBy: "dana",
  ...more,
});
const answer = (supplierId, supplier, prices, total, more = {}) => ({
  supplierId,
  supplier,
  email: "",
  prices,
  total,
  days: total ? 4 : null,
  validUntil: total ? day(20) : "",
  note: "",
  answeredAt: total ? ago(1) : null,
  answeredBy: "",
  lowest: false,
  ...more,
});
const part = (id, name, count, keep, more = {}) => ({
  id,
  name,
  place: "Toronto Rack Room",
  keep,
  price: "412.00",
  supplierId: "v1",
  supplier: "Northgate Hardware",
  count,
  revision: 1,
  low: count < keep,
  orderId: "",
  order: "",
  onOrder: 0,
  ...more,
});
const parts = [
  part("r1", "NVMe Disk 3.84 TB", 1, 4, {
    orderId: "o3",
    order: "PO-315",
    onOrder: 4,
  }),
  part("r2", "Memory Module 64 GB", 2, 6),
  part("r3", "Patch Cable 2 m", 60, 20, { price: "3.20" }),
];
const expense = (id, about, amount, state, more = {}) => ({
  id,
  category: "Meals",
  about,
  amount,
  spentOn: day(-6),
  people: 1,
  companyId: "",
  company: "",
  revision: 1,
  receipt: null,
  personId: "p3",
  person: "Sam Okafor",
  over: "0.00",
  state,
  decidedBy: "",
  decidedFor: "",
  answer: "",
  paidOn: "",
  files: [file("f-" + id, "receipt.pdf")],
  mine: false,
  canAnswer: false,
  ...more,
});
const spending = {
  orders: { prefix: "PO-", next: 319 },
  prices: { prefix: "PR-", next: 25 },
  over: "500.00",
  approverId: "",
  limits: [
    { category: "Travel", most: "300.00", person: false },
    { category: "Meals", most: "60.00", person: true },
  ],
  receiptFrom: "25.00",
  currency: "CAD",
  revision: 7,
};
const settings = {
  sender: "Cedar Loop Hosting",
  senderAddress: "18 Harbour Street",
  series: { prefix: "Q-", next: 1042 },
  termsId: "y1",
  validDays: 30,
  mostDiscount: "10.00",
  leastMargin: 40,
  approverId: "",
  currency: "CAD",
  terms: [{ id: "y1", name: "Managed Hosting Terms, Version 4" }],
  revision: 4,
};
const company = (id, name) => ({
  id,
  name,
  kind: "customer",
  people: [
    { id: "n1", name: "Riley Stone", title: "Owner", email: "r@example.com" },
  ],
});
const companies = [
  company("c-k1", "Tallpine Outfitters"),
  company("c-k2", "Kestrel Robotics"),
];
const all = {
  customers: "manage",
  people: "manage",
  contracts: "manage",
  purchasing: "manage",
  work: true,
  build: true,
  hr: true,
  self: "p2",
  leads: true,
  owners: [],
};
let me = all,
  list = orders;
const asset = (id, name) => ({
  id,
  key: "server/" + id,
  kind: "server",
  name,
  health: "ok",
  location: "Toronto",
});
const app = await mockApp({
  "/business": () => me,
  "/business/people": { people: [] },
  "/business/companies": { companies, total: 2 },
  "/business/companies/c-k1": companies[0],
  "/business/companies/c-k1/links": {
    assets: [asset("a1", "store-web-01"), asset("a2", "store-db-01")],
    hidden: 0,
  },
  "/business/deals": {
    deals: [],
    currency: "CAD",
    chances: {},
    suggested: null,
  },
  "/business/services": { services, currency: "CAD", costs: true },
  "POST /business/services": services[0],
  "/business/quotes/settings": settings,
  "PUT /business/quotes/settings": settings,
  "/business/contracts": { contracts, currency: "CAD" },
  "/business/contracts/k1": {
    ...contracts[0],
    currency: "CAD",
    files: [file("f0", "Quote Q-0988.pdf")],
    measured: "99.97",
    met: 41,
    missed: 2,
    next: "",
  },
  "PUT /business/contracts/k1": {},
  "/business/quotes": { quotes, currency: "CAD" },
  "POST /business/quotes": page(quotes[0]),
  "/business/quotes/q1": page(quotes[0]),
  "PUT /business/quotes/q1": page(quotes[0]),
  "POST /business/quotes/q1/ask": page(quotes[0]),
  "POST /business/quotes/q1/send": {
    url: "https://wmi.example/public/quote/abc",
    mailed: true,
  },
  "/business/quotes/q2": page(quotes[1]),
  "POST /business/quotes/q2/reply": page(quotes[1]),
  "POST /business/quotes/q2/close": page(quotes[1]),
  "/business/spending": spending,
  "PUT /business/spending": spending,
  "/business/orders": () => ({
    orders: list,
    suppliers: [
      { id: "v1", name: "Northgate Hardware" },
      { id: "v2", name: "Maple IT Supply" },
    ],
    parts: parts.map(({ id, name }) => ({ id, name })),
    currency: "CAD",
    over: "500.00",
    approver: "Alex Fournier",
  }),
  "POST /business/orders": orders[0],
  "POST /business/orders/o1/answer": orders[1],
  "POST /business/orders/o2/place": orders[2],
  "POST /business/orders/o3/receive": orders[2],
  "/business/suppliers": {
    suppliers: [
      {
        id: "v1",
        name: "Northgate Hardware",
        terms: 30,
        days: 4,
        orders: 6,
        ordered: "15460.00",
        notes: "Disks and memory",
      },
    ],
    currency: "CAD",
  },
  "/business/bills": {
    bills: [
      bill("b1", "NG-20418", "match"),
      bill("b2", "HC-1207", "more", { more: "50.00", amount: "2630.00" }),
      bill("b3", "NG-20418", "copy", { copyOf: day(-1) }),
    ],
    currency: "CAD",
  },
  "POST /business/bills": bill("b4", "NG-9", "match"),
  "POST /business/bills/b2/answer": {},
  "POST /business/bills/b3/answer": {},
  "/business/price-requests": {
    requests: [
      {
        id: "z1",
        number: "PR-24",
        lines: [item("NVMe Disk", 6), item("Drive Caddy", 6)],
        note: "",
        answerBy: day(5),
        state: "open",
        orderId: "",
        by: "dana",
        askedOn: day(-3),
        answers: [
          answer("v1", "Northgate Hardware", ["412.00", "18.00"], "2580.00"),
          answer("v2", "Maple IT Supply", ["398.00", "21.00"], "2514.00", {
            lowest: true,
            answeredBy: "dana",
          }),
          answer("v3", "Citadel Parts", ["", ""], ""),
        ],
      },
    ],
    currency: "CAD",
    canMail: true,
  },
  "POST /business/price-requests": {
    request: {},
    links: [
      {
        supplierId: "v1",
        supplier: "Northgate Hardware",
        url: "https://wmi.example/public/prices/abc",
        mailed: false,
      },
    ],
  },
  "POST /business/price-requests/z1/order": { id: "o2" },
  "POST /business/price-requests/z1/prices": {},
  "/business/parts": { parts, value: "1428.00", low: 2, currency: "CAD" },
  "/business/parts/r2": {
    ...parts[1],
    log: [
      {
        what: "used",
        change: -2,
        asset: "store-db-01",
        company: "Tallpine Outfitters",
        order: "",
        note: "",
        by: "sam",
        at: ago(2),
      },
    ],
  },
  "POST /business/parts": parts[0],
  "POST /business/parts/count": {},
  "POST /business/parts/r3/use": parts[2],
  "/inventory/assets": { items: [asset("a1", "store-web-01")], total: 1 },
  "/business/expenses": {
    expenses: [
      expense("e1", "Dinner with Tallpine", "68.40", "asked", {
        over: "8.40",
        canAnswer: true,
        company: "Tallpine Outfitters",
      }),
      expense("e2", "Train to Ottawa", "112.00", "approved", {
        category: "Travel",
        decidedBy: "Dana Whitfield",
      }),
      expense("e3", "Cable tester", "44.10", "asked", {
        mine: true,
        person: "Dana Whitfield",
      }),
    ],
    currency: "CAD",
    limits: spending.limits,
    receiptFrom: "25.00",
    approver: "Alex Fournier",
    claims: true,
    toPay: "112.00",
  },
  "POST /business/expenses": {},
  "POST /business/expenses/e1/answer": {},
  "POST /business/expenses/paid": {},
});
const at = (name, query = "") =>
  "#Business%20" + encodeURIComponent(name) + (query && "?" + query);
const sent = (path) => app.calls.findLast((c) => c.path === path)?.body;
const shown = (scope, name) => scope.getByRole("button", { name, exact: true });
/** done waits until the app has sent something to a path. */
async function done(path) {
  for (let i = 0; i < 100; i++) {
    const body = sent(path);
    if (body !== undefined && body !== null) return body;
    await new Promise((r) => setTimeout(r, 50));
  }
  assert.fail("Nothing was sent to " + path);
}
/** form fills and saves a dialog that `open` opens, and gives what it sent. */
async function form(p, open, fill, save, path) {
  await open.click();
  const dialog = p.getByRole("dialog");
  await fill(dialog);
  await shown(dialog, save).click();
  await dialog.waitFor({ state: "detached" });
  return done(path);
}
/** choose picks an option of a searchable box. */
async function choose(p, box, name) {
  await box.click();
  await p.getByRole("option", { name }).first().click();
}
const pages = {
  contracts: [at("contracts"), "Contracts"],
  contract: [at("contracts", "contract=k1"), "Tallpine Outfitters"],
  "contract-servers": [
    at("contracts", "contract=k1&tab=cover"),
    "Tallpine Outfitters",
  ],
  "contract-levels": [
    at("contracts", "contract=k1&tab=levels"),
    "Tallpine Outfitters",
  ],
  "contract-files": [
    at("contracts", "contract=k1&tab=files"),
    "Tallpine Outfitters",
  ],
  quotes: [at("quotes"), "Quotes"],
  "quote-draft": [at("quotes", "quote=q1"), "Renewal of managed hosting"],
  "quote-sent": [at("quotes", "quote=q2"), "Quote Q-1041"],
  services: [at("service catalogue"), "Service Catalogue"],
  orders: [at("purchasing"), "Purchasing"],
  bills: [at("purchasing", "view=bills"), "Purchasing"],
  prices: [at("purchasing", "view=prices"), "Purchasing"],
  suppliers: [at("purchasing", "view=suppliers"), "Purchasing"],
  stock: [at("stock"), "Stock"],
  expenses: [at("expenses"), "Expenses"],
};
const only = process.env.WMI_ONLY;
try {
  await Promise.all(
    [0, 1, 2].map(async (lane) => {
      for (const [i, [name, [hash, title]]] of Object.entries(
        pages,
      ).entries()) {
        if (i % 3 !== lane || (only && only !== name)) continue;
        const p = await app.open(hash);
        await p
          .getByRole("heading", { name: title, level: 1 })
          .waitFor({ timeout: 8000 });
        await app.shoot(p, "money-" + name);
        await p.context().close();
        await app.narrow(hash);
      }
    }),
  );

  // A quote is saved before it is sent, and a high discount asks first.
  let p = await app.open(at("quotes", "quote=q1"));
  await p.getByText("$1,658.76").first().waitFor();
  await p.getByLabel("Quantity of Managed Server").fill("10");
  // 10 × 149 + 12 × 38.50 = 1952, less 8%.
  await p.getByText("$1,795.84").first().waitFor();
  await p.getByLabel(/^Discount/).fill("15");
  await p.getByText("Needs Approval", { exact: true }).waitFor();
  await shown(p, "Ask for Approval").click();
  await done("/business/quotes/q1");
  assert.equal(sent("/business/quotes/q1").discount, "15");
  assert.equal(sent("/business/quotes/q1").lines[0].quantity, "10");
  assert.equal(sent("/business/quotes/q1").revision, 2);
  await p.getByText("The discount was sent for approval.").waitFor();
  await shown(p, "Send Quote").click();
  let dialog = p.getByRole("dialog");
  assert.equal(
    await dialog.getByLabel(/^Email Address/).inputValue(),
    "riley@example.com",
  );
  await app.shoot(p, "money-send");
  await shown(dialog, "Send Quote").click();
  await p.getByRole("dialog", { name: "The Quote Is Out" }).waitFor();
  assert.equal(
    await p.getByLabel("Private Address").last().inputValue(),
    "https://wmi.example/public/quote/abc",
  );
  await p.context().close();

  // An answer that came by phone, and a question on their page.
  p = await app.open(at("quotes", "quote=q2"));
  await form(
    p,
    shown(p, "Answer"),
    (d) => d.getByLabel(/^Answer/).fill("Yes, on the 15th."),
    "Send Answer",
    "/business/quotes/q2/reply",
  );
  const closed = await form(
    p,
    shown(p, "Record an Answer"),
    async (d) => {
      await d.getByLabel(/^How They Accepted/).fill("By phone");
      await app.shoot(p, "money-close");
    },
    "Record Answer",
    "/business/quotes/q2/close",
  );
  assert.deepEqual(closed, {
    state: "accepted",
    name: "Riley Stone",
    orderNumber: "",
    note: "By phone",
  });
  await p.context().close();

  // The renewal starts the day after, with the same services.
  p = await app.open(at("contracts", "contract=k1"));
  await shown(p, "Edit").click();
  await app.shoot(p, "money-contract-form");
  await p.keyboard.press("Escape");
  await shown(p, "Quote the Renewal").click();
  const renewal = await done("/business/quotes");
  assert.equal(renewal.renewsId, "k1");
  assert.equal(renewal.startsOn, day(46));
  assert.equal(renewal.lines.length, 3);
  await p.context().close();
  p = await app.open(at("contracts", "contract=k1&tab=cover"));
  const covered = await form(
    p,
    shown(p, "Choose Servers"),
    (d) => d.getByRole("checkbox", { name: /store-db-01/ }).check(),
    "Save",
    "/business/contracts/k1",
  );
  assert.deepEqual(covered.covered, ["a1", "a2"]);
  await p.context().close();

  // The catalogue, with how quotes are numbered.
  p = await app.open(at("service catalogue"));
  const added = await form(
    p,
    shown(p, "Add Service"),
    async (d) => {
      await d.getByLabel(/^Name/).fill("Firewall");
      await d.getByLabel(/^Price/).fill("45");
      await app.shoot(p, "money-service-form");
    },
    "Add Service",
    "/business/services",
  );
  assert.equal(added.price, "45");
  const numbers = await form(
    p,
    shown(p, "Numbers and Terms"),
    async (d) => {
      await d.getByLabel(/^Discount That Needs Approval/).fill("12.5");
      await app.shoot(p, "money-numbers");
    },
    "Save",
    "/business/quotes/settings",
  );
  assert.equal(numbers.mostDiscount, "12.5");
  assert.equal(numbers.revision, 4);
  await p.context().close();

  // Purchases: ask, approve, order and receive.
  p = await app.open(at("purchasing"));
  const asked = await form(
    p,
    shown(p, "Request a Purchase"),
    async (d) => {
      await d.getByLabel("Item 1", { exact: true }).fill("Label printer");
      await d.getByLabel(/^Quantity of/).fill("2");
      await d.getByLabel(/^Price of/).fill("290");
      await d.getByLabel(/^Why/).fill("The old one broke");
      await d.getByText(/It needs approval from Alex Fournier/).waitFor();
      await app.shoot(p, "money-order-form");
    },
    "Send Request",
    "/business/orders",
  );
  assert.deepEqual(asked.lines, [item("Label printer", 2, "290")]);
  await shown(p, "Review Two hosts are out of space").click();
  await app.shoot(p, "money-order");
  await shown(p.getByRole("dialog"), "Approve").click();
  assert.equal((await done("/business/orders/o1/answer")).approve, true);
  await p.getByText("The purchase is approved.").first().waitFor();
  await p.keyboard.press("Escape");
  await form(
    p,
    shown(p, "Mark ordered Spare switches"),
    (d) => d.getByLabel(/^Expected On/).fill(day(9)),
    "Mark Ordered",
    "/business/orders/o2/place",
  );
  assert.equal(sent("/business/orders/o2/place").supplierId, "v1");
  const received = await form(
    p,
    shown(p, "Receive PO-315"),
    async (d) => {
      await d.getByLabel(/^Drive Caddy/).fill("0");
      await app.shoot(p, "money-receive");
    },
    "Receive",
    "/business/orders/o3/receive",
  );
  assert.deepEqual(received.received, [4, 0]);
  const rules = await form(
    p,
    shown(p, "Spending Rules"),
    async (d) => {
      await d.getByLabel("Limit for Meals").fill("75");
      await app.shoot(p, "money-rules");
    },
    "Save Rules",
    "/business/spending",
  );
  assert.equal(rules.limits[1].most, "75");
  assert.equal(rules.orders.next, 319);
  await p.context().close();

  // Bills: more than was ordered needs a reason, a copy is set aside.
  p = await app.open(at("purchasing", "view=bills"));
  const approved = await form(
    p,
    shown(p, "Review HC-1207"),
    async (d) => {
      await d.getByLabel(/^Why You Approve More/).fill("Freight");
      await app.shoot(p, "money-bill");
    },
    "Save Answer",
    "/business/bills/b2/answer",
  );
  assert.deepEqual(approved, { state: "approved", reason: "Freight" });
  const aside = await form(
    p,
    shown(p, "Review NG-20418").last(),
    (d) => d.getByText(/Paying both pays twice/).waitFor(),
    "Set Aside",
    "/business/bills/b3/answer",
  );
  assert.equal(aside.state, "aside");
  await shown(p, "Add Bill").click();
  await app.shoot(p, "money-bill-form");
  await p.context().close();

  // Price requests: one line for each thing, the links shown once.
  p = await app.open(at("purchasing", "view=prices"));
  await shown(p, "Ask for Prices").click();
  dialog = p.getByRole("dialog");
  await dialog.getByLabel(/^What You Need/).fill("6 NVMe disk\nLabel tape");
  await dialog.getByRole("checkbox", { name: "Northgate Hardware" }).check();
  await app.shoot(p, "money-ask");
  await shown(dialog, "Ask Suppliers").click();
  await p
    .getByRole("dialog", { name: "The Suppliers Were Asked" })
    .getByText(/Send this address yourself/)
    .waitFor();
  assert.deepEqual(
    sent("/business/price-requests").lines.map((l) => [l.quantity, l.name]),
    [
      [6, "NVMe disk"],
      [1, "Label tape"],
    ],
  );
  await shown(p.getByRole("dialog"), "Done").click();
  const typed = await form(
    p,
    shown(p, "Enter prices of Citadel Parts"),
    async (d) => {
      await d.getByLabel(/^NVMe Disk/).fill("405");
      await app.shoot(p, "money-type");
    },
    "Save Prices",
    "/business/price-requests/z1/prices",
  );
  assert.deepEqual(typed.prices, ["405", ""]);
  assert.equal(typed.days, null);
  await shown(p, "Order from Maple IT Supply").click();
  assert.equal(
    (await done("/business/price-requests/z1/order")).supplierId,
    "v2",
  );
  await p.getByRole("dialog", { name: "Purchase" }).waitFor();
  await p.context().close();

  // Stock: count, use for a server, and order more.
  p = await app.open(at("stock"));
  const counted = await form(
    p,
    shown(p, "Count Stock"),
    async (d) => {
      await d.getByLabel(/^Patch Cable/).fill("55");
      await app.shoot(p, "money-count");
    },
    "Save Count",
    "/business/parts/count",
  );
  assert.deepEqual(counted.counts, [{ id: "r3", was: 60, count: 55 }]);
  const used = await form(
    p,
    shown(p, "Use a Part"),
    async (d) => {
      await choose(p, d.getByLabel(/^Part/), /Patch Cable/);
      await choose(p, d.getByLabel(/^For Which Server/), /store-web-01/);
      await app.shoot(p, "money-use");
    },
    "Take From Stock",
    "/business/parts/r3/use",
  );
  assert.equal(used.assetId, "a1");
  assert.equal(used.count, 1);
  await shown(p, "Memory Module 64 GB").click();
  await p.getByText(/Used for store-db-01/).waitFor();
  await app.shoot(p, "money-part");
  await shown(p.getByRole("dialog"), "Done").click();
  await shown(p, "Order more Memory Module 64 GB").click();
  await p.getByRole("dialog", { name: "Request a Purchase" }).waitFor();
  assert.equal(
    await p.getByLabel("Item 1", { exact: true }).inputValue(),
    "Memory Module 64 GB",
  );
  await p.context().close();

  // Expenses: a claim over its limit can be sent; answers and payment.
  p = await app.open(at("expenses"));
  const claim = await form(
    p,
    shown(p, "Claim an Expense"),
    async (d) => {
      await d.getByLabel("Receipt", { exact: true }).setInputFiles({
        name: "dinner.pdf",
        mimeType: "application/pdf",
        buffer: Buffer.from("%PDF-1.4"),
      });
      await d.getByLabel(/^What It Was For/).fill("Team dinner");
      await d.getByLabel(/^Category/).selectOption("Meals");
      await d.getByLabel(/^For How Many People/).fill("2");
      await d.getByLabel(/^Amount/).fill("130");
      await d.getByText("$10 Over the Limit for Meals").waitFor();
      await app.shoot(p, "money-claim");
    },
    "Send Claim",
    "/business/expenses",
  );
  assert.equal(claim.people, 2);
  assert.equal(claim.receipt.name, "dinner.pdf");
  assert.equal(atob(claim.receipt.file), "%PDF-1.4");
  await shown(p, "Approve Dinner with Tallpine").click();
  assert.equal((await done("/business/expenses/e1/answer")).approve, true);
  const paid = await form(
    p,
    shown(p, "Mark as Paid"),
    () => app.shoot(p, "money-paid"),
    "Mark as Paid",
    "/business/expenses/paid",
  );
  assert.deepEqual(paid.ids, ["e2"]);
  await p.context().close();

  // Someone with no right asks for purchases and claims, and sees no bills.
  me = { ...all, customers: "", people: "", contracts: "", purchasing: "" };
  list = [];
  p = await app.open(at("purchasing"));
  await p.getByText("No Purchases Yet").waitFor();
  assert.equal(await shown(p, "Bills").count(), 0);
  assert.equal(await shown(p, "Spending Rules").count(), 0);
  await p.context().close();
  for (const [name, title] of [
    ["contracts", "You Cannot See Contracts"],
    ["quotes", "You Cannot See Quotes"],
    ["service catalogue", "You Cannot See the Service Catalogue"],
    ["stock", "You Cannot See Stock"],
  ]) {
    p = await app.open(at(name));
    await p.getByText(title).waitFor();
    await p.context().close();
  }
  assert.deepEqual(
    [...app.missing].filter((x) => x.includes("/business")),
    [],
  );
  console.log("Business, Operations: passed");
} finally {
  await app.close();
}
