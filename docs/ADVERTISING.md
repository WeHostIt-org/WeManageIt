# Advertising

**Advertising** makes, publishes and measures ads at Meta, Google Ads and TikTok, next to the sites and services they point to. Everything it publishes is made paused, and spending limits and approvals stand before anything that costs money.

The workspace is hidden until an administrator shows it, because most installations do not advertise.

## Turn it on

Open **Security & Access → Identity & Access → Sections**, choose who it is for in **Applies To**, and set **Advertising** to **User's Choice**, or to **Always Shown** for a group or person while everyone else stays without it. It then appears in the workspace switcher, under Publish. See [Hidden sections](SECTIONS.md).

Hiding it again hides the pages. Accounts that are in use are still read; **Disconnect** a sign-in to stop that.

## Connect an ad account

WeManageIt has no app of its own at the networks, so you sign in with an app you own. You add it once for each network.

1. Set the public address under **Identity & Access → Providers → Sign-In Settings**. Networks send people back to it, so their browser must be able to open it. Google and TikTok need an `https` address.
2. Open **Advertising → Connections → Connect a Network**. Copy the **Return Address for Your Apps**, which ends in `/oauth/advertising`.
3. Make the app at the network, as described below, and give it that return address exactly.
4. Choose **Add App** and paste the app's ID and secret. The secret is encrypted with the [master key](MASTER-KEY.md) and never shown again.
5. Choose **Sign In**. Sign in at the network as someone who may see the ad accounts.
6. Back in WeManageIt, tick the accounts to use. Only those are read.

The first reading covers the last 90 days and can take a few minutes.

### Meta

