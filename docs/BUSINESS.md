# Business

**Business** keeps the companies you work with, their contacts, and the people who work for you, next to the servers and requests they belong to. It also keeps what you are selling, what you promised, and how each customer is doing, and looks after leave, time sheets, equipment and documents of the people here. Quotes, contracts, purchases, spare parts and expenses have their place here too, and so do invoices, budgets and what is left of each customer. Your accounting stays in QuickBooks, Xero or whatever you use.

The workspace is hidden until an administrator shows it, because most installations have no use for it.

## Turn it on

1. Open **Security & Access → Identity & Access → Sections**, choose who it is for in **Applies To**, and set **Business** to **User's Choice**, or to **Always Shown** for a group or person while everyone else stays without it. It then appears in the workspace switcher, under Team. See [Hidden sections](SECTIONS.md).
2. Give the people who need it one of the rights below. Administrators have them all.

| Right | Allows |
|---|---|
| **Read customers** (`business.customers.read`) | See companies with their contacts, notes, timeline, health, deals, leads and follow-ups |
| **Manage customers** (`business.customers.manage`) | The same, and add, change, import, archive and delete them |
| **Read the people directory** (`business.people.read`) | See everyone who works here, and the org chart |
| **Manage the people directory** (`business.people.manage`) | The same, and add, change, import and delete people, their jobs, leave rules, checklists, equipment, policies and news, and answer anyone's leave and hours |
| **HR records** (`business.hr`) | Open private details, pay and documents, write letters, check new bank accounts, and answer requests about personal data |
| **Read contracts and quotes** (`business.contracts.read`) | See the service catalogue, contracts and quotes with their prices, but not what services cost you |
| **Manage contracts and quotes** (`business.contracts.manage`) | The same with costs and margins, and change the catalogue and contracts, and write, send and close quotes. Choosing a company needs Read customers too |
| **Read purchasing** (`business.purchasing.read`) | See everyone's purchases and expenses, and suppliers, bills, price requests and stock |
| **Manage purchasing** (`business.purchasing.manage`) | The same, and order, receive, answer anyone's requests but their own, ask suppliers for prices, change stock, mark expenses as paid, and set the spending rules |
| **Read invoices, margin and budgets** (`business.money.read`) | See invoices, what customers owe, margin, cost centres, budgets and what an hour of work costs |
| **Manage invoices, margin and budgets** (`business.money.manage`) | The same, and connect the accounting system, change and send invoices, remind customers, and set rates, cost centres and budgets |

Read customers and Manage customers show full email addresses, those of customer accounts too, which Work masks for most agents. Give them with that in mind. See [Permissions](PERMISSIONS.md).

Where administrators' [duties are separated](PERMISSIONS.md), HR records does not come with being an administrator: give it to the people who need it.

