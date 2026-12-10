# Date and time

Every date and time WeManageIt shows follows one set of choices: the time zone, the date format, the clock and the first day of the week. You choose your own; an administrator sets the default for everyone else. The API is not affected: it always sends and accepts times as RFC 3339 (ISO 8601) in UTC.

## Your settings

Open **Settings → Your Account → Date And Time**. Each choice is saved to your account as soon as you make it, so it follows you to every browser you sign in from and to the emails and reports WeManageIt writes for you.

| Setting | Choices |
|---|---|
| Time Zone | Leave it empty for **Automatic**, or type to search the time zones (such as `Europe/Berlin`) and pick one. Automatic uses the instance default, then your browser's own zone. |
| Date Format | **Automatic** (your browser's language decides), **Year-Month-Day** (`2026-12-08`), **Day/Month/Year** (`08/12/2026`), **Month/Day/Year** (`12/08/2026`) or **Day Month Year** (`8 Dec 2026`). Each shows today's date in that format. |
| Clock | **Automatic**, **12-Hour** or **24-Hour**. |
| First Day Of The Week | **Automatic** (your browser's language decides), **Monday**, **Sunday** or **Saturday**. |

**Preview** shows the current date and time with your choices, the zone they are in and the day weeks start on. **Reset Date And Time** sets everything back to Automatic.

For each setting, Automatic means "use the instance default", and when the default is also Automatic, your browser decides.

### Where it applies

- Every page: lists, details, tooltips and exports you open in the browser, including the **As Of** time a page shows when its data is not recent ([Page cache](LIVE-UPDATES.md#page-cache)).
- Relative times such as "45 days ago" stay as they are; hover over one to see the exact time in your format.
- Charts: time axes on dashboards and Observe panels use your zone and clock. A dashboard set to its own time zone keeps it; one set to the browser's zone uses yours.
- Calendars: the Change Calendar's month and week views, and the day pickers of schedules, maintenance windows, quiet hours and transfers, start on your first day of the week. A dashboard's "week starts on" left at its default uses yours.
- New schedules start in your time zone. A schedule always shows the time zone it runs in, and changing your settings never changes when anything runs.
- Emails and chat messages sent to one of your contact methods, compliance PDFs and vulnerability reports you download.

Date and time fields (the calendar pickers in forms) are drawn by your browser, so they show its own format and work in its own time zone.

## The instance default (administrators)

Open **Settings → General → Date And Time Defaults**. It has the same four settings and **Save Defaults**. The default applies to:

- people who left a setting on Automatic, in the web app;
- emails, chat messages and digests that do not go to one known person, such as a Channel's messages and a route's digest;
- vulnerability reports sent to the Alerters;
- the time of day of the Vulnerabilities **Full Scan** (UTC when the default is Automatic).

Automatic in the default leaves pages to each browser. In what Core writes itself (emails, digests, reports), where there is no browser, Automatic means UTC, dates as `2026-12-08` and a 24-hour clock: `2026-12-08 14:05 UTC`. Each time Core writes names its zone. Changes are audited as `settings.datetime`.

## What stays in UTC

- Public status pages and their feeds, which visitors open without signing in.
- JSON and CSV exports and report data, which keep RFC 3339 times so other tools can read them.
- Notes Core stores with a record (such as "Sent 14:05 UTC on its own" in a delivery log), which say UTC.

## API

| Request | What it does |
|---|---|
| `GET /api/me/datetime` | Your own settings (`own`) and the default (`instance`). |
| `PUT /api/me/datetime` | Saves yours: `timeZone` (`auto` or an IANA zone), `dateFormat` (`auto`, `ymd`, `dmy`, `mdy`, `dmony`), `clock` (`auto`, `12`, `24`), `weekStart` (`auto`, `monday`, `sunday`, `saturday`). Empty fields are `auto`. |
| `GET /api/settings/datetime` | The instance default. |
| `PUT /api/settings/datetime` | Saves the default. Administrators only; audited. |

## Desktop app

WeManageIt Desktop has the same four settings under **Date And Time** on its Appearance page, saved to your account with `PUT /api/me/datetime`, so the app and the browser follow one choice. The app reads them when you sign in; Automatic follows the default your administrator set, then the computer's locale and time zone. Every date and time the app draws itself follows them, and its Change Calendar starts the week on your first day. Web pages shown inside the app follow them too. Setting the default for everyone stays in the browser.
