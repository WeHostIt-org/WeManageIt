# Business

**Business** keeps the companies you work with, their contacts, and the people who work for you, next to the servers and requests they belong to.

The workspace is hidden until an administrator shows it, because most installations have no use for it.

## Turn it on

1. Open **Security & Access → Identity & Access → Sections**, choose who it is for in **Applies To**, and set **Business** to **User's Choice**, or to **Always Shown** for a group or person while everyone else stays without it. It then appears in the workspace switcher, under Team. See [Hidden sections](SECTIONS.md).
2. Give the people who need it one of the rights below. Administrators have them all.

| Right | Allows |
|---|---|
| **Read customers** (`business.customers.read`) | See companies with their contacts and notes |
| **Manage customers** (`business.customers.manage`) | The same, and add, change, import, archive and delete them |
| **Read the people directory** (`business.people.read`) | See everyone who works here, and the org chart |
| **Manage the people directory** (`business.people.manage`) | The same, and add, change, import and delete people |

Read customers and Manage customers show full email addresses, those of customer accounts too, which Work masks for most agents. Give them with that in mind. See [Permissions](PERMISSIONS.md).

## Companies

**Companies** lists everyone you work with: customers, prospects, suppliers and partners. Search by name, city or contact, and narrow the list by kind or by who looks after them.

Open a company for its contacts, details and notes. **Looked After By** is someone from the [directory](#directory).

**Archive** takes a company off the list and keeps everything about it. Tick **Archived** to see those, and choose **Restore** to bring one back. **Delete** removes the company with its contacts and notes, and cannot be undone.

### Organisations in Work

Every [organisation in Work](WORK.md#customers-and-organisations) is a company here, and nobody types it twice:

- An organisation added in Work appears as a customer. One with the name of a company you already have joins that company.
- Its members appear as contacts, with the name and email address of their customer account. You can add their role, phone number and notes.
- Renaming the company renames the organisation. Work has no rename of its own.
- A company that is an organisation cannot be deleted, because requests name it. Archive it instead.

Adding a company here makes no organisation in Work, and a contact gets no account.

### Contacts

A contact is someone at a company. They need no account. One contact of each company can be the **Main contact**, who is listed first.

## Directory

**Directory** lists everyone who works here: role, team, who they report to, location, work contact details, first day and last day.

A person here is not an account. Someone can be in the directory before their first day or after their last, and adding, changing or deleting them never creates an account, blocks one or changes what it may do. **WeManageIt Account** links the two, so that others can see which account is whose.

- **Org Chart** shows who reports to whom. People who left are not on it; whoever reported to them stands on their own until you choose a new manager.
- For someone who leaves, set their **Last Day** instead of deleting them. They leave the list after that day, and **People who left** shows them.
- **Add from Accounts** adds everyone who can sign in and is not in the directory yet. Customer accounts are not offered.

Keep private matters out of the directory: everyone with the right to read it sees all of it.

## Import from CSV

Open the **…** menu beside **Add Company** or **Add Person** and choose what to import. The dialog shows what each row would do before anything changes, and **Download Empty File** gives you a file with the right columns.

| File | Columns |
|---|---|
| Companies | Name, Kind, Website, Email, Phone, Address, City, Country, Owner, Since, Notes |
| Contacts | Name, Company, Title, Email, Phone, Main, Notes |
| People | Name, Title, Team, Manager, Location, Email, Phone, First Day, Last Day |

- Only **Name** is needed, and **Company** for contacts. Common other names, such as Department for Team, are understood, and the dialog names the columns it does not use.
- A row for a company, contact or person you already have changes that record. Importing the same file twice adds nothing.
- An empty cell changes nothing.
- Dates are written year first, such as `2026-01-31`.
- Rows with a mistake are left out and say why. The others are imported.
- A file has at most 5,000 rows and 2 MB, separated by commas, semicolons or tabs.

Import people before companies when the companies name an owner, and companies before contacts.

## What stays out

- **Tenants.** Business holds the records of the company that runs WeManageIt. [Tenants](TENANCY.md) cannot open it, whatever rights they have.
- **AI.** The MCP server has no tools for Business, so AI clients cannot read or change these records.
- **A list of customers for billing.** Prices, invoices and payments stay in your billing system; see [Billing integration](BILLING-INTEGRATION.md).

Every change is in the [audit trail](AUDIT.md) under actions that begin with `business.`.

## API

The pages use `/api/business/companies`, `/api/business/contacts` and `/api/business/people`, which [API tokens](API.md) with the same rights can use too. Changing a record sends back the `revision` it was read with; if someone saved in between, the answer is 409 and nothing changes.

## Tests

`TestBusiness` covers the API through the whole server with Work beside it. The module's own tests cover rights, companies, organisations, people and imports against PostgreSQL. `web/tests/business.mjs` opens every page in a browser, at desktop and phone width, and checks what each form sends.
