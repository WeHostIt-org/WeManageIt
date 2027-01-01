// Invoices, margin and budgets of the Business workspace (docs/BUSINESS.md) in
// a real browser with Core's API mocked: every page at desktop and phone
// width, and what the forms send.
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
const ago = (hours) => new Date(Date.now() - hours * 3_600_000).toISOString();
const month = day(0).slice(0, 7),
  first = month + "-01";
const billed = (kind, name, quantity, price, amount) => ({
  kind,
  name,
  quantity,
  price,
  amount,
});
const invoice = (id, company, more = {}) => ({
  id: "",
  companyId: "c-" + id,
  company,
  month,
  lines: [
    billed("month", "Managed Server", "9.00", "149.00", "1341.00"),
    billed(
      "hours",
      "Engineering, over the 4 included",
      "1.50",
      "120.00",
      "180.00",
    ),
    billed("discount", "Discount of 8%", "1.00", "-107.28", "-107.28"),
  ],
  services: "1233.72",
  extra: "180.00",
  total: "1413.72",
  taxName: "HST",
  tax: "13.00",
  withTax: "1597.50",
  included: 240,
  used: 330,
  check: "",
  orderNumber: "",
  state: "draft",
  message: "",
  provider: "",
  number: "",
  url: "",
  billedOn: "",
  payBy: "",
  amount: "0.00",
  open: "0.00",
  paidOn: "",
  late: 0,
  reminders: 0,
  remindedOn: "",
  sentBy: "",
  sentAt: null,
  digest: "d-" + id,
  revision: 0,
  ...more,
});
const sentOut = (id, company, number, amount, open, late, more = {}) =>
  invoice(id, company, {
    id: "i-" + id,
    state: "sent",
    provider: "quickbooks",
    number,
    url: "https://app.qbo.example/invoice?txnId=" + id,
    billedOn: day(-30 - late),
    payBy: day(late ? -late : 12),
    amount,
    open,
    late,
    sentAt: ago(900),
    sentBy: "dana",
    ...more,
  });
const drafts = [
  invoice("1", "Tallpine Outfitters", { check: "hours" }),
  invoice("2", "Brightside Media", {
    services: "462.00",
    extra: "0.00",
    total: "462.00",
    included: 0,
    used: 0,
  }),
  invoice("3", "Harbour Clinic", {
    check: "order",
    services: "894.00",
    extra: "0.00",
    total: "894.00",
    included: 0,
    used: 0,
  }),
  sentOut("4", "Copperline Games", "1042", "904.00", "904.00", 0),
];
const out = [
  sentOut("4", "Copperline Games", "1042", "904.00", "904.00", 0),
  sentOut("5", "Brightside Media", "1031", "1132.20", "1132.20", 24, {
    reminders: 1,
    remindedOn: day(-16),
  }),
  sentOut("6", "Harbour Clinic", "1019", "2010.60", "800.00", 68),
  sentOut("7", "Tallpine Outfitters", "1036", "1597.50", "0.00", 0, {
    paidOn: day(-4),
  }),
];
const settings = {
  provider: "quickbooks",
  ahead: true,
  taxes: [{ name: "HST", percent: "13.00", code: "t1" }],
  noTax: "t0",
  services: "a1",
  hours: "a2",
  other: "a1",
  bills: "a5",
  sendBills: false,
  billsFrom: "",
  remind: true,
  reminders: [
    { days: 7, subject: "Invoice {invoice}", body: "It is still open." },
    { days: 21, subject: "Invoice {invoice}, again", body: "Please pay it." },
  ],
  revision: 4,
};
const books = {
  settings,
  provider: "quickbooks",
  clientId: "ABc123",
  redirectUrl: "https://wmi.example/oauth/business",
  state: "connected",
  org: "Cedar Loop Hosting Inc.",
  message: "",
  readAt: ago(1),
  mail: true,
  currency: "CAD",
  revision: 2,
};
const list = (invoices) => ({
  month,
  invoices,
  currency: "CAD",
  provider: "quickbooks",
  state: "connected",
  message: "",
  readAt: ago(1),
  mail: true,
});
const margins = {
  month,
  companies: [
    {
      companyId: "c-1",
      company: "Tallpine Outfitters",
      income: "1413.72",
      servers: "310.40",
      services: "192.00",
      other: "0.00",
      staff: "341.00",
      minutes: 330,
      left: "570.32",
      percent: 40,
    },
    {
      companyId: "c-3",
      company: "Harbour Clinic",
      income: "894.00",
      servers: "402.10",
      services: "60.00",
      other: "112.00",
      staff: "620.00",
      minutes: 600,
      left: "-300.10",
      percent: -34,
    },
  ],
  income: "2307.72",
  cost: "2037.50",
  left: "270.22",
  unlinked: "88.20",
  missing: ["PLN"],
  currency: "CAD",
  rates: true,
  costs: true,
};
const teams = ["Infrastructure", "Support"],
  staff = [
    { id: "p1", name: "Dana Whitfield" },
    { id: "p2", name: "Priya Nair" },
  ];
