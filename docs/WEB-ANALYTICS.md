# Web Analytics

**Observe → Web Analytics** (`#observe/web-analytics`) counts the visits of your own websites: how many people come, what they read, where they come from and what they do. It sets no cookie, keeps nothing in the browser and stores nothing that says who someone is. It is in the full WeManageIt and in [WeObserveIt](WEOBSERVEIT.md), and tenants have it for their own sites.

The numbers stay in your WeManageIt. Neither the script nor Core sends anything to anyone else: WeManageIt has no telemetry.

## Add a site

1. Choose **Add Site**, name it and list its domains, such as `example.com`. Names below a domain count too; pages anywhere else are refused.
2. Put the line from the **Install** tab in the head of every page:

```html
<script defer src="https://wemanageit.example.com/hooks/web-analytics/script.js" data-site="SITE-KEY"></script>
```

3. Open the site. The visit shows in **Live** at once.

The site's visitors must be able to reach WeManageIt's address. If only part of WeManageIt is public, publish the paths below `/hooks/web-analytics/`. A site with a content security policy needs WeManageIt's address in `script-src` and `connect-src`.

The script counts page views (also in sites that change pages without loading them), links to other sites and downloads. Count anything else by name, for example when someone signs up:

```js
wmiAnalytics("signup")
```

Never put a name, an email address or an account number in an event's name.

### What the script does not send

The script sends a page's address without its fragment (what follows `#`), and of a referrer only the website. Query parameters whose names end with a word such as `token`, `code`, `key`, `password`, `signature`, `session` or `email` stay in the visitor's browser. The platform's administrators change the list under **Platform Limits → Parameters Never Sent**; browsers pick the change up within an hour.

## From your server

A server can send events the browser cannot, with the secret shown once when the site is added:

```sh
curl https://wemanageit.example.com/hooks/web-analytics/events \
  -H "Authorization: Bearer $SECRET" -H "Content-Type: application/json" \
  -d '{"site":"SITE-KEY","kind":"event","name":"signup","url":"https://www.example.com/welcome","address":"203.0.113.7","userAgent":"Mozilla/5.0 …"}'
```

`kind` is `view` or `event`. `address` and `userAgent` are the visitor's, so the event joins their visit; they are used as described below and not stored. **Rotate Secret** replaces the secret at once.

## From the access log

A site can be counted from Traefik's access log instead, with nothing in its pages. An administrator chooses the Server in **Site Settings → Count Pages From**. Its agent reads the log and sends only the pages of the site's domains. The log must be in JSON and keep the `User-Agent` header, since people cannot be told from crawlers without it. Keep `Referer` to see sources, and `Sec-Gpc` and `Dnt` so that those choices are respected.

A log cannot see visits a cache answers, events or outbound links. Use the log or the script for a site, not both.

## What is kept, and what is not

| Seen | Kept |
| --- | --- |
| IP address | Never. It is used once for a hash and a country, in memory |
| User agent | Only the kind of device, the browser and the operating system, without versions |
| Page address | The path. The query is dropped except for parameters you name; parameters that may hold a secret or say who someone is cannot be named. Email addresses, long numbers and tokens in a path are masked |
| Referrer | The host only |
| Campaign (`utm_source`, `utm_medium`, `utm_campaign`) | As written, cut to length |
| Country | From the [GeoIP database](FIREWALL.md) when it is set up, or from a trusted proxy that adds the country. No region or city |

A visitor is told from another by a hash of the address, the user agent and a random salt. Each site has its own salt, made anew each day and deleted after it, so a hash cannot be turned back, repeated, or followed to another day or site. That is why someone who comes back tomorrow counts as a new visitor, and why the visitors of a month are the sum of its days.

A browser that sends **Do Not Track** or **Global Privacy Control** is not counted at all, unless you turn that off for a site. Crawlers, link previews and monitors are not counted either. Whether you need consent or a notice depends on where you and your visitors are; this page is not legal advice.

Visits are deleted after 24 months. Choose 1 to 60 months for each site.

## Read the report

The overview shows visitors, visits, page views, bounce rate and visit duration against the same length of time before, the trend, and breakdowns by page, source, country, device and event. A visit ends after 30 minutes without activity. A bounce is a visit with one page view and no event.

Select a value to see only its visits; select several to combine them. **Save View** keeps the period and filters for everyone who may see the site. **Export CSV** and **Export JSON** download what the page shows.

**Goals** count the visits that reached a page or sent an event. A `*` at the end matches whatever follows, such as `/docs/*`.

**Funnels** show how many visits go through 2 to 10 steps in order, such as Shop, Cart and Paid. Each step is a page or an event, matched as a goal is. Someone may open other pages between two steps; a step counts once it comes after the one before it, in the same visit. For each step the report gives its visits, their share of the visits that began, and their share of those at the step before. A site has up to 20 funnels, added in its settings. They follow the filters, leave out imported numbers, and show in shared reports as goals do.

**Live** shows who is on the site now (the last 5 minutes), page views by minute, and the pages that are open.

The **Web analytics** dashboard widget shows a site's five numbers.

## Share a report

**Sharing and Import → New Share Link** makes a link that shows this site's report to anyone who has it, without signing in, for 1 to 365 days. The link is shown once. It gives access to nothing else, and stops working when you remove it.

## Import earlier numbers

Choose a CSV file with a date column and visitors or page views, and optionally one of page, source, referrer, medium, campaign, country, device, browser, operating system or event. Column names as other tools write them are understood. A file is at most 10 MiB. Days the site already counted itself are skipped, and importing a file again replaces its numbers. Imported totals have no visits behind them, so filters leave them out.

## Ad clicks

Ad networks put an ID on the link that someone clicked: `fbclid`, `gclid`, `gbraid`, `wbraid` or `ttclid`. It is dropped like other parameters unless you turn on **Keep Ad Clicks** in the site's settings. Then the ID that began a visit is kept with it, so [Advertising](ADVERTISING.md#count-your-own-results) can say which ad led to a goal and, if you choose so there, tell the network.

The network may be able to tell who clicked. Say in your privacy notice that you keep this ID, and ask for consent where the law wants it. This is off for every site until someone turns it on, and tenants' sites do not have it.

## Reports by message

A site can send its numbers every Monday or on the first of the month, as a **Web Analytics Report** [alert](ALERTS.md). Tenants' sites do not have this yet.

## Limits

- An event is at most 8 KiB. One address may send 120 a minute (IPv6 addresses of one /64 network count as one) and one site 6,000; more are refused. Each Core counts 64 at once, 16 of them for one site or one address.
- Each tenant, and the platform, may keep 2,000,000 imported rows, or as many as a tenant's quota *Imported Web Analytics Rows* says. **Sharing and Import** shows how many are used. An import that would pass it changes nothing.
- The platform's administrators change how many events are counted at once and the imported rows under **Platform Limits**, on the page's title.
- A tenant's plan can limit its events in a month ([Plans and quotas](TENANTS.md#plans-quotas-and-usage)). Events past the limit are not counted, and the page says how many.
- Someone who knows a site's key can send made-up visits, as with any script in a page. The domain check stops other sites' pages, not a program. Treat the numbers as measurements, not as proof.

## Who sees what

| Role | May |
| --- | --- |
| Administrators, and holders of the **Web analytics** right | Everything on this page. Only administrators choose an access log |
| Holders of the **Read web analytics** right | Read the reports |
| Members of a tenant | Read their tenant's sites. Its Owners and Admins manage them |

Changes, exports, imports and share links are in the audit log. AI assistants connected over [MCP](MCP.md) can read sites and reports, as the person they act for.