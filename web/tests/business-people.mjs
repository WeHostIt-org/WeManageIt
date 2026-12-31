// The People pages of the Business workspace (docs/BUSINESS.md) in a real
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
const year = new Date().getFullYear();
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
  userId: "u-" + id,
  account: name.split(" ")[0].toLowerCase(),
  state: "working",
  fields: {},
  revision: 1,
  ...more,
});
const people = [
  person("p1", "Alex Fournier", "Managing Director", ""),
  person("p2", "Dana Whitfield", "Head of Infrastructure", "p1"),
  person("p3", "Sam Okafor", "Systems Administrator", "p2"),
  person("p4", "Priya Raman", "Network Engineer", "p2", {
    state: "starting",
    startedOn: day(11),
  }),
];
const kinds = [
  ["vacation", "Vacation", 20, 5, true, true, false],
  ["sick", "Sick Leave", 0, 0, false, false, true],
].map(([id, name, days, carry, limited, asks, quiet]) => ({
  id,
  name,
  days,
  carry,
  limited,
  asks,
  quiet,
}));
const step = (id, title, phase, who, name, more = {}) => ({
  id,
  title,
  phase,
  who,
  name,
  auto: "",
  doneBy: "",
  doneAt: null,
  letBy: "",
  problem: "",
  mine: false,
  ...more,
});
const settings = {
  kinds,
  places: [
    {
      location: "",
      holidays: "",
      extra: [day(40)],
      weekdays: [1, 2, 3, 4, 5],
      days: {},
    },
  ],
  remind: [60, 30, 7],
  managers: { leaveKind: true, documents: false, pay: false },
  joining: [
    { title: "Prepare a laptop", phase: "before", who: "manager", auto: "" },
    {
      title: "Turn on the account",
      phase: "day",
      who: "hr",
      auto: "accountOn",
    },
  ],
  leaving: [
    {
      title: "Turn off the account",
      phase: "day",
      who: "hr",
      auto: "accountOff",
    },
  ],
  zone: "America/Toronto",
  joinAt: "08:00",
  leaveAt: "17:00",
  hours: 8,
  company: "Example Hosting",
  keep: { hours: 0, leave: 0, documents: 7, private: 0 },
  calendars: [{ id: "h1", name: "Ontario" }],
  revision: 5,
};
const leave = (id, who, from, until, more = {}) => ({
  id,
  personId: who.id,
  person: who.name,
  kind: "vacation",
  from,
  until,
  half: false,
  note: "",
  days: 3,
  state: "approved",
  decidedBy: "Alex Fournier",
  decidedFor: "",
  decidedAt: ago(3),
  answer: "",
  askedBy: who.name,
  askedAt: ago(5),
  ...more,
});
const asked = leave("l2", people[2], day(6), day(8), {
  state: "asked",
  note: "A wedding",
  decidedBy: "",
  decidedAt: null,
});
const balance = (kind, name, days, limited, more = {}) => ({
  kind,
  name,
  days,
  carried: 0,
  changed: 0,
  taken: 0,
  booked: 0,
  asked: 0,
  left: days,
  limited,
  ...more,
});
const myLeave = (who, manage) => ({
  person: { id: who.id, name: who.name },
  year,
  balances: [
    balance("vacation", "Vacation", 20, true, {
      carried: 2,
      taken: 6.5,
      booked: 3,
      left: 12.5,
    }),
    balance("sick", "Sick Leave", 0, false, { taken: 1 }),
  ],
  leave: [leave("l1", who, day(2), day(4))],
  changes: [],
  kinds,
  holidays: [day(40)],
  weekdays: [1, 2, 3, 4, 5],
  manage,
});
const job = {
  id: "j1",
  kind: "change",
  from: "2022-03-01",
  until: "",
  title: "Head of Infrastructure",
  team: "Infrastructure",
  managerId: "p1",
  manager: "Alex Fournier",
  location: "Toronto",
  probation: "",
  note: "",
  pay: null,
  state: "now",
  hasPay: true,
  by: "ada",
};
const paper = (id, name, more = {}) => ({
  id,
  personId: "p2",
  person: "Dana Whitfield",
  name,
  fileName: name.toLowerCase().replaceAll(" ", "-") + ".pdf",
  size: 48213,
  endsOn: "",
  visible: true,
  signing: false,
  signedAt: null,
  signedName: "",
  digest: "9f2c41d07be3a5568c1e",
  addedBy: "ada",
  addedAt: ago(20),
  ...more,
});
const papers = [
  paper("x1", "Remote Work Agreement", { signing: true }),
  paper("x2", "First Aid Certificate", { endsOn: day(45) }),
  paper("x3", "Employment Contract", {
    signing: true,
    signedAt: ago(400),
    signedName: "Dana Whitfield",
  }),
];
const policy = {
  id: "y1",
  title: "Acceptable Use",
  pageId: "",
  version: 3,
  team: "",
  location: "",
  dueOn: day(9),
  askedAt: ago(2),
  body: "# Acceptable Use\n\nLock your screen when you leave your desk.",
  for: 4,
  accepted: 3,
  missing: ["Dana Whitfield"],
  acceptedAt: null,
};
const news = {
  id: "n1",
  title: "Office Closed on Friday",
  body: "The building has no power. Work from home.",
  team: "",
  location: "Toronto",
  untilOn: day(3),
  by: "ada",
  at: ago(1),
};
const secret = {
  address: "12 Harbour Street, Toronto",
  email: "dana@home.example",
  phone: "+1 416 555 0148",
  birthday: "1988-05-14",
  emergencyName: "Robin Whitfield",
  emergencyRelation: "Partner",
  emergencyPhone: "+1 416 555 0149",
  bank: { holder: "Dana Whitfield", name: "First Bank", number: "001-22334" },
  idNumber: "000 000 000",
  notes: "",
  revision: 2,
  newBank: null,
  bankBy: "",
  pay: {},
};
const views = [
  { by: "ada", reason: "Payroll", at: ago(12) },
  { by: "ada", reason: "Emergency", at: ago(90) },
];
const item = (id, tag, kind, name, more = {}) => ({
  id,
  tag,
  kind,
  name,
  serial: "SN-" + id,
  warrantyOn: "",
  notes: "",
  assetId: "",
  retiredOn: "",
  revision: 1,
  personId: "",
  person: "",
  handedAt: null,
  dueOn: "",
  confirming: false,
  confirmedAt: null,
  ...more,
});
const hers = {
  personId: "p2",
  person: "Dana Whitfield",
  handedAt: ago(2),
  confirming: true,
};
const items = [
  item("e1", "LT-014", "Laptop", "ThinkPad T14", hers),
  item("e2", "KEY-3", "Key", "Server Room Key"),
];
const joining = {
  id: "c1",
  personId: "p4",
  person: "Priya Raman",
  title: "Network Engineer",
  kind: "joining",
  day: day(11),
  heirId: "",
  heir: "",
  steps: [
    step("s1", "Prepare a laptop", "before", "manager", "Dana Whitfield", {
      doneBy: "dana",
      doneAt: ago(1),
    }),
    step("s2", "Collect their details", "before", "hr", "HR", { mine: true }),
    step("s3", "Turn on the account", "day", "hr", "HR", { auto: "accountOn" }),
  ],
  equipment: null,
  account: true,
  revision: 1,
};
const leaving = {
  ...joining,
  id: "c2",
  personId: "p3",
  person: "Sam Okafor",
  title: "Systems Administrator",
  kind: "leaving",
  day: day(20),
  heirId: "p2",
  heir: "Dana Whitfield",
  steps: [
    step("s4", "Hand over open work", "before", "manager", "Dana Whitfield"),
    step("s5", "Turn off the account", "day", "hr", "HR", {
      auto: "accountOff",
    }),
  ],
  equipment: [item("e3", "LT-009", "Laptop", "ThinkPad X1")],
};
const monday = (() => {
  const d = new Date();
  return day(1 - (d.getDay() || 7));
})();
const line = (id, about, company, minutes) => ({
  id,
  about,
  company,
  minutes,
  total: minutes.reduce((a, b) => a + b),
});
const sheet = (who, state, lines) => ({
  personId: who.id,
  person: who.name,
  week: monday,
  lines,
  total: lines.reduce((n, l) => n + l.total, 0),
  leave: 1,
  expected: 1920,
  state,
  note: "",
  decidedBy: "",
  decidedFor: "",
  approved: 0,
});
const mine = sheet(people[1], "", [
  line("", "Service Desk", "Northwind Dental", [90, 120, 0, 45, 0, 0, 0]),
  line("h1", "Interviews", "", [0, 60, 0, 0, 0, 0, 0]),
]);
const theirs = sheet(people[2], "sent", [
  line("", "Operations", "", [480, 480, 450, 0, 0, 0, 0]),
]);
const letter = {
  id: "t1",
  name: "Confirmation of Employment",
  body: "{{name}} works for {{company}} as {{role}} since {{first day}}.",
  used: 4,
};
const request = (id, kind, name, more = {}) => ({
  id,
  personId: "p5",
  name,
  kind,
  askedOn: day(-20),
  dueOn: day(10),
  note: "",
  doneAt: null,
  doneBy: "",
  ...more,
});