const projects = {
  projects: [
    {
      id: "w1",
      name: "Move to New Servers",
      companyId: "c-3",
      company: "Harbour Clinic",
      billing: "fixed",
      price: "5000.00",
      billOn: day(10),
      done: false,
      revision: 2,
      minutes: 2520,
      bills: "5000.00",
      time: "2604.00",
      purchases: "1180.00",
      left: "1216.00",
      percent: 24,
    },
    {
      id: "w2",
      name: "New Monitoring",
      companyId: "",
      company: "",
      billing: "none",
      price: "0.00",
      billOn: "",
      done: true,
      revision: 1,
      minutes: 900,
      bills: "0.00",
      time: "930.00",
      purchases: "0.00",
      left: "-930.00",
      percent: null,
    },
  ],
  others: [{ id: "w3", name: "Website" }],
  currency: "CAD",
  rates: true,
};
const centre = (id, name, more = {}) => ({
  id,
  name,
  number: "",
  personId: "",
  person: "",
  shares: [],
  revision: 1,
  people: 0,
  staff: "0.00",
  other: "0.00",
  total: "0.00",
  ...more,
});
const centres = {
  month,
  centres: [
    centre("k1", "Hosting", {
      number: "100",
      personId: "p1",
      person: "Dana Whitfield",
      shares: [
        { team: "Infrastructure", personId: "", person: "", percent: 100 },
        { team: "", personId: "p2", person: "Priya Nair", percent: 20 },
      ],
      people: 4,
      staff: "18240.00",
      other: "9510.40",
      total: "27750.40",
    }),
    centre("", "", { staff: "640.00", total: "640.00" }),
  ],
  teams,
  people: staff,
  currency: "CAD",
  rates: true,
  missing: [],
};
const rate = (team, personId, cost, price, from = "") => ({
  team,
  personId,
  cost,
  price,
  from,
});
const budget = (id, name, more) => ({
  id,
  name,
  kind: "purchases",
  of: "",
  category: "",
  per: "year",
  amount: "36000.00",
  warn: 80,
  ahead: true,
  personId: "p1",
  person: "Dana Whitfield",
  ofName: "",
  revision: 3,
  from: day(0).slice(0, 4) + "-01-01",
  until: day(0).slice(0, 4) + "-12-31",
  spent: "31800.00",
  expected: "33900.00",
  percent: 88,
  state: "warn",
  ...more,
});
const budgets = {
  budgets: [
    budget("b1", "Hardware", {}),
    budget("b2", "Cloud and Hosting", {
      kind: "servers",
      per: "month",
      from: first,
      amount: "9500.00",
      spent: "8840.00",
      expected: "9710.00",
      percent: 93,
      state: "ahead",
    }),
    budget("b3", "Clinic Move", {
      kind: "project",
      of: "w1",
      ofName: "Move to New Servers",
      per: "once",
      amount: "3500.00",
      spent: "3784.00",
      expected: "3784.00",
      percent: 108,
      state: "over",
      from: "",
      until: "",
    }),
  ],
  currency: "CAD",
  teams,
  people: staff,
  projects: [{ id: "w1", name: "Move to New Servers" }],
  centres: [{ id: "k1", name: "Hosting" }],
  categories: ["Meals", "Travel"],
  missing: [],
  costs: true,
};
const all = {
  customers: "manage",
  people: "manage",
  contracts: "manage",
  purchasing: "manage",
  money: "manage",
  work: true,
  owners: [],
  build: true,
  hr: true,
  self: "p1",
  leads: true,
};
let me = all,
  now = books,
  drafted = list(drafts);
