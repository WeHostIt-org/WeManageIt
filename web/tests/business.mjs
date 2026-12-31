// The Business workspace: companies, one company, the directory, the org
// chart and one person fit a phone, and what each form sends. Run it after
// a build:
//   npm run test:business
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

/** answered does something and waits for the answer it brings. */
const answered = (page, fits, act) =>
  Promise.all([page.waitForResponse(fits), act()]);

const billing = {
  legalName: "Northwind Dental Care Inc.",
  taxNumbers: [
    {
      scheme: "ca-gst",
      number: "123456782RT0001",
      checkedAt: null,
      registered: false,
    },
    {
      scheme: "eu-de",
      number: "136695976",
      checkedAt: null,
      registered: false,
    },
  ],
  exempt: true,
  exemptReason: "Public school",
  exemptUntil: "2099-06-30",
  terms: 45,
  orderNumber: true,
  email: "bills@northwind.example",
};
const field = (id, name, kind, more = {}) => ({
  id,
  name,
  kind,
  target: "company",
  choices: [],
  inTable: false,
  required: false,
  revision: 1,
  used: 2,
  ...more,
});
const fields = [
  field("f1", "Industry", "one", {
    choices: [
      { id: "x1", name: "Health" },
      { id: "x2", name: "Retail" },
    ],
    inTable: true,
  }),
  field("f2", "Seats", "number", { inTable: true }),
  field("f3", "Services", "many", {
    choices: [
      { id: "s1", name: "Hosting" },
      { id: "s2", name: "Backups" },
      { id: "s3", name: "Phones" },
    ],
  }),
  field("f4", "Contract Folder", "link"),
  field("f5", "Shift", "text", { target: "person", inTable: true }),
];
const lists = {
  lists: [
    {
      id: "v1",
      name: "Health Customers",
      query: "field.f1=x1&kind=customer",
      shared: true,
      revision: 2,
      mine: true,
      by: "ada",
      total: 1,
    },
  ],
  atRisk: 1,
  all: 2,
};
const months = [...Array(12)].map((_, i) => {
  const m = String(i + 1).padStart(2, "0");
  return {
    since: `2026-${m}-01`,
    until: `2026-${m}-${new Date(2026, i + 1, 0).getDate()}`,
  };
});
const metric = (metric, value, of = "") => ({ metric, value, of });
const reports = {
  since: "2026-01-01",
  until: "2026-12-31",
  step: "month",
  periods: months,
  currency: "CAD",
  reports: [
    {
      report: "sales",
      values: [900, 0, 1450, 620, 0, 2100, 780, 1300, 0, 1640, 2050, 640].map(
        (v) => v.toFixed(2),
      ),
      metrics: [
        metric("agreed", "14", "23"),
        metric("won", "61"),
        metric("days", "34"),
        metric("once", "3500.50"),
      ],
    },
    {
      report: "customers",
      values: [4, 4, 5, 5, 5, 5, 5, 5, 5, 6, 6, 6].map(String),
      metrics: [
        metric("joined", "2"),
        metric("left", "0"),
        metric("health", "74"),
      ],
    },
    {
      report: "support",
      values: Array(12).fill("0"),
      metrics: [metric("reply", ""), metric("solve", ""), metric("rating", "")],
    },
    {
      report: "people",
      values: [7, 7, 7, 7, 8, 8, 8, 8, 8, 8, 8, 8].map(String),
      metrics: [
        metric("joined", "1"),
        metric("left", "0"),
        metric("stay", "3.9"),
      ],
    },
  ],
};
const mail = {
  active: false,
  every: "month",
  at: "08:00",
  zone: "UTC",
  everyone: false,
  nextAt: null,
  canMail: true,
};
const company = {
  id: "c1",
  name: "Northwind Dental",
  kind: "customer",
  website: "https://northwind.example",
  email: "hello@northwind.example",
  phone: "+1 416 555 0142",
  address: "12 Harbour Street",
  city: "Toronto",
  country: "Canada",
  ownerId: "p2",
  owner: "Dana Whitfield",
  since: "2023-04-12",
  notes: "Prefers email.\nClosed on Fridays.",
  orgId: "o1",
  archived: false,
  contacts: 2,
  fields: { f1: "x1", f2: "1250", f3: "s1,s2" },
  billing,
  revision: 3,
  updatedBy: "ada",
  updatedAt: "2026-12-30T12:00:00Z",
};
const contact = (id, name, more = {}) => ({
  id,
  companyId: "c1",
  company: company.name,
  name,
  title: "",
  email: "",
  phone: "",
  main: false,
  notes: "",
  fields: {},
  revision: 1,
  account: "",
  newsAt: null,
  member: false,
  ...more,
});
const person = (id, name, title, managerId, more = {}) => ({
  id,
  name,
  title,
  team: "Infrastructure",
  managerId,
  manager: { p1: "Alex Fournier", p2: "Dana Whitfield" }[managerId] ?? "",
  location: "Toronto",
  email: name.split(" ")[0].toLowerCase() + "@example.com",
  phone: "",
  startedOn: "2022-03-01",
  leftOn: "",
  userId: "",
  account: "",
  state: "working",
  fields: { f5: "Days" },
  revision: 1,
  ...more,
});
const people = [
  person("p1", "Alex Fournier", "Managing Director", "", { team: "" }),
  person("p2", "Dana Whitfield", "Head of Infrastructure", "p1", {
    userId: "u2",
    account: "dana",
  }),
  person("p3", "Sam Okafor", "Systems Administrator", "p2", {
    state: "leaving",
    leftOn: "2027-01-31",
  }),
  person("p4", "Priya Raman", "Network Engineer", "p2", {
    state: "starting",
    startedOn: "2027-01-11",
  }),
  person("p5", "Jo Lindqvist", "Support Lead", "p1", {
    state: "left",
    leftOn: "2026-06-30",
  }),
];
const ago = (days) =>
  new Date(Date.now() - days * 86_400_000).toISOString().slice(0, 19) + "Z";
