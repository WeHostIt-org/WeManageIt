# Welcome Page, Tours and Setup Checklist

Onboarding helps people find their way the first time and after an upgrade. It has four parts:

- a **welcome page**, which opens by itself at an account's first sign-in
- a **setup checklist**, which ticks itself as things get set up
- **tours** of the app, of its main pages and of its larger pages one by one
- **What's New**, which opens once after an upgrade

All of it can be skipped, and all of it stays under **Help** in the top bar. Nothing here grants a right or hides a page.

## The Welcome Page

The page is at `/welcome`, under **Help → Welcome Page**, and in the Overview workspace.

It opens by itself once, for accounts made after this feature arrived. An upgrade therefore does not greet people who already know the app. Someone who signs in through a link to another page goes to that page.

An administrator's page helps set the install up:

- **Is This Install Healthy?** checks the database, cache, web address, time zone, email and Core's own backup. Each says Ready, Needs Setup or Problem, with a **Set Up** link. The checks read this server's own state and call nothing outside it.
- **What Do You Want to Do First?** puts the matching checklist items and cards first, and picks the page the main tour shows. It hides nothing.
- **Quick Start** links to the real forms, such as **Add Your First Server**.
- **Make It Yours** sets your theme, spacing and time zone.

Everyone else's page says what their role can do, where to start, and how to ask for more access. It only names pages they can open.

An administrator can always open the welcome page until setup is finished, even when [Sections](SECTIONS.md) hide it.

## The Setup Checklist

Items are read from what the server has, so they tick themselves whoever did the work:

| Item                             | Done when                                                                           | Who has it                   |
| -------------------------------- | ----------------------------------------------------------------------------------- | ---------------------------- |
| Add an Environment               | A server or environment is connected                                                | Administrators               |
| Add a Monitor                    | There is a monitor                                                                  | Operators and administrators |
| Set Up a Notification Channel    | There is a channel                                                                  | Administrators               |
| Choose How You Get Notifications | You saved your notification settings                                                | Viewers and operators        |
| Turn On Two-Factor Sign-In       | You have an authenticator app or a passkey                                          | Everyone                     |
| Turn On Backups                  | A backup policy is on                                                               | Administrators               |
| Invite Teammates                 | Someone else has an account or an invitation                                        | Administrators               |
| Connect Git                      | There is a Git account or repository                                                | Administrators               |
| Choose the Sections You Use      | You hid a section, or you opened the item. For administrators, also a rule for everyone | Everyone                     |

Items of modules this edition does not have are left out, and so are items whose section is hidden from you. The server leaves those out itself: it does not tell you whether such an item is done.

From an item's menu, choose **Mark as Done** or **Skip This**. Your marks are yours alone. **Dismiss Checklist** puts the list away; **Help → Setup Checklist** brings it back.

Until the list is finished or dismissed it also shows on the Dashboard, and as a ring at the foot of the sidebar.

## Tours

The main tour takes about two minutes. It shows the workspaces, search, Quick Access, notifications, Help, your account and one page at work.

**Flows**, **Firewall**, **Explore**, **Backups** and **Vulnerabilities** have short tours of their own. A banner on the page offers its tour until you take it or choose **Not Now**.

### The Main Pages

The tour of the main pages opens one page after the other, with a sentence about each: Overview, Servers, Compose Stacks, Monitors, Explore, Backups, Actions and Alerts. It takes about two minutes and changes nothing. The banner of the [demo](DEMO.md) and of the [sample data](SAMPLE-DATA.md) starts it with **Take the Tour**; elsewhere it is in search, in Settings and at `/tour/pages`. To see each page with something on it, open the sample data first.

### Start A Tour

Start a tour from:

- **Help → Take the Tour** or **Help → Tour of This Page**
- search (`Ctrl K`), by typing "tour"
- **Settings → Your Account → Onboarding**
- a link: `/tour/core`, `/tour/pages` for the main pages, or `/tour/flows` for a page's tour

A tour only shows what you can open. A step is left out when its page is hidden from you, when it needs a higher role, or when its place is not on the screen.

### With A Keyboard Or Screen Reader

Focus moves into the step's card and stays there. The right and left arrow keys move between steps, and Esc closes the tour. Steps never advance by themselves. Each step is announced, and focus returns to where you were at the end. With reduced motion, the highlight does not slide.

## What's New