const app = await mockApp({
  "/business": () => me,
  "/business/companies": {
    companies: [{ id: "c-3", name: "Harbour Clinic", kind: "customer" }],
    total: 1,
  },
  "/business/invoices/drafts": () => drafted,
  "/business/invoices": () => list(out),
  "/business/books": () => now,
  "/business/books/choices": {
    income: [
      { id: "a1", name: "4000 Hosting Income" },
      { id: "a2", name: "4100 Service Income" },
    ],
    expenses: [{ id: "a5", name: "5000 Hardware" }],
    taxes: [
      { id: "t0", name: "Exempt" },
      { id: "t1", name: "HST ON" },
    ],
  },
  "PUT /business/books/settings": books,
  "PUT /business/books/app": books,
  "POST /business/books/sign-in": {
    url: "https://login.example/authorize",
  },
  "PUT /business/invoices/drafts": {},
  "POST /business/invoices/send": () => ({
    invoices: [drafts[3]],
  }),
  "POST /business/invoices/read": {},
  "/business/invoices/i-6/reminder": {
    to: "accounts@harbour.example",
    subject: "Invoice 1019 is still open",
    body: "Could you tell us when you expect to pay it?",
  },
  "POST /business/invoices/i-6/reminder": {},
  "PUT /business/invoices/i-6/paid": {},
  "/business/companies/c-6/invoice-page": {
    url: "https://wmi.example/public/invoices/abc",
    openedAt: ago(30),
  },
  "/business/margin": margins,
  "/business/projects": projects,
  "PUT /business/projects/w3": {},
  "/business/centres": centres,
  "PUT /business/centres/k1": {},
  "/business/rates": {
    rates: [
      rate("", "", "62.00", "140.00"),
      rate("Infrastructure", "", "60.00", "140.00"),
      rate("Infrastructure", "", "68.00", "150.00", "2026-01-01"),
    ],
    teams,
    people: staff,
    currency: "CAD",
  },
  "PUT /business/rates": {},
  "/business/budgets": budgets,
  "POST /business/budgets": {},
});
const at = (name, query = "") =>
  "#Business%20" + encodeURIComponent(name) + (query && "?" + query);