const all = {
  customers: "manage",
  people: "manage",
  work: true,
  build: true,
  hr: true,
  self: "p2",
  leads: true,
  owners: [],
};
let me = all;
const app = await mockApp({
  "/business": () => me,
  "/business/people": { people },
  "POST /business/people": people[3],
  "/business/fields": { fields: [] },
  "/business/people/settings": settings,
  "PUT /business/people/settings": settings,
  "/business/me": {
    person: people[1],
    jobs: [job],
    documents: papers,
    views,
    team: [people[2], people[3]],
    standIn: { personId: "", person: "", from: "", until: "" },
    for: [],
    policies: [policy],
    news: [news],
  },
  "/business/me/private": secret,
  "PUT /business/me/private": secret,
  "/business/me/stand-in": { personId: "", person: "", from: "", until: "" },
  "PUT /business/me/stand-in": {},
  "/business/me/team/p3": {
    person: people[2],
    jobs: [{ ...job, id: "j3", title: "Systems Administrator" }],
    documents: [],
    pay: {},
    seesDocuments: false,
    seesPay: false,
  },
  "POST /business/documents/x1/sign": {},
  "/business/documents/x1/file": {},
  "/business/policies/y1": policy,
  "POST /business/policies/y1/accept": {},
  "/business/policies": { policies: [policy] },
  "POST /business/policies": policy,
  "POST /business/policies/y1/remind": { asked: 1 },
  "/business/news": { news: [news] },
  "POST /business/news": news,
  "/business/letters": { letters: [letter] },
  "/business/leave": ({ query }) =>
    query.get("person") ? myLeave(people[2], true) : myLeave(people[1], false),
  "/business/leave/waiting": {
    leave: [
      { ...asked, left: 9, limited: true, away: ["Priya Raman"], for: "" },
    ],
  },
  "/business/leave/calendar": ({ query }) => ({
    from: query.get("from"),
    until: query.get("until"),
    people: people.slice(0, 3).map(({ id, name }) => ({ id, name })),
    leave: [leave("l1", people[1], day(2), day(4)), asked],
    holidays: [day(5)],
  }),
  "POST /business/leave/check": {
    days: 4,
    skipped: 2,
    left: [{ year, left: 8.5 }],
    away: ["Sam Okafor"],
    to: "Alex Fournier",
    problem: "",
  },
  "POST /business/leave": { state: "asked" },
  "POST /business/leave/l2/answer": {},
  "/business/calendar": { active: false, url: "" },
  "/business/time": mine,
  "/business/time/team": { sheets: [theirs] },
  "POST /business/time/hours": {},
  [`POST /business/time/${monday}/answer`]: {},
  "/business/companies": { companies: [], total: 0 },
  "/business/equipment": ({ query }) => ({
    items: query.get("person") ? [items[0]] : items,
  }),
  "/business/equipment/devices": { devices: [] },
  "POST /business/equipment": items[1],
  "POST /business/equipment/e1/confirm": {},
  "POST /business/equipment/e2/hand": {},
  "/business/checklists": {
    checklists: [joining, leaving],
    accounts: true,
    joinAt: "08:00",
    leaveAt: "17:00",
    zone: "America/Toronto",
  },
  "POST /business/checklists": joining,
  "POST /business/checklists/c1/steps/s2": joining,
  "POST /business/checklists/c2/steps/s5": leaving,
  "POST /business/people/p4/guest": {
    url: "https://wmi.example/public/start/abc",
  },
  "/business/personal-data": {
    requests: [
      request("r1", "copy", "Jo Lindqvist"),
      request("r2", "delete", "Lee Park", { dueOn: day(-1) }),
    ],
    holds: [
      {
        personId: "p3",
        person: "Sam Okafor",
        reason: "Insurance claim",
        by: "ada",
        at: ago(8),
      },
    ],
    ending: [papers[1]],
  },
  "POST /business/personal-data": {},
  "PUT /business/people/p3/hold": {},
  "/business/people/p2/jobs": { jobs: [job] },
  "POST /business/people/p2/jobs": { jobs: [job] },
  "/business/people/p2/documents": { documents: papers },
  "/business/people/p2/private/views": { views },
  "POST /business/people/p2/private/open": {
    ...secret,
    newBank: { ...secret.bank, number: "009-88776" },
    bankBy: "dana",
    pay: { j1: { amount: "98000.00", currency: "CAD", per: "year" } },
  },
  "POST /business/people/p2/private/bank": {},
});
const at = (page, query = "") =>
  "#Business%20" + encodeURIComponent(page) + (query && "?" + query);
