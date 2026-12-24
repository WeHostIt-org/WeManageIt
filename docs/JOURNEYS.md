# Journeys

A **journey** is a [monitor](STATUS.md) that checks something in several steps: sign in, open the cart, place a test order. It goes down when a step fails, and says which one.

| Type | What a step is | Runs on |
|---|---|---|
| **Journey** | An HTTP request. Its answer can hand values, such as a token or an order number, to later steps | WeManageIt and agents |
| **Browser Journey** | An action in a headless Chromium: open an address, click, fill in, choose, press a key, wait, check | WeManageIt, or an agent with a browser runner |

Everything else works as it does for other monitors: intervals and retries, maintenance, Alerters, [incidents](INCIDENTS.md), tags, permissions, [status pages](STATUS-PAGES.md) and [service levels](OBSERVABILITY.md#slos). Prefer a Journey where an API gives the answer: it is lighter and breaks less often than a page.

## Create a journey

1. Open **Status → Monitors → New Monitor** and choose **Journey** or **Browser Journey** as the type.
2. Under **Steps**, name each step and say what it does.
3. Under **Expect**, say what must be true. Without an expectation, a request passes with a status code of 200 to 299.
4. Under **Save for Later Steps**, name a value, such as `order`. Later steps use it as `{{order}}`.
5. Put passwords and tokens under **Secrets**, never in a step: everyone who may read the monitor can read its steps.
6. Choose **Test Journey**. It runs once from WeManageIt with what is in the form, saves nothing and tells nobody.

A journey runs at most every minute, a browser journey every 5 minutes. The monitor's **Timeout** is for the whole journey; the usual 48 seconds is often too short for a browser, so raise it together with the interval.

### Values

| Take from | Write | Journey | Browser Journey |
|---|---|---|---|
| **JSON Path** | `data.items[0].id` | Yes | No |
| **Header** | The header's name | Yes | No |
| **Cookie** | The cookie's name | Yes | Yes |
| **Page Element** | A CSS selector, and an attribute if not its text | Yes | Yes |
| **Pattern** | A regular expression; its first group counts | Yes | Yes |
| **Address** | | No | Yes |

An expectation can also check the **Status Code** and the **Duration**, for a Journey the **Whole Answer**, and for a Browser Journey the **Page Title**.

A step's **Retries** (up to 3) repeat it straight away. Use them only for a step that can safely be sent twice; the monitor's own retries repeat the whole journey.

### Example: an order through an API

```json
{
  "name": "Place an order",
  "type": "journey",
  "intervalSeconds": 300,
  "spec": {
    "journey": {
      "secrets": { "PASSWORD": "…" },
      "steps": [
        {
          "name": "Sign in",
          "method": "POST",
          "url": "https://shop.example.com/api/login",
          "body": "{\"user\":\"check@example.com\",\"password\":\"{{PASSWORD}}\"}",
          "save": [{ "name": "session", "from": "json", "expr": "token" }]
        },
        {
          "name": "Create the order",
          "method": "POST",
          "url": "https://shop.example.com/api/orders",
          "headers": { "Authorization": "Bearer {{session}}" },
          "body": "{\"sku\":\"test-item\"}",
          "acceptedStatusCodes": ["201"],
          "save": [{ "name": "order", "from": "json", "expr": "data.id" }]
        },
        {
          "name": "Read it back",
          "url": "https://shop.example.com/api/orders/{{order}}",
          "headers": { "Authorization": "Bearer {{session}}" },
          "expects": [
            { "from": "json", "expr": "data.state", "operator": "==", "value": "open" },
            { "from": "duration", "operator": "<", "value": "800" }
          ]
        }
      ]
    }
  }
}
```

### Example: signing in through a browser

```json
{
  "name": "Sign in",
  "type": "browser-journey",
  "intervalSeconds": 600,
  "spec": {
    "timeoutMs": 90000,
    "journey": {
      "hosts": ["shop.example.com", "*.cdn.example.com"],
      "secrets": { "PASSWORD": "…" },
      "steps": [
        { "name": "Open the shop", "action": "open", "url": "https://shop.example.com/login" },
        { "name": "User name", "action": "fill", "selector": "#user", "value": "check@example.com" },
        { "name": "Password", "action": "fill", "selector": "#password", "value": "{{PASSWORD}}" },
        { "name": "Submit", "action": "click", "selector": "button[type=submit]" },
        {
          "name": "See the account",
          "action": "check",
          "expects": [{ "from": "css", "expr": "h1", "operator": "contains", "value": "Your account" }]
        }
      ]
    }
  }
}
```

A step waits up to 10 seconds, or its own timeout, for its element and for what it expects. There are no scripts: a journey can do only what this list has.

## Runs

The monitor's **Runs** tab lists every run with its result. Open one to see each step on a time line. For a request the time is split into DNS, connect, TLS, waiting and receiving. A browser run also shows the page's slowest and failed requests (addresses without their query), errors the page wrote to its console, and hosts it asked for that are not allowed.

Passed runs are kept for 3 days and failed ones for 30; change both under **Status Settings**. **Clear history** removes them too.

## Several places

Choose agents under **Vantage Points** as for other monitors. **Vantage Points Compared** on the Runs tab puts the latest run from each place side by side, step by step, so a slow or failing step in one region stands out. Whether one place, most or all must fail before the monitor goes down is the monitor's [agreement](STATUS.md#consensus).

- An agent runs a journey only from its plan. **Check Now** runs it from WeManageIt.
- An agent runs a browser journey only when agents are chosen for it and the monitor has a browser runner's address.
- Agents never send screenshots.

## Safety

- **Hosts.** A run reaches only the hosts on its list, or, with an empty list, those written in its steps. This holds for redirects, for addresses made from saved values and for everything a page loads. Addresses of cloud metadata services are always refused, and so is a public host whose name suddenly leads to a private address.
- **Pages.** A page has no way of its own to the network: WeManageIt makes or carries every connection and checks where it really goes. Service workers, shared workers, peer connections and new windows are not available to pages.
- **Cookies.** Every run starts empty, and no two journeys share anything.
- **Secrets.** They are encrypted and never returned. In messages, addresses, console lines and headers they show as `***`. Values saved from cookies and tokens are masked as well.
- **Other hosts.** When a change lets a journey reach a new host, use HTTP instead of HTTPS, another proxy or another browser runner, its stored secrets must be entered again.
- **Credentials.** Instead of storing a secret with the monitor, **Use a Credential** reads a field of one from [Credentials](CREDENTIALS.md) for every run, as the person who last changed the journey. When that person can no longer use it, the journey goes down and says so. Agents get it only if they are trusted. Where the secret [needs a second administrator](SECRETS.md#require-a-second-administrator), the journey is down until one agrees, and again after its steps, hosts, proxy or browser runner change.
- **Limits.** 30 steps, 50 hosts, 20 secrets, 10 redirects a step. A page may make 1,000 requests and load 64 MB. Two browser journeys run at a time.

Use an account made for checks, with test data only.

### Screenshots

A browser journey can keep a screenshot of the page when a step fails. This is **off** until you turn it on. Password fields, fields filled from a secret and the secrets' values elsewhere on the page are covered, and frames, canvases and videos are left out, but other personal data on the page is not. Screenshots are encrypted, kept for 7 days (1 to 30), and shown only to people who may change the monitor. Each view is recorded in Activity.

## Browser runner

WeManageIt uses the Chromium set under **Status Settings**, or the monitor's **Remote Browser**. A remote browser is a container of its own, which keeps web pages away from WeManageIt:

```yaml
services:
  browser:
    image: chromedp/headless-shell:stable
    command: ["--no-first-run", "--disable-extensions"]
    init: true
    read_only: true
    tmpfs: ["/tmp"]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    cpus: 1
    mem_limit: 1g
    pids_limit: 300
    shm_size: 256m
    networks: [browser]
networks:
  browser: {}
```

- Pin the image to a digest, and update it with Chromium's security releases.
- Never publish its port. Whoever reaches it controls the browser, so only WeManageIt or the agent should share its network.
- Enter `ws://browser:9222` as the **Remote Browser**.
- With a remote browser, WeManageIt makes the page's requests itself and hands the answers over; the browser's window has no way out. The container therefore needs no outgoing traffic for journeys, and a [firewall rule](FIREWALL.md) can forbid it. WebSockets and event streams do not work there; use the Chromium under **Status Settings** for pages that need them.
- The browser has to allow private windows with their own proxy, as Chromium does. If it does not, the check fails and says so.

The **Renderer** [add-on](ADDONS.md) is the same kind of browser and can serve as the runner on WeManageIt's own server.

## Who can do what

Viewers see journeys and their runs. Operators check, pause and resume. Administrators, and people with write on the monitor, change them and see screenshots; testing a draft needs an administrator. AI and [MCP](MCP.md) clients can read runs with `wmi_journey_runs`.

Journeys, like all of Status, belong to the platform and are closed to [tenants](TENANCY.md).

## API

| | |
|---|---|
| `GET /api/uptime/monitors/{id}/journey-runs` | The latest run per vantage point, and runs newest first (`state`, `vantage`, `before`, `limit`) |
| `GET /api/uptime/monitors/{id}/journey-runs/{run}` | One run, with a page's requests and console |
| `GET /api/uptime/monitors/{id}/journey-runs/{run}/screenshot` | The failed page (JPEG) |
| `POST /api/uptime/journeys/test` | Run a journey once without saving it |

Create and change journeys as [monitors](STATUS.md#api). In `spec.journey.secrets`, a name with an empty value keeps the stored one, and a name left out is removed. On the command line, `wmi journeys list`, `runs`, `show` and `test` do the same: `wmi journeys test checkout.yaml` runs a `{type, spec}` file once and exits 1 when it fails, so a pipeline can stop on it.