const shown = (scope, name) => scope.getByRole("button", { name, exact: true });
/** done waits until the app has sent something to a path. */
async function done(path) {
  for (let i = 0; i < 100; i++) {
    const body = app.calls.findLast((c) => c.path === path && c.body)?.body;
    if (body) return body;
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
  drafts: [at("invoices"), "Invoices"],
  sent: [at("invoices", "view=sent"), "Invoices"],
  owed: [at("invoices", "view=owed"), "Invoices"],
  margin: [at("margin"), "Margin"],
  projects: [at("margin", "view=projects"), "Margin"],
  centres: [at("margin", "view=centres"), "Margin"],
  budgets: [at("budgets"), "Budgets"],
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
        await app.shoot(p, "invoices-" + name);
        await p.context().close();
        await app.narrow(hash);
      }
    }),
  );

  // Drafts that are ready are chosen; one that needs a look waits.
  let p = await app.open(at("invoices"));
  await p.getByLabel("Choose Brightside Media").waitFor();
  assert.equal(await p.getByLabel("Choose Brightside Media").isChecked(), true);
  assert.equal(
    await p.getByLabel("Choose Tallpine Outfitters").isChecked(),
    false,
  );
  assert.equal(await p.getByLabel("Choose Harbour Clinic").count(), 0);
  const draft = await form(
    p,
    shown(p, "Tallpine Outfitters"),
    async (d) => {
      await d.getByLabel(/^Quantity of Engineering/).fill("1");
      // 1341 + 120 − 107.28
      await d.getByText("$1,353.72").first().waitFor();
      await shown(d, "Add Line").click();
      await d.getByLabel("Text of line 4").fill("A cable");
      await d.getByLabel("Price of A cable").fill("12.5");
      await d.getByText("$1,366.22").waitFor();
      await app.shoot(p, "invoices-draft");
    },
    "Save",
    "/business/invoices/drafts",
  );
  assert.equal(draft.month, month);
  assert.equal(draft.revision, 0);
  assert.equal(draft.lines[1].quantity, "1");
  assert.equal(draft.lines[2].price, "-107.28");
  assert.deepEqual(
    [draft.lines[3].kind, draft.lines[3].name, draft.lines[3].price],
    ["other", "A cable", "12.5"],
  );
  await p.getByLabel("Choose Tallpine Outfitters").check();
  await shown(p, "Send 2 Invoices").click();
  await shown(
    p.getByRole("alertdialog").or(p.getByRole("dialog")),
    "Send",
  ).click();
  assert.deepEqual(await done("/business/invoices/send"), {
    month,
    invoices: [
      { companyId: "c-1", digest: "d-1" },
      { companyId: "c-2", digest: "d-2" },
    ],
  });
  await p.getByText("2 Invoices went to QuickBooks.").waitFor();

  // The accounting system, its accounts and taxes.
  const kept = await form(
    p,
    shown(p, "Accounting"),
    async (d) => {
      await d.getByLabel("Bills Go To").waitFor();
      await d.getByLabel(/^Hours and Projects/).selectOption("a1");
      await shown(d, "Add Tax").click();
      await d.getByLabel("Name of tax 2").fill("GST");
      await d.getByLabel("Percent of GST").fill("5");
      await d.getByLabel(/^Send approved bills too/).check();
      await app.shoot(p, "invoices-accounting");
    },
    "Save",
    "/business/books/settings",
  );
  assert.equal(kept.provider, "quickbooks");
  assert.equal(kept.hours, "a1");
  assert.equal(kept.sendBills, true);
  assert.equal(kept.revision, 4);
  assert.deepEqual(kept.taxes[1], { name: "GST", percent: "5", code: "" });
  // Another system is signed in to with an app of your own.
  await p.route("https://login.example/**", (r) =>
    r.fulfill({ contentType: "text/html", body: "<title>Sign In</title>" }),
  );
  await shown(p, "Accounting").click();
  let dialog = p.getByRole("dialog");
  await dialog.getByLabel(/^Xero/).check();
  await dialog.getByLabel(/^Client ID/).fill("xero-id");
  await dialog.getByLabel(/^Client Secret/).fill("xero-secret");
  await app.shoot(p, "invoices-signin");
  await shown(dialog, "Sign In to Xero").click();
  assert.deepEqual(await done("/business/books/app"), {
    provider: "xero",
    clientId: "xero-id",
    clientSecret: "xero-secret",
    revision: 2,
  });
  await p.waitForURL("https://login.example/authorize");
  await p.context().close();

  // Who owes what, the longest late first, and a reminder.
  p = await app.open(at("invoices", "view=owed"));
  const rows = p.getByRole("table").getByRole("row");
  await rows.nth(1).getByText("Harbour Clinic").waitFor();
  await rows.nth(1).getByText("$800").first().waitFor();
  await p.getByText(/7 and 21 days after the date to pay/).waitFor();
  const reminded = await form(
    p,
    shown(p, "Remind Harbour Clinic"),
    async (d) => {
      await d.getByLabel(/^Subject/).fill("Invoice 1019");
      await app.shoot(p, "invoices-remind");
    },
    "Send Reminder",
    "/business/invoices/i-6/reminder",
  );
  assert.equal(reminded.to, "accounts@harbour.example");
  assert.equal(reminded.subject, "Invoice 1019");
  await rows.nth(1).getByRole("button").last().click();
  await p.getByRole("menuitem", { name: "Private Page" }).click();
  dialog = p.getByRole("dialog");
  assert.equal(
    await dialog.getByLabel("Link", { exact: true }).inputValue(),
    "https://wmi.example/public/invoices/abc",
  );
  await p.keyboard.press("Escape");
  const steps = await form(
    p,
    shown(p, "Change Reminders"),
    async (d) => {
      await shown(d, "Add Reminder").click();
      await d.getByText("35 days after the date to pay").click();
      await d.getByLabel("Days for Reminder 3").fill("45");
      await app.shoot(p, "invoices-reminders");
    },
    "Save",
    "/business/books/settings",
  );
  assert.deepEqual(
    steps.reminders.map((r) => r.days),
    [7, 21, 45],
  );
  await p.context().close();

  // A project gets a customer and a price; rates send only what changed.
  p = await app.open(at("margin", "view=projects"));
  await p.getByText("24% Left").waitFor();
  await choose(p, p.getByLabel("Add a Project From Work"), "Website");
  dialog = p.getByRole("dialog");
  await choose(p, dialog.getByLabel(/^Customer/), "Harbour Clinic");
  await dialog.getByLabel(/^Billed/).selectOption("fixed");
  await dialog.getByLabel(/^Price in CAD/).fill("1200");
  await dialog.getByLabel(/^Bill It On/).fill(day(5));
  await app.shoot(p, "invoices-project");
  await shown(dialog, "Save").click();
  assert.deepEqual(await done("/business/projects/w3"), {
    companyId: "c-3",
    billing: "fixed",
    price: "1200",
    billOn: day(5),
    done: false,
    revision: 0,
  });
  await dialog.waitFor({ state: "detached" });
  const rates = await form(
    p,
    shown(p, "Rates"),
    async (d) => {
      assert.equal(
        await d.getByLabel("Cost of Infrastructure").inputValue(),
        "68",
      );
      await d.getByLabel("Price of Infrastructure").fill("155");
      await choose(p, d.getByLabel("Add Team or Person"), "Priya Nair");
      await d.getByLabel("Cost of Priya Nair").fill("84");
      await d.getByLabel("Price of Priya Nair").fill("170");
      await app.shoot(p, "invoices-rates");
    },
    "Save Rates",
    "/business/rates",
  );
  assert.deepEqual(rates, {
    from: day(0),
    rates: [
      rate("Infrastructure", "", "68", "155", day(0)),
      rate("", "p2", "84", "170", day(0)),
    ],
  });
  await shown(p, "Cost Centres").click();
  const shares = await form(
    p,
    shown(p, "Hosting"),
    async (d) => {
      await d.getByLabel("Share of Priya Nair").fill("40");
      await choose(p, d.getByLabel("Add Team or Person"), "Support");
      await app.shoot(p, "invoices-centre");
    },
    "Save",
    "/business/centres/k1",
  );
  assert.deepEqual(
    shares.shares.map((s) => [s.team || s.personId, s.percent]),
    [
      ["Infrastructure", 100],
      ["p2", 40],
      ["Support", 100],
    ],
  );
  await p.context().close();

  // A budget.
  p = await app.open(at("budgets"));
  await p.getByText("$284 Over").waitFor();
  const planned = await form(
    p,
    shown(p, "Add Budget"),
    async (d) => {
      await d.getByLabel(/^Name/).fill("Travel of Support");
      await d.getByLabel("What Counts").selectOption("expenses");
      await d.getByLabel("Team").selectOption("Support");
      await d.getByLabel("Category").selectOption("Travel");
      await d.getByLabel(/^Amount/).fill("4000");
      await d.getByLabel("Each").selectOption("quarter");
      await choose(p, d.getByLabel(/^Answers for It/), "Priya Nair");
      await app.shoot(p, "invoices-budget");
    },
    "Save Budget",
    "/business/budgets",
  );
  assert.deepEqual(planned, {
    name: "Travel of Support",
    kind: "expenses",
    of: "Support",
    category: "Travel",
    per: "quarter",
    amount: "4000",
    warn: 80,
    ahead: true,
    personId: "p2",
    revision: 0,
  });
  await p.context().close();

  // Without an accounting system the month is a file, and a payment is noted.
  now = {
    ...books,
    settings: { ...settings, provider: "file" },
    provider: "",
    state: "off",
  };
  drafted = { ...list(drafts), provider: "file", state: "off" };
  p = await app.open(at("invoices"));
  await shown(p, "Approve 1 Invoice").waitFor();
  await shown(p, "Download as CSV").waitFor();
  await p.context().close();

  // Who may only read changes nothing, and no right shows nothing.
  me = { ...all, money: "read" };
  p = await app.open(at("invoices"));
  await shown(p, "Brightside Media").waitFor();
  assert.equal(await shown(p, "Accounting").count(), 0);
  assert.equal(await p.getByRole("checkbox").count(), 0);
  await p.context().close();
  me = { ...all, money: "" };
  for (const name of ["Invoices", "Margin", "Budgets"]) {
    p = await app.open(at(name.toLowerCase()));
    await p.getByText("You Cannot See " + name).waitFor();
    await p.context().close();
  }
  assert.deepEqual(
    [...app.missing].filter((x) => x.includes("/business")),
    [],
  );
  console.log("Business, Invoices: passed");
} finally {
  await app.close();
}