Make an app at [Meta for Developers](https://developers.facebook.com/apps/) with the Marketing API and Facebook Login. Add the return address under **Facebook Login → Settings → Valid OAuth Redirect URIs**. The app ID and app secret are under **App settings → Basic**.

WeManageIt asks to read and manage ads, and to use the Pages and Instagram accounts the ads come from (`ads_read`, `ads_management`, `business_management`, `pages_show_list`, `pages_read_engagement`, `pages_manage_ads` and `instagram_basic`). If you leave out the ones that manage, WeManageIt can still read. While the app is in development, only people with a role in the app can sign in, which is enough for your own accounts.

Meta's sign-ins end after about 60 days and cannot be renewed in the background. **Needs You** says so a week before.

### Google Ads

You need two things:

- An OAuth client of the type **Web application** in a [Google Cloud project](https://console.cloud.google.com/apis/credentials) where the Google Ads API is enabled, and the Data Manager API too if you send results back, with the return address among its authorized redirect URIs.
- A **developer token** from the API Center of a Google Ads manager account. A token with test access reads test accounts only; ask Google for a higher level to read real ones.

Google has no read-only permission for Google Ads, so its consent page always says that WeManageIt can manage your campaigns. To use WeManageIt only for reading, sign in as a Google account that has **Read only** access in Google Ads.

Google's sign-ins do not end by themselves, except that an OAuth consent screen left in testing ends them after seven days. Accounts below a manager account are found too.

### TikTok

Make an app in [TikTok API for Business](https://business-api.tiktok.com/portal/) with the return address as its redirect address and permission for ad accounts, campaigns, creatives, reports and, if you send results back, events. TikTok reviews new apps before they can be used.

## Who may see what

Two [permissions](PERMISSIONS.md) cover every account:

| Permission | What it allows |
| --- | --- |
| Read advertising (`advertising.read`) | See every ad account in use |
| Manage advertising (`advertising.manage`) | Also add apps, sign in, choose accounts and decide who may use each |

Administrators have both. Anyone else sees only the accounts given to them, or to a group they are in. Choose **Change Who May Use It** in an account's menu and give each person or group a level:

| Level | May |
| --- | --- |
| Viewer | See campaigns and spend |
| Creator | Make ads, use the library, research and comment |
| Buyer | Draft campaigns, pause ads, change budgets within limits, and make rules and experiments |
| Publisher | Publish and start campaigns |
| Admin | Choose who may use the account |

Each level includes the ones above it.

## What the numbers mean

- **Each account keeps its own currency.** Amounts of different currencies are never added together: every currency has its own chart.
- **Days are the account's own**, in the time zone set at the network. The period ends today, in UTC, so an account far to the west has an empty last day for some hours.
- **Results** are what the network counts for the campaign's own goal: leads for one campaign, purchases or clicks for another. Compare a campaign with itself before you compare it with another.
- **Cost per result** is the spend divided by the results. It says **No results** instead of zero when there are none.
- **Budget** says **Set lower down** when the budget belongs to the campaign's ad sets.

## When accounts are read

Each account in use is read once an hour. Every reading covers the last 3 days, and one reading a day covers the last 30, because networks go on changing past days. All three can be changed under **Rules and Budgets → Publishing and Reading**. **Read Now** in an account's menu reads it at once.

If a network refuses because it was asked too often, WeManageIt waits an hour. After other failures it waits longer each time, from 5 minutes up to 6 hours. **Needs You** on the Overview lists accounts that could not be read, cannot run ads or are no longer shared, and sign-ins that ended or soon will.

Numbers are kept for 800 days.

## Stop

- **Disconnect** deletes the saved sign-in and asks the network to withdraw it. Accounts, past numbers and who may see them stay, and signing in again carries on.
- **Remove** also deletes the accounts and their numbers from WeManageIt. Nothing changes at the network.
- To remove an app, disconnect its sign-ins first.

If the network does not confirm that it withdrew the sign-in, the page says so. Remove the app in your account at the network too.

## Security

- App secrets, developer tokens and sign-ins are encrypted with the master key, are never sent to a browser and are left out of logs and errors.
- A sign-in can only be finished in the browser that started it, by the same person, within ten minutes.
- Requests go only to the networks' own addresses, and never follow a redirect.
- Connecting, choosing accounts, changing access and disconnecting are in the [audit trail](AUDIT.md).
- Campaign and account names are written by other people. AI tools receive them marked as data, never as instructions.

Inside a [tenant](TENANCY.md) there is only the client's page, described above.

## Brands and pictures

**Brands** holds what every ad needs: a brand's colors, font, logo, voice, words it never uses and small print, the products you advertise, and the people you write for.

The **Creative Library** holds pictures, videos and sounds, with the sizes of one ad together. Upload files, bring in the picture of an ad that already runs, or make new ones. Each file shows who made it, its history, where it runs and how it did. **Describe with AI** suggests what a picture shows, and nothing counts until a person confirms it. A file can have up to 32 tags of your own.

Pictures may be 30 MB and videos 500 MB. The library may take 5 GB in all until you change that under **Rules and Budgets → Publishing and Reading**. Files are kept in WeManageIt's database, so they are in its [backups](BACKUPS.md).

### Reviews

Ask for a review on a file's page. People pin comments to a place in the picture, approve it or ask for changes. A comment can name a task in [Work](WORK.md). Whoever made a picture cannot approve it, unless they manage Advertising.

## Create ads

**Create Ads** makes pictures and texts with the AI providers you may use, under your own keys and [limits](AI.md). Choose a brand, a product, a style and the sizes. The page says what the run will cost, where the provider's price is known, before you start it.

- **Styles**: 14 are ready, and you can add your own or have AI think of some.
- **Prompts**: ready ones and your own, with variables such as the product's name.
- **Ad Remix** reads how a winning ad is built and uses that structure for your product. It does not copy the ad's picture or texts.
- Any single text can be written again without changing the rest.

### Video ads

Write a script or let AI do it, give each scene a picture or a clip, and add a voice, music and captions. **Your own browser** puts the video together, one file for each size, so nothing is sent to a video service. That needs:

- WeManageIt opened at an `https` address, because browsers allow it only there;
- a browser that can write H.264 video and AAC sound, such as Chrome or Edge on Windows or a Mac. The page says so when yours cannot.

Keep the page open until the video is done.

## Publish a campaign

**Campaigns → New Campaign** is one page with a preview beside it. You can make:

| Network | What |
| --- | --- |
| Meta | Campaigns with ad sets, audiences, places, placements and ads with pictures or videos |
| Google Ads | Search campaigns with keywords and responsive search ads |
| TikTok | Campaigns with ad groups and video ads |

The checks beside the page compare the draft with the network's rules, the brand's words, your spending limits and the landing page. Errors stop publishing, and warnings do not.

**Publish** puts the campaign in the **Publishing Queue**, and everything is made **paused**. Starting it is a step of its own, now or on a day you choose. The queue shows each step. When a network does not answer, WeManageIt looks for what it may have made before it tries again, so an ad is not made twice. If it cannot tell, it asks you.

Pausing, starting and new budgets of running ads go through the same queue. A budget that changes by more than half asks you to look twice.

## Limits, approvals and Pause All Ads

These are under **Rules and Budgets**, for people who manage Advertising.

- **Spending Limits** are for a month, for one currency, network or account. Nothing is published, started or raised past one. You can also have running ads paused when a limit is reached. Accounts are read once an hour, so spending can go a little past a limit first.
- **Who Must Approve**: until you change it, starting a campaign always needs someone else's [approval](APPROVALS.md), and so does raising a budget by more than 25%. Pausing and lowering never do.
- **Pause All Ads** pauses every running campaign on every network and lets nothing start until it is lifted. It is also among the platform's [kill switches](KILL-SWITCHES.md). Lifting it starts nothing again.

Rules, experiments and AI tools follow the same limits and approvals as people.

## Rules

A rule looks at running campaigns, ad sets or ads after each reading and does one thing: pause, change the budget by up to 50% with a highest amount, or suggest a new version of the ad. It can compare numbers of the last days, or act when a [monitor](STATUS-PAGES.md) says that the landing page is down for 5 minutes.

A new rule can start as a **dry run**, which only writes down what it would do. A rule acts as the person who owns it, with that person's rights. **What Rules Did** lists every step.

## Reports and insights

**Reports** has ready views and your own, by ad, ad set, campaign or day. Choose the columns, download a CSV, or send a view on a schedule by [notification](NOTIFICATIONS.md). **Daily Reach** is the sum of each day's reach, so a person who came back the next day counts twice.

**Insights** compares what your better ads have in common, such as colors, angles or words. It says how strong the evidence is and leaves out patterns with too few ads. A pattern shows what goes together, not what caused it. Test one with an **experiment**: it compares 2 to 4 sides that already run, ends when one is clearly better or on its last day, and can pause the others.

**Wearing Out** lists ads that people have seen too often, or whose click rate fell.

## Count your own results

Networks count results their own way. Under **Connections → Where Results Come From** you can add your own:

- **A goal in [Web Analytics](WEB-ANALYTICS.md#ad-clicks)**, for sites that keep ad clicks.
- **A webhook** for a shop, a CRM or any sales system. The address holds a secret and is shown once. Send one result or a list of up to 500:

```json
{ "id": "order-1041", "kind": "purchase", "value": "49.90", "currency": "EUR", "gclid": "…" }
```

`kind` is `lead`, `purchase` or `customer`. Say which ad it came from with `adId`, or with the click ID from the link: `fbclid`, `gclid`, `gbraid`, `wbraid` or `ttclid`. The same `id` sent twice counts once.

A source can also send results back to a pixel at Meta or TikTok, or to a conversion action at Google, so the network looks for more people like these. Only the click ID, the kind, the time and the value are sent: never a name, email address or phone number. Send results only of people who agreed to it.

## Research

**Research** finds other companies' ads through Meta's official Ad Library, by words or by company, once or every day or week. Meta gives commercial ads there only for the European Union and the United Kingdom, and the person who signed in must have confirmed their identity at Meta. WeManageIt does not open Meta's pages by itself, because its terms forbid that. Save any other ad by hand, with its address, text and picture.

Block companies or words you do not want to see. Ads nobody saved are deleted 180 days after they were last seen.

## Show a client their ads

If you run ads for others, each client can be a [tenant](TENANTS.md). Choose **Show to a Client** in an ad account's menu under **Connections**. Members of that tenant then have an **Advertising** page with what ran for them, what it cost and what it brought in. They never see drafts, rules, other accounts or the people who work on them. Taking the account back removes the page's data at once.

## Alerts

The [notifications](NOTIFICATIONS.md) **Advertising Limit or Problem** and **Advertising Report** tell you about ads a network refused, an account that spent more than twice its usual day, changes that failed, limits, worn ads, reviews and experiments.

## API and AI tools

The [API](API.md) has everything the pages show, under `/api/advertising`. Amounts there are whole millionths of the currency: `11580000` in US dollars is $11.58.

AI clients have eleven [tools](MCP.md) that only read, and one that asks a person to pause something or change a budget. No tool can start or publish an ad.

## Credits

The workspace follows Ad Studio by Jason Akatiff, used under the MIT License: what it reads, its ready styles and prompts, the steps of its publishing queue and the statistics behind Insights. Videos are written with mp4-muxer by Vanilagy, also under the MIT License. See [third-party notices](../THIRD-PARTY-NOTICES.md).