const activity = {
  id: "a1",
  kind: "call",
  contactId: "k1",
  contact: "Maria Santos",
  body: "They want nightly backups before the move.",
  at: ago(2),
  by: "dana",
  revision: 1,
};
const deal = (id, name, stage, more = {}) => ({
  id,
  companyId: "c1",
  company: company.name,
  name,
  stage,
  value: "1200.00",
  per: "month",
  nextStep: "Call on Jan 6",
  expectedOn: "2099-02-10",
  ownerId: "p2",
  owner: "Dana Whitfield",
  notes: "",
  fields: {},
  closedAt: null,
  updatedAt: ago(1),
  revision: 4,
  ...more,
});
const deals = [
  deal("d1", "Managed Backups", "talking"),
  deal("d2", "Office Move", "quote", { value: "3500.50", per: "once" }),
  deal("d3", "Second Site", "new", {
    value: "6000.00",
    per: "year",
    expectedOn: "",
  }),
];
const health = {
  companyId: "c1",
  score: 74,
  before: 81,
  parts: [
    ["uptime", true, 30, 35, 99.71, 2],
    ["slas", true, 21, 25, 84, 25],
    ["ratings", false, 0, 20, 0, 0],
    ["requests", true, 8, 20, 3, 5],
  ].map(([part, measured, points, most, value, count]) => ({
    part,
    measured,
    points,
    most,
    value,
    count,
  })),
};
const lead = (id, name, more = {}) => ({
  id,
  name,
  person: "Kim Aldana",
  email: "kim@marlow.example",
  phone: "",
  message: "We need hosting and backups for two clinics.",
  ownerId: "p2",
  owner: "Dana Whitfield",
  source: "form",
  newsAt: ago(1),
  spam: false,
  state: "new",
  dealId: "",
  createdAt: ago(1),
  closedAt: null,
  ...more,
});
const form = {
  open: true,
  title: "Ask Us About Hosting",
  thanks: "Thank you. We will write to you soon.",
  share: "turns",
  people: ["p2"],
  rules: [],
  keepDays: 90,
  url: "https://wmi.example/public/leads/abc",
};
const inDays = (days) => {
  const d = new Date();
  d.setDate(d.getDate() + days);
  d.setHours(10, 0, 0, 0);
  return d;
};
const dayText = (d) =>
  [d.getFullYear(), d.getMonth() + 1, d.getDate()]
    .map((n) => String(n).padStart(2, "0"))
    .join("-");