const sent = (path) => app.calls.findLast((c) => c.path === path)?.body;
const shown = (scope, name) => scope.getByRole("button", { name, exact: true });
/** done waits until the app has sent something to a path. */
async function done(end) {
  for (let i = 0; i < 100; i++) {
    if (app.calls.some((c) => c.path.endsWith(end))) return;
    await new Promise((r) => setTimeout(r, 50));
  }
  assert.fail("Nothing was sent to " + end);
}
/** form fills and saves a dialog that `open` opens. */
async function form(page, open, fill, save) {
  await open.click();
  const dialog = page.getByRole("dialog");
  await fill(dialog);
  await shown(dialog, save).click();
  await dialog.waitFor({ state: "detached" });
}
const pages = {
  "my-page": [at("my page"), "My Page"],
  "team-member": [at("my page", "person=p3"), "Sam Okafor"],
  leave: [at("leave"), "Leave"],
  joining: [at("joining and leaving"), "Joining and Leaving"],
  time: [at("time sheets"), "Time Sheets"],
  equipment: [at("equipment"), "Equipment"],
  policies: [at("policies and news"), "Policies and News"],
  "personal-data": [at("personal data"), "Personal Data"],
  "person-jobs": [at("directory", "person=p2&tab=jobs"), "Dana Whitfield"],
  "person-documents": [
    at("directory", "person=p2&tab=documents"),
    "Dana Whitfield",
  ],
  "person-private": [
    at("directory", "person=p2&tab=private"),
    "Dana Whitfield",
  ],
};
try {
  for (const [name, [hash, title]] of Object.entries(pages)) {
    const page = await app.open(hash);
    await page
      .getByRole("heading", { name: title, level: 1 })
      .waitFor({ timeout: 8000 });
    await app.shoot(page, "people-" + name);
    await page.context().close();
    await app.narrow(hash);
  }

  // My Page: sign with the full name, accept a policy, confirm equipment.
  let page = await app.open(at("my page"));
  await form(
    page,
    shown(page, "Sign Remote Work Agreement"),
    async (dialog) => {
      await dialog.getByRole("button", { name: /^Download/ }).click();
      await dialog.getByLabel(/^Your Full Name/).fill("Dana Whitfield");
      await dialog.getByRole("checkbox", { name: /^I have read/ }).check();
      await app.shoot(page, "people-sign");
    },
    "Sign",
  );
  assert.equal(sent("/business/documents/x1/sign").name, "Dana Whitfield");
  await shown(page, "Read Acceptable Use").click();
  let dialog = page.getByRole("dialog");
  await dialog.getByRole("checkbox", { name: /^I have read/ }).check();
  await app.shoot(page, "people-policy");
  await dialog.getByRole("button", { name: /Accept/ }).click();
  await done("/y1/accept");
  await shown(page, "I Have ThinkPad T14")
    .or(page.getByRole("button", { name: "I have ThinkPad T14" }))
    .first()
    .click();
  await page.getByText("You confirmed that you have ThinkPad T14.").waitFor();
  await form(
    page,
    shown(page, "Edit your details"),
    async (d) => {
      await d.getByLabel("Home Address").fill("4 Elm Street");
      await app.shoot(page, "people-details");
    },
    "Save",
  );
  assert.equal(sent("/business/me/private").address, "4 Elm Street");
  assert.equal(sent("/business/me/private").newBank, undefined);
  await page.context().close();

  // Leave: the request says what it comes to; a manager answers one.
  page = await app.open(at("leave"));
  await form(
    page,
    shown(page, "Request Leave"),
    async (d) => {
      await d.getByLabel(/^First Day Away/).fill(day(30));
      await d.getByLabel(/^Last Day Away/).fill(day(35));
      await d.getByText(/8\.5 days left/).waitFor();
      await app.shoot(page, "people-leave-form");
    },
    "Send Request",
  );
  await page.getByText("The request was sent.").waitFor();
  assert.deepEqual(sent("/business/leave"), {
    personId: "p2",
    kind: "vacation",
    from: day(30),
    until: day(35),
    half: false,
    note: "",
  });
  await shown(page, "Approve the leave of Sam Okafor").click();
  await done("/l2/answer");
  assert.equal(sent("/business/leave/l2/answer").approve, true);
  await shown(page, "Leave Rules").click();
  dialog = page.getByRole("dialog");
  await dialog
    .getByLabel("Days a year of Vacation", { exact: true })
    .fill("22");
  await app.shoot(page, "people-leave-rules");
  await shown(dialog, "Save Rules").click();
  await dialog.waitFor({ state: "detached" });
  assert.equal(sent("/business/people/settings").kinds[0].days, 22);
  assert.equal(sent("/business/people/settings").revision, 5);
  await shown(page, "Stand-In").click();
  await app.shoot(page, "people-stand-in");
  await page.keyboard.press("Escape");
  await page.context().close();

  // Checklists: tick a step, let an account end, a page for a new starter.
  page = await app.open(at("joining and leaving"));
  await page.getByRole("checkbox", { name: /Collect their details/ }).click();
  await done("/c1/steps/s2");
  assert.deepEqual(sent("/business/checklists/c1/steps/s2"), {
    done: true,
    let: false,
  });
  await shown(page, "Let it run: Turn off the account").click();
  await app.shoot(page, "people-let");
  await shown(
    page.getByRole("alertdialog").or(page.getByRole("dialog")),
    "Let It Run",
  ).click();
  await done("/c2/steps/s5");
  assert.equal(sent("/business/checklists/c2/steps/s5").let, true);
  for (const [button, name] of [
    ["Someone Is Joining", "people-joining-form"],
    ["Someone Is Leaving", "people-leaving-form"],
    ["Usual Steps", "people-usual-steps"],
  ]) {
    await shown(page, button).click();
    await app.shoot(page, name);
    await page.keyboard.press("Escape");
    await page.getByRole("dialog").waitFor({ state: "detached" });
  }
  await page.context().close();

  // Hours are typed as 1:30 and sent as minutes; the week is sent as shown.
  page = await app.open(at("time sheets"));
  await form(
    page,
    shown(page, "Add Hours"),
    async (d) => {
      await d.getByLabel(/^Hours/).fill("1:30");
      await d.getByLabel(/^What You Did/).fill("Planning");
      await app.shoot(page, "people-hours");
    },
    "Add Hours",
  );
  assert.equal(sent("/business/time/hours").minutes, 90);
  await shown(page, "Approve the hours of Sam Okafor").click();
  await done(monday + "/answer");
  await shown(page, "Export for Payroll").click();
  await app.shoot(page, "people-payroll");
  await page.context().close();

  // Equipment goes to someone, who is asked to confirm it.
  page = await app.open(at("equipment"));
  await form(
    page,
    page.getByRole("button", { name: /^Hand out Server Room Key/i }),
    async (d) => {
      await d.getByRole("combobox").first().click();
      await page.getByRole("option", { name: /Sam Okafor/ }).click();
      await app.shoot(page, "people-hand-out");
    },
    "Hand Out",
  );
  assert.equal(sent("/business/equipment/e2/hand").personId, "p3");
  await shown(page, "Add Item").click();
  await app.shoot(page, "people-item-form");
  await page.context().close();

  // Policies, news and letters.
  page = await app.open(at("policies and news"));
  await shown(page, "Remind people of Acceptable Use").click();
  await done("/y1/remind");
  await page.getByRole("tab", { name: /^News/ }).click();
  await shown(page, "Write News").click();
  await app.shoot(page, "people-news-form");
  await page.keyboard.press("Escape");
  await page.getByRole("tab", { name: /^Letter Templates/ }).click();
  await page.getByText("Confirmation of Employment").first().waitFor();
  await app.shoot(page, "people-letters");
  await page.context().close();

  // Private details need a reason, and hide on request.
  page = await app.open(at("directory", "person=p2&tab=private"));
  await form(
    page,
    shown(page, "Show Details"),
    () => app.shoot(page, "people-reason"),
    "Show for 5 Minutes",
  );
  assert.ok(sent("/business/people/p2/private/open").reason);
  await page.getByText("$98,000.00 a year").waitFor();
  await app.shoot(page, "people-private-open");
  await shown(page, "It Is Right").click();
  await page.getByText("The new bank account counts from now on.").waitFor();
  assert.deepEqual(sent("/business/people/p2/private/bank"), { accept: true });
  await shown(page, "Hide").click();
  await page.getByText("Sealed").waitFor();
  await page.context().close();

  // Someone without a right has their own page and leave, and no more.
  me = { ...all, customers: "", people: "", hr: false, leads: false };
  page = await app.open(at("my page"), { scheme: "dark" });
  await page
    .getByText("Lock your screen")
    .or(page.getByText("Read Acceptable Use"))
    .first()
    .waitFor();
  await app.shoot(page, "people-my-page-dark");
  await page.context().close();
  page = await app.open(at("leave"));
  await shown(page, "Request Leave").waitFor();
  for (const name of ["Leave Rules", "Approve the leave of Sam Okafor"])
    assert.equal(await shown(page, name).count(), 0);
  await page.context().close();
  me = { ...me, self: "" };
  page = await app.open(at("time sheets"));
  await page.getByText("Your Account Is Not in the Directory").waitFor();
  await page.context().close();
  assert.deepEqual(
    [...app.missing].filter((x) => x.includes("/business")),
    [],
  );
  console.log("Business, People: passed");
} finally {
  await app.close();
}
