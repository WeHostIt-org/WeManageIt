// The Business workspace: companies, one company, the directory, the org
// chart and one person fit a phone, and what each form sends. Run it after
// a build:
//   npm run test:business
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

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
  revision: 1,
  account: "",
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
let level = "manage";
const app = await mockApp({
  "/business": () => ({
    customers: level,
    people: level,
    work: true,
    owners: [{ id: "p2", name: "Dana Whitfield" }],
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
        member: true,
      }),
      contact("k2", "Tom Becker", { title: "Accountant" }),
    ],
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
  // A contact keeps what the form does not change.
  await page.getByRole("button", { name: "Tom Becker" }).click();
  let dialog = page.getByRole("dialog");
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
    revision: 1,
  });
  await page.goBack();
  await page.getByRole("heading", { name: "Companies", level: 1 }).waitFor();
  await page.getByRole("searchbox", { name: "Search companies" }).fill("zzz");
  await page.getByText("No Matches").waitFor();
  await page.getByRole("button", { name: "Clear Filters" }).click();
  await page.getByRole("link", { name: "Northwind Dental" }).waitFor();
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
  await page.getByRole("button", { name: "Add several people" }).click();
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
  await page.getByRole("button", { name: "Add several people" }).click();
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
  await page.getByText("Tom Becker").waitFor();
  assert.equal(await page.getByRole("button", { name: "Edit" }).count(), 0);
  assert.equal(
    await page.getByRole("button", { name: "Add Contact" }).count(),
    0,
  );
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