const followUp = (issue, about, days, more = {}) => ({
  issue,
  key: "CUS-" + issue.slice(1),
  kind: "call",
  companyId: "c1",
  company: company.name,
  about,
  account: "u2",
  assignee: "Dana Whitfield",
  at: inDays(days).toISOString(),
  remindAt: null,
  day: dayText(inDays(days)),
  ...more,
});
const followUps = [
  followUp("i1", "Call Maria about the invoice", -3),
  followUp("i2", "Send the plan for the move", 0, { kind: "task" }),
  followUp("i3", "Quarterly review", 5, { kind: "meeting" }),
  followUp("i4", "Renewal terms", 30, { account: "u3", assignee: "Lee Park" }),
];
const graph = (disabled) => ({
  nodes: [
    {
      id: "when",
      name: "When",
      type: "trigger.wmi",
      typeVersion: 1,
      position: [0, 0],
      parameters: { events: ["business.customer.added"] },
      settings: { disabled },
    },
  ],
  edges: [],
  settings: {},
});
const task = (id, summary, more = {}) => ({
  id,
  key: "CUS-" + id,
  summary,
  parentId: "",
  assigneeName: "Dana Whitfield",
  statusCategory: "todo",
  dueDate: "2099-01-05",
  ...more,
});
const past = {
  id: "m1",
  kind: "company",
  name: "companies-2026.csv",
  created: 42,
  updated: 6,
  by: "dana",
  at: ago(1),
  undoneAt: null,
  undoable: true,
};
const chances = { new: 10, talking: 30, quote: 60, agreed: 95 };
const settings = {
  currency: "CAD",
  chances,
  taskProject: "p1",
};
const weights = { uptime: 35, slas: 25, ratings: 20, requests: 20 };
const issue = {
  id: "i1",
  key: "DESK-14",
  summary: "Printer in room 2 is offline",
  statusName: "In Progress",
  statusCategory: "in_progress",
  assigneeName: "Dana Whitfield",
  createdAt: ago(1),
  updatedAt: ago(0),
};
const incident = {
  number: 7,
  title: "nw-web-1 does not answer",
  severity: 2,
  state: "resolved",
  triggeredAt: ago(5),
  resolvedAt: ago(4),
};
const asset = (id, name, kind) => ({
  id,
  key: kind + "/" + id,
  kind,
  name,
  health: "ok",
  location: "Toronto",
});
let level = "manage";
const app = await mockApp({
  "/business": () => ({
    customers: level,
    people: level,
    work: true,
    build: level === "manage",
    owners: [{ id: "p2", name: "Dana Whitfield", account: "u2" }],
  }),
  "/business/companies": ({ query }) => {
    const none = query.get("q") === "zzz";
    return {
      companies: none
        ? []
        : [
            company,
            {
              ...company,
              id: "c2",
              name: "Harbour Freight Systems and Logistics International",
              kind: "supplier",
              owner: "",
              ownerId: "",
              orgId: "",
              contacts: 0,
              since: "",
              fields: {},
            },
          ],
      total: none ? 0 : 2,
    };
  },
  "/business/companies/c1": {
    ...company,
    people: [
      contact("k1", "Maria Santos", {
        title: "Office Manager",
        email: "maria@northwind.example",
        phone: "+1 416 555 0143",
        main: true,
        account: "maria",
        newsAt: ago(9),
        member: true,
      }),
      contact("k2", "Tom Becker", { title: "Accountant" }),
    ],
  },
  "PUT /business/companies/c1": company,
  "POST /business/companies/c1/tax-check": company,
  "POST /business/companies/bulk": ({ body }) => ({
    applied: body.apply,
    rows: body.ids.map((id, i) => ({
      id,
      name: i ? "Harbour Freight Systems" : company.name,
      before: i ? "" : "p2",
      after: body.value,
      action: i ? "change" : "same",
      message: "",
    })),
    change: 1,
    same: 1,
    errors: 0,
  }),
  "/business/fields": { fields },
  "POST /business/fields": fields[0],
  "PUT /business/fields/f1": fields[0],
  "/business/lists": lists,
  "POST /business/lists": { ...lists.lists[0], id: "v2", name: "Big Ones" },
  "/business/reports": reports,
  "/business/reports.csv": {},
  "/business/reports/mail": mail,
  "PUT /business/reports/mail": {
    ...mail,
    active: true,
    nextAt: "2099-01-01T13:00:00Z",
  },
  "/business/export": {
    companies: 2,
    contacts: 9,
    activities: 214,
    deals: 23,
    leads: 41,
    followUps: 58,
    people: 5,
  },
  "POST /business/export": {},
  "/business/companies/c1/activities": { activities: [activity], total: 1 },
  "POST /business/companies/c1/activities": activity,
  "/business/companies/c1/links": {
    assets: [asset("s1", "nw-web-1", "server")],
    hidden: 1,
  },
  "/business/links": {
    assets: [asset("s1", "nw-web-1", "server")],
    hidden: 0,
    companies: { s1: [{ id: "c1", name: company.name }] },
  },
  "/business/incidents": { items: [incident], total: 1, answered: {} },
  "/business/health": { health: [health], weights },
  "/business/settings": () => ({ ...settings, weights }),
  "PUT /business/settings": { ...settings, weights },
  "/business/leads": ({ query }) => ({
    leads:
      query.get("state") === "unfit"
        ? [lead("l3", "Granite Bay Marina", { state: "unfit" })]
        : [
            lead("l1", "Marlow Veterinary"),
            lead("l2", "Ideal Seo Partners", {
              ownerId: "",
              owner: "",
              spam: true,
              newsAt: null,
            }),
          ],
    waiting: 2,
  }),
  "PUT /business/leads/l2": lead("l2", "Ideal Seo Partners"),
  "POST /business/leads/l1/deal": { dealId: "d9", companyId: "c9" },
  "/business/lead-form": form,
  "PUT /business/lead-form": form,
  "/business/follow-ups": ({ query }) => ({
    followUps: query.get("company") ? followUps.slice(0, 3) : followUps,
    project: "p1",
  }),
  "POST /business/follow-ups": followUps[0],
  "POST /business/follow-ups/i1/done": {},
  "PUT /business/follow-ups/i3": {},
  "/business/calendar": { active: false, url: "" },
  "POST /business/calendar": {
    active: true,
    url: "https://wmi.example/api/business/follow-ups.ics?token=t",
  },
  "/business/playbooks": {
    playbooks: [
      {
        id: "f1",
        name: "New Customer",
        description: "Creates the tasks that every new customer needs.",
        events: ["business.customer.added"],
        disabled: false,
        byHand: true,
      },
    ],
  },
  "/flows/f1": {
    version: 4,
    name: "New Customer",
    description: "Tasks",
    graph: graph(false),
  },
  "PUT /flows/f1": {},
  "POST /flows": { id: "f2" },
  "POST /business/companies/c1/playbooks/f1": {},
  "/business/imports": { imports: [past] },
  "/business/imports/m1": {
    ...past,
    removed: 40,
    restored: 6,
    kept: [{ id: "c1", name: company.name }],
  },
  "POST /business/imports/m1/undo": {
    ...past,
    removed: 40,
    restored: 6,
    kept: [{ id: "c1", name: company.name }],
  },
  "/business/deals": ({ query }) => ({
    deals: query.get("company") ? deals.slice(0, 1) : deals,
    currency: "CAD",
    chances,
    suggested: null,
  }),
  "PUT /business/deals/d1": deals[0],
  "POST /business/deals": deals[0],
  "/work/projects": [
    {
      id: "p1",
      key: "DESK",
      name: "Service Desk",
      desk: true,
      archivedAt: null,
      can: ["create"],
      issueTypeIds: [],
    },
  ],
  "/work/search": ({ query }) => {
    const wql = query.get("wql");
    const items = wql.startsWith("labels")
      ? [task("40", "Welcome Northwind Dental")]
      : wql.startsWith("parent")
        ? [
            task("41", "Have a first call", {
              parentId: "40",
              statusCategory: "done",
            }),
            task("42", "Add their contacts", { parentId: "40" }),
          ]
        : [issue];
    return { items, total: items.length };
  },
  "/business/people": { people },
  "/business/people/accounts": [
    { id: "u5", username: "lee", name: "Lee Park", email: "lee@example.com" },
    { id: "u6", username: "kim", name: "", email: "" },
  ],
  "PUT /business/contacts/k2": contact("k2", "Tom Becker"),
  "POST /business/people/accounts": { added: 1 },
  "POST /business/people": people[3],
  "POST /business/people/import": ({ body }) => ({
    applied: body.apply,
    columns: [
      { header: "Name", field: "name" },
      { header: "Shoe Size", field: "" },
    ],
    rows: [
      { line: 2, name: "Kai Moreau", action: "create", message: "" },
      { line: 3, name: "", action: "error", message: "The name is empty" },
    ],
    create: 1,
    update: 0,
    same: 0,
    errors: 1,
  }),
});
const companies = "#Business%20companies",
  directory = "#Business%20directory";