What's New opens once after an upgrade that brought something you can use. It leaves out changes to pages you cannot open. **Help → What's New** shows it again. The entries are part of the release; nothing is fetched. Administrators also see when this server was updated.

## Settings

Administrators set these under **Settings → General → Onboarding**:

- what opens by itself: the welcome page, What's New, page tours
- **Main Tour at Each Sign-In Until Finished**, which starts the tour each time. It can still be closed.
- a **Welcome Message** and up to ten **Links**. The message is plain text, and links must start with `https://` or `http://`.
- which parts of the welcome page and which checklist items apply here
- **Start Again** for one person or for everyone

When someone else saved the settings after you opened them, your save is refused: reload to see their changes, then make yours. Changes and resets are recorded in [Activity](AUDIT.md).

Each person has their own card under **Settings → Your Account → Onboarding**.

### Command Line

```
wmi onboarding status
wmi onboarding reset
wmi onboarding reset --user <user id>
wmi onboarding reset --everyone
```

Without an option, `reset` starts your own onboarding again. The other two need an administrator.

## Sample Data

The welcome page offers administrators a switch, **Explore with sample data**. It makes the same read-only [sample data](SAMPLE-DATA.md) as **Settings → Updates & Platform → Sample Data**, and turning it off removes it. The switch does not show on a server that cannot run the sample data.

## In a Tenant

A [tenant](TENANTS.md) has its own welcome message, links and tour, apart from the platform's. Its Owners and Admins set them on the tenant's **Welcome** tab. A tenant's getting started list is on its Overview. The platform's checklist, health checks and What's New are never shown to a tenant.

## Privacy

Your progress is stored on this server, for your account and tenant only: when you saw the welcome page, your goals, the items you marked and the tours you took. It is deleted with the account, and what belongs to a tenant is deleted when you are removed from that tenant. It is never sent anywhere, and there are no usage statistics.

## How to Write a Tour

Tours are data in `web/src/modules/onboarding/tours.ts`. To add one for a page:

1. Mark each place it points at with a `data-tour` attribute, such as `data-tour="flows-list"`. Never point a tour at a class or an id.
2. Add the tour to `pageTours`:

```ts
{
  id: "page:flows",
  version: 1,
  page: "Flows",
  title: "Tour of Flows",
  about: "the list, runs and triggers.",
  minutes: 1,
  steps: [
    {
      id: "list",
      target: "flows-list",
      title: "Your Flows",
      text: "Open a Flow to edit it. **Run** starts it now.",
    },
  ],
}
```

3. Run the unit tests. They fail when a target does not exist in the source.

A step's text may use `**bold**`, `` `code` `` and links to pages in the app, such as `[Alerts](#Alerts)`. Everything else is shown as plain text.

Limit a step with `role`, `page` or `module`. Give `target` several names to say where else the place may be, such as the menu it moves into on a phone. Raise `version` when the steps change enough to offer the tour again.

### Tours In Other Languages

Tours are in English, German, Spanish, French and Portuguese. The browser's languages are tried in order, and English is used when none of them is there. The app itself is in English, so a tour keeps the names of pages, tabs and buttons as the screen shows them.

The words of a language are in one file, `web/src/modules/onboarding/words/<language>.ts`, by tour and then by step `id`. Only a browser that asks for the language fetches it. To add a language, copy a file, translate it, and add it to `languages.ts`. When you add or change a tour, change its words there too: the unit tests fail when a language lacks a step, or changes a **bold** name, a key or a link.

A plugin's tour is shown in the language the plugin wrote it in.

### Tours From Plugins

A [plugin](PLUGINS.md) with a page can ship a tour in its manifest, under `page.tour` (plugin API 21), with a `version` and up to 12 `steps`. Each step has a `title` and `text`, and may name a `target`: `page-title` or `page-tabs`. It follows the same rules, and its text cannot carry markup.

Every card of such a tour says **From Plugin** and the plugin's name. Its links lead only to the plugin's own page and to pages of the app. It starts from the plugin's page, never from a `/tour/` link, and ends when that page is left.

## How To Add To What's New

Add an entry at the top of `internal/onboarding/whatsnew.json`, in the same change as the feature:

- `number`: one more than the last. People are shown the numbers they have not seen.
- `date`, `kind` (`new` or `changed`), `area`, `title`, and one sentence of `text`
- `page`: the page it is about, or empty
- `role`: the lowest role it concerns

Only add what people will notice. The full list is in the release notes.
