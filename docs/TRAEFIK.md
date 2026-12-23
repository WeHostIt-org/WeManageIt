# Traefik

Shows where every request goes in [Traefik](https://doc.traefik.io/traefik/), version 2 or 3, and changes it through
plans that are checked before they are written and taken back when Traefik does not run them. It is a plugin:
install it from the [Marketplace](PLUGINS.md). It needs plugin API 20.

- **See**: routers, services and middlewares of every provider, the path of a request, the containers behind a route,
  routers that ask nobody who they are, routers with the same rule, certificates that end soon.
- **Change**: middlewares from templates, routers, services, server transports, TLS options with client certificates,
  and presets for many routers at once.
- **Watch**: request rates, server errors and answer times from Traefik's metrics, with alerts.
- **Plugins**: add, update and remove Traefik plugins in its static configuration.

## Connect

Traefik's API must be on. Keep it off the internet: bind it to a private address and let WeManageIt reach it through the
agent of the server Traefik runs on.

```yaml
# Traefik's static configuration
api:
  insecure: true # port 8080; publish it on 127.0.0.1 or a private address only
providers:
  file:
    directory: /etc/traefik/dynamic # only for making changes
    watch: true
metrics:
  prometheus: # optional
    addRoutersLabels: true
```

Add one connection per Traefik:

| Setting                                                               | For                                                                                                                        |
| --------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------- |
| Traefik Address, Traefik Is On A Private Network                      | Where the API answers, such as `http://10.0.0.5:8080`. A private address is refused until the switch says it is meant      |
| Reach It Through                                                      | The server Traefik runs on. Its containers are also matched to routes                                                      |
| Certificate Fingerprint                                               | For HTTPS with a self-signed certificate, when connecting directly                                                         |
| Sign-In                                                               | A user name and password or a token before the API. WeManageIt keeps them and adds them itself; the plugin never sees them |
| Alerts, Warn Before A Certificate Ends, Alert At…                     | What raises an alert                                                                                                       |
| Metrics Address                                                       | Traefik's Prometheus metrics                                                                                               |
| How Changes Arrive                                                    | WeManageIt writes the file, or only exports it                                                                             |
| Server With The Files, Dynamic Configuration Folder, File Permissions | Where WeManageIt writes its own file. The server needs Host Management and Allow File Changes                              |
| Allow Applying Plans, Approval Of Plans                               | The switch for changes, and whose approval they need                                                                       |
| Static Configuration File, Traefik Container, Allow Static Changes, … | See [Traefik plugins](#traefik-plugins)                                                                                    |
| CrowdSec Plugin Name, Certificate Allow List Plugin Name              | What the static configuration calls those plugins, for their middleware templates                                          |
| Workspace Views                                                       | See [Workspaces](#workspaces)                                                                                              |

Settings that decide what is written, where, or who approves it are guarded: changing one asks for what the action
itself asks for. By default that includes another administrator's approval, also for turning approvals off. A connection
that only reads needs no approval.

An installation with a single administrator need not be locked out. When nobody else could approve, that administrator
may approve their own request with a recent sign-in and a written reason, which is audited and sent as a notice. This is
off until it is turned on under **Automation → Approvals → Approval Settings**, which needs an Alerter outside the app
that got a test notice. It does not apply for 7 days (a setting there) after another administrator was suspended,
demoted or deleted, and as soon as there is a second administrator, their approval is needed.

## Making changes

A change is added to a **plan**. Nothing reaches Traefik until the plan is applied.

1. Add a middleware, router or service, attach something to a router, or apply a preset. Several changes can go into one
   plan.
2. The plan shows its difference as YAML, with secrets hidden, and says what deserves a second look, such as a
   protection being removed.
3. **Apply Plan** is for administrators who hold the Apply Traefik Plans right, since it writes a file on a server. It
   also needs the connection's switch, and by default another administrator's approval (see
   [the single administrator](#connect)). The approval is for exactly the plan that was shown; a plan changed afterwards
   is refused.
4. WeManageIt writes `wemanageit-traefik.yml` in one step and waits until Traefik says it loaded that very file. If it
   does not, or one of the new objects has an error, or a router that worked stops working, the earlier file is put back
   and the plan says why.

**Approval Of Plans** is Every Plan by default. _Plans That Change Or Take Over What Is In Use_ asks for approval of any
change to a router, service, chain, TLS options or a middleware that may protect something, of every override, and of a
new router unless each of its rule's branches names a host no other router answers for. New objects that stand alone and
changes to rate limits, compression and the like then go without. When Traefik cannot be read, approval is asked for.

**Undo With A New Plan** brings back what a plan changed. **Download YAML** gives the whole file, with a marker where
each secret belongs, for a Git repository. With _Export Only_, deliver it your own way and use **Check Delivery**.

WeManageIt writes only its own file. It never edits files you wrote, and finds edits made to its file by others: the
plan then says so and is applied only with Replace Outside Changes on. A copy of the replaced file is kept beside it as
`wemanageit-traefik.yml.wmi-backup`. When the earlier file cannot be put back, or the file on the server is not the one
WeManageIt wrote, an alert is raised until it is settled.

### Routes kept elsewhere

A route from container labels, Kubernetes, Pangolin or your own files stays where it is. **Attach** adds an _override_:
a router with the same rule, one more priority, the same service, and every middleware the original has plus the new
ones. Remove the override and the original answers again. When the original changes later, the override does not follow;
WeManageIt marks it out of date and raises an alert.

### Middleware templates

Rate limit, simultaneous requests, request size, IP allow list, basic, digest and forward authentication, client
certificate headers, security headers, CORS, custom headers, redirects, path prefixes, compression, retry, circuit
breaker, error pages, chains, and the CrowdSec bouncer and a certificate allow list for those plugins.

The values of custom headers are kept as secrets and shown as `(hidden)`; leave that text to keep a value. Header values
that rules compare are hidden in lists, plans and answers as well, except well-known ones such as `Content-Type`.

Users of basic authentication are given as `htpasswd -nB` lines. Passwords in the clear are refused.

**Import** copies a middleware of your own file into WeManageIt under a new name. Middlewares that may hold secrets are
not imported.

### Client certificates

**Add TLS Options** on the Security tab takes the certificate of the authority your clients' certificates come from:
your own, or the root of the step-ca add-on. Attach the options to a router. To let in only some certificates, install a
plugin that checks names, enter its name in the connection, and use the Client Certificate Allow List template.

## Rule tester

Enter an address, and the tester says which router answers, through what, and why the others do not. It reads the rules
only and sends nothing. A rule that is not in Traefik yet can be tried too. When the answer depends on the client's
address and none was given, it says so. Patterns are matched in time that grows only with their size and the address's,
so a pattern cannot keep the tester busy; one it does not read is said to be undecided.

The assistant, MCP clients and the command line can ask the same:

```
wmi plugin tool wemanageit.traefik explain url=https://app.example.com/api --connection Edge
```

## Traefik plugins

Traefik reads its plugins from its static configuration when it starts, so this restarts Traefik, and a plugin's code
sees every request. It has its own right (Change Traefik's Static Configuration), switch, approval and maintenance
window. Only administrators apply it.

- **Maintenance Window** takes lines such as `Sun 02:00-04:00` or `daily 23:00-01:00`. Until it is set nothing runs;
  write `any time` to have none. The Change Calendar is asked as well.
- Only an exact version is taken, such as `v1.4.2`. Nothing is updated by itself.
- The file is changed by a few lines; the rest stays as it is, comments included. A file WeManageIt cannot change that
  way (TOML, anchors, flow style) is left alone, and the lines to add are shown.
- WeManageIt restarts the container, then waits until Traefik is back and every router that worked works. If not, the
  earlier file is put back and Traefik is restarted again. Without a container name, restart Traefik yourself and use
  **Check After Restart**.
- A run that stopped half way no longer holds up others after twenty minutes. Its plan says how to check the file and
  can then be discarded.

**Plugin List Address** may name your own list of approved plugins, as JSON over https:

```json
[{
  "name": "geoblock",
  "module": "github.com/example/geoblock",
  "label": "Geo Block",
  "description": "Lets in only some countries.",
  "versions": ["v1.2.0", "v1.1.4"]
}]
```

## Flows

The Traefik node tests a request, reads a plan, and applies it. **Apply Plan** needs the plan's digest from **Get Plan**
and asks for an administrator's approval every time. The approval is for exactly those inputs, and the digest for
exactly that plan.

## Workspaces

A Traefik is shared by everyone behind it, so a workspace sees none of it by default. **Workspace Views** names the host
names a workspace may see, one view a line:

```
Shop = shop.example.com, *.shop.example.com
```

Give the view to a workspace on the connection. Its members then see one tab with the routes that answer for those host
names and nothing else: name, host names, state and how many servers are up. A route whose rule could match any other
host is left out. They see no addresses, middlewares, errors or other routes, and change nothing. Tenants do not see the
plugin.

## Security

- Traefik's API is never reached from a browser, and its answers are not repeated in errors.
- The tools for the assistant, MCP clients and the command line only read: WeManageIt lets them send GET and HEAD
  requests to Traefik and nothing else, and they reach no files.
- Settings that may hold a secret are hidden wherever Traefik's API repeats them.
- Secrets are kept in WeManageIt's encrypted storage and are in no plan, difference, export, log or audit entry. They
  are in the file Traefik reads, which is first made with the permissions you choose.
- Every name and value is checked against the settings WeManageIt knows, the file is read back before it is written, and
  `{{` is refused everywhere, since Traefik would run it as a template.
- Services and forward authentication may not point at the addresses clouds serve machine credentials from.

## Limits

- HTTP routers can be changed; TCP and UDP ones are shown.
- Traefik's API does not list TLS options and server transports of other files, so their names are taken as given.
- Certificate dates come from Traefik's metrics.
- Containers are matched on the server Traefik runs on, not in Kubernetes.