const sent = (path) => app.calls.findLast((c) => c.path === path)?.body;
const pages = {
  companies: [companies, "Companies"],
  company: [companies + "?company=c1", "Northwind Dental"],
  requests: ["#Business%20requests", "Requests"],
  servers: ["#Business%20servers", "Servers"],
  incidents: ["#Business%20incidents", "Incidents"],
  deals: ["#Business%20deals", "Deals"],
  leads: ["#Business%20deals?view=leads", "Deals"],
  forecast: ["#Business%20deals?view=forecast", "Deals"],
  "follow-ups": ["#Business%20follow-ups", "Follow-Ups"],
  playbooks: ["#Business%20playbooks", "Playbooks"],
  reports: ["#Business%20reports", "Reports"],
  directory: [directory, "Directory"],
  chart: [directory + "?view=chart", "Directory"],
  person: [directory + "?person=p2", "Dana Whitfield"],
};
try {
  await Promise.all(
    Object.entries(pages).map(async ([name, [hash, title]]) => {
      const page = await app.open(hash);
      await page.getByRole("heading", { name: title, level: 1 }).waitFor();
      await app.shoot(page, "business-" + name);
      await page.context().close();
      await app.narrow(hash);
    }),
  );

  // A company opens from the list, and Back returns to it.
  let page = await app.open(companies);
  await page.getByRole("link", { name: "Northwind Dental" }).click();
  await page.getByRole("heading", { name: "Northwind Dental" }).waitFor();
  // Its Work organisation keeps it from being deleted.
  await page
    .getByRole("button", { name: "More actions for Northwind Dental" })
    .click();
  await page.getByText("Archive it instead").waitFor();
  await page.keyboard.press("Escape");
  // The timeline has the call, the request and the incident, newest first.
  const entries = page.locator(".bz-time > li");
  await entries.nth(2).waitFor();
  assert.match(await entries.nth(0).innerText(), /DESK-14/);
  assert.match(await entries.nth(1).innerText(), /Call with Maria Santos/);
  assert.match(await entries.nth(2).innerText(), /nw-web-1/);
  await page.getByRole("button", { name: "Log a Call" }).click();
  let dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^What Was Said/).fill("Agreed on Tuesday.");
  await dialog.getByLabel("Who You Spoke With").selectOption("k2");
  await app.shoot(page, "business-call");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  const { at, ...call } = sent("/business/companies/c1/activities");
  assert.equal(at, null);
  assert.deepEqual(call, {
    kind: "call",
    contactId: "k2",
    body: "Agreed on Tuesday.",
    revision: 0,
  });
  // How much each part of the score counts can change.
  await page.getByRole("button", { name: "How It Is Scored" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^Uptime/).fill("40");
  await app.shoot(page, "business-score");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.equal(sent("/business/settings").weights.uptime, 40);
  // What belongs to the company stays on its page.
  await page.getByRole("tab", { name: /^Requests/ }).click();
  await page
    .getByRole("link", { name: /DESK-14|Printer/ })
    .first()
    .waitFor();
  await page.getByRole("tab", { name: /^Servers/ }).click();
  await page.getByText("nw-web-1").first().waitFor();
  await app.shoot(page, "business-company-servers");
  await page.getByRole("tab", { name: "Incidents" }).click();
  await page.getByText("nw-web-1 does not answer").waitFor();
  await page.getByRole("tab", { name: /^Contacts/ }).click();
  // A contact keeps what the form does not change.
  await page.getByRole("button", { name: "Tom Becker" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Phone").fill("+1 416 555 0199");
  await app.shoot(page, "business-contact");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.deepEqual(sent("/business/contacts/k2"), {
    name: "Tom Becker",
    title: "Accountant",
    email: "",
    phone: "+1 416 555 0199",
    main: false,
    notes: "",
    fields: {},
    revision: 1,
  });
  // A playbook starts by hand from the company's menu.
  const more = page.getByRole("button", {
    name: "More actions for Northwind Dental",
  });
  await more.click();
  await page.getByRole("menuitem", { name: "Start Playbook" }).click();
  await page.getByRole("button", { name: "Start New Customer" }).click();
  await page.getByText("New Customer started.").waitFor();
  await page.evaluate((h) => (location.hash = h), companies);
  await page.getByRole("heading", { name: "Companies", level: 1 }).waitFor();
  await page.getByRole("searchbox", { name: "Search companies" }).fill("zzz");
  await page.getByText("No Company Matches").waitFor();
  await page.getByRole("button", { name: "Show All Companies" }).click();
  await page.getByRole("link", { name: "Northwind Dental" }).waitFor();
  await page.context().close();

  // A deal moves with its stage alone, and the rest of it stays.
  page = await app.open("#Business%20deals");
  await answered(
    page,
    (r) => r.url().endsWith("/business/deals/d1"),
    () => page.getByLabel("Stage of Managed Backups").selectOption("agreed"),
  );
  assert.deepEqual(sent("/business/deals/d1"), {
    companyId: "c1",
    name: "Managed Backups",
    stage: "agreed",
    value: "1200.00",
    per: "month",
    nextStep: "Call on Jan 6",
    expectedOn: "2099-02-10",
    ownerId: "p2",
    notes: "",
    fields: {},
    revision: 4,
  });
  await page.getByText("$500 a month").first().waitFor();
  await page.getByRole("button", { name: "Add Deal" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^What They Want/).fill("New Firewall");
  await app.shoot(page, "business-deal-form");
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "detached" });

  // Leads: hand one over, make a deal of another, and the form's address.
  await page.getByRole("tab", { name: /^Leads/ }).click();
  await page.getByText("Looks Like Spam").waitFor();
  await page
    .getByRole("button", { name: "Ideal Seo Partners: not a fit" })
    .click();
  await page.getByText("Ideal Seo Partners was marked as not a fit.").waitFor();
  assert.deepEqual(sent("/business/leads/l2"), { ownerId: "", state: "unfit" });
  await page
    .getByRole("button", { name: "Make a deal of Marlow Veterinary" })
    .click();
  await page.getByText("Marlow Veterinary is now a deal").waitFor();
  await page.getByRole("button", { name: "Lead Form" }).click();
  dialog = page.getByRole("dialog");
  assert.equal(
    await dialog.getByRole("textbox", { name: "Address" }).inputValue(),
    form.url,
  );
  await app.shoot(page, "business-lead-form");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  const { url: _, ...kept } = form;
  assert.deepEqual(sent("/business/lead-form"), kept);
  await page.getByRole("button", { name: "Who Gets New Leads" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByRole("radio", { name: /^By Rule/ }).check();
  await dialog.getByRole("button", { name: "Add Rule" }).click();
  await dialog.getByLabel("Words of rule 1").fill("Hamilton");
  await dialog.getByLabel("Who gets rule 1").selectOption("p2");
  await app.shoot(page, "business-lead-rules");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.deepEqual(sent("/business/lead-form").rules, [
    { words: "Hamilton", personId: "p2" },
  ]);
  await page.getByRole("checkbox", { name: "Not a fit" }).check();
  await page.getByText("Granite Bay Marina").waitFor();
  await page.getByRole("button", { name: "Bring Back" }).waitFor();

  // The forecast: 30% of 1200 a month, 10% of 500, and the rest once.
  await page.getByRole("tab", { name: "Forecast" }).click();
  await page.getByText("$410 a month").waitFor();
  await page.getByRole("rowheader", { name: "February 2099" }).waitFor();
  await page.getByRole("rowheader", { name: "No Day Yet" }).waitFor();
  await page.getByRole("button", { name: "Chance per Stage" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^Talking/).fill("40");
  await app.shoot(page, "business-chances");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.deepEqual(sent("/business/settings"), {
    ...settings,
    weights,
    chances: { ...chances, talking: 40 },
  });
  await page.context().close();

  // Follow-ups: done, moved, added with a reminder, and in a calendar.
  page = await app.open("#Business%20follow-ups");
  for (const name of ["Overdue", "Today", "Next 7 Days", "Later"])
    await page.getByRole("heading", { name }).waitFor();
  await answered(
    page,
    (r) => r.url().endsWith("/i1/done"),
    () =>
      page
        .getByRole("checkbox", { name: "Done: Call Maria about the invoice" })
        .click(),
  );
  await page.getByRole("button", { name: "Move Quarterly review" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^When/).fill("2099-03-02T09:30");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.deepEqual(sent("/business/follow-ups/i3"), {
    at: new Date("2099-03-02T09:30").toISOString(),
    day: "2099-03-02",
    remindAt: null,
  });
  await page.getByRole("button", { name: "Add Follow-Up" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^About/).fill("Ask about the second site");
  await dialog.getByLabel(/^When/).fill("2099-03-02T09:30");
  await app.shoot(page, "business-follow-up-form");
  // Without a customer nothing is sent.
  await dialog.getByRole("button", { name: "Add Follow-Up" }).click();
  await dialog.getByText("Choose a customer.").waitFor();
  assert.equal(sent("/business/follow-ups"), undefined);
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "detached" });
  await page.getByRole("button", { name: "Add to Your Calendar" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Make an Address" }).click();
  await dialog.getByLabel("Private Address").first().waitFor();
  await app.shoot(page, "business-calendar");
  await page.context().close();
  page = await app.open(companies + "?company=c1");
  await page.getByRole("button", { name: "Add Follow-Up" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^About/).fill("Ask about the second site");
  await dialog.getByLabel(/^When/).fill("2099-03-02T09:30");
  await dialog.getByRole("button", { name: "Add Follow-Up" }).click();
  await dialog.waitFor({ state: "detached" });
  const nine = new Date("2099-03-02T09:30");
  assert.deepEqual(sent("/business/follow-ups"), {
    kind: "call",
    companyId: "c1",
    about: "Ask about the second site",
    account: "",
    at: nine.toISOString(),
    day: "2099-03-02",
    remindAt: new Date(nine - 900_000).toISOString(),
  });
  await page.context().close();

  // Playbooks: how far one is, one off and one on.
  page = await app.open("#Business%20playbooks");
  await page.getByText("Step 2 of 2: Add their contacts").waitFor();
  await answered(
    page,
    (r) => r.url().endsWith("/flows/f1") && r.request().method() === "PUT",
    () => page.getByRole("button", { name: "Turn Off New Customer" }).click(),
  );
  assert.deepEqual(sent("/flows/f1").graph, graph(true));
  await page
    .getByRole("button", { name: "Turn On No Contact in 90 Days" })
    .click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^Project in Work/).selectOption("DESK");
  await app.shoot(page, "business-playbook-form");
  await dialog.getByRole("button", { name: "Turn On", exact: true }).click();
  await dialog.waitFor({ state: "detached" });
  assert.equal(sent("/flows").graph.nodes.length, 4);
  assert.equal(sent("/flows").graph.nodes[1].parameters.project, "DESK");
  await page.context().close();

  // An import says what undoing it does first.
  page = await app.open(companies);
  await page
    .getByRole("button", { name: "More actions for companies" })
    .click();
  await page.getByRole("menuitem", { name: "Past Imports" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Undo companies-2026.csv" }).click();
  await dialog.getByText("It keeps 1 company").waitFor();
  await app.shoot(page, "business-undo");
  assert.equal(sent("/business/imports/m1/undo"), undefined);
  await dialog.getByRole("button", { name: "Undo Import" }).click();
  await page.getByText("The import was undone: 40 removed").waitFor();
  await page.context().close();

  // Own fields: columns, filters, saved lists and bulk changes.
  page = await app.open(companies);
  await page.getByRole("cell", { name: "1,250" }).first().waitFor();
  await page.getByLabel("Industry", { exact: true }).selectOption("x1");
  await page.getByLabel("Add a filter").selectOption("f4");
  await page.getByRole("searchbox", { name: "Contract Folder" }).fill("north");
  await answered(
    page,
    (x) => {
      const q = new URL(x.url()).searchParams;
      return (
        q.get("field.f1") === "x1" &&
        q.get("field.f4") === "north" &&
        q.get("sort") === "-name"
      );
    },
    () => page.getByRole("button", { name: "Company", exact: true }).click(),
  );
  await page.getByRole("button", { name: "Save This List" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^Name/).fill("Big Ones");
  await app.shoot(page, "business-list-form");
  await dialog.getByRole("button", { name: "Save List" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.deepEqual(sent("/business/lists"), {
    name: "Big Ones",
    shared: false,
    revision: 0,
    query: "field.f1=x1&field.f4=north&sort=-name",
  });
  await page.getByRole("tab", { name: /^Health Customers/ }).click();
  await page.waitForFunction(
    () => /list=v1/.test(location.hash) && !/f4/.test(location.hash),
  );
  await page.getByRole("button", { name: "Edit List" }).waitFor();
  await page
    .getByRole("checkbox", { name: "Choose every company shown" })
    .check();
  await page.getByText("2 chosen").waitFor();
  await app.shoot(page, "business-chosen");
  await page.getByRole("button", { name: "Change", exact: true }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Field").selectOption("f3");
  await dialog.getByRole("checkbox", { name: "Backups" }).check();
  await dialog.getByRole("button", { name: "Change 1 Company" }).waitFor();
  await app.shoot(page, "business-bulk");
  assert.equal(sent("/business/companies/bulk").apply, false);
  await dialog.getByRole("button", { name: "Change 1 Company" }).click();
  await page.getByText("1 company was changed.").waitFor();
  assert.deepEqual(sent("/business/companies/bulk"), {
    ids: ["c1", "c2"],
    field: "f3",
    value: "s2",
    apply: true,
  });

  // A field's choices are lines, and a line that stays keeps its choice.
  const menu = page.getByRole("button", { name: "More actions for companies" });
  await menu.click();
  await page.getByRole("menuitem", { name: "Own Fields" }).click();
  dialog = page.getByRole("dialog");
  await app.shoot(page, "business-fields");
  await dialog.getByRole("button", { name: "Edit Industry" }).click();
  await dialog.getByLabel(/^Choices/).fill("Health\nRetail\nEducation");
  await app.shoot(page, "business-field-form");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.getByRole("button", { name: "Edit Industry" }).waitFor();
  assert.deepEqual(sent("/business/fields/f1").choices, [
    { id: "x1", name: "Health" },
    { id: "x2", name: "Retail" },
    { id: "", name: "Education" },
  ]);
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "detached" });
  await menu.click();
  await page.getByRole("menuitem", { name: "Export Everything" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByText("23 deals, 41 leads").waitFor();
  await dialog.getByRole("checkbox", { name: /^Timeline/ }).uncheck();
  await app.shoot(page, "business-export");
  await dialog.getByRole("button", { name: "Download Export" }).click();
  await page.getByText("The export was downloaded.").waitFor();
  assert.deepEqual(sent("/business/export"), {
    parts: ["companies", "deals", "followUps", "people"],
    format: "csv",
  });
  await page.context().close();

  // The company's form leaves billing details alone, and theirs its fields.
  page = await app.open(companies + "?company=c1");
  await page.getByText("Northwind Dental Care Inc.").waitFor();
  await Promise.all([
    page.waitForResponse((x) => x.url().endsWith("/tax-check")),
    page.getByRole("button", { name: /^Check With the EU/ }).click(),
  ]);
  assert.deepEqual(sent("/business/companies/c1/tax-check"), {
    scheme: "eu-de",
  });
  await page.getByRole("button", { name: "Edit", exact: true }).first().click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Seats").fill("1300");
  await dialog.getByRole("checkbox", { name: "Phones" }).check();
  await app.shoot(page, "business-company-form");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  let put = sent("/business/companies/c1");
  assert.equal(put.billing, undefined);
  assert.deepEqual(put.fields, { f1: "x1", f2: "1300", f3: "s1,s2,s3" });
  await page
    .getByRole("region", { name: "Billing Details" })
    .getByRole("button", { name: "Edit" })
    .click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Payment Terms").selectOption("60");
  await app.shoot(page, "business-billing");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  put = sent("/business/companies/c1");
  assert.equal(put.fields, undefined);
  assert.equal(put.billing.terms, 60);
  assert.equal(put.billing.taxNumbers.length, 2);
  await page.context().close();

  // Reports: words, a table of each, a time, and an email.
  page = await app.open("#Business%20reports");
  await page.getByText("14 of 23 deals").waitFor();
  await page.getByText("3.9 years").waitFor();
  await page.getByText("Nothing in this time.").waitFor();
  await page.getByRole("button", { name: "Sales: show the table" }).click();
  await page.getByRole("rowheader", { name: "June 2026" }).waitFor();
  await page.getByLabel("Period").selectOption("days");
  await page.getByText("Choose the first and the last day.").waitFor();
  await page.getByLabel("First day").fill("2026-11-02");
  await answered(
    page,
    (x) => x.url().endsWith("/reports?since=2026-11-02&until=2026-11-20"),
    () => page.getByLabel("Last day").fill("2026-11-20"),
  );
  await page.getByRole("button", { name: "Send on a Schedule" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("When").selectOption("week");
  await app.shoot(page, "business-report-mail");
  await dialog.getByRole("button", { name: "Save" }).click();
  await page.getByText(/The reports come by email next on/).waitFor();
  const { zone, ...schedule } = sent("/business/reports/mail");
  assert.ok(zone);
  assert.deepEqual(schedule, {
    active: true,
    every: "week",
    at: "08:00",
    everyone: false,
  });
  await page.context().close();
  page = await app.open("#Business%20reports", { scheme: "dark" });
  await page.getByText("14 of 23 deals").waitFor();
  await app.shoot(page, "business-reports-dark");
  await page.context().close();

  // The directory hides people who left, and the org chart too.
  page = await app.open(directory);
  await page.getByRole("link", { name: "Sam Okafor" }).waitFor();
  assert.equal(await page.getByText("Jo Lindqvist").count(), 0);
  await page.getByRole("checkbox", { name: "People who left" }).check();
  await page.getByRole("link", { name: "Jo Lindqvist" }).waitFor();
  await page.getByRole("button", { name: "Org Chart" }).click();
  await page.getByRole("link", { name: /Priya Raman/ }).waitFor();
  assert.equal(await page.getByText("Jo Lindqvist").count(), 0);

  // Import says what each row does before anything is stored.
  await page.getByRole("button", { name: "More actions for people" }).click();
  await page.getByRole("menuitem", { name: "Import People" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("CSV File").setInputFiles({
    name: "people.csv",
    mimeType: "text/csv",
    buffer: Buffer.from("Name,Shoe Size\nKai Moreau,42\n,40\n"),
  });
  await dialog.getByText("The name is empty").waitFor();
  assert.equal(sent("/business/people/import").apply, false);
  await dialog.getByText("Columns not used: Shoe Size").waitFor();
  await app.shoot(page, "business-import");
  await dialog.getByRole("button", { name: "Import 1 Row" }).click();
  await page.getByText("Imported: 1 added").waitFor();
  assert.equal(sent("/business/people/import").apply, true);

  // Accounts join the directory only when ticked.
  await page.getByRole("button", { name: "More actions for people" }).click();
  await page.getByRole("menuitem", { name: "Add from Accounts" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByRole("checkbox", { name: /kim/ }).uncheck();
  await dialog.getByRole("button", { name: "Add 1 Person" }).click();
  await page.getByText("1 person added.").waitFor();
  assert.deepEqual(sent("/business/people/accounts"), { ids: ["u5"] });

  await page.getByRole("button", { name: "Add Person", exact: true }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^Name/).fill("Noor Haddad");
  await app.shoot(page, "business-person-form");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.equal(sent("/business/people").name, "Noor Haddad");
  await page.context().close();

  // In the dark, for people who may only read, and without any right.
  level = "read";
  page = await app.open(companies + "?company=c1", { scheme: "dark" });
  await page.getByText("They want nightly backups").waitFor();
  for (const name of ["Edit", "Log a Call", "Add Note", "Add Deal"])
    assert.equal(await page.getByRole("button", { name }).count(), 0);
  await app.shoot(page, "business-company-dark");
  await page.context().close();
  level = "";
  page = await app.open(directory);
  await page.getByText("You Cannot See the Directory").waitFor();
  await page.context().close();
  assert.deepEqual(
    app.calls.filter((c) => c.method === "DELETE"),
    [],
  );
  console.log("Business: passed");
} finally {
  await app.close();
}
