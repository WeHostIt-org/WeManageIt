# Changelog

Versions follow semantic versioning: major for breaking changes, minor for new features, patch for fixes. See internal/release for the rules.

## 1.53.0 — 2027-01-02

### Features

- Windows 10, 11 and Windows Server 2019, 2022 and 2025 connect with a PowerShell command or an installer (MSI), which set up the agent as a Windows service ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Devices show Windows hardware, drives, programs, services, antivirus, firewall, BitLocker, TPM and until when Microsoft gives security updates, on a page with its parts in a grouped list ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Security policies can ask Windows for an up-to-date antivirus, a firewall on every network and a version that still gets updates ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Windows updates are checked, reviewed, installed and verified after a restart with the same plans and maintenance windows as Linux packages, and a device group can leave the timing to Windows or to WeManageIt ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Windows services, scheduled tasks, processes and event logs are read and changed live on the device's page ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- PowerShell and Command Prompt terminals, PowerShell scripts, a file manager for every drive and the computer's own Remote Desktop work through the Windows agent, with no open port ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Backups on Windows read from a shadow copy, so open files are saved too, and the agent fetches restic itself ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Windows Firewall is read on the Firewall pages, and rule sets apply to it with the same preview, confirmation and automatic rollback as on Linux ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Vulnerabilities checks Windows and Edge against Microsoft's security documents and common programs against the National Vulnerability Database, and names the update that fixes each finding ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Compliance and Assessments check Windows computers against a security baseline of 30 settings, each with advice on fixing it ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Windows servers send sign-ins and account changes to Observe as lines that read the same in every language, and Detections has starter rules for guessed passwords, new administrators and a cleared Security log ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Local accounts and groups, server roles, and program updates from winget and Chocolatey are managed on a Windows device's page ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Windows servers show IIS sites and pools, Hyper-V virtual machines, Active Directory and SQL Server, with their everyday actions ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Docker on Windows works through the agent ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Creating a Proxmox guest from a Windows template sets its name, address, disk, console password and the WeManageIt agent ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))

#### Automation

- Scripts, Flows and Apps ask before you leave them with unsaved changes ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))

#### Work

- Collapse the Done column of a board to a narrow strip; your browser remembers it for each board ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Find Duplicates, on Filters, lists issues that were imported twice or have the same title or similar text ([`fca69476`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fca69476917f814473b79b91014b89996a1bd4ed))
- Clean up duplicates many at a time: move the extra copies to the trash or close them, bring over what only they have, and undo it ([`fca69476`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fca69476917f814473b79b91014b89996a1bd4ed))
- Check Import says which issues an earlier import already made, and skips them unless you import them again ([`fca69476`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fca69476917f814473b79b91014b89996a1bd4ed))
- Boards for initiatives and epics: an outline beside a project's board opens the board of each initiative, then of each epic ([`d5f50ee3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d5f50ee32b2a99baed1ccf4b1ece267779d036e9))
- Move epics between initiatives by dragging them in the outline, or from a card's menu ([`d5f50ee3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d5f50ee32b2a99baed1ccf4b1ece267779d036e9))
- An initiative can hold epics from several projects ([`d5f50ee3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d5f50ee32b2a99baed1ccf4b1ece267779d036e9))

#### Plugins

- A plugin of a whole product can have a workspace of its own in the switcher, with its tabs in the sidebar (plugin API 25) ([`67651cfe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67651cfe681f943b5dd453dc28cb09b355260522))
- A plugin can show pages of its service inside WeManageIt, in a closed frame where people sign in as themselves (plugin API 25) ([`67651cfe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67651cfe681f943b5dd453dc28cb09b355260522))
- A plugin can say when Servers are to be left alone, such as during a live event, and changes to the Servers an administrator chose then wait (plugin API 26) ([`67651cfe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67651cfe681f943b5dd453dc28cb09b355260522))
- A service can show its own people how those Servers are doing: load, open alerts and the last backup (plugin API 27) ([`67651cfe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67651cfe681f943b5dd453dc28cb09b355260522))
- A plugin can show what a connected service knows about a person on that person's page in Identity & Access, such as their roles there (plugin API 28) ([`67651cfe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67651cfe681f943b5dd453dc28cb09b355260522))

#### Audit

- Audit entries forwarded as JSON, and the JSON lines export, name their format and product, so WeManageIt and WeStreamIt can be searched together ([`67651cfe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67651cfe681f943b5dd453dc28cb09b355260522))

### Fixes and improvements

- Opening a dropdown in a popup no longer makes the popup grow or moves its buttons ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))
- Keep the sidebar still while a page scrolls ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))

#### Workspaces

- Choosing an item in the sidebar opens its main screen, also when you are several pages into it ([`eea31191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea31191742750af84440e8b4c7e96cbd1eb7b65))

#### Notifications

- A plugin's Channel gets each alert's key also without a route, so two alerts with the same title are no longer taken for one ([`67651cfe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67651cfe681f943b5dd453dc28cb09b355260522))

## 1.52.0 — 2027-01-01

### Features

- Show the notes of the version you run in Release Notes, not only those of earlier ones ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))

#### Business

- A company's page with a timeline of calls, meetings, emails, notes, requests and incidents ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Requests, servers and incidents of your customers inside Business, limited to what you may see ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- A health score for each customer, with weights you can change ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Deals on a board by stage, and a forecast by month ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- A public lead form, and leads shared out by turns or by rules ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Follow-ups with reminders and a private calendar address ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Playbooks that create tasks when someone becomes a customer or needs attention ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Own fields on companies, contacts, deals and people ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Saved lists of companies, and changes to many companies at once ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Tax numbers, tax exemptions and payment terms for each company, with a check at the EU's VIES service ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Reports on sales, customers, support and people, also as CSV and by email on a schedule ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Undo an import or a bulk change for 14 days ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Export everything in Business as CSV files or JSON ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Invoices worked out each month from contracts, extra hours, projects and expenses, ready to check and change ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Invoices go to QuickBooks Online or Xero as drafts, with payments read back every hour, or into a CSV file for any other system ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Who owes what by how late it is, with reminders by hand or by themselves on working days ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- A private page where customers see their open and paid invoices without an account ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Margin by customer and by project, with server costs, hours, purchases and expenses ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Cost centres that teams and people count for by share, and rates for an hour of work ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Budgets with what was spent, where the period will end, and a warning before the money is gone ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Purchases and expenses can name a project and a cost centre, and say when they go over a budget ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- My Page: what someone has to read, sign and do, their leave, hours, documents, equipment and jobs ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Leave with rules for each location, approval by the manager or a stand-in, and a calendar of who is away ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Checklists for people who join or leave, which can switch their account on or end it on the day ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- A private page where new starters sign documents and hand in their details before they have an account ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Time sheets filled from work logs, with approval and a file for payroll ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Equipment handed out to people, from the inventory or on its own ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Policies that people read and accept, and news for everyone or for one team ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Documents with reminders and simple electronic signatures, and letters from templates ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Encrypted private details: whoever opens someone's gives a reason that the person can read, and a second person checks a new bank account ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Requests for a copy or deletion of personal data, rules for how long records stay, and holds ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Service catalogue with prices, what each service costs you, and how many are in contracts ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Quotes with a live preview and margin, approval of large discounts, and numbers without gaps ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Customers accept, decline or ask about a quote on a private page, without an account, and accepting makes the contract ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Contracts with renewals, covered servers, included hours, and promised uptime and replies beside what was measured ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Purchases with approval rules, order PDFs and deliveries that go into stock ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Suppliers' bills compared with their orders, with a warning for more than was ordered and for a second copy ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Price requests that several suppliers answer on a private page, side by side ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Spare parts for each place, with low stock, counting, and which server or customer a part went to ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Expense claims with receipts, limits for each category, and a file for payroll ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))

#### ChatOps

- Status boards: one message in a channel that the bot keeps up to date, with the servers, monitors, alerts and incidents you choose ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Reports posted in chat on a schedule ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- A room for each incident, as a thread or a channel of its own, with a summary at its end ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- A public status command that anyone in a channel can use, once you turn it on ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Private messages to you about what you choose ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Make an issue from a chat message ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Ask the AI Assistant in chat ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Discord and Slack without a public address: WeManageIt connects to them ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Microsoft Teams and Google Chat ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Tenants can connect their own chat and follow their servers there ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))

#### Workspaces

- Links, search results and notifications open in the workspace you are in, with a way to move to the item's own one ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Alerts and Recent Changes have a tab in each workspace, showing only what belongs to it ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Executions, Incidents, Issues, Docs and Runbooks can have a tab in the other workspaces that need them, under Related Activity, showing only what belongs to that workspace. All Workspaces shows the rest. Turn them on with Choose Tabs in the sidebar. ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- Work projects and Docs spaces choose the workspaces they also show in, and a Runbook can be linked to a workspace. ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))
- An incident, issue, space or Runbook made in a workspace's tab stays listed there. ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))

### Fixes and improvements

- A compliance scan that reads only part of a Server no longer reports its accounts, packages and units as missing from the baseline ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))

#### Work

- Help on a project opens its guide and stays there ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))

#### Settings

- The Server table under Versions no longer touches the buttons above it ([`75ba8240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75ba8240181af2abe8a1b0f9dc8f0665ddb9ac3f))

## 1.51.0 — 2026-12-31

### Features

#### ChatOps

- Your own chat commands that run an Action, a Procedure or a Flow or post a saved reply ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- Drafts for commands and messages, with versions that can be restored ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- A Message Designer for alerts, answers and errors in chat, with a preview, a test message and buttons ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- A second person to confirm chosen commands ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- Try a command as someone else, step by step, without running it ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- Suggestions while typing a command, and forms for what is still missing ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- Commands for logs, starting and stopping containers, deploying, backups, image updates, silences, incidents and Kill Switches ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- Chart pictures in chat, also with alerts about CPU, memory or disk ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- Command packs, your own names for built-in commands, and export and import ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- Tell whoever started an execution from chat when it ends, and start an alert's Runbook with a button ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))

#### CI Pipelines

- The pipelines of every connected GitLab, GitHub, Gitea and Forgejo project in one live view ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- Choose your own projects and layout ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))
- Retry, cancel and approve pipelines, and read the end of a job's log ([`d29c1e47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29c1e479fa5313cb7e5cde722f55dc34520bd0f))

#### Advertising

- Brands with voice, colours, fonts, logo and words they never use, with products and customer profiles ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- One library of uploaded, generated, imported and saved ads, with search, filters, CSV, archive and bulk delete ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Each file's maker, revisions, history and tags, with details that AI suggests and a person confirms ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Pictures, videos and sounds checked by their content, with a storage limit ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Generate image ads in several versions and sizes, with the price shown first where it is known ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Write ad texts with AI and redo them one field at a time ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Ad Remix: use the structure of a winning ad for another product ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Add winning ads one by one or from a zip file ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- 14 ready ad styles and prompts, and your own ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Put video ads together in the browser from scenes, clips, voice, music and captions ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Build campaigns for Meta on one page with a live preview ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Build Google Search and TikTok campaigns ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Choose Pages, Instagram accounts, pixels, audiences, places and conversion actions from what the network has ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Match pictures to ad sets evenly, by hand or with AI ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Campaign presets and tracking codes ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Check a campaign against the network's rules, the brand's words, the spending limits and its landing page before publishing ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Make everything paused, and start it now or on a chosen day ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- A publishing queue to retry, cancel and hold, which looks for a lost answer before it tries again ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Keep requests within each network's allowance ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Start, pause and change the budget and negative keywords of running campaigns ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Bring ads made elsewhere into the library ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Monthly spending limits by currency, network or account ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Approval by someone else before a campaign starts or a budget rises ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Pause All Ads, on every page of the workspace and among the Kill Switches ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Alerts for refused ads, unusual spending, failed changes and limits ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Reports by ad, ad set, campaign or day, with saved views, CSV and scheduled sending ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Patterns that winning ads share, with how strong the evidence is ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Find ads that are wearing out ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Trace results from Web Analytics or a webhook to the ad, and send them back to the network without names or addresses ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Research other companies' ads in Meta's Ad Library, once or on a schedule, and save ads by hand ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Rules that pause ads, change budgets or suggest new versions, with a dry run and a log ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Experiments that compare 2 to 4 versions ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Review a picture with pinned comments, approval and links to tasks in Work ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- A page inside a tenant with the ads that ran for that client ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- An API for everything on the pages, and MCP tools that read it or ask a person to act ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))

### Fixes and improvements

- Accept a chat link code however it is pasted, and say what is wrong with one that is refused (#66) ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- List every /wmi command in Discord with its own inputs (#67) ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Leave room around the progress bar under Child Issues (#63) ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Show the whole outline of a focused box in Create Custom Project (#64) ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))
- Line up the mail server test and the Destination box of a channel (#65) ([`f669b1c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f669b1c484508452cd58c06fb6bd701e365f4540))

## 1.50.0 — 2026-12-30

### Features

- Add built-in update and package steps to Proxmox provisioning profiles ([`a5cea155`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a5cea1550f4afd658ecac575b6a6cec7a81f95c8))
- Add Connected Apps, one-click sign-in for outside programs ([`0e8f30c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e8f30c0e16ada0cee95c8edfda25a9e7b5e0990))

#### Apps

- Build internal apps by dragging 18 components onto a page, with the page, its settings and its data in one builder ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Move, resize and nest components in cards, tabs, forms and dialogs ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Connect a component's inputs to other components with formulas, which follow a rename ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Bind components to scripts and Flows through queries, where a page can start only what was deployed ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Run queries in the background when a page opens, when an input changes or every few seconds ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Keep a page's state with steps and scripts that run in the browser ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Use who is signed in, the workspace and the address in an app ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Inspect component state, query results and context while building ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Style single components, or the whole app with its own CSS and theme ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Import your own React components with their settings, outputs and events ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Send app reports as PNG or PDF on a schedule ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Choose the app that a workspace's viewers and operators start in ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Data

- Transform datasets with DuckDB in scripts and pipeline models ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Write DuckLake tables by replacing, merging or appending, tested and published in one transaction ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Share DuckDB macro libraries ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Import dbt projects from Git or a folder and run them by hand or on a schedule ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- See a dbt project's models, their lineage and what the last build and its tests did, and refresh them from the editor ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Save SQL results to the workspace's storage as JSON, JSON Lines or CSV, and use stored files in SQL scripts ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Find ready-made scripts, Flows, apps and connection types in the Component Catalog, and run a private catalog of approved ones ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Artificial Intelligence

- AI Sessions: write and change scripts, Flows and code apps with AI, with a live preview beside the conversation ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Change a script with AI from a panel in the script editor, which proposes a change to accept ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Keep several AI sessions, switch between them while they work, and tie one to a workspace or a fork ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Try AI's work in the background before it is saved ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Attach pictures and text files to AI conversations ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Choose the tools, MCP servers and skills AI has in each workspace, or hide AI Sessions there ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Agent Library: save an agent's model, prompt, limits and tools with versions, and use it in any Flow ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Give an agent other agents as tools ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Leave out tools of an MCP server, and choose an agent's tools for each run ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Let an agent use the web search of Anthropic, OpenAI, Google or xAI, with its sources and cost ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Generate pictures with OpenAI, Google and xAI models ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Score agent runs with your own JavaScript, and evaluate unsaved changes ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Run Claude Code, Codex CLI or your own agent code in an isolated container that never holds the model's key ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Sandbox templates, and Flows with a sandboxed agent as a step or tool of other Flows ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Lasting volumes for an agent's memory, and its files copied to object storage ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- AI model prices updated daily when turned on, with their source and date and the cost of a single request ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Kill Switches: stop AI, automations and agent jobs one by one or all with Kill All, with a log of every use ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Let running restores and package updates finish after Kill All, unless someone chooses Stop Anyway ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Ask for a reason and a recent sign-in before a kill switch is turned off again ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- YOLO Mode, where an administrator allows it: the assistant acts without an Approval in one conversation, for a set time and under a spending cap ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Confirm YOLO Mode in several steps, and still ask before deletes, restores over live data and changes to access, secrets or AI settings ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Instructions for the assistant, your own and an administrator's for everyone ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Memory for the assistant that you can see, edit, search, turn off and clear, and shared memories that an administrator approves ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Temporary conversations that are not kept ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))

#### Tenants

- Single sign-on for each tenant with OIDC or SAML, chosen by email domain ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Password rules, session length, allowed addresses, required MFA and API key lifetime for each tenant ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Tenant roles (Owner, Admin, Operator, Billing and Viewer), and custom roles ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Groups and Applies To that belong to a tenant, with every permission check aware of the tenant ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Search, Quick Access, notifications and activity inside a tenant ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- API keys, MCP keys and agent enrolment tokens that belong to one tenant ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Plans and limits for servers, containers, Stacks, Flow runs, storage, API use, members and AI ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Fair queueing, so one tenant's Flow runs do not hold up another's ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Logs and metrics by tenant, with their own retention, export and deletion, and a Metrics page for tenants ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Secrets encrypted with a key for each tenant, and lists of addresses a tenant may reach ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Caches, live streams, files and storage kept apart by tenant ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Plugins inside a tenant, turned on tenant by tenant ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Flows inside a tenant, with its own Schedules, signed Webhooks and Secrets ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Docs, Runbooks, AI Knowledge and a branded status page for each tenant ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- On-call schedules, escalation policies and incidents inside a tenant ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- A tenant's name, logo, colours, sign-in text and email look, and its own sender for emails and webhooks ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- A first sign-in wizard that connects a host, invites people and sets the MFA policy ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Resellers, who manage customers of their own within their limits ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Suspension of tenants with overdue bills, after reminders and a grace period, and reinstatement on payment ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Support access with a reason, a time limit and, where chosen, the tenant's consent ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- A health score for each tenant, and erasure with a signed report that nothing is left ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Move a tenant to another installation with an export and import ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Limit the registries a tenant may pull images from, and show tenants newer versions for their Stacks ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Cloud

- Connect OVHcloud beside Hetzner Cloud and DigitalOcean ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Create one or several servers on one page, with firewall template, SSH keys, network and a summary of cost and limits ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Rebuild, resize, snapshot, reboot and rescue servers, and take backups on a schedule ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Manage SSH keys, firewalls, networks, volumes, images and IP addresses of a provider ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Harden new servers, set their clock and clean up when they do not enrol in time ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Finish a new server with a Flow: a DNS record, a Pangolin route, or an Ansible or infrastructure step ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Create, resize, snapshot and destroy cloud servers from Flows ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Take a last snapshot before a server is destroyed ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Turn new servers of a pool into game nodes, and remove them from the panel before they go ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Scale pools on memory, free game server space, waiting orders and planned events ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Set a pool's spending caps, allowed hours, room to keep free and whether it only proposes or also acts ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Scale down only empty nodes, and stop for players, new servers or a change freeze ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Guard rails for pools: minimum sizes, a pause switch and a brake on unusual scaling ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Short-lived servers for CI runners and recovery drills ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Costs by provider, pool, tag, customer and game, with a forecast, limits and each server's margin ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Find idle servers and unused snapshots, volumes and addresses, and propose their removal ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Alerts before a provider's quota is reached ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Import a provider's invoices and compare them with the estimates ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Cloud in the `wmi` command line, over MCP and in the assistant, which can only propose changes ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Security

- Firewall rule sets for groups of servers, also for the ports that Docker publishes ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Change rules of nftables, UFW, firewalld, iptables, CSF, APF, OPNsense, pfSense, MikroTik, OpenWrt and the cloud providers' firewalls ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Compare the rules of several hosts ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- See firewall changes as they happen, and how old each value is ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Read logs of appliances such as Fortinet, Sophos and Palo Alto over syslog, CEF or JSON ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Go back in time on the Traffic tab, and save its views ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Bot scores and a DNS audit in the Cloudflare tab ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- The CrowdSec blocklists as a threat feed, and traffic matched against the reputation of addresses, networks and countries ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Cases linked on the page of an IP address, and detections on the page of a host ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- A timeline for each investigation ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- A posture score on the firewall overview ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- From a case, isolate a server, change a secret or disable a user ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Show what changed in chosen text files, with secrets hidden ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Deploy rules that the agent keeps to while Core is away ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Retention and scanning for the registry add-on ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Observability

- Receive data from Datadog agents ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Turn MQTT, Kafka and NATS messages into metrics or logs ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Read switches, routers, UPSs and printers over SNMP, and the Windows Event Log ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Store StatsD sets, and answer with the lines at fault when only part of a write is accepted ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Read logs from Promtail, Grafana Alloy, Fluent Bit, Vector and Docker's Loki driver ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Set up dashboards and data sources from files, Git and YAML ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Show Data under a chart is a table to search, sort, narrow by time and export ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- An Observe tab on a database container's page, and databases linked to their Stacks on the service map ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Game Servers (Plugins)

- Pelican panels in the Pterodactyl plugin ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- A new AMP plugin for game servers ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Restart every server on a node one at a time, with a health check after each ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Move a server to another node on Pelican, with an estimate of the downtime ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Players online on the overview, and reminders to replace old panel keys ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Ready alert rules, each with a Runbook ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Game server pages for tenants, with the actions you allow ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Hosting And Billing (Plugins)

- Provision a game server from an order with a ready Flow ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Suspend, reinstate and end services with ready Flows, after a grace period ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Plans and Products: choose the server that each product creates ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Dry runs and test orders that never reach the billing site ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- A Paymenter extension that reports orders, invoices, tickets and customers as they change ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Search by customer email ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Reports on provisioning, overdue services, revenue and customers who may leave, and cost per customer and game ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- See which services a node's trouble affects ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Read tickets, link them to servers, add notes and send replies ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Send customers maintenance and incident notices ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- The backup status of the data on the Vaultwarden plugin's overview ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Flows And Automation

- Work on a Flow in full screen, fold node categories and select several nodes with Ctrl and drag ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Start Actions directly from a Git webhook ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Containers And Updates

- Release notes, reviewers, policy results and readiness in an update proposal ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Register an app from the catalog with your identity provider ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- One database server shared by several apps ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Work

- Create Branch makes the branch in GitLab, GitHub, Gitea or Forgejo ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Run Runbooks and Actions from an issue, beside the live state of what it is about ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Link the affected asset to a new request by itself, and show the customer's services and past requests ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- On-call schedules for a service desk ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- A sending address for each service desk ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- An Advanced switch in Project Settings ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Group a board by epic, with a progress bar for each, in place of epics as cards ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))
- Keep sub-tasks in their parent's card, with how many are done ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))
- Show labels on cards ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))
- Give board columns a colour ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))
- Resize the issue panel, or open issues in a popup ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))

#### Home, Help And Docs

- A home page people arrange themselves, with a default that administrators choose ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Start page widgets for gauges, a calendar and what is new ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Click any picture to enlarge it, and open diagrams larger with zoom and full screen ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- A question mark beside every page title that opens the page's guide ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Tours in German, Spanish, French and Portuguese ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Cache public Docs sites at Cloudflare, cleared when a page changes ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Other

- Page the person on call from chat ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Change groups and roles from Terraform and Ansible ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Pictures of the checked page as evidence of a recovery drill ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))

#### Advertising

- Advertising, a workspace of its own that stays hidden until an administrator shows it ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- Sign in to Meta, Google Ads and TikTok, and choose which ad accounts are read ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- A level for each ad account, from Viewer to Admin, for people and groups ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- Campaigns, budgets, spend and results read every hour, within each network's limits ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- An overview of spend by day and network, with the period before beside it ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- Every network's campaigns in one list to search and filter ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- Needs You: sign-ins that end soon and accounts that cannot run ads or be read ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- Disconnect a network, or remove its accounts and their numbers ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- MCP tools that read the overview and the campaigns ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))

#### Accounts

- Let administrators change anyone's username, and take a name back from a deleted account ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))

#### Errors And Web Analytics

- Start a Flow for new and returning errors ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Upload the source maps of a whole folder with one command ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- A dashboard widget with an application's latest errors ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Record a release when a Stack is deployed, and show configuration changes beside an error ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Funnels: the share of visits that go through several steps ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- A site's visits beside its website in Websites ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))

### Fixes and improvements

- Finish erasing a tenant on PostgreSQL 18 ([`7e9c3d5c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7e9c3d5c9186775b42eda3bcd157508275c2f985))
- Answer 0, not null, for agent keys of the platform, and steady three tests ([`6f08d144`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f08d144ee332d8234c49180b4f9f59c008da277))
- Choose CPU, memory and disk usage alerts separately ([`01463ca6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/01463ca6005023459898edc13665c969ee20ca55))
- Open the Accessibility panel from the account menu and the workspace switcher ([`5e966913`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e966913bdfe16b6762fcec9c2f04e74b0ccd4b3))
- Fix the agent and CLI builds, and open Hosts without Docker ([`55f31020`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/55f31020153a648a14e063b9358bfec3874fa5f0))
- Onboard Proxmox guests that have no agent yet ([`ff31f39d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ff31f39d62fe00300cca0e3a38c46559252d498b))
- Complete database snapshots again ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Restore a Flow from the trash again ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Fit the Apps editor on a phone ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Refresh every plugin catalog every six hours, not only the official one ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- Write outage messages in chat and on status pages in plain words, with technical details as a choice for each Channel ([`7ac84850`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ac84850ed4a6e662e854361e5db3bcafe2d7c11))
- Show check boxes on cards only while selecting, so that cards keep their size ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))
- Wrap an issue's status steps in place of scrolling them sideways ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))
- Give the search box, selects and buttons of Work's toolbars one height ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))
- Line up the fields in Email In, Webhooks, alert intake and Service Desk ([`d363913f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d363913f573293caa2180f17800c3227e1bb67cf))
- Use one searchable dropdown in place of the browser's suggestion lists ([`a0b4e9cd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a0b4e9cd57a0fc53345877b5d1af02893ca247d6))
- Close a dialog with a click outside it, after a question when something was changed ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))
- Point the install instructions to the public GitHub repository and image registry ([`fc086c15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc086c157623e0d1efeefdadd8d1be6e95d5b81b))

### Documentation, tests and tooling

- Make three tests independent of the runner's tools, speed and clock ([`f7e80a06`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f7e80a060b8c0cae2d7872a5fc57491029a82916))
- Measure the load of the database sampler, of a dashboard with 60 panels and of security events ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Compare Observe with Grafana in the pipeline, with a report at every release ([`0e2082d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e2082d963780822934f65924c3fe1541e69ddfc))
- Let the Compose files use prefixed image names ([`fef998ae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fef998ae690395348838ed70fefda51254d3235a))

## 1.49.1 — 2026-12-28

### Fixes and improvements

- Fix the demo feedback: light sidebar, chart values, AI permissions and kill switch ([`8ecbf825`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8ecbf8256ed09b712046cf96ce479b776ddd720e))
- Fix the open issues and add Custom Project ([`45303f5f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/45303f5fae04ca754e3c02023eb28ff8386875c5))
- Let a Work project move cards freely, and ask for a new issue's type ([`79ed634a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/79ed634aac8e2b64a6d8b363752d0358be10e6b3))

## 1.49.0 — 2026-12-27

### Features

- Add templates, a rule builder, forms, roles, own setup and a Development tab to Work ([`a47d4d7f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a47d4d7fde7c1e3fae2a33c44a39f47bb76670d2))

## 1.48.2 — 2026-12-27

### Fixes and improvements

- Bring Work's list, timeline, calendar, search and dashboards closer to Jira ([`6aa2cd72`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6aa2cd728c83bc691caac33ab5a768d404f6195e))

## 1.48.1 — 2026-12-27

### Fixes and improvements

- Plan the backlog and board faster in Work, and edit more of an issue in place ([`1e609e6a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1e609e6a16b913b443e4dd84def2383eebd76489))
- Give Work a new frame, an issue panel and a Home that leads with what needs you ([`21b654c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/21b654c99e21661b3bc1a173cba23c381e2b43bb))

## 1.48.0 — 2026-12-27

### Features

- Add first boards, more templates and the missing issue fields to Work ([`d21d3efd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d21d3efddb9783ce80f8429c925069f912670816))

## 1.47.1 — 2026-12-26

### Fixes and improvements

- Keep One Page Width On Every Tab ([`a0b0bbb8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a0b0bbb8223bd0fa6361208d0a3febecfdc91dc1))

## 1.47.0 — 2026-12-26

### Features

- Add the official logos of WeManageIt and its standalone apps ([`104b6076`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/104b6076d75bde7a967aa0ef73e51b4314d1ac04))

### Fixes and improvements

- Show the official logo in the web app ([`a10ac271`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a10ac271252dc933935f9361a36eae870596c88a))
- Start PDF reports with the running edition's logo ([`17c6e35b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/17c6e35b6ea16e5ccd02a0067d8f4e83394f3817))

### Documentation, tests and tooling

- Test the logo on maintenance, upgrade and tenant pages and in system colours ([`f1451c81`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f1451c817786e44b0c88df16ca356a72f14760b8))
- Show the official logo in the README's banner ([`252fdf67`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/252fdf676df59663b7b312d1d1775a3158d1541a))

## 1.46.1 — 2026-12-26

### Fixes and improvements

- Project Settings: say what every section applies to ([`11b21556`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/11b21556ddf434bfb6983ddc274382d317819f53))
- Work Settings: say what every section applies to ([`640c62a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/640c62a1493ebb4f9f738b04bb0477f26bb08712))
- keep a linked section clear of the bar on phones ([`503770c8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/503770c8c915997cb03681c866b7b54f9c40f751))
- plain hosts only, and a queue before the creation lock ([`8e7a1e9f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8e7a1e9fe10e4b45004681424eb738e0c57ea3d4))
- close the seven findings of the third review ([`d4185336`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d41853369deb5bc17b81e68351f33b347f1bc406))
- close the findings of the second security review ([`c34ac12d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c34ac12d56cdcffb8fbf66467f851a073437a9f5))
- an approval to create a secret is not one to change it ([`b41fd39c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b41fd39cf0db4159941369c46064cd2b96ebf094))
- keep secrets in Azure Key Vault and AWS Secrets Manager ([`483542d4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/483542d47ce04f7dd5be179adb6b48c801dfdcea))
- scan new commits, and look for the inventory in logs ([`695d4b41`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/695d4b41bbf6050324c43b6cfecbf1d6a8dd49f5))

### Documentation, tests and tooling

- Browser tests: pick the browser the same way in every suite ([`1ffc4aa2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1ffc4aa2083abc7e4b415a4002ce418a6f777146))

## 1.46.0 — 2026-12-26

### Features

- New header and workspace switcher, with the classic ones kept ([`76b6e4af`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/76b6e4af281baabf3bc3fafe16088b51cf94e4bd))
- Add Restart for Compose Stacks and their services ([`97de6ef7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97de6ef723d63a28a54df5f7666938371a9bfdc7))
- platform limits and tenant quotas for source maps and imports ([`2e505df7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e505df73e0592541a1761c32afa65451e765a4a))
- shared limits for endpoints that take outside data ([`fb95b1c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fb95b1c0b79fdc329a26f1ea715fe81a9151438f))
- error tracking for applications ([`599d41ac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/599d41ac8d5432819a5f28f6d408a80c9a3a007e))
- keep history when a source is removed ([`f43e4a3f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f43e4a3f6596a4cf6b3b16618a07734b222fb1e6))
- Add the Devices pages ([`a370d657`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a370d657a0fd0c8a86437a328a56d69a5120c848))
- Add device commands to the API contract, the CLI and MCP ([`909ed2ac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/909ed2ac76543fa7d20792fd73340d57be0fdb7d))
- Add Devices: inventory, groups, policies, patch runs, assistance and lifecycle ([`1229306d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1229306de87dab53e98ea635a1e00a1b2d293bbb))
- Add device commands, workstation profiles and remote assistance to the agent ([`28cda9e6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28cda9e6f130a97f88274e90d6057b50c339f9c3))
- web analytics without cookies or identities ([`3d25eb56`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d25eb56318e00283e937701e52da0184eb545e9))
- Add Delivery Metrics ([`7bce67eb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7bce67ebbf3980f884a798c0e4889c4f62bd2c72))
- Add the Supply Chain page ([`cdafa145`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cdafa145aa6f949c32e8f51c45aa367d4d191def))
- Add Supply Chain: signatures, deployment rules, licences and VEX ([`d4b17122`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d4b17122a30d09b0ac1f654e0f8ace892eee038e))
- Add the Update Proposals page ([`1f3261fa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f3261faa2580ec0f6c34af547e24887cbe0ae54))
- Add a shared image reference parser and editor ([`a16714a6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a16714a66bd92c85d616d6b89d1fed2db940a588))

### Fixes and improvements

- Policy evaluation: know the race detector's own memory failure ([`62374a91`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/62374a9189cf1fe149b4765cca9c4f89a4fc207b))
- Bounded buffers: hold their limits however they are written ([`a1d0ac14`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a1d0ac14569c65a92f7b0d5f823b94a41b6f3614))
- bring an error that is out of view to the person who pressed ([`929fede5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/929fede5914a1f2ea448543d025d902c23ed3974))
- Name the Stack in the header and window title, never its ID ([`26e73a77`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/26e73a770b332213135e91d9fce52317d71718f4))
- Overview and health banner: fit long paths, count warnings honestly ([`c7461b52`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c7461b5242e9cf38a566e5aa1bf4afd19bf49ef2))
- Policy evaluation: end the start limit when the evaluator starts ([`682a5729`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/682a572921319876e79a6a7157c8aeac2b2035d1))
- Follow the empty Quick Access menu's new wording in its test ([`7bedb973`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7bedb9736dc196372ec1d4f36ff04e9aaeaabb97))
- Lay out Stack service rows and keep the open Stack in the address ([`0f400b0e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f400b0ef2bafa3f50ebff9a75e110818795d568))
- Star Stacks, containers, Servers and websites in Quick Access ([`93b94598`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93b94598cdef4d2bc2a825327187149e888e2346))
- Keep the last word of a sentence off a line of its own ([`ef6fda02`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ef6fda029f19d3d0623e9b6ffa1b8bab20baeeef))
- Jobs dispatcher: count the pause from the start of the attempt ([`2433387c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2433387c641642a082114dbd36e918fc4bf836c8))
- Self-check: tell a database that is slow from one that is not there ([`99266ee0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/99266ee083b28e5684a74c278e71bccc4345a82b))
- Policy evaluation: say which limit was hit, and time the start apart ([`3937e35a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3937e35a23819e25260b80b762dacd61f27e72f0))
- read only this schema's constraints for the cancelled status ([`966aaad1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/966aaad10ad2d0457c9897f4aa6d602c96780193))
- DNS changes: save the result and its audit entry together ([`c0d2b7fb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c0d2b7fb3d022f4acf85827c00595e1b4bd1295a))
- Database restore: give way to a deadlock and try again ([`c478ade3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c478ade362df19b62e1c0d1024dfd090cf1cbe0c))
- one tour in both headers, Setup For This Page ([`9ba11df4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9ba11df47ce3b1124f74faf6674d60e60b4cf641))
- Keep the Compose file notice's acknowledgement on the account ([`e06f68b1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e06f68b15c40e432998f7473563218b7c8c39b17))
- Results show with the explanations off ([`3ab608ee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3ab608eee9c019e161b6225f66af4931b2ec84b2))
- one tour system, the Onboarding engine ([`0934d408`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0934d4081ac8acb4480cb373086ee4f83852aa94))
- UX-P19: the accessibility panel keeps Close and Reset in view ([`03ee2f9e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/03ee2f9e504721d83f4cd1a272c363febcbaa4a0))
- UX-P17: scope and unsaved marks in Work settings and the tenant policy ([`ab7960a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab7960a136eecefdc11615357bb2d1542d163b4f))
- UX-P16: say what Work reports, gadgets, risks and readiness count ([`56ef9f2e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/56ef9f2e4cea698f4aef9901c799fbf47711615d))
- UX-P14: preview a person's rights in a Work project ([`b8e64af4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b8e64af44a055355c0732003c1574e7892480793))
- UX-P13: explain repository sync and plugin test errors ([`ab1844ac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab1844ac383f257ffc5a74cda672d1e6d178ef7f))
- UX-P10: sidebar map, page list, Compose notice and a Security overview ([`f1feb325`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f1feb32550141d8f6b6de100609c60cbbfc940c2))
- Remote assistance: background work no longer reads replaceable values late ([`db11e844`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/db11e844f5e23dae97551f2a194b818f578cb93f))
- an SSH key rotation no longer shares a buffer between two streams ([`35cebbbe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/35cebbbeaafd288f713b531f60c784a4e48fda78))
- classify the supporter key's table ([`87d88764`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/87d887649a47dab295948ec6374583a4ff37b566))
- Streams send a run's last output before its result ([`872cbd68`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/872cbd68985c8299b691476f751218df80953264))
- Tighten Flow approvals, unattended bans and Proxmox credentials ([`ba731dcf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ba731dcf694e9ab7f34a2e35a7fb81008c6efa13))
- rotate through the guarded dialers, and class its reads ([`375c8656`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/375c86562002397660fc55b964e339d6b1dafdac))
- class the reads the merged branches added ([`0e3e3424`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e3e3424ed40603c43f3341c37618a95b2106cde))
- Network Quality: measure through the guarded dialers ([`b7d0750e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b7d0750ea136f60c8fe7f5cbe7e2dc69f3547887))
- Let a Flow ban addresses without an Approval, within limits ([`e0ef9fa7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e0ef9fa769e59dd9479abdfd664b26fd9e845487))
- Send custom headers to a Proxmox cluster behind a reverse proxy ([`d080830f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d080830f0fd4a0850f522819269835488801acec))
- fix the last six findings of the security check ([`bbef303e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bbef303eae82dd2ee2c9e540eed032fcb50677a0))
- a rotation asks for a Stack's agreement in the name of who wanted it ([`22feaec4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/22feaec404ec4abaea62ad87cfc36676a7674657))
- Give new guests a console login kept as their break-glass password ([`515ccc46`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/515ccc46b6d3c1f3e00840340749fd8adc46cd42))
- Let new guests register with a CrowdSec auto-registration token ([`d355a2b7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d355a2b7fcd90572e06bd269d0f896de039f3f5d))
- Format the reading stylesheet after the merge ([`d248a734`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d248a734245589ce940c2ff0bf16d644b3c50818))
- fix the findings of the third security check ([`eeec5508`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eeec5508974b3c458feee1ccdab23c906fbed94e))
- Proxmox provisioning: a blank optional parameter no longer skips its step ([`d22dc1ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d22dc1ad9146c2bbdb8134a300bee58db2cc774a))
- a CrowdSec: Ban Address step ([`53a6ee3c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/53a6ee3c7411d557b99d8593bb573bb2dbc721c5))
- Proxmox provisioning: a guest's bootstrap keeps trying and says what failed ([`85c8135e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85c8135ec7ff23a2c62084428bdef9436b3dc6db))
- Change timeline says when an inventory asset came back ([`68e6dc83`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/68e6dc834eacfc130ec12898eea6ab8a6b2758f0))
- Keep the settings filter's list open when focus returns ([`17a28bb5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/17a28bb59eb01d0b7d19c493e4437af761340fa3))
- Proxmox provisioning: the CrowdSec step joins a central Local API ([`1e72686f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1e72686fcec7027eb18e91d01d35627785f688dd))
- Deploy policies: report and check Swarm and Kubernetes too ([`bbb388e1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bbb388e1c2c93ae4ea3d21f2060bdbaab0dded56))
- Fake Kubernetes API: set Handle and Deny under its lock ([`1a2a2530`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1a2a2530b04aa1dcd0e13fbe0d65e6f2e56b787e))
- Browser checks: keep the connection when time runs out mid-write ([`3634e5f8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3634e5f8792c38317b9ea887515414854fc44a1e))
- Hide a field label's help mark with Help on ([`09a83b0d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/09a83b0d0bb1f591f31ca633a200066394226ee6))
- Let the docs health check find the Event Types page ([`b99f0440`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b99f0440b617b59f00d910d2f852de13c55ec53e))
- UX-P19: accessibility tests, announcements and the bounded panel ([`d7c96ab9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d7c96ab958d676368291d35b55ad27f87c26eb53))
- Ask again when Deno gives no answer in time ([`4fa966c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4fa966c033c04c590c0b49701812312caa75b70d))
- UX-P18: move between logs, metrics and traces, and starter queries ([`3a1ba4de`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3a1ba4de10edc56ea1d8952ccc281ef78b276fe4))
- UX-P17: settings sections with their scope and unsaved changes ([`924d301b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/924d301b0800c5fecf32f06a6b04fbcbc64ec6c9))
- show the changelog as Release Notes, so What's New links to a page ([`2b3e9d12`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b3e9d12957c29a44be510d4bc10da05bc497a83))
- clear the clipboard when a revealed value is hidden ([`df821e48`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/df821e48ea3609a1341c2effe112feab7844b0c3))
- no secret file is written after the stop, or left by a crash ([`a523a93f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a523a93f08f276af03c0f6e186128bdd8decf25d))
- keep secrets out of plugin containers and rotators' storage ([`bd5f7e5a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bd5f7e5aa4a4cce877b3a1d98e5ba486c183c435))
- refuse unnamed readers, and bind approvals to their content ([`48c14103`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/48c14103b3d8a996c8f7019bc379ed8b7ff1f601))
- UX-P16: explain scores, chain checks and incident metrics ([`60538eeb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/60538eeb3aa389269dacfe40455f6f5116b39fb4))
- Hold Swarm and Kubernetes deploys to deploy policies and readiness ([`79b7ce8d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/79b7ce8dab8f33af0e15008bdfe305835d491d48))
- comment drafts take no room and last a day; moves audit the security level ([`18a7615b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/18a7615bb2f8118c1a02ddc4d90e2fb49b9a03f4))
- UX-P15: compact tables, list views and filters ([`26180965`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/26180965a5dc5d4fe9694a7181513ddab1ac1749))
- UX-P14: permissions that can be searched, traced and previewed ([`aeb7d7a7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aeb7d7a7970f4b7eb0253053df54ad21942e76c0))
- Move the plugin network contribution to plugin API 22 ([`010d6100`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/010d61006af50125570cad72c68fee9a50905a25))
- UX-P13: errors lead with a plain summary and a fix ([`6507ed63`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6507ed6372e31e42ef69f6f9f93428c91762bb2a))
- UX-P12: event types, audience preview and a trace to each delivery ([`8b9a2a3b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8b9a2a3b242eaac2767c4e050612b2284f538947))
- Name the right plugin API for network handlers ([`a50ad9f1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a50ad9f1a7d5d7db5096594850697c068fac3fe5))
- Fix the security review findings of the Work relayout ([`fbef8cb4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fbef8cb4b1b8f8ec1f3337ee72fad60aff053884))
- Route real-browser checks through the guarded proxy ([`319ec773`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/319ec773fa2498c5fddda3de32877df6f3560fd0))
- UX-P11: setup checklists that lead somewhere ([`c85b661a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c85b661a627dde9c99b23a03947e53dcf079c06b))
- Browser checks: keep the connection when time runs out mid-write ([`8719555e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8719555ee9d0e5badb77b763f44d37420b3b9ede))
- a line of its own for each section, no reading time ([`e83f8b53`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e83f8b5385271f81db2eef5a54044ea200dcd9e4))
- Tab More menu, grouped tabs, page word definitions and Automation Home (UX-P10) ([`865d0c24`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/865d0c24a9c51ba5bef4f2015ca4f2141b26aa40))
- Fix the threat feed query that kept scheduled syncs from running ([`dbb82420`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dbb8242050a100afb52ea9e40428dc2a52d8c8a3))
- Show the edition's icon beside the wordmark and name the page before sign-in ([`309b738a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/309b738abac7c6c6154de7d988147cecc512f69b))
- File the master key worker under a module every edition has ([`03f6ee7f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/03f6ee7fdddcdf9a3db13c050d0937d0b0c60a29))
- Workspace switcher: one row layout, even tiles, Account in the footer ([`cef2b5e6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cef2b5e6c2a9501ece6c10d9003260277ad291c3))
- a library home, and a reader with sections, breadcrumb and outline ([`c22b75c6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c22b75c6578014a98b526a3a72d23413c7b2e12b))
- Regenerate the API contract and clients ([`bb96c9c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bb96c9c4f260e9f721327c05f79faa7bb6feeb1c))
- App icons: test with the shared unit test shim, format the build script ([`0b5d591b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0b5d591b2435a0f02ca7e64de0a757507558b548))
- tests, setting names, and room for the largest text ([`82acbd38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/82acbd38ed1b060d8a2dd6ccb0dbde4a68414ed1))
- centre the select-all box in the list header ([`d8308462`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d830846292021ecdaef250f505ec55e2a4e1b352))
- Link names stand on their table row's line ([`0acd11bf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0acd11bf80e99cc9322e55d20d18f364e8be8b77))
- Names drawn as links get no box under the pointer ([`919e5a7a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/919e5a7a1a8117c694eb882ee4d16dbdd7ff47fa))
- the Timeline keeps its newest answer, level select-all box, browser tests for the new screens ([`321233bd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/321233bd198286a9223d3fe4b2704661d79f274f))
- Use the new product icons, one per edition, in the web app and WeManageIt Desktop ([`9b9d9e41`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9b9d9e41ba73dd1379848ca20e0ed55dfaf3d841))
- Sections keep the header and switcher choice and pinned workspaces ([`e34e1ce8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e34e1ce8f9dda2a7364e56133b4b0e8f05ae4432))
- Dialog foot runs edge to edge; Pull Images labels in Title Case ([`2a296a46`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2a296a46fe2afe0fc34d1fbe043d63ecd52f8f67))
- Impact lists each running thing once ([`196e87b1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/196e87b17e0cf9139fced66058f96d69a82e357e))
- build for 32-bit Linux again ([`f8885c83`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f8885c83f541fb0804b24ce2bdff285dc4703608))
- the project number sequence belongs to its table, so tenants may add projects ([`bfb88563`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bfb88563fd7327504ff3c345050d30a254107c5e))
- array schemas in the contract, open checklist items under Remaining ([`03e91484`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/03e91484b62ee1d805f4f1a0d666dffa719d2a5b))
- Make the running executions list its own component ([`4499b873`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4499b873b9022f03704c53830d4b77d4e47212e0))
- A journey that uses a Credential needs a second administrator too ([`2dedd860`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2dedd8607f931fbb3d65176860c83f076a082915))
- Say when an execution finishes after its window is closed ([`b737359a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b737359a8c4e1c214993762ab1dfe99e546f2b9b))
- Tidy the open Compose Stack and colour its .env ([`68a08d91`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/68a08d91345a387bf97125424dbaca768745d7cb))
- shared schemes, related issue actions, dependency lines, automatic schedule and site import ([`48109691`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/481096914842a56c7e8f858ddbf52d862e8852b9))
- Say the WeManageIt project instead of its maker, and keep it so with a test ([`2d288ad0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2d288ad08d9669023fd5c586713fe375b1969547))
- requests for customers, customer approvals, portal announcements and answers, notice wording ([`bc42a621`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc42a621dd2dc64ba93b31ae65877f952aff2048))
- spreadsheets and print, kanban backlog, parallel sprints, card colours, versions and releases ([`1e5047a6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1e5047a6b1b32a7565beac69d5b929137c48fd52))
- number projects from a sequence, so database backups cover them ([`df6893f9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/df6893f9e069131bc84551d1cf16adf7c0a553bc))
- comment limits, issue templates, visual editor, priorities, history queries and asking in your own words ([`547a646e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/547a646eed3cdfadd4dbfc72d4d15c1874ba7fde))
- uploads work without an official catalog, and the Marketplace says why there are no official plugins ([`15a3a1c8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/15a3a1c82a1820a514e2f9fd9482a6db7363aa8c))
- boards across projects, request participants and keyboard shortcuts ([`7685d270`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7685d270843f1972e8f3c4f700ee8bc4d6c27007))
- development rules, more forges, delivery report and time tracking ([`758152bc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/758152bc8d3cff38381a0a0c8fa77e0c1dd7d381))
- list columns, sorting, split view and editing in lists ([`8b6c82be`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8b6c82bec84ccfb2bc1b1443ff821d08b988378c))
- clone, move, flag, archive, full bulk change and stars ([`0f2b31ce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f2b31ce1590bdb8695d1f02fe8f2731c7305fa5))
- Images, feed and plugin catalog come from one build setting, and deployments name their registry ([`deff9048`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/deff9048692f72dd83b6a7703a8e7fa4d3fdd43f))
- Guided tour: off by default, with its steps as data for the Onboarding tour engine ([`870c54a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/870c54a96d9707a442ff418f563403bc1c4284f7))
- images by digest, quoted values and ports on this host only ([`1feb2f57`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1feb2f57c9b8526fe401082a3a919da1ccda14dc))
- security levels limit who sees an issue ([`5f5d764b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f5d764b1ba7228af6ddd344a21cac2e1695ba48))
- answer only reviewed reads, and give sample data its own database role and socket ([`b3c72eba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b3c72eba0f8cd6972df25af2907aa15235b799fb))
- Send every connection Core opens through one guard a demo can close ([`3b59edbd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3b59edbd91bfd44e0c9fcb5cc787b254369f40cc))
- layout browser tests, spacing and checklist ([`574f5fc4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/574f5fc4d7947bb92fcdbaff48b5f11a59a1e67e))
- Adoption AD1: clean up sample data only where that module runs ([`10535715`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/105357155e5b425dc453fa7ca962455a2e063a5b))
- two-level layout with project tabs ([`f92bb8a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f92bb8a9b6581083c52f90cc90935e0cc10ee4d0))
- App catalog: a tenant's container is never taken for an installed app ([`e62e33bb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e62e33bb6c8d07a2e30cbc3bbafd56fab3538f31))
- Adoption AD1: read-only demo, sample data, upgrade and self checks ([`6c72ba5c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6c72ba5c45e338db4275d56de942857de1d0a145))
- Adoption AD5: tour, starter kits, dashboards, alert rules, community files ([`d3baae02`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d3baae0298521fe204cfdefaa9f3723a043ed6c5))
- Adoption AD6: supporter keys, checked offline ([`94303ff7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94303ff78e989e34e8b5512fac2a4f1d84daa33d))
- App catalog: risks accepted on the review, signed or not signed shown, and the unsigned setting for tenants in the web app ([`b517db6d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b517db6d924930a2b985aad9aff0ec8c831bb734))
- App catalog: install only what was reviewed, accept risks with their content, keep unsigned apps from tenants, refuse older catalogs, check ownership and host names ([`1ed6384c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1ed6384cbe31cf49604924edf7b143c8cd141704))
- starred and visited projects and a project summary ([`3a175a5d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3a175a5dede0e6f5a6f4deb13b07fdc7e667d7fb))
- App catalog format: risks carry their content, and a signed serial and date in the index ([`53f9049a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/53f9049a118b15dc952658df2fd75c572ce6bc4b))
- read a directory within limits on files and size ([`6234684f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6234684fb1ead24feef091090fc28a1cc665f461))
- Start page: only editors look at sites, limits on wall links, and tokens kept out of the request log ([`1cc09945`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1cc099455d3e828bcd37b9806b8bf9123e6e680a))
- Remote assistance: say that the screen opens once ([`4a96a1a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4a96a1a961f6327e77f36f32e65ed40c6e63a7df))
- A second administrator agrees to each consumer of a production secret ([`d8d7d122`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d8d7d1227562e0214a65e419c9a18d3636e2f69c))
- Refuse merge keys, rate host directories by what they control and fill in every missing limit ([`186cb48f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/186cb48fee847f332e77eb371133e13be21152c4))
- Remove sensitive config files when the agent stops by default ([`69768f7c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/69768f7cbc5b3058fa1243bb359ca58cf0ff2765))
- Refuse to update or remove a plugin while it rotates a secret ([`e66f0c96`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e66f0c964995e603f1be29f18fe39e9ec97116f6))
- Give module migrations and the server fixture time on a busy disk ([`60544588`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/605445882bd62eb92ac340a040dcc301375607e6))
- Start page: tenant test, and open Runbook runs on the Change Calendar again ([`a23eabd3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a23eabd303b51a9ef6c9965da77363785586fc42))
- Supply chain: signers next to an authority, images without a rule, limits and rights for component lists, and VEX statements that end with their author's rights ([`ed5f0a89`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ed5f0a8978fb6abd48225f1c956935de9e91f3b1))
- store a component list without reading it twice ([`8322fe94`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8322fe948a47861bf9d03d6c9929266642534715))
- Stacks, Swarm and Kubernetes: ask the deployment rules before anything runs ([`31716bb4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/31716bb45a6459b1f28f044de3c1e4ded81bde9e))
- Containers and moves: run the content that was checked, not its tag ([`ebc43929`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ebc4392994a2a13e7f545a6bebe61f3c99b481ae))
- a rejected catch-up is not asked for again, and unused codes stay within their limit ([`2ad40ab2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2ad40ab2218be4d3ca168afdea9f05b88999a316))
- limit events at once and imported rows, and keep secrets in the browser ([`34f28b75`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/34f28b756731cd3fe4fbbe8ba63f0a3624b1463d))
- bound memory, waits and source map storage ([`ad3fb980`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ad3fb9805cb09697374d47bd29b7fdfbeb9bd25f))
- Network inventory: one discovery at a time, and an agent writes only where its Server belongs ([`6d9afca0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6d9afca0d5b21c702461f76f9fbfe12aa57ec35c))
- mark collected errors, visits and deployments as untrusted in the result ([`b4b897d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b4b897d035d7e610cbe8fbf7affc161b4c3340db))
- refuse webhooks before reading them, and quote every CSV cell ([`bb1ec388`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bb1ec388b0153b318f2256287c6316c603a14128))
- use no address or port an agent reports, and refuse old echoes ([`88ccea87`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/88ccea8776cd8498d8f1a32bae8b474148239fa0))
- follow no link on the way to a proxy's access log ([`6ecb7516`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6ecb7516cdd22cd40b58d4dc19f56ba609f5f3a4))
- Remote assistance: a bar on top that the other side cannot touch, and one private connection to the screen ([`d725f946`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d725f9466c637ff2b7da8d0741a5dead61588a77))
- Rules and registries: one spelling for the name of an image ([`35ae316c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/35ae316c8c9151da8f5ae611452391105949cc1a))
- Start page: tiles, widgets, wall links and tenant links ([`af2223be`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/af2223becb2de8b8f326cfc0eefe89c0bbd35675))
- App catalog: install, wire, update and remove self-hosted apps ([`68da29fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/68da29fd13f490edddfd4fe552e69216ad758014))
- refuse every task that works inside a personal device, and cancel what waits for it ([`bfbd6456`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bfbd6456be262f8ce427e7a921b0d8e84c167aa8))
- Network Inventory: list and export in the same order every time ([`ab6b2775`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab6b27751b0fe28bba9226c5e8c8a90ec8118940))
- App catalog: the app format, its checks and importers, and twenty official apps ([`1c230946`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1c230946e94d32b545124da6189f3420626d6a12))
- reserve the name of the shared analytics page ([`96c9901c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/96c9901c82917310ff1c3e9bba639aaeaa71e984))
- take webhooks from outside at /hooks/work ([`c294ffde`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c294ffde616fee6c0259fb461e8c4aeff7175765))
- Exercise the network inventory and Devices against the full server; export JSON by default ([`0812a61a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0812a61a5857bc7db1cc5b71f560bcd8a96cccba))
- take webhooks at /hooks/delivery-metrics ([`e853b994`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e853b99456e9a39a3c57d80e0e6ebc3fa33bea5c))
- Update the API contract and clients for Secrets Management ([`735dfd03`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/735dfd035c66368f96cc0ada92c27ad66433811b))
- Deliver bound secrets to Stacks as files or in memory ([`32d59619`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/32d5961924b5f70df1490ec80b6888859b8297ad))
- Network Inventory: pages ([`64d6b5cc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/64d6b5cc5b9cc39aeedde5fa4563a10d9d832659))
- Network Inventory: API contract and clients ([`c515de3e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c515de3e2d9be44c7d30e2c23e6687c85ba37fd2))
- Network Inventory: addresses, racks, cabling, discovery and DNS ([`60c562cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/60c562cf3666b91f1d86c7b34b920dd24e6a6e03))
- Agents report network interfaces, routes and neighbours ([`540787c6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/540787c6022c61fa6315a48fe54844edb579f9f5))
- Let a slow Git server answer late, and wait for jobs instead of a clock in tests ([`33aff318`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/33aff318b1f1fc7ba47239e184a5e9e5ffcdb1ec))
- Network Quality: agents measure the network between servers ([`74bfcb57`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/74bfcb5729f54af2811f796b59c12911b0c7a74b))
- Number the plugin API for rotators 19 ([`710251b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/710251b61251dde1fd99f7a94e882fe541865922))
- Rotate Credential fields and webhook secrets ([`e567edac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e567edac6766f6c8dafe3d72a7553e98823f1591))
- Let plugins rotate the tokens their provider issues ([`b6999c1a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b6999c1a8cc56935c372197a6deb5f148a462dc2))
- Show GitOps files and plugin settings that name a secret ([`f7711981`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f7711981589bbe9698eba36260e7de6bf053ff05))
- Refuse a tenant's request for one secret's details ([`fa37959e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fa37959eda95ea825501e15564263bbcd22ee50f))
- Rotate MySQL, MariaDB, Redis and Valkey passwords ([`de3565a4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de3565a4a92dbd0190951f8a5211b48b169895e8))
- Unwrapping workspace keys needs a second administrator ([`85729c02`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85729c02f20a490c055a8d294d869c8053e1f1e3))
- A lent database account has a record before it exists ([`c857d4a4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c857d4a4ecee05eca3e36f396068ccd58bab71e2))
- AI clients read no text of config files, and tenants no secrets ([`a6dc5de7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a6dc5de792b6570496ee72244c8da7454bbbe2ff))
- Only an administrator's text check may open the inventory's secrets ([`71ba6184`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/71ba618498192a91bb6c916ac82b74c9d130de03))
- An import leaves secrets that exist alone unless told to replace them ([`60aa01fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/60aa01fd4ea9615ad03f3da0fc67b016222cb6ec))
- An approved reveal opens the value it was asked for ([`af641f3c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/af641f3cba00b20c7a5ce05a14f46baad5768c94))
- A Server that joins later gets production files and grants only once approved ([`5e08415d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e08415de326d19854aa18a0cff2e6e4100824b6))
- An agent removes config files when they end, when it is removed, and on request when it stops ([`375aa01b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/375aa01bbb0776636bf4372bca13afdeef38ea3d))
- Replacing the master key replaces everything derived from it ([`0b7caa36`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0b7caa368794dcf59628938e18f39c5c9e5ded22))
- Referencing a secret in a config tree is a disclosure ([`bf0418d3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bf0418d32e7288def46c3fc270ecdb9755278293))
- Search components by package URL and list the images in use ([`f6f42ced`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f6f42ced0a38be6c03396603e3cd2632d08ac2c8))
- Take in component lists over 2 MiB ([`fce7dfe6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fce7dfe6248dcea8cc01888f1d8eee79f8a27e71))
- Read signatures and image configurations from registries ([`e0af54c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e0af54c3d8cd9a706bb0a43cc367b773862ea6db))
- Check image signatures and provenance ([`2116c796`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2116c796004abe2e8d5b0133726cc80bb6748cc5))
- Decide again when an update is applied, and refuse stale rollbacks ([`da6a6287`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da6a628724062a9c6da31a326f4ae2ab62eeb40f))
- Send registry credentials only to allowed sign-in hosts ([`8e51812a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8e51812a86234db28e9cf3bb547a85bcb0d23635))
- Say when health is not checked after an update ([`ec87cd41`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ec87cd41b394e7263010ab4ffab3a56c89213d4a))
- config files delivered to Servers ([`959986db`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/959986db8f371fb658c134e97ce48f5358d25a81))
- master key change, exposure search, export, reports and a Flow step ([`e11b920c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e11b920ce5b59b4235740f17e9647638732f6416))
- Leave a Git provider alone when it asks ([`9a873f07`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9a873f0737bc84fb13dc2c3d99021550f9f1ce89))
- Record and apply the digest that was reviewed ([`565226ce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/565226ceb50a2ab546b6c4049afe91c722cdb21f))
- Merge a request only where it was opened for ([`c194504d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c194504d65c0fb1bb619dd332f8e3b122e5579ab))
- Propose newer image versions for review ([`d1fe1c42`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d1fe1c427306bbec072c60916b4bc80ab829c1d2))
- Share registry lookups and guarded updates ([`7be2492d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7be2492de6440d6ca87683fe0a5c55b61ff2d11a))
- Open, read and merge requests at Git providers ([`428980dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/428980dc0c41d655cf2dd98350f20b89ea323128))
- Keep secrets in OpenBao and use its short-lived accounts and transit (SM4) ([`2b31743d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b31743d684926b6b31dcfee7e32e6bc548b9763))
- Give people and groups access to single secrets (SM3) ([`f73b754a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f73b754a90849a9ec4b534d456d011c0d7c6b423))
- settings approval, stuck limit and layout in the web app ([`e7b2b5da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e7b2b5da39ae95592c80ddd0c12b3e573631a9c8))
- harden rotation, approvals and redaction ([`6a322dc8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6a322dc804b3fe9d33d5433f6f99d8eb9c4072e5))
- a tenant's own secrets, used by name in its Stacks (SM1) ([`5c05a36e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5c05a36ebe659c5627b1e1aa5b5b56779b1a252d))
- rotation with verify, rollback and a grace period (SM2) ([`22809358`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/22809358b5506784d4e5ab643ac7c3cfbaca637e))
- one inventory, usage map, findings and audited reveal (SM1) ([`44dd4b43`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/44dd4b43d8bf100ff2229c5b2741996b4e462dfa))

### Documentation, tests and tooling

- Secrets tests: read the fake Servers under their lock ([`18df5f37`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/18df5f3713b3e1ac76e7c4f6f4b8c641bba6c06b))
- Browser tests: a viewer's first sign-in opens Welcome in resources ([`b3832680`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b383268015804ac54412c7a309deb60c152a7005))
- Browser tests: bring resources up to date with search and the new header ([`7d4211e5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7d4211e52054cd8f84f85d7234b264e1e150eb32))
- Browser tests: create the container on the suite's own server in stacks ([`42f89231`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/42f892311a995957362278dbc8e598dadff05e8f))
- Browser tests: bring container removal, websites and smoke up to date ([`37d06bd2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/37d06bd244b8509633c9f7b6962d158bb414b889))
- Browser tests: follow the Server page's alerts beside the health banner ([`a8bd60d1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a8bd60d1edfce8b8044f1a4ac535c31b5babe2ae))
- Make the browser send deadline test independent of timing ([`3d650d63`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d650d634d8d2f408c94e9a509d3dc1a7f01f5c0))
- Server test fixture: start the time limit after the setup ([`f98441fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f98441fdef45fac96b641bca08a7a574270f11d5))
- Flow permissions test: one time limit for all requests ([`429dc4ee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/429dc4eef6889fac44c5b777e916b025ea0a256d))
- Stack execution tests: wait while the dispatcher makes progress ([`4011e780`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4011e780a5dcfadc855e3460dba65417c1c0f247))
- DNS test server: find a port free for both UDP and TCP ([`65de80f2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/65de80f2741ba9b71f986dbd7f02fc050360f1f2))
- Alert tests: start the time limit after the setup ([`5f257526`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f2575269318c1f96132b733a088a3df1d773369))
- Tenancy tests: set up without the shared schema or a one-minute limit ([`0d1fe870`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0d1fe870121adf3e0787a198a323f8bb750a1b8c))
- AI permission tree test: read only the web's page list ([`b8ad5c84`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b8ad5c84a6c05b92726a59e653295d927fe42eb1))
- Backup verify schedule test: compare the weekday in UTC ([`ebdca0d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ebdca0d0ba05fa019ec53444bf622bc44eb7c4d7))
- Swarm tests: no data race with Core's own checks ([`8ab82498`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8ab824980be6bf70034566a3803fc2ad69ed6b55))
- the release job's files step, and a job the queue leaves alone ([`ffc96818`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ffc9681816e6ec48ad71d5db2ebd67bb4dc78cf2))
- Server tests: agree with what the merged branches changed ([`311256da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/311256daa4909c12badd067dc4fc4fec2e581bca))
- Tenancy document: leave table counts to docs health ([`140dfe05`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/140dfe054f71f1dab8e524294fdd50402b975c04))
- Expression size limit is tested without the one second limit ([`0ddfca83`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0ddfca836a35269eaff47b8394b595f05577ae03))
- Hand-over tests keep Core waiting on a slow machine ([`fa8b10fb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fa8b10fb433ab829f909e7f05ae74889e47ecf79))
- Panel stream test finds the other server's series by label ([`f24bb97b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f24bb97b7c2e0b27ee6955f8ff5302bdf05677d7))
- Late wake test measures the time awake at the agent ([`86f01c48`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/86f01c48bce8bb0e7f9dda9a97e72957347be128))
- Change timeline test waits for the inventory to have seen the Server ([`33080348`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/330803489b1548b288d8470a1b2ca637f791d87a))
- Follow the new header in the settings and tab row suites ([`ea439cab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ea439cabcd7b697f40a83d34976a243f0d3ed9cd))
- Bring the backup policy browser suite up to date ([`7dae8652`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7dae865262790360e20e4f3a44be4fb9874c25f4))
- Share the browser suites' workspace, welcome and account steps ([`dc67aa01`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dc67aa014c1c0aa820921c8e3a2c95009128909f))
- count the tables in docs health, not in the document ([`3aff6402`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3aff640265852db78ae8c5326ed0bab87f626988))
- State guards test: repeat Reap until the state is rescued ([`f3c89170`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f3c89170db4ceb31b8bc2d7a882cc57f8c09742c))
- Pull test: cancel when progress arrives, not after 300 ms ([`fc7c7e72`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc7c7e722a46a0656b6e6daeb657338d842f0cec))
- Async agent test: keep asking until a live request arrives ([`9f694c88`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9f694c88b5f96debde135fbf1ed166024c9de7f7))
- List the plugin container check among the label readers ([`ecb7cff2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ecb7cff203b0c73169138db9390016459f7bc1a6))
- Feature checklist: count the items in docs health, not in the file ([`5fe0c34d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5fe0c34dead184418f6ae855f9f93f9b9f237016))
- count of a full Core's tables ([`96b427aa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/96b427aa04f38ce7ffbcd73fd94e3b004257f167))
- Console relay test: allow for a slow start of Deno ([`12355d68`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/12355d68da2fcea34afbb8091772f89b4a7dec67))
- Format the workspace switcher test ([`3ef9c236`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3ef9c2367e3c790af101cdb46a866f7b41fa6b16))
- the layout test waits for a project's visit ([`8ca1c7b3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8ca1c7b32ce2a8cb248baa5c4102e72f0958c3ec))
- Secrets consumers test: add people while the sign-in is recent ([`8471fa0b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8471fa0b54c7066ada63a914f79793a7f2c55409))
- Editions tests: allow for a slow machine ([`33cc5d23`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/33cc5d23146cdf64f7eab0b006c24790d4be4ff8))
- Docs for the header and the workspace switcher ([`e98a7f99`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e98a7f99c2d776eed0688d71f8bf49d42422a6d9))
- Format the Restart tests ([`213e9be6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/213e9be647bcd518f953529cf65dab4127db2696))
- Panel stream test: read labels, and end when it fails ([`179ddf34`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/179ddf34a56e0d6cddad9e9136721ea5853f1e03))
- WeObserveIt leaves out Delivery metrics and Readiness ([`172e9649`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/172e964921e277619cbb14010400064f4be2b985))
- Start page test: a minute that ends while guessing changes nothing ([`d6f73882`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d6f7388292bb153c9737c25656ea8930e4bca51c))
- format with Prettier ([`c171504f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c171504f4c22046d5e61aa6bbd3923c9ecd7d275))
- delivery metrics and network quality use a fixed clock ([`9bbceb41`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9bbceb41c8d27e98df4ce12365170198c84d4e8f))
- Installer and packages: no test hooks, checked directories, closed ports and no socket by default ([`5453c2d7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5453c2d7226684ec50ce261b2b1031592dd8e3a8))
- pages waiting for approval stay in the app, and comparisons speak of WeManageIt only ([`799e906d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/799e906deaff15c0e71c9244f278e639bb4f0499))
- another person rejects the catch-up run; moves get time for the schema ([`22371ae2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/22371ae293a0f084c6d23283fb33fd1f146a9c33))
- the console relay answers pings and gives the runtime time ([`f8586671`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f85866712f497e6c5cfe839f870da2d7449107b1))
- Adoption AD5: test and document the new alert rules ([`5e90241f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e90241fe1dfe42509d9bf34c5b2b980535a6945))
- Adoption AD2: say what the installer's upgrade and rollback do ([`a9067449`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a906744986da7766e1ed9d4b38cbac0aef85015a))
- app catalog reviews, signatures, serials and ownership, and the checklist ([`b427cd5f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b427cd5f50f48e6327816c5ed9536bb72bf824d8))
- Adoption AD4: migration guides and comparison ([`dc0d8249`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dc0d82494e7aa719dd99e1396ff94ae0819b78f1))
- Adoption AD3: agent packages, Unraid, Proxmox and Helm ([`8d4a2f39`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d4a2f390ac43aeab7fbc23e87011a53ac859877))
- Adoption AD2: installer, release files, signatures and SBOM ([`bac81e3c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bac81e3c49881906965ad40f4ae59118f44f28bb))
- space below the source map storage line ([`3deec7ff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3deec7ff19415c9f230cbbda7d26ae5fbca18931))
- App catalog: the test drops its telemetry schema ([`6c1c21ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6c1c21edc39600572c34f30d1fb366ab3501fee2))
- give the console relay time to start on a busy machine ([`1ae31c63`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1ae31c63aa30ba3d157a55d8355f259b62dbd645))
- expect the new modules' background work ([`b8c0bb61`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b8c0bb6100f1ce1bc683102733aaa07e77990a3f))
- check the site script against real servers ([`74967466`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/74967466ca4531df1311e26f65debc7cc09fdb63))
- Document device management and tick its checklist items ([`7de4f472`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7de4f47247ee74cefabcac7d795c74bdc71bd4cc))
- Network Inventory: documentation and checklist ([`6657d78e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6657d78ee4b203b46dccd9535361f5f09002bca7))
- Document Supply Chain ([`2d331048`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2d3310489412bd40fed43304dd1e186306852905))
- Expect the update proposals loop in the full edition ([`293d2e11`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/293d2e11514f3bddc22bf02260117cece8c95d34))
- Document update proposals ([`0f3332b8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f3332b8e0c01725ec3da5457af6d60ab9cb507b))

## 1.45.1 — 2026-12-24

### Fixes and improvements

- Loading test: wait for the button instead of a fixed time ([`da089d6b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da089d6b64d723251a828284404ddf801605f789))
- hidden sections, removed members, settings version and named plugin tours ([`3e45d9c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3e45d9c06d802186fdd8c686ddf02984ee0d623b))
- Plugin tours: refuse disguised text and links beyond pages ([`0f28fa09`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f28fa096505151eccb0df28cd1b0c7296e5da59))
- welcome pages, checklist, tours, Help menu and What's New in the web app ([`eef4172e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eef4172e69c9ff16a217682b06ec61c5d2aeb52a))
- wmi onboarding status and reset ([`3f706c82`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f706c82eb2a935d6757e6fcf5385a37b04865d8))
- each person's state, the setup checklist, install health, What's New and settings ([`21edbfdd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/21edbfdd944ca78f58ac0b3d396c064c96fd5c81))
- a page can carry its own tour (plugin API 21) ([`7e389b3a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7e389b3a2001f4640667b9aac3b33dca0957bc31))

## 1.45.0 — 2026-12-24

### Features

- Add wmi ci-token, changes announce and repositories test-restore ([`b9d91bfc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b9d91bfc60c9b6d7f32b339818790f6c8fcfff17))
- Add HTTP and browser journeys as uptime monitor types ([`a70ba8d6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a70ba8d6e3ebd3e222b6aaac9ed4577f191aae99))
- Add journeys to the monitor editor and a Runs tab ([`abd9862b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/abd9862b8d7121a6033a10e773e2e5a3df38a4eb))
- Add wmi journeys: list, runs, show and test ([`51e9dcff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/51e9dcffc69780859c90f4b91b64137b3cdfb754))
- Add the Deploy Policies page ([`629606f1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/629606f1c6ae0c1e97e4dac3789a46ec7a5c444e))
- Add wmi policy: check Compose files in a pipeline ([`5fd1abf6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5fd1abf6cbc7fdb2b7c14e5416f042e4d5734102))
- Add deploy policies checked before a deployment runs ([`3fa70dd6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3fa70dd6adea0fdfbe0152e7f85115f2de0667ac))
- error budget pages, SLO reports and status page service levels ([`b71e0147`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b71e0147e532f097731c26749af29e119a39bce9))
- API contract, CLI, MCP tools, Flow node and dashboard widget ([`df22347f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/df22347f9c6627333833f4bebcfd559ff777e3c1))
- SLO error budgets from monitors, runs, backups and metrics ([`12bd3771`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/12bd37712227ab72e5c1b126b7b9fc6075a5dc23))
- Recent Changes page, What Changed panel and change markers ([`a9c165c5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a9c165c5c053d2fd4a1fe288a02391e0743d698d))
- the timeline in the API contract, CLI, MCP and sections ([`b02fcdf5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b02fcdf5d16437e2d5afaabb8df05de7f2a350ad))
- one timeline of what changed, and what changed before a problem ([`f273caac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f273caac5e0fe7d3219ddc2c594ad6f47070ef06))
- events that are changes (plugin API 18) ([`6a772eb8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6a772eb8bf09aa7a0ce90ab707c473d36015158b))
- Add push, the policy editor and on-call self-service to the web app ([`5b8773cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5b8773cfb5081ae3a05c5c18d512594cf6a1a5ff))
- Add push devices, delivery tracking and on-call self-service to Core ([`85b862ab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85b862abb2e4593b22d8a70e88bb630ae609c99f))
- Add Web Push encryption and VAPID signing with the standard library ([`6582dd2b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6582dd2bdcf5d4743b90a78d697b58f25064f5ef))

### Fixes and improvements

- leave the PostgreSQL driver out of its build ([`b7760460`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b77604607880087ad262cbc954d0ffe4cedec13c))
- leave out what only WeManageIt does with a browser ([`e5aec4fb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e5aec4fbe801ee2da33cb74dc7bdd9449e8acfca))
- count a Flow's numbered runs whatever the database's collation ([`1911cc43`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1911cc43d511678efec685193636c454cedb7522))
- show plugins whose manifest has no connection or folders ([`7adf6c9b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7adf6c9b4547e48092528e5ea2f875f29d930a93))
- no incident about an unrouted incident, and no swap floods ([`f991f9cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f991f9cf1c85d09fdcbcddfb3999654dd3ec4a8f))
- GitLab components: files by comma, and -- before positionals ([`67756d4d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67756d4d0de74e2ef441652bdc2e7d150fbf07d8))
- another proxy needs the secrets again ([`b759c3fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b759c3fdbb4810fd146b0ec19f2d8ab9be5aa5c9))
- Readiness rules hold create, start, moves and GitOps containers too ([`97b0c72d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97b0c72dfbf494ad83345539a8869445a2faa158))
- Browser journeys: decide what a page may reach outside the browser ([`3396a515`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3396a5152f6d6feb38bf50877784944b4e71c697))
- Say what a tenant's own limits look like ([`afc1c1c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/afc1c1c074e2327c514663a796cd1a211ee310a3))
- Describe durations and page options as the API answers them ([`44e648bc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/44e648bc2bb5ddd37fb2670893c37eaf5060f457))
- Manage WeManageIt's objects from Terraform, OpenTofu and Ansible ([`bc5e4193`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc5e41930b38e9a67834372b3756de53b3a452a2))
- overview, scorecards and settings pages ([`9711c28b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9711c28b22aeefab33f67449c5e4d3ef25fd1d92))
- API contract, clients and command line ([`6416c54e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6416c54eb00119964f597e0cbdcb72e6b25875fb))
- score services against production-readiness checks ([`91dac581`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/91dac581dd227e2d14b4d1ae627daaecf048acff))
- refuse private push hosts, single-use acknowledge links, page limits ([`cb497917`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cb497917c5647a275ffea510b0aab6ac65c2045b))
- Show each page's time to usable data in the Performance settings ([`608ea2c5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/608ea2c50f9a4ea6aaeca205af5ff18cb57c90d7))

### Documentation, tests and tooling

- label Readiness and Deploy Policies in the catalog ([`520ce8ef`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/520ce8ef3d80f278e22712a5cc4b720f422f8655))
- Expect the usual refusal for a journey's runs ([`727e9f3a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/727e9f3a755078f1cab5e947550a5f5303e5b8b9))
- Add GitLab CI components for deploys, policies, runs and restore tests ([`efbc71d6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/efbc71d6969d37a28afd4684e3d67422ea68dfb1))
- list Readiness among the wide pages ([`fc90daa2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc90daa2853f68ef3e3e8839677c4c5012aa9340))
- user documentation and feature checklist ([`9aede70f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9aede70ff76d49cfbaace5853a62d352834fa6cf))
- give TestTenancyUpgrade time for its four Core starts ([`9941cffd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9941cffd1078793fde31a571984c09576e565ebe))
- longer work fixture deadline and the new status page slot ([`a86dacf6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a86dacf6da24e312d7a8167c208270d3985d3afe))
- SLOs, status page service levels, CLI and the checklist ([`8d86bed5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d86bed58e66549333309f1e1ea2dc2e8b410fa5))
- make two timing tests deterministic ([`1b4f5a32`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1b4f5a321e7bbc0d5547d41b4b2049c64a66d36a))
- Recent Changes, plugin changes and the checklist ([`bf4b8518`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bf4b8518db1f94850ebdd7a62efb4f691543c90d))
- wait on the skeleton count in the Website Assets list state check ([`3df9e3ce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3df9e3cefdc4817847fe326f8064d884343e4f0e))
- Renumber the operations intelligence items from WMI-3200 ([`39eb9770`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/39eb9770867d717a7721e8a18f71af6e2994b025))
- Test push messages, team pages, device limits and approval notices ([`e19c53e3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e19c53e31104eb758948e26131595ade562f98f3))
- Document push and paging, and list the operations intelligence plan ([`93224bc6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93224bc66d31a91891dc19b38053a2cd6281c9a8))

## 1.44.1 — 2026-12-23

### Fixes and improvements

- tools mask errors and logs, share a sliding limit across Cores and refuse method overrides ([`dd126a0c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dd126a0cae8ac78859dfa4d4379456208cdb4fc0))
- the only administrator rule is off by default, waits after a removal, needs a tested Alerter and records first ([`9d9e2c66`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9d9e2c66748bb1ee488ebda7e6df63025e3b01fe))
- mask a refused plugin tool's error ([`d6f0ca7e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d6f0ca7e2ba380ff0a6912c8e2db3ebcdddcce37))
- notices that nobody's settings may silence ([`878d8495`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/878d8495074acd4ab58a054bcf0213f94dbf0893))
- the folder grant's fields in the web app's manifest type ([`3a4e560d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3a4e560d9e087317202c2d1b6bc1c7a2225b832d))
- settings and the reason in the web app, with the regenerated contract and clients ([`1190389d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1190389d1ca984516cd7d35e1d6bdea885bced95))
- the only administrator may approve their own request, with a reason and a recent sign-in ([`c87d4c50`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c87d4c50b0149ccf61702446c73afd77eadb4eed))
- consent covers what a folder grant means and guarded defaults ([`5f0d2ea7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f0d2ea7e3f7271fb85bb1b88845934c7022b206))
- tools send only GET and HEAD, reach no files, and have a rate and size limit ([`fd00792b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fd00792b414514418c47c0d508675a849cb4e0bf))
- folder tasks check where a path really leads and never follow a swapped link ([`49cefa6e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/49cefa6e44f98fd4a5058ff333a38123869f5b5f))
- Number folders and tools plugin API 20; guard jobs, and let a new connection keep guarded defaults ([`276e1c71`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/276e1c71a3531cfc3e7b7dbd2caafaa5804e1ed6))
- Document the Traefik plugin and list it in the feature checklist ([`4f28ebdc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4f28ebdcd231e07c0e5c367f3b026486d03e4e62))
- Plugin API 18: folders a connection names on a server, and read-only tools ([`e73b1c4f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e73b1c4f324318a3642a2f3444eafe573650af24))

### Documentation, tests and tooling

- the Traefik page says the only administrator rule is off until turned on ([`a532becb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a532becb5f15ce3d18ed0cf1cd9bdc3843c89f54))
- folder consent, tool limits, the Traefik guide and the checklist ([`27f2dd8c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/27f2dd8c4ada946c519f2e7c2a7498766ec83cfb))

## 1.44.0 — 2026-12-23

### Features

- Add Right-sizing and ChatOps to the AI permission tree ([`63fd9909`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/63fd9909043abcf4287553fcdf1df01c38555bf6))
- Add source addresses and Mattermost's confirmation rule to the ChatOps form ([`d962218f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d962218ff4db926c788a6ff5d2a3306bbe6e4d90))
- Add right-sizing recommendations for containers, Stacks and Servers ([`d9c7b7be`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d9c7b7bea38d05148c31c56542cecf9db1f483e8))
- Add host health: collectors, problems, alert rules and a dashboard ([`8d93adfb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d93adfb7ce71199766d94833326d9cfdac599b2))
- Add ChatOps for Discord, Slack, Telegram, Matrix and Mattermost ([`829ed4bf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/829ed4bf524ebe7a1c1b788d249ce5ece069b1ca))

### Fixes and improvements

- Let the policy tests raise the policy time limit ([`0ed6575a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0ed6575ab9838be8016614125b60560eb43ea54f))
- Review a right-sizing change before it is asked for ([`3890b6ef`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3890b6ef61c7c36460ca7b3e666aaafe4c26132e))
- Trust ChatOps requests less and check them earlier ([`de4b6ba3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de4b6ba330233d36c82b90f07088fb6cf2faeb7d))
- Keep links and mentions in ChatOps texts inert ([`54fbee42`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54fbee423c38b314c4d78d5bb38c534bd99123a3))
- Check a right-sizing request again before it is applied ([`ccced63b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ccced63bda9678ee74f1354b7c9f040fc7f96120))
- Bound process names and give host programs a clean environment ([`811533fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/811533fd05cb7ff6c25c56cf6d12c9730e0fa4ea))
- Check the documentation in the pipeline and fix what it found ([`6fa9cb8f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6fa9cb8f3b433a33ab28e6950665da87f393596e))

### Documentation, tests and tooling

- Count the platform's compliance reads in the tenant workload test ([`32440d12`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/32440d12a59b41b12b0a915c57f3f262314cc740))
- Describe the ChatOps limits in the feature checklist ([`aee4fb31`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aee4fb31ed32bb7bb7c052a051e49aaa73ebf7f0))
- List ChatOps among the full edition's leader work ([`d628f505`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d628f5052a3087d4aa0b18ca94ad2589f4a9f559))

## 1.43.0 — 2026-12-23

### Features

- Add read-only review endpoints for create, bulk and recovery actions ([`7f820147`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7f8201474f6975ce4b0c34137d7a55cf25fb5b11))

### Fixes and improvements

- Keep environment values, commands and arguments out of the audit trail ([`57b02425`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/57b02425d8164463fe80231375c6246b6233152c))
- End create, bulk and recovery forms with a review step ([`4a3679e7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4a3679e77fbee931ad730ae8ec1a43e88ad81fdc))

### Documentation, tests and tooling

- Keep the work tests steady on a slow runner ([`a7f84dee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a7f84dee4e4a905b92d9053bb681ec25495da79e))
- Document the review steps and the Connect an Environment wizard ([`95ed1069`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/95ed1069ed4b854658af4bf216f93699fbb532bf))
- Update the browser suites for the review steps ([`026a5a81`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/026a5a8103b6897bc85c9c1eb51c6d0a974e8f99))

## 1.42.0 — 2026-12-22

### Features

- Add Relocate Stack to the web app ([`1b193a3e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1b193a3eea9e88f6e95136e19779102766cf52a1))
- Add Relocate Stack to the API contract ([`ec9ba3de`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ec9ba3ded421c769fdccd476f892fbc5e75fb6e5))
- Add Relocate Stack ([`05d2c60b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/05d2c60b10d91827b5b80d161c6592a35a27b10e))

### Fixes and improvements

- Test the page width classes, the splitters and Scripts at three window sizes ([`49ae9d11`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/49ae9d1176c76bbbf45370b221d4aedc6ff03e55))
- Give every page a width class and let working pages fill the window ([`2f4408a0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2f4408a02f66bb2bc363f8c76ff237b3e6f25736))
- Keep each person's pane sizes with their sections ([`6d53ac67`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6d53ac678f5033243c3ed324fa6feb57516eb7b9))
- Open Compose Stacks on the list of saved Stacks ([`f80c05c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f80c05c36b929e61addccb558780461b8a8af8f2))
- Fix the template gallery's cards and make New Script always open ([`9b4aa746`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9b4aa7463faffa7acf43d43fd008c161c5987a56))
- Document freshness labels and regenerate the API contract ([`c4c6257b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c4c6257b8100e4293cc35ade383841d85dda0433))
- Show reachability, identity and approval on remote connections ([`49734944`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4973494434afbfce5c5389a3302ef7f8b08786af))
- Keep a plugin connection's test and live reads apart ([`3557a0ae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3557a0ae242d3d8679e55558694c81548dfefebb))
- Show connection and last known state apart on resource pages ([`71097531`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/71097531baa15dc284b9322f11f35cafc56939be))
- Show the last check on status pages and mark old results ([`aca6f16a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aca6f16ab2d929ee11f9ae6b59ce6b2ecd200766))
- Read the health banner from the instance health report ([`420e3dcf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/420e3dcf7c26eb06b398a1171b96da25abb6ff79))

### Documentation, tests and tooling

- Document resizable Scripts panes and tick UX-P20 in the feature checklist ([`6d0b8e34`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6d0b8e340941f41e26e2a67843f080db1cc25253))
- Make the instance health test independent of database speed ([`d07a87dd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d07a87ddba58c01d7019fff9d241a8d0fb9acc8a))
- Document Relocate Stack ([`4dcb0d8a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4dcb0d8a2f718f865cd98d46a009b11f2b0d555c))

## 1.41.0 — 2026-12-22

### Features

- Add the shared action group, sticky context and target wording ([`6a34b137`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6a34b137149f16f5592ff16f4a6e2cbba58405f9))
- Add a key and daily text to the status page's uptime strip ([`56c3d0af`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/56c3d0af3c73d5444b99d20685bcf10a3831422e))

### Fixes and improvements

- write a run's output one write at a time ([`7a552a18`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7a552a18142859bb4ac56feacb5b63171364fc8c))
- Test the action hierarchy in a browser and follow the new controls ([`7ab39792`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ab39792625b4d01043ae938734e9ce93a78cbae))
- Separate destructive actions on Git, backup, website, plugin and Proxmox pages ([`c22bea8c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c22bea8c939a0bb9c14a6c49858b1bc39554a391))
- Keep the server and folder in view in Files, and separate Delete ([`52357a61`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/52357a61d13a240831a03ae9438d265ab26588d9))
- Separate destructive actions on containers, images, volumes and networks ([`746dcde5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/746dcde5b41b2f829f35a64bbd2e61673b3306e4))
- Save the grouping choice of Alerts, Events and Executions to the account ([`895e1f8d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/895e1f8d1728b3a1af2fc12a55c87f1481c9f2ad))
- grouped alerts, events and executions, and an exact bell ([`552dcd2f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/552dcd2f1c4d748dd66ff2aba440c4a6d47dbcd1))
- API contract: alert triage, event groups and job groups ([`6b2cb32c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6b2cb32ceed0d43b4dbcad60831ad7eebff43363))
- triage lists for alerts, the inbox, events and executions ([`116a899c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/116a899cd7c655f5662f3772c9056fef4a62b7dd))
- Bound environment health reads and report unreachable as an answer ([`f276f7a5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f276f7a5143a499b01ee36782514a4f265424ce4))
- Send a Server-Timing header with every API response ([`9ad74ac1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9ad74ac118306f89a22ffce9c828bbb5021d4d94))
- Check each environment's health on its own in the background ([`011b2475`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/011b2475d590e1f2c5a59538453fe2ee281006c8))
- browser test for delayed and failed list reads ([`ee539617`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ee5396174a72f281fe9cec0fa4607b54eae68d07))
- use the list states on list and summary pages ([`8f56f2c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8f56f2c0784db2f4645b84a6f7013367355f5366))
- shared list state model and components ([`e7b250bf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e7b250bf23174aca9a04d14a9353272d2685e604))
- Fix stale and unclear wording across the web app ([`72982367`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7298236709203008956f86edf571eb91517fcd25))
- Open the Containers tab from View Containers ([`4701b4d4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4701b4d4375fadab741883e863dfd1b905bb573a))
- Take Wiki titles from headings outside code blocks ([`abd0631c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/abd0631c97a07b2639558b0d5493203b387f4d41))
- Cap exploit percentiles at 99% and show CVSS to one decimal ([`17b2feb9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/17b2feb9343f241115f337a22b2c04fad9cc7403))

### Documentation, tests and tooling

- Terminals suite: the New Terminal dialog's submit is a button, not a menu item ([`a40c69cb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a40c69cb386a4ec71f79e6055cc7e21c39a99db6))
- Document the action hierarchy and sticky target context ([`e29574a7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e29574a751a8d6fdf6e9ae06d151249575f25b80))
- Tick the UX-P1 items in the feature checklist ([`a59a390e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a59a390e40a085d17c26d09366a38dbc9da7f64c))
- Bring the wording and link fixes to the desktop client ([`681eaf37`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/681eaf37791b3a6a519410bad99fce532479def9))
- alert triage, and tick UX-P5 in the feature checklist ([`dde6e868`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dde6e8686c28ddd366d4a8d69897c07ad9a608e0))
- Document environment health checks and request timing ([`8ea6058b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8ea6058b99ae3ac0118cae1c7a3610b1aefcfd59))
- list states, and tick UX-P2 in the feature checklist ([`fe740550`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fe740550b507a99fc68ca8107262c2f914ecaaa7))
- Feature checklist: adaptive page width items (UX-P20) ([`ba452c4a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ba452c4a383d091e21a8bde0c72460bd2868511e))
- Add user experience audit items to the feature checklist ([`b159cd45`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b159cd45dc1badda08f51cf31ac89b4a24152c8c))

## 1.40.3 — 2026-12-20

### Fixes and improvements

- Show steps WeManageIt runs at create as such in the dry run ([`c7caaa2a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c7caaa2ad89152949be3d37ef829c771740da069))

### Documentation, tests and tooling

- Read the expose test's inventory IDs back instead of assuming them ([`fae6cd0e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fae6cd0ee48a402708813130996a56bc8cdb4213))
- Give the API integration test room on a loaded runner ([`e0c7e569`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e0c7e56946577891df4b2c1c4bfd310669dae3a5))
- Regenerate the API contract and clients for the plan's atCreate field ([`3534abd5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3534abd5290ec0c929638a93095c615e28a2d5c1))

## 1.40.2 — 2026-12-20

### Fixes and improvements

- Let a template build replace the image an earlier build left ([`bade3b07`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bade3b07c4122fdf2be1ccc804fedfdc069076c0))
- Let new Build Runners, freezes and maintenance windows save ([`70b74db6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/70b74db6b0a59b1d9834184f5729404a654aed82))
- Show Proxmox's reason when it refuses, and check storage content first ([`1c2a1e2b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1c2a1e2b834d26e7ba2604bbb7a1efce15613828))
- Let new steps and profiles save again ([`35ed058e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/35ed058e6f2285d785149392e002a6c3e662555d))

### Documentation, tests and tooling

- Explain template storage needs and fix a stale Work sentence ([`03570178`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/03570178745a6bd709ec078851c4c3b43eec303c))
- Give the host script timeout test more time to start the shell ([`78bdfef3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/78bdfef3d9bcb1215d90d765cdfabe2c4726c55e))

## 1.40.1 — 2026-12-20

### Fixes and improvements

- Keep a label's help mark on its last word, and show empty states ([`6e19c5c8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6e19c5c88dacd59abd02289c9c5ae239aacec47f))
- Title Case the labels on Workspace Settings and the Settings pages ([`ec43e639`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ec43e6394e1b3f1044334215848cef9dcce88827))
- Drop raw browser frames from option groups and term lists everywhere ([`99fe09d2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/99fe09d26d6a6569186b43ad651db487f32f5a1f))
- Line up form rows, toolbars and cards across Docs, Work, AI and IaC ([`c1a3aec5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c1a3aec5d1827003476c31544ff7051d2008620d))

### Documentation, tests and tooling

- Keep the expose test's guest a Server through inventory correlation ([`3951c06b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3951c06bc969705b8346c9214afd22f6be9f833b))

## 1.40.0 — 2026-12-19

### Features

- Add major-incident mode to incidents (WMI-1877) ([`6d99be17`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6d99be1761058664ea2bf5cafe1638944a12a9e9))
- Add problem records, change requests and post-implementation reviews (WMI-1878) ([`32eb5587`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/32eb558750f4f1fa81bc5150f4089059e40622fb))
- Add Pulumi projects (WMI-2100) ([`a42bb508`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a42bb50882f6ff5c2520cace2a11de1cf10aa93d))
- Add billing webhooks, a cancelled signal and billing brake settings ([`7fb854fe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7fb854fef9b8106040170c74fc817e4e44c093d6))
- Add the Knowledge page to the AI workspace (WMI-1920) ([`05aa6577`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/05aa6577d1c688ac41a83d2a38f5bcb7a00671fd))

### Fixes and improvements

- Stop agents in one process racing on what they report ([`c679e6d7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c679e6d756f8ea3bd0d829f54074430c12cc8d5e))
- Keep the probes' drivers out of the CLI and worker ([`2f5729d1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2f5729d1f47c559cd24cb93355b5eac4bf339af8))
- Record a waiting expose intent under the guest's lock ([`93b3e045`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93b3e0454058ef31c60bc5c1ccedcc342e65d8a1))
- Reserve site-sign-in as a tenant slug ([`e76f3e8e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e76f3e8ebe15378c6759d9875accea86d204d372))
- trailing blank line in leftovers' iac/scan.go ([`522d6a53`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/522d6a53e7cec83e01868cc2e658cc1c98e15e8b))
- Recovery drills: security review fixes (WMI-3042) ([`1fbd17c7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1fbd17c7b4b0e271fe76ba8b42af7fd36930799e))
- Fix the third security review of stage8-leftovers ([`401db47b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/401db47b0a9830303d2287cb52d96a4cddfa25a6))
- Recovery drills: cost caps for cloud drill targets (WMI-1485) ([`801ec1d1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/801ec1d1044514f62789b5849885d4c9704488f7))
- Grants parity covers host backups.read ([`d0c82f81`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d0c82f81d01892dc7ac239ab3490fb903a7d89e5))
- Start a JSONata query's one-second budget once JSONata has loaded ([`54f90df9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54f90df9e9adb1dd94c67da59de4632b1ee7c4a7))
- the look-alike check leaves the public suffix out ([`2e2d3abf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e2d3abfe08b5d633bb5dd26299bf50a1b4a035c))
- Recovery drills: network isolation check and production-only credentials (WMI-1484) ([`6013d8b1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6013d8b11eff2c987cc0990f7896259e741d82a2))
- Fix the second security review of the IaC and leftover items ([`75af4770`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75af4770ed8089b4c306f6d730ac661ea5bdba17))
- Stage 8 tenancy: security review fixes (WMI-2963 to WMI-2970) ([`c64b0c7b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c64b0c7bea134d83cbda9d5becb3f45bb6a15faf))
- Docs routes and cutover: security review fixes ([`58e15d0e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/58e15d0e9700a5dbde33c72444973f889baab6f7))
- Recovery drills on ephemeral cloud servers and Docker sandboxes (WMI-1483) ([`0ecdf40f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0ecdf40f31fda2a4de0cfd29ca474db04a422622))
- Docs routes move to docs schema 12 ([`f08a2238`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f08a223846cd95ac329cc517ee1e01cc07593dc7))
- Route Through for Docs public sites: plugin API 17 siteRoute (WMI-2308) ([`69280d1d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/69280d1df677fe2373d6cc4e8962f78813842340))
- Run tflint, Checkov and Trivy as plan steps (WMI-2540) ([`8ab59929`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8ab59929fbe1e2ba05d3dec3569b19214f55038e))
- Require Recent Sign-In on approval nodes, forced on infrastructure nodes (WMI-3041) ([`c347c0e1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c347c0e16644d9417ef3ee550f4ce406f9cfb6d5))
- rejecting needs a person too (WMI-3040) ([`579f1fc2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/579f1fc2eb696b5a955b6e8a37839cca8d871c43))
- Recovery verify steps: Proxmox backup restore verification and database integrity probes (WMI-1487) ([`d10a719f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d10a719f24cb52c812534d3cb39df797d3b43dfd))
- Fix the security review findings on Docs sites, imports and Wake ([`b374e147`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b374e1478bbe0f0c88fdf5c25970f65c3d9bd823))
- Give tenants fixed shares of a shared server ([`dfd0b967`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dfd0b96711e743189475e49a5c848a794e34e8c0))
- Open Work issues from security cases (WMI-1866) ([`54286adf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54286adfb33f18614d2aba5e011055eb5464271a))
- Plugin API 17 review fixes ([`5b6d4c23`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5b6d4c234c573cca4033e867e7f2de49361f973f))
- Proxmox stage 8 review fixes: a bound, stepped-up Flow approval, exact intent withdrawal, and safer destroy, backup job and firewall changes ([`13c13e76`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/13c13e767298565a308b2f94d545de9ec53a2dbe))
- Link an alert's Server asset to the issue intake opens (WMI-1865) ([`a1a936ff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a1a936ff68a4d31037e412d4c82be735f8929734))
- Gate workflow publishing and start Runbooks from issues; tick Work WK1 ([`bb7499ea`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bb7499ea8d338e6c50a418a5bbdfc0b0fc386a27))
- Colour only links with a tenant's accent ([`afe2b4c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/afe2b4c318b0f7ec71ce6a5d585d63c2556cec6c))
- Let only people signed in to WeManageIt read a public site (WMI-2307) ([`2f494c79`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2f494c79f73bde7dfb517584dbd0e81393c2423b))
- Keep tenant domains to members and re-check them daily ([`f8512a99`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f8512a99eb5627513bd030a07f801d58a1d2f662))
- Fix the stage 8 leftovers security review findings ([`afa9b044`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/afa9b04445a84556dfa64e53cbb0c5e4851f9d38))
- Stop an archived tenant's work and keep its data ([`2bc9a31f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2bc9a31f6fbd38107e23f19471be5e74e05c36c3))
- Proxmox provisioning: a Flow step, MCP read tools and a backup job at creation ([`aa21eabc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aa21eabcd6fe2a886a1a74a71d1cbd20dcf0f3a1))
- Proxmox screens: singular counts in Overview notifications; a changed alias keeps its comment ([`3bf926ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3bf926edcf9631fa4fd5711a5a6526dc788cb2a6))
- Plugin Events tab: fix phone-width layout ([`550f3f68`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/550f3f68918c86dac8a2b4260d7c51258c9f3851))
- Bring Wiki.js page history through the API import (WMI-3000) ([`f783cc80`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f783cc80083d6299397eba248883e40d08341281))
- Dedicate tenant servers by default and fence tenant work ([`8789f49b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8789f49b6d5d3e6e8ea0b007e2b3be0733e41cb9))
- Index recovery plans and their quarters in the AI Knowledge store (WMI-1492) ([`e9088129`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e90881290e8a7642a93f12e43989d0345549ef47))
- Plugin API 17: Flow templates, backup state, form login, wider tables ([`4adafcac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4adafcace7a3ea0cc44567bf65dea9ece1c9e418))
- Alert when a Proxmox guest's snapshots use a large share of a storage ([`32fca9f7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/32fca9f7b02cea659025bd38f7e944296f7bd4b2))
- Withdraw an exposure's Network Paths intent with it, and orphan a deleted guest's exposures at once ([`50918a2a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/50918a2a90d597759c57299b22ace7242b615bf4))
- Remove an Ollama add-on again when its model server cannot be added ([`767139ef`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/767139ef7e66ab514f7d6d5c933fc0e875fb5fe7))
- Show Proxmox notifications on the cluster's Overview ([`301a95cc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/301a95cc493af47074d6a067eb0b4241eb3e5b67))
- Proxmox node network: MTU and VLAN-aware fields ([`02b5c3dd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/02b5c3dd21db143f2d445e8ad0ab5b4cb6bcbcc8))
- Proxmox firewall: edit rules, and screens for security groups, IP sets and aliases ([`56c7f836`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/56c7f836a3e6cb9c81065fe0efa61d278fc6d6ed))
- Retry a module's table setup when a starting Core deadlocks with the active one ([`ed4df2a2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ed4df2a2bc821f591497a6caa8d1d27089058692))
- Watch a live desktop session read only (WMI-2143) ([`063ab8ca`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/063ab8ca3d88293f424f87db3cf4a38ce8694be1))
- Wake a connection's host with Wake-on-LAN through its server's agent (WMI-1610) ([`a09a1291`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a09a1291f5e148b272f85bb594ea36cd7aa42c0d))

### Documentation, tests and tooling

- Let the policy test plan again when a policy cannot be evaluated ([`0844dc29`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0844dc29dc40ca35cf5a82f6484ba0f85f0aee04))
- Let the expose test wait for its intent before changing it ([`0354a1a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0354a1a977567e32bbaaaa3b1140203619d47d45))
- TENANCY.md counts and shard durations after stage8-recovery and stage8-leftovers ([`240d2256`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/240d2256d98f29eca102c0afff863e3d840f79db))
- Regenerate OpenAPI and the clients after stage8-recovery and stage8-leftovers ([`44e73091`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/44e73091de8b8f67ce9c443d40d06bb8442ec1fb))
- Let the app grants test wait for every tenant index ([`49aaa2f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/49aaa2f4ee59bbe03fd44df5c0fc13ea15986504))
- Skip a redelivered duplicate in the MQTT trigger test ([`f54222e3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f54222e314c8ba969d6bc7ea2c002f3ac37eef38))
- Recount the feature checklist totals ([`f5ceaf65`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f5ceaf650a541c58b34e7861c98e637f002e6fed))
- Let Billing members read their tenant's logs and metrics ([`79d4daa0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/79d4daa02064bb15baff6c1b2efdc7af1e211d2b))
- Regenerate the OpenAPI document for the site sign-in route ([`5e208f94`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e208f944d300991c4c0c765969b9b15165ffd44))
- List the archive stop among the tenant label readers ([`73d9a7e3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/73d9a7e31920cd50d67bb9a91e59cc30e71837e4))
- Say which quarters a recovery plan's Knowledge item holds ([`f300033b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f300033bf08517d3ddb475af4aca59fd42b55a09))
- the official catalog retires the Proxmox Backup Server plugin ([`5be8a894`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5be8a894a1ebe692d3afa07314656e948200920d))
- Say why several monitors and browser port forwards are not offered ([`e2e515f3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e2e515f3c5d18fb0c3b295dace9f1ec99a5b8bca))

## 1.39.0 — 2026-12-19

### Features

- Add behaviour detectors to Security analytics (SA1b) ([`69cbd779`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/69cbd7799368e86fc4da7fe6ec7012fa43b5e77a))
- Add Work AI helpers through the AI permission engine (WK9, backend) ([`a11bb9c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a11bb9c9b73a0616b16a3ec7aeb9fe633cddce6d))
- Add Work imports, YAML configuration and plugin issue panels (WK8) ([`bac8cca2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bac8cca272bc633b3166bdc2ca6b21fe8d8bf7b0))
- Add Proxmox Monitoring, Capacity, Costs and guest Metrics, the fit check, and Firewall Network Paths ([`1f3fe1b5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f3fe1b5aec72940ff349c314aa23498ca704b32))
- Add the planning API contract and tenancy registration (WK7) ([`9360e5da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9360e5dadc266a9c3dcd2225b45d548bef45359c))
- Add the planning backend: timeline, teams, plans, goals, calendar (WK7) ([`0d59d96a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0d59d96a2363673e4300a47e14b8d81f3a1384b9))
- Add the service desk web side: support portal and staff screens (WK6) ([`7163b6e1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7163b6e1b21798422f237ca213e963cc5e5a5078))
- Add the Proxmox Administration tab and checklist entries ([`be6d72d6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/be6d72d6b33e0faf5cf64fc4daddc7a19c7102c5))
- Add the service desk backend: desks, portal API and SLAs (WK6) ([`92a35095`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/92a35095c25fbae3a25306e81b0cda393b1e04c7))
- Add Proxmox backup jobs, node, cluster and access administration, host configuration backups and sign-in events ([`94e7e8ae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94e7e8ae4237600b745e2a52ffc6d67cacdbec3b))
- Add Proxmox storage, network and firewall UI, API contract, docs and tests ([`b40730b3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b40730b381ec0de7f10cac7ff1b7c3fbc2a4f7c7))
- Add Work notifications, automation and integrations (WK5) ([`2b0f6cb8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b0f6cb8335af013496ed0c1df3893deb3332722))
- Add Proxmox node network, SDN Simple zones and the NAT check ([`6cb2b006`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6cb2b006cfc355a08d801df19a1b57f97cfdb3fa))
- Add Proxmox storage content, transfers and definitions ([`537b013c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/537b013cc1d0da10bb814a015a564aaa03b34d17))
- Add Work filters and dashboards pages ([`640d20c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/640d20c4de5a48e69379bfa29183bac4326663b4))
- Add Proxmox guest management pages and docs ([`20a97fbe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20a97fbef98454c88901e428f8421b1bb2345223))
- Add Work search, saved filters and dashboards in Core ([`12547ecf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/12547ecf9f708ccb42c90bb122f0dae470981f93))
- Add Proxmox start order, planned reboots, decommission and orphans; wire consoles ([`a9041fa6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a9041fa694e66c239d6073d88ad9a02b311c8464))
- Add Work boards, backlog and reports pages ([`43bb65b7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/43bb65b73fbef16e768b28473bdbe7c9a99823c9))
- Add Work board, sprint and report routes ([`1cbf1638`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1cbf163898db52ba2b3764dfafb68061a39af920))
- Add Work board, sprint and rank foundations ([`58cc0dc8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/58cc0dc8497b56a4ea177bccc3d94f9b9eebf02f))
- Add the Proxmox provisioning pages ([`445a15b2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/445a15b2da820fa50c238089fc6ae5f59864f62f))
- Add Work workflows with drafts, approvals and a designer ([`85087a7a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85087a7a0247acf1b083f19f4084cd3923538061))
- Add the Proxmox provisioning engine ([`af21ae11`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/af21ae1176b1293cc959df041cf84c68fd57bfa4))

### Fixes and improvements

- Let an agent's trust problem reports end before the next test client ([`dd84238c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dd84238ce1e90d33c42b6f4490d4cb96a160c04d))
- Keep agents connected when the agents table has no tenant_id ([`e5b38e01`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e5b38e01e7ba33506000fd59e81604a0b0edc432))
- CrowdSec notify-values answers the Names schema ([`dfc2b2b1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dfc2b2b17354a220b0506182ccd8f8dd020096fe))
- publish, mesh and Work places ask for consent in Core and the web ([`4dd372eb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4dd372eb2028d431057244fc6ad13dbd909fbeb7))
- one list of Core-only handlers, one check in the call route ([`71c62930`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/71c62930ca03dbea1909a0b7f9973d2fab4ac8b3))
- Guarded settings: a re-entered secret may go with the change ([`b3d20c86`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b3d20c8632bed03ec35dc942840bbdc7aabc52be))
- Plugin API 15: security review fixes for guarded settings and email ([`f2ad38a4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f2ad38a4dde79f61ba541fc54abe466c10979e75))
- fix the WK10 security review ([`1aa82a34`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1aa82a344d71ef3b784f16d52a54707f6bd3c784))
- CrowdSec CS5: fix the security review findings ([`7e36be45`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7e36be45bb3ca45314626b12f1cf3d6b502bdacb))
- Format the API spec ([`ff1441dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ff1441dc1a01dee95d428c6b18f55c09661798c5))
- Proxmox Expose: exposures follow the guest, deferred requests rechecked, remove and change ([`d29bcd2e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d29bcd2e074a7ab40aa91814aa3b0f7a4c393324))
- Plugin API 15: an approval may hide chosen inputs from the approver ([`51aba3a8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/51aba3a82f67e4bdbe5a0999ad7247279f196aa2))
- Plugin API 15: a guarded action may ask for its caller's email ([`7b59fa6e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7b59fa6ed7cdb16806ce824f453ecb2d6379893c))
- extensions, imports, desk on-call, branding, chat, performance (WK10) ([`623f59dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/623f59dca39ba1d0c7c1e1788fcc2d55b1e69633))
- Renumber the plugin API additions to 15 ([`2faaf3ec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2faaf3ecf8d02fe5eb237298d26b95306252d60e))
- never take a tenant's container for CrowdSec ([`87d3caeb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/87d3caebcd4d0532e6f25b370a1be3168f3c8ac3))
- CrowdSec CS5: notification templates, Shared Values hand-off, backup copies, PostgreSQL ([`fd07768c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fd07768c589d0185466d6f1f08459657e69bab6f))
- Guarded connection settings: typed name, step-up and approval ([`9dfe8186`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9dfe8186decbd6d35852a9193cf588545a7aad19))
- Plugin API 13: 32 rights and console ports per connection ([`3688a385`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3688a38529fe596e31fef8dcdbdee2ede31691e6))
- Network Paths: approved, bounded mesh ranges and stored plugin and traffic layers ([`e673c47c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e673c47c70e1fd013b80a0007487aeaf304a9ea2))
- Publish and mesh handlers are Core's alone; renumber them to plugin API 14 ([`2946c685`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2946c6858ce9444a3dcaa7a388e965c6864b3dc3))
- Expose docs, server test, checklist and narrow-screen fixes ([`1004ea99`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1004ea998088b09227a65f39f40892f55b6e0f3e))
- Keep administrator-only alerts out of Needs Attention and the overview ([`854a74a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/854a74a1082455f93741154f8501c46a4e4667bd))
- Behaviour detectors: fix the SA1b security review findings ([`3cd47388`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3cd4738825991641b0cea44ec3ff9ec9b942297b))
- Valkey phase 3 review: ordered marks, settings defaults, guard hardening ([`a81291f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a81291f4f7d2f10a37f6dfbb2125a3091163c607))
- WK9 security review fixes ([`ff5bb9af`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ff5bb9af49feb8d946a0024916995efba8a83149))
- Performance settings: never share the lifetimes map between callers ([`3381c080`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3381c0803b372a7a87b1a2a6e284f01f5c7ebe8f))
- Expose step, Service Map path overlay and Network Paths UI ([`cf893c76`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cf893c768508fa81755dc7cf47883de1c1c490cc))
- Where the branches meet: Change Calendar classes, Work approvals, shard durations ([`14b36b26`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/14b36b26fab7428e8ba1eeccad50a9001f53b227))
- Valkey phase 3: shared limits, repeated deliveries and log tail wakes ([`8425b44f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8425b44f59f2243d647edb97e75014b33d48d430))
- AI helpers on issues (WK9) ([`3b261c8a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3b261c8a340f2f46bc2a5e574c487288fa5d3911))
- Expose through the proxy and the Network Paths configured layer ([`5426d45e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5426d45e00bc3450f7cb53f3e8aa7ce69de2aab0))
- Behaviour Settings: show each detector's explanation under its checkbox ([`16d5724c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/16d5724ccb4f8fa65857116bf5267f0c78515ad4))
- Valkey phase 2 review: access changes end kept copies at their source ([`a6f0faeb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a6f0faeb5c2fddcc5a9b1eb665091e409d6940be))
- fix the WK8 security review of imports, issue panels and YAML ([`e8ef78e7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e8ef78e7cb39eca2108c848b2f93e4e555a2a8b2))
- Network Paths: one alert type per finding ([`ea94269b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ea94269b5d25de63c5b1ef9159abc582320728e1))
- WIP Valkey phase 3: shared limits and duplicate suppression ([`edcd8bf8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/edcd8bf8167cf560a9f222481097a407699278be))
- Performance card: mention kept results; search keyword ([`9b6d3018`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9b6d3018dadf9c2c22d59d641ec9679f69452637))
- Valkey phase 2: kept permissions, summary pages, search and catalogue ([`70b4ba51`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/70b4ba51e8fd2eafe5daee1ae81a416a1c13df2f))
- Fix the CS4 security review findings for CrowdSec management ([`c9a5d83a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c9a5d83afb46bd9f19e0b7bd33b0bc73f3c84183))
- Server tests for Network Paths and Proxmox monitoring routes; intents upsert on the tenant key ([`120bf12d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/120bf12d544a390bfb43aab70f2d40f7c487cec4))
- Network Paths and Proxmox monitoring: UI, docs and API text for the PX6 review ([`9450c700`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9450c70017edb8290b6e13c2e498508a4ffb3a03))
- Proxmox monitoring: keep facts on failed checks, never raise settings, node checks or costs, bounded fit and costs, egress for OVS, bonds, SDN and masquerade ([`be54d28e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/be54d28e222ddb372a141025b770e7dbf795c118))
- gofmt ([`97b258a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97b258a1d046d0a6f1b4c70dd1118a666adb96b2))
- fix the phase 1 security review findings ([`41b3cf33`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/41b3cf3382659b82cf7a2e380e8ece53afd2cf3a))
- Network Paths: classify by port, keep stale findings, expire and reopen acceptances, admin-only alerts without a Server ([`845aca34`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/845aca34978c053e3373d8e84d13e59cfbe511ce))
- Proxmox sign-in events skip only exact addresses, never trusted proxy ranges ([`f17d364f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f17d364f790322cf71d557a9a2fafd898799ae8b))
- renumber the import tables to migration 13 ([`49b55e56`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/49b55e56511a5762bca6b996c78161be49fd0e14))
- fix the WK7 security review ([`59463655`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/59463655bf22f6beb1330464d60eb19e8503b86d))
- generations, kept permissions and roll-up pages (work in progress) ([`119e22a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/119e22a1ce074b9b77f0bcfed6e368209b083bb4))
- Polish Network Paths labels and Proxmox storage allocation text ([`da25a656`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da25a65613194bb03803d9236435b5689df93e10))
- Performance layer on Valkey, phase 1: cached answers, batched writes, live state ([`2df0e6df`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2df0e6df9edfd3e9abdc6e3947a12d31a9fbe7c5))
- behaviour detectors (SA1b), not finished ([`9a2f7962`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9a2f79627efc5150de1062cdc3c3741859917d65))
- Name Work's Flow events as Flow-only, never notification events ([`70436c3d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/70436c3d691b518df790167dd15d6bc23634399e))
- import engine and source readers (WK8, in progress) ([`c102b156`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c102b1562bb3e3dba9c7dd799ae69adfeaa4134c))
- Manage CrowdSec's hub and configuration through reviewed plans (CS4) ([`896ae686`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/896ae68682b34b12e5b71a0e0b318ace5f5dcdfd))
- Document Proxmox monitoring, metrics, capacity and costs, and Network Paths ([`85b3b4bf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85b3b4bfbae5c16fa473e4e274250a4ac7f9f927))
- planning pages, teams, absences and goals (WK7) ([`12bbc526`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/12bbc526b4a1c438a1828c65ecf736a48a1ec2ba))
- Test Network Paths classification and findings, and Proxmox guest bridges ([`44f84a06`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/44f84a064f15f336026fa7cd7fb7e55f6e026a70))
- Register Proxmox Phase 6 routes and tables: monitoring, capacity, costs and Network Paths ([`4b651f2c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4b651f2cc1d0c173e06fa75416605549e8bde23a))
- Skip Core's own addresses and its proxies in Proxmox sign-in events ([`a663ccbb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a663ccbb0a609ffb58f4aa12f94a1b41d0bdec7d))
- Fix the PX5 security review findings in Proxmox administration ([`6f9407e4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f9407e4b36f92d3680eb08d535dad007798cc91))
- Fix the WK6 security review: SLA due sweep, article drafts, desk limits, customer replies ([`4d7340f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4d7340f64911aa9a3fac44058d3e9c42a604bae3))
- Keep an ending session followed until its end is recorded ([`d6a93552`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d6a935522c7155c35089ed017e4328ba4b20c401))
- Proxmox drills and verifications remove only the guest they restored ([`1aa6d424`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1aa6d4240d38ead046d3e59d696b01a32922cf15))
- Start Proxmox Phase 6: metrics, monitoring alerts, capacity, costs and Network Paths (work in progress) ([`49187f7c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/49187f7cbdd5906cc7e91073f40883e425acaa2e))
- Polish the Proxmox Administration wording ([`dc497696`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dc4976967cae07ef8a3e15389bb368ae62fda057))
- Wire Proxmox administration: notifications webhook, guest restore drills, sign-in events, Git copies and the API contract ([`4f88f30f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4f88f30f0f0c1fdfc06a8ffadc957011b3da25ae))
- Confine customer accounts to the portal, with a route walk test ([`8bda5f41`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8bda5f41814113c52d99f5183ee3732944f5d5cf))
- Fix the Proxmox infrastructure security review findings ([`c7a4c618`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c7a4c6189c71baa77f2363eeb7a9d0620cdbb239))
- Fix the WK5 security review: scoped intake, signed replays, email auth ([`f3a579f5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f3a579f53e1b2736fcd2fbcffe9c18bd1483509e))
- Format the Proxmox administration files ([`8b84533f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8b84533f56f645abb8461ad023b1ff80a1b3738d))
- Start the service desk: customer accounts and its schema ([`479abf7a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/479abf7adbcd6988ba11310eb8ca45f77d4fe372))
- Act as the caller when no person is chosen, and test WK5 in the browser ([`3ff3788c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3ff3788cea490d811ee6ab477e042c35f337e5fe))
- Manage the Proxmox firewall with a lockout guard and the agent's dead-man switch ([`29c1fa5e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/29c1fa5e9bd56cad98eef600c27bfab5d822b950))
- Fix the Proxmox Phase 3 security review findings ([`9b913a29`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9b913a295dcd2f5a8b6033aee1ec11b0e8d61606))
- Fix the WK4 security review findings ([`4d19b9de`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4d19b9de119f97f951e14e0644d2dab4429edcea))
- Send Work notices through personal notification preferences ([`a779e53c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a779e53c7fc02d801020cafe327bf1d010af3da6))
- Read the Proxmox VE firewall in Firewall Management ([`47ce4a0a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/47ce4a0a83f9a78e3d2c56032f84fa52006e0af8))
- Test Work filters and dashboards in the browser ([`7ef1c7ae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ef1c7ae12be010df78990500c22804def7081c5))
- Fix the backup server user check for storage definitions ([`2cba3742`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2cba374227e4f482a226ebf72d23805d5957af14))
- Keep Proxmox plans and skipped sources visible with help off ([`bdd65597`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bdd6559741c58fe4e3e3b0098a24611866a96c7b))
- Test Proxmox guest management against a simulated cluster ([`951cdcd7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/951cdcd73d57e1e6c73d6492b7992c4df9c3e231))
- Fix the WK3 review findings for Work boards and sprints ([`d4d52544`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d4d525444b3744b0e560b2b689e047ca59b8670f))
- Fix the PX2 security review findings in Proxmox provisioning ([`25dfb0d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/25dfb0d02f698142728ffda9ea20d233855affe0))
- Proxmox guest management, tasks, snapshots and console ([`b14bcdc9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b14bcdc902785391cc6eec3fded0332cf55813a9))
- Keep long provisioning notes from widening the page on phones ([`734dc65a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/734dc65a5cdd9f5a941c6b88d64d5d791dd92da4))
- Fix the WK2 review findings for Work workflows ([`0b8a9917`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0b8a991735209d3ba76da226a0b945a17b5082d8))
- Test and document Proxmox provisioning ([`84fc55a2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/84fc55a2c09f9356740e6cbb786778c83ee1dc64))
- Confirm and re-authenticate guest creation, adoption and template builds ([`8739bdd5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8739bdd597fe3ded972dfc7aa77160c918fe76b4))
- Register Proxmox provisioning routes, tables and reservations ([`864cb400`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/864cb4004d9ec5706dd7993e21b640ce81065f7d))

### Documentation, tests and tooling

- Place the offline hunt test's beacon within the last day ([`58faef88`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/58faef889d4e1385cca0471689b14eb1fab3bf76))
- Place the offline hunt test's beacon within the last day ([`3c4ef41d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3c4ef41daa98d7db120f0dfd5766c3e72265fd9f))
- Give TestWatchStep's timing cases room on a busy machine ([`5cf269f9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5cf269f91307d72f3b5ab358e57fe6a477e4264e))
- newline at the end of WK10's work_chat_test.go ([`6d8339f3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6d8339f30b4af418d8c7debe7508106585c7b866))
- Regenerate OpenAPI and the clients after PX7, CS5, WK10 and stage 8 plugins; shard duration for TestWorkChatConnector ([`d52c8eb1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d52c8eb1c5c7295a301523692262c450f781579b))
- the first verification restores into the drill range ([`7b55b5d5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7b55b5d52625eed2e8d0b8186ebc4e5a5fcb66b5))
- Format the API 15 tests ([`324300b0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/324300b097eea084cf6563e1670279a5970733c1))
- Plugin approvals agree with the approvals hardening ([`ea54abd6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ea54abd6b7d90f33a6b45274cce7d5c9e74af1a7))
- Plugin approvals: one per guarded node, any approver; docs and checklist ([`f83b01a0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f83b01a0ff0d6fad083eae64727f13b415a55fd4))
- Shard durations for Work WK9's AI helper tests ([`ac35c3f3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ac35c3f35ee85249ed932d3fa619209c07ed2c63))
- Regenerate the TypeScript client after the Work WK9, Valkey VK3 and SA1b merges ([`4c6fe6b2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c6fe6b275c0118d202309f5dd1f2844cc30fa59))
- Regenerate OpenAPI and the TypeScript client; TENANCY.md counts ([`1aa734e2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1aa734e2d31e095a32712526b2011e614a3ce182))
- Wait for the jobs dispatcher before TestProbes reads readiness ([`18b769e9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/18b769e95e2d1f3863b394eadf99324ee740a24b))
- Retry the Core restart hand-over case when the task ends first ([`4a96f293`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4a96f29350b17034df6cf0d19e84b438e8a68a02))
- Network Paths server test: allow a longer fixture setup on a busy database ([`8afc7b20`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8afc7b2028a3f0c6009706925edd85964f313a1d))
- Network Paths: document the per-service page ([`b2fefebe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2fefebe04c7087e097e038708667007edf2a2eb))
- Say who may list Work Automation in the Flow route table ([`f0f68f81`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f0f68f8182de222984b4349c4f316d6722905826))
- Count Work's five built-in Flow templates in the gallery test ([`25b61d92`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/25b61d920051962f812f9722ac9c7343f68cdd92))
- Wait for a required recording's session to be ended before reading why ([`9fe8208d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9fe8208d16fad5bf1a74c02746fdb64a2b88f13a))
- Shard durations: estimates for the Proxmox PX2 to PX4 and IC5 server tests ([`267b6f02`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/267b6f02af25fb7f4bc49fb14c7ea9788a23be36))
- Regenerate the TypeScript client; final newlines for two test files ([`f8d1f47d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f8d1f47d763092529e057427e5331f26485dfab7))
- Give the secret again in the Proxmox VE tests that move a cluster ([`9d6bf5eb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9d6bf5eb73debda0949dfcbfc76b2e00fc9b6dad))

## 1.38.0 — 2026-12-19

### Features

- Add the Work module: projects, issues, custom fields and screens ([`b571bae6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b571bae6620e7967c1d6f4f67e90b705d5a2b71a))
- Add the AI5 browser test; evaluation results follow a running run ([`d650f111`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d650f1115f23096d5e76e27533a84af81120982f))
- Add AI5 docs, API spec, clients and checklist ([`649adb13`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/649adb137cd9dbe10d1ef5af3086cdeecf442183))
- Add the AI Local Models page, evaluations UI and helper buttons (AI5) ([`acb06f2b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/acb06f2b892198e89b100ca706533789c9d2822c))
- Add local model servers and assistant evaluations (AI5) ([`c219a9dd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c219a9dd9e8a06512a800a2e3facdd68de8c31fd))
- Add DNS and route cutover and failback plans to Recovery ([`8876dd07`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8876dd07cc781c73aaa8e655834340dfa1449b33))
- Add the Recovery Drills page, Start Drill and drill notifications ([`230ed588`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/230ed588d2ab39f8c3c74783c4de743f8697c26c))
- Add the Infrastructure as Code area to the web app ([`4809bea1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4809bea1cd1fbf4289c6daaf46af8444960f26ba))
- Add recovery drills on isolated targets with measured RTO and RPO ([`cf540d17`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cf540d17eee3672602cc5ff810570097580a6a4b))
- Add the infrastructure-as-code plan runner module ([`5595722c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5595722c3ed0797a8da2efb50eca0b6c096d5edb))
- Add the Recovery Runs page and Start Run ([`2239cd32`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2239cd3209f278c42eb9b9d2231be843e131881f))
- Add the AI Assistant page and the floating assistant button ([`dd24e6ac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dd24e6ac92eb168c70a4a35204bd55d7717e9a97))
- Add the built-in AI assistant's server side ([`20953963`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20953963a3ac019dcb25a61169785bcf718fa036))
- Add Recovery Plans page and docs (RO2) ([`2a7fd9ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2a7fd9ed76841f9d145273fa1b1372a31f15720d))
- Add recovery plan builder to Core (RO2) ([`8a1c1508`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8a1c15086f1dd49fdc57af98e56050b1a545469b))
- Add recovery objectives, coverage and readiness (RO1) ([`58609fe9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/58609fe99f3b4ee089ac3a85665e90ac5bee4496))
- Add the Docs workspace pages: spaces, page tree, editor and history ([`bd9d7de1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bd9d7de15125f3c9b314f6c77d1e3848084cb30c))
- Add the Remote Connections page ([`24953253`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/24953253c9d77798613417b453941e9afcb40425))
- Add the Remote Access connection catalogue and launcher ([`472d4d97`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/472d4d976a440c569a9d88b904d3efe8109423b0))
- Add agent jumps and SSH logins over a given connection ([`3d3fef76`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d3fef76015a133edcb61e109cc74643efaa8c6f))
- Add the Docs workspace module: spaces, pages, versions and rights ([`6f6407a6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f6407a6b83fb584fd446a6c79aee486cb16b4a6))

### Fixes and improvements

- Give the release image's web build a 4 GB heap ([`54cf08f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54cf08f632f994476696cee2f64c15ad8a4fd89f))
- Let an agent's trust problem reports end before the next test client ([`cbefb0b0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cbefb0b0959df76a8122039c24c20af601adc8bb))
- Keep an ending session followed until its end is recorded ([`334732bc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/334732bc7fca75d60048744e2a0a1b68238a9848))
- End a rotated session on sign-out ([`8babdc0c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8babdc0cba2b952e396948663e5660f27b7377b2))
- Harden approvals: a person approves, with their own role ([`90ae9ead`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90ae9eadf8305d4e1319af8bebc183c506409fea))
- Answer a command for an ended terminal as ended, not as another person's ([`068efe04`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/068efe04a255c91b580f4ae5086a2d766ed4da59))
- Docs and contract: IC5 security review fixes ([`0da2f9e9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0da2f9e93d5640f2b06368e248cb80b456add514))
- flag autoscale plans that go the wrong way and require typed confirmation ([`d86dd274`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d86dd274aa3c75a7c66685622edddcd7c349c463))
- IaC pools count only indexed, labelled servers and enforce scale-in rights ([`35b1650d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/35b1650dd22d89cc9e5016c19dcbf73d4a192669))
- fix IC5 security review findings in the IaC and inventory modules ([`517e2df9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/517e2df996578183db41d823206970afe4f2143f))
- IaC web: Resources page, README, Cloud badge and IaC pools ([`2a9c6a67`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2a9c6a670f73852c2a238c6eb104a3b09b95c656))
- MCP read tools, CLI resources and unmanaged, API contract ([`1faa106e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1faa106ea64484adaed92c006a87e94d4e5575a4))
- Managed By IaC servers and pools that scale through IaC ([`120a82ce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/120a82cef1ced590466cab306b77ef0d3dd7bc50))
- index managed resources, tags, autoscale plans, metrics and README ([`de3302c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de3302c03db2ba3fb3c8cbf7c9275b53cde0880d))
- the wiki catalog spec after the IaC pages joined it ([`66a6f2ff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/66a6f2ff31593fafa30120421edb52566e3307f8))
- Where PBS meets AI: the page joins the AI permission tree, and server changes are for people ([`a9c8b600`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a9c8b60026c2e9d6e259ebfc63ac9018b641ad42))
- harden policy evaluation, plan JSON and drift after IC4 review ([`b6b7300c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b6b7300c1b8f35073401cfe7819f9938c7bdd8a4))
- Where RA5 and DW6 meet: the malware scanner helpers; regenerate clients ([`2dac5831`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2dac5831020991123f913cf00dbbbb370d61c3da))
- Fix the Proxmox Backup Server security review findings ([`121dad26`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/121dad26768dba26215f02346b4d2af119311ba0))
- Fix the WK1 security review findings in Work ([`d5547d70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d5547d702496032c3c7f58efc04737f1f1289397))
- drift and policy pages, cost estimates on runs, and docs ([`598ff316`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/598ff316c9dead59a5319102fe77eea51398dfd7))
- Recovery RO6 review: drills-only reports, keyed run seals, no values for AI ([`975f50db`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/975f50db7900f4d36251b452427308b84ac23c10))
- API, CLI and clients for drift, policies and waivers ([`4c009946`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c0099469503949641d02fd11616d48232de26c5))
- drift reports, Rego policies with waivers, and cost estimates ([`16a120f9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/16a120f9b9da8286a88d4d2a404e3e0501c70851))
- Wire the Work area into Core, the CLI and the web app ([`458bbf2f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/458bbf2fd2e73ab89f42d2251e7029766fda0db7))
- Answer the PBS plugin's call route with the built-in operations ([`b30dfc22`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b30dfc2234d2accbe1ad55d93832d7ca45f4878e))
- Build Proxmox Backup Server into the Proxmox area ([`22b12cba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/22b12cba2c4bce4f467f9f33cce73205e00cfcb6))
- Document and expose the AI5 review fixes ([`78133676`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/78133676a5abfdfb7a1ce660b24864cdf9689a72))
- Fix the AI5 security review's findings in AI Local Models and evaluations ([`d348995b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d348995b6d3ed6f68120fe2336a1d0535dd8b443))
- Classify the AI4 and AI5 tables for tenancy ([`183c84d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/183c84d950a50a7961afa08aa505c278c2c5d789))
- allow the flow trigger in the run table ([`525df491`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/525df491353c4eab3ed14362b3d52ba065ed7e3f))
- Recovery Reports page and plan documentation links ([`37aeb4d4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/37aeb4d44ad5c17e30010a14b99807a16fa37a96))
- fix the IC3 security review of Ansible runs ([`821e382d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/821e382d00d85f0b08f3578694539c4b73d610e9))
- Recovery reports in the API contract, rights and Compliance evidence rules ([`9f378946`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9f378946402827414a25167f47623f2396796fe5))
- Remote Access RA5 review: web name rules and docs ([`f433c464`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f433c464a6fbeffbccb35e23bbe6ae5929a676de))
- Remote Access RA5 review: freezes everywhere, forwards, file transfers ([`5889fad3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5889fad3e8826aed5993c810caffc9fdc0be1694))
- Remote Access RA5 review: command policy on echoed lines, typing rights ([`02ed0a87`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/02ed0a87cf259157df6334abcbdd085f9d51380d))
- Docs DW6: fixes for the security review ([`52005136`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/52005136bb522fae5863b2096c4ec700e400a124))
- Keep the tenancy rollback from dropping a module's own tenant keys ([`8714e830`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8714e830d54057ce637b15914aee3cb60a0fcd6a))
- Recovery quarterly reports, run record seals, CLI and MCP read tools ([`d3786640`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d3786640f94bb5f8f786e0a9b27b2759345c933c))
- Classify infrastructure-as-code runs for the change calendar ([`e3bdc58e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e3bdc58eec9154fe298054ddd8acd4886042cbff))
- an apply whose runner's Server drops ends as Outcome Unknown ([`28eb98df`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28eb98df5abe7b525bde6a66b76f7b8e3ba570f3))
- Time the Docs reader's growth, not a fixed budget ([`109ba3a6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/109ba3a6d47d4faaaa36c82d6b92c1b6efb4fa62))
- AI4: register ai_knowledge_searches as tenant-owned ([`12a12781`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/12a127818c6eb6b97368813807a4eb44d1e13006))
- Recovery cutovers tell the truth and keep a revert possible ([`163a1ed3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/163a1ed31fdb4ebe06846081048b0fa8aa294584))
- Docs DW6: comments, mentions, watching, page health and owner digest ([`2834a339`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2834a339f8ee6a644b265ca74da980b9435dbcef))
- Remote Access RA5 files, forwards, shared typing and policy controls ([`16cb8ffb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/16cb8ffb0783751d2fdf0ec9da9076d3a47a2a9a))
- IaC IC3: Ansible and schedules in the web app, docs and API clients ([`067490e7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/067490e7499beed87d8a7d4263f68e81d12c6931))
- Where AI4, DW5, RA4 and IC2 meet: new changing routes are for people ([`bbeff15e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bbeff15ea82319547ef7d97655032a7fb00641f0))
- Recovery never repeats agent work whose outcome is unknown ([`f1e54ed1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f1e54ed1e9f52a24760cb214fc90c1b60e39e520))
- IaC IC3: Ansible tests, CLI limit and tags, API fields ([`d8294a7e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d8294a7eda767d8e9471a0c762c375731ff24de0))
- Docs public sites: fixes from the DW5 security review ([`60424281`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/604242815f9f0e5ee7864cdb54e8270373af2a4f))
- Cutover steps only where plugins run; AI never reverts or fails back ([`d5ae79b2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d5ae79b203c66f9330054364945369675003c8f4))
- IaC IC2 review: docs, state token lifetime in the UI, API ([`37954bb1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/37954bb135e413d0e3bd64ce9b9194cc4bf243a1))
- IaC IC2: fixes from the security review ([`649ced4f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/649ced4f83dbd49b529cea4630b61dc85ee3a4dc))
- Remote Access RA5: API spec, clients, wmi remote CLI and MCP tools ([`7cb1122d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7cb1122dac48f0d21fb37ceb76af5e2611d20b63))
- AI4 review 2: digests, item IDs, Knowledge store, Observe logs, search bounds ([`8dd96274`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8dd96274b81e97e559e92eff75d21247950d251d))
- Remote Access RA5: files, port forwards, shared typing, command policy, freezes ([`f52c3041`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f52c30419301084efea61dde8df2c298c90c3098))
- Browser test for cutover and failback ([`b7275265`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b7275265c9e2a77253e031ad4c2d4ac27ff26cc7))
- Remote Access RA4 review: docs, contract and checklist ([`404e88dd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/404e88dd2d65c6b66f1df85f3e8ef08d439d374e))
- Remote Access RA4 review: browser client limits and settings ([`fb3ec06d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fb3ec06d2e7af18f28a395dce064746119ab3583))
- Remote Access RA4 review: gateway, relay and RDP security ([`7db699db`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7db699db2bce37022dd566e4d7d4015c99623737))
- Remote Access RA4 review: guac filter, recording and stream fixes ([`59377c7b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/59377c7bafc76dc5278979b5db6eab84223e5386))
- Try backups again when their server drops mid-run ([`51747d0e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/51747d0e1babdb397d71eac7490e34b44b3238fc))
- Docs DW5: public sites ([`51783088`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/517830880f8fb9870750f6934fef1d469d7df15a))
- Cutover and failback in the web app, docs and API contract ([`700cc957`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/700cc95716673e5f569e70c9a5caf567b2636d8e))
- shared reader, incident error logs and metrics, docs helpers ([`781a2f6a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/781a2f6a785ac407549aafc112d67c4d46a7c1cb))
- shared reader, incident error logs and metrics, docs helpers ([`7cfa2f38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7cfa2f38560564afbf2aef97a0cc8a6a1198b298))
- AI4 gaps: get_run decided per run; Observe log queries bounded for AI ([`893d17ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/893d17ada3b071216ff4fa78e81818e266c6c744))
- Wire cutover providers into Core and test cutovers and failbacks ([`4d7067bd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4d7067bd1827586b6185de41c45ff81d29cea4b5))
- Docs DW4: security review fixes ([`825c41d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/825c41d0fb029eed7f11ed2baa48e2d376dc433c))
- Set Docs search vectors in Core so snapshots take the schema again ([`34f78f28`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/34f78f28836db8a495b2fa56e048ad9a28d8c0e0))
- Fix the RO4 review findings for recovery drills ([`006aa0c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/006aa0c9a0405290281eeb01b2849476868386ab))
- Recovery schema without functions, triggers or identity columns ([`114444f2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/114444f214867abfbee280ea83befe846a58f924))
- IaC IC3: Ansible runs, schedules and flow nodes (Go side) ([`a592c8ca`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a592c8ca3730463ae41d9af81e88a051ac5d254e))
- Sweep stale restore tests and check free space before restoring ([`f53b2012`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f53b20121868ae9d581abebc6aa8954a2543426c))
- AI4: Error Help and helpers on their pages, search by meaning, checklist ([`4aa812bb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4aa812bbb5037ad965256388231bac00271d5da2))
- never reap a tenant's container as a run's ([`214ae4a2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/214ae4a242490428e91b1d24a365489fd20ff60f))
- Remote Access RA4: browser test for graphical sessions ([`307bfafb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/307bfafba49e165ffc3662602603c6ee1835f3d9))
- Docs DW5 (in progress): public sites backend ([`3cd0a1cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3cd0a1cf921af5d2dfa2d9f087852fbf32f75408))
- Never follow links when removing restored trees ([`ef8b5066`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ef8b5066498d45d82e461f5dbeacd03139313626))
- Where IC1 meets the others: reaper ignores tenant containers; full edition leads IaC ([`ca774654`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ca77465447b1167e0a1ddaeb99f00f1b019eb89e))
- IaC IC2: gofmt ([`c5cebea1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c5cebea1ef1c4049ff82611e5fcd6ec08f214127))
- never reap a tenant's container as a run's ([`830e4bfd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/830e4bfd6c8f167afaefbe7e6c87390badc15f6e))
- Never follow links when removing restored trees ([`b1d54e70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b1d54e70ed9765701be7f1d1107f0467479cc761))
- Refuse snapshots of a schema with policies Core would not put back ([`ca8b1f1c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ca8b1f1c85d389222eb08f4e1f802df78f752fad))
- Remote Access RA4: docs, contract and checklist ([`2df9bf39`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2df9bf39aac05751c0efbec117289afe9a9c684a))
- IaC IC2: web pages for applies, approval policy and built-in state ([`e7168d0c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e7168d0c5c22b773bba914c2c5bf405181de2cce))
- Docs DW4: Wiki.js imports, Git sync and exports ([`a14e241c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a14e241c38e0ecf6d80c274aeae5490c4e9c39c2))
- AI4 security review: decide logs by what is read, bind shares, scan error text ([`edb4b8ef`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/edb4b8efb36752e97b2d8e3186b86c0ec9a22ce2))
- IaC IC2: docs, checklist, tenancy counts and regenerated clients ([`a883d70a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a883d70aad2171bdab847b804fecbb60c1a6a6a4))
- IaC IC2: apply integration test and reap parameter type ([`d31bd1b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d31bd1b6accb5de8c9f0778fe80b3b62938fb3b7))
- Remote Access RA4: desktops in the browser ([`50c5c071`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/50c5c071ba2ab49efcbcac87389e907a04e70ccf))
- AI clients cannot start IaC plans, answer access requests or break glass ([`3589facb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3589facb11cfba54fb67c7b074cdf94cee2a08bd))
- Never follow links when removing restored trees ([`6a9bfde4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6a9bfde423262330f160e9aa7a0bcc5042b88aa1))
- AI4: helpers, Knowledge store and ops digests (server and web, first pass) ([`a3d9c31e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a3d9c31efd82040320ffe01ac7c3bc73d0d7b1b0))
- AI where AI3, Docs DW3 and Recovery RO3 meet ([`3c5a4283`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3c5a42836c792fef2c5f575f40e1b823a209b0c1))
- Remote Access RA4: graphical sessions through guacd ([`a7f69520`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a7f69520fc0de2f325cc3a21d148cdfb656e77b4))
- Set Docs search vectors in Core so snapshots take the schema again ([`d627b27f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d627b27f7f0f335725a444d6783cc3b15519df15))
- IaC IC2: applies of approved plans, built-in state, MR comments ([`72a3dac7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/72a3dac7d54c7343c6ee4d52542b5ebba019cd0c))
- Review and approve merge request commits in the IaC pages ([`6a260a15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6a260a157f119821ff7f3d0a2fb511fa793ad97a))
- Describe the IaC review, approval and network routes in the API and CLI ([`4a5c2173`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4a5c2173a4b816c2e517bdb3a2e456c099d3a03d))
- Harden infrastructure as code plans after review ([`c74c448e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c74c448e144912c86ce680e97ea46c0cf39208c1))
- Read logs for AI by container id, named by the container ([`49590234`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/495902345e8a93324db7d6aae3cc7eaa18ba80f5))
- Tighten the agent hand-over after its re-review ([`ee134a6c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ee134a6c0433b01d0a7e741a5022839db8b4052a))
- Remote Access: review fixes in the pages, docs and API contract ([`b816c23b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b816c23bbd9625c9f5e5029a82701de4e007cfd6))
- Remote Access: fixes from the RA3 security review ([`634b488c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/634b488c2abca06a9848f8fe010b393c9bac6f6b))
- Fail closed when groups cannot be read; bound each live check ([`af46eb0a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/af46eb0a911aaf0bb171362199cbea801aa79c68))
- Help With AI on failed runs, Explain With AI on container logs ([`4ee5bf8d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4ee5bf8d6837cdef0d5012b9e5ad3f3496a0c7a9))
- Describe Error Help and logs for AI in the API ([`09501543`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0950154399dd02cfb7b954c5ba237e4878d1bdee))
- Error Help and logs for AI behind their own policy switches ([`a89cf875`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a89cf8755f0f617d5c0f2464134547e166349331))
- Offer agent work again only when it certainly did not run ([`2e791ba9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e791ba922ff91c89a97df7bc6c134c28a69228e))
- Keep recovery runs and drills out of reach of AI clients and the assistant ([`355181f3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/355181f30bff604f6cd5f341ac32fe93f8f83606))
- Run approved assistant requests without the Connect AI Clients right ([`b7022f9f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b7022f9f2345f3f849b97274a406aa394c2306a5))
- Test the drills pages in a browser ([`26b0cb19`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/26b0cb19a43170214e095cdd7aac0d4d489647f2))
- Docs DW3: fix the security review's findings ([`998765ab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/998765ab901afe2f8d77143f8a7a7e4ec6c447bd))
- Test plan runs end to end and keep references from untrusted plans ([`acf6ccd1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/acf6ccd169a19dd5b2e65c24c51bba42fd172f68))
- Describe the recovery drill routes ([`88441e64`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/88441e645c33735713b40be5de3113a7e5cba6f2))
- Wire infrastructure as code into Core, the API and the CLI ([`6e59274f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6e59274f53bc05b2c3079d223aae9a950dea3c53))
- Reset the assistant on sign-out and show outside links safely ([`06a695f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/06a695f6e4e3bb1fc5a01dc337f29a52e215a3f9))
- Describe the assistant's new limits and settings in the API ([`aeeb9c74`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aeeb9c747173bafd696de6e85213865589df352b))
- Bound assistant replies on the server: session, heartbeat, caps and budgets ([`047d7448`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/047d7448edffe7d8c9b719a715d54287b5ce50cd))
- Never leave agent work waiting on a lost hand-over or lease ([`37f0a5ee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/37f0a5ee6cfb8546d674e828bc1d6a27ef553cf5))
- Remote Access RA3: browser test for access policies and requests ([`6d1ad28f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6d1ad28f7ada9bba25301f4b8cb3867c114a04b4))
- Remote Access RA3: Access Requests, Access Policies and Access Reviews pages ([`bffbe963`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bffbe963c5e37716073ee8728c034ed607263945))
- Remote Access RA3: access policies, requests, break-glass and reviews ([`7ec86ea7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ec86ea75e4f6cc794def53f37443d1b289d6938))
- Show run mode, skipped steps, chosen backups and stale data in the run view ([`fb75c4a3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fb75c4a3c56c6e645fcdefbe1b647b2291608c47))
- Describe the hardened recovery run routes ([`0e50b00a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e50b00a9b7845653587e3e16431494346be444c))
- Wire recovery run hardening into Core's executors ([`ba266440`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ba2664402f6a4c5ef1db7e33aded217f8852fad8))
- Harden recovery runs: gates, fixed snapshots, honest stops and signed versions ([`005e7e0c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/005e7e0cabacd6ed0e6dda83262461e95c9eedf8))
- Let the person an execution was queued for stop it ([`3f0c453e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f0c453ec8d90b7ad78ac1cec3cd4477340f22bf))
- AI clients never open interactive sessions ([`d3ccbc9b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d3ccbc9b897a56a772e472e77e4a007fbeca0bed))
- Mask secrets field by field and keep placeholders out of links ([`ab4b71f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab4b71f6339e3d70a2a5ef188c1b7d4d0bb57008))
- Docs DW3: live blocks, linked assets, Runbooks from pages, templates ([`d4f5ec1f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d4f5ec1f06b0e4dd200cc066b07ce6d2d26223c2))
- Show other Cores' sessions and open states plainly ([`ab77a419`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab77a419a2febbc073e21b635163dab2ea86c61d))
- Keep the assistant's model and focus across pages ([`425a4e68`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/425a4e68356374105d939d7b6bd96913fd1cd272))
- Docs Spaces and Remote Access read tools on their own nodes ([`7e548046`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7e548046446fe99ce59a2268d27c3b55b73da5e8))
- Format Go files touched by session recording ([`2122c95c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2122c95c758fac041604a874f6985396d87a53af))
- Fix session recording review findings ([`4d5d6885`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4d5d6885b7235762e19d62dec29f4fdaa9bf33d2))
- Describe recovery run routes in the API catalog ([`47e34421`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/47e344218284ab03e77aa3a80fdfb0ed21c55756))
- Run published recovery plans as durable runs ([`958567eb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/958567ebe22a3bd2065564154dc1bde24d3b20d5))
- Expose restore plans and runbook item starts for reuse ([`9568bee0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9568bee033d8e4e98be8e273cf82758097862a99))
- Describe the assistant API and test it against a fake model ([`8d63ee64`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d63ee642af261f57b21ce088f5c56e426e23179))
- Docs DW2: fix the security review findings ([`8fe0ce3f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8fe0ce3f3892f63b632c3ef9ce71552818618b6d))
- AI2 review: approval box, client admin, Other Areas and paused notices ([`0dccbf70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0dccbf70d2486d263ed0134645a34748c296bca5))
- AI2 review: approvals show what runs, clients stay in their lane ([`b0eaf552`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b0eaf5526586c2482f21b365359ada4a942b1e22))
- Fix a data race in the agent's task lease renewal ([`2c1fa5b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2c1fa5b643e5a9ca18ba6ecda51dbb64814dec6e))
- Record and replay Remote Access sessions (RA2) ([`00c0d9d1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/00c0d9d1c5bba469ea46445d433dc7b8b47c3ffd))
- Docs DW2: Docs Search page, page properties, aliases, links and files in the web app ([`8d6ab223`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d6ab223d5e0f94a07f0b747dc722a48f694ab40))
- Docs DW2: API catalog entries and regenerated clients ([`24978f93`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/24978f936876d8c1e0750f3012dafea958fea808))
- Docs DW2: search, attachments, links and page properties in Core ([`ca4209a6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ca4209a67705094cbe9e6ca368e37de8506294d4))
- Show waiting plan versions, values and paging in Recovery Plans ([`2058aaec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2058aaec1a2724cee3e58e957f9e619dc889c557))
- Harden recovery plan publishing and visibility ([`323bd13c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/323bd13ced6c7fed8c226a83c39e3cb6caa34006))
- Release the automation lock before closing, and wait for it when manual ([`e4696874`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e4696874b1922c2b75cfcedc719073a21437fe43))
- AI2: tests for AI clients, and fixes they found ([`aed38f43`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aed38f43565ea63bccd08055b88edeff84c31899))
- AI2: Connect a Client, AI Tools and Access and connected clients ([`647e1b4f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/647e1b4ff5fae3fc15fbf97d2ec04255da39b62a))
- AI2: harden OAuth, approvals and audit for AI clients ([`f7653a2e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f7653a2ec015727e4641708b4c456ff1341437de))
- Lay out the points lost total on phones ([`e86f2e8b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e86f2e8b8953f9605c17fe209a54d25a2e1a01cd))
- Tick GitOps automation by hand in its test ([`53dd8c73`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/53dd8c73ab192c95694740e86524a2e60b0ec71b))
- Give a woken async agent the full idle time from its first poll ([`70b4b614`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/70b4b614de976f1c6aa513f8ec7934f9067aca02))
- AI2: MCP for the whole product, AI keys and OAuth ([`b273e741`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b273e74126fda7f211c48316df876d990e9f55e9))
- Let async agent tests check in every second ([`5c6366b3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5c6366b344aa147b896a0c0715dd95a4b5374bb6))
- Keep async agents awake while Core has work for them ([`5f6e1494`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f6e14944438f88d8b1fa5c0498510f1a44157e5))
- Update Go to 1.26.12 and the vulnerable modules ([`5d99fa3e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5d99fa3ee19c989209507df7d640a9ff687f4d5f))
- Ask before an outside link opens a connection ([`d9cd8e2f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d9cd8e2f5280bab72f2a025d7fe6cc555985d713))
- Offer restore choices for pages whose parent is in the trash ([`809b8b89`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/809b8b89cb23f4db30826f14f745d0712b6921d2))
- Merge a restored draft with saves made since it began ([`0fbdaf12`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0fbdaf1212a7d3f314d7e52fa38b4f9cbbc3dee2))
- Keep untouched blocks exact in Visual mode and edit others only ([`8bc4d95d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8bc4d95dee83786d9624624c0c662f101488ae63))
- Find connections through group and parent-folder grants ([`b8384149`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b838414903126a341a258f8ff7b4ab492894cb84))
- Scope Remote Access keys and names to the tenant ([`191fa973`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/191fa9734f386af334604e5b3cc18a3f487de66b))
- End launched sessions when their connection or Credential changes ([`abb0569e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/abb0569ef726722e9e958ab01fe8a668454fcdf4))
- Hide Credentials from others and count search totals honestly ([`a451c4e9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a451c4e9602a026c83f152f7eb53dc51b6b8b16c))
- Audit every launch refusal and hide jump errors from others ([`6301b81c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6301b81cd7d4ff8f794cb23857093d5d0eaacca9))
- Read Markdown emphasis, links and nesting in linear time ([`b990c51f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b990c51ff079aba81398adec48c6be55e78749a0))
- Harden Docs rights, tree changes, search and images after review ([`0d4aad38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0d4aad38db8bddea9330d37bcf3849f50024a6f0))
- Keep jump terminals to their owner and real administrators ([`c4ce4d3b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c4ce4d3bd00c7bc698dfa6de667b514f72798795))
- Hide Automation items in restricted folders from the Inventory ([`f5367651`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f53676519d3553a2c945f26624bdcd5f60a283eb))
- Keep jumps off the server's own and public addresses ([`aca85293`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aca85293448c1499ebc9f7bdb62d402508634087))
- browser test for the AI workspace ([`e8c28a90`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e8c28a907213d4550bf64659a5932e51edbe874b))
- kill switch banner, overrides and the review fixes in the UI ([`88831e35`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/88831e35e3e97f354f0506d1e38d5f2c77862515))
- close the security review findings in Core ([`e859c35d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e859c35dae738fa10685ec74e6293114a195e02c))
- Offer jumps in Change Agent Options and the installer ([`c16dbb3a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c16dbb3a92bb72c3fd235795da9fb749c58633a5))
- Fit Remote Connections to narrow screens and test it in a browser ([`0281b074`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0281b0741019497a1ea05e24d1ee8ad1bc44d8bd))
- Refuse to run remediation plans with outdated kernel steps ([`7e09b013`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7e09b013e658b4874dfadf6b34491ab4593c718d))
- Tidy up vulnerability remediation leftovers ([`d14d6985`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d14d698576041af263e6a05973850eef1771d244))
- Keep Assessments and plugin Events tables inside a phone screen ([`1a79023e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1a79023e1331ed4280a0c11a44f2e0d5d293c064))
- Make help work inside dialogs, menus and pop-up panels ([`f9531633`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f95316337ad8f7b1913b6d11cbe485f6c2816527))
- Document Remote Access ([`690d4427`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/690d44273832412395ea96cf5d4f0e0fc4340d3a))
- Fix the races behind the flaky search and agent tests ([`5ebc1495`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5ebc1495a4d0fac54b085428566c0917396041e0))
- Wire the Docs module into Core and the API catalog ([`26d3c082`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/26d3c082542464c82a4118651a1919723786a2a5))
- AI workspace: layout fixes from screenshots ([`882a876c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/882a876cd6ead5758e4e8bbc02339918da1449e2))
- AI workspace: web pages and guide ([`3e524b13`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3e524b1391ca5123f2782d916a28d42c18c190e4))
- AI workspace: policy, kill switch, keys, Flow gate and permission engine ([`b6490fc9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b6490fc9b29a8e78608d85b0f5644b5088d3cf44))

### Documentation, tests and tooling

- Wait for a required recording's session to be ended before reading why ([`4f92d57f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4f92d57ff5fb2c74e35e609b94c3f02566f1b327))
- Give the secret again in the Proxmox VE tests that move a cluster ([`3ba8178a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3ba8178ae05a8ea288c384cbf9edf598de5b1bf0))
- IaC docs: resources, Cloud pools, metrics, AI clients and checklist ([`f4929462`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f4929462b57083df057048f28ee4ebf9817ee8f1))
- Give the Remote Access fixture test a saved PNG ([`098d2e14`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/098d2e149ac65af82db0db73af8d7796d1864b35))
- Shard durations: an estimate for the IC4 policy server test ([`520410b9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/520410b9e104fad4b560d75375e344bfb64b172b))
- apply test expects the plan's separate show container ([`ddee0b7e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ddee0b7e3ab4c991f269d164d7599d65267575d8))
- Shard durations: estimates for the AI5, RA5, IC3 and PBS server tests ([`8d024f35`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d024f359c5e9ca987c8364c76d33bced5bc0a02))
- Give the deploy drift test time for Core's start under -race ([`ef4a4a95`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ef4a4a957c4d7107b349af49d6b2a6a108a011c3))
- Keep the deploy drift test's Core from checking on its own schedule ([`3d00379e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d00379eb65832ec25432542ac2598437dc69cd8))
- Mark the browser test's fake Ollama answer done ([`830284e7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/830284e71ed3863e36ec8eb660d345b764147094))
- Recovery quarterly report, CLI and evidence in the docs and checklist ([`cf587544`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cf5875440b80ce62ea4eec6708bdb80b2587b757))
- Keep the queue test's Core from queueing its own scans ([`b843461f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b843461fd4eb19618a58a46347ab328460ed0f3d))
- stream import archives from stored chunks (WMI-2463) ([`5140d5af`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5140d5af453d95f1670db1c560a395748adcd2be))
- MCP guard test: RO5's revert, failback and recovery settings routes ([`7618987b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7618987b8663698250f7080d32a00c1eb79de039))
- Server tests: AI4's rawCall becomes ai4RawCall ([`220c463e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/220c463eece83fc552848bb148d7ea8b6e159901))
- Remote Access RA5 guides and checklist ([`c9880cc9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c9880cc96fc8ff1488753c34e2394ed5c67ce4e5))
- Shard durations: estimates for the AI4, RA4 and IC2 server tests ([`50bec06b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/50bec06bef3e1a106587c7e0c123982a8438fbf0))
- Shard durations: an estimate for the Recovery safety-backup server test ([`f939b518`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f939b5185b95d2eae24539cff40a4dd5f0758521))
- Remote Access RA5: server test for port forwards, policies and lists ([`a85520a8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a85520a8083f7977dd6509564b5e8da986a77553))
- IaC IC2 review: gofmt ([`c463df8d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c463df8d8aff9dd68cb0025de26dcb6d314719dc))
- Stop backup tests hanging when the agent is stopped twice ([`721f26ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/721f26ed8b257ef3fb300070a5f9aee8d54e0ce7))
- Record recovery cutover and failback in the feature checklist ([`41329823`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/41329823226abaa2abddef3f5d96a94d826a2dc3))
- Labels test: one entry for the IaC reaper ([`e45b308e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e45b308e6daa65c8f679ba260330f5794643b981))
- AI4: browser test for helpers, digests and search by meaning ([`bc6d51ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc6d51ad35202000ac583d51d1f7809800f7e849))
- Stop the recording review test racing on its own connection variable ([`c6caa7ec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c6caa7ec5d78e98558851246979200e138bb4535))
- Expect the Remote Access recordings loop in the full edition ([`02596dbc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/02596dbcc086a5de6c26ad1ff417667bdd5a9902))
- Shard durations: estimates for the server tests added since ([`7c2d8396`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7c2d8396faac4c22c4720ecc95f6e3043c3455bd))
- Keep the pipeline within the runner's disk ([`bf0060e7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bf0060e78309df1423f1e8448ff1a95d85109fef))
- Find the policy's saved note by its text in the AI4 browser test ([`12be547b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/12be547b347899cad8e4f8b2c837b642751be9b8))
- Document the IaC trust model, approvals and limits ([`6a714bde`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6a714bdefb1ce077274c5c81da1308fc38890c06))
- Bound server tests by the test, not a fixed time ([`c0850f4b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c0850f4bb9b4ded630f5a11277dfcf68eff42170))
- Keep the jobs watchdog out of tests that make up executions ([`ce67bfba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ce67bfbae2587605744318b356995fc129e9a949))
- Document Error Help and logs for AI ([`ace4e630`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ace4e63020fc256b857d19cc94d0f6860548ae68))
- Document infrastructure as code and update the checklist ([`ef42da5c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ef42da5cfe616d6e0908535b2f4d8587ca77c596))
- Bring the recovery run browser test up to the hardened API ([`288807bc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/288807bc1f8420fa39826fa9d6862e63c82a2b1a))
- Remote Access RA3: server test for policies, requests and break-glass ([`53f0b26d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/53f0b26d8652512d3bf5673cd7b23168e0a77917))
- Document how assistant replies end, links, limits and act-tier checks ([`a3f09d09`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a3f09d09da3724c4c67ce51504315bb2662d3bcf))
- Show only failed tests in the shard summary and rebalance the shards ([`80b51ba3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/80b51ba3af9552b502e11bda339507bdd6348e25))
- Remote Access RA3: documentation and feature checklist ([`6a6221a2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6a6221a289cbacbab1925b124928918cd5f605ef))
- Document the hardened recovery runs ([`31e6647f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/31e6647fb7fb2153e1126eb9c1a1303294f6922e))
- Browser test: consent shows the client-chosen name; delete the client last ([`68e14c8f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/68e14c8f931608e0e33fc2fb3168c1bf702c348a))
- Lower desktop-check's compiler memory ([`a138b658`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a138b6582b6e0f3227d2d2e148637f3775ff4196))
- Retry Go, npm and cargo downloads in CI and share the Go modules ([`605b9940`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/605b994029bd67df124d11557da51a5c4e4634eb))
- Add a browser test for Recovery Runs ([`3e367c4c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3e367c4cdc4a8c2f66acc6a25e4fee246def3949))
- Document recovery runs ([`54186608`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54186608a370a792bf3949b099cdee0a46ec82c8))
- Keep desktop CI builds within the runner's memory ([`7b202eeb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7b202eeb2d683d127f4b93b76bb9c9be14bcc0a7))
- Document the AI assistant ([`f11828a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f11828a1f6c364e7a2223ad1ee4b70b31264af20))
- AI2 review: docs and regenerated API clients ([`0e27a193`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e27a193fa73e7bf19c5f174c5771db94fd08d76))
- Give the server test shards room and stop repeated work ([`43c1208b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/43c1208b47e4c2896fd04dea45000a30ad9ce157))
- Wait on progress in the backup policies test ([`b7f016eb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b7f016ebfcd49aec17382747a79d0878d8c8d479))
- Retry the FTPS test's dial while the listeners restart ([`2d72fba9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2d72fba96efa4bb2a69216a8ad4affc7baee8429))
- Docs DW2: user guide and feature checklist ([`c242c53c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c242c53c0902996201933fc5a2602ba9dcf5c886))
- AI2: steadier screenshots in the AI clients browser test ([`f046cd9e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f046cd9e0306765bc377ca5b9580cb91b0e7b8f8))
- Fail the slow fake Server's load when it goes offline in TestSlowServer ([`63e47d25`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/63e47d254bb286e64e78667b564c708ead72c46b))
- Wait with the test's own deadline in TestAsyncAgentSlowPoll ([`7044702b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7044702b505348968051d6f12c21fffbcfad0b4a))
- AI2: document AI clients over MCP ([`aa2e62df`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aa2e62dfaecaeaa645ad11528f9f64a09b883eed))
- Check search hits by name and type in TestSearch ([`3ac4ea0d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3ac4ea0d7837434d71d38c9e18f56c4b30800432))
- Count polls to see an async agent wake in TestAsyncAgent ([`ac7f9eda`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ac7f9eda3df94a285a0612eb1b806ff2f5edf3dc))
- Count check-ins and sleep tasks in the async agent tests, not seconds ([`20f71b25`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20f71b25351fd7fb183c9bc5f690bd0a34cfaa7e))
- Editions test: the full edition's leader work now includes ai ([`36ef66ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/36ef66ad9f3d271bdf3bc819b4287300408c312a))
- Fix the flaky DNS watcher test ([`81579595`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/815795954cd5c4b25de1b2b1b9197ced4bbeebda))
- Note that Attach does not reach jump terminals ([`10f32060`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/10f32060eeafd6b57d0e0d6a0995c71d1851d9a7))
- Document the Remote Access security fixes ([`cd7fcf92`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cd7fcf920301814d655f51af7f04c534c08ee3e0))
- Start background work after setup in the server tests ([`0ed79d78`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0ed79d78398c32b55bd39c91ab3dd0d6084485ef))
- Document the Docs workspace and tick DW1 in the checklist ([`67909b04`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67909b04417f93ba38d0e1feb7e09088e7707cd7))
- Format the accessibility guide with Prettier ([`3a2159c1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3a2159c181f725a447cb087667312c5124858162))
- AI workspace: docs and feature checklist ([`ab36c00b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab36c00b2d7455d222b7cd7dce5c28da542dd882))

## 1.37.2 — 2026-12-15

### Fixes and improvements

- start no other step while a stalled step runs on ([`db2d3601`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/db2d360141d2d709d5ac6d882a920003827f4d25))
- Show Could Not Verify steps in the web and desktop clients ([`00b9cf11`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/00b9cf11a36cdac50a773fbceb4cd217304fdbd6))
- Stop stalled remediation steps and narrow their rescans ([`1dd82a7d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1dd82a7df7f159d6a456e9c05152256771cb7b2f))
- Bound image exports, SBOMs and matching in scans ([`2393e9dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2393e9dc009f881c45bb744794514b29f106a091))
- Stop stalled image exports in the agent ([`e7c4bf6f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e7c4bf6f48dc6505ad715b8ebc639a5a3930b55b))

### Documentation, tests and tooling

- Update the run summary line expected by a server test ([`51f63093`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/51f630932507fc44ead19021dd53359274f54727))
- Document remediation time limits and narrowed rescans ([`aaa15f0f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aaa15f0fe5e5dd26560b51980e6a6937eaba2d85))

## 1.37.1 — 2026-12-13

### Fixes and improvements

- resume interrupted runs only when it is safe ([`44f4ea56`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/44f4ea5648dda0b69d9a283e68b6964109a6162e))
- refuse a Core upgrade while a remediation run is changing servers ([`e5374355`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e5374355194e237e07edc5530a019ba861f1121f))
- honest run outcomes, kernel steps and runs across Core restarts ([`ed8db5e0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ed8db5e080a170094b7c306659c92983916406bc))
- Vulnerabilities web: show run outcomes, waiting counts and the no-fix group ([`95f464d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/95f464d07dafe5ff9b8aef412b65dc369ac394b8))

### Documentation, tests and tooling

- iterate run steps and no-fix targets by reference (clippy) ([`9e4fa16e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9e4fa16e00545767385ac7017af2c44cf779c4a3))
- regenerate OpenAPI and clients for the new run fields ([`605a6b53`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/605a6b534cd79666044389ee84f153e0725373d9))
- Server tests: new run outcomes, kernel step and resuming after a restart ([`ccc78351`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ccc78351632aff424b3a6706e71f32b65774e7eb))
- show remediation run outcomes, waiting counts and the no-fix group ([`4b2b60e8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4b2b60e81f38ec865f6c495459336962149ec5ec))
- remediation run outcomes, kernel steps and runs across Core restarts ([`82ab7418`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/82ab74182ca2c28150e17e534fe98e27071d9c8b))

## 1.37.0 — 2026-12-12

### Features

- Add tenant billing links, usage export and signed billing signals ([`0c118f2d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0c118f2dc2015f72e1e5c8852e7e13ae0e717fb4))
- Add tenant branding, own domains and a getting started list ([`f6900bcd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f6900bcdff1a07cc01f94e885c7243260622c80e))

### Fixes and improvements

- Fix page spacing on new pages with data ([`38a01063`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/38a01063c9a31d002b52d9dd8e2be2317b876f06))
- Show retired plugins: the CrowdSec plugin is built into Core ([`7948d066`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7948d066e4e7574ed451e1cee3065689c362b937))
- Keep the header on one row and align every help icon ([`20ff18f1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20ff18f1157ce653893ba2a2e42985ac4c9d654f))
- Even out spacing on the pages added since 1.33 ([`ac92f289`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ac92f289338833e05010840b3ffa21b436de4b39))
- Retire the Valkey add-on: Valkey is built into Core ([`a361bb93`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a361bb930bee37b0d0c943e3f4e425c3f10ebe1b))
- Page the billing usage export ([`1739a662`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1739a6621432a56b9081e5c87c8853d8636781b8))
- Make the gate's rule for tenant usage and billing the real one ([`8a7970df`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8a7970dfb9d865945e8be354746b2606fbc3f7a5))
- Let a new billing secret cut off a leaked one ([`cfca07d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cfca07d99c35183f66193adc3f845cd5ad940b00))
- Brake automatic suspension for billing ([`fe554da4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fe554da4a72e42f3249ebdbed3ada0980f56446e))
- Read billing signal headers strictly ([`327f4ed4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/327f4ed4d77d6efbba5f13ccf79babc309945efd))
- Word an unlinked tenant's billing plainly ([`7edbb293`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7edbb2935515e33db0712ab0a115008803903391))
- Show billing links and the tenant's billing status in the web app ([`2bcc00ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2bcc00ba78d2c93a7b4a5b7c151d5e085ceaa162))
- Test tenant billing isolation and signals end to end ([`d304c8cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d304c8cf2811d84ce2c85b726a6fd247a22ed216))
- Show the accent contrast readout when Help is off ([`7d343ef2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7d343ef2a7bce0ddf90d96f2a286624933b13b9a))
- Keep sessions issued on a tenant's domain to that domain ([`a166b60d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a166b60d02e0e83b4797f23ee1723a5f15fddb46))
- Pin tenant domains from the database and refuse names that are not a tenant's own ([`bb7b5b62`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bb7b5b6233b44abdaa4dd453fd787b6afd9d6bab))
- Refuse invisible format characters in a tenant's sign-in text ([`4e2956c6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4e2956c6524c281917168724c7ff3b5851be0418))
- Check the domain cache before looking up a tenant's domain ([`ba8a5355`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ba8a53556b6843e419053ac5fe2ea8ccb0428143))
- Show tenant branding, domains and getting started in the web app ([`26892d4f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/26892d4f64ba11a1a21086fb2ac026665ade6e8f))

### Documentation, tests and tooling

- Format the desktop Marketplace after merging the retired add-on and plugin work ([`94497362`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/944973627c3e512d1df04bc60e8ff71a011ec71e))
- Give the release job a three-hour timeout ([`c0563477`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c05634775307371e0d0af74001966dda090ea29b))
- Tick the built and tested checklist rows for stages 1 to 4 ([`cccf5833`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cccf583357773cfd67edb76f228cc638e77c404d))
- Document billing references in the audit trail and the billing right's reach ([`df93c829`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/df93c8296905d9842eea577a2d075655a25d409b))
- Test that tenant billing is its own separated right ([`6fa60906`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6fa609061723cf7ca4fd94653d338429616cd511))
- Document the TN6 security review: domains, sessions and proxy setup ([`22c06fad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/22c06fad1df1ffe309d85d94c82de96d00449cd1))

## 1.36.0 — 2026-12-11

### Features

- Add the Stacks tab and container actions to the tenant view ([`3d4415ca`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d4415ca58f05b927491e6d4c104b7589f4943e3))
- Add the cloud pool autoscaler, Off by default, with brakes that stop it ([`6f145068`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f145068366b462b5428a8e1de50b9315845d3ab))
- Add cloud pools with their cost at the most checked against the rails ([`28197668`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28197668521fe72e5139e928f5b442d8ab5f6fa4))
- Add Cloud creates and destroys with enrolment and recovery ([`f7774736`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f77747362021b0b8474b43f987004168b2f71811))
- Add Cloud: provider connections, cloud servers and catalog ([`94c51ebc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94c51ebcea242d569c0a6698ba69b7c4ff121bca))

### Fixes and improvements

- refuse tenant Docker requests in API versions before 1.44 ([`a095f665`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a095f665cc0cd4310112726841ada70258e56b34))
- run tenant tasks in slots of their own ([`c4fae4b7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c4fae4b71dac0e2ae718ba3eb855ee7a9b845164))
- raise the workload policy to version 2 ([`0bd1ee81`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0bd1ee812109b27e40c02c16f5151e859c268592))
- bound a tenant container's process limit, and document shared-node residual risks ([`c7bc2fcb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c7bc2fcb967c959e490b4dacdf7de31d0723a48e))
- at most eight networks of a tenant on one server, and test a freeze ([`a49a9560`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a49a95602f42a42c7006da353ec98fc2a41c41f0))
- cap the host ports and containers one tenant change can publish and run ([`88e4fcf9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/88e4fcf90b53cbf400adb7a335ecb23448f4baa0))
- refuse reverse-proxy and scheduler labels on tenant objects ([`9efd0d21`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9efd0d21ffddc0da26034c085cf3a42df6b6a61c))
- refuse Compose variables without a value, tight health checks and volume subpaths ([`2f634bd0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2f634bd05b22b2c61f1c862047a445c61e88bcd2))
- close a CPU limit bypass and tight health checks in Engine configurations ([`2f864b38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2f864b38897ce04ac279937e642c734b28efe91f))
- Always show the warning when removing a tenant container or Stack ([`c073560d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c073560de53edbaa48b99ab3b3e0af4a8620e9b1))
- the Change Calendar hears a Flow's plugin change as automation ([`6cedcc97`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6cedcc972151e85d0f35fdd744b66bf724690786))
- Let tenants run their own Stacks and containers on offered servers ([`3ec6e1ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3ec6e1ad8c5aa33657dd08126a5448240db0f7a4))
- dropping a Flow operation's guard needs consent ([`08b4f18c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/08b4f18cccc5328f829c615b8d380f578c89f250))
- bind a plugin operation's Approval to all its inputs ([`328da501`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/328da5013bf1e6727025a9b2ca6911493ee983ed))
- guard the handler registry against registration while running ([`d06604c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d06604c0b2b88ef64319ee4e55ec502fa945903f))
- Plugin API 12: guarded Flow node operations and rights.holds ([`b2e120ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2e120bae0c6dbc2ad6a74cad87310961dab1e31))
- close a tenant's live stream when the person's standing changes ([`ea679493`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ea6794930ce62efcb6037ec6f1c8d2c4617ce4d4))
- bound the work of a tenant's metrics query ([`9bed3124`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9bed3124111b343a9d185a158a42e54771e9d8ae))
- show a tenant its servers, containers and logs ([`f5c0ce5e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f5c0ce5edc1f9272c80a8a35c7ce634695a78b7c))
- refuse image pulls and registry credentials for tenants ([`c3403902`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c340390233c0c8880101642b03b55fec5740d80e))
- own container telemetry from Docker's record ([`faec50f1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/faec50f1d130f7e2ded1237d451e8e5db67ec169))
- Read the official plugin catalog from v3, up to 64 MiB ([`e91b2ff3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e91b2ff373214ea259f87a238d73a6b918366a4d))
- run background work as the tenant that owns it ([`5d1ba402`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5d1ba402f119d8ba382e0b46835a15293468a6fb))
- mask credentials in a console's audited lines ([`99a1af59`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/99a1af59672540c1387d6329fbebaeb80a962267))
- a console ends with its session and its plugin version ([`73b59b80`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/73b59b804db2e4fc4d8b918270de419e7a38ff3f))
- limit console tickets and open consoles ([`de5c9af7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de5c9af7bcade14e2a64b4470b87a2328abecb9a))
- a console strips every terminal string sequence and bounds what waits ([`4da25153`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4da251537fbc30d0874fc4dbd3580d3eef335e01))
- a console dials only its connection's address or a declared port ([`763eaf9d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/763eaf9dfe1a9349dc775b6c6c1a99854abe078d))
- scope live updates by tenant and open the event stream ([`5fc1c4a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5fc1c4a111cfd37babf132aebd6e93f5769d460c))
- roll back the search index's tenant column too ([`89111228`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/891112284983bb422fd542a502dc66526f332d15))
- never trust WeManageIt labels on tenant containers ([`7fd54520`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7fd54520da2adecd130566f8d712ddc580928c3f))
- fill platform caches as the platform ([`bb3a9598`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bb3a9598076a523880c360c526851585595ff8d6))
- Count a waiting resize at its new price against the rails ([`4864fb82`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4864fb823b69ff59417eca4a99045f737de63476))
- a console that cannot open says why ([`2305dadb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2305dadb01d831af82b54bf5862db53999ca4822))
- Read Cloud from the command line and through MCP ([`48f8c9e7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/48f8c9e7ddecd9a3995decb10ae0c8a726982117))
- List billed cloud servers that may not be needed ([`19547d8b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/19547d8b221b5e5b3a8209bf19b37efc4cf032a4))
- scope the search index by tenant ([`c78d76d6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c78d76d6391c7e51f2e8ddafcfec78b1db80b00a))
- Resize, stop and start servers WeManageIt created ([`ab7f7dae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab7f7dae0e105394b9068d45d0790f823de53494))
- a console asks for its ticket at the right address ([`88e9ee62`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/88e9ee62e414d5b5d5e22c3cfce7ccf034dbaaca))
- refuse tenant Compose tasks on projects with foreign containers ([`85c0473a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85c0473a60b5cf789f1424674f07996fbd7801cc))
- let each Compose limit be set once and be a positive number ([`0689d19e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0689d19e8129bcb66bac51fa8bea02d11089b866))
- live consoles (plugin API 12) ([`4c240909`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c2409092fe693df6c1395c83117d550012e1024))
- Ask for a sign-in on every loosening pool change and let resume work ([`89a94cda`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/89a94cdaabca6aee987021668535304c8401369f))
- pin tenant tasks to the objects and image the agent checked ([`b4f5e6bd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b4f5e6bd0df5040789079287b763b69d14c5f29d))
- Make the engine's own answer the last check before a pool removes a server ([`03382131`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/03382131fed26c73a0781fcb7eaf36110feb3fac))
- match Docker fields exactly in the tenant workload policy ([`ee6a059a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ee6a059a2bfdf5ad3b00cfbf74c4b4845e2283e6))
- Check a pool's create against the pool again just before it is sent ([`33b9ad0f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/33b9ad0f1c4d8ac12387eef2166f6968e62f6d53))
- show each offer choice's explanation under it ([`3f7db3c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f7db3c01df5f77d400ac52feba9ed9cf335b266))
- Let cloud pools scale in by removing only empty servers they created ([`81e554a5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/81e554a5b00d5c8a02ed4b9a9f897af1482c9102))
- add the Servers tab for shared and dedicated nodes ([`30bd9f2d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/30bd9f2db532f45b846ca6319a4d3c127154b93b))
- name the plugin rights check UserHoldsRight ([`90086560`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/900865608b9479e0ba1de3d9e13f119bf37fa3e6))
- gate every tenant agent task in Core and offer nodes ([`10ab3ec3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/10ab3ec3d5c6e6c1e80f7e8353b7fbfa6d88a40d))
- add the tenant workload policy, enforced by the agent ([`17954510`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1795451001196e9ee22c1a8f51583b71a842adfb))
- a private network switch never reaches this machine by name ([`99d666de`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/99d666deafdcc4ea5f1f9433a0ead98f58810ba6))
- a connection's switches are named in the audit trail ([`f35e6ccb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f35e6ccba1783ddae5d3c89b97ce668beee601a4))
- saved secrets are not sent to a new address ([`a4909b70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a4909b70f342b572cb3a65cc9b4d26837049eb12))
- a held credential goes only where it is meant to ([`cb5e92c8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cb5e92c8ce184eaf6b03f385634c40db9b8fd62a))
- an update that drops an action's guard needs consent ([`e6cb3adb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e6cb3adb581082f6156707f1433f3e28290dd5de))
- a guarded action runs only through Core's checks ([`f5542ba8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f5542ba82fcd92b7aa3fbc3ac3d994659b95c231))
- Bound each Cloud recovery lookup and keep closed changes closed ([`76df7198`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/76df71984706a895f67ae71fa60fadcadfc59897))
- Keep the Cloud rights with the platform tenant ([`9ef7d913`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9ef7d913499a8831db86df81955d43c45c4ebe2f))
- Link a new cloud server to its Server only after its own key enrolled it ([`50ea8bcb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/50ea8bcb4faa7a852a8044729be5a3f8a481902b))
- Refuse cloud creates priced from a stale catalog ([`10c1e146`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/10c1e1466e1e134f0e07ce90a9259eedc9a24574))
- Keep the enrolment key out of echoed provider errors and revoke it on every failure ([`e7d34385`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e7d343857bb19a5a2a147ee02d331c6beed8a03c))
- restore unique indexes before foreign keys ([`20ead00f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20ead00f555f9ce4679ff4c2cb0b425f494d576c))
- Bind Cloud approvals to their change and never reopen a closed change ([`001e4731`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/001e47312179f37ad6d07339b0170db7f74049aa))
- Never adopt a server by copied tags ([`6a43ce30`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6a43ce3042a17dc75bf1dfd412291922189302e0))
- Check every cloud destroy again just before each DELETE ([`ba650a21`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ba650a216812b2f19a7f14ac4040eaa6776ddd53))
- name a row action's dialog after the row ([`89736c2b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/89736c2b898a644960f01c7bd6a965e93bbf5e94))
- Name each Cloud Activity cancel button after its change ([`c1bf4191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c1bf4191e2ad7e112676fb3f6c2ee7956f976228))
- warn in Health when a tenant limit is not enforced ([`e3ecf802`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e3ecf802c2ff823d15ee09eecf59364199361682))
- tell each quota rise once across Cores ([`006ffddb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/006ffddbe1ae808f019d84bb3579fa8b4b5b0630))
- typed confirmation in action dialogs ([`935969fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/935969fd3b5e348dc61ba9f444e93edbab3d9716))
- Plugin API 11: guarded actions enforced by Core ([`31dec632`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/31dec63291a226f7202efc18a58898357004c859))
- count only admitted requests toward a tenant's API rate ([`675f0a27`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/675f0a2733ae0e9cc996dcc14e44640ebc799526))
- pin the quota functions' search path and close them ([`3161f9c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3161f9c3c4b522060e8b3667fa9d40a147cd5ebf))
- let database snapshots skip the quota triggers ([`f3d55bd0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f3d55bd0b3806a4603340fc37e58e587b99f668c))
- enforce plan limits and meter tenant usage ([`c0022693`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c00226931b2fd7ea97588b2f0c3e1e605c989027))
- add plan, quota and usage views ([`acd7830e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/acd7830e1ceb0d80dcec8dbfd35d3258fe88e579))
- the runtime's relay and ctx.wmi calls send X-WMI-Request ([`5f7f4358`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f7f43586aed8e4b877cd5336d3b334606066e28))
- a Core-held credential per path, and private addresses by switch (plugin API 10) ([`7324125f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7324125ff27d067328457845b868fd77602fe694))
- give the application role only what confined work needs ([`8cc5109e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8cc5109e8f48acfedcbf270661f5951084cd5424))
- an API key never acts above its own role in its tenant ([`5947adec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5947adec22dd8c30d79e1f6283c388f1485edf66))
- make revoking an API key work again ([`1c637fea`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1c637fea0a91e047ac5937ec2350f05bc2e2b3df))
- notifications, API keys and sections in a tenant's pages ([`3e19eb20`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3e19eb20d2a58630cc0a85bbb9d126110e914fa8))
- open notifications and API keys inside tenants, with sections ([`21ef7baf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/21ef7baf581d8d07c6db89755213f47339ed1df3))
- confine a tenant's database work to the application role ([`5198d77f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5198d77f2ddb9c28f5c4d9dadd19fa713ad665c0))
- keep one main heading on a tenant's Your Account tab ([`f72ec7af`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f72ec7af5712f23b0e784f49e2fb517bec83047c))
- let a tenant change its security policy after the first save ([`de0a89d8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de0a89d8e3527cb14ff1cac9d2d99cd1325f1e33))
- keep support access and member changes within their rules ([`c511cba3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c511cba3e49041df6e5b9880c4a3fa8d4c18c7c6))
- close sign-ins and support use that skipped the gate ([`2e282a4e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e282a4eef4a70686807b0c9bf6156c6e4ccccab))
- reserve every top-level route as a slug ([`26b9d444`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/26b9d44409ddce96e6cc6af84887cc58f60777ac))
- Tenants page, tenant pages and tenant sign-in ([`c82ef38c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c82ef38ca3e60901c7f7a22cb8c7bfe52a2ae65b))
- add wmi tenant commands ([`67f9e5e6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67f9e5e6f2a5c00517c2a1c5a5a338be634f1e4d))
- tenant lifecycle, membership and isolation (TN2) ([`38943dee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/38943dee824d2153c24f4fe9d2cbf8d7318c790a))
- classify vuln_full_scans as tenant-owned ([`e4caa09a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e4caa09af29fb8380762a7f764179a576696f421))

### Documentation, tests and tooling

- let the tenant workloads harness's last live events arrive ([`acfd4822`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/acfd4822c595985860c8f35be25a54c03da99d3d))
- list the network count among the tenant label's readers ([`2d7f0b48`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2d7f0b484b15affd2aea88ffffbc3bb4147705d0))
- name the executions held when the queue counts are off ([`7741ae70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7741ae70b12058c36a35f55b57625380ef9f8586))
- wait for the scheduled host update run instead of 300 ms ([`3d3e0680`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d3e0680e5cc29ceca0a9f6404500ba68d5cd833))
- tenant metrics limits and servers no longer offered ([`44a38347`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/44a38347156a5847aabfef7f60e2129b8a769416))
- recompute the adoption figures ([`a2057323`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a2057323cd17bbb1a589fbe04b8eee53f4861fd4))
- what an administrator should know about a plugin's console ([`d39b6272`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d39b62726777f991561e6f65d6aa017c38aef97e))
- Fix two tenancy-tn5 test failures in CI ([`72401d58`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/72401d58ef0f3380138a445a6c89842a3796b0dc))
- test that a hostile page cannot open a console ([`3d255e31`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d255e31100453dedf12bed7f913c263094818c2))
- test that a console leaves nothing behind however it ends ([`09487a09`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/09487a090f11c3bcf5d44de384116b4f815a7f5e))
- what TN5 part two did and what remains ([`9bec213c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9bec213cc2ee54b73b3eaf43ef764d3f31e0cd62))
- gofmt the label tests ([`7f75c848`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7f75c8489bfc2d0a5e85db166cd26ae46e27499b))
- say plainly what the shared-node policy does not protect ([`61fe24a0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/61fe24a04c69dd9c179b9fa128676ed005599088))
- Pterodactyl 4.0.0's live console ([`fd72151f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fd72151fedc5f9980771470184ee588b83516e35))
- fail a test when agent tasks bypass the tenant gate ([`77dee5a2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/77dee5a27131337b9ebe01152606e98a642e0111))
- measure what the task gate costs a single tenant ([`c58ce853`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c58ce853cecf638ff8df4ea45e75185ce6e70067))
- Pterodactyl 3.1.0's further actions ([`8260da8a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8260da8aad82bdd02af86cdb8764737d0687ab98))
- regenerate the contract and clients for plugin API 11 ([`a6742b38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a6742b3854ccdde839f4434ba11f883bcaef7a0b))
- count quota triggers in the test's own schema ([`3da95bc6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3da95bc68a8aed1a554a3493136ff9fba33ac244))
- Plugins tests: the stale revision case keeps the connection's address ([`661f65fe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/661f65fee29b1797be560ad53c8e2b7cbfac9e46))
- what Core guarantees for plugin actions, and what it does not ([`6b87e825`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6b87e825d88c0170cba3d26ed0c407f54d723c64))
- write the shared-node threat model for tenants ([`8fd94404`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8fd94404e7621cd90d512191eb0295083b5a4465))
- Pterodactyl 3.0.0 and its guarded actions ([`2d49df44`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2d49df44277a5f2c4f8e077890e445ceb1a09237))
- list the quota design questions from the TN4 review ([`fffbb02a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fffbb02abb2337ddf6d8315c9dbeff55a8ca0215))
- Pterodactyl 2.1.0 events, alerts and metrics ([`74ee7d6c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/74ee7d6cb15c94ce3159b0caef0d909a1472eb2a))
- the Pterodactyl plugin among the official plugins ([`92dd3473`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/92dd34739bb609645c8d10b10369c3c9d21fd7f0))
- Compare tenancy upgrade rows without the active-Core work ([`89cd9f8f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/89cd9f8f61adf0eeafdc4fefb194d670744bc369))
- tenancy limits found in review, and the adopted table count ([`9aea50e0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9aea50e0616f923c6fb6611096f3468aa1d5990f))

## 1.35.0 — 2026-12-11

### Features

- Add Investigate, Logs, Reports and Alerts tabs to the Firewall page ([`eccfd2fa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eccfd2fabd8436c60799421854f92e93fe1aa74b))
- Add firewall investigation and report commands to the CLI ([`d50649b7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d50649b7dfdb6c52c480a6bbe1440041d2a5b653))
- Add firewall investigations, hunts and reports to Core ([`e8ad9aad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e8ad9aad60a0f6c068377c88c1ed921245bea621))
- Add read-only Security analytics tools to MCP ([`a345aed0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a345aed0f5233d4bb43f26e74f5da0b3f3a3e791))
- Add read-only wmi security commands ([`d6040568`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d60405687c0948d546d208592e4644e7f7e18436))
- Add security analytics retention per kind of data ([`19ddf7e3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/19ddf7e3fa040618643ce524cfed47e2a60b2383))
- Add the Hunt, Secret Scanning and Security Reports pages ([`cb3300c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cb3300c95d5327aa6e1f212d6dbfd55b2eb569c0))
- Add hunting, ATT&CK coverage, secret scanning and security reports ([`fff7f2fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fff7f2fd0b81fe7b6a07e5d3c49cf0861918e658))
- Add the Intrusion Detection tab to the Firewall page ([`b235fe02`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b235fe0212467dd4c05530a1863adf13cb7d890f))
- Add intrusion detection to Firewall Management in Core ([`16eb3266`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/16eb326620548614a919813f6e08db3058680773))
- Add intrusion detection reads and guarded rule changes to the agent ([`8453300d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8453300d505f20f6cc0d73394400f122b17d1b8c))
- Add the Assessments page (Security analytics SA4) ([`00aa4fa5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/00aa4fa50315735b5671e0fcc4cd5af038f74d7d))
- Add configuration assessment (Security analytics SA4) ([`9baf9f7d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9baf9f7deb6523192b38c236e5243ed1343c29f9))
- Add Threat Intel and Active Response tabs and Cloudflare changes ([`28e9ab30`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28e9ab30f712cf4e2da049a3a48512acb40bd2bb))
- Add the threat intel and active response API, clients and CLI ([`096ac7b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/096ac7b6d82b86ef3ab670ea5b4a3d26f1798ca3))
- Add active response and Cloudflare changes to the firewall ([`e6e14003`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e6e14003f3980101f221c03b46164e328777317a))
- Add threat intel feeds and matches to the firewall ([`6c6fece2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6c6fece24e873a427bb53260233252a8d0e1314c))
- Add the Cases page, and open Cases from hits, alerts and rules ([`810f04ff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/810f04ff84f1ba19033a0a6407b29b8f942f4253))
- Add security Cases: investigations with evidence, targets and exports ([`b7d44aee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b7d44aee8cb8c316ab6b8ddd83e0fcf7723b41f4))
- Add Rule Sets and managed rules to the Firewall page ([`64e296e4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/64e296e45c10a5dbe8cbd0009b7db7a09606af05))
- Add firewall rule sets and guarded changes to Core ([`268dd7e5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/268dd7e57dee370d7e21617fc0b451a73fe5ba9b))
- Add File Integrity: file integrity monitoring and host sensors ([`b82b58d5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b82b58d5888f46e1de45e340b756abc9e94e8ebc))
- Add typed host firewall rule model for managed nftables table ([`da98af70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da98af700007554d973e5b4dbcdde6edbc7c15d0))
- Add Detections: detection rules over security events, traffic and audit ([`2dd30319`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2dd3031977b5db2c3554027fa07dda9d6e89be24))
- Add wmi firewall exposure and findings commands ([`3833836c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3833836cc12605996da9ef1bd4c9737d00133468))
- Add the Firewall Traffic tab and traffic collection choices ([`d2a1ff5e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d2a1ff5ea1f5e4575775b631cebb0869204b30f5))
- Add CrowdSec and Intrusion Protection pages ([`ca2fe777`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ca2fe777658b2538765c52d4b49218aff5a57bb1))
- Add read-only Firewall Management to Core ([`ff92a875`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ff92a8759bee070bbb5b6973bf97dd8d0dba7f66))

### Fixes and improvements

- Lay out every long metric strip on a database's page in even rows ([`c36ba3f9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c36ba3f97d9a70b106969237e6060a3031e0b632))
- Even out the spacing on a database's page ([`b937cd92`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b937cd9239b15948bdd5f22415f3c49cc23e07eb))
- Ignore the live stream's connection event on the Databases page ([`c2022596`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c2022596044b448202a44655b67277952ff79552))
- Read Databases responses so null lists never crash the page ([`440f78bf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/440f78bf9bf0fbd0b5d07e356bd3da1f156a9125))
- Send empty lists, never null, from the Databases API ([`ea77e549`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ea77e549554ace6c0fda38156227e6192c84b4db))
- Build the intrusion detection file helpers on 32-bit Linux ([`e67d70f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e67d70f42ada6553f5d82d818c84738fb429aa48))
- Show the newest action as Last on the person page ([`4d7e44f2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4d7e44f2d016675a2e716c041a798233e3b10a8d))
- Lay out the address counts in a grid and tidy Alerts and person pages ([`ac6676d4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ac6676d4374c142cd07a3e1c8488d637591bdb49))
- Start a database sampler only once its viewer or interval is set ([`2f7e38c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2f7e38c3479b9ae08f848dc6e3071ba44a61458b))
- Keep the command line's tables from steering the terminal ([`90583b69`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90583b69657be723529a4f7e5443dedaf3dd299b))
- Bound how many hunts run at once and how long they take ([`42de1ab3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/42de1ab3d7e679a6692e9790d66ffd6f7c8a04eb))
- Run scheduled reports with the owner's access at run time ([`02999771`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0299977106d60b2f924b0fab04e7d810f63f8c67))
- Mask credentials pasted into address notes ([`214697c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/214697c3a0e76d30aeb850b7c74af3fe900f4de9))
- Look up reverse DNS for public addresses only ([`1f2602ac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f2602ac44c0865915c8f905652003b7ddcf098c))
- Serve firewall exports and reports as inert, capped attachments ([`61b2a0e7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/61b2a0e7b06cd765db3606aaf0b385eff264cd89))
- Guard exported cells behind spaces and full-width signs ([`e3ffe57d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e3ffe57dd62ffd3b5ae2d594b8ad129ad8876cfe))
- Read a new database viewer at once instead of at the next tick ([`ec3b361e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ec3b361e11431ab8805e0e2cd3140c4aa593be26))
- Show the event store's period on the Retention tab ([`4943077b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4943077ba4d7b8646079611778361e5714fe8a05))
- Explain how the security analytics pages fit together ([`a8a48746`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a8a48746c550c15b032acecd183b1b345f8254d0))
- Build the file integrity agent code on 32-bit Linux ([`c39dbe5e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c39dbe5e74a84537e93a5543bab5e8af907dc5c4))
- Speed up secret detection and add security analytics budgets ([`a44738b0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a44738b0d49e1f15420afb6c1c02b9a0395f798e))
- Limit hunts per person and escape security digest names ([`1f3c988e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f3c988e80d9f7e9897a84c260fa7878241231f8))
- Seal the secret scanner's key and tighten secret finding masking ([`7cc9f2dd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7cc9f2ddc17773a9ea2ef6d771bd57b8e15f0435))
- Truncate what is derived from whole addresses with them ([`539e4d68`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/539e4d6841657c129da000820c1976a184384c6b))
- Tidy the security digest when there is little data ([`075c90e1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/075c90e13769c0416e33c075ce99c87694a2f587))
- Refuse rule changes when any Suricata on the Server runs inline ([`3d5d1efc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d5d1efc723619bc9cf5bea056d47739f7bd8e00))
- Keep the Intrusion Detection tab short on phones ([`4303d732`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4303d732c7a07765ef3dfb557265a0d075de7470))
- Cap what one intrusion detection sensor can store ([`cc27d350`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cc27d350c29a5c5c12eacaeab6a780408fc97910))
- Never follow links in the intrusion detection log and rule directories ([`6352f8fa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6352f8fa87485ccad4f4adc14c91f4ad694b3d95))
- Pick the Fail2ban jail when banning from a Case ([`c1d74902`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c1d74902a5b2a385d0a4c605e3db80c954f13599))
- Check Server access on firewall routes a right opens ([`be449f07`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/be449f0769e5440befd0edf265fe7b7e4306946d))
- Time the 50k-point panel budget as the best of five runs ([`df14de4f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/df14de4f5a1527dd6babf9d79b7e7de8c7ef3352))
- Mask more realistic credentials in Case evidence and search text ([`f7744682`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f77446821eaaf741469ed1ea8cc726023a19d55a))
- Keep the critical expiry limit on assessment exceptions ([`c4da846c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c4da846cbfa0f94b432171a5c889892459ae1bb1))
- Name the tenant in the detections loop and starter install ([`e40e1eef`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e40e1eef566efa61d5a6a4cbbefd9750fe7211b2))
- Format the Case limits ([`6b026b65`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6b026b65519d86e2973380dba07a42a2d340085f))
- Limit a Case's uploaded files to 250 MB ([`3f8173d5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f8173d5c6eb48bf0cb3e5a9056d2ab3f201a6d1))
- Cap the Cases a detection rule opens in a day ([`7495349e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7495349ed10dfad50408686c82ec2ec4dc3b2f34))
- Check write access to the Server on file integrity and assessment changes ([`eee8500f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eee8500fcde47642cb71046e2466275e83892257))
- Stop file integrity scans following directory symlinks ([`f8942dbb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f8942dbba30f7c0d28242a00839fb0a57a88feb1))
- Keep card labels from running into each other on phones ([`969a6cfa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/969a6cfa29df43becd260a0751c24667ab757c08))
- Bound the CrowdSec push to Cloudflare and recheck blocks before they run ([`4104e845`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4104e845b0885f1eef9e0085fe8972eb4b1c555b))
- Scope and protect active response bans ([`90f69c23`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90f69c23434902d045ea9ba49c659b7761aba607))
- Cap threat intel feeds and keep a feed's address out of its error ([`3f1df605`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f1df60599ba73fd8bca3e007c78246fa619b978))
- Name the assessment packs in Title Case ([`24319871`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/243198713e5030c77664b3dd8e2d470d499b7c5d))
- Pad empty firewall panels and count addresses in plain words ([`a08c6b2b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a08c6b2b97002abc13824401294361c616348336))
- Keep Case numbers on one line and list files once ([`8581c94a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8581c94a7a1a08702e0fe08a7ed3e6d6634de027))
- Keep the rule set editor's buttons reachable on a phone ([`e6cee238`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e6cee2389ea3c4b3361114e4bf716e5936146d74))
- Keep firewall changes safe after the kill switch and say what rules miss ([`1e699495`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1e6994957992f3b377841f3dedd5fee79d11e440))
- Harden the agent's firewall rollback timer and confirmation ([`9a64cc8c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9a64cc8c65c180554affdd2ee9e4d7c6f1b6ee98))
- Keep audit entries written after a change when the database is busy ([`140a2553`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/140a255385014903d81fb1fb50b198464ea1dea8))
- Describe observed managed rules in the same words as declared ones ([`0793e8ea`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0793e8ea8b46005db5686c2a346be25fc0ff8ee8))
- Read the engine now for the backup gate ([`1f19a5ea`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f19a5ea0c947a1938e4b4ee2dc5c6f27959d226))
- Describe firewall rule changes in the API and CLI ([`eeb084ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eeb084baeb0c4b986db45d30277f3cb0bb42fba9))
- Wait for a running Cloudflare read instead of skipping it ([`544a12c2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/544a12c20f3e47894c3fe9e7bd7a2aee5fbfc67c))
- Let the agent apply firewall changes with automatic rollback ([`8c83785b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8c83785bdbde326434e66acae6fcc3dc440ebbb7))
- Reopen a held exposure finding when it becomes more severe ([`5e76e22a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e76e22a449e12d6487dc225bc0ff25225fa7b20))
- Name a Server claiming the same address only to who may read it ([`4044b70b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4044b70bdc44a032e923bed9632c52710a6af91a))
- Let only people who may run the scan answer its approval ([`6589a35f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6589a35f449271122bac06ef014df0fe08af7527))
- Require both ownership proofs at run time, and both to skip approval ([`4c175dc3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c175dc38fec24e0db0c5373c0261cfdf895d5b1))
- Keep only asked scan results, made printable ([`0094b890`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0094b8905d2dea0b4d68b26c9edb5d0de7ff15df))
- Read scan certificates on the port's own connection ([`9bd0de2e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9bd0de2e8cc9ba91b74c49b9d3de4992028c3d3b))
- Refuse IPv4-compatible and other special IPv6 forms as scan targets ([`5cfa5637`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5cfa5637d80c7cf808565ec6f35149195e2cb618))
- Use the app's existing dialog, button and facts styles in Detections ([`8264073c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8264073cb62ba2034706d019e1bba3b51dbb1f51))
- Show certificate and hold dates in full on the Exposure tab ([`4854618a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4854618aa324558c19842c8b4588d579b0eb70b8))
- Shorten port marks on the exposure map ([`d03de91c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d03de91c305255971c4dcadd2f3dd905abd3b338))
- Show the exposure map, findings and external scans on the Firewall page ([`f95c099d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f95c099d0f5606d8aad4dcc926c8c9b898015eb1))
- Map exposure, raise findings and run verified external scans ([`668b53fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/668b53fdc96b689c7866ee0d874d2012cbb6bab4))
- Read listening ports and scan from an exposure vantage agent ([`8e0ac6c5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8e0ac6c5c5ba74424646e300bfc94f39960c6a42))
- Keep and serve Firewall traffic, with retention, CLI and docs ([`82bd143c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/82bd143c7901ce01548683c4c5b59ec57b5554a2))
- Sample traffic on the agent from connection tracking and sockets ([`7bc40a3d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7bc40a3dd51620a3e2dc220b75ac44142e979fe7))
- Read Pangolin, Traefik and Cloudflare in Firewall Management (FW2) ([`53043f0f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/53043f0fc0d1f16d2bac38edb5bfc3b98a2200e5))
- Show CrowdSec decisions in Firewall Management ([`57dbccc5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/57dbccc540c7b116ec34ca1b5faae8ebc89f1bf1))
- Keep the Firewall Overview readable when a Server cannot be read ([`77f3b843`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/77f3b843331e2f9fa2b7210baebe94eb20df8c46))
- Document CrowdSec and regenerate the API contract ([`ca711d8c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ca711d8c981762c02554a81d21af3f4a4547bc7f))
- Alert on CrowdSec and add Intrusion Protection (CS3) ([`c1f00339`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c1f003395b966bafe53889e93d70c300a26a06dd))
- Ban and unban with CrowdSec (CS2) ([`c946bade`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c946badeb75b7e5573d9ffb3d2052be801469445))
- Read CrowdSec on Servers and Local APIs (CS1) ([`58754f02`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/58754f02ca2ba0a3b2accc41409acc1956c479fd))
- Share intrusion protection code between Fail2ban and CrowdSec ([`e82e50f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e82e50f6781c6e13402044eec5e8a506125fd1a8))
- Show firewalls in Security & Access, with docs and a CLI ([`cc981d70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cc981d70e83a76ba8b9929a0816af91958f5b31f))
- Read host firewalls through the agent, read-only ([`c6e29587`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c6e2958788d227749388f67c5dadd566ee087d1d))

### Documentation, tests and tooling

- Use the one CanWrite in the SA5 review test ([`e64feb72`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e64feb7208d4a3822a472734987aead156d7a8c0))
- Rewrite the Firewall guide as one coherent guide ([`1a232749`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1a232749ab705f8470ac6d471a33e1d0656ca732))
- Stop the agent before starting it again in the persistence test ([`bfffb4a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bfffb4a9d5a4ff6c8adda4e962bba504a9fa9635))
- Test that the Suricata and Zeek add-ons stay confined ([`1db88fb8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1db88fb8fda6c9e25ac9c1d397cf2e5e820f8e75))
- Test vulnerability counts per Server for the Risk tab ([`80bc3487`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/80bc34871138e2aecc79855ec84cf9c69d181b23))
- Fuzz the rendered firewall script against a fixed line grammar ([`a994dea9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a994dea9ca8236448e104583fa72514d15968396))
- Compare upgraded rows with background work stopped ([`7325f6f3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7325f6f3f3e9fc4f3d13d6f06dfd17393c6acda1))

## 1.34.0 — 2026-12-10

### Features

- Add the Grafana parity harness and the generated parity report ([`0bf71202`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0bf71202d05f38d51def5ec306c31e37fdf81777))
- Add provisioning bundles, the Grafana Migration page and the grafana.com switch ([`51a5b456`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/51a5b456127743185ab344e8ee66991d53a4d579))
- Add notification policies and time intervals ([`50957352`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/509573522868cc236c7702d4743f8f05ce99096c))
- Add PNG and PDF rendering through a Renderer add-on ([`c3f6c7f0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c3f6c7f0f8d1839f2b0831fad2b41839d08a358b))
- Add public dashboards ([`f4ab0d35`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f4ab0d3525df96e77f5d03b9920c03be1a376083))
- Add kiosk mode, playlists, quick ranges and dashboard theming ([`84d7f0b2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/84d7f0b216710ef183547d76c82249e796d3768c))
- Add candlestick, XY chart, trend, canvas and custom panels ([`cce17d14`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cce17d14fe8e27833f6b19c16937629941eed9f4))
- Add the panel options inventory against Grafana's panel schemas ([`cc458884`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cc4588847226b831127605fce45d127b5d3c70f3))
- Add expressions, time shifts and comparisons to the panel editor ([`06096f2f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/06096f2ffc0693dceb6a0f157ace3fb39680173d))
- Add visual query builders and live query checks to the editors ([`560acdfd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/560acdfd90cfb13df258e2cbd1d7f97c764a1209))
- Add the Query Library page, Save to Library and log Patterns ([`82e2cd7c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/82e2cd7cd4b9af54a4065b58b5672c75d66ace1c))
- Add a query library with sharing ([`9837485f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9837485fd8d8177ec58e9cc6531bceaa43551ed4))
- Add query checking, formatting and function help for the editors ([`7e7b9106`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7e7b9106ef306cb7034971c4dd144d25fc21e138))
- Add panel expressions, time shifts, comparison and cache timeout ([`7f00e7f8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7f00e7f8651fb0b1c63e2565b625df8e06c75360))
- Add a PromQL conformance report ([`b8cb1ef4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b8cb1ef420f86739faee58c8055f4498ed84aa7e))
- Add the Graphite query editor and starting fields for new sources ([`7ed89614`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ed89614a28e42e8c9cf63f759e70b3a7681a615))
- Add CSV file and SQLite database data sources ([`b62146e5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b62146e5710d2cce4f5b0b1beb4807e4dce74b4b))
- Add the Azure Monitor data source ([`3f6b0877`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f6b0877d90e855ef5b2e7ceef078c254b773948))
- Add Google Cloud Monitoring and Google Sheets data sources ([`39f9248a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/39f9248a38ed8f584c617bcc72b9d7046eb53a7b))
- Add Zipkin traces and Zabbix text items ([`5b81e962`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5b81e96295a0632a2ffe2dca6c86a0653399b71b))
- Add the Graphite data source ([`72cadb1e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/72cadb1e6201fd91c35b94fb01672442d779c437))
- Add the ClickHouse data source ([`5e004918`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e0049185129264a57149ca1a899a55b768aa0f4))
- Add the Microsoft SQL Server data source ([`d24f68f5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d24f68f50eae7f190312871f3823943aeface8ad))
- Add SQL Server, ClickHouse and SQLite dialects to SQL macros ([`4c455b19`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c455b19c59fccbb2ec38fd70d0644c81a1b332c))
- Add the Push Sources tab to Observe Ingestion ([`a95a38d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a95a38d056e4d1f305ad287df655e9cc7d1ff008))
- Add the Write to Observe Flow node ([`0f8f2e3e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f8f2e3ea394dbf399e8909e902ea8da8ea16956))
- Add push sources and Loki, InfluxDB, bulk and HTTP endpoints ([`12410e83`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/12410e8391865d3098d250d1f2fa0e962115879f))
- Add the Databases page ([`8ed31dd7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8ed31dd71142a72289076ce7129e1bb86111e688))
- Add the Databases module: instances, access and sampling ([`d619c841`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d619c841f68d3161cfc23d7c81213c851dbe8e85))
- Add a read-only command allowlist for Valkey monitoring ([`94a7c3ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94a7c3ed2f95197bc58ba2f3bad02f47da33b4f6))
- Add Subscribe to the Change Calendar page ([`fd897ca6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fd897ca6fc0e1d809182e80f17fef06902d05bc8))
- Add an iCal feed of the Change Calendar ([`1c7df16c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1c7df16cee2c83700920614ca892f573f5eaf6cc))
- Add the tenancy module: registry, adoption and audit-mode RLS ([`db40ff82`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/db40ff82d940c3e30d5de09326a66a276b345fc1))
- Add default favourites for administrators ([`4c292dd5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c292dd54071257e9eadaa4cc7c085db06885494))
- Add the Quick Access star and menu to the web app ([`e5cab03c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e5cab03c4a4dec73834ab56be033a7f241f085d9))
- Add Quick Access storage, API and CLI ([`0cc690f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0cc690f6a04ba3decab8e4cf803e323eeb1041b0))

### Fixes and improvements

- Run the parity comparison by hand instead of from a pipeline job ([`3f8c461d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f8c461d183f568eb800dbd50db9f1c72d8c86e5))
- Bound everything a Grafana migration reads from the instance ([`10d95da8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/10d95da81042738aa2092f327e8d5b26a2422564))
- Let an updated gateway's old tokens expire after a grace instead of at once ([`edd7be09`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/edd7be090e5cca3a081e9fa4d438ec4dedab9bad))
- Refuse to drive a Renderer whose DevTools port is open to every or a public address ([`6f36355b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f36355bbd919c6c36ee28a0b2ec2fa13133d038))
- Keep query text, notices, errors and data links out of public dashboard answers ([`15a1bd20`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/15a1bd209f036d558d14bfb6164babba2e8918be))
- List the arguments an Action button sends in its confirmation ([`85e6b48f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85e6b48fc98bf3454f7c0424acfa5252c7716fe7))
- Send custom panel data over a private channel, and stop a frame that navigates ([`b9d326b0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b9d326b0a933b8183891fdeeca177a9c773b91d0))
- Keep Grafana folders when migrating dashboards ([`f15fc56a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f15fc56a3c69977ca4cb03a0f089c8e2dade9d18))
- Update add-ons in place, so gateway changes need no reinstall ([`311512ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/311512ed8d8d7ba39aff22ba539d65cd5f236b62))
- Fix the public page styles and policy details found in the browser check ([`7bd59d08`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7bd59d081f5d818ba065ad094c20118999b3cc96))
- Format observe-panels.css with prettier ([`041ac6d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/041ac6d91e6810198cf71750049e108149715642))
- Show custom panel text in the panel's own text colour ([`64e8a84c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/64e8a84cf8f90625619050ec238ab84bd97121ae))
- Keep wall-clock test budgets enforced only without the race detector ([`f6946df5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f6946df5e8c349822756123a93aae4170b0b6633))
- Fix the Action button and playlist requests, and the custom panel API docs ([`2b70cf1b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b70cf1bcc36f7dd9febba66fed51cbbeda8e14b))
- Test the new panels against a 50,000-row budget ([`5f10388f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f10388f89cd1681871e2296b3901fce3310a772))
- Filter annotations by tags and panels the way Grafana does ([`644c109f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/644c109f5c387ef2806b9acd15e38571c8b44648))
- Run an Action from a dashboard panel's button ([`2b164e85`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b164e85e6d08d7f1628988bf6a73c28e998d538))
- Close the Grafana option gaps in the five main panels ([`60c82b7c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/60c82b7cc66fefd4ce2a065e1ac31fbb0fa5d0d4))
- Size the line chart's left margin from its widest axis label ([`e5f0ef17`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e5f0ef1758fbcfe590209898d281ba6d2671f825))
- a sample request waits for the live detail ([`9f88a2d5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9f88a2d516a2abc18fdd0a6f8273520389feb2d7))
- Classify the Observe tables for tenancy and regenerate the API clients ([`2b16671d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b16671d79e43ac7a2606104415fe4c11dab4230))
- fix the live view test off localhost; scope databases.sensitive ([`7fc075a4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7fc075a4cec7a6e4f17dc8fe8be9694dc367677f))
- Format the workspace page list ([`fa0612ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fa0612ba9714507291cdfe20e5edbec6d087e158))
- Lay out the Query Library's row actions in two columns ([`2dec5daf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2dec5daf64bc0e0036562e05ac2622d52c7bfb56))
- Polish the Query Library and the query builders ([`30fc3987`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/30fc398726a47474bd847b820ab2464182fbe136))
- Accept Compare With in saved dashboard panels ([`358b57fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/358b57fdd252a33e19f6047930fde3b723d88904))
- Group log lines into patterns ([`3c846fa1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3c846fa1ecdf5f786b1896893fa754ed9fe25573))
- Run fuller TraceQL over stored traces ([`381e6566`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/381e6566122e49429cbd2822d223cd493267d60a))
- chart Valkey memory in MiB ([`8a41660d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8a41660d38d4cb8e4328adfd175c1722c067d038))
- read a changed database at once ([`6f6db14b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f6db14b6ef57a02caace0a7e69f5175520717e9))
- Widen LogQL: extraction lists, pattern and ip filters, templates ([`6c6a6a59`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6c6a6a5953ea77a2dc9fe841f0c222e14b4ef146))
- Close the PromQL gaps the conformance report lists ([`a94c847a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a94c847adae282287aebddce3d1d0adc6401fd6b))
- History tab and alert rules in settings ([`1ad5b559`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1ad5b5592e8e424d603d505e272fc0a6f9697458))
- link the pool and dispatcher checks to Core's database ([`a79bca2d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a79bca2d8f578bd421a8d16943b0275de57ac44c))
- PostgreSQL and Valkey starter dashboards ([`3ccf8c5b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3ccf8c5bd59aa4a7ff9bf027b5a34931cba6934f))
- history in Observe and starter alert rules ([`0daeb686`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0daeb68600df707002ec96afc9d62e44ce405338))
- Register the new data sources and map them on Grafana import ([`930deb25`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/930deb25e36d2f328736392c162e849278504282))
- Valkey live view page ([`0c13b4da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0c13b4da937468f0f0e734043cbb6278da3ed592))
- Valkey live view backend ([`24942d46`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/24942d46e38d972ae44e2ea71920a47a32fee689))
- Keep gateway listener tokens within their listener definition ([`081d0d62`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/081d0d6295152d48f980143072be4c673f19202c))
- Check HTTP endpoint signatures first and bound the source cache ([`d79fc5cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d79fc5cfd9a77f2cdc621e4d86252864490eba0f))
- Read push bodies line by line and stop at the record limit ([`2186a8fc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2186a8fc53c3cda1c26f46608596a536e94f373f))
- Point the missing grant notice at the panel above it ([`ffbd048d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ffbd048de52176ee55a593fbd1bccc7d75cc29d0))
- Keep card table captions full width and tidy Push Sources rows ([`0d218c32`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0d218c3255defd4ffb83ed0b926991d3fb25319b))
- Put the query first in the sessions table ([`cc01adbd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cc01adbdda97084069895a1ad22535f9240f614a))
- Keep a slow database size from failing the whole sample ([`ae51ff9b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ae51ff9bb07220bba00c70e458c073d1f4c213e0))
- Describe push sources and automation writes in the API ([`91e1c44a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/91e1c44acb2013a4bdfe82e150f4b1e291d1d8ed))
- Run StatsD and Graphite listeners in the Alloy Gateway ([`1eb9769b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1eb9769bba066c2905d4a39891613dbea596c162))
- Show the Postgres live view on the database page ([`586fe2bd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/586fe2bdd1ca69486dead1b010791c3da7da9950))
- Decode Loki, InfluxDB, bulk and generic HTTP pushes ([`24657bcd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/24657bcdb80bf73c0afa3d301bf04a209bfa787e))
- Read Postgres sessions, locks, I/O and statements live ([`f419566b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f419566b03ddce7b8d96873e65384064fa955bf6))
- Update dashboards and Explore live, with a pause ([`60363550`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/60363550d20de2c0e6889b5559547f78cbfb2e33))
- Describe live Observe data in the API catalogue ([`59c860c2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/59c860c287e18e4fd9f4ef7c4591aa5b650105d5))
- Serve Observe data live at 5 seconds ([`6ffd8a28`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6ffd8a2871598b5d303fd5e0f20356e4126ad8d0))
- Show the subscription warning as a warning surface ([`6e5db9ce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6e5db9ce4f3ee7fcc79ddc8be140d79328dd2864))
- Link feed events to the Change Calendar page by its route ([`2f9be5ea`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2f9be5ea38cb4166e0d7459d473c79f764309cda))
- Document multi-tenancy phase TN1 ([`4b93770d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4b93770d29e09630c6c5956156105859e73470bd))
- Adopt tenancy at Core start and add the isolation test skeleton ([`9fedf75e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9fedf75e5de2896533929fd1c305d5b568acfd37))
- Carry the tenant through executions, Schedules and Flow events ([`2d2c03b9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2d2c03b95476506e7dc2e994075ef79676dc7dea))
- Carry a tenant in contexts and database sessions ([`955d1fc5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/955d1fc558d8b171885afdd9c5ca268dfcbefd90))
- Keep findings of images no server uses resolved after a database refresh ([`d7b67c26`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d7b67c2621d56ed98ff7ec778ef107a512c03616))
- Pin views to Quick Access and edit default favourites ([`98708e92`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/98708e92783f7633c468cf189ad88f1b85fb375f))
- Show favourites in the sidebar, the collapsed rail and search ([`8a8407de`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8a8407de7dacc4b410e2c56313731924574f3be5))
- Use a guide that still exists in the help docs check test ([`e04088a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e04088a9115954ed56a7c9826df675c451949336))
- Document Quick Access ([`524fa25d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/524fa25d2af4d8863437421ca6dd7f455d1919a1))
- Use a guide that still exists in the help docs check test ([`346e3561`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/346e3561906382257c137e94b369d3ec54ac5883))
- Scan every server on a schedule, Daily by default ([`5749c266`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5749c26617c9ce63aa89af4acccaf86da651b750))
- Show what each remediation run verified, in the web and desktop apps ([`d17cfc74`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d17cfc74d7aac46a72b0d0a2539ca3984e030091))
- Say how many findings a remediation run verified ([`d817135f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d817135f974a527687353426de231f87f53f95b3))
- Close findings of images no server uses any more ([`998231dd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/998231dd01bae8352a45092bf6629f62577ba58e))

### Documentation, tests and tooling

- Update the dashboards guide for the sharing and panel security fixes ([`b8628cd4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b8628cd4ac10c68b4efdf987f8ac6dbbcb37148f))
- Say in the guide that migrated dashboards keep their folders ([`172ca76d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/172ca76d4f3c27aa44e86ae90b81af275a904268))
- Document the O17 data sources ([`a66bc400`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a66bc400bb88d69964448140f8a9253bacbfa7e1))
- Document how push signatures and listener tokens are checked ([`394a0561`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/394a05616ddb9f7c9270315a8f61876be3856bd9))
- Document push sources, listeners and automation writes ([`4e60ac04`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4e60ac04528e9966a28a84d813a99cc462d472c9))
- Document the Postgres live view ([`65c64fa0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/65c64fa0e7e3b4cfb4bf51225b4b751f090e7313))
- Document live Observe data ([`d4989b5b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d4989b5b1581b99fa1e5d8320ea27b9d42769751))
- Document Databases ([`32ffe78a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/32ffe78a02b0da89d7652c3f6d9cda56f2fe66be))
- Format the vulnerability settings form in the desktop app ([`8dfe9f88`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8dfe9f882c4c7a1ec05963319443c524d8737c59))
- Add Work management phases WK1 to WK9 to the feature checklist ([`4ddafdf1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4ddafdf13beba851a0d696833cdb85fc5848c4d1))
- Let the undeployed findings test wait out a running scan ([`ef43aa3d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ef43aa3db2a2b79697e93813308dbf4637fc23ae))
- Remove the live acceptance checks from the feature checklist ([`c0c39cab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c0c39caba88b3471e6a89ef38ab5eb0b83bad01f))
- Keep the checklist free of a personal project name ([`5fe67e39`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5fe67e39f70dc985e1bf81077e26f0c4ec1fdcca))
- Add planned feature items to the feature checklist ([`a178a673`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a178a67362b74be5993107fe641458bec2ca4554))
- Restore the feature checklist without naming the products that inspired it ([`11e91e19`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/11e91e198052a0646b8bc980451ddeb50f9da5fd))
- remove outdated items ([`2df8e038`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2df8e0387533c9f397cb98c299ef3879d0886c3c))

## 1.33.0 — 2026-12-08

### Features

- Add Valkey automatically during in-app Core upgrades ([`d4073786`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d40737860ef2d369b2ba19fd72d96ccdef0c35e1))
- Add a shared stacked-cell pattern so tables fit the page ([`32e70954`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/32e7095472e32e6ead2ea93530e26a56d1e24324))
- Add an in-memory page cache that follows the live stream ([`fb3f09ff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fb3f09ffb07d3721b40a06ecf960edb87d5d5799))
- Add HelpTip: a "?" beside each item that opens its help ([`c9124f5f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c9124f5f2d3738db7d9c55f025721834fc42e2d8))
- Add the collapsible sidebar and hidden sections to the web app ([`fdcf1781`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fdcf178124a8cbcf64bfdb086f590246650d71b2))
- Add a cache of each Server's state backed by Valkey ([`835bb900`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/835bb900bf3c001c34015d4863fa4e239e41bf64))
- Add Date And Time settings to the web app ([`1be9b3c8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1be9b3c8475dcbd1b84f9b24a33d101d4d69fb40))
- Add date and time preferences to Core ([`24b0403c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/24b0403c959e172fedeceda6d7c6bd1bb1e2f5af))

### Fixes and improvements

- Say before a Core upgrade that it adds Valkey, and ask for the Compose file ([`4ec38fa4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4ec38fa478cffebbc5960e3fc844f5b4e8271eab))
- Let in-app upgrades add settings to the replacement container ([`1217470e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1217470e5f5866f8b1883ec81d92b125d7d0a487))
- Make the search and full-Valkey tests deterministic ([`a13e5410`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a13e5410c7a0311a86e9d6c2beb5e331fad6835e))
- Place each help "?" beside its item, never alone on a line ([`bb8ed7fb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bb8ed7fbcd9dbb93fcced4df3a72b19b3627e4c7))
- Import pgconn once in the database package ([`2e8329f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e8329f4411e37c0d68b1a497c1d12f50333bcec))
- Let button labels wrap inside phone cards ([`b4ead76e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b4ead76e8b9601e58c81a6b2c6e443d5ef9952cf))
- Break long names in tick-box labels and list links on phones ([`1af59daa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1af59daa83af02077e4c9313490dda3b5c38361f))
- Let Marketplace preview headers wrap as well ([`f7517b87`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f7517b8742eb79c5fe85390947183ea2896b92a2))
- Format As Of with the shared date formatter and add its help ([`487efb31`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/487efb31acc2f166c74eb62798655d7d708eadcd))
- Stack the Subscribers list and let plugin previews wrap ([`df2f1eb7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/df2f1eb77d028b4c1f4e76f388070cd6a87cd26a))
- Stack the Activity and workspace tables; keep Runbooks and Web Apps in the page ([`ff611d80`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ff611d802e3679de8d84433550623b30356c6ed3))
- Fit the notification preferences table in its panel ([`5fbb89cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5fbb89cfac1d0ce3308b011df97dc3d2fc0e92b0))
- Stack the Inventory and Hardware tables ([`9cb879ce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9cb879ce2c39266b2e26c91dc244cb98cec8dcf5))
- Stack the Containers, Images, Networks and Volumes tables ([`f394fab0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f394fab0fd5d4514e5bdd4a8c5ed461560e161c2))
- Show search results at a chosen level of detail ([`ecf316d3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ecf316d3ed7f026f99618c9925d2f4240cbed780))
- Let search ask Core for a level of detail ([`2085d5be`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2085d5be3941decd23648dc7600e86128dfad4bd))
- Put an empty state's "?" beside its title ([`aab9353f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aab9353f59b3e02e054b9af1edeb75379ecbf830))
- Show Containers, Images, Volumes, Networks and Hosts from the page cache ([`b5c8dcde`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b5c8dcde9cce8816a6a648087a33e679fe936af5))
- Convert every help text to HelpTip ([`368a132e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/368a132e9b2a1d81e911fe685253c1c2b80c076d))
- Leave hidden sections out of Needs Attention, summaries and search ([`eee8a378`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eee8a378f13c6ba20622dc73b5ee9dc18781c7ff))
- Read Servers live when Valkey is full instead of failing the cache ([`d45561c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d45561c3b4dbd5829b7d4c4a4bf611b45bc43f86))
- Show the administrator's Sections table as cards on a phone ([`114ba5c7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/114ba5c7b6fa981cc9aabe0840f2dfe7698e4ffc))
- Keep hidden pages out of recent visits and tidy the Sections cards ([`9885fdf2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9885fdf2a8e8b7b7484830274158a5a1fd35f29b))
- Answer Server pages from the state cache and require Valkey ([`dadffb5d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dadffb5d14d804e5577ed3c31a2ac71f8b529d8a))
- Document the sidebar toggle and hidden sections ([`264e9e4c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/264e9e4ceec4c0b57fcda8a6daadff67d644cd97))
- Let people hide sections, with administrator control, in Core ([`d8c6fb64`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d8c6fb64caaa490fbfcc9cd868a598a7710a64c5))
- Run Valkey beside Core in every install path ([`73d7797c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/73d7797c214fa8ace607aa799283527fc67243f8))
- Keep the date format choices compact ([`5ad52da5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5ad52da54cf558d29da8b537372a92c66a77fc17))
- Route every date the web app shows through the formatter ([`276e08b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/276e08b682f78b2a8b2b6e152639ad5f73b5a637))
- Write emails, digests and reports with the date and time preferences ([`378583c8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/378583c8f5f78ec7e8be25f0eac0ce3d2ecc0fa7))
- Load the Networks page and every engine request with fewer round trips ([`bd79a5fa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bd79a5fa8a0948fa66a12d15fcf9ae6089547126))
- Hand queued work to a Server's agent at once ([`826f2a76`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/826f2a76351f6c054778f084648a2c172100f841))
- Raise Core's database pool default to 40 connections ([`e8c61229`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e8c6122905c9eba3a93a76919516996d186aef37))

### Documentation, tests and tooling

- Start Valkey in the image smoke test ([`2bc32baf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2bc32baf0a883747a407fce23fddebb60594877e))
- Sort the search detail checklist groups with sort_by_key ([`56fae668`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/56fae668208fcbeaf305e671537d172aac3713ca))
- Word enrolment counts as the web app does ([`c9999eb6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c9999eb60b8a4d9bad94b94118b27bf52da4d8c0))
- Stack table cells in the desktop app so tables fit at 1280 pixels ([`b6a4e26f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b6a4e26f941e906667df99e25e6f67f7a9d71653))
- Keep pages in a cache and show As Of in the desktop app ([`91498c1c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/91498c1c9e9ab30180f88b1f6e46f843600cdda3))
- Add search detail levels to the desktop app ([`29103afc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/29103afccf4c45010e53d339c1f2fc57cfaa9e5e))
- Add per-item help icons to the desktop app ([`da1db15d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da1db15d445b2eea7cd9982ec149d4b793cc4eb4))
- Add the collapsible sidebar and hidden sections to the desktop app ([`1a049eb2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1a049eb2efbc914fa69953f8ba08a1ed4bd37515))
- Add Date And Time settings to the desktop app ([`1b44e0ec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1b44e0ecbf26b64650472a45f5e0dcb506b06209))
- Say CI test pools open 40 connections, the new default ([`da4c046e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da4c046ececacc0d366fd3b8e0103c583b6924ed))
- Document the per-item help "?" and its guide link ([`6b1370c5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6b1370c5e2fa05abd91d07d1a37fc636458d6c0b))
- Document the page cache, As Of and what still polls ([`d14c1f59`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d14c1f59e6fc6fd7b1b52b2cb05db88dc967a8dc))
- Format the sections server test ([`729f1a6d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/729f1a6d9d16c84be05c6895a2edd246d3c324f9))
- Never evict from Core's Valkey and document how to size it ([`212b9fae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/212b9fae3f91171c5f681e7aca37b2a983a0456d))
- Test that Core refuses to start without a working Valkey ([`fec015f3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fec015f3b9a77f46375cb0cb5b39375d4cb4b8af))
- Document the Server state cache and the Valkey Core now requires ([`af89c78e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/af89c78e47645c2f79e43a166db47e89d32c8c4b))
- Ship the bundled PostgreSQL with max_connections=200 ([`18499068`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/18499068529aeeeea11af05b6919da22fda49bf8))

## 1.32.1 — 2026-12-08

### Fixes and improvements

- Fix three load-sensitive test failures in CI ([`b25789ef`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b25789ef50524968403a78d4ce6fd3e4a89ce819))
- Tidy wording and layout on pages from the UI bug screenshots ([`ed722e5e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ed722e5e955f44675309063f11358aeceb3b4dd9))
- Fix shared styles behind several UI bugs ([`8bcafe14`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8bcafe14a3903f4c5d5daa5434ae1b19d79cb06f))

### Documentation, tests and tooling

- Wait for the listening backend to exit in TestClosingThePoolStopsListening ([`2c8708da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2c8708da3983eed39b18670803641057d122d550))
- Update user docs for renamed controls ([`4fa1a345`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4fa1a34535d53d976015035da4ecc1fa6ab7bcfd))
- Fix desktop layouts found at the largest text size ([`2130a3fc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2130a3fc0e6286d4d3446b8c0852b31c6d6ae236))
- Show desktop form errors beside the field they name ([`2eb1a58d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2eb1a58def54c6908f127d13786975fc695d114d))
- Set the desktop app in Lexend and add Easier-To-Read Font ([`743ec52e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/743ec52ef4ba0ed9fd107acf48facf5425ee64c4))
- Add Text Size to the desktop app ([`e3e4cd2e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e3e4cd2eef450d6316411f153858a18314928b67))

## 1.32.0 — 2026-12-07

### Features

- Add link preview tags and keep clear of phone safe areas ([`5bdcc96b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5bdcc96ba3727fa9c8cb9596af2afe82f1c278d5))
- Add the Help switch, the Accessibility panel and the Lexend typeface ([`045a1a8b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/045a1a8b6e4c9f1f44d11167c7c56a2b77db6c5e))

### Fixes and improvements

- Pin gorilla/websocket to the commit that fixes GO-2026-6278 ([`e8bdf22c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e8bdf22c2b0b8d05193cebbf01684138ee4ce403))
- Upgrade go-billy to v5.9.0 for GO-2026-5597 and GO-2026-5490 ([`054589e3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/054589e3afd9905e80429d33638917e2b814315a))
- Upgrade crewjam/saml to v0.5.2 for GO-2026-6909 ([`4400ac40`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4400ac40179e817812be01497ff5156a12eabaa5))
- Upgrade gobwas/ws to v1.5.0 for GO-2026-6940 ([`257100d6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/257100d6b740c1090fbcbab05e2bf3157c86d20c))
- Upgrade OpenTelemetry otel/sdk and otel/trace to v1.47.0 for GO-2026-6974 ([`baf84dad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/baf84dad28773107676b5ae28ab27a4a8a30cc18))
- Upgrade go-smtp to v0.25.1 for GO-2026-7029 ([`20f57a6c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20f57a6cd619a726b472740604ccb4ec2c4375eb))
- Keep the first edit to a field after its error shows ([`938672fb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/938672fb8875f09284ea7e75d9c8bf01c2e7305f))
- Refuse Stack commands on a restricted Server before reading its files ([`4c33abac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c33abacc8111074bf3f1a825b31ec00f31741a0))
- Open the Automation area on Workspace Home again ([`f7aa95e0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f7aa95e0965a92e055b5d973ce4387ec71274604))
- Let a busy button take a retry as soon as its request answers ([`23747bce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/23747bced62b36a84a834fdf8eae12edb957998c))
- Restack list tables as cards on phones ([`9ca322c2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9ca322c2cf444aee78e07052a4a2b382bfc35fb1))
- Keep the submit button still when leaving a field for it ([`bba840a3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bba840a35c16087adf61b565afe3f557bd1a38a1))
- Show form errors beside the field they are about ([`21ee7665`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/21ee7665107279dfc6c54edccd8192bfbf06cc32))
- Wait for a busy database before refusing audited operations ([`78a855fc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/78a855fca83f5aaff288bdb3862e082998ec9a4b))
- Make System the default colour mode ([`6161a32d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6161a32de5332250be165b6fab45360b93718800))
- Keep Compose commands that only have a timeout when saving a Stack ([`87b67472`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/87b674726785a9aec3ac2be723d20294a54486e9))
- Bring the Help switch and accessibility settings to the desktop app ([`3d904ca7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d904ca7dce2338066cdf193d8427140df71de23))
- Guard where Stack commands run, moves and agent bundles ([`32b710dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/32b710dc5271f7ce7ad198d8e4423681d88e4486))
- Keep an unavailable action's reason out of its name ([`6941c662`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6941c662878f0917a3a258605ea832d092ba8f9c))
- Keep the header on one row up to 1600px ([`9c450db9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9c450db9bb396cf6be49b86187aade9ebe2e2b1e))
- Run a Stack's own scripts for Deploy, Update, Pull, Stop and Down ([`00672099`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0067209966c23897a53acdcb0cef339083156ce5))
- Keep action rows and choices on screen on a phone ([`a5f1a70b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a5f1a70bcd3b0dc8068db30494427a8f4f118180))
- Let the File Share header wrap on a phone ([`4b92e6ca`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4b92e6cabad21981ab38259bb4678d29d087e22b))
- Keep the header on one row and its panels on screen ([`97e53c71`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97e53c71ab2291e3e27f8c195d50c6df5b575c55))
- Right-align the headers of number columns ([`2fd3a72b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2fd3a72bb7363e437e42259ee3c04e81b3934811))
- Take full control of Komodo, Portainer and hand-run Compose projects ([`a5f5b45a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a5f5b45a59d4891373b3b3def83c5f135a735b53))
- Point Stacks at one chosen repository ([`fa4c689d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fa4c689d3746e9910c9b066e6ec7581993721978))
- Bring drifted Stacks back in line with Git ([`cc5bec5f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cc5bec5f8aaa253789e6869e9c86c1f8c742eb6f))
- Show message state with icons and tidy accents, scrollbars and type ([`b2dacba7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2dacba7f55a3c2728a52b5c9a6179c296e01a04))
- Align table numbers and tune motion and loading timing ([`db81e55a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/db81e55a0e04d39888eea3dd489d9ea8a2eb3346))
- Fix the remaining WCAG findings from the design audit ([`b89ed5e9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b89ed5e92d6f55db2d015947e8696c6e2c47d235))
- Act on several Compose Stacks at once ([`c65950c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c65950c9ac291b6e888995fdcd5d8aab95db46b3))
- Cut and hide explanatory text in the remaining pages ([`8e3e9834`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8e3e9834632e0af5c5f0016fedfc982c1d07d5d8))
- Cut and hide explanatory text from Imports through Swarm ([`94f759d3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94f759d35713d2361ca375257b3c8da197627117))
- Cut and hide explanatory text from ACI through Hosts ([`f2d37748`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f2d37748be39c965d5a8df0d706794b62a2982a5))
- Cut and hide explanatory text in the wordiest areas ([`c7e68d64`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c7e68d64227d396eb920946060eb586576c51408))

### Documentation, tests and tooling

- Record the govulncheck dependency upgrades in the docs ([`f4b6388e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f4b6388e76e9208d4b451f7d5929ee9f362f8294))
- Fit two browser tests to the combined app ([`44e60617`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/44e60617365888a06b71847713e8048a4e310621))
- Satisfy clippy in the desktop bulk Stack results ([`dcffe72a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dcffe72adce260508a446b85621668199d3a9671))
- Turn off time-window grouping in the incidents core test ([`3edca786`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3edca78636660f33dda553d2acce723849ff3e67))
- Bring the resources browser test in line with Inventory, Compose Stacks and the Accessibility panel ([`636200bd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/636200bd6cbf624fb22b1ed09eebe04f1840b7c0))
- Wait for container search results through the API before checking the search palette ([`b9e47a52`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b9e47a522a0d9627d4bbdab4b87483348c9a2d55))
- Set Runbooks test hooks before the background loop starts ([`d0c05e68`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d0c05e68f33cd07d7803beb0884807ef61e7cbef))
- Regenerate the desktop Graphite theme for the new scrollbar colour ([`ad0ec6b2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ad0ec6b22096532b5f363dc72e7875401355b0ee))
- Stop the release test reading GitLab CI variables ([`34b2f828`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/34b2f828fa6a4de473e1e090e47ecf6c06035946))
- Give the plugin chart section time for its first handler call ([`2e42f7ef`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e42f7ef86d3aff5ae4d3a6e47a7f5be57250179))
- Bring browser tests in line with current pages and controls ([`3021d6b9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3021d6b99b350cedc8ba688435fe1f9d81070a43))
- Run the webhook browser test against a local Git repository ([`20e55d1a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20e55d1a17c278e6f4acef97ba2e8e7c0be96273))
- Add browser-test helpers for moved pages and a local Git server ([`29adb273`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/29adb2733b2a7f1586bf7370f98ffd4074988adb))
- Match form labels that carry the Required marker in browser tests ([`9dc89bf6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9dc89bf646e11646823a4b883f094b08790ca90f))
- Act on several Stacks and move repositories in the desktop app ([`309a876e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/309a876e22b2080ab3b742d65d969900e1fa53f0))
- Show and edit Stack commands in the desktop client ([`414f6926`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/414f69265a01a80ee4ef2a283f5499053b1d90d6))
- Document the accessibility audit fixes ([`bc1a7b30`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc1a7b306d798ac4b528525594c3ec8f1a0d0ca5))
- Refresh the README, add a contributing guide and commit the changelog with each release ([`a0253176`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a02531767d726665334d8221489d0b1ed5b16722))

## 1.31.0 — 2026-12-05

### Features

- Add each Server's backups and Back Up Now to Core ([`f30d3fb2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f30d3fb265c2b2a8b95abd5687d4d3c35580eaa8))
- Add the WeSecureIt image, Compose file and operator guide ([`e03077c8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e03077c8a4d2de356ddcda52e583a761c0725b70))
- Add the WeMonitorIt image, Compose file and release entries ([`020028bb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/020028bbbc34bfb93a020a3cc1edec6037334321))

### Fixes and improvements

- Give startup table setup and the backup run test more time ([`15d82ae1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/15d82ae15accd74c9317f023360e842ae001b656))
- Reset the website draft before marking its release failed ([`802f4652`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/802f4652dc301810a9566b57dd956146478eb282))
- keep an execution running through a brief failure of its progress check ([`031e71c2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/031e71c2f2a84f31f11691319c8ade5edb329a5e))
- Reduce the Servers page to backups in WeRecoverIt ([`7947918a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7947918a4f91c3ad05a189b8cc8a889180a05e1a))
- Hide parts WeSecureIt does not run from its kept pages ([`41621d5d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/41621d5d831fe47cd12eddffd0870269f4be9784))
- Limit WeSecureIt fixes to image replacement and host packages ([`1d6e472b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1d6e472bbf50f2b15a8630cf3c50501785b0b678))
- Package WeRecoverIt ([`0d1509e4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0d1509e4bbf76b793b0df45d4f9d4df0162244ef))
- Fit the Backups and Procedures pages to WeRecoverIt ([`7f63f922`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7f63f922d21c5aa6fa6cb30a6fcea1e75fd87f90))
- Limit WeRecoverIt to the modules it serves ([`95e49206`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/95e4920614e681d6b22d3d3bb661cc17eb0b2d50))
- Observe edition: hide parts WeObserveIt does not run in the web app ([`10148e11`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/10148e114336aea2a83ed2ec3ea2b01bbab58b2a))
- Observe edition: guard unserved modules and enforce WeObserveIt's limits in Core ([`5f013de3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f013de38ab60185d761008819f9cc56e18b5579))
- WeMonitorIt's pages call only what it serves and use its name ([`ceafd7dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ceafd7dc40e86faed382232adb439565cef5aa9e))
- WeMonitorIt enforces its monitor types, names itself and warns on moving down ([`519fe3d7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/519fe3d798e05a781cfe20946c51150281ce3f71))
- edition shell for the standalone apps ([`8b623fc4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8b623fc41e9264cb4cda602e70ef0769c9e31ae8))

### Documentation, tests and tooling

- Restore the version in TestVersions after its agent has stopped ([`766aefd1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/766aefd159c47e8da8cff6ce4389043eec7a1341))
- Keep the signing key when reading the standalone apps' images ([`011c6a2b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/011c6a2ba61ba6b0c738141ef4ee1f3a982f0575))
- standalone app parity: page guards, product name, WeRecoverIt Servers ([`4f62d39b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4f62d39bf6f04ff864dfe54be002ccc38bd7caef))
- edition shell for WeManageIt's standalone apps ([`9d4ca768`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9d4ca768eb1316b06d420c9563a783cba6d87ce7))
- browser-check parity: Protocols, empty states, quieter loading ([`03335a83`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/03335a837fc38832a6251388c87ecad44ffdf24e))
- Motion in Appearance (System or Reduced) ([`f09fc3b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f09fc3b6b7b19a536e513924bf13387f220cacd2))
- keyboard gaps: menu focus return, Tab order, one-stop groups ([`25b084b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/25b084b60160f1f7cf0a7b5d30d1bb7d9ffe7ba9))
- Weight the kernel and packages remediation tests for sharding ([`1e8d4a59`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1e8d4a5966f00cf80a1e2abbb2c5847d14ce6afb))
- Harden the host remediation tests against slow CI runners ([`b911902f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b911902ffe85073473affe29ecf9158d36685862))
- Server tests: stop each test Core and capture only request log lines ([`a559dfe0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a559dfe0f698ab80d722942bea4e472e4793fbcc))
- wait for the dispatcher to lead, not just to hold its lock ([`26b66872`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/26b668724b8e7f828f5f2e2a3a3fc19bf4860ae8))
- Check edition builds against image-args.sh in the release job test ([`7c923c81`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7c923c8142b75b353fa89542d6677d4ea74d5a83))
- Build the generated desktop UI once in cargo test ([`a49f639a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a49f639a632bca22d2fad305f453a3268457cced))
- Stage scripts/image-args.sh in the release job test ([`d7062c62`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d7062c623873eaa1b7180bd0500b98c975635151))
- Package WeObserveIt: image, Compose file, CI scanning and docs ([`736700d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/736700d0d52e0d63ae49a20694c75f8b166bc3a5))

## 1.30.0 — 2026-12-03

### Features

- Add editions: which modules a Core serves ([`2ae09bfa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2ae09bfa6a3afaad6e400bbc682931eacee1af33))
- Add POST /api/client-errors for frontend error reports ([`a287dc64`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a287dc641c9558b7378d563738d20c2d29301e74))

### Fixes and improvements

- record a blocked resume with its cancellation ([`4f507071`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4f507071352adf84b455818b16c93b75d51827cf))
- compile CEL expressions one at a time ([`58ea0b62`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/58ea0b62d8d18cf34f8ced1c943d137b32c3bbad))
- Status headers and Settings tabs: quieter loading, cleaner scroll ([`cd495f9b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cd495f9b3a1f13582b292a9fa17bf6d0bc724a67))
- Empty states: offer the action that ends them ([`388cb987`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/388cb987a4ea7da3bea9e94a4881bbebe2b203fd))
- Sign-in and setup: Title Case labels instead of capitals ([`4a0311c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4a0311c9c235d91e3fd789c99700db7e4b300a07))
- Pre-paint script: set theme-color from the stored theme ([`0e925f26`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e925f26efd4100ed60f581bb7f783a4819d63c0))
- Finish the move to slog ([`805e2549`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/805e2549b983e8ab1d04d58e7cf8f74d1d7a1f42))
- Navigation drawer: keep Tab inside it and dim the page behind ([`971deef4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/971deef450899db91090b863cd13f2df08e17768))
- drop ambient-light-sensor from Permissions-Policy ([`8ef2fc8a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8ef2fc8afab4d34a2f0a1e0480f5271c0891ab5e))
- Page Not Found: keep the address inside the sentence ([`fba11133`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fba111330d934722f53bb50449425f74037aa76a))
- separate checkbox labels from their descriptions ([`2d9b4882`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2d9b4882d4e6356df35195f7617fbbac67406962))
- Keep client error reports out of the audit trail ([`bb7109aa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bb7109aa42e9312a436fb593a7a5c07117d0cc5e))
- Remove the unused .status-card and .status-summary styles ([`067b1998`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/067b1998b57af4c98c8f4750bd8b1766834ac16c))
- Use colour tokens where size tokens were set as colours ([`c858c666`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c858c666b1354a7c75f4e5c6b2f53695c7300c5a))
- Make Alert Rules' empty-state New Rule a plain button ([`0181ff31`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0181ff31b6b266c093d35f8d1bdba934fadbe64b))
- Show request IDs on the remaining API error paths ([`e6024d77`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e6024d77f000d5a175a6b0ded30d0b9c2492d810))
- Match the app manifest colour, show the web view resize handle on touch, size side panels with svh ([`40f9eb4c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/40f9eb4cbc866bfa75b463c795d59fcd3945417c))
- Upgrade Core to its edition's image ([`3819e707`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3819e707c4e5be5c3bb21a4d7e333b6d50956f39))
- Name the edition in GET /api/auth/status ([`aa84ddfe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aa84ddfed3ff049090566381e7da8108849842ea))
- Preload the wordmark font on pages that show it ([`faefe318`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/faefe3189cfa6ad099c8f9e31b3f6f4b5d49ed95))
- Size full-screen views with 100dvh ([`cc0d8268`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cc0d826858a9e41da28e7ebf56444d4770c5344e))
- Keep decorative hover styles off touch screens ([`c6eedb85`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c6eedb85b44c14da4443fd265962c46e4e9794d8))
- Map every API route to its module and filter the contract by edition ([`da591f31`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da591f31abbfc59e23dfeffac22a934d0202ec8a))
- Apply the theme before the first paint and colour the browser bar ([`d7d6f284`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d7d6f284d4c871c0face7c73f56d9fc6c1c3d1ab))
- Serve only the edition's modules ([`5e948ab4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e948ab444bbd9d4f53865137acc03a8dff805b2))
- Use spacing, radius and motion tokens where values match exactly ([`78ed080f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/78ed080f60dede59b9a9f60b43061e728b6ff87c))
- Show Page Not Found for an address that names no page ([`7eaf35cc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7eaf35cc754076285db27f6c8e721638f8a4d3c9))
- Ask before actions in one shared confirm dialog ([`327029e3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/327029e3f40b8c7a329245b2c22ac200d8554e50))
- Offer the next step in empty states ([`5f7675ec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f7675ecb0f5ab8d6a165059d943b5e283558c20))
- Show loading placeholders for lists and tables ([`a9725e99`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a9725e991e0ac39833fd1d5b58f6b9d826572c98))
- Drop forced capitals from small labels ([`ac5dc82f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ac5dc82f17c79ff97f2e96c89b2d1e42e8bfccc2))
- Show notice states with a border, tint and icon, not a left bar ([`d7a6a5a2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d7a6a5a229f900315650643b122e546478df4d72))
- Let public status pages be listed by search engines ([`3da55c25`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3da55c254509a3dc570871590297a53559bc04c0))
- Show the first-run setup token at any log level ([`88f5a18f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/88f5a18fe5914d50d3ff32b97a3ee3740a544ca5))
- Compress and cache the web app's files by what they are ([`e14dc454`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e14dc454ad8f5ef3e99523a178281649e14e1488))
- Run the web checks in CI ([`9efb24f5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9efb24f5ae7bf7b870341d6409d2cac8667a2a16))
- File Sharing: compare shares by ID when renaming over FTPS ([`29fa5012`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/29fa5012f6c1bc61ac3658fb5fd78a53f70a1d81))
- Keep everything Core serves out of search engines ([`c856bba4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c856bba4b87e91721617774d7d7ff2ed1aab89e5))
- Show request IDs on API errors and report client errors ([`93168a13`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93168a13c0c5918950b2eafd462fc25cf6e3d582))
- Pause web polling while the tab is hidden ([`8556cb16`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8556cb16c3ecfee2951d09f587021224bb4a3d13))
- Give every request an ID and return it in error responses ([`634a4c49`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/634a4c4953cf9303b67e09b5b734a375d5d3d427))
- Log Core through slog with a configurable level and format ([`31b286c6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/31b286c6ccb3fcc168413c2ca128932d440a4e06))
- Load web pages on first use ([`63929b5b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/63929b5b7ec0b6c861b7472d76cd77c1f3c637c5))
- finish three accessibility follow-ups ([`27c4c0e9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/27c4c0e9ec222d9fe3d23193b01a4087be35ab2b))
- File Sharing: stop refreshing a share's access under a running request ([`a1266b17`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a1266b175bdff659b64a718394daf5b45b042725))

### Documentation, tests and tooling

- repeat what failed at the end of a server test shard ([`08b1ecae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/08b1ecae7ff1c352aa7cedb7de578b571d40712d))
- make two dispatcher tests independent of timing ([`6b619906`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6b619906cda59c9bc6fefb25543d0141fe52fe67))
- Request IDs on errors and client error reports ([`75500b26`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75500b26e2342c9a97bbe537a3ecd86aa3e2dbb4))
- notices, labels, placeholders, empty states and confirms like the web's ([`9ac946da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9ac946dab8632a0052f05a5cda77d5f3b7d85933))
- Host fixes test: systemctl's read-only questions are not changes ([`9f145317`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9f145317c8c86be1ffa61c6a27f13b0e136f50ce))
- turn Vite's file watcher off where the setting sticks ([`4ea84ad6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4ea84ad6cdda637fdbde769dcfcfed89112e5b1f))
- load the Wiki catalog without a file watcher ([`8c143c40`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8c143c40b6e7aa5c99bcd326e80bae201a49adf9))
- keyboard reach for hand-built controls ([`23b931b7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/23b931b7c54a633bba1057224c5ad74c987929cb))
- Document editions for operators ([`4f8a86b7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4f8a86b7c250fb99acefa16cf61ca43abecf9226))
- Test every edition ([`94aa5490`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94aa54903867d3c6e3ce25de4a6759445299f28d))
- count only the install's own chart fetch in the Helm check ([`2cb38b88`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2cb38b88172ecea587874a6417c5ef235150e87a))
- steady three timing-dependent tests and retry the restic download ([`9d186a72`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9d186a727b84b825fae72c65ed23a8438473d84e))
- Move a stray root file to _discard and ignore shell crash dumps ([`56f9aa9a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/56f9aa9a22267bb1188d89aaa7c5b339b87cb378))
- contrast, keyboard and motion fixes matching the web's ([`156f9d1a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/156f9d1a98e0a2db795bad3c63f3168846a61d4a))

## 1.29.0 — 2026-12-01

### Features

- Add a skip link, page titles and a keyboard-safe mobile menu ([`9b147489`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9b1474891b951f8fc076415742fd0d1419efe072))

### Fixes and improvements

- Regenerate theme.css without the retired badge and warning tokens ([`0f36b0ec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f36b0eccffcd9ffea302cb900fb116ce41bbae1))
- Honour the reduced-motion setting everywhere ([`e5300c59`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e5300c59b5b6c429136a7c7c193bcae4d271657f))
- Name status in words and give timeline rows a keyboard path ([`037b9a07`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/037b9a072b71b5f1c2b2d85d130c4ef262f0542c))
- Mark required fields and make table wrappers keyboard reachable ([`90add13a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90add13a54632fc41bfd944c1b3c6ad3dc08ba80))
- Use control edges on controls and real outlines for focus ([`677317f0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/677317f019c67d7cb2317551fabfe799b91295e5))
- Give hand-built tab rows the ARIA tabs keyboard pattern ([`c60645a2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c60645a2498c3fd1f2c54dd75c1e664a50ca5975))
- Raise light-mode contrast of badges and warning text ([`96461f89`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/96461f89f477c7ef91d828b1e11c49a1b8ede53c))
- list stuck kernel packages in name order ([`ebbc2e57`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ebbc2e57fbbf7563f5c0bd2316fe6b027ed596fc))
- pickers load at sign-in, so web pages get the chosen workspace and site ([`378be1f5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/378be1f5b812df661aec39e9ec5bb82ecbeb1e37))
- Scripts opens the web's studio in the web view ([`40049c1f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/40049c1fffcdc9f88600fa6392511e6deb232380))
- Docs and API: the kernel-upgrade step and its restart rule ([`235aeb08`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/235aeb08b5478d2063aaae8abea0febab22fea5e))
- Dry runs: check a kernel upgrade's metapackages only ([`daf9af2f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/daf9af2f5be267277fbdeb05deacd8ecab09a2fa))
- name the kernel-upgrade step and treat it as executable ([`eb228721`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eb2287212572dd8ec71d987f69ab6dc4e912adc3))
- upgrade versioned kernels through their metapackages ([`06a22cc8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/06a22cc8f579a88ef71db228ac167a6d23b13ae8))
- restore the arrow in install-packages plan details ([`d11f225c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d11f225c0987ef70305fca82e791059bb8b70814))
- make the run summary one clear sentence ([`345494ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/345494baa23ed8b85e060942d354eab1dc0919a6))
- record package steps that change nothing as unchanged ([`5f19cfcd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f19cfcd1f6b0e56132d20bfe2a5cb75644cd876))
- do not fail a step on containers unhealthy before it ([`61eae1e5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/61eae1e53f6bc347f091c150d9d9af3e1181ba26))
- Name WeManageIt as the CEF device vendor ([`0a8946f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0a8946f674afc27395c01f495d765628fd1f39f6))
- Use neutral names in fixtures, demo data and docs examples ([`6e4a2591`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6e4a25914ddd07fd5c0a2acb2928249a583aad6c))
- Use a fictional site in Websites tests and the design concept ([`6344ecae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6344ecae0da074c34ee3deea1ff4fa99db3c73c6))
- Use neutral names in notification examples and tests ([`fb492ccc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fb492ccc4a59025eee0b8a696c955ffaa8c3d1bd))
- Remove the WeHostIt Website notification source preset ([`8b75abf3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8b75abf3e1cac8b57ac773c7a45e521a9bd302f1))
- Apps native, as the web's ([`3b87c996`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3b87c9960a538f54d6f7a67c47894bf5bd7b900f))
- embedded mode for WeManageIt Desktop ([`c96c1e92`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c96c1e921c0262444a49e7cfafcb18e6966b4009))

### Documentation, tests and tooling

- Document keyboard and screen reader behaviour ([`858c2a11`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/858c2a1174885a02b15e17547d98d1603c530e69))
- Desktop CI: keep only packages as artifacts, put lld where gcc looks ([`d4387e4b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d4387e4bf96707a3a3556b0a4a1f6679cddc2d9a))
- Desktop CI: link Windows with lld, fix the RPM dependency key ([`21060772`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2106077268cd1c0939151fffe0c1645c0878aeab))
- split the UI crate into 256 units so the Windows link works ([`3d599681`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d599681b2a120b8acd78bf19444b31902438691))
- keep the arm64 pkg-config directory to the arm64 target ([`0c93ae81`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0c93ae81dba9144fbead776149a265ab1077ac5b))
- stand in for gobject-introspection in the arm64 desktop build ([`480b5e70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/480b5e70b7afe10b578c98459d7abf468c3a6c47))
- build the generated UI crate at opt-level 1, and show the runner's size ([`5d9268c7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5d9268c7fe30d19fb5625e1af631b939636940f3))
- compile the generated UI crate in parallel in release builds ([`1e867f18`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1e867f1871e94f1eb987d48da40c994ba105a94c))
- give the desktop jobs three hours ([`73778323`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7377832386e6054c2f1c2809cb4942385f3b75c6))
- level the image's libraries before the arm64 desktop packages ([`9eefeb41`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9eefeb415e610dfc5779068f899f0caf0e5ea243))
- README's demo pages without scripts ([`a88fa55f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a88fa55fd07f90ad0d5449f300c6e76ea3ea7aff))
- the app exits when closed after signing in ([`aeadf6fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aeadf6fd1609b029159e3cb5152a2d85ef8cbe06))
- Test kernel-upgrade plans, restarts and the old kernel's removal ([`e4c49ef2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e4c49ef2a98f401d761205ebc90eb72a8d015357))
- Who Has Access columns rebalanced ([`90ab9cc2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90ab9cc2a5bc4e1783d47a905f01a27527319da5))
- platform crate's tests after its last item ([`225ea6da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/225ea6da114c63dfb760ad3c5774dd2576c66282))
- Shares addresses and Protocols callouts, as the web's ([`a964d175`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a964d175a8b02bb6fc9c21d6afb5d23939f0263d))
- Transfer Job callout and fieldset room, as the web's ([`89e6dbb4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/89e6dbb4b08e63b51b8b3e7fbe9fe5639f70a0d8))
- File Sharing header meta gaps, as the web's ([`f60e73d1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f60e73d178a0f2a1915380556d70e7da553747f1))
- document live preview for .slint edits ([`94660569`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94660569b1ab3cc14f7b6f785f243e694a0b16fc))
- format-check the desktop UI crate too ([`ed70b57d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ed70b57de0d5e72997d081e398fdb92334d4c3b3))
- compile the Slint UI in its own crate ([`7a662efc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7a662efc9c8bad8dfbcdde6ae72faa42dad04ab8))
- document the opt-in fast local build flags ([`8b2b281d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8b2b281d66750a5dfdb36d1a2753418269337f48))
- a changed mount as the web's callout ([`5e0bfc21`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e0bfc2196af64c5d5db13ac672d914aeafd2121))
- link-style header buttons, as the web's ([`b481580b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b481580b2d32c8b15cc7248e55936f9b8d450546))
- Shares tab counts in pills, as the web's ([`834a3950`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/834a3950fe68cf950024d6a6593d7c1c3a35ca2c))
- neutral example names instead of WeHostIt ([`40e6165c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/40e6165cedfc5f8d12ab42726ab650d7ac139885))
- Shares Media and Transfer Job small items, as the web's ([`644ee74f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/644ee74fa01e79439c108bd263cf407bd73781ac))
- remediation health, unchanged package steps and kernels ([`d309a587`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d309a587e94c1b6e0893051851338c147162ea5e))
- Test package steps that change nothing, kernels and prior health ([`40b51970`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/40b51970c98a1345304420cc8f73fd799e54ba2a))
- File Sharing paths and names in monospace, as the web's ([`55d0b7a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/55d0b7a97954ee06e412999f860ae805cda597ef))
- desktop's intended differences for Alert Rule queries and registries ([`536daa00`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/536daa0089d6358ae5a486789ef010c68888a09d))
- Schedules card facts three across again, as the web's ([`3625f674`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3625f67425c6e9b9fcaaa9173277320e1e260d2b))
- Host Scripts parity with the web ([`6ae89bf9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6ae89bf905168d72e8016c7041cd4ddbf92e51f5))
- rustfmt for the Dependencies, Profiles and SLOs changes ([`2b9069f3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b9069f396d378f0b4703a0068c3e87ac0718970))
- Profiles timeline as the web's ([`aea21dc6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aea21dc6df0c5f16446351bc6f8cf0e0e574d341))
- number columns, pending accounts and SLO widths as the web's ([`8a4fb4eb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8a4fb4eb9efaaa41337571c995a77808671c22ad))
- Dependencies, Delivery and Versions headings as the web's ([`32f41646`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/32f41646737374418060246c05f7f2bad40134d4))
- icon cells spaced again, wrapping table headings, list crumbs ([`70b31b04`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/70b31b049d4fcb4a4f6f64b4dd691516f652cfa0))
- Profiles timelines without a title of their own, as the web's ([`01de30b7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/01de30b748d89060270dc16905da58bebb57890a))
- Alert Rule query and expression heads on one line, as the web's ([`530c24a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/530c24a985e040b7f7a4c99545122b9df8e957e2))
- small chart legends name whole values, as the web's ([`db0f64e2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/db0f64e2ca845a27eb3ebec91e8c73a682d84960))
- Alert Rule editor as the web's page ([`c5c490e1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c5c490e19afcd4cf61b1f7540eaa317e4c190712))
- Metrics Browser By Label inside the metric's card ([`6b22ad9a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6b22ad9a5a28a94b7d4a43f85c2bee0db116b66b))
- chart axes as the web's: clock-time and value ticks, palette order ([`c643d917`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c643d9177c7c805d609a0aa015190c722c50d6ff))
- desktop Logs, Traces, Profiles and Ingestion as now drawn ([`f8bafe30`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f8bafe30b0cf0327a5ac75bb2b32404131d617d0))
- Vulnerabilities Exceptions actions fit the table ([`00ca4d74`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/00ca4d74d2c34796cb82d50356820a6ad436ab11))
- Data Tables empty state in a Rows card ([`4e7c62b1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4e7c62b19c520a6284385476fa7b94f517f70317))
- Routes names bold and underlined ([`1592b420`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1592b420c027470fc8a2f42621607213ab8c6eba))
- Ingestion Agents table on the page ([`725dc416`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/725dc416373c24fc08628b317470371f32812b6e))
- Profiles Label Filters in their own box, icon-only refresh ([`2e685805`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e68580555f5bfaab02de235ddc0cb915f48ac61))
- Traces service graph drawn natively, roomy rows, light links, Unknown in grey ([`5c73d3d7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5c73d3d79bcb3ac04289251409a33ecc79667bee))
- Logs Browser line options, chevron details and rows as the web ([`85aba5a8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85aba5a8c4a210876792500d2d932652f29a8528))
- chart legend under the plot, dashed series as the web ([`4fed9c74`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4fed9c74ce56d055569dad9c37326936e5a828ef))
- Observe dialogs with buttons at the left and three-column grids ([`59a2b5e6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/59a2b5e62b82485c7b25f0cdd249899b127b0385))
- forms in thirds, buttons at the left, the Time Range popover with date pickers ([`1ff81c66`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1ff81c6645f0218f6ed3f5509a97e634abc9ed10))
- kube components for p22: light, clipped and underlined cells, fieldset parts, log tables, the service graph, neutral status in grey ([`ec19ed09`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ec19ed090deadf8e8d42ba8fa2852461e9b57e27))
- table headings in capitals where the web writes them so ([`0428e9ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0428e9edada3775b306e5b7f0fd09f69b448ce0e))
- Pipelines graph lines, inspector card beside the graph, Measures headings ([`8bb2e15a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8bb2e15aeb289d510eb223aab572e6b5106061eb))
- Connections inspector beside the table, search magnifier, plain hosts ([`f58fefab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f58fefab57494be996e2d6d6deb39a1f24bc6673))
- Data Tables tree, mono values, History count and empty states as the web's ([`d6f40604`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d6f40604f4be8bc494fec3fab147abe08fb0b308))
- inspector cards, tree items, tab counts and the pipeline graph ([`68bfbf0c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/68bfbf0cbe7cf4ffa2710463931b3dbbffccc654))
- Vulnerabilities Findings columns give Workflow its room ([`28ba2210`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28ba2210cc6fa4448679d269ac8fde324ce043dc))
- Identity policy panels at their own height ([`789fedc3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/789fedc3b7cf0b806e758620e86751abbf991c76))
- Subscriber Preferences full width with the Quiet Hours block ([`f7143fbc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f7143fbcd858e662e41b7baf860e4c006835ba41))
- Routes count at the right of the filter row ([`ccf66010`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ccf66010a9fa9920827980422a5a413ccd768409))
- Workspace Home table headings in capitals; sidebar badge in the demo ([`28d53d03`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28d53d031e21886187b27ee61035df8ba706bf5f))
- Security & Sign-In username bold and rules between passkeys ([`997628f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/997628f6e8a944d352250c48ee9c9d4421ed0d01))
- chips, tables and filter bars as the web's ([`4ac92e03`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4ac92e0339cbadc463a5e414cfafc97375e40e8c))
- loading states as the web's (MR 308) ([`a6aa7a8f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a6aa7a8fcb5e213ce84361aca06dc59299ebafba))
- kube.slint lines back in their places ([`f1fbc56b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f1fbc56b9096ff7b7be461209521735479342304))
- Workspace Home invitations and table as the web's ([`0409ec44`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0409ec440b11d46227518a4d69e953e5c7a5cbc6))
- Stacks details buttons in one row as the web's ([`9e6adce2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9e6adce2599727f4ba1d2c03cf89536858db6d73))
- Environment card footers line up across a row ([`e8cc2955`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e8cc29552b96ae97557791d435dcc7621ee084d7))
- Apps item boxes hug their words and badge ([`329b8be7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/329b8be7f3526a3114e14980647e364f6b369cac))
- Fail2ban tables headed in capitals as the web's ([`02cf8a08`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/02cf8a0849cbb51ecd18a54f28ae6f4a734622c2))
- Security & Sign-In in two card stacks as the web's ([`088d52d7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/088d52d70b6232ce92f93c6a92c2fa8a9c29ffb1))
- Servers cards as the web's after MR 307 ([`c53feaa0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c53feaa0f7ceb3837d2c4ffabc6a369a28a33da3))
- Report extraction folder in the code font, drawn toggles ([`ef4d2a55`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ef4d2a554f2ff5e666a2d181634d117795747091))
- Websites paths and addresses in the code font ([`e564de84`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e564de84f4bbf140469fdbfb54a275fa534bfefa))
- Web Apps columns fit the longest name ([`24fdb8db`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/24fdb8db594b63f099ef7845bc390754b5fffbf9))
- Onboarding Report findings and extraction as the web's ([`a00a46d3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a00a46d3ab4cafe9d9857fcf867a4160b5908483))
- Changes and Releases keep the source's key order ([`7a1fae55`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7a1fae55b1c990f37f38f294a687302a49821eed))
- New Share User key labels as the web's ([`247d6e94`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/247d6e9405a13c5b76eb4583be83eaf2822ceb58))
- New Share's Host Management box at full height ([`df2b78a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/df2b78a90ec42e8bba86f193eec17b0176cbe09e))
- shared parts follow the web's sizes ([`fd8496de`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fd8496de7efdd5678276b54d837fecc0e85a18b4))
- Website Onboarding Report native, as the web's ([`efad9136`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/efad91364c6b90e412df36cb722ca686ae1682b8))
- Website Releases native, as the web's ([`1527328a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1527328ad5a61e161b8f76c77388d2046be2d120))
- Websites Sites native, as the web's ([`f5d812d5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f5d812d5aaf9cdf7e20ccdcb02003d91f5f22b08))
- Website Changes native, as the web's ([`98278c7d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/98278c7d51e6ffccd6c0fe3d4fb94ac79961c38c))
- Website Assets native, as the web's ([`696f8117`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/696f8117be5c0ed77833712497760f8395a91853))
- Embed Policy native, as the web's ([`9515304f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9515304f3b80be5d9eedc68953cfcdd7cf3cbd33))
- Web Apps native, as the web's ([`99cdf4af`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/99cdf4af563a17ce4fa0de354d53f9cd4b1f71aa))
- shared parts for the Websites and Web Views pages ([`2f9b36a8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2f9b36a8b7bc5f96a7f7b444f643599e36311f0a))
- File Connections native, as the web's ([`12912d47`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/12912d4714dea0cdb1ef91831f8ad8d142381816))
- Protocols native, as the web's ([`05eb88ca`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/05eb88cadee98bb0a4d45cf3e0968763783733ab))
- Share Users native, as the web's ([`08b4eb04`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/08b4eb0488556cf6be9d5b5d05816790045a8251))
- Shares native, as the web's ([`8406ca3a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8406ca3a6f70daf1d379610a6dd8c99cea9ed6bf))
- shared parts for the File Sharing pages ([`b17db428`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b17db428adce0d938e40ed6de025e1f72351f663))
- sidebar list fills to the Workspace group and scrolls; header buttons' icons from the shared lookup ([`f17d1a1e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f17d1a1eae37325f91d4ed0883737a9807e2ee1e))
- Traces native, as the web's ([`2e7b2938`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e7b29386cc53afc1576a9aedfd719cebb633118))
- Metrics Browser native, as the web's ([`1f2b9f23`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f2b9f23be035ea979ea4e079eff9fd88365a648))
- Logs Browser native, as the web's ([`8d4963b2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d4963b21fe901cc4939968d99fd44181e60ed01))
- Profiles as the web's ([`dc58ce3b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dc58ce3b772e31afec7d2a37d998dddf284e692f))
- Data Sources native, as the web's ([`527d201b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/527d201b994ec4a8fe5ad63e94e48019048742fe))
- Telemetry Storage native, as the web's ([`b1f12ee5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b1f12ee57a3eb7b06981439d606e4e6b4b8d52f4))
- Ingestion native, as the web's ([`37435376`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/374353760c7b12519328a2c185a827fcd69d843f))
- Silences native, as the web's ([`a990358b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a990358bded9a2985e252994c8b7b4f8824d224a))
- Alert Rules native, as the web's ([`ed9a2852`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ed9a285209bc170336003e771d1b1df492421942))
- SLOs native, as the web's ([`91d73794`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/91d73794218334a549daabe8a125567fbdf9e1b2))
- Correlations native, as the web's ([`7e7e6a6c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7e7e6a6cba34fb287e2f7efa20dcc2391d367bc2))
- Snapshots native, as the web's ([`3a6bbea1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3a6bbea11459629dd9187ad201dff3ac85a6d41c))
- shared parts for the Observe pages ([`84097d88`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/84097d88fe5b4e2a0b6ece7055a0f0af95581e37))
- Pipelines native, as the web's ([`49312845`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/493128452f536186583100e29d78589e4bde6057))
- Data Tables native, as the web's ([`efdff2d4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/efdff2d4e707a86f782d3f1e5414f633472eff63))
- Storage native, as the web's ([`c5348f6f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c5348f6ffc2e0f3789b8d83bff06c7b7476ba526))
- Connections native, as the web's ([`c1ed3aa5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c1ed3aa543157f5852873ae9ae361b175a417051))
- Workspace Home, Folders, Trash and Workspace Settings native, as the web's ([`accac636`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/accac636dd1ba39bb96639172b6bcac9703fdc87))
- Delivery Settings native, as the web's ([`45b3f994`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/45b3f994c6137be8acd2bb4fd3d4595e331ce50c))
- Changes & Promotion native, as the web's ([`7ea63115`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ea631151acb331200057bc89c03f6d8bab4177d))
- Versions native, as the web's ([`244b8d91`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/244b8d91abd36b88aefe54c684d28543ad3d7dbf))
- HTTP Routes native, as the web's ([`ab757111`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab7571115b55f4213f13dcf4e0d21f7baab9a522))
- Dependencies native, as the web's ([`0dfe904b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0dfe904b5358b0ad5f4e1a23002b83da4e6d94d6))
- Runbooks native, as the web's ([`d6e301a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d6e301a1aa5b56b0401940052530ceeb922389e2))
- Schedules native, as the web's ([`a6f5cc8a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a6f5cc8aa98723dc078cb5033aadb59154d29687))
- the Automation workspace picker in the sidebar, as the web's ([`608be0da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/608be0daa8ebb613f4b78ede06e53b9b8be1ee22))
- shared parts for the workspace pages ([`6f3190ee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f3190eecd39609166e4db7afdb4f7ac7011de16))
- Workers native, as the web's ([`4e28b00f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4e28b00f286421167acb2a81b095e4467443ceff))
- GitOps Automation and Resource Syncs native, as the web's ([`c4063a87`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c4063a87bc504911b71c84db7f0dd27fef4e58ff))
- Triggers native, as the web's ([`54fd6ba0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54fd6ba09aa5ea3b25af090be9e57d4220a7f022))
- Procedures native, as the web's ([`60579814`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/605798144c2252bbb5980f467f3ba1e5bfa931c7))
- Image Builds and Build Runners native, as the web's ([`0ee4c50c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0ee4c50cf8c96381fbec77c2378e30c31610dc34))
- Checkouts native, as the web's ([`ecca787d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ecca787dd1e17bb9471779f895d693f3a0fb5682))
- shared parts for the Automation pages ([`27d0a5c6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/27d0a5c665947296b1844936356d1a172fb9c42d))
- Fail2ban's ban and settings are native in the desktop ([`77527077`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/77527077ffdb7919446ed04ce217f10019a8b9c4))
- Vulnerabilities native, as the web's ([`eb444ad7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eb444ad728493ab6b5c511924689beeb4beac377))
- shared panel parts for Vulnerabilities ([`85571a30`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85571a30999078c3bc6006305a3f9f888f6838fe))
- Compliance native, as the web's ([`70219f62`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/70219f629311cc3a7f8ef8ccf7f0c9fcfd92e05f))
- Security & Sign-In native, as the web's ([`95a3d511`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/95a3d51142de8cc4b616f813c7722dff34ca3f66))
- Identity & Access Who Can Access native, as the web's ([`0ed48f52`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0ed48f52c1891e72d191b94e86e1fd80aa51166b))
- Identity & Access Security Policy native, as the web's ([`79615fc9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/79615fc9d3a02233f57922e98fad2c2567f4334c))
- Identity & Access Elevation and Sessions native, as the web's ([`20152c14`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20152c14ff6ad8bdf839966b1af52247a722b78c))
- Identity & Access Lifecycle native, as the web's ([`42c7a0d1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/42c7a0d19be4f82dddb4c0da449fcff856c7c70d))
- Identity & Access Access Reviews native, as the web's ([`1e7561d2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1e7561d2625209644f2aecfff0ac95372bcb027b))
- Identity & Access Invitations native, as the web's ([`38f1844b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/38f1844b01259aec50735c482a9a32b920f23ebe))
- Identity & Access Role Mappings native, as the web's ([`7e1e7a6e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7e1e7a6ea561ae91edb313036532e7cfb687b8f4))
- Identity & Access Provisioning native, as the web's ([`e831bf60`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e831bf60aae5064cfba5fb5316436c4181f99b45))
- revoking a permission is the trash icon, as the web's ([`b662e7f5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b662e7f553421ace25a14e9f449c8e7cd104f4ac))
- Identity & Access Service Accounts native, as the web's ([`669e7003`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/669e7003e6cc838eb66614ef2fcfd5d2519ba1b9))
- Desktop docs: role templates are edited in a dialog ([`7478649b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7478649bc34fe2de3e71912d3f8f9e51653e2588))
- Identity & Access Groups & Permissions native, as the web's ([`cbfd2126`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cbfd212627fc262fd74b500596b61433244c0e30))
- identity provider pages native, as the web's ([`5cb07647`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5cb07647a8e2f65353dde2a8fb21ca71a9a3df2c))
- Identity & Access Users and Providers native, as the web's ([`f051d199`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f051d1994dcc320713a8925476fe3f4944c54e9b))
- Fail2ban native, as the web's ([`c2a7f18f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c2a7f18ffa530ab659ba23c012f3a594aa41d7bf))
- red header buttons, controls inside a panel, one-series bar color ([`a2d220ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a2d220ad2fc7282c8d595ab6af17d3a03425d5de))
- Software native, as the web's ([`9b935438`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9b9354386c976f624b08b11bdf5bf3b568ba1b97))
- Subscribers native, as the web's ([`b61c8796`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b61c87968ea340d481cd0622f4503dc0c33f739b))
- Sources, Routes, Add-Ons and Notification Settings native, as the web's ([`75a47878`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75a478783f1cf0b4e2e6dc55276c6f03ae8c2c90))
- chip cells with mono text and a line under, and a second disabled header button ([`bc8063e1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc8063e1e6ce9dad057f2e09d85b4e3f80c6f4ba))
- Notifications pages native, as the web's ([`99b58f0a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/99b58f0a47b04694bc2525dc6f968321abefceb3))
- panel pieces for the Notifications pages ([`d4b80ec1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d4b80ec1bc16082f204833f8efc1ede616d629a1))
- text box, select and check box borders at the web's control-edge token ([`057b667e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/057b667ea0e21e023c9c08c35ebf397fa51521b5))
- Marketplace minor fixes from the review ([`55ded00f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/55ded00f57fd678d40069f8cce12e6e07c806f66))
- text boxes, selects and check boxes drawn as the web's ([`c86293fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c86293fdf5ea616ccc5e25407246791ac7fe19c4))
- Hosts Enable demo on media-02, as the web's ([`bc8eca16`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc8eca16877b90e35cfc21a3ed6bb46f9048dcb7))
- Servers cards' spacing and grey tags as the web's ([`97f40553`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97f40553de38ff71dbefb1b8f85f52ef42b05594))
- Containers' check column and Remove Selected, as the web's ([`ac2ada9f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ac2ada9f5f8af766df9061fd16b245aee3f4ffe6))
- page sections and dialog tables as the web's ([`d8a51b4a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d8a51b4a07658801ca0dc0e1832f232f91e04527))
- Backups Browse closes with its X only; wider repository Snapshots column ([`db1d85d6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/db1d85d6bb01d826e816fa69910d7100e0ad6c01))
- On-Call Override and Test button icons, as the web's ([`5ef774c5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5ef774c502aacbbb055172b54b1ff825b1664ccf))
- finish the Marketplace as the web's ([`59810493`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/59810493d507f4b80917fe9e5886c5ec7e169e16))
- Marketplace as the web's (work in progress) ([`22b5e136`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/22b5e1362030d6ac8ae38815be8da9647ba21dce))
- plugins in each area's sidebar and Appears In, as the web's ([`90a0d6a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90a0d6a1aa7d31f4a38c14f2f7b8cc5229eeddeb))
- Connect an Environment and agent options demo as the web's ([`e19184ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e19184ba73a0d3b248ca92c8c1c1e21e12404246))
- agent option notices on Hosts, Backups and Terminals ([`9899a943`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9899a94326e91584dc51afa9a26a71b5970dd8fd))
- form and panel pieces for agent option refusals ([`5cec9a35`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5cec9a359bf0a7c992c695735af892ad65b19c78))
- Change Agent Options and the New Server option list as the web's ([`e7127981`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e712798140298608305116f036d8aebcb31f7af1))
- form pieces for agent option lists ([`54563da0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54563da0011905126c8c57115be854946eb9edd1))
- Backups corrections from the p18 review ([`06dae659`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/06dae65925a4e43c5318fa5d2b93a69553325117))
- panel renderer pieces for the p18 Backups corrections ([`a360dd7b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a360dd7b189b416e833a764749c8858cdf655885))
- Backups as the web's ([`ab7215d1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab7215d1be490326471849ee34381cc92b299fbd))
- Incidents Overview, Reports, Rules, Inbound and Settings as the web's ([`69ad324f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/69ad324fe80953afce41e635b1df4c8597ef693c))
- My On-Call, On-Call and Escalation Policies as the web's ([`14890c38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/14890c38105683fb9972a30fc00b08d13a55b610))
- panel renderer pieces for the Incidents and On-Call pages ([`d1430846`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d1430846386943017f4636cd858d32c5cce1edd4))
- Status Pages, Status Page Incidents and Maintenance as the web's ([`2c3811ee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2c3811ee301936eb159a6d489585cb677a39a560))
- Status Overview as the web's ([`2f4adc95`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2f4adc958bdf34ffde97f2972f4621c2cc2aa8ed))
- Incidents as the web's ([`a28b12e4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a28b12e478918cf8b1eec565dca86a300fb0bbbe))
- panel pages drawn with the Kubernetes renderer ([`ecdffa23`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ecdffa238a267774e1fa6fa16e7074d1fd9a4e6d))
- Kubernetes as the web's ([`a8dbdb80`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a8dbdb808b765b0e1eadfa1f395a0f0aad49ea79))
- form layer gains inline box lines, legends, check grids, output boxes, facts rows and pressed toggles ([`5e779c89`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e779c8911feda99a52a662a5d5403551a9d9dbd))
- Compose Stacks as the web's ([`d697ca4b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d697ca4bcb7a5aa95c96f750bab1ea998dc49ce1))
- form layer gains list rows, rich lines, tables, settings rows, the impact check and the web's pressed button ([`84321b3e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/84321b3e5783f3cc032279993974b5ab5f3d9be1))
- Service Map as the web's ([`6b48be7a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6b48be7a22157d8373f15d5ebe6010300192f0f1))
- App Templates' Import source as the web's fieldset of side-by-side choices ([`e1de4cc6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e1de4cc654e6ab86eb081518f0fd206b421469fc))
- form layer gains side-by-side choices and a one-row fieldset frame ([`1c260e19`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1c260e19b9115ea64801fb5b43d0b4ebd4a09fc5))
- Connect a Swarm as the web's ([`80dd7b5f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/80dd7b5f49631e576b16a0878710bbdbacfc415d))
- dialogs gain the web's close button; form layer gains two-button rows, Save that waits until ready, and check box hints under their words ([`4c7b1b04`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c7b1b04e05e94f9c3a65593e5c270dc04b0b05a))
- Hosts' Maintenance Windows editor and Enable confirmation as the web's ([`4125de56`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4125de5617327e9c0abc64dd6ac38a693a8d0ad4))
- form layer gains field buttons, check boxes in a row, fieldset frames and a plain Save ([`c9a1408c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c9a1408c72e5b9c3effad2a130b420113e01002f))
- Server Fleet card test expects the browser's date ([`d9cf3f46`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d9cf3f464618283b9eb60de5b1decc217521ebfc))
- Server Fleet cards' dates, gaps and pencil as the web's ([`b47e00f1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b47e00f1030b68a383a0c68e622ceca36a4dea4c))
- Fleets' Edge chip and Access icon as the web's ([`2a57b2bc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2a57b2bcb3c7cbfd92cac0c9879ffd5c9ad0962f))
- Proxmox's Add Cluster under the description, as the web's ([`569c7651`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/569c765168988400d5d5ca287b839e72db7429c6))
- App Templates as the web's ([`3fec57e1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3fec57e1c816b52d828c140856fd7132ee9aef35))
- form check box labels wrap; several-line boxes and the submit button's icon as each dialog asks ([`b28d7289`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b28d7289b7db309f77589c11264fe16dc3fd22f6))
- Containers headings, dates and state filter as the web's ([`4dc90a0d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4dc90a0d102d212b43840f0702a17fdd406cbbe6))
- Monitoring as the web's ([`b983f3a5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b983f3a5adf0b6de07846de867f293a84539d7a8))
- a button's icon sits with its words when the button is wide ([`c7855f3d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c7855f3d79af8edcacfc5cf9440693e4293ae302))
- times in the web's locale format and the local time zone ([`d094e52d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d094e52dc4f8da871c0eb60c7f87785fa96684f8))
- Connect a Swarm, Add a Proxmox Cluster and Connect Azure in the app ([`b5744508`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b5744508a254fafb2f5984c6695d23a0633b922b))
- empty pages unframed near the top, as the web's ([`fac9771e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fac9771e324867ec3b09a610b2d01eb987b5ff8d))
- buttons as wide as their words; form fields keep to the top ([`091f5739`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/091f573951f2c1ef4379fc6cb9fe90d31c45237e))
- Hardware as the web's ([`6200d1bb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6200d1bbbd3f93821d7d261dc6de672afb71f835))
- header buttons with the web's icons, sized to their words ([`8a0fe9de`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8a0fe9dec8cb7a5f22cb50144badb5e7063ec4ef))
- Inventory as the web's ([`ca543f26`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ca543f261cfb5fa1b0513a96aa38a11b0d0a3f5f))
- form layer Close label and wide dialogs; save to Downloads and Open dialog ([`c27f1848`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c27f18484868b6832f121dda83c1c5a0fb45d7b7))
- Environments as the web's ([`54e81bea`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54e81beac5b91af15a8614592b28528ae9631607))
- form layer radio lists, paired fields and danger buttons ([`d7cdd0a4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d7cdd0a47e4a7cc7dbf4ec3f1183cfedba8a881a))
- Hosts and the server Host tab as the web's ([`3cca091a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3cca091a542844f15edd3cfa9cde559dd00917c0))
- Terminals as the web's ([`77265eb6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/77265eb6bbfbf8f9f25a6fdbecbda6159d008033))
- Image Updates as the web's ([`6d5cc44a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6d5cc44a80b2f1e1db4992e1cfd6d949ba7b358e))
- Overview as the web's Operations Overview ([`e19a9bda`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e19a9bda285b24c2d57210222ca7cb7deedab83e))
- Server and Stack pages as the web's ([`e1e1c3dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e1e1c3dca03961c91891f6d67f6bbd42197b4d4b))
- Infrastructure Overview as the web's ([`109cb1f5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/109cb1f5c9ae333047f88f9c5e53df78d841fc9c))
- Images, Networks and Volumes as the web's ([`f5497847`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f5497847eea613e90817e8bc400d3561b69d5a11))
- Containers as the web's ([`b29cdde0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b29cdde0f73b54a930d845d8c6b78f74cf3ae5f7))
- Servers as the web's ([`94825100`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94825100ed598eed2f9470903bf52d53bebd7e88))
- shared metric strip, underlined tabs, section cards; Fleets as the web's ([`db936d9e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/db936d9e86db5e67ac901f9d76fef57c8a767c7e))
- Activity filter form and Verify Chain (WIP p20) ([`e2cdeaba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e2cdeaba10038b35010b76ca4913e074d620d74d))
- Alerts and Notifications pages as the web's ([`4720cbc2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4720cbc2e2d7a1590ddfad4368ac2b6c255c34f8))
- Status, On-Call and Incidents pages as the web's ([`c9a56019`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c9a5601912a0e040832b106a1b216e70c1f7989f))
- the rest of Infrastructure laid out as the web's ([`3accbc36`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3accbc3614897910e288f2d9ad95802b18b77c80))
- Infrastructure core pages laid out as the web's ([`cd2d9ed9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cd2d9ed9af50a869eff3b493e1699f474eb7bb50))
- Integrations pages laid out as the web's ([`3f6e810f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f6e810f487e8e603adbc44275fb8dba93426481))
- labelled filter, compact stat panel, and Servers as the web fleet (WIP p16) ([`457e2351`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/457e2351cabb25950eceee92740bb2c5c7745d6d))
- Import reads a source, maps servers and imports items natively ([`cdb45008`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cdb4500819a408bf70e452b2e811aa1d8a0d281d))
- Marketplace installs, updates and uninstalls natively ([`a64d170c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a64d170c2f38cf5aa7dbd55490c71a2f905e860f))
- name the form rule and answer types (clippy) ([`3190134a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3190134ae97d5dd7d1571106ef47eff5dff1f885))
- shared values and secret backends added and edited natively ([`31d126ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/31d126adc34f9f8ff59d65f49383b8337a5cff23))
- Git repositories, accounts and webhooks added and edited natively ([`2c3b1e5f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2c3b1e5f4688ddabd1b2c28f01504d47d71ee4d7))
- the shared form layer, and Registries added and edited natively ([`b4b26240`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b4b26240c5648d97ed30a16611000fa07e8f795b))
- writes keep the whole record ([`b33c41fb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b33c41fbdd63e2464cce272090d0b983643e4231))
- workspace areas and the web's icons in the sidebar ([`e94a1cd9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e94a1cd927dd268ea382a0598fb6c90536c3487e))
- web pages inside the window, signed in and live ([`c6f93a9a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c6f93a9abf5781fdb448c45abf9a069dcc8730b7))
- the web app's look, from one shared token file ([`874aa3d1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/874aa3d15fccd998e960182aa99f3ec75638ab4b))
- known limits for Websites and Web Views ([`71a39836`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/71a39836ceb24d4db4921d1d4978a937b1938d65))
- Web Views, boards, web apps and the Embed Policy ([`01cdd5b2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/01cdd5b2671288e5add74d4e73241db18eca2eed))
- Websites Sites, with releases and Deploy Again ([`6654f87b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6654f87b06867201923ba88f070002f5f6d62b93))
- Versions side panel with the change and Redeploy ([`1f51cc18`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f51cc188f7046f8784b5e3c238c3f5ad07c8a13))
- known limits for the workspace, Automation and Observe pages ([`a2923ed7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a2923ed7a1e92515e3b84a2e44b67ecf5bb505fb))
- Correlations and Snapshots ([`2e2f4af7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e2f4af75631eb083b2fa909068312cb283cf0fb))
- Telemetry Storage, thresholds, backends and add-ons ([`c14bedaa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c14bedaa86d5adc97dd6d412e24e1cad68f3a800))
- Ingestion, agents, collectors, tokens, scrape jobs and profiles ([`69398304`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/69398304c460e8a07ae6b1131c535c04d193298a))
- Activity, the audit log ([`a176d9bd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a176d9bd7c7a7eb54132267aaa38a116b65f3fdc))
- Environments, with connection, health and restrictions ([`88f2dd51`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/88f2dd51fcaae543f6c477b5e5c7bfb60ced5239))
- ask confirmations as questions ([`6aa8df90`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6aa8df900ab00f054d456cb2ac7695995fa03a41))
- Resources, inventory projects, matches and sources ([`4d49b4c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4d49b4c90898db05dce15f9ed2041e0b9328d4b6))
- Versions, with the change and Redeploy ([`4e0f68e6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4e0f68e606ea8d84d72235e9f04b23702460ed53))
- HTTP Routes and webhook tokens ([`3e38071c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3e38071c7980c1b80a9aeaefcf9a5059463a9773))
- Dependencies, sets and server caches ([`c37ff284`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c37ff28422a954466c874a562e7cad1c46171a3c))
- Pipelines, with models, runs and Run ([`d1c3e997`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d1c3e99756c5eb03805662389ebada83719767bf))
- AI Usage by model, flow and provider ([`c13b7114`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c13b71140abc51332395f950cb8001b4964e3cc3))
- Apps, with builds and Deploy ([`e193e5bd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e193e5bd91fb089be065b9f6d54efdd960f49342))
- Workspace Home, Folders, Trash and Workspace Settings ([`fdf303d5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fdf303d5b29bcc6bbdabdd4cc8d878bd562a10f0))
- API, keep HTTP methods upper case ([`d6c1e864`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d6c1e864841f3c4f06feacf73e941c38ebcc7361))
- Import history, with each plan's items ([`c586a8ff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c586a8ff6dc64302189b0c6aef673b072f23f0e1))
- Shared Configuration names and secret backends ([`e3b2d8f0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e3b2d8f05f3aa5158834e096d598d782f0138dd0))
- Git Webhooks, with deliveries ([`b228f474`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b228f47477b9932d576de4a1c26423e25986a987))
- Git Repositories and Accounts ([`e96bd39e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e96bd39ed663822c8c7c4b41e640867ceb3b77bb))
- Registries, with Test and repositories ([`90b65df6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90b65df651a3386a6006e99590bd1ba2742bb8c5))
- API reference list ([`93b126ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93b126ba32fd57bcc96086112738d2a86ffa3989))
- Marketplace, with catalog Refresh ([`edfe831c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/edfe831cc2eb56da5ffcffbea14344296526b77e))
- p8 polish and the known limits for Incidents, Status and Notifications ([`f1a0dcf2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f1a0dcf239ba444509a1e4341db8c05216b59012))
- My Notifications, Channels, Subscribers and Deliveries ([`faad6e93`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/faad6e9375f3c8a62ef0608b2ee8d4dae4da59de))
- Sources, Routes, Templates, Add-Ons and Notification Settings ([`cee5c1e4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cee5c1e4ad7833e3a9f2c4c70072fc5837e16d55))
- Notifications Overview, Events and Event Types ([`fc24c547`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc24c5472cc6edaeca462873c2be8f4e8b198f7c))
- Status Settings, Docker Sockets and Uptime Import ([`a61c338a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a61c338aee5c565ddbef672adedc2958f5111f4e))
- Status Overview and Vantage Points ([`254a7c13`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/254a7c13e4bcb3705e4f0699f1ec9405ecd2f0a1))
- Incidents Overview and Incident Settings ([`ff963e1c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ff963e1cd8a555bbf96dedde728f2d1d6fec2a18))
- Incident Reports ([`94511f02`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94511f0264bd0f8ea4bfa47de069612f1ae5671d))
- Inbound Integrations, with Turn On and Off ([`d65468aa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d65468aa81f56e92da6ec0229c3becdba0892e55))
- Incident Rules, with Turn On and Off ([`0a453905`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0a453905b16a964c44ebb8c209d6c5be6eaa77ba))
- File Connections and Transfer Jobs ([`ea65f326`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ea65f326b7d9c8d0b71c147cdef49af2a91e945c))
- Protocols, with the File Share hostname and NFS connectors ([`25b0ae60`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/25b0ae6073a64454cc42eb21e76b26d623f6bdaf))
- Share Users, with Suspend, Resume and Revoke ([`f1f4ae91`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f1f4ae914ecf8fffce224a209819ee1bcd47447a))
- Shares, with Revoke on grants and links ([`51cbf375`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/51cbf375007d172917a6a4edae51d6b44cc16ee8))

## 1.28.2 — 2026-11-23

### Fixes and improvements

- busy buttons always say what they are doing ([`a4413e13`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a4413e139242b9ba55c93f2f7a14a1a08381c9f9))
- loading states checked in the real shell - exact-width busy, card skeletons ([`f6df5b21`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f6df5b21876ddadd591822ee2f19f430d81398c6))
- skeletons for loading pages, busy wording on action buttons ([`770a4af7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/770a4af7a47b5c1a71c7480ff963056601ef95fb))
- loading states - top bar, busy buttons, skeletons ([`fe45fcd3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fe45fcd32cb4c0984bcc3ce5a5074e07d1b87052))

## 1.28.1 — 2026-11-23

### Fixes and improvements

- Fix spacing and layout on Servers, Security, Apps, Fail2ban and more ([`2871d583`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2871d58332d51b54009781e4372314650546db5d))

## 1.28.0 — 2026-11-22

### Features

- Add POSIX Shell, Perl and Lua Script runtimes ([`25b764fc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/25b764fc0f6fb4285eefe89e15d866d38727f839))

### Fixes and improvements

- Host scripts: fix security review findings ([`58ca538a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/58ca538ac3f0f13a1f1b245fd7138b8ee59e7f50))
- Run host scripts from Schedules, one fan-out run per occurrence ([`1fcb173b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1fcb173be794defc1642ea900f8bc04570451b0c))
- Ask for an Approval before host scripts run, with Run Without Approval ([`e03893e3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e03893e31c22fa0a66cd2da489edc3bd074a3a2f))
- Run Scripts on Server hosts through the agent ([`e4f4a5a0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e4f4a5a0fc62548992d5bfc50432bffd5ad2ca34))
- Run From Core: safe upgrades, permission check and runner hardening ([`274baa39`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/274baa39034459e900ce2874d5df231695229d76))
- Run From Core: ship the bundled runner ([`6e6cb8fd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6e6cb8fd9c0850072460028d38ecc8ec0db47ec8))
- Host Scripts: fixes from the security review ([`e34a8c03`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e34a8c033271cffc6a0512641bf4e9e9197ccebc))
- Run From Core: choose where a Script runs, with a default Docker Server ([`b2d20b3d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2d20b3d7bc2cba66a93d9ae62ea20eadd2df597))
- Host Scripts option: options command, installer, Connect Environment, docs ([`cc2a6c4f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cc2a6c4fe0048be5d0548d725a201be305d9532c))
- Host Scripts task (host-script) behind -host-scripts ([`9fc9202f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9fc9202f15f5574f7397387d8ec7fabefdaa090c))

## 1.27.2 — 2026-11-22

### Fixes and improvements

- Change Agent Options: the dialog scrolls when it is taller than the window ([`678c1cee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/678c1cee782184afe40382c3a4027ea23e9dda29))

## 1.27.1 — 2026-11-22

### Fixes and improvements

- Integrations sidebar: show a plugin's area as its icon, not a text tag ([`9286ca2d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9286ca2d73d6e002c3b8b8ce64f09c6392e26418))
- Change Agent Options dialog and agent option blocks ([`35c7b52e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/35c7b52ec16e1714d386df8a09194af17383a3af))
- Agents report their options; Core writes the command that changes them ([`90410c09`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90410c09e95de0e4237c4e148aa5acbc6d94a633))
- Plugin API 9: gate area, keywords and new categories; tolerant Verify ([`b2a72ee4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2a72ee4c0ca9726448130fe119e2460d2757bd9))
- categories under headings, Browse by Category, filters and plugin icons ([`f28503bc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f28503bc1917ade23f22ee8d194c4c5364d4df30))
- Plugin categories: ten new shelves, unknown categories as Other, and keywords ([`302ac50c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/302ac50cfa3c83c89725fd1440e1fd84ddc60231))
- Workspace areas: a Plugins group in each area's sidebar and the Appears In setting ([`4be86585`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4be8658550d940ce77974514830290e0675d55c6))
- a manifest area and an administrator's choice of where a plugin appears ([`9a0c99fe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9a0c99fe9eff1bbdfd73fddd8fb346a1993566b1))
- Facts lists: the Websites two-column layout no longer leaks onto shared Facts ([`ce2246f0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ce2246f0d3c9c1fb4aeb1120535170af8d353cd9))
- Plugin tables: an open row menu is no longer covered by the rows below ([`8d1764b1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d1764b1053087584132a17b944f15257affd0c6))

### Documentation, tests and tooling

- Image smoke test: wait for the database over TCP and say why when it is not there ([`c23dfee2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c23dfee2492e96da26fa3592c0bcdf1b6a98d335))
- Change Agent Options ([`04dcd226`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/04dcd226ab89e6abf74af2955d5500923b9a9841))

## 1.27.0 — 2026-11-19

### Features

- Add the WeManageIt Desktop user page to the docs ([`f686f149`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f686f149c719bb557e715d23f5c366a1d3e3be38))

### Fixes and improvements

- File Sharing F10: NFS LAN connectors ([`eea2a8ae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eea2a8ae8e88f4e874fe42dc05df9a63be4a6077))
- File Sharing F9: File Share hostname ([`971d3590`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/971d3590fce75110626d9af85acebc20e18bcc19))
- File Sharing F8: FTPS server ([`86089b1f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/86089b1f68fc6e4702a9b2581be6dc621c5dcc7d))
- File Sharing F7: Transfer Jobs and the File Transfer node ([`882d3972`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/882d397229feb6a9b7d912000f1ac3150f253aed))
- File Sharing F6: File Connections and gateway shares ([`d9d9e5a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d9d9e5a964447ea9844602142210f2a24fe32de9))
- File Sharing F5: WebDAV and links ([`4837070f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4837070f48b03f68069ad7e1e64eed20e352c146))
- File Sharing F4: SFTP and SCP ([`5af15735`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5af1573543bca2c58c211633d06946e65f560ebd))
- File Sharing F3: Share Users and the File Share page ([`93b8bfa2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93b8bfa209aa21c16bdf1eeab6ff6efcc3c680d7))
- File Sharing F2: shares and grants ([`2b683f27`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b683f271888c72602842b4828079d62175dd1b2))
- cancel uploads, download pseudo-files and growing files, RFC 5987 names ([`d9a18019`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d9a18019433f9ba95ecb4745bfdadd9a6f1da810))
- safer resumable uploads, sweep and channel opening ([`bf64cf5d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bf64cf5d6a1fb7868c96ceff58278ea7efca4bee))
- hide upload part files in host listings ([`f847ba3b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f847ba3beb862e2c444b106f549ad21f0858b0d6))
- hostinfo, filechannel: no links for part files, no FIFOs for reads ([`2327ee67`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2327ee6747832f818b826a5e1ee5cf790582a3cd))
- Files tab transfers through the file channel ([`83c591d9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/83c591d99f9555a3c0567e613f2f80f9f9df9a4e))
- catalog the host download and resumable upload routes ([`0be8592a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0be8592a6275713352aac2752798f764b2059d49))
- use the file channel for agent transfers, with host-task fallback ([`58a73f92`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/58a73f92dac9d695e0942cf97f574593a69ba385))
- channel pool and resumable uploads (migration 1) ([`5704a8ff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5704a8ffc23324ec1449a76edd1554dc374bff67))
- open file channels as a terminal mode ([`e469d048`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e469d0480e639183671aa6f46f8f476fda5e3875))
- SFTP over the agent's terminal connection ([`fa583284`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fa5832841d742c96886c2ab7d1d95c2c9f7ab299))
- commit upload part files, hash ranges and export the change checks ([`ce568e0c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ce568e0cd98ccbbb0360c03d8858306d2191c487))

### Documentation, tests and tooling

- Backup catalog sync test: read job states in one request ([`bcc48ab7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bcc48ab78b66c2a094261a9c3e2b7f22143c5209))
- create the auth tables in the file channel test ([`33d83453`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/33d8345356d591a77fe5784887f2aa69b38b8b75))
- Agent packaging: allow lean agents up to 30 MB ([`0db90ad8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0db90ad86f38e7441aa9ba88c1403ee70a3d5c25))
- Cost, with the last 13 months ([`b66a54f2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b66a54f25740580a2d3f7b1b58b0f6c91554d216))
- SLOs, with each one's report ([`1399e305`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1399e305d43f39a4f6e9b8affd4e05faf4e24391))
- Silences, with Expire ([`3e90368e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3e90368eddd691f106987c65a7cf37d5c3b53a7c))
- Alert Rules, with Pause and Resume ([`f194cf09`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f194cf09a718c4cd84b3466fd84cf01743d5f569))
- Profiles ([`8d3e841b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d3e841b537ef31546fe104f07cf5c7ceb0a1746))
- Traces, by service ([`e9c44487`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e9c44487e4380c925470a3274469979d3a6d3443))
- Logs, with lines by level ([`1bf61f95`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1bf61f95a4009b8ce9bab4afa5340c0ac7944eae))
- Metrics, with a chart per metric ([`381b07ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/381b07ed4cbfdfa7cacc7bb3c080a99b0a769d24))
- Explore, with query history drawn again ([`96626b2b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/96626b2bd4ddec84d565e8e79836b04f4e0dd37c))
- Dashboards, with native charts ([`609d9211`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/609d92114a0b0396b2915a4b8b3c287f6eee54bd))
- Scripts, with recent runs ([`a1ca6ba4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a1ca6ba4f6b00a85f8aa9fad88c244f6aa0d5319))
- Flows, with Insights ([`0d7bbe2f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0d7bbe2f034c1be0ac3b0e323439c3f683cb92d1))
- Data Tables ([`4e168b38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4e168b38e5bdd42898b09a447436c59d9819dbe8))
- Storage ([`2aaf3c7b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2aaf3c7ba5e4f3c89f5980b603bdfab6342c2537))
- Connections, with Test ([`9bc6faed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9bc6faed4940015e47f233450e9ce4c5364e8324))
- Delivery Settings, with Git Pull and Push ([`c1606cac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c1606cac4a7ce9ab4c4202b7fb2b4fd75df0b415))
- Changes & Promotion, with reviews ([`93d0e01f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93d0e01f5bde84a75810b5fdb219eb30767b9693))
- GitOps Automation and Resource Syncs ([`37f652f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/37f652f4e5183d49c2cb23f6563e1de7ef1a593a))
- Image Builds and Build Runners ([`2273c757`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2273c757251a13b96d55696498cf5f47db3aef10))
- Checkouts, with Pull and Run Command ([`95960f07`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/95960f0716591f67048374ddc4fce5f5065f569d))
- Workers, with the queue ([`75fa74f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75fa74f67cb7fdbb85db507b194254d61919d5d3))
- Triggers ([`6c566cd1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6c566cd127bcb9d38af18271f2951fe1f6a73553))
- Schedules, with recent runs ([`4e733319`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4e73331981092e6bc2b908cc25772bc769e75d6d))
- Runbooks, with their runs ([`cb6b3860`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cb6b38605193d07df3d88e7c593e86d1376fb5f7))
- Procedures, with Automation workspaces ([`76bf57fe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/76bf57fe85f481cadfaf0cbddf2745d7328e9657))
- File Sharing F11: SMB dropped, documented ([`145895ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/145895ad4d6f1a5d84eb3184f360de02e7482e19))
- Identity & Access, with elevations and sessions ([`8e8d8037`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8e8d80379867deb7b00b0ad8cd8226ea1b14323b))
- Security & Sign-In, with your sessions and API keys ([`dcd87b60`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dcd87b601410f1a8400fdfd3b7f4c6c38794f52c))
- Fail2ban, with Unban Everywhere ([`0ee7c30c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0ee7c30cb30ebf4bb8fa0176e4aeacebb1765d6a))
- Compliance, with findings, waivers, drift and scans ([`4eba3f72`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4eba3f725019ab8a282375f382c32a5c2cfdf51a))
- Software, with where each package runs ([`3d2d9093`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d2d9093cf308b3f09b250ded47ced9703254b1f))
- Security & Access pages from a spec, starting with Vulnerabilities ([`b93a385f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b93a385f4791b2967f54e66a48cfddd0e5e0c232))
- Fleets, with each deployment's plan ([`01efc4ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/01efc4ba32e1897abba96e6a3ab1be01a6534710))
- Approvals, with each approval's form and a check every minute ([`fbebd82a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fbebd82a2e4e9234a8849cd6eef944d368d59e2f))
- the Change Calendar, freezes, requests and overrides ([`025e23a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/025e23a10ab5000baa47432b2af6f229c8c9a68d))
- On-Call, with the week's schedules and covering a shift ([`e943c80e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e943c80ef3b5a076549d35d2f90ea6a656ee2326))
- Incidents, with each incident's page ([`036b9ff0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/036b9ff0171d4dbccedeec0fc21f72f073c04a3c))
- Status pages, incidents and maintenance ([`4cbbb8d3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4cbbb8d33699d45cc79331feacba35505110a75e))
- Backups, with snapshot Restore ([`de7d49fe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de7d49fe917e155caa9d0f5a6e2786e8586ebde3))
- API models for the Operations pages ([`f24c1ab5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f24c1ab5ec98b92299e2f7e3ef4d30e3af70f30e))
- Fix the Templates test race and give the Rust models check its own job ([`d76ccf53`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d76ccf53462fdfef9eb2229da92fa8c29b9cfcaf))
- the Service Map, drawn natively ([`4a1093a2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4a1093a21cfc50bfafeb25335566561a093e337f))
- App Templates and the Deploy dialog ([`5e6c9ca7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e6c9ca722abe1366ea53d5ac8752b946b740e2d))
- Docker Swarm, Kubernetes, Proxmox and Azure Containers ([`0525e312`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0525e312a4b2970cabb12490f8300c19af41b55b))
- Monitoring with health checks and Service Logs ([`bc443e5a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc443e5ac1e4dbce4e420a48904a687e0d37e54c))
- Hosts, Inventory and Hardware, and a server Overview ([`b27a9772`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b27a9772591110c8f231feb17e4c520c30b7f1b9))
- fleet-wide Images with Image Updates, Networks and Volumes ([`20864de8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20864de856462128bfa6d1c48488c3de97b874eb))
- the Infrastructure Overview and the Phase 2 sidebar ([`f7f6c25c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f7f6c25caaf2732af3f143350ea670c4db6a61d3))
- a page for each Compose stack ([`0d7032e5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0d7032e5fbb59936fad621d3575ba8aafb27b331))
- the server page's Images, Networks and Volumes tabs in the app ([`8221fa1b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8221fa1bf0e3819ac85845f6bdb73590c4c5920a))
- List WeManageIt Desktop's installers under a release's Assets ([`5d3d6a75`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5d3d6a75bff0d4e7a0158a30052bb5177b2ceac2))
- the file channel inherits the protected-path list ([`d263c4c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d263c4c934a418ee27b8d28485171cadbf7d3494))
- record File Sharing F1 as built, with its departures ([`07e7ec29`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/07e7ec29cbd2adde09f3a1f5fbdec1deb872dc85))
- test that protected paths are refused through the channel ([`3c8340a7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3c8340a7f0426ef972f5e880a405707bbefb2b26))
- Websites test: use a loopback sample domain instead of wehostit.org ([`1f6b5982`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f6b598245168437870e1ed3a6c7b0d84cd229a1))
- Document the file channel for agent file transfers ([`ae115117`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ae11511736d04f6741ea3b31e4deb29eccbeb73f))

## 1.26.0 — 2026-11-18

### Features

- Add the Subscribers and Notification Settings pages (N16) ([`f6705792`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f6705792141b530399debede7cd0b2350e276ff5))
- Add the Run Flow step card and Notification Event trigger panel (N15, screens) ([`e399b7b0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e399b7b05bb3fb9b48b47f858dd332b02b08a1ed))
- Add the Add-Ons tab and plugin sources and Channels (N13, screens) ([`95d54be7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/95d54be74f2922824f19b2bbb8254e1e4783e9a0))
- Add plugin API 8: Notifications sources, providers, event types and templates (N13, backend) ([`28e1bea0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28e1bea0bc0438f8787f5bab0bf4f9d4f51bdec3))
- Add Digest and Escalate steps (N12) ([`e38ed1fe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e38ed1fe9797f0bd7a1786fccd22a6c2f2957bd0))
- Add My Notifications and the new bell inbox (N11, screens) ([`2b1ce985`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b1ce98531cfe0af1213683349f0403128ba8201))
- Add audiences to the Send step and the Unsubscribe page (N10, screens) ([`ad2d5162`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ad2d51623c31f443a985496c23e34f97a6a76b4b))
- Add GitLab and Authentik source presets (N9, presets) ([`d1de6284`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d1de6284c5ddd429e50c1de761e09475964c229d))
- Add the Templates page to Notifications (N8, Templates UI) ([`9fec0a08`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9fec0a088512180e84d04eea21030537edd9ee47))
- Add the Routes and Events pages to Notifications (N7, Routes and Events UI) ([`33e9a6c6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/33e9a6c6b1805002f3d9d6f809eb6e2b01f8f21e))
- Add the Sources pages to Notifications (N6, Sources UI) ([`c619c7db`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c619c7dbb1b1d1601e7699bc558876f82fb54cff))
- Add -docker-restricted and -tunnel-ports, and say what agent options protect (Security 18) ([`0c082c48`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0c082c4810fc92d815497034c1f0daf4df594a92))
- Add WeManageIt Desktop's first build and its installer jobs ([`45e0aa4f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/45e0aa4f4b9da9c1320e4696a4739a2f00278e4f))
- Add the Notifications workspace with Channels and Deliveries (N2, workspace shell) ([`c052bb10`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c052bb10325e2162bb060bab91addffb96190a24))

### Fixes and improvements

- Docker Restriction card in Settings and Restrict Docker at install ([`9d035dd1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9d035dd141446f5eaa2382823b3783e9bf119399))
- dockerRestricted option for the agent install command ([`0ebc3188`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0ebc31886a599c38727d13b389da93eccc255bc7))
- -docker-restricted by default for new installs ([`e67d932e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e67d932e19f45f06dede4e0ebbaf6dd66d4b2240))
- show which servers run without -docker-restricted and what it would refuse ([`0f00fe96`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f00fe966de3ccf2df00390b27d9b520fb65afd0))
- Verify the signed release manifest in install.sh (I-8) ([`945844cc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/945844cc1f2feee507edf05e5e1091ae2fc3d2e7))
- check Compose files inside archives under -docker-restricted ([`c2445d16`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c2445d16c7c7514fe65269565bb700e3ffc27bfd))
- Pin the release path's images by digest and sign the digests the build produced ([`78bcace5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/78bcace59e76a65ab776876bdf3088573bbf13c2))
- refuse host changes to its own files, units, cron and program paths ([`faa4e176`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/faa4e176eaea9cf2ad80c6b4e751dc9df8df835d))
- Keep the server's modules out of the wmi command-line client ([`04283704`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/042837045e708f22c4ed859b2cb27dffc0866525))
- Mark existing node resources an administrator last saved ([`6954b145`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6954b145e4b204a60b33233ad6ccae4947a69adf))
- Fix three server tests failing on main after the security merges ([`96f3e221`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/96f3e2219f668a03e70bcd6a240d75c9a013bcc5))
- Record WeManageIt's own events and add the Run Flow step (N15, backend) ([`21da105f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/21da105f07bd6a9eee66f9025e528eb261560413))
- Put events in the inbox and keep preferences for everyone (N11, backend) ([`37e43b0b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/37e43b0bad83eb9cebdd157bd0c77c6b7ffa933a))
- Reach subscribers and audiences from routes (N10, backend) ([`38cb9441`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/38cb94416ad6267446f211d2bb0ea00a88ae9229))
- Core passes WeManageIt Desktop's installer through from a private release ([`ef371eed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ef371eede4c09dfdd0fe40b586daee3febe7d727))
- Core passes the latest release's signed manifest on to WeManageIt Desktop ([`25eda9d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/25eda9d0bddfb337eddb1bd270a06ad1e25e5ec1))
- Write what Channels receive with notification templates (N5, templates) ([`ff5a9aca`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ff5a9acac52095185989dd9fd26f33d3d5433102))
- Route notification events to Channels (N4, route engine) ([`9059e8a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9059e8a92434480cb045372d40c86c82f0b70990))
- Check enrolment names and keep OS-update tasks to installed packages (Security 18) ([`57831505`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/578315055466207dc45e9c3edd921e9992276189))
- Reach unconfigured image registries only through the probe guard (Security 18) ([`57306fe3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/57306fe3d562dd8a71212ff83fc76e2f49c26bc5))
- Limit agent requests before their bodies, and fix install.sh compose quoting (Security 18) ([`684b09f9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/684b09f99cf442ed2598be1a6dab7384b0ae99d8))
- Check log reopens and allow log paths from /var/log only (Security 18) ([`29cc4a8c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/29cc4a8cd3e260330ff5330db29beda069431bb1))
- Verify artifacts before use and sign trust answers (Security 18) ([`fe3c0197`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fe3c0197f4b5d27eccc162e1039299ca4f21b1f7))
- Accept events from webhook sources (N3, inbound sources core) ([`4936130e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4936130ed6a898a86720ec552b0d8cf39aa3dc91))
- Raise vite to 7.3.8 and fix the web app's dev-dependency advisories (review 2026-11 I-13) ([`0dce783c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0dce783ca39b73d5443b822fa29c934ce6ffb1dd))
- Check who chose what runs, not only who it runs as (security 16) ([`b736c948`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b736c948e8e352c9f5ce7f1b60eef8f004ba5663))
- Let WeManageIt Desktop sign in through the browser ([`e2a181bf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e2a181bf160260a56e66d775c5b7f9d988275c2c))
- Close audit redaction gaps, guard outbound requests and seal trigger tokens (review 2026-11) ([`f4a7b6fc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f4a7b6fc969f0f6f13a19095b819aa5cbbbc2e8a))
- Harden sign-in, directory linking and key revocation (review 2026-11) ([`6848473f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6848473f78d4c393a7dd7caf3e474f8a9df1b279))
- Close deploy-restriction, Helm and Kubernetes proxy bypasses (security record 17) ([`e437068b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e437068bfe86b863508e9571ed126a0e12eddb3f))
- Keep workspace scripts and resources away from Core's own secrets and database ([`39c68238`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/39c6823869cad3c3d5da18625a39deaf04d0a3c2))
- Record every alert change as a Notifications event (N1, engine foundation) ([`8aaa8ffd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8aaa8ffd20f114157905a51f42d8d24202356525))

### Documentation, tests and tooling

- Fix two failing pipeline jobs on main: flows test on Linux, Rust client check ([`46a48e63`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/46a48e63e20a0da69da2a19a6be323d7d21d8227))
- Record Kyle's approval of the File Sharing design ([`58edf96a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/58edf96a7cecc8493f73bb2d1b136b2ebf632b9a))
- Add File Sharing design (proposed, not built) ([`ef38e26f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ef38e26f998a9b45e2c21af73ebdb325cc6cee52))
- Security 18 follow-up of 2026-11-17, agent setup ([`b3787a0b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b3787a0b749abfa512dd8d8f35d28f28fa412498))
- Document the installer's release signature check (I-8) ([`d42a5a78`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d42a5a78a0ea68f7ba0760de4b41577f42f65707))
- Security docs: release path follow-up (L-19, L-20, I-14) ([`b58a1506`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b58a1506e2eec2f5e5935e6972a98d355befe238))
- Copy one Linux package of each name into dist/ ([`78abdd8c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/78abdd8ccb71dbb9c8bec2da4faa2823d516aff7))
- Install desktop-file-validate for the AppImage build ([`4329c85b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4329c85bebd2fd4fd3e5cd1bc10cb0325ec1af57))
- Copy the Linux packages from wherever this run's packagers wrote them ([`97cf465b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97cf465b9d5dc474c662fbcb3cb64baf8836488c))
- Point cargo generate-rpm at the app's folder ([`8554a398`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8554a398ed97e5a59da3a58eed46bcc7ff1e07cf))
- Find the Linux packages' icon where ci/icon.py writes it ([`4b745536`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4b7455366f15030a9a58654ddca79468969bee76))
- desktop-check formats only the desktop workspace's own crates ([`be085aa2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/be085aa2f1168e4b8a39daeec7d43db0888f0058))
- Releases publish WeManageIt Desktop's installers in the signed manifest ([`78c4da5a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/78c4da5a4f96b440e31fd16b123ba1675546c2e0))
- theme, contrast and density, from a new account menu ([`f1ac9315`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f1ac9315fddad63b4be2934a52afbf86f523e419))
- Ctrl/⌘K search: the top bar's box and its results ([`d26d8e3c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d26d8e3ce6348a3c54f7fd3db94ddde828e662f7))
- Desktop updates come through the signed-in server ([`a05f7872`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a05f7872826d4828bbebd9595a58210af6bc4391))
- Desktop README: password sign-in, updates and the new demo pages ([`d789c5bd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d789c5bde49bb0eaa03a1da6d61ee5649bc0b6bd))
- App updates: check the signed release feed, download and verify, install on quit ([`9209697a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9209697add05fe06a27c4cf7c029447afbb3289e))
- Sign In With Password: user name and password, then an authenticator or recovery code ([`8494ee94`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8494ee94dc1797118628c6b9bbaea50befa82b47))
- Terminal tabs, viewers note and footer (mockup 08); Ctrl+Shift+C / V ([`af177ce9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/af177ce9a8fbb39aee2a36e12883c4df6bb4073c))
- Add row menus, alert buttons and Add Server to the desktop app ([`e4867316`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e48673165c50b5764ba329899d6245ec1c6b231e))
- Fix layout problems the first local screenshots showed ([`f8279e70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f8279e70014682e7735f53a69735c02e897190d0))
- Make the desktop app build, test and pass clippy locally ([`b558d535`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b558d5351ae3eecfe70c991e757463bb5667ad0c))
- Add the server switcher and notifications bell to the desktop top bar ([`e634057a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e634057af9b94a7c46866783351c05f96f348b1a))
- Add the desktop app's server page (mockup 04) ([`68b7449b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/68b7449be0e16106a63a67c55af82e05e5ecb591))
- Format the desktop crates and fix the Ctrl+\ byte in the terminal ([`90f9f455`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90f9f45547b57e738aa557bc85fb15c524ca0bab))
- Add the desktop app's About page ([`1c614acd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1c614acd4496498c645b487a73c1adb104f2169c))
- Add Confirm It's You (step-up) to the desktop app ([`4c0aaa12`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c0aaa1287bc8424956bbd092c1402e87795ce66))
- Show new inbox items as OS notifications in the desktop app ([`bc6c594e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc6c594ecd64c0108c9b3e9447837c8f3a83429c))
- Add the desktop app's Compose Stacks and Overview pages ([`654ad2b4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/654ad2b4e26987e48f54bf20bdaae32977ad84db))
- Add the desktop app's Containers, Executions, Alerts, Notifications and Terminals pages ([`3829fa29`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3829fa290b466a4dd7fa95fd107ac628cf55ff5e))
- Keep the desktop app off the generated models, which the runners cannot compile ([`cb56a2e9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cb56a2e9989d5147df9e2ff158aa3d1450125f83))
- Start rust-client at once; fix the desktop build's accessible roles and memory use ([`0b47245c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0b47245c27b0c2c817fdd5149cbe70ddb5df0422))
- Record Security 18: agent trust ([`e69740bf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e69740bf6b719cde2830e538940c78eb6121fd8e))
- Let desktop-smoke take the x86_64 build from needs ([`fd9fa96c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fd9fa96c350b99b8973c31ff2abb719c04c9159c))

## 1.25.2 — 2026-11-16

### Fixes and improvements

- Centre the month label between the Cost page's month buttons ([`9050998f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9050998f9fa60fa3a41b24e2415333219fa8c785))
- Fix spacing in shared layout primitives ([`ce3e37b8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ce3e37b8285e61f9a702136667dad4b4826ec185))
- Fix spacing on the Fail2ban page ([`3e712ce4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3e712ce4d139aba24918447321322023aa9e625d))

## 1.25.1 — 2026-11-09

### Fixes and improvements

- Show read-only text boxes as locked, and mark read-only content fields ([`e3ebdcb8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e3ebdcb870c3e9628f82d9789d4487d0944a3e92))

## 1.25.0 — 2026-11-08

### Features

- Add the API contract for a listener trigger node's state ([`e2d083b2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e2d083b2195368f3d8d477a7ee01d5ae70c855bd))
- Allow *.domain egress for Core-sent requests, and a plugin OAuth2 token header and token fields ([`496d8e95`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/496d8e95ea7fcb662ac82fdf0a54af682ebebc79))
- Add an OAuth2 token prefix and data-centre hosts to plugin credentials ([`edecf8ee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/edecf8ee478dbe97e6d8378c21076f837a97295b))
- Add a token exchange step to plugin credential types ([`15b3d8e9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/15b3d8e93c5b4d2a324dcadb83adebe69a57ad38))
- Allow Basic auth with an empty username ([`0a5e7377`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0a5e73777be37bd0524d563360d56bcdc173a2a5))

### Fixes and improvements

- Tidy the Backups Repositories tab and make it live-update ([`82006428`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8200642860e27060269a6d212920323b15c50f60))
- Use standard buttons for link-style actions ([`4f3a802d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4f3a802dca0e43e8bf3d6f032ce8fd56d36f6429))
- Keep a request's JSON Content-Type when pagination sends its cursor in the body ([`c820a10d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c820a10d9be93cf3a4a75b516767701fdbda957b))
- Send node request text bodies as text, and keep a Content-Type the request sets ([`7821726e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7821726e8fb15e68f47e22112d3b1e3ebc1bfc85))
- Read catalog indexes up to 32 MiB ([`0f5abcb8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f5abcb8676de0a807b83a3fc89cab4b00d52c26))
- MQTT node and MQTT Trigger ([`842b0a8c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/842b0a8cd26a8075e93f652993e4ab7d19d0a0b3))
- Sign plugin credential requests for AWS, Azure and Snowflake ([`1836ed67`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1836ed67b1b4bd1705c01e33a1548c1c116dafae))
- RabbitMQ node and RabbitMQ Trigger ([`3794eec1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3794eec129fe00e174b753dcfd56fbe6cc1d2132))
- Kafka node and Kafka Trigger ([`8e36253b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8e36253b719b40edd6466f9f3c44a2655e8a7624))
- Fill plugin OAuth2 scopes from a credential's fields ([`768ab3f6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/768ab3f65f74af3db860471cbdda2cc2c95d3f55))
- Build plugin OAuth2 addresses from a credential's fields ([`5c80bdb9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5c80bdb97ed882c671515f92ca4e2839001158d9))
- Oracle Database node ([`72ecebb0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/72ecebb0d145129d732407e9ab0703d8a951edce))
- Sign plugin credential requests with HMAC or a JWT ([`29027512`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/290275122ada8276dc33e9406099d8b8b1f03cb0))
- MongoDB node ([`ab31eca5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab31eca59be871d2f1adfe2ab654811a30090126))
- Postgres Trigger (LISTEN/NOTIFY) ([`7617a1c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7617a1c33ba91eae48b5a83bf5343ab81e94ad90))
- Redis node and Redis Trigger, with listener triggers ([`0fb60c27`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0fb60c272b954de7fb06a1bc1262789ac9395756))
- Let a credential type add a secret as a body field ([`e0a901c5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e0a901c53df1189d4697e2f35712edd1ae2060cd))
- Let credential query parameter names hold underscores ([`3eaea2e2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3eaea2e2a502ad8a652cde994583d2e591a8d348))

### Documentation, tests and tooling

- Say who may read a listener trigger node's state in TestFlowPermissions ([`6fb1443d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6fb1443d98bedf44756cd24ad35f7fd6e5d1fe96))
- Note the new credential auth types in the API 7 design ([`bdb83082`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bdb83082fd8189bf9d7d2ac30a2f102ee778b806))
- Regenerate OpenAPI and clients for the new credential auth fields ([`7142305a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7142305a2fb26194e2e22fa5b157e459eb66268c))

## 1.24.0 — 2026-11-08

### Features

- Add the Files manager: change files through the agent or over SFTP ([`20063edb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20063edbe6f806f4c6ae40035c7916c40fff6dce))
- Add host file changes to the agent and share SSH login code ([`49f2f63f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/49f2f63fd64e3c1bac11f6c3bc5a2ac426f71f23))
- Add --system-roots to install commands when Core's address is public ([`e7108114`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e7108114ea3f70af09fa05b4c63f31d3684b04d3))
- Add Test Chat to the Builder; share the chat view with the hosted page ([`af4bbb42`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/af4bbb42ed6186024e850f8c70dce72b5f51361e))
- Add the Builder's test-chat endpoint for Chat nodes ([`ab8759e5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab8759e5d46ab15e8e430cf93d3d6391d0f68131))
- Add the Schedule node and open Flow areas to workspace members ([`0fbcadcb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0fbcadcbc1b194712e137e3d1821f102bd54c14f))

### Fixes and improvements

- Build release images one step at a time ([`02f9d242`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/02f9d242e7bb8c8b9908d5197d7ff6cb0dfad195))
- Copy the Builder's shared test fixture into the web build stage ([`e6880379`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e6880379b6f9e89edad23d25a3303417acd49126))
- Copy the flow node docs into the web build stage ([`9438be1f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9438be1f1d8a12aa35dec367b2822392e59b6533))
- pull images of services that can also be built ([`a8ed490c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a8ed490c6a341281c85f888b89d0d7eac81864ac))
- Builder testing: browser and unit tests, docs; no nested forms in the editor ([`09d38a6e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/09d38a6e1024b9b65e7cb046b1c64a6f045a75ff))
- Flows Builder: command bar, F2 rename, P pin, cURL import ([`491fe3c0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/491fe3c032f940a3cfcba0af5183eab40436eb7e))
- Listen for Webhook and Form test events in the Builder ([`2d6f287f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2d6f287fb4bc0f3a46397049f77aa0a64aace25d))
- Mark changed and stale nodes in the Builder; partial runs reuse the shown run ([`5164b473`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5164b473ca8a90550a2f436b2f0ee19c73ed7d49))
- add SSH, SFTP and Git nodes with an SSH Credential type ([`95ae5229`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/95ae5229c93e2caab533e11bab7c543bc71fe50d))
- AI Agent JSON replies and token budgets; XML, HTML, Markdown, JWT, TOTP and Compare Datasets nodes ([`e6a6f455`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e6a6f45522dbe3498a419c3ae0c68fe925b0c915))
- Re-run only changed nodes in partial tests; Form test submissions ([`3ab58b1a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3ab58b1ac1349456e7e20eef77a01e38354aaae3))
- keep file answers of declarative plugin node operations ([`6a1edd70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6a1edd70ab36963ffc2238648675ec67bf12ad2e))
- Match the Send Alert and MCP docs to non-admin Flow owners ([`aa6db859`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aa6db8591673779a7f897616e67278fab08ee44c))
- Document the RAG nodes and the move to pgvector/pgvector ([`b8c04dab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b8c04dabf13e369b01283ff06bb2aeea6668a2d5))
- Link each node's reference page from Node Details ([`3b4f32e2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3b4f32e27c1d69eb75f2ed42d61552081c6ba4fc))
- Document Flow insights and update the AI, plugin node and template docs ([`2574e41f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2574e41f11ea3bff78bd3c8aa6a4398099d94ac5))
- Label the Core node group in the Builder's node panel ([`ab941c90`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab941c90eda38c8a76132e9c748e8d17b1d19056))
- Show the Flow node reference in the Wiki ([`49f3e8c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/49f3e8c38c8293e11fc244677462a5abb4098672))
- Correct stale help text in the API spec and add-on pages ([`ddab5752`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ddab5752b8449bf37150d8b7f8285a6ee589d75f))
- List Cost, Live Updates, Teleport and Fail2ban in the Wiki ([`6bd9273f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6bd9273f4ee344314e153b3359c1f029b1540a78))
- Publish each release's Wiki pages to the website's docs ([`d6a63ed8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d6a63ed8c65a4af1c30daa19d817db1c3d8feaac))

### Documentation, tests and tooling

- Lock the fake registry in the updates refresh test ([`b64bf187`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b64bf187e7f96a1daef4cd3018ae15618c47a08a))
- Cap the govulncheck job and cache its modules ([`6223aa2a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6223aa2aa0129004b3589b49ec3b834753062f74))
- Mark Automation v2 as built and map each MR to its docs ([`a1bc4dc2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a1bc4dc23b5b0a4b898ab5ae32bcd7343c192348))
- Add the WeManageIt node pages and correct node, Credential and route docs ([`a274e2f9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a274e2f95ba87b72767fbd2977c47194b7745def))
- Bring the Flows, Builder and Executions docs up to the merged Flows v2 ([`4ebafe9d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4ebafe9d225150e909a85f7df010db0e165a9361))
- Bring add-on, Observe and operations docs up to date ([`042721b8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/042721b8cefedcc12da7a76b58342e30aa3ca61a))
- Document Fail2ban and bring infrastructure docs up to date ([`3df31ceb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3df31cebb1b8432c52c05a4a485e6e69d1039b7f))
- Fix Settings paths, variables, rights and the README for 1.22 ([`445e25bc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/445e25bcb8198934d151cff60f4f04c98936fb5c))
- Mark the designs that shipped in 1.22.0 as built ([`c39ef49f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c39ef49fb0bfc7c540873bececfcaf4b3dbb9641))
- Remove an unreferenced Environments spacing screenshot ([`7e2c95ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7e2c95ed841eea6ac57e9d7963444fe88489120e))

## 1.23.0 — 2026-11-06

### Features

- Add Build With AI, Fix With AI and Flow evaluations (Automation v2 MR 18) ([`ee875f92`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ee875f92780cfdec691314e29bd7febb0ce26a8b))
- Add the Flow binary data store and file nodes ([`e24c95cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e24c95cfd6dbe37389f1ac17f4a5a6473c357568))
- Add the two-browser co-editing test and document co-editing and Compare ([`28dba253`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28dba253a47af9bca0ede4621361d31ad7351cdb))
- Add the Executions drawer, per-node timeline, Copy to Editor and run search to the Builder ([`81e2bc77`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/81e2bc77b2b13853d3869b32f65bd600fa53bb2e))
- Add the shared Flow document for co-editing ([`92db3879`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/92db387958ef9be1df27a2ecb0eb3d72ef697dee))
- Add Executions v2 backend: automatic retry of failed runs, an Error Flow, and run search by data ([`a5cf34c8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a5cf34c85202f6b69faa77f5158687b709672b26))
- Add the public Form page, show Flow-owned routes read-only, document the new endpoints ([`88efa6cc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/88efa6cc29d40cf2431342e664b376eff1e214af))
- Add Webhook, Form and Respond to Webhook nodes on managed HTTP Routes ([`cd4d54b0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cd4d54b085c743b1abdcc3bf3671abb49cd9c3b2))
- Add the node details view to the Flow Builder ([`68c7e76a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/68c7e76a97d0bf282ecacb8e6f2656026ec2850f))
- Add the HTTP Request node and Flow egress settings ([`4533ff61`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4533ff61a221c6c5d302b5c4c08edf61f2baa5fc))
- Add the WeManageIt nodes and WeManageIt Event trigger to graph Flows ([`5914cee5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5914cee53d17d9d266e71f165f90995b8e0186b9))
- Add Automation v2 core nodes, part 1: conditions, data nodes, loops, waits, Credentials wiring ([`3f6c4038`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f6c40386c3c1480db2e760b676f3772c1580fcf))
- Add the Flow Builder canvas, and rename Builders to Build runners ([`ca8c48a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ca8c48a19f61c72c96a05b2ac42b95f0bb03c106))
- Add Expressions v2: helpers, dates, limits and autocomplete for graph Flows ([`9004b58d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9004b58d964424b32a76866aeaaa354b279d501b))
- Add graph Flows: a DAG engine beside OpenFlow, with items, Merge, node records and conversion ([`e9cb26d7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e9cb26d7a8d83afab9d4d347a4022b83ecc2d82a))
- Add the Credentials tab, credential picker, tests and docs ([`8210ee2c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8210ee2c0ad97abfd40f0f30d4a347040af48af8))
- Add Credentials v2: credential types, OAuth2 and egress service ([`5d2f71f0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5d2f71f0d4076900a95e8f613011dda3c9c6491b))

### Fixes and improvements

- Fix the evaluation data race and rebalance the server test shards ([`bc79068b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc79068bf0cdc902a93ee01078911d5d7313181d))
- Fix four Automation v2 bugs found by the docs check ([`de47ed5b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de47ed5b011a07a80d1d42d2b970059f9b4fe9f8))
- Show an older If node's Test With mode as expression ([`4e9e7087`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4e9e7087adbb9de1417f361d5773af2cf3b80f1f))
- Show older If nodes' expression condition in node details ([`f5fca8a6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f5fca8a60365bba60f93e1f333ea6aff976f515f))
- retry creating its tables when Cores start together ([`2dbcc06b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2dbcc06ba1ad32ace5b59202ce918750a48d1d44))
- Move Core's bundled PostgreSQL to pgvector automatically, with a progress page ([`04e864ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/04e864bac9f37d51bbac703fb47685da42242b4e))
- Database, Object Storage and Send Email nodes (Automation v2 MR 13) ([`898b6dc3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/898b6dc3abf8e3016b7d8ef5bb7c40162320bad3))
- templates gallery, workspace template library and n8n import (AV2 MR 14) ([`a1a41fbe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a1a41fbe06d3b93623ef5ed569429bd439c4044d))
- RAG in Flows: vector stores on Core's Postgres, pgvector when present, and five RAG nodes ([`f791dfba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f791dfbae032a22a2c718c129ca3054a8f41172a))
- Rename a test helper both merged branches defined, and format the Builder ([`890b1b74`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/890b1b74ed91eb86630985c4d8ff5f63a65eaac2))
- AI in Flows: AI Agent with node tools, MCP Client, LLM Call, Chat trigger and AI usage limits ([`9e75447c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9e75447cdb722209a7054196c6401bf9deb9cba7))
- API 7 docs, OpenAPI entries, step-up for webhook node secrets ([`e0bd12b8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e0bd12b839f0b46dca13c78bad6d2e50d6948186))
- wmi plugin: node templates, local node runner, SDK types and plugin.schema.json (API 7) ([`6f3125ec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f3125eca702e0f66ae70b50a9e3f51da22249a1))
- plugin nodes, operations, loaded choices, connections and webhook URLs (API 7) ([`fdf92eb9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fdf92eb93ddf7bf1b46d9393d579651a690c54ce))
- plugin poll, webhook and event triggers (API 7) ([`31407974`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/31407974459afd6c5790a45ac085dac73ccd898c))
- plugin node types, declarative runner, handler nodes, node options (API 7) ([`216d77c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/216d77c4da00f6038e70c4363a390da25fa1cb19))
- node catalogue, connection requests, node handlers with Credentials, icons (API 7) ([`56f211c6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/56f211c688b3e42cc899a4e1584364348e776fee))
- Credentials v2: credential types from plugins (API 7), and non-secret fields for nodes ([`8cd3ff6b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8cd3ff6ba54a12c6ad4b130e174ea67da1a0d8c9))
- plugin API 7 nodes, operations, triggers, credential types and icons ([`75509546`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7550954671d37c02690df88730f8957ee5499dae))
- Refuse paged file responses and extra uploads; keep Action routes' multipart body; browser test and docs for Flow files ([`52e95fe6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/52e95fe6824203da6fb43d294ec27968e8abe97d))
- Show Flow insights on the Flows list and the Flow Insights dashboard ([`575104f9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/575104f9951c96f63c4fe24fe5378656b0ae358c))
- Flow permissions: Developer, Operator and Viewer roles, owner-scoped runs, audit and docs ([`1b977677`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1b97767773f21724c0776f4b5a8824de851b06e5))
- Show items' files in node details; Settings → Flows; form file uploads ([`59d3d225`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/59d3d225f1b0ee0ed5fd3b75f0d4ed38d5e63df2))
- Describe the Flow binary data routes in the API ([`efd4f3a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/efd4f3a11e57db14cb9603ec24974c74c46bfeb5))
- Test Flow binary data through the server; fix reference inserts ([`c3e5a144`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c3e5a14456315da9fa4d4c28cbc4c4822c97753c))
- Count Flow insights and export them as wmi_flow_* metrics ([`3910b81b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3910b81b1bcf31496b3ca536c66a6441e1f1d272))
- Fix Executions start times, following and phone layout; add its browser test ([`40eaf919`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/40eaf919923aa77c612418f1ec7340d6b3c40897))
- Keep your own restore's notice when the room announces it ([`e147ea55`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e147ea558b4ebf24f4cb84998fa32e908bb8da2c))
- Co-edit Builder Flows with presence, and review version diffs on the canvas ([`5ac57fd9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5ac57fd9136b021f3c3fa6cb3eea3a8ee2fc2ae0))
- Give Flows a co-editing room on the wmi.collab.v1 hub ([`3d0e1e73`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d0e1e730979b6068e429f1edf9949de703c1e97))
- Document every core node; mask credential headers in Webhook items, admin-only Flow settings ([`e738dc62`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e738dc62faeb2009f793971a23c7e3bc1712ac77))
- Format the Flows module struct ([`baa07074`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/baa07074b36345d5a9485b072380d3d4590f1f9a))
- Give every core node a docs page and icon; check the HMAC against crypto/hmac ([`6c73e407`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6c73e4073619612843546cd08675583dd82a3ed4))
- Document the WeManageIt nodes, test them, and keep node paths to one segment ([`4dac7295`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4dac7295fa04040538678aded5d0c7489a7b397c))
- Run Flow: send all items at once, or start the Flow without waiting ([`bce037bd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bce037bde74e8fe9928333adc8196f79dbfcba63))
- Run Code nodes' JavaScript inside Core ([`7400e3e7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7400e3e7a1afe1febfdc403e115cc69332689e62))
- Test the core data and flow-control nodes, loops and nested loops ([`8072372c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8072372c9eb1a030d8b4c0e6f9b4cf7e71f37bcf))
- Let a graph test run stop at a node and reuse an earlier run's results ([`265aaf79`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/265aaf7911d846e072982b08f170a6c3a550b044))
- Click through the Flow Builder in the browser, and fix what it found ([`e9e7e406`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e9e7e406f74782886de602f5281b23d7ca89245c))

### Documentation, tests and tooling

- Flow permission test: cover the co-editing, insights and file routes ([`3245e548`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3245e548cc690c5d036532dd543609b2fa60d8f9))
- keep the approved pgvector mock's side tab ([`79dfffb7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/79dfffb76ae0014f3d4cfee203934dc79ea7a981))
- Format two Flow browser tests the merged branches left unformatted ([`75d69203`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75d69203d79a5901c034c2cdebe7688156edeb9f))
- move Core's PostgreSQL to pgvector automatically, with a progress page ([`ad0b0322`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ad0b032282e48b91a7850ee84da6aaa8fd8425e3))
- Test against PostgreSQL 18 with pgvector in CI ([`6ba08ff3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6ba08ff3d1442a10b016e0cbd658693d8fd050a8))
- Plugin API 7 design: nodes, declarative operations, credential types and triggers ([`458f202c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/458f202cb9631813b4fa8f11fc1499c9e2d1f24b))
- Keep LF line endings and gofmt in the Executions v2 backend ([`cb821ad3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cb821ad31f6c331e95bf3b0378a350931c45ad23))
- Regenerate the TypeScript client after merging Automation v2 MRs 1, 3 and 4 ([`e99783ec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e99783ec3e2cec0ca56fd039a46064e0a0e6e3a8))

## 1.22.1 — 2026-11-04

### Fixes and improvements

- Fix Server card footer overflow and two-line buttons ([`21350e78`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/21350e78e31935c367e036d7f076d2653a108df1))

## 1.22.0 — 2026-11-03

### Features

- Add Pyroscope continuous profiling: add-ons, ingest, Profiles page ([`e954d115`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e954d115c98bfb2286df53c4f202fec96ac87b70))
- Add the Cost page, Server and Stack Cost tabs, and Cost docs ([`a0b115e9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a0b115e926684b8d00f1efd1639bd42c46ff1e7e))
- Add the Change Calendar pages, freeze refusal dialog and docs ([`2887b115`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2887b115f23c92829ed137f79a0c017a5af2326d))
- Add the Cost view backend: contributes.costs, cost store, allocation, budgets ([`fded7366`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fded73660f3fc8d344ef5ed3eb992777a90c12ce))
- Add the change calendar and freeze windows to the server ([`f303712c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f303712cfe779e2830e894d010fddf01407c4707))
- Add optional Teleport support: Terminals, Servers, Approvals, Audit and Observe ([`94c30f38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94c30f38e28a427acdde7f195886c740bce1eafb))
- Add the Runbooks pages: editor, runs and panels on incidents, Servers and Stacks ([`b7c0fb89`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b7c0fb89165c05a1e5e06c9799758b714e35099d))
- Add Runbooks: step-by-step procedures people work through ([`e8619562`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e8619562aa16cc4287a5920ddb844a9598598a26))
- Add step-ca setup pages, SSH Logins, install option, tests and docs ([`ce858ec1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ce858ec1337a6e4dcc93e2e7369248163c6e8fc6))
- Add step-ca as a Core add-on for agent certificates and SSH Logins ([`6863932a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6863932a9cff6d7e6ca0b1b4825758bba6de8c60))
- Add a software inventory per Server and Stack from the stored SBOMs ([`93df3020`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93df302028deeff3cdb12fabe594af69fbcbbd5c))
- Add OpenBao as a Core add-on and bao:// secret references ([`a8533b0e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a8533b0e1dc811f8d07357716cbe19ec3dbd4dee))
- Add the Alloy Gateway Core add-on and Observe's Collectors tab ([`cf4951bb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cf4951bb28075ab0d25279d11f69298115c87c0c))
- Add Valkey as a Core add-on for state Core replicas share ([`7a138d3a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7a138d3ac56ef5a48b691d15b6bba9d33b386b8e))
- Add Apprise to My On-Call and a tag to Apprise Alerters ([`e27e0676`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e27e0676376b6ef29bab0e7985655dbc31e84213))
- Add Apprise contact methods and tags for Apprise Alerters ([`94ad516b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94ad516b714d8cf74a404acdccd66a2ee850f7d6))
- Add Apprise API as a Core add-on ([`72c82267`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/72c8226757250e621f345c7d290979881be620ed))

### Fixes and improvements

- Give database restores the lock table they need ([`672ed2cd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/672ed2cdfc69199234ce03f757afb5bff5bff91e))
- Make the live throttle window per module in Observe ([`0b5ac576`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0b5ac57667246ce7c659713f574765f89ecb3ebb))
- Wait for background budget checks in TestCostView ([`eb4b226e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eb4b226e2707d5bf159996cde5f3b4b2dd1c6960))
- Offer change freezes in alert rules and gofmt the calendar ([`d9b1f856`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d9b1f856970baafa4f45354a790d8665d21d647a))
- Number Runbook runs and change requests from sequences ([`a83d2e39`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a83d2e39cd0fedd9041e8d742343ecc699cc799d))
- Share the maintenance window schedule between uptime and change freezes ([`84b5c67b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/84b5c67b40dee9c6f644586a4ca9da33922cf48d))
- Deploy pulls services whose registry has a newer image ([`7f5d2f95`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7f5d2f95f55978fe96acb74577af6f3f99191481))
- Show Fail2ban jails and bans per Server, with Ban and Unban and spike alerts ([`8caab933`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8caab933d4b713c8327030951447aea8cf505f82))
- Compose Stacks: Pull Images, and Deploy that pulls a moved :latest ([`40cc4179`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/40cc41790e7263b86bc7ec3c47bcce4e64ae9d5b))
- Detect config drift of Git Stacks against their repository ([`00fd55eb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/00fd55ebdab7520fea383b4c22127c9d40dd07fd))
- Raise the add-on catalog version to 4 for its three new add-ons ([`33774d6d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/33774d6d231a6fa2c354b8e5dd9545183f228a17))
- Connect Servers, Stacks and containers to Observe ([`4fad443c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4fad443cb14c9a47e2bd64dbee6a82604aac356e))
- Observe fix-ups: agent data sources, container discovery, relabelling, rollup aggregates, exemplars, report attachments ([`4184a0ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4184a0ba190d85b95ae3f15c1947b88c5d7d3775))
- Give Settings a category bar with a link per category ([`7ffd3aa6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ffd3aa64fc4cd05a1d96641ef666836ce89c9ed))
- Make Observe pages and dialogs live-update ([`0892b746`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0892b7460bd9b1a5f29a61e6b6f71917d1b4f1ca))
- Let administrators remove standalone containers, with Stop and Remove ([`cdfab064`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cdfab0643410e325fc4630027dfb7615cb17e513))
- Name what uses a Git repository or account when its delete is blocked ([`321d21a8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/321d21a8482c470cfd8ba66de81c4c0032edb156))
- Operate Proxmox clusters: polling, health, Guest power, migration and snapshots ([`60df6730`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/60df6730e55ac1f8153d5582ffaed5f34147f11f))
- Fix the Relationships panel's spacing and item style ([`0985ff46`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0985ff462ece9ed0e1f221bf9dc28e1cc180fd17))
- Index plugin pages again, and show a degraded index instead of an error ([`24ce1ddf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/24ce1ddf205a6955ab8a34b81c62f6c02ab0e1eb))
- Don't replace containers whose image is unchanged; follow renamed ones ([`2dcc1882`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2dcc18828e7168fc27d8141a567dd45753da0a7f))
- Keep a page that fails to render from blanking WeManageIt ([`9aadbc18`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9aadbc18c8f5dddc50489202384bc05c20fa69ab))
- Export one platform for scans and say why an export or Trivy failed ([`5e568a31`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5e568a31e3ff1dd07acf35dde7daaee9460b1f43))

### Documentation, tests and tooling

- Match TestGitStacks to the repository usages wording ([`466c71bf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/466c71bf81232cf30b267e9bc09edc7d8cabc16a))
- Regenerate OpenAPI and clients for the search status fields ([`c7926c36`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c7926c3641a3e88c1bbead6386e2fefa7c79d5ed))
- Test the Cost view: poller, attribution, allocation, budgets, access ([`fc4fbf33`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc4fbf33fccab3da6569f27bc89c68cec8902838))
- Add the Automation v2 Architecture: Flows v2 and the Builder ([`bd37588d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bd37588dc5a034cd5cce2df67a9cf4141a7bb692))
- Seed Valkey's test installation the way deployments are stored ([`ecd0ae41`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ecd0ae41b3fe8d8ac1d75e402ab5c0df2a87a08f))
- Rename Observe's test query helper so it doesn't clash with collectors ([`9e785517`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9e7855179802ea9b3ce034cf1ac2820db4dd4568))
- Count the Apprise add-on in the add-on API test ([`484786ae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/484786ae435e17e00be0a4cb357c38e1da2ec4b0))

## 1.21.8 — 2026-11-01

### Fixes and improvements

- Give Trivy image exports in a form it reads, Docker archive or OCI layout ([`469be0b2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/469be0b28eac26b98936c1a79e6d150d910db117))
- Let a remediation step that changed nothing pass on the canary ([`1f1691b3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f1691b378a287440313ab7bf882d0db67f56c6b))

## 1.21.7 — 2026-10-31

### Fixes and improvements

- Auth tests: hash passwords at the lowest bcrypt cost ([`304ac1e5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/304ac1e52c3f9d81d1fafdd8f852b0bfbf71be03))
- Stop remediation steps hanging on a Compose recreate ([`985f2f1f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/985f2f1f23905d3ee801b55b980232b4d107f399))

### Documentation, tests and tooling

- Auth tests: reuse migrated schemas and share test RSA keys ([`fbd54fa8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fbd54fa8e667e8eb9cee169ce2cb3b564bedf007))

## 1.21.6 — 2026-10-31

### Fixes and improvements

- refuse missing --stack-dirs, mark them optional, roll back options that stop the agent ([`1717dffe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1717dffe0e4433b5d7ffc2895d3c757e339a5af0))

## 1.21.5 — 2026-10-28

### Fixes and improvements

- Stacks list and Git Stack info follow changes live ([`71b399d5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/71b399d54bb143e4a3dc14d10457377ac5c28183))
- Regenerate the OpenAPI document and clients for the combined routes ([`04ac1951`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/04ac19516ac45875c3db60502a9a710d98cd3c02))
- Stop listening for live updates when the database pool closes ([`5c31c516`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5c31c51650f47a31e5e668f714f52ab4ffceced6))
- Leave live-update triggers out of Core snapshots ([`a04a363e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a04a363ecec73abfb20bc7bf96ef754e6aa0c171))
- Keep remediation runs going past steps WeManageIt does not manage ([`b2a48976`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2a4897629a2fa9006e3bec3b46950c9a66ed05e))
- Update open dialogs and pages live when their data changes ([`bee85df9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bee85df96ec0b6c8cc5e68231c557ef3c9d94eae))
- Filter, search and sort the saved Compose Stacks list ([`7ca752f1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ca752f111bea7621c021dd09bbbcb1cbcff32e9))
- Show a Git Stack's deployed and latest commits, files and config ([`d692c606`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d692c6067befb3622bf90f049aac1875c93fe76d))
- Adopt running directories when Core has no projects directory set ([`b42aa7c5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b42aa7c572c6befaac35634612ed1b71efa1bc3a))
- Keep adopted Git Stacks deploying from the directory they run in ([`8db79aa4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8db79aa41bb804461e79e483f7bb62de6debf444))
- Agent Trust card: count offline agents, scroll the table; Versions mentions native upgrades ([`6aa00cf9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6aa00cf90280ca79d5edc575aba4ac9a9466ec17))
- Web and API: Agent Trust card, trust problems on Servers, native upgrades in Versions ([`0e199adc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e199adc6c7f352761db1feebb40fb1a428b0a12))
- --os-updates, --system-roots, --update-options and --upgrade ([`a84f9c2a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a84f9c2ada7caf2302e24bf827c43292fe3726ac))
- Native agent upgrades: systemd agents replace their binary from Core ([`b4d9b276`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b4d9b2762ad5fe2418f1651bc70874f476f35727))
- Bring the platform and operations docs up to date with main ([`aa2750a4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aa2750a4773084f3861c87ac5807e1f96fb2dd96))
- Give every select one shape: centred text, an even chevron, 44px tall ([`609c6548`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/609c6548268894b4f4a1d1d2facf1f7983d6accd))
- List every doc in the Wiki and fix old page names in help text ([`0b99ffdd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0b99ffdd683a8e0ed478b06222d1712cefb67bea))
- Update the API, CLI and client docs and route notes ([`c3d24058`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c3d240581aa3ca38491d298a9d114fc4c5be2c59))
- Bring security, backup, plugin and add-on docs up to date with main ([`5eb9d0f0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5eb9d0f0c4e6550ca312ff98b697265056fcffeb))
- Let the Compose import dialog show long project names in full ([`d70de09d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d70de09daecc5e97108462f45f17e75a338044f8))
- Agent Trust: Core sets which authorities agents trust for its certificate ([`354fa9ed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/354fa9ede1ee7dca0be42c959aa35ab27f92d362))
- Archive old remediation plans in bulk, with optional retention ([`881bc7fe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/881bc7fe3be57f94c98c505233ef8e3d4adf0024))
- Even out the spacing in the Execution Progress dialog ([`411e6a60`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/411e6a60499193ec13165dac2cf3bd073654b628))
- Describe today's access model on the Access Boundaries card ([`b3d5b7f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b3d5b7f42888edd2cc51556b6ae13939e64d9ab4))

### Documentation, tests and tooling

- Check the kubectl shell's own request, not the cluster's last one ([`f2205b19`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f2205b1916e3fc486a572380c152cabf05f4741a))
- Agent Trust, native agent upgrades and keeping agent options in one ExecStart ([`f1a55a5d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f1a55a5ddc408959201da53199d7cbbc4fe5755f))
- Say which of Core's own spans Observe keeps without export ([`bf734ced`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bf734cedf7f9aa280f459d36a8f99016c33e2f5e))
- Rewrite the README overview and refresh the architecture docs ([`6c936133`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6c936133ca3b4a38012efa4fe3ab483c46bcc4cb))
- Give each design doc a status line and update the feature checklist ([`311dbb67`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/311dbb67b11678bbc34bb17abb1aeb72798546e4))
- Document Observe, Incidents, Dashboards and Search as built ([`a4283912`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a428391248bf23640b3bdae3c2e23392363158dc))
- Bring the automation and Git docs up to date with main ([`8c743a95`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8c743a954af795b222d6b2bb828b8f8ebed34980))
- Bring the infrastructure docs up to date with main ([`9f79e547`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9f79e547bb0f962be874aafa49339f63bcc2fe6e))

## 1.21.4 — 2026-10-26

### Fixes and improvements

- Explain release check failures instead of an unreadable response ([`3603611c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3603611c3391378df244c815cccafa315055dcda))

## 1.21.3 — 2026-10-26

### Fixes and improvements

- Record a standby's role at once, and refuse locks without a schema ([`480a462a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/480a462a06737c0f27b1d05d0a8f7fda68c67f87))
- Make Git a source of a Compose Stack, with Komodo's Stack settings ([`53aacca4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/53aacca4cf3020d86f87175979be6347580fafe2))

## 1.21.2 — 2026-10-26

### Fixes and improvements

- Fix the Edit Thresholds link and the bright line under Incidents panels ([`46bfd7f3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/46bfd7f3f3209f97d9b59d0bdd2b3ab7ca5cc987))

## 1.21.1 — 2026-10-25

### Fixes and improvements

- Keep the top bar's search input padding out of the palette ([`396c9066`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/396c9066583e1e7a08cc137057f960525d4e1d70))
- Lay out the palette's key hints in a row and title stored Recent pages ([`da690ad0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da690ad04f48fbf4b6e09bba73843c4010a3083e))
- Bring the browser smoke test up to date with the current UI ([`db44d190`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/db44d1908df6d081382a0b1f2aa07cb985ab7b79))
- Keep the Search page up when a search type has no fields ([`13c292e3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/13c292e31520a3ac961c174805734b3e7234f109))

## 1.21.0 — 2026-10-25

### Features

- Add an Infrastructure overview with live Server usage ([`2a27abe3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2a27abe383daff859fa81eca091cb81e9cd0bb70))

### Fixes and improvements

- Use Title Case for titles across the web app ([`1d0a0e53`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1d0a0e5318f0c0fd6e29be2815d91261f9617c77))

## 1.20.3 — 2026-10-25

### Fixes and improvements

- Fix the blank page when an administrator opens the Metrics browser ([`d610529d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d610529ddd9e8d92489371656c6cfcab546b6795))

### Documentation, tests and tooling

- Give the import and move tests time to finish on slow runners ([`a9d85bb6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a9d85bb605e0f9334b93e154ed101ebe68427143))

## 1.20.2 — 2026-10-25

### Fixes and improvements

- Use sentence case in the web app, with WeManageIt's object types capitalised ([`c47ccf48`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c47ccf48b9bc4416eb2cd5a9c8440516a746f03f))
- Keep the workspace menu's rows from shrinking ([`bcd82c4c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bcd82c4cb6deb53259070097795c91437f693c82))

## 1.20.1 — 2026-10-24

### Fixes and improvements

- Key the workspace switcher's icons and descriptions by area ([`050c5cda`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/050c5cdad58ff84baf2e9ce9a933bc1386871101))

## 1.20.0 — 2026-10-24

### Features

- Add the Observe area: Explore, rules, sources, ingestion, storage (O2–O13) ([`0db4b7e0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0db4b7e0aa8e40817029b90a4fe7c29a0b938331))
- Add the observability panel library (O3, O8, O14) ([`36d46a12`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/36d46a123a6a52f337ca37fced1486afff39d391))
- Add the observability module: sources, query API, ingestion, storage ([`cdf46f8e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cdf46f8e7d93e80e6aa240d33c7cb2fdf66a3c79))
- Add external data sources behind the guard (O5, O11) ([`eaa19da9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eaa19da9bd403bcc93dc334d5c646ec4e2c1491f))
- Add the observability query layer (O2) ([`582a659f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/582a659fff8e7a143aacf99963ff22d52c5d394d))
- Add the observability outbound guard and the source and ingest interfaces ([`b8b0b920`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b8b0b9201c75e880b991009076c9eef25a4485ff))
- Add the telemetry model, Gorilla chunks, and PromQL and LogQL engines ([`cbbbe819`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cbbbe819313dfef0a49503d724acad0cacc8526d))
- Add the Core add-on catalog and API ([`8eaf50c8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8eaf50c85a54387418a9618118ca17808fc794d0))
- Add the Core add-on catalog and API ([`36d93bdd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/36d93bdd22ef2135fae6355706d923dac35ca0e5))

### Fixes and improvements

- Poll for the migration lock so a starting Core cannot deadlock search ([`9501462f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9501462f030e076e503dd4aa32b31431cadd5cbb))
- read uptime monitor state as text, and name failing types ([`a59fff6e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a59fff6e7f51ae355c550c02cb927d1dbc42af41))
- Escape Rust keywords in generated client argument names ([`0eb71c6d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0eb71c6d524afc230fda8c309c2e04069b723a07))
- Regenerate the OpenAPI document and clients for the combined routes ([`c612fef7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c612fef7e39814bde75c6040c50e3065edde8294))
- Keep a workspace connection's search documents in its workspace ([`91f6777e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/91f6777e65d768700470acc98290b6e022041497))
- Keep step-up handlers out of live search types ([`7c5d7893`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7c5d7893a10d5099da8f94933c8b1074000cac80))
- Search incidents, compliance findings and inventory assets ([`ee72b8f3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ee72b8f35fd4c267a64bd98aeaf849be434d5130))
- Search logs through the Observe workspace's log store ([`1f161671`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1f16167114da0669c1da26a6aacad00d0f513137))
- Let Observe alerts reach Incidents and match on their labels ([`5258a456`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5258a456bf6994151666c9eeaa8a0da290b7f742))
- Link incidents and the service map ([`20b32472`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20b3247278411ae20c104a9158708f4550c76937))
- Share inventory assets with Compliance, and findings with the inventory ([`8660a13b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8660a13b6cb5c4fd884325a8a32914c41ed8a342))
- Wire plugin acknowledgements and agent fields to Incidents and access ([`a8fe96ab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a8fe96ab60b8330a0b178bff1748031c2073fe69))
- Run plugins' compliance checks over their fact families ([`ecb0b0b5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ecb0b0b5ff9cb53b78ab7e988064ac9b84704604))
- Wire plugin assets into the inventory ([`1814ee86`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1814ee86d393681ce0b9b31e46e782f51cf65208))
- Wire plugins to the Observe workspace ([`0c91e5b9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0c91e5b98e6ccdd6c43705cfbc6ea5fbf6fd5fc9))
- Fix up the combined Core branch after merging ([`ede5e553`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ede5e553e1143b70f0e96a29cb25add3284b97b3))
- Keep raw telemetry in its own schema, outside Core's snapshots ([`019f4dae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/019f4dae8c6c46f51ab610035594cd2a5dacdddc))
- re-check workspace item hits with ItemLevel ([`9dbbfa6a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9dbbfa6aaacae1726fe2fdcb3a7a3dd4cb6c400b))
- Plugin API 6: keep ctx.wmi's own operations enumerable alone ([`933a7f8d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/933a7f8daa622e38850bb0b6d8e8f391a8106b8a))
- Connect the Core add-on engines to the Observe workspace (O12) ([`d0543a48`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d0543a4861104afcb6e8630fb7d9a94d32883b73))
- Use bigserial for inventory history so Core database snapshots cover it ([`49fa35a6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/49fa35a6fd23bf86f16f53d6b6415e60241d2cac))
- Show observability panels in dashboards, with the panel editor (O3, O8, O13) ([`13e9345d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/13e9345ddd5b2ca845d1de7f9ddebd1b5d75ad86))
- build foreign indexes under the migration lock; update tests ([`66bb50b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/66bb50b6ba226a7b26a9c5493a4fcd1bd166022c))
- Plugin API 6: webhook signature formats, and the design and reference ([`8bad441e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8bad441eb7c351009811bf90428fad0e80debf60))
- Plugin API 6: redact a call's secret fields by the manifest ([`d62e12ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d62e12baad3c8f79f7f7b63fdc89fc0b4d2abae8))
- Let AssetsFor take asset IDs as well as keys ([`61b74083`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/61b74083aef1c4b9b177b183e8a85a94b3a37b6f))
- Page WeManageIt log queries by their cursor ([`f8a4de52`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f8a4de528cf8feca191768b3238bb0f2911f70c9))
- Plugin API 6: handler context typings and review grants in the web ([`34cc495e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/34cc495e9cc207fba65fcd60c4e71765b86ffa2c))
- Plugin API 6: API contract and generated clients ([`e69263f1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e69263f1a15fed84fa39e366de0e1abbf2c9d2c6))
- Plugin API 6: Core-managed connections and session base addresses ([`f2176ca3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f2176ca3bee166914be3d72fb92847ec1227f033))
- Relationships panel on server, stack and container pages; browser test ([`9092b483`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9092b4834c44487d161b2a812019275f25e14967))
- Plugin API 6: the Core-to-plugin call path, provisioners and import providers ([`97501247`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97501247bca9100062e167896ca1c42dfc26a092))
- Collect metrics and logs on agents (O1, O4) ([`11f30b08`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/11f30b08e65970afdee31058cfb1114f08fe6ef5))
- Plugin API 6: WebSockets to pinned hosts, and the API 6 module test ([`a13fc3c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a13fc3c9d08d7b7076ba0f9cb228b4f65a8d0872))
- align approvals v4 with compliance, add the search entry point ([`b10892f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b10892f414b35a8fe06d232f2c2b1a4fec74953d))
- command palette, search page, logs and records, settings ([`aa356267`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aa3562678be6be96d7cb1886b77a68362d7dd001))
- Wire reports, migrations and maintenance muting; prefix alert labels ([`271ba298`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/271ba298cc694b227cf7b9d179126d6f91de836c))
- Plugin API 6: interfaces for Observability, Compliance, the inventory and Incidents ([`0bf96df3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0bf96df3d54f08aa89f9a49559d2751e720c1ade))
- benchmark, faster scoped queries, user docs ([`0a2f7338`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0a2f7338f104d67085d5c952ddb9d8a8e41e0dff))
- Inventory and service map pages, impact in confirmations ([`219b1619`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/219b16199273d8bc4cadaa6fe84457d700b48897))
- Incidents UI: the Incidents area ([`bc690a6a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc690a6ad2e02a90462ee31901fe93587dd10e8f))
- Extend dashboards for observability panels; wire Observe into Core (O3, O10) ([`a7c7ed57`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a7c7ed57d883cc6ed7b01d1c5ee52a853de53624))
- fix the leader loop, fact redaction and command environments ([`f7ab66a7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f7ab66a78105a1536bd724201dd2a028f7a27c5d))
- Incidents phases D-G: inbound events, swept sources, assets, reviews, reports, scopes and responder hooks ([`579a5616`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/579a56166d39948079698ee132262e362894f691))
- Evaluate alert and recording rules, silences and SLOs (O9) ([`0dc4619d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0dc4619d68d7fb0682280f6acba9d6fff0932bb5))
- assets, relationships, ownership, impact and plugin intake ([`b06ed111`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b06ed11123264adda7a2fe9be263a8c5d4e78b37))
- Compliance and drift: web page, docs and tests ([`a314317d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a314317d1c7f9d2629ca9ef9d4d1f165cfe8d5b8))
- Incidents phases B and C: on-call, escalation and paging with tests ([`1a1c5f9b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1a1c5f9b41ecf387134d8d13f231f0510bceecae))
- Compliance and drift: backend (phases A–G) ([`52c3fbe7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/52c3fbe7eb565c5c581592529a20aae4a8c76d18))
- Fix radio and Unlink spacing on dashboards and linked logins ([`38c8382c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/38c8382c732e65c96e634e9a183119b8643d659d))
- plugin search types and extension points ([`c59987c1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c59987c1f92bab663af7f6b41d0bf860b354b854))
- Plugin API 6: workspace connections, scopes, approvals and Core-held credentials ([`06b05d08`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/06b05d08fb77dfc27a7465f9b7acc2817a339a31))
- Incidents phases B and C (wip): on-call schedules, escalation, paging, contact methods, acknowledge links ([`bc030672`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc0306726d780084cc889eb579649bb789f4aa2f))
- Encode query frames as Apache Arrow IPC streams; local span sink ([`484686cb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/484686cb60dd290cdccd78e3b00c99093fc92f31))
- index, scoped entity search, text search and saved searches ([`a75d4665`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a75d466547d887796a404af9eddacddfc9ca8f24))
- query language parser ([`7f0b78d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7f0b78d07a281a1bc52db1d2b88379a1839880fd))
- Incidents phase A: incidents from alerts, rules, lifecycle and visibility ([`6c30ffbf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6c30ffbf90792c02cfe9bc586f5483cb3f184857))
- Don't reveal the server through stack, backup, monitor and site grants ([`fc98dfda`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc98dfda9d44a49542894f829b07399a63b5a5f5))
- Hide a resource's server in the catalog and attention queue ([`a4131f2c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a4131f2c6c01912a5d55efa18eb556e567b556ea))
- Plugin API 6: manifest version, fields and validation ([`e6834948`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e6834948994bfa0eb84e0aec62e02d38dd65ff66))
- Convert Grafana dashboards, rules and alerting files (O10) ([`9aec17cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9aec17cf12c75466da31771b515d61ac7d916a2b))
- Decode OTLP, remote write and Prometheus exposition by hand (O6) ([`adbbffd6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/adbbffd6c5f0eda68ca37e274712d1f5788638c3))
- Store WeManageIt's metrics, logs and traces in Postgres (O1) ([`cbac45ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cbac45adb67ea6a1fc9745e34681db171e125796))
- Let Core read root-owned secret files after dropping to the wmi user ([`130124c1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/130124c1a2d432b861c3bc48403e89f2f3c990a2))
- Incidents phase A (wip): alerts change hook, incidents schema and model ([`9a823e81`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9a823e819beb0fdd60b0616505eca02315e7a268))
- Show Core add-ons in the Marketplace, apart from plugins ([`7c619b08`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7c619b0893800e55a3e61f3d294d08def9b4dff6))
- Let the templates module deploy Core add-ons ([`5dfa17e5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5dfa17e57d50202f2e0a3aeb9e364adc8470693b))
- Show Core add-ons in the Marketplace, apart from plugins ([`c8c1bf15`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c8c1bf15c5ef59abb021133aee8a8d2e8f4030f0))
- Let the templates module deploy Core add-ons ([`cae0d74e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cae0d74efae1609693fa7e4d4113f27e89607efb))

### Documentation, tests and tooling

- Read Core's uid from its status in the image smoke test ([`90689aac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/90689aacca60fd805c7e5bc625fe371e139852e4))
- Count the audit rows a database copy must hold before copying ([`cd1003c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cd1003c3adef795ba072339e67d4ccb38bc8c8c4))
- Let the SNMP wrong-community case run out its tries ([`c44dae8d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c44dae8de3b7f4c9bdc76601299c4967ae882633))
- Give the SNMP test agent time to answer under -race ([`73acc63b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/73acc63bb21c003ef74131bad4b3ef49f29677cb))
- Record in the plugin API 6 design that the Search items are wired ([`173883d2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/173883d2b81caa3c0dea2fa8113f01a9c9ea6685))
- Format the websites test ([`f82efaf8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f82efaf8a5acbab48cd8e10dea142659313a37ec))
- Check website and stack-grant search results against the index ([`1b0615b9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1b0615b9abd3fd112faef3575c71ef1455df488a))
- Test Observe alerts and plugin acknowledgements through Incidents ([`c464dd7d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c464dd7d77ae6b2ad4eb9b31d303db04cbf43774))
- Expect the DevOps template's incident management right in the IAM test ([`f5a59f90`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f5a59f90b4c0d46a90b270a3450ce5ab6dba8d83))
- Regenerate the API document and clients for contributes.search ([`93839dad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93839dad7a5e3941fff33aad971d1218edcb25d6))
- Document the Observe workspace; record built routes in the design ([`b9d7cc4e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b9d7cc4e805bb7aefd5d87785cab5dc99635b4c4))
- Document the inventory and align its design with the build ([`bac4cd2f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bac4cd2fd81d090ea32894fc340b82f1272d14b7))
- plugin API 6 ([`7d75a13e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7d75a13e4bf08cc61381a5c8286c15bc0fc71354))
- Incidents and on-call ([`02946e64`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/02946e64fa219903276d06198668c09306c93c07))
- Compliance and drift ([`5a7c68e9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5a7c68e9a2a7f63e5f017ddd156cdd1354fb1ade))
- Service map and inventory ([`4bab1506`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4bab15063f5824f825776708b48f21261253fce8))
- Observability workspace (Grafana parity) ([`da799e7f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da799e7f6b5818d4cecfe34b4b3cd00e8f19c6e0))
- Search everything ([`eafad9ab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eafad9ab7dfa0bf9e2bb87ff3d16c10ba3116310))
- Observability workspace (Grafana parity) ([`203cc5d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/203cc5d0c5b8712cd9b360a4acd120b6542362be))
- Search everything ([`52dfc8f1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/52dfc8f16a9c805b30e6f7af614fc3f4f4999d8f))
- Compliance and drift ([`5b48ff12`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5b48ff12277cc7e49edf9acba1ad7d0f9faf9380))
- Service map and inventory ([`1eb523ce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1eb523ce3385c33ca1c017c63e3ab5e3e8e824f5))
- Incidents and on-call ([`6ffa7e0c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6ffa7e0c2eb50ed99d02f781c03b0c8166375457))
- Document Core add-ons and how they differ from plugins ([`b4f93521`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b4f9352101cc1e58ab181266bc85be2372a662eb))
- Document Core add-ons and how they differ from plugins ([`11055f5a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/11055f5a2f51a38581c73259b51aa2cb287ce531))

## 1.19.0 — 2026-10-22

### Features

- Add the release signing public key ([`df079a0e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/df079a0e8bb7abd39a0c9488145fda67a63ff74a))
- Add the Dashboard workspace: grid engine, editing and the first 14 widgets ([`d2e77f31`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d2e77f3182bd60c8a4a4e11c5c738eab3db9b4ec))
- Add the dashboards module: personal dashboards, widget catalog and data read as the viewer ([`4c36f142`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c36f142948fbd6885a76243caae80578e58c9e8))

### Fixes and improvements

- Give websites timings per Module and stop New's leader work on Close ([`e44c6616`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e44c66169b866443968f2ac8f5fd2c059ca9b5b6))
- Enforce JSONata string caps before allocating ([`84b60bfe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/84b60bfec7d0774e2cc608e4143dd7bc7776b4a3))
- Wait for reset mail in TestPasswordReset ([`93ca6cd8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93ca6cd8c59ef555a2645261341735d3e93db57d))
- Describe the users list's email, display name and MFA in the contract ([`1193e5cc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1193e5ccd13713c67c568de988c7897e4ae382c4))
- Snapshot the Core database again with case-insensitive usernames ([`0c5edcb7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0c5edcb7a042b7bc88b2a7e6a688534285e36228))
- Format DataTables.tsx and the wiki catalog with Prettier ([`c274a415`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c274a415a33e7bf614aebc6131596d183d76bf30))
- Refuse executions raised without a grant again ([`21fe6db9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/21fe6db99252e9128a7f68b91b999982ab3ac21e))
- Format the files gofmt flags ([`806fff36`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/806fff3647ebd43a2a2d93f6fda34abe3eee42db))
- Regenerate the API contract and clients, and recount the feature checklist ([`bb726072`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bb7260728178d271f13a038414af4320b1a2e32a))
- Regenerate the API contract and clients after rebasing on main ([`9718a233`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9718a233bcb308493f96bb1eb4deca14d3758e85))
- Adopt the dispatcher's status and waiting reasons; fix narrow layouts ([`2e38a3f8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e38a3f86b3385166077bd3d07cb82c9165dbd1c))
- Redesign Executions: queue header, summary strip, filter tokens, run beside the list ([`efca964e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/efca964efc1f3ffb546bddea3a3d625c16fb8e79))
- Keep credentials out of exported traces, and keep traced clients' dial guards ([`97b246df`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97b246dffcd66a295a4bde52e424c4fff64b5c1d))
- Run several Cores on one database with an active Core and hot standbys (WMI-1034, WMI-1035) ([`adaa668b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/adaa668b6568987afad90c4fdb676ce8607b48bb))
- SQL models built into data tables, tested and versioned ([`0d7abdff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0d7abdff9a29cdf997610a670bae8b537aa03252))
- Package Core for native installation on Linux, Windows and macOS (WMI-0672) ([`0b5d68c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0b5d68c4689afd4c018c9f96d971201449f60347))
- Data tables and Database Studio ([`3f5759eb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f5759ebbf77fbbdef771e76aab45d17ffba3af8))
- Deploy Core on Docker Swarm, with plain Kubernetes manifests, and on AWS Fargate (WMI-0668, WMI-0671, WMI-1031) ([`47d4563f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/47d4563fafe03e18f881abda925bd11bf524ccdb))
- Apply WeManageIt custom resources with a Kubernetes operator (WMI-1039) ([`ec2c9757`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ec2c97577081fea76762ae906ed5dadd0deb0d10))
- Declare the instance and worker configuration as YAML, and apply it with wmi (WMI-1037, WMI-1038) ([`15370e0c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/15370e0cfd04779099ffb0f045a785c06367e4cd))
- File inputs, file results and named volumes ([`5273e10e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5273e10e2de9793d4b5ae8b36bf4ab80c8e97da0))
- Manage every workspace's settings in one place, and defaults for new ones (WMI-1036) ([`b6f70ad3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b6f70ad30cf7c96520ee7b11ebf205cf02e2e086))
- Test the Websites UI flows in a browser (WMI-1189) ([`f42ba56a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f42ba56a2716f0ce19adf7053a23ce476a44e8be))
- Compare website previews side by side and map regions to content (WMI-1181, WMI-1183) ([`d8f9b400`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d8f9b40072e1af32f2585d0e3152b517b3368cb4))
- Build website previews on an agent and serve them on their own origin (WMI-1182) ([`cb8f49db`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cb8f49dbd1a53c0a66fe49e006d78fd97d0df550))
- Guard the website HTTP check against server-side request forgery ([`77da1975`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/77da197522503d3ca5d9410be7e03ab64410132e))
- Workspace storage: S3, R2, MinIO, Azure Blob and GCS, with file references ([`141bceb7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/141bceb73775e60a2e9ce4495cc77f749da651d6))
- Raise alerts for critical failures of Core and its workers (WMI-1019) ([`eaefa992`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eaefa992189fb599787ece3be0aa640822f26e30))
- Cloud database identities: AWS IAM for RDS, Entra ID for Azure ([`75a467ae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75a467ae7d482ece6edd61f245d53af2fedd117a))
- Trace requests, executions and outbound HTTP, and export traces and logs over OTLP (WMI-1014, WMI-1015) ([`5d333b94`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5d333b94dd0107229d01553ca655800d345cbaa3))
- External secret backends: Vault, Azure Key Vault, AWS Secrets Manager ([`e63a10b0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e63a10b0cba21965188c1f0eb5c895079337e058))
- Archive service logs to S3-compatible storage, an hour per object (WMI-1016) ([`107e9d5e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/107e9d5e7f277098a54b34c2bd7602c9821bc304))
- ﻿Workspace keys: rotate or import the key that seals resource secrets ([`00330f38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/00330f38713b5cd4c20993009cb447e884890592))
- Run a workspace's error handler for each failed Action and Flow run (WMI-1017) ([`54848ec4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54848ec4758ab4963f5c67e349734e7d1557d338))
- Security 2: keep subprocesses for administrators' unsandboxed Actions ([`55fab402`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/55fab402e66302bd4730b1b3ea405a5f9af9eaa3))
- Show queue delay and concurrency per pool, now and over time (WMI-1012) ([`7f7c583f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7f7c583f3ba939fbd32e421902bc20bfe634ebf4))
- Connection resources: typed connections, custom types and masked secrets ([`75b6f1f9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75b6f1f92f36396d7c2546ace615b23e54eedbe4))
- Keep the metrics settings version current after issuing a token, and fix the pending-age query ([`a9fc505d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a9fc505d58e7845fca7b8f107f6c5e548d282735))
- Redeploy Compose services and check websites over HTTP (WMI-1190) ([`8155c5ca`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8155c5ca68aac720c9445ed010ba6c2ec4721c27))
- Regenerate the API contract and clients for the security workstreams ([`04e942f0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/04e942f05d927af3604f423429e2ebcc81caab9c))
- Security 12: API contracts for authority rotation and server approval ([`1af20a06`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1af20a06989a4eac4335bf60b5e2d9046aa17bd8))
- Security 12: wire install keys' uptime capability to the vantage hook ([`100e94d2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/100e94d218829c0b68c083ef8d7dee2af2189d2d))
- Security 12: uptime capability on onboarding keys ([`8ef0c2a8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8ef0c2a809038b63d68a01823053e8531a4aeb05))
- Security 12: sign agent tasks, constrain the local CA, harden onboarding ([`0479eedf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0479eedfceda3fac29a083b31dd56030527f1214))
- Security 7: skip self-hosted Kuma analytics without an integrity hash ([`a4f4190e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a4f4190ea24fe30b33197e72113a4bb1a22c7804))
- Security 7: uptime agent trust and consensus ([`d0ae8295`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d0ae829541750663e8452e7acda3c504bfc0d8dc))
- Describe GET /api/jobs/health in the API contract, and regenerate the clients ([`7d8bf384`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7d8bf384a2b77f75895f24b0b069082b2098a818))
- Security 15: check the caller's own workspace access behind raised requests ([`4ca8de5a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4ca8de5adf10ce41230c4581257fe17f6e6919ae))
- Security 14: robustness and the remaining fixes ([`a2d2ce4a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a2d2ce4ad45ec7a091be098a516af54fccc23e3f))
- Ship bubblewrap in the Core image and report when it cannot sandbox ([`bb0d8b84`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bb0d8b84c5cc18a9476c06835223989d68d8cd38))
- Keep the jobs queue moving: a dispatcher that recovers, and pending runs that say why ([`74e51525`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/74e51525ed5b85c0cd9996a7df31987491e9e1a7))
- Security 13: generic public probe messages and guarded probe dialing ([`dfa098ae`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dfa098aed61ead07cbd70f842857a0715866a5aa))
- Security 1b: identity rights never reach administrators ([`7f0a3be2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7f0a3be2241ade8ac05e785fad95ebf343a25e10))
- Security 11: match the most specific operation and require Terminal for pod consoles ([`d0f69a65`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d0f69a65712b8332d9bed3f8322ccdc6383f9471))
- Security 11: re-check consoles from the person's own role ([`5f4bc9d4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5f4bc9d466be61d9a2608a893ebfc256e635d40a))
- Security 11: scope aggregates in resource mode and close live sockets when access goes ([`aa4d5f46`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aa4d5f4611602790bfd197152be1ad64a6c724f3))
- Security 5: sign-in rate limiting behind proxies and authentication hardening ([`3d4e299d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3d4e299d15a164513b884eb5b458dea9fdef612d))
- Security 9: harden the plugin runtime (hooks, host functions, egress, sandbox, identity) ([`43160c71`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/43160c71082e55f787f76898a2669407e57a8193))
- Limit remediation runs to the servers a plan was approved for ([`0d199972`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0d1999724ff8287488eaeff780806ab4f888e73d))
- Security 3: sandbox HTTP route responses and harden route auth ([`ab44c238`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ab44c238ea40e614d186cf90d169e8dbe7c1ba82))
- Let install.sh skip the agent checksum only with --insecure-skip-checksum ([`3ef54b71`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3ef54b71cf757a3f3826e0941dd4409c5f8e48cf))
- Refuse rolled-back, frozen or cross-channel catalogs, and keep tokens on their host ([`4816120e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4816120e53abd877ca048f25c83849a028c9995c))
- Security 2: close code execution on Core (H3, H4, H5) ([`2468f505`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2468f50506a6814e1146f26ead40e58c3706fd2e))
- Export Prometheus metrics at /metrics, behind a scrape token (WMI-1013) ([`fe20354e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fe20354e51eb949f636a6dcbabad70675604e1c4))
- Sign releases, verify in-app upgrades by digest, and harden CI and images ([`e2b500ac`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e2b500acae4eca283b62186da8ef8ff2ec7e2d84))
- Let administrators release a deleted account's sign-in, and guide the link ([`45616977`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/45616977e665e7ab669865d1b2f4335f94e554bc))
- Redact write-only secrets from the audit trail and anchor its chain ([`b2a7264e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2a7264e00cf9f5aaf56ce5e73037b59f84c7632))
- Security 1: close the authorization boundary gaps ([`00e0cf72`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/00e0cf72876b6d56bad36ad436d37a4f046e712a))
- Ask for a step-up once when importing several accounts ([`46abada6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/46abada668812dc833cf626f74b9a64837885ad4))

### Documentation, tests and tooling

- Pass the release version to the signing script ([`4210d70c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4210d70ce53a68ddde2b4584243e3b9f2f79ee9b))
- Send publicURL under its own name in TestBehindPangolin ([`0766e4a9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0766e4a9a13ed4fe547a6f7f82f540518b46efb2))
- Approve the servers the restic-gated backup tests enrol ([`ea8efe2d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ea8efe2d9614a31f7730b4c0eac0d409cc3a13f4))
- Give the Kuma backup fixture a push token Kuma imports keep ([`c8389979`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c838997994a6269eb3ff49e6bef49dd47203fa30))
- Prove the status domain's ownership with a TXT record in TestStatusDomains ([`6f29e252`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f29e252a777d2badd2d1c37687dd95442b95253))
- Approve the servers the server tests enrol for work ([`9b376b93`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9b376b9379366c389ba2eb68414734a9d6aa78ce))
- Expect the Action's bound secret to be masked in TestActionRuntimes ([`061896d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/061896d096d59d64c9de015c7f854f3ac42a81f5))
- Create the registries test's local engines directly ([`0f865884`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f865884a01800f9f2351327e386771f2c1636ed))
- Approve the test servers the agent tests enrol ([`8957ea6a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8957ea6a3001916130b6baf69794c3f2075521b7))
- Reset the sign-in limiter in the released-identity test ([`5d76fe19`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5d76fe194cb8919031c32b3ee678362392a61320))
- Make run-link locators exact in browser tests ([`9a3cdc7c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9a3cdc7c64c13cf97218cf3fad4a58da4418e595))
- Design note: object storage and files ([`28320e37`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28320e3704007c759032ac12b3b0613d4007f62a))
- Name the connection resources live check CONNRES-LIVE ([`0fd2d456`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0fd2d45651a7578098a7c10b68b9606476ffda3c))
- Wait for the dispatcher's lock before testing restore's running-Core guard ([`4c423f85`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c423f85811eedff937a408bc76ae5c2fb88f81e))
- Document the dispatcher's standby, restarts, watchdog and pending reasons ([`75d769d8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/75d769d8d11dbedad9e78e0494e7068527235f3f))
- Security 9: fix the tests for the official namespace and queued installs ([`d73e960d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d73e960d08743d109c8e0c1e197efdeb6ac18265))
- Record the approved Dashboard design decisions ([`56f85ebe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/56f85ebe8b28cc51b98abfffe5892568a3244aa3))
- Design the customizable Dashboard workspace ([`93cb1442`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93cb1442a007b4afaab52f9fd801f6a373663682))
- Start the Platform design note (deployment, hosting and observability) ([`97838ba3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97838ba3da84863230be075605372e781609793e))
- Start the security hardening integration branch ([`94162f82`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/94162f8289a7f92c15c9ffe360da5363ea559f99))
- Start the Automation (Windmill parity) design notes ([`f2c17abd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f2c17abd4cfd0a2f2b5798a2810edf5d390af23e))

## 1.18.6 — 2026-10-20

### Fixes and improvements

- Draw chart time axes over the chosen range, with labels that never collide ([`a478b2c6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a478b2c62504cbfdc40f4ec65b76735159e80743))

## 1.18.5 — 2026-10-19

### Fixes and improvements

- Keep agents small, and upload them compressed in CI ([`60336a98`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/60336a98db116e080a3f96f57882413fb0ed6cfe))
- Import from Uptime Kuma, and export in its format ([`c4259455`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c42594557abab9c723f472f8b3cce3a6cb67cb14))
- Verify outages from agents: vantage points, consensus and watchers ([`e0dd1b8f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e0dd1b8f59c4750f31e1147797e5f7c0db04715e))
- Watch Docker hosts outside WeManageIt through a read-only socket proxy ([`8c05be7d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8c05be7d1916ecd94fb97b5f7f624c8245a19312))
- Design status pages with templates, slots and a live preview ([`07b4646f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/07b4646f202d7d1d3abd2110fa12b788792cfecf))
- Serve status pages on custom domains, verified and with certificates ([`63381ef1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/63381ef1f532908a6588acb3060c542abbb013fd))
- Document custom domains, and list their certificates under HTTPS ([`ba61d6da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ba61d6da90ea34966a7955ed2701b9aa68196ba5))
- Serve other modules' names with ACME or local-authority certificates ([`efaabf00`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/efaabf005f768a2815426dc3d4d9a23ade6ffd78))
- List status pages in the Wiki and the design system ([`214ec720`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/214ec7206a52d965baa353c0ce408bfb755c4156))
- Publish status pages with incidents, custom CSS, badges and feeds ([`e95a494c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e95a494cc29f7dda3869113673c85a625eddc62d))
- Store status pages, incidents and page files ([`ac657bd0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ac657bd02bd530aea865198fe308bf14a056c5cd))
- Say why a provider link failed, and never link someone else's account ([`fc90a542`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fc90a54262db2f17edb80f868763a543e863fc22))

### Documentation, tests and tooling

- Build the packaged agents lean, and fail CI when an agent grows ([`de36ecd0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de36ecd0c0997853ad37d19292c27422312bb59b))

## 1.18.4 — 2026-10-19

### Fixes and improvements

- Stop Core starving its own database connection pool ([`a549981c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a549981ce53b76d794afdaaab0d4389511aefa69))

## 1.18.3 — 2026-10-19

### Fixes and improvements

- Choose Alerters on monitors, and pick any destination kind in the form ([`1c795334`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1c7953340b60f72e8cd6b19e265318f33e908374))
- Notify uptime monitors through Alerters, with Uptime Kuma's destinations ([`d96f9f8e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d96f9f8ee5f8bd89fbd4e092c04782fed59fb3c2))
- Route alerts to chosen Alerters and register destination kinds ([`a490e411`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a490e4111148c2f73a937a18df816c718b5d9a11))

### Documentation, tests and tooling

- Record the full server test run for the uptime engine ([`8de2aa27`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8de2aa279607c8edb372b96a1c5e727dd692dbfb))

## 1.18.2 — 2026-10-19

### Fixes and improvements

- Keep overflowing tab rows tidy: no scrollbar, chevrons instead ([`1095c10a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1095c10aa30820a4064d6b8e52e0d12c42cb3727))

## 1.18.1 — 2026-10-18

### Fixes and improvements

- Stop timing and platform flakes in the uptime checker tests ([`3e6e437a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3e6e437a31d65a14281d6a8b2991be56522ea7c4))
- Review, approve and dry-run patch plans, and show fixes in the UI ([`7ee612da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7ee612da8c77f8df955e43d9a14fb67b451a14a9))
- Fix servers' vulnerable packages through the agent ([`62b1d424`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/62b1d4246c3da7b3fb341e839f0e573e02e9aeed))
- Fix vulnerability findings through what owns each image ([`191e6dbb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/191e6dbb4261fe999a6d167697a226b9a1bed478))

## 1.18.0 — 2026-10-18

### Features

- Add the Status workspace for uptime monitors ([`bbc91e51`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bbc91e519013aa3ee95c6b3e3bd2e1a564e8c2ad))

### Fixes and improvements

- Label update-image plan steps on the Remediation tab ([`4dced2d7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4dced2d783ad4014b98dc15e9a213848a22cb243))
- Find and check updates that fix vulnerability findings ([`259412f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/259412f4add7426f876aa105835ee984b0cdcb18))
- Harden uptime checkers and fix push and monitor-page details ([`23b211dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/23b211dcecfbf77541349c0745914aa1cd0ad230))
- Check service uptime from Core: monitors, scheduler and history ([`03786e83`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/03786e835a5c99946627586e5a9636f90adc6680))
- Guide SSO access rules and unify sign-up into one mode ([`d6e5dc48`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d6e5dc489bdf5cfeb0f1821cf5cfe471ab175187))
- Name SSO accounts from provider claims instead of oidc-<hex> ([`b2e9d217`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2e9d217b5668ccbebbce73735058338492a527f))

### Documentation, tests and tooling

- Record how the remediation design was built ([`c7f92bf0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c7f92bf0cafe3dbc26b65b6ef021545d9fffddb6))
- Record phase (b) decisions in the remediation design ([`307d543e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/307d543e6041eac303eaf02cfc2ebcb522de59d9))
- Record phase (a) decisions in the remediation design ([`fe66e1dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fe66e1dc725cc8d6ea679139a035335d76d2d9ed))
- Design fix candidates and patch plans for vulnerabilities ([`199bb0f5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/199bb0f5c2deb6f3c16d983f019c68a383a17576))
- Design built-in uptime monitoring and status pages ([`19d7e311`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/19d7e311fa3a74178141a265be4dac59f58229e5))

## 1.17.3 — 2026-10-18

### Fixes and improvements

- Create Core's base tables under an advisory lock ([`28965614`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/28965614c847aa87eefdda4bd9aaaeb2b3b85e47))
- Page the fake Azure listing in a stable order ([`a3726dc7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a3726dc71a21b0ffcac5db9606bfbe20e62a4427))
- Open plugin cards anywhere and click through the plugin preview ([`aaf81b12`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aaf81b12a997ee2831f1e948234e247263817496))
- Never leave a plugin install pending forever ([`84e867a6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/84e867a6565fff79a865387e1e5912699f8840f5))
- Read the embed policy's host list as an array too ([`cecfa338`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cecfa33843005f3f4f2c1693134b9a7badc67167))
- Stop Web views from blanking the app on real servers ([`8ab15281`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8ab152811ddc32acd6c3d828744fc221bfd21a39))

## 1.17.2 — 2026-10-18

### Fixes and improvements

- Regenerate the OpenAPI contract and clients on current main ([`dbc8d869`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dbc8d869d494c6898250ea3ff38e67f9cf4398bf))
- Stop naming PBS as a built-in connection now that it is a plugin ([`b0fa6243`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b0fa62434568800b479f46bb0ae5b95a58112baf))
- Encryption status: say Tip on encrypted rows; show the authority fingerprint ([`e75a2c4f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e75a2c4fd87dce4933ce9767929f2501e4996dff))
- Show how every connection is encrypted in Settings → Encryption ([`f284c6bb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f284c6bb5f3b37223870cc19b3c6f127776051a1))
- Reach PostgreSQL over a Unix socket in Compose, or TLS when remote ([`24126cd9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/24126cd98ee641ebd4c58e4783571a1c55ff0944))
- Connect agents over mutual TLS and pin Core's own authority ([`7397eef0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7397eef0d34bf0bd0c013eb3932d1317a4d03b84))
- Serve HTTPS by default, with plain HTTP redirected on the same port ([`3403dfe8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3403dfe8b99d0eee5e85812c8de3def653d73373))
- Fit recovery into the restyled Backups workspace ([`a4add5f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a4add5f475492c3002043bc5b5b09a8e2f3209db))
- Make the restore flow harder to get wrong ([`8e8a96b8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8e8a96b8015596234b892ffecd4684ae94c68aeb))
- Restore containers and whole machines from a Recovery section ([`7bca4e52`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7bca4e5227d11d365f3479bdf378aac3bb9030dc))
- Orchestrate container and machine recovery in Core ([`bcea38e2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bcea38e293beead8a68952e3862f65152a4d25d4))
- Capture containers and whole machines, and restore them, in the agent ([`74c5db58`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/74c5db582d99e28e2df6157b15bdca9c9aa7716d))
- Draw plugin API 5 fields, results and paged tables ([`18c84328`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/18c8432881040d03ff0805fce63c0cf68e852aa1))
- Validate plugin API 5 manifests and check their results ([`411020ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/411020ad48788b2b247a02c6b036f595ca0226f4))
- Load optionsFrom choices on plugin pages ([`55418425`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/554184254f64b82586d365813131a3c672577fc5))
- Backups overview: per-source errors, no unknown as zero, chart scale ([`26f6d5b5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/26f6d5b55f1b38dcec76fe8da2860553ac57e640))
- Restyle the backup workspace: verdict, run history and capacity ([`bbdafa8a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bbdafa8abf2a8e0f1ed5056f760e2ead62d95abc))
- Move Proxmox Backup Server out of Core into its plugin ([`eeb76686`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eeb7668691f2d812a1ac240d03882b133aa5f168))

### Documentation, tests and tooling

- Find fake Docker containers by their ID, as Docker does ([`721fc82e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/721fc82ef97043608ab69fd38ad6bab27ed4b2e1))
- Note the netboot recovery limit with Core's own authority ([`aac143aa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aac143aa4f40e8c93409a5c5940e354a7e550799))
- Regenerate the OpenAPI contract and clients ([`307e20af`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/307e20aff90fa5e4645ee869e89cc5f10d400d62))
- Test that AWS Builders hand Core's own authority to instances ([`bc0c6db6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bc0c6db688543b28f822f021e180f779cd4cda9e))
- Design encryption in transit for every WeManageIt path ([`2c91b6c7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2c91b6c7b49966ae7d0406b795fd81ea07e64ab5))
- Record the verification status of container and machine recovery ([`35d55f43`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/35d55f435efec1410ff066f553a031e7aba7b716))
- Document container and whole-machine backups and recovery ([`15aad8c3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/15aad8c36ed2105ea58b2d28cfaf81e73dede74e))
- Format the recovery browser test ([`47d72d4c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/47d72d4c97f9a40ddd3ac3efbe09aeb1f5173b12))
- Design backup sources and restore for containers and whole machines ([`64a0675f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/64a0675f1abd87385af7e429651703f550fc6583))
- Document plugin API 5 with an example plugin and browser test ([`de8c0ffe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de8c0ffe594acf28216214fe8fb901a70c3251f7))
- Record verification of the PBS plugin move and the backup workspace ([`7df5daed`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7df5daedeb0309b155ccf39f4fe8317427e6c855))
- Regenerate the OpenAPI document and clients for policies' run history ([`c2a8767e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c2a8767eb81996f16d27b4fb56f2c1691bc24677))

## 1.17.1 — 2026-10-18

### Fixes and improvements

- Keep the page gap between Environments cards and the Omni panel ([`86d4ad18`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/86d4ad18ce154fa2516545c72d0d1c5f1c243a1b))

## 1.17.0 — 2026-10-18

### Features

- Add Web views: boards of embedded pages and container web UIs ([`2589b3a7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2589b3a78544d93419fe77cc379b8ce383a7b247))

## 1.16.1 — 2026-10-17

### Fixes and improvements

- Upgrade Core and agents on :latest from Settings → Versions ([`cbf63bf8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cbf63bf80ca2c090330a1b25bbc1417a466693c1))

## 1.16.0 — 2026-10-17

### Features

- Add a one-line agent install command to Add environment ([`81f8f456`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/81f8f456dea2aaf1dd6b03f45af613f7c4e80aa3))
- Add animated network background to the sign-in story panel ([`c959ab4a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c959ab4a1fe3995eba0e3fc2a717c54ea4efcbe7))

### Documentation, tests and tooling

- Fix two racy waits in the Actions and Versions server tests ([`adb40181`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/adb401815e4c712114f1b723f2c8d64824dd0347))

## 1.15.0 — 2026-10-16

### Features

- Add plugin API 4: charts, row details, events, Flow steps and files ([`ad986b7b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ad986b7b5ce964b0e62cfa52c5936111133d9851))
- Add plugin API 3 manifest types: schedules, hooks, host functions and contributions ([`f5511ba3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f5511ba32d79b2935ae19e169e9b7f8743f915b2))
- Add a built-in Wiki beside the notifications bell ([`804ddafa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/804ddafac452ee4062abcdd05fcc3737a78ec494))
- Add Kubernetes cluster roles and tenancy ([`e337cb59`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e337cb59580d0d4873cbf073a74caf56b4355e22))
- Add the Kubernetes cluster dashboard ([`85b21632`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/85b2163231e74c1d16961eacc966367cd20a4922))
- Add the Mailcow integration plugin with linked mailboxes ([`8a91b856`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8a91b856ba684ca0511af94bf310e2bcbe625e1e))

### Fixes and improvements

- Document plugin API 4 across Flows, triggers and alerts, and track it ([`fd016d2c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fd016d2ce26c382e80479883a9c8fbbd316046df))
- Offer a pin and an agent in one egress entry, and document plugin API 4 ([`225e8d10`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/225e8d101e1949c8d0ae4329ccd567af2e68db33))
- Let API 4 plugins pin a self-signed certificate ([`db084527`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/db0845277384c2e5391a7cf74cba1c4b373e7362))
- Draw plugin API 4 in the web app ([`16d7a6ce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/16d7a6ce738a6ade0252f26964c0a36e2ee775bf))
- Describe plugin API 4 in the API document, clients and wmi plugin ([`5c5fafe7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5c5fafe7d68aa25c063446a75e9523cfab1866a8))
- Place the Kubernetes and Swarm docs in the Wiki after merging main ([`f0887840`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f088784046af40a39026f7dd542a461e88c43844))
- Read the official catalog's v2 channel; document plugin API 3 and the Pangolin plugin ([`7781bbce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7781bbce4be0bc3399c9a5f052875bd0a69c7c93))
- Run plugin install steps, recreate legacy connections, migrate Procedure steps ([`dbd4d952`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dbd4d952e00002eda607431d624019cf286d32ee))
- Draw plugin blocks, connections and contributions in the web app ([`5fc014b5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5fc014b583d70de1e858119e853e2b92f73ab183))
- Remove Pangolin from Core; plugins reach the places it did ([`a4d7c827`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a4d7c827b0de44a570e005849358f833c9180bc3))
- Let plugins add alert types, Procedure steps and Resource Sync tables ([`ba46ef57`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ba46ef57a2ba615b39d6a6532d3550ffc96ef7e8))
- Give API 3 plugins storage, secrets, named connections, jobs, schedules, hooks and contributions ([`93dc23c7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93dc23c7e02540a469936e1b578f2f038454b40e))
- Generate valid clients for wildcard path parameters ([`eaf89df3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eaf89df37adf612e96b9a8db852b71e16ece8e69))
- Read the official catalog's v2 channel ([`70ba6f82`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/70ba6f829651039c23779224dec189c0e4e898fe))
- Polish the sign-in page and fix touching and misaligned boxes ([`fa339fee`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fa339fee9b557e798f5534d63b2a5035969d3c2a))
- Manage Swarm overlay networks and cluster volumes ([`afee73fe`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/afee73feb2fe79615dd5eca8077b9a295f853f2e))
- Manage Swarm configs and secrets with rotation ([`21b36ce8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/21b36ce879ab3a0cb2bce1756957ca6566e2e792))
- Deploy Swarm stacks and containers as services ([`8fb8b55d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8fb8b55daeef24ba1cc67c44c7dd542e9729db05))
- Manage Swarm services and tasks ([`932dff41`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/932dff41163986a86a64fe23d212cd454a1c16c6))
- Connect Docker Swarms with health, alerts and node management ([`3eb8ece1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3eb8ece144d7fb0ac7cf9cddc1cb302042fed2be))
- Serve the kubectl shell loopback over TLS ([`e3609ecb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e3609ecb6eaa56348e8ba44724b88bb3651cbf3d))
- Manage EKS, AKS, GKE and Talos clusters ([`5664cbcd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5664cbcd80f2d76bea12abca42d98760aec8a9ba))
- Deploy Kubernetes from Git only, where required ([`e66f602b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e66f602b9f28f29ac30904168ef2faa111372780))
- Manage Kubernetes admission and security policies ([`127fe6f2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/127fe6f21696dcb55799afe0e161e732eed9978e))
- Declare each Kubernetes proxy route for the API contract ([`be8f2338`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/be8f23389b5ab808e5b77927ee5e9bfa4fc582d2))
- Use kubectl through WeManageIt, as the person ([`e81cb1c2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e81cb1c2b2d66cecf2e695759d7b968a7ec2693c))
- Open consoles in Kubernetes pods ([`6d453066`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6d4530668729cb880895f7ac5b600e35d60f6d4d))
- Show Kubernetes metrics ([`c0831bc2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c0831bc290fdd1e8b99aeef5c9a7d8c442174474))
- Deploy Kubernetes manifests from Git ([`29a9e758`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/29a9e75878eb4b75fdfccc66f108df6a185e3cdf))
- Install and manage Helm charts ([`078e34f4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/078e34f468ef41c770ce0581fdc85349fb434c29))
- Deploy and manage Kubernetes applications ([`c252a98c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c252a98cc1e5e43d7ca1d066d44991244ff005e7))
- Manage Kubernetes storage ([`74bc9ff1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/74bc9ff1c97616fe525bdf7d569d8e1413851c23))
- Manage Kubernetes Services and Ingresses ([`89b8593a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/89b8593aa9c21b0400eb6544138e322fb818ac52))
- Manage Kubernetes Secrets ([`0f090a26`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0f090a2699f15f11351180e17a23a8930d085993))
- Manage Kubernetes ConfigMaps and apply manifests ([`ffc5846c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ffc5846c13b162c9fc30e1544d04f8a3dcc59ee5))
- Manage Kubernetes namespaces ([`c41e9feb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c41e9feb73a43ba1157092e6a22fe47cd64930ce))
- Review plugin access to WeManageIt in the Marketplace and CLI ([`49416cb8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/49416cb85b577d91a97bfbbf8a364e766ca70f03))
- Let plugins call WeManageIt and reach services through agents ([`0980a10e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0980a10e4171bc4e134e5abbffda019642fe9f41))
- Link mailboxes, routing and a DNS check in the Mailcow plugin ([`871d4833`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/871d48332805e224b72eecb7660eb76d54821583))
- Revert "Add the Mailcow integration plugin with linked mailboxes" ([`d6d80002`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d6d80002b70d4f51c5c5e643467f70fb739160dd))

### Documentation, tests and tooling

- Wait for the recorded Helm upgrade and GitOps sync in the loop tests ([`1fa2ca61`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1fa2ca61c8c2777a892d5fb6455272ccbb7278e1))
- Note plugin API 4's base in its verification record ([`fdb94cab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fdb94cab55b38224ae544d28ee770b6be1887145))
- Record verification of plugin API 4 ([`080cd0c2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/080cd0c202d4d8863542f7808389014d6290b134))
- Test plugin API 4 in the browser ([`41f6a44c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/41f6a44c40d8c14bc79ee08cd421b8d674d1f7ec))
- Regenerate the API document and clients after rebasing onto main ([`e382e005`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e382e005ef877eadae5aa28772354a4752a3c332))
- Describe the official catalog's channels once ([`8e89eb37`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8e89eb379358f2bce9624cb05694c7271a014d8f))
- Record verification of plugin API 3 and the Pangolin plugin ([`b8e33628`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b8e336288efe8f09a08bb238bc8aa8fd66b764ce))
- Test plugin host functions, schedules, hooks and contributions end to end ([`393c5d89`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/393c5d8923b9f7f17cffcdc1d55ffd6bdeaa7695))
- Give the Kubernetes loop tests two minutes to finish a pass ([`ff14970c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ff14970cb3d45f1ea1b5b93adb648a6c146b144c))
- Log the Kubernetes loop's state when the Helm follow check fails ([`0a4d54fc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0a4d54fcb17b804d486dff5e2f839aa5876dd88a))
- Let the Kubernetes loop tests retry a skipped pass ([`bbb3fec6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bbb3fec64f57aadda0a694120dec3d07be7b0a40))
- Renumber the plugin access checklist items to WMI-1214 and WMI-1215 ([`9c07080b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9c07080bd778e9eda1bd478b177fb24cc14cacef))
- Describe every way to connect a Kubernetes cluster ([`d1a0b7aa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d1a0b7aac5877b5fea047693eaf139c9d600c516))

## 1.14.3 — 2026-10-14

### Fixes and improvements

- Set the official plugin catalog's public key ([`61953abf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/61953abf5f1af474ab611ee240346126d8453ce7))

## 1.14.2 — 2026-10-14

### Fixes and improvements

- Read the official plugin catalog from the public repository ([`3486c292`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3486c29286ea0196de0da5f3e7915b23f1d19455))

## 1.14.1 — 2026-10-14

### Fixes and improvements

- Read official plugins from the wemanageit-plugins catalog ([`06e4ea5c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/06e4ea5c3586069fe467474bf1ff4c4b124fadc1))

## 1.14.0 — 2026-10-13

### Features

- Add plugins and a Marketplace for integrations ([`2b82d05f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b82d05fa216412a0bb145acb69a02512c5be37c))

### Documentation, tests and tooling

- Expect the Backup operations heading in the workspaces suite ([`471f0cde`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/471f0cde9cbbeb291b9072bf3b4398ff797bcbc1))

## 1.13.0 — 2026-10-13

### Features

- Add identity-provider guest users for apps ([`3e93ea5a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3e93ea5ac6b1942d5d1b478ea7f3bad0b9984026))
- Add SAML 2.0 sign-in ([`2163fbff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2163fbffa98a6830beacc7d7075d48069e1a060d))
- Add SCIM 2.0 provisioning of accounts and groups ([`f5c19d89`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f5c19d89a9c49bbb528252b8a275cca2d76990f8))
- Add service accounts, trusted JWT issuers and CI/CD token exchange ([`5cf0aadf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5cf0aadf25ea33ec16622c3fc4afcc6bc4a11c9e))
- Add workspace developer and operator roles and folder and item permissions ([`97a060ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/97a060bad044b7dca93b4993ff8841385594e05f))
- Add groups, resource permissions, rights, role templates and super administrators ([`9da2ebc0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9da2ebc0c67af8ba1f049b408cbf19661e94e360))
- Add a tamper-evident audit trail with filters, export and SIEM forwarding ([`ae08699f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ae08699fd860142a90de8de70a90bb519dd43c55))

## 1.12.1 — 2026-10-13

### Fixes and improvements

- Move sign-in providers and settings to Identity & access ([`56c696ef`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/56c696ef6a6ab38bcdc54f1061c6422b295d56d9))

## 1.12.0 — 2026-10-13

### Features

- Add Docker and Podman operations, repository-file deploys and Azure containers ([`44cc59d6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/44cc59d6d69d427130ec9c1ec1ce4a7ca48bc4a6))
- Add Builders: server pools and temporary AWS build instances ([`2c2c34cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2c2c34cfe8deee70d7938e4220a306d01f525712))

### Fixes and improvements

- IAM 5: identity and access validation ([`b2be7fb3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2be7fb33256363a568774c0944a0fd174a92c41))
- IAM 4: Pangolin organization and role alignment ([`37a3f954`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/37a3f954e1e29d651281d8df5f00ef0d49504eb4))
- IAM 3: authentication assurance, sessions and recovery ([`7a437fba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7a437fba1a850e99b6d2cdc065e3fa660adc724d))
- IAM 2: user lifecycle and delegated administration ([`11f3b497`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/11f3b497ac35a3c01e8da6bf779275bb16e5fd45))
- Serve Core over HTTPS and add environment security restrictions ([`6e01aba3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6e01aba324c8415234549829507f33f11d6d9ef7))
- IAM 1: provider administration and trustworthy mapping ([`ed2e25ff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ed2e25ff164ddacb55f40c33ce78002e3da139da))

### Documentation, tests and tooling

- Push release images per platform and retry CI checkouts ([`52cf5aa0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/52cf5aa0cad1aa73b5ddef6db55f510b7817060b))

## 1.11.0 — 2026-10-13

### Features

- Add script isolation: process and container sandboxes for Actions ([`b2a6a4d2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b2a6a4d2347eb386f82aacc1df50ef87b8493c4b))
- Add application templates, catalogs and self-service deployment ([`2b336e17`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2b336e17ef570d501d48644a634ded45fa8a6d2c))
- Add fleets: environment and Edge groups, fleet deployments, Edge jobs and governance ([`01a911d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/01a911d0dd3f854ae1f3d27759210b3e6f3ee446))

### Fixes and improvements

- Fix Core database snapshots after fleets; stop versioning settings routes ([`41050e1d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/41050e1dcbaa16b98849e14b1168dce9de7ee092))

## 1.10.2 — 2026-10-12

### Fixes and improvements

- Rebuild Scripts as a Windmill-style workspace and import from Windmill ([`e3b6ea41`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e3b6ea414fc8aa0782af92ec813ef500c67d357d))

## 1.10.1 — 2026-10-12

### Fixes and improvements

- Graphite evolution F: evidence, finish review fixes and design record ([`2380d76e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2380d76e041ff67cfaffce84e1b468eaf79bcf6c))
- Graphite evolution E: role mappings, access explanations and sessions ([`b1fd94a2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b1fd94a26990f97aec1e5e3d70fa76f5c58cfa43))
- Graphite evolution D: Automation authoring, language matrix and honest promotion states ([`3bf35cbd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3bf35cbd669e61397433d1a6d5a734ffe6161451))
- Graphite evolution C: holds, retention preview, replication, PBS connector and contextual links ([`3b15a794`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3b15a7949ba4da804541d66b69183d63aa25f56a))
- Graphite evolution C: backup operations around recovery points ([`9a513a96`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9a513a968d2580ab0afa5e7eb10333144a16e2f5))
- Name the cluster summary and nodes table for assistive technology ([`e35234cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e35234cff8b5e66ba941486f361ca15db2036733))
- Graphite evolution B: Kubernetes keeps its own hierarchy ([`13659870`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/136598704e3edb10fcaa1acae312ed9a828cb075))
- Graphite evolution B: server, stack and container workspaces ([`3619c9eb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3619c9eb08cc41dcaa1c08dbcd57f3708894cd63))
- Graphite evolution A: shared foundations and the operations overview ([`7b79e92c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7b79e92c4e25e8c84d8be3eb165810b9242272da))

### Documentation, tests and tooling

- Reorganize the feature checklist and remove stale planning docs ([`efaee156`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/efaee156ac058e3e1738db7606ab5f1f96bb9d00))

## 1.10.0 — 2026-10-12

### Features

- Add the Websites area, site registry and site roles ([`67c8242e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67c8242ee8ee00d0176ab7135190754e9af1948a))

### Fixes and improvements

- Find websites in global search ([`a872f3ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a872f3adbbcbe5fc998d86d46b9d1a34df79558d))
- Propose content extraction with AI ([`50a5b43d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/50a5b43db0c9e40bd47eb20900e5907d0eee8960))
- Report how a website is built and what needs attention ([`8a1d4fc7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8a1d4fc783896f9825a609b9fddbb26820098a3e))
- Edit website source in Code mode ([`c59625b1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c59625b1c02759520056d7a51d33107cf131d784))
- Manage website images ([`7bdbd2f2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7bdbd2f2afc68002960ef999343e835986f9b354))
- Deploy website releases by commit tag ([`24ef6191`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/24ef619148864458e22341c3ae4a0b545414954e))
- Review and publish website changes ([`799ea6df`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/799ea6dfe8ae4deb474fa6874c50b6c5c4b9f0ce))
- Edit website content in forms with a shared draft ([`1c81b619`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1c81b619fecbe4e6e253074e23de673de2aca754))
- Read website content and write it back without reformatting ([`5daeabe8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5daeabe8b816071597bac7a2d73ab4f0f7f7cea6))

### Documentation, tests and tooling

- Plan the Websites workspace ([`d85a64fb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d85a64fb4816ceafb9dd91a1a79a9ac1160d41a9))
- Split the race-enabled server tests across parallel CI jobs ([`b1f49f4e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b1f49f4e0f294114eb161ae3560263e071d4bf51))

## 1.9.0 — 2026-10-12

### Features

- Add authenticator QR codes and administrator MFA resets (WMI-1128) ([`410f7cf3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/410f7cf331c44dcf44125c9d24ca75e35a6002ce))
- Add optional anonymous deployment telemetry (WMI-1106) ([`0606d195`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0606d195af20c3a2458c15f6425821824a0edf39))
- Add rate-limited self-service password reset by email (WMI-1100) ([`020afd93`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/020afd93559a67b9abcf08db1292aeacca7166af))
- Add a backup dashboard alongside workspace status (WMI-1073) ([`9b19d5df`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9b19d5df4e8045fea3045d639f47d9cc0101e1c5))
- Add backup retention, integrity-check and restore handlers (WMI-1066) ([`9ba062ec`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9ba062ec4e1439900cdf80a4f9640e37d7f7d163))
- Add triggers, workers, run history and delivery ([`54b4015d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/54b4015d4991bb8508242cedfdfecd31ed6e1214))
- Add full-code internal applications ([`d2fc5b68`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d2fc5b68246ef57761f21f3393f7e0fc3dc7ff41))
- Add approvals, schedule runnables and HTTP routes ([`3cc3649b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3cc3649b2d96a4cf3208b64c4c70d32455b740ea))
- Add durable workflows as code to Actions ([`fb73b42e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fb73b42e2024d36f91f5804e204ea62ac75947ae))
- Add Flows: visual workflows with loops, branches and subflows ([`d7f92cc5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d7f92cc5289f39c5c42c89cbf6326e85885e847b))
- Add Action dependencies, shared modules and codebases ([`31115352`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/311153527f55038f47e1956848e8fe9bfb2847d8))
- Add Action inputs, drafts, tests, deploys and rich results ([`491ef55a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/491ef55a227387174139db530748ae75246e0251))
- Add Action runtimes for other languages, containers and SQL ([`50b172c7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/50b172c7c37d234e3e26c154e6a99e8c55c78e2e))
- Add automation workspaces with members, folders, trash, search and co-editing ([`df1e18cd`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/df1e18cdbc5535a47ab804eb53f02a62871444fd))

### Fixes and improvements

- Keep the server's modules out of the wmi binary ([`737fb743`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/737fb7431eab4b73c885f397c638ebcd437c429e))
- Enforce Pangolin's published contract in connector tests (WMI-1144) ([`cdcca57a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cdcca57adfa7ce4496d79515cf0dab0611ea3af7))
- Correlate Pangolin health and events with alerts and audit (WMI-1143) ([`c347e9e1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c347e9e18384d582cef06b4a53e2ef8e58d0d44d))
- Protect self-hosted Pangolin with a reviewed backup recipe (WMI-1142) ([`4a969284`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4a9692841baa7e6bca04c9e3005fe2962271cbf3))
- Recover applications to another server and move their Pangolin routes (WMI-1141) ([`63eb2187`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/63eb2187079dd578491c0ffd81cdedd5b4e260a9))
- Contain vulnerable workloads with reviewed Pangolin restrictions (WMI-1140) ([`20227010`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/20227010a523e93480b2403789b59bc53309094e))
- Run WeManageIt safely behind Pangolin (WMI-1139) ([`d43df2ff`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d43df2ff73845811361c02d613a256318f364c0f))
- Run reviewed Pangolin target switches and access changes from Procedures (WMI-1138) ([`1daa9221`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1daa9221b9326d1ae96deada2360395c89d8aa7e))
- Apply Pangolin blueprints from resource syncs with one owner per object (WMI-1137) ([`ffd71315`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ffd7131536b039c40c248de2226f0c409f79c51e))
- Provision, adopt, rotate and update Pangolin site connectors (WMI-1136) ([`0e310da4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0e310da47af675e99661a86c4de364879a329943))
- Publish workloads through Pangolin from reviewed plans (WMI-1135) ([`ae2f91cf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ae2f91cf66a925b8247c9ca2985c20d5c4b8e826))
- Prioritize vulnerabilities by Pangolin exposure (WMI-1134) ([`de9b89b9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de9b89b9c7d50d5f7254d64bcba11ec992198155))
- Show each workload's Pangolin networking and access (WMI-1133) ([`d11ec41e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d11ec41ee6c8e3f2ed4faf1aee7dfbbfc4805d6a))
- Import Pangolin inventory and map targets to workloads (WMI-1132) ([`2e3b2434`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2e3b2434f9754eba4a9b509bdf638c79d6a532e2))
- Discover Pangolin capabilities, retry reads and undo partial changes (WMI-1131) ([`e077e369`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e077e3698dc7cf55d506bfe309d9f9c301b09fc1))
- Connect Pangolin organizations with least-privilege keys (WMI-1130) ([`288e23b5`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/288e23b5bc47bc860672e006c729924883d45356))
- Let people choose a display name separate from their login (WMI-1129) ([`b20f1829`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b20f182944c2b7cdff482472eff3d8da32c8288b))
- Document backup administration across deployments with CLI commands (WMI-1107) ([`3648af5c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3648af5c67c3d27d1897db809f2f445a8a547795))
- Show Core and agent versions and update availability (WMI-1105) ([`5080a3b9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5080a3b982d9970c64b9dcd66f21766e2e63157d))
- Package the backup agent for Windows, macOS, armv7 and MIPS (WMI-1104) ([`2aadec52`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2aadec525809fa5d59fae3c9ab584681cca72374))
- Package the web UI as an installable app (WMI-1103) ([`644cbe70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/644cbe703eb5e0fa5b99904b35de370b83d336b8))
- Keep informational and problem runs for separate periods (WMI-1102) ([`7f0a4ce0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7f0a4ce059867a068de93844749cedf17706f279))
- Separate liveness from readiness probes (WMI-1101) ([`dfa3822a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dfa3822a28a5077a898ef2c9201fea1076960f9a))
- Ping Healthchecks.io-compatible checks from backup runs (WMI-1098) ([`d7d8c04d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d7d8c04dd6a13e191e8b482e70b7c26d142ebdd7))
- Retry alert deliveries with bounded backoff and show outcomes (WMI-1097) ([`a42446ab`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a42446ab46788dfcc01cac67c426dfe16867426a))
- Keep a per-user notification inbox with unread counts (WMI-1096) ([`cc5002e8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cc5002e83000c0da201e8417c5ad56d64ed4ae89))
- Send backup and repository maintenance events to Alerters (WMI-1095) ([`22e5d7cb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/22e5d7cbe7e63327b08111c7a2deaab92fb00e4e))
- Protect Kubernetes volumes with snapshots and restore drills (WMI-1094) ([`8d21ba0b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8d21ba0bdcd783ffdcdea1f9ca24662febe14526))
- Back up, verify and restore Proxmox guests with vzdump (WMI-1093) ([`d7b63422`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d7b634225b10befc86109dce813e1dab96450422))
- Rotate, revoke and reveal repository keys (WMI-1091) ([`35a5244b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/35a5244bfc0b49b99b288b21ad657f7d0191074e))
- Apply bandwidth limits to backup and repository transfers (WMI-1090) ([`d2b25aa8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d2b25aa80bf0131eeff8c0f2317a53de722e4cde))
- Orchestrate Proxmox guest updates with approval and rollback (WMI-1089) ([`38d8becb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/38d8becb76d220a0c464f069487028c75ceca975))
- Run reviewed OS package updates in maintenance windows (WMI-1088) ([`b7de4a0d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b7de4a0dccb2ffc17737102e3343ebd0c7a12caa))
- align sign-in gate wordmark with Graphite branding ([`bf6d7880`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bf6d7880be429d976f237680af38427e222b970b))
- Roll back unhealthy image updates and hold data decisions (WMI-1087) ([`6b42a192`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6b42a192fe6b4f7a90f9d04b5eaf407551eabdc4))
- Gate updates on verified backups of the affected data (WMI-1086) ([`1eb275df`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1eb275dfb232b92dc84d4d7b300f898062082ca1))
- Flag floating and untagged image references (WMI-1085) ([`9d477c0c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9d477c0c3d48fe7b0999b0f8f14671ecb6923896))
- Detect pending OS package updates with evidence and freshness (WMI-1084) ([`7d318a35`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7d318a35e67e74d547ac0d4f47091f19a18687fc))
- Discover Proxmox VE inventory with scoped tokens (WMI-1083) ([`ca12d4f2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ca12d4f290495f2f642883d6dbfd9d5166aada21))
- Read host status only for administrators (WMI-1082) ([`65f1c582`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/65f1c582c42a00d19af0c2c42d44d31dff28bc48))
- Report host uptime and restart needs (WMI-1082) ([`7d3f326f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7d3f326fd41017d0ab5ebd8d0ba070a163bedeb4))
- Map backup coverage of servers, volumes and containers (WMI-1081) ([`975d5d2f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/975d5d2f4943310d529deeac1b849e0fc2fb1793))
- Validate application recovery with checks and evidence (WMI-1080) ([`f62df714`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f62df7147d8bdb8238e14159f4a6418d20ce552e))
- Test restores by reading recovered data back (WMI-1079) ([`7301c768`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7301c768322706d7190b31ba638fcf2d0502c360))
- Guard in-place restores against running containers (WMI-1078) ([`61235d5b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/61235d5bcad6424792c84dde34e93f038f52f8e0))
- Restore snapshots through reviewed plans, in place or elsewhere (WMI-1077) ([`1ed0042d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1ed0042d049ec41c5ff24c1f44095526f8af04d2))
- Stream snapshot files and ZIP directories through tickets (WMI-1076) ([`c21c8c08`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c21c8c08103f9fbcf2fbe919f5a052e5ad6173ab))
- Browse snapshot directories through any online agent (WMI-1075) ([`2bdc4a7c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2bdc4a7c5c63d3d8b297e7217e6a9100ae3ef9c2))
- Check repository integrity by mode and on schedules (WMI-1074) ([`5c40c5c4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/5c40c5c45996bdb0c757643cd888cc9d75462efb))
- Keep recoverable snapshot history after deletions (WMI-1072) ([`2819782b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2819782b40858e59bbc85f533e3b104b5cc1886b))
- Remove snapshot catalog records with confirmation and audit (WMI-1071) ([`67e40c56`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/67e40c56d8e1f7cb8aa1c0e84f99f674c8dbc6dd))
- List backup snapshots with filters and pages (WMI-1070) ([`b0a39968`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b0a399683bbd7c50569891befb0f9e49b2499e55))
- Reconcile and synchronize the backup snapshot catalog (WMI-1069) ([`fe0bf1b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fe0bf1b648720040f2f6b5ad9764696c52a9a10b))
- Retry backups interrupted by a lost server connection, opt-in (WMI-1068) ([`51c95395`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/51c95395e0f9cd81c414cb28b9ccdf16ab3c51ba))
- Serialize backup work per repository with waits and deadlines (WMI-1067) ([`c8768911`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c8768911c6ffb2ca35542b8b78f1b3b5b932bcbd))
- Translate host paths through authorized agent backup mounts (WMI-1065) ([`55c4294a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/55c4294ade00e88cdc6e4b497c7f78e6f92ae92b))
- Mark append-only and object-locked backup repositories (WMI-1064) ([`b266cf73`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/b266cf7310a82d20193971743e6ad2de223714b3))
- Measure backup repositories as serialized maintenance (WMI-1063) ([`a6598363`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a6598363533d20d945fd867e0f19d0e4e58b3524))
- Import existing restic repositories and their history ([`3f00ac65`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f00ac65fb1d67bc541110aeb1d589060f57ca3c))
- Take repository secrets from shared values, one record per repository ([`f08790d6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f08790d6e34d0df253a5731bb685f1829a143c9e))
- Test and disable backup repositories before policies use them ([`4c5de16c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c5de16c13159ac6bd675d022d2a2be50cd27d5b))
- Back up to any rclone backend with its options ([`785c5ffa`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/785c5ffa31f621c7071525696a89c09d1783cd0d))
- Back up to authenticated REST servers, including append-only ones ([`8bb556d8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8bb556d8c7591e797e0c9a27bd39cdd76856e9cc))
- Back up to SFTP servers with a password or key and a verified host key ([`6f738c70`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f738c701d43d172aa01f45c59fd6fee2aea6362))
- Back up to S3-compatible repositories described by their fields ([`6667eeb6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6667eeb672bdf3cca224c34d764941b4be7abcd6))

### Documentation, tests and tooling

- Accept an unconfirmed restart in the host update test ([`1fd6a52b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1fd6a52b206f66b3350e06ed9d94229eb9edac78))
- Give the race-enabled Go tests time to finish ([`2bfddc52`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2bfddc5293e9a4fd03cdffec3aad6d4d6da3f50e))
- Keep agent-build artifacts under the upload limit ([`dfa5c1e1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/dfa5c1e1f1a5de00a2cae4a7d361f3ec2005e533))
- Move the Pangolin integration to completed checklist sections ([`9daf1b22`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9daf1b225cb8d2fd145724f18b7ea867104b595a))
- Record Pangolin integration verification ([`9eb8e2bf`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9eb8e2bf1a512e5b57be16ebb919cb60e344dc87))
- Move completed backup and recovery items to the completed checklist ([`d660016d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d660016d70573483dccaa062fb93e2c128ec1ead))
- Record backup and recovery verification ([`7d37cfe0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7d37cfe085b306f44b6f4a3a0f6e222c76396cc1))
- Cover backup safety risks with integration tests (WMI-1108) ([`a231567e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a231567e3d3e3770352eafbb9c6c553f19c25a4d))
- Document tested webhook payloads and chat/automation recipes (WMI-1099) ([`4ccada4c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4ccada4cce475d50c8a76b85307bfff10d86bb3e))
- Add a tested full-Core disaster-recovery runbook (WMI-1092) ([`2251a2c2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2251a2c2967c53884053c49c46c9956e40d67c73))
- Move triggers, workers, run history and delivery to completed features ([`ef0d4b2d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ef0d4b2dc3c45ed1848c5816cc3b0722abace7c0))
- Move full-code internal applications to completed features ([`8eeca8da`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8eeca8dab663ef48d3c08e177d80a8ed1106b676))
- Move approvals, schedules and HTTP routes to completed features ([`f59e709e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f59e709e4e417fa71fb2f2271dc1cd2eb21ecd93))
- Move durable workflows as code to completed features ([`1ccbaa18`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1ccbaa18409edb828d6ec1798c827ced7160202a))
- retain existing workspace dropdown in design references ([`283f10b9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/283f10b985e019e267c7fbc5c39b0f7b0d38b0d1))
- add approved Graphite evolution design and Claude handoff ([`d3e9d396`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d3e9d396edced6caf221e51c0ffe1e5d8ec644fc))
- Move visual workflow orchestration to completed features ([`4c6ced69`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4c6ced699b2b86b8ee0c0dfb142905a654345e1a))
- Move dependencies and shared code to completed features ([`909eb2d6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/909eb2d61e30cbebb527152313a566720583d70e))
- Move script editor, input forms and results to completed features ([`0a62bc0e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0a62bc0ed1ebe5ea9213a859a3672483945b006b))
- Move script languages and execution targets to completed features ([`3a578e2b`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3a578e2b2e0546ae2cc78404754b3874d1cbc1de))
- Move platform and workspace organization to completed features ([`0c0c4ac3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0c0c4ac3324fbcc237e88a0a2284cf965715b54a))

## 1.8.2 — 2026-10-10

### Fixes and improvements

- Fix unexplained redirect errors when importing from Komodo or Portainer ([`aa338c11`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/aa338c11a4a4b26dfeb6969f9ed43897382662e6))

## 1.8.1 — 2026-10-10

### Fixes and improvements

- Relicense WeManageIt under the GNU AGPL v3 ([`fb0b8ea4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/fb0b8ea4fcae9e374ff251b9228488fa0bc8e1ba))

## 1.8.0 — 2026-10-10

### Features

- Add six-area workspace navigation and contextual sidebars ([`d2da20ce`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d2da20ce05bddd4086cf95a607bb9b7e1018a30f))

### Documentation, tests and tooling

- normalize bundled font license whitespace ([`eaec8fa6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/eaec8fa6859c0ed61e756e3f23bb96e9dc827803))
- use Press Start 2P for sidebar wordmark ([`a7c73137`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a7c73137416409f60fa4e5e27fe167837159c0fd))

## 1.7.0 — 2026-10-10

### Features

- Add vulnerability remediation runs, mitigations, reports and AI drafts ([`6107bd0d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6107bd0d20a3f7e04d34b8ee28431fc4e4486065))

### Documentation, tests and tooling

- Move CVE remediation, recovery and reporting to completed features ([`3f949384`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3f94938426e7b24045e7588ec82ea4e297450977))

## 1.6.0 — 2026-10-10

### Features

- Add vulnerability prioritization, workflow, exceptions, gates and plans ([`d9b3bc5a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d9b3bc5a8170433d98241bae938e5d9a53d6f231))
- Add vulnerability discovery with SBOMs, Trivy and finding history ([`669c3401`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/669c340106bad81bf4b959a324d818f79b57c851))

### Documentation, tests and tooling

- Move CVE prioritization and governance to completed features ([`e1ba53d0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e1ba53d0fa3ee9861a2c1d69eda96b6731972bc2))
- Move CVE discovery and evidence to completed features ([`c02303ba`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c02303bae94830a9d356901e3560aa7f3b251483))
- preserve automation design plan and interactive design library ([`f22ccf6e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f22ccf6e64f4f384286dfdcec0b76824f221bcb3))
- Expand identity security and Pangolin role mapping roadmap ([`93ad4bdc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/93ad4bdc804ade5b98759e18f9c51b6d0d5ece98))
- Add phased Pangolin integration requirements ([`9dc1b659`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9dc1b659d043cabe5baec7e6bc6463e09c141148))

## 1.5.0 — 2026-10-10

### Features

- Add backup policies for servers' files, volumes and databases with restic ([`e005c703`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e005c7032b94edc7526b73fe770e688532da2eaa))

### Fixes and improvements

- Fix import read errors hidden behind Cloudflare ([`e9b2ae83`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e9b2ae83350f5c0e24d71e7457ec00650115fc0c))

### Documentation, tests and tooling

- Move backup engine, policies and sources to completed features ([`6f2342a7`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6f2342a7fceeabd7a848c0c62d23bdc3e834e6d4))

## 1.4.0 — 2026-10-10

### Features

- Add moving stacks, Git deployments and containers between servers ([`746bb7d8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/746bb7d8d41b69620c4a5070f79c82cad1d2d8bc))

### Fixes and improvements

- Fix moving workloads lost when merging the import feature ([`c49da9dc`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c49da9dc46ebf96ac11d06e9e1b14da57a4587ee))

## 1.3.0 — 2026-10-10

### Features

- Add importing from Komodo and Portainer ([`0cc2be1c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0cc2be1cd206f767f8383dec9429c9f60295e7b6))

## 1.2.0 — 2026-10-09

### Features

- Add personal reading and accessibility preferences ([`4a522d54`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4a522d544d89069989fb6bcda8f45eb9bb4cea1e))

### Documentation, tests and tooling

- Update compose.yaml ([`11d1088d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/11d1088def96f23f5e2597f75fae04bad1f3ec0e))
- Update compose.yaml ([`ca447dbb`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ca447dbb93fec10c1764023cdee44252edf28133))
- Fix the release job failing when there is nothing to release ([`e8c24e2f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e8c24e2f0af127fb1b58cf536ed86e11be2ef245))
- change image of compose ([`806a245c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/806a245c55a62ba144ac224225b8d88b33f09a4b))

## 1.1.0 — 2026-10-09

### Features

- Add database backups, alerting, log search and container commands ([`79f49192`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/79f4919282a581ed1c30d649fcdac78c55e6cae3))

### Fixes and improvements

- Fix cancelled image pulls being reported as successful ([`ee02a380`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ee02a3805c2a8a2752cc1e9f8f12dac91b895f62))

### Documentation, tests and tooling

- Retry multi-platform image pushes in the release job ([`a26608e3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a26608e32cdd7cd019d44e6d98c849767e962af7))
- Fix flaky terminal round-trip test waiting for the resize ([`cae363f9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/cae363f962657d377606408d4d2e58b45c09edc0))
- Expand backup and CVE roadmap and deduplicate feature checklist ([`72a4d9ad`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/72a4d9ad3a8cb2782be525aa85b6162d1291a79f))
- Split Compose into server and agent files using the GitLab registry [patch] ([`c29d160d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c29d160d97106630d341d6de34e996b138f78256))

## 1.0.0 — 2026-10-09

### Features

- Add Docker volume management ([`59cee676`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/59cee676106ad51c3d2dfef67c71d1da0ccbe6be))
- Add Docker network management ([`c804a016`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/c804a01628b89b647db0ee5ef31ab4c4a30763a1))
- Add integrated Docker image builds ([`913ed229`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/913ed22966d117f8a3b8aa709b1458ecc516ab45))
- Add shared configuration variables and secrets ([`8bb957a1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8bb957a149e0b82a9128e24306f335989761d158))
- Add client libraries, Terraform, Ansible and migration tooling ([`0aaacc89`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/0aaacc89623b960ff1c6ae706268d8e15627275b))
- Add Docker image update monitoring ([`ee46ed38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/ee46ed3845bfb1c4594b8c83cf39fdd5ca3ed3e2))
- Add repository checkouts on servers ([`f0bd6c66`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f0bd6c665859f3dfde19e5aaa92b7d1a6965550d))
- Add resource organization: details, search, paging and themes ([`e43ca2ea`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e43ca2eac2b7ad7134b71de18e4d12d27877dd97))
- Add connection methods: async agents and Kubernetes ([`d1c3c6a4`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d1c3c6a4a7cd4608f5ec9f0b88b75d801a1696b6))
- Add GitOps deployment automation ([`6738473f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6738473f36e21c287fddd104726ac7d7b0b47259))
- Add Docker image management ([`d4c84f26`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d4c84f26cea3845212b3c1ef21fa18a41171c878))
- Add container registries ([`8a32f944`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8a32f944d7f4802d62e3283d48df6814afdd066e))
- Add browser terminals ([`91c1b6a6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/91c1b6a69280b53c6eb3411099d4364a0f4de518))
- Add the wmi command-line client ([`899cf2c9`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/899cf2c9b8773d8d6b0fe17f18e75ea4ce0753ab))
- Add Actions: TypeScript automation run with Deno ([`e38a9a38`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/e38a9a386fa47bce55d55959118d10edd3079b82))
- Add configurable Git push triggers and continuous deployment workflows ([`6713c4b6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/6713c4b6d84997816f2e5d7a18dd5ddfb68386ff))
- Add host/server monitoring ([`da4fce9d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/da4fce9de00fbb32a1e7402553fea40017c5f622))
- Add host management module ([`4050de6e`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4050de6edefe32722458f60f60cb2c1f8c84f88b))
- Add management API contract, explorer and WebSocket transport ([`9a3dc676`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9a3dc6766eca9f529149316bc4e8ed7a2e6d4960))
- Add Docker Compose stack management ([`72a13d14`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/72a13d14e6a11b916f9a5c854eab564991be9a54))
- Add persistent Procedure schedules with cron and timezone support ([`1fa2cf8d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1fa2cf8d0822055b2c58565028f184bfaf624ab1))
- Add Procedures workflow automation (WMI-0158–0169) ([`1834b01d`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1834b01d6847089c11d3e70f78cdd2d89def7bcf))
- Add authentication, MFA and enterprise directory synchronization ([`7056e6d1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7056e6d1d434f10ae5f6ad50418a36fbaca7330a))
- Add Resource syncs: declarative configuration from Git (GitOps) ([`96b51c1a`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/96b51c1ab00dc659de42e8f153709fc416fcdba8))
- Add job resource leases and stop the dispatcher cleanly ([`2dfa0da6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/2dfa0da6cdb3feb521abe33e92f34354bd8d2dd9))
- Add outbound agents for multi-server management ([`30fce460`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/30fce4601a2921ac671a226309f4d670257842f7))
- Add multi-repository Git integration and webhook deployments ([`de56ad99`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de56ad9970f3c1a3aa8030c7a2db7b2a640c5e1d))
- Add queued container creation, editing and redeployment ([`63e4ae39`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/63e4ae3973dd3b00d2124aaeba1f8ba719b378b0))
- Add durable Jobs & Executions for Compose and image pulls ([`a22f1ac3`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a22f1ac3e6a6d60e765c74f57ef431388143c2ea))

### Fixes and improvements

- Apply Graphite UI theme and reorganize account actions ([`bd494f37`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/bd494f37f3a1e5610d3d87566f54bc62b4cdd1b0))
- Triage SAST findings and harden webhook target guards ([`3a7604e2`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/3a7604e2014542ea377ae75eb76326a84553175c))
- Fix the container images and release versioned images from GitLab CI ([`08587ea0`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/08587ea0f3916c002fcf08dd0c9e6f9db5d3ef83))
- Expose Git, stack and container operations for declarative syncs ([`4600b1d8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/4600b1d87152dde193ef101989de5c8b619e79ee))
- Build WeManageIt Docker and Compose first milestone ([`74f875f1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/74f875f189e58c0db143fbd427b78b94616b52cf))

### Documentation, tests and tooling

- Fix registry authentication in the release job ([`f138a794`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f138a794915175d48e91fafecd11ecfaa10e59fa))
- Fix data races in agent and terminal tests ([`f8157e11`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/f8157e1152d31c58a2d8b5c45a2f825f4436c4c3))
- restore Windmill feature checklist ([`1c0b788c`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/1c0b788c23666efe838fe2de897f04c4eb51f9fc))
- Repair mangled characters in the verification log ([`43dabfd1`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/43dabfd1aba371c922377c29f9ebaa03f469121b))
- Move completed declarative GitOps into completed checklist ([`de811a87`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/de811a8772a38b3b470df39585d331b2c5bfe516))
- Restore completed module checklists above remaining work ([`9535d114`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/9535d1143f3f4ed6147706d0652de1edd1cff7da))
- Make the feature checklist a remaining-work backlog ([`8bf0299f`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/8bf0299f242762e7bb61c3d1558da82b366a8075))
- Configure Secret Detection in `.gitlab-ci.yml`, creating this file if it does not already exist ([`d365cab6`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/d365cab68793baab101f9a0a834341e02e2bf2f4))
- Configure SAST in `.gitlab-ci.yml`, creating this file if it does not already exist ([`a796c6b8`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/a796c6b89f811d40f96fa9c308e1a25b26198f5d))
- Initial commit ([`7197d273`](https://git.wehostit.org/wehostit_staff/WeManageIt/-/commit/7197d273802c4072032c92334f3e0da8dce3c6f7))