Everyone in the directory who has an account can use [My Page](#my-page), Leave and Time Sheets for themselves, ask for [purchases](#purchasing) and claim [expenses](#expenses). That needs none of these rights, only that the workspace is shown to them. Managers can do the same for those who report to them, directly or further down.

## Companies

**Companies** lists everyone you work with: customers, prospects, suppliers and partners. Search by name, city or contact, and narrow the list by kind, health, who looks after them, or any of your [own fields](#own-fields). Click a column's name to sort by it.

Open a company for everything about it. **Looked After By** is someone from the [directory](#directory).

- **Timeline** puts calls, meetings, emails and notes that people logged together with the company's requests and incidents, newest first. **Log a Call** and **Add Note** add to it.
- **Requests** and **Open Requests** are the issues shared with its organisation in Work. **Raise a Request** adds one for them.
- **Servers** are the servers, monitors and other assets from Inventory that you link to it. One asset can belong to several companies.
- **Incidents** are those of its linked servers.
- **Contacts**, **Follow-Ups**, **Deals**, [Billing Details](#billing-details), **Details** and **Notes**.

**Requests**, **Servers** and **Incidents** in the sidebar show the same for all companies together. Nothing is copied: they read Work, Inventory and Incidents, and you see only what your rights there allow. Where something is left out because of them, the page says how many.

### Health

A customer's health is a score from 0 to 100, made from up to four parts:

| Part | Counts |
|---|---|
| Uptime | How much of the last 30 days its linked servers and monitors answered |
| SLAs Met | How many response and resolution goals its requests met in 30 days |
| Ratings | What its people answered to surveys after a request |
| Open Requests | How many are open, and how many for over 7 days |

80 and more is Healthy, 60 to 79 is Watch, and less is At Risk. A part with nothing measured is left out, and the others count for more. **How It Is Scored** says what each part counted for, and changes how much each one matters.

**Archive** takes a company off the list and keeps everything about it. Tick **Archived** to see those, and choose **Restore** to bring one back. **Delete** removes the company with its contacts and notes, and cannot be undone.

### Saved lists and bulk changes

**All Companies** and **At Risk** are always there as tabs. Set filters and an order, then choose **Save This List** to keep them as a tab of your own. People who manage customers can share a list with everyone who sees companies. A list keeps the filters, not the companies, so new ones that fit appear by themselves.

Tick companies in the table to change several at once:

- **Change** sets who looks after them, their kind, since when, payment terms or one of your own fields. It says what happens to each company before anything changes, and **Past Imports** undoes it for 14 days.
- **Export** downloads a CSV file with the ones you ticked.
- **Archive** takes them off the list. Tick **Archived** to restore them.

### Own fields

**Own Fields**, in the **…** menu, adds what you want to know about companies, contacts, deals and people. A field holds text, a number, a date, yes or no, one or several of a list, a link, or a person.

- A field can be a column in the table, and it can be required in forms. Imports do not ask for required fields.
- Fields also appear in filters, bulk changes, imports and exports.
- Its kind stays once it is made. Writing another name on a choice's line renames that choice everywhere. Taking a choice or a field away takes it from every record, after a question.

### Billing details

**Billing Details** on a company's page keeps what quotes and invoices need: the legal name, tax numbers, payment terms, where invoices go, and whether an order number is needed.

- A tax number is checked for how it is written: Canada's GST/HST and QST, VAT in the EU and the United Kingdom, and the EIN of the United States. Numbers of other countries are kept as written.
- **Check With the EU** asks the EU's VIES service whether an EU number is registered. It sends the number and nothing else, and only when you choose it.
- A company that pays no tax needs a reason, and can have the last day of its certificate. Whoever looks after the company gets a notification 30 days before that day.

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

Everyone with the right to read the directory sees this part of someone's page. **Private Details** and **Documents** are tabs for people with the HR records right.

### Jobs

**Jobs** on someone's page is their history: role, team, manager, location, probation and pay, each from a day. A change with a later first day is planned, and the directory changes on that day by itself. Someone can have a second job for a while beside their main one. Only people with the HR records right see or set pay.

### Private details

The home address, private email and phone, birthday, tax number, emergency contact, bank account and pay are encrypted. The person sees and changes their own on My Page.

- Anyone else has to choose a reason to open them. The person can read who it was, when and why, and so can the audit trail. The details hide again after 5 minutes.
- A new bank account counts only after a second person has checked it, so that a stolen session cannot send someone's pay elsewhere. Ask the person face to face or by phone.

### Documents and letters

**Documents** keeps contracts, certificates and other files, encrypted, each up to 10 MB. Set **Ends On** for a reminder before a permit or certificate runs out, and choose whether the person sees it on My Page.

**Ask them to sign it** puts the document on their My Page. They download it, type their full name and agree. Their name, the time, the address they signed from and a fingerprint of the file stay with it. This is a simple electronic signature. Some contracts need a stronger kind, or paper: ask a lawyer where that matters.

**Write a Letter** fills in a template from **Policies and News → Letter Templates** and adds it as a PDF. Letters in a script that the PDF's fonts do not have, such as Arabic or Chinese, become a text file.

## My Page

**My Page** is where someone sees and does everything about their own work: policies to read, documents to sign, leave, hours, news, equipment, jobs, private details and who opened them. Managers also find their team there. A team member's page shows their leave and jobs, and their documents and pay only if **Personal Data → Rules** says so.

## Leave

**Request Leave** says at once how many working days it is, what is left after it, who answers, and who of the team is away in the same days.

- A request goes to the person's manager, or to whoever stands in for them. Without a manager, it goes to people who manage the directory. If there is nobody above someone at all, their leave is approved at once.
- **Stand-In** names someone who answers in your place while you are away.
- **Who Is Away** shows two weeks. Kinds that are marked **Shows only as away**, such as sick leave, show nobody but the person and those who manage people what they are.
- Approved leave is also an absence in [Work](WORK.md), so sprints and assignments know about it. Withdrawing it takes the absence away.
- **Add to Your Calendar** makes a private address for your calendar app.

**Leave Rules** sets the kinds of leave, the days a year, how many move to the next year, and which need approval. Working days, public holidays and days a year can differ by location. Calendars of public holidays for four Canadian provinces, the United States, and England and Wales come with WeManageIt. Write any other day into **Other Days Off**. What is left is counted from the rules each time, so a changed rule is right at once, and someone who starts or leaves during a year gets a part of the days. **Change Days** on a person's leave corrects their number, with a note.

## Joining and leaving

One checklist holds the paperwork, access and equipment for someone who starts or leaves. **Usual Steps** sets what new checklists begin with and who does each step: the manager, the person, HR, or someone you name. Everyone with a step gets a notification.

- **Switches the Account On** and **Ends the Account** can run by themselves, at a time you choose on the first or last day. An administrator has to choose **Let It Run** for each one, with a recent sign-in, and has to be an administrator still when the time comes. Ending an account ends its sessions and API keys and hands what it owns to the person you chose.
- A step that fails says why and is not tried again by itself.
- Equipment the person still has is listed, so that it comes back.

**A Page for Them**, in a checklist's **…** menu, makes a private address for someone who has no account yet. There they sign documents, read policies and hand in their details before the first day. The page never shows details that were saved. The address works for at most 90 days, and you can end it earlier.

## Time sheets

A week fills itself from the work logs in [Work](WORK.md), with the customer each task was for. **Add Hours** is for time that was not on a task. Check the week and choose **Send for Approval**. A manager approves it or asks for a change. An approved week keeps its hours as they were, and says so if a work log changes later.

**Export for Payroll** downloads the approved hours and days of leave of everyone between two days, as a CSV file. WeManageIt does not calculate pay or tax.

## Equipment

**Equipment** is what people are given to work with: laptops, phones, keys and cards. An item can be a device from [Inventory](INVENTORY.md), or stand on its own. **Hand Out** gives it to someone, who can be asked to confirm on My Page that they have it. **Take Back** returns it to the shelf. Each item keeps the list of who had it.

## Policies and news

A policy is a text that people have to read and accept. Write it here, or take a page from [Docs](DOCS-WORKSPACE.md). Each version keeps its own copy of the text, so what somebody accepted stays known, and a new version asks everyone again. It can be for one team or location. The list shows who still has to read it, and **Remind** tells them.

**News** shows on My Page for everyone, or for one team or location, until the day you choose.

## Personal data

People can ask for a copy of what you keep about them, or for its deletion. **Personal Data** lists those requests with the day an answer is due, 30 days after they asked. Check what the law where you are asks for.

- **Download Copy** is a ZIP file with everything in Business about them, their documents included.
- **Delete Data** works for people who have left. It says what goes now, and what has to stay and until when. It cannot be undone.
- **Rules** says how many years to keep hours, leave, documents and private details after someone's last day. Nothing is deleted by itself until you set a number.
- **Holds** keep everything of one person, such as during a legal case, whatever the rules say.

## Deals

**Deals** is what you are selling. **Board** has a column for each stage: New, Talking, Quote Sent, Agreed and Lost. Choose another stage on a card to move it. A prospect whose deal is agreed becomes a customer. Agreed and lost deals leave the board after 90 days.

Amounts are in one currency, which **Currency** changes for all of them. They keep their number, because nothing is converted.

### Leads

**Leads** are people who asked about your services and are not a deal yet.

- **Lead Form** opens a public page that anyone can write on, with an address to share and a line of code to put it on a page of your website. The box that allows news by email is off to begin with, and the answer is kept with its date.
- **Who Gets New Leads** shares them out: people take turns, the first rule whose words a lead mentions decides, or nobody gets them until someone takes one.
- **Make Deal** adds a deal, and a prospect with its contact, or uses the company with that name.
- **Not a Fit** sets a lead aside. Those are deleted after 90 days, unless you choose another time in the form's settings.

The form limits how often one address can write, and holds back what looks like spam: such a lead is marked and given to nobody. The form asks people for personal details, so mention it in your privacy notice.

### Forecast

**Forecast** adds up open deals by the month in **May Be Agreed On**. **Expected** is each deal's value times the chance of its stage, which **Chance per Stage** changes. After 20 closed deals it suggests the chances from your own results.

## Reports

**Reports** shows sales, customers, support and people side by side, as charts or as tables, for the last 12 months, this quarter, this year or days you choose.

| Report | Over time | And in all |
|---|---|---|
| Sales | New monthly income from agreed deals | Deals agreed, share won, days to agree, one-time sales |
| Customers | Customers at the end of each month | Joined, left, average health |
| Support | Requests raised | First replies and solutions in time, rating |
| People | People at the end of each month | Joined, left, average stay |

A month at most shows days, a quarter weeks, and more than that months. Narrow the first three by who looks after the customer, or by a saved list, which is how your own fields reach the reports. Each report needs the right to its records.

**Export CSV** downloads every number. **Send on a Schedule** emails them to you, or to everyone who manages customers, each Monday or on the first of the month. The email has the main numbers and the CSV file. Someone who loses the right to a report stops getting it.

## Follow-ups

**Follow-Ups** is what you promised customers: calls, meetings and tasks, grouped into Overdue, Today, Next 7 Days and Later. Each one is a task in Work, in a project you choose with the first one, so only people who can see that project see it.

- Tick one when it is done. That finishes its task and puts it on the customer's timeline. A task whose workflow asks for more has to be finished in Work.
- A reminder comes 15 minutes before or at 8 the morning before, as a notification to whoever does it.
- Someone who changes the due date in Work moves the follow-up here too.
- **Add to Your Calendar** makes a private address that Google Calendar, Outlook and Apple Calendar can read. It is shown once. It uses the same key as your calendar from Work, so a new address ends both old ones.

## Playbooks

A playbook creates tasks in Work when something happens to a customer: a task for whoever looks after them, with a sub-task for each step. **Playbooks** shows the ones that run now, and those to turn on:

| Playbook | Starts when |
|---|---|
| New Customer | Someone becomes a customer |
| Health Drops Below 60 | The score falls below 60 |
| No Contact in 90 Days | Nobody logged anything for 90 days |

**New Playbook** makes your own, and **Start Playbook** in a company's **…** menu starts one by hand. A playbook starts once until its reason has passed: a score has to recover before it can drop again.

Each playbook is a [Flow](FLOWS.md), so only administrators turn them on, and **Edit in Flows** can add any other node. It runs with the rights of whoever saved it last. Its [events](FLOWS-WMI-NODES.md#wemanageit-event-trigger) can start other Flows as well.

## Services and quotes

**Service Catalogue** is what you sell: each service with its price, what it costs you, and whether it is billed every month, every year, by the hour or once. Tick **Each One Covers a Server** for services that are counted by server. A changed price is for new quotes. Contracts and quotes keep the one they were made with.

**Numbers and Terms** sets who quotes are from, the numbers they get, the [policy](#policies-and-news) that goes with them as terms, how long they are valid, and the discount above which someone has to approve.

**Write Quote** starts a draft. Choose services and quantities on the left, and see on the right what the customer will see. The margin is only for people who manage contracts, and for whoever is asked to approve.

1. A discount above your limit needs **Ask for Approval** first. It goes to the person you named, or to whoever the author reports to. Any change to the draft after that asks again.
2. **Send Quote** gives it a number and makes a private page for the customer. Email it with a PDF, or copy the address, which is shown once. Sending again makes a new address and ends the old one.
3. On that page the customer accepts, declines or asks a question, without an account. Their name, order number, the time, the address they answered from and a fingerprint of the quote are kept. This is a simple electronic acceptance. Ask a lawyer where a contract needs more.
4. An accepted quote makes the contract, marks its deal as agreed, and turns a prospect into a customer. **Record an Answer** does the same for one that came by phone or on paper.

A quote that was sent does not change. **Correct** starts a draft that takes its place once it is sent. Numbers are given in order when a quote goes out, so there are no gaps and none is used twice.

## Contracts

**Contracts** shows what each customer pays for and until when. A contract is due for renewal 60 days before its last day, and whoever looks after the customer gets a notification then. **Quote the Renewal** starts a quote with the same services from the day after.

- **What They Pay For** lists its services, the discount and what it comes to each month, before tax.
- **Covered Servers** compares the servers you marked as covered with those that are paid for, and shows servers of the customer that no contract covers.
- **Service Levels** puts what you promised beside what was measured in 30 days: uptime from the linked servers, and first replies from Work. Hours that are included are compared with the time logged this month.
- **Documents** holds the signed quote and any file you add, encrypted, each up to 10 MB.

A contract that a customer accepted cannot be deleted. Set its last day instead.

## Purchasing

Anyone in the directory can choose **Request a Purchase**. Above the amount in the **Spending Rules** it waits for approval by the person named there, or by whoever they report to. Nobody approves their own, unless there is nobody else to ask, and then it is approved at once.

1. **Mark Ordered** gives an approved purchase its number. WeManageIt sends nothing to the supplier: download the PDF, or order in their shop.
2. **Receive** takes in what arrived, all of it or a part. Parts you keep go into stock at the price you paid.

**Bills** are what suppliers send. Add each one with its file, and it is compared with its order: whether it is more than was ordered, whether everything arrived, and whether it is a copy of a bill you already have. A copy cannot be approved. Approving a bill pays nothing.

**Price Requests** ask several suppliers for the same list. Each gets a private page, by email or as an address you copy, and fills in prices, delivery time and how long the offer stands. You can also type in what they told you. The lowest full answer is marked, and **Order Here** makes the purchase.

**Suppliers** are companies of the kind Supplier, with what you bought in 12 months and how long delivery took.

## Stock

**Stock** is spare parts at each place, with how many to keep at least. **Use a Part** takes parts out for a server or a customer. **Count Stock** corrects the numbers, and says so if someone else changed one meanwhile. Open a part for everything that happened to it.

## Expenses

Anyone in the directory can **Claim an Expense** with its receipt, and charge it to a customer. It goes to whoever they report to. A claim above the limit for its category can still be sent, and whoever answers sees by how much. **Download for Payroll** is a CSV file of approved claims, and **Mark as Paid** records that they were paid. WeManageIt pays nothing itself.

Purchases and expenses can name a [project](#margin) and a [cost centre](#margin), once there are some.

## Invoices

**Invoices** works out what to bill each customer for a month, so that nobody has to collect it: the services in their [contracts](#contracts), hours over the ones included, projects, and expenses charged to them. A contract that begins or ends within the month is billed by the day.

1. **Drafts** has one row for each customer. Open one to change its lines, add an order number, or bill nothing this month. A draft you changed stays as you left it; **Work It Out Again** lets it follow contracts and hours again.
2. Drafts that need a look are not chosen by themselves: hours went over the included ones, or the month is not over. One without an order number the customer needs cannot be sent.
3. **Send** hands the chosen drafts to your accounting system. They arrive there as drafts. The accounting system numbers them, works out the tax that counts, and sends them to the customer when you say so there.

**Sent** and **Who Owes What** show numbers, dates and payments as your accounting system has them, read every hour. **Read Again** asks at once. An invoice is sent once: if the answer to sending it gets lost, WeManageIt looks for it before it tries again.

### Accounting

Open **Accounting** to choose where invoices go.

| Choice | What happens |
|---|---|
| **QuickBooks Online**, **Xero** | Invoices go there as drafts, and payments are read back. You connect with an app of your own at Intuit or Xero, which takes some minutes to make. Its secret and the sign-in are stored encrypted |
| **A CSV File** | Nothing leaves WeManageIt. **Approve** fixes a month's invoices, **Download as CSV** gives you a file for any other system, and **Note a Payment** in an invoice's menu records what was paid |

To connect, make the app, add the return address that the dialog shows, paste the client ID and secret, and sign in. Then choose which accounts income goes to, and which of its taxes each of yours is. WeManageIt needs a public address for this.

- **Bill services before the month they are for** puts January's services on December's invoice, beside December's hours.
- **Send approved bills too** sends suppliers' bills from the day you turn it on. Those you approved before stay where they are.
- The first tax is the usual one. A customer can have another in their [billing details](#billing-details), or pay none.

### Reminders

**Who Owes What** groups what is open by how late it is. **Remind** writes an email you can change before it goes. With **Change Reminders** they go out by themselves, one for each step, on working days from 8 to 20 UTC. They are off until you turn them on, and stop as soon as the invoice is paid. After the last one, whoever looks after the customer hears of it. Billing details can leave a customer out.

They need [email](NOTIFICATIONS.md) to be set up.

### The customer's private page

**Private Page** makes an address where a customer sees their open and paid invoices without an account. Reminders carry it. **New Link** ends the old address, and **End Page** ends it for good. Whoever has the address can open it.

## Margin

**Margin** shows what is left once costs are taken off, by customer, by project and by cost centre.

- **Customers** compares a month's income with servers, services, time and other costs. Server costs come from [Costs](COST.md), and a server of several customers is shared between them. A yearly price counts for a twelfth each month. **Servers of Nobody** are linked to no customer.
- **Projects** are the ones in Work. Choose the customer who pays, and whether it is billed by the hour or at a fixed price on a day. Our own projects show costs only.
- **Cost Centres** are parts of the company, such as hosting or support. Teams and people count for one by share, and a server counts for the one its inventory names. A purchase or an expense without a cost centre counts for the one of whoever asked.

**Rates** say what an hour costs and what it is billed at, for everyone, a team or a person. A person's rate wins over their team's. New rates count from the day you choose, and hours before it keep the old ones. Rates never come from anyone's pay, and private details stay out of these pages.

## Budgets

**Budgets** plan an amount for purchases, expenses, server costs, a project or a cost centre, for a month, a quarter, a year or once. **Expected** is where the period ends if spending goes on as it has, and appears once a fifth of the period has passed.

Whoever answers for a budget hears once when it reaches the percentage you set, once when it is expected to go over, and once when it is over. A purchase or an expense that goes over a budget says so to whoever approves it. Nothing is stopped.

## Import from CSV

Open the **…** menu beside **Add Company** or **Add Person** and choose what to import. The dialog shows what each row would do before anything changes, and **Download Empty File** gives you a file with the right columns.

| File | Columns |
|---|---|
| Companies | Name, Kind, Website, Email, Phone, Address, City, Country, Owner, Since, Notes, Legal Name, Tax Numbers, Payment Terms, Invoice Email |
| Contacts | Name, Company, Title, Email, Phone, Main, Notes |
| People | Name, Title, Team, Manager, Location, Email, Phone, First Day, Last Day |

- Only **Name** is needed, and **Company** for contacts. Common other names, such as Department for Team, are understood, and the dialog names the columns it does not use.
- A row for a company, contact or person you already have changes that record. Importing the same file twice adds nothing.
- A column with the name of one of your [own fields](#own-fields) fills that field.
- An empty cell changes nothing.
- Dates are written year first, such as `2026-01-31`.
- Rows with a mistake are left out and say why. The others are imported.
- A file has at most 5,000 rows and 2 MB, separated by commas, semicolons or tabs.

**Past Imports**, in the same menu, undoes an import for 14 days. It says first what would happen: what the file added goes away, what it changed goes back to how it was, and records that someone has worked on since stay as they are.

Import people before companies when the companies name an owner, and companies before contacts.

## Export everything

**Export Everything**, in the **…** menu, puts companies with their contacts, the timeline, deals and leads, follow-ups and people in one file: CSV files in a ZIP, or JSON for another program. Choose which parts to take. It needs the right to manage what it exports. **Export This List** downloads the companies the page shows.

The file goes straight to your browser and WeManageIt keeps no copy. It holds personal details, so keep it safe. The files of companies, contacts and people can be imported again.

## What stays out

- **Tenants.** Business holds the records of the company that runs WeManageIt. [Tenants](TENANCY.md) cannot open it, whatever rights they have.
- **AI.** The MCP server has no tools for Business, so AI clients cannot read or change these records.
- **Payments, tax returns and bookkeeping.** Business holds prices, quotes, contracts, suppliers' bills and drafts of invoices, but takes and makes no payments, and it is no ledger. Your accounting system is. What [tenants](TENANTS.md) pay is another matter, in your own billing system; see [Billing integration](BILLING-INTEGRATION.md).

Every change is in the [audit trail](AUDIT.md) under actions that begin with `business.`.

## API

The pages use the paths below `/api/business/`, which [API tokens](API.md) with the same rights can use too. Changing a record sends back the `revision` it was read with; if someone saved in between, the answer is 409 and nothing changes.

## Tests

`TestBusiness`, `TestBusinessSignals`, `TestBusinessWork` `TestBusinessPeople` and `TestBusinessMoney` cover the API through the whole server with Work, Incidents, Inventory and Flows beside it. The module's own tests cover rights, companies, organisations, people, imports, own fields, lists, bulk changes, billing details, reports, exports, leave, time sheets, checklists, documents, private details, personal data, quotes, contracts, purchases, bills, price requests, stock, expenses, invoices, margin, rates, cost centres and budgets against PostgreSQL. QuickBooks and Xero are stand-ins in those tests: no test signs in to a real account. `web/tests/business.mjs`, `web/tests/business-people.mjs`, `web/tests/business-money.mjs` and `web/tests/business-invoices.mjs` open every page in a browser, at desktop and phone width, and check what each form sends.
