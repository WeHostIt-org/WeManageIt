# Advertising

**Advertising** shows what your campaigns spend and bring in at Meta, Google Ads and TikTok, next to the sites and services they point to. It reads your ad accounts and changes nothing at a network: it cannot create, start, stop or pay for an ad.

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

WeManageIt asks for the `ads_read` permission only. While the app is in development, only people with a role in the app can sign in, which is enough for your own accounts.

Meta's sign-ins end after about 60 days and cannot be renewed in the background. **Needs You** says so a week before.

### Google Ads

You need two things:

- An OAuth client of the type **Web application** in a [Google Cloud project](https://console.cloud.google.com/apis/credentials) where the Google Ads API is enabled, with the return address among its authorized redirect URIs.
- A **developer token** from the API Center of a Google Ads manager account. A token with test access reads test accounts only; ask Google for a higher level to read real ones.

Google has no read-only permission for Google Ads, so its consent page says that WeManageIt can manage your campaigns. WeManageIt only reads. To be certain, sign in as a Google account that has **Read only** access in Google Ads.

Google's sign-ins do not end by themselves, except that an OAuth consent screen left in testing ends them after seven days. Accounts below a manager account are found too.

### TikTok

Make an app in [TikTok API for Business](https://business-api.tiktok.com/portal/) with the return address as its redirect address and permission to read ad accounts, campaigns and reports. TikTok reviews new apps before they can be used.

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
| Creator | Make ads and use the library |
| Buyer | Draft campaigns and change budgets within limits |
| Publisher | Publish and start campaigns |
| Admin | Choose who may use the account |

Each level includes the ones above it. Making ads, budgets and publishing are not built yet, so for now creators, buyers and publishers see what viewers see.

## What the numbers mean

- **Each account keeps its own currency.** Amounts of different currencies are never added together: every currency has its own chart.
- **Days are the account's own**, in the time zone set at the network. The period ends today, in UTC, so an account far to the west has an empty last day for some hours.
- **Results** are what the network counts for the campaign's own goal: leads for one campaign, purchases or clicks for another. Compare a campaign with itself before you compare it with another.
- **Cost per result** is the spend divided by the results. It says **No results** instead of zero when there are none.
- **Budget** says **Set lower down** when the budget belongs to the campaign's ad sets.

## When accounts are read

Each account in use is read once an hour. Every reading covers the last 3 days, and one reading a day covers the last 30, because networks go on changing past days. **Read Now** in an account's menu reads it at once.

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

Tenants do not have this workspace: it is closed inside a [tenant](TENANCY.md).

## API and AI tools

The [API](API.md) has everything the pages show, under `/api/advertising`. Amounts there are whole millionths of the currency: `11580000` in US dollars is $11.58.

AI clients have two [tools](MCP.md) that only read: `wmi_advertising_overview` and `wmi_advertising_campaigns`.

## Credits

Which accounts, campaigns and numbers are read, and how the sign-ins work, follows Ad Studio by Jason Akatiff, used under the MIT License. See [third-party notices](../THIRD-PARTY-NOTICES.md).
