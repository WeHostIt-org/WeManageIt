# Date & Time

Date & Time works with dates on each item: it gets the current date, adds or subtracts time, formats a date, extracts a part, works out the difference between two dates, rounds a date, or changes its time zone. It uses the same `DateTime` library as [expressions](../FLOWS.md#expressions), so a date the node writes reads the same as one an expression writes.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Operation (`operation`) | `now`, `add`, `subtract`, `format`, `extract`, `difference`, `round` or `timezone`. | `format` |
| Include the time (`includeTime`) | With `now`: off gives the date alone, such as `2026-11-04`. | on |
| Date (`date`) | Required for every operation but `now` and `difference`: an ISO 8601 date, a number of Unix milliseconds, or a `DateTime`, such as `{{ $json.createdAt }}`. | none |
| Start date (`startDate`) | With `difference`: the earlier date. | none |
| End date (`endDate`) | With `difference`: the later date. | none |
| Amount (`amount`) | With `add` and `subtract`: how many units. | `1` |
| Unit (`unit`) | With `add`, `subtract`, `difference` and `round`: `years`, `quarters`, `months`, `weeks`, `days`, `hours`, `minutes`, `seconds` or `milliseconds`. | `days` |
| Format (`format`) | With `format`: `iso`, `date`, `time`, `sql`, `rfc2822`, `http`, `millis`, `seconds`, `relative` or `custom`. | `iso` |
| Custom format (`customFormat`) | With `custom`: tokens such as `yyyy`, `MM`, `dd`, `HH`, `mm`, `ss`, `EEE`; text in `'quotes'` is kept. See the [token table](../FLOWS.md#expressions). | `yyyy-MM-dd HH:mm` |
| Part (`part`) | With `extract`: `year`, `quarter`, `month`, `weekNumber`, `day`, `weekday`, `ordinal`, `hour`, `minute`, `second` or `millisecond`. | `year` |
| Round (`round`) | With `round`: `down` to the start of the unit, `up` to its end. | `down` |
| Time zone (`zone`) | An IANA name such as `Europe/London`. Empty is the Flow's time zone. Required for `timezone`. | none |
| Output field (`outputField`) | Where the result goes; a dotted path sets a nested field. | per operation |

The default output fields are `currentDate` (`now`), `newDate` (`add`, `subtract`), `formattedDate` (`format`), `datePart` (`extract`), `timeDifference` (`difference`), `roundedDate` (`round`) and `convertedDate` (`timezone`).

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: each input item with the result added, paired with it.

Dates are read in order as ISO 8601, then as an HTTP date (`Tue, 03 Nov 2026 10:30:00 GMT`). A date without an offset is in the Flow's time zone. When **Time zone** is set, the date is moved to that zone before the operation, which changes its offset and where days begin.

| Operation | Result |
|---|---|
| `now` | The current date and time as ISO text, or the date alone. |
| `add`, `subtract` | ISO text. Days, weeks, months and years keep the time of day across summer time changes. |
| `format` | Text in the format; a number for `millis` and `seconds`; `relative` gives text such as *in 3 days*. |
| `extract` | A number. `weekday` is 1 for Monday. |
| `difference` | **End date** minus **Start date**, as a number of **Unit**s, with a fraction. |
| `round` | ISO text: the start of the unit (`down`), or its last millisecond (`up`). Weeks start on Monday. |
| `timezone` | ISO text of the same moment in **Time zone**. |

## Examples

Item `{"at": "2026-11-03T10:30:00Z"}`, in a Flow whose time zone is UTC:

| Operation | Settings | Result |
|---|---|---|
| `add` | 2 `days` | `"newDate": "2026-11-05T10:30:00.000Z"` |
| `subtract` | 1 `months` | `"newDate": "2026-10-03T10:30:00.000Z"` |
| `format` | `custom`, `dd/MM/yyyy HH:mm` | `"formattedDate": "03/11/2026 10:30"` |
| `extract` | `weekday` | `"datePart": 2` |
| `difference` | start `2026-11-01`, end `{{ $json.at }}`, `hours` | `"timeDifference": 58.5` |
| `round` | `days`, `down` | `"roundedDate": "2026-11-03T00:00:00.000Z"` |
| `timezone` | `America/New_York`, output field `local` | `"local": "2026-11-03T05:30:00.000-05:00"` |

## Limits and Errors

- Each item's operation may take at most 2 seconds.
- A value that is not a date fails the node, naming the item: *the date "soon" is not a date*. An empty date fails too.
- An unknown time zone is a save problem, or an error when it comes from an expression.
- An **Amount** that is not a number fails the node.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
