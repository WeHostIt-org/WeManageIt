# Delivery Metrics

**Automation → Delivery Metrics** (`#Delivery%20metrics`) answers four questions about how you deliver software:

| Number | What it is |
| --- | --- |
| Deployment Frequency | Successful deployments a day, over the period |
| Lead Time For Changes | The median time from a commit to the end of the deployment that brought it |
| Change Failure Rate | The share of finished deployments that failed or caused trouble |
| Time To Restore | The median time from the start of an incident to its end |

Each number is shown against the same length of time before it. The page is in the full WeManageIt only: the smaller editions do not deploy anything.

**It measures services and teams, never people.** Who deployed, committed or approved something is not collected here, so there is nothing to rank anyone by. Nothing leaves your Core: there is no telemetry.

## Where deployments come from

- **WeManageIt itself.** Every finished deployment of a Stack, GitOps sync or container in the [Change Calendar](CHANGE-CALENDAR.md)'s history counts, without any setup. The last two years are taken over when Core first starts with this feature. A change that was blocked, skipped or cancelled is not a deployment.
- **Other pipelines**, through a [webhook source](#webhook-sources).

A **service** is what is deployed: a Stack, a GitOps sync, or a project of a webhook source. The **Services** tab lets you rename one, give it a team, set its environment, and count it as another service. Use **Count As** when a pipeline and a Stack deploy the same thing; both still count, so turn one of them off if they report the same deployment twice.

The **environment** comes from the Server's `env:` tag (`env:staging`) or from what the pipeline says. Only production environments count until you choose another one. A Server without a tag counts as production unless you change that in the settings.

## How the numbers are worked out

- **Lead time** starts at the time of the commit that was deployed. For a Git Stack, Core reads it from the repository; other pipelines send it. A deployment has no lead time when it brings nothing new (the same commit again), goes back to an earlier commit, failed, or when the commit's time is not known. It counts the newest commit of a deployment, not every commit in it.
- **A failed change** is a deployment that
  - failed,
  - was rolled back: a later deployment went back to an earlier commit, or has a rollback word in its title,
  - needed a hotfix: the next deployment has a hotfix word in its title,
  - was followed by an incident on the same service within 24 hours. The incident counts against the last deployment before it. An incident that names only a Server counts against the last deployment on that Server,
  - left its Stack unhealthy within 15 minutes, according to its alert.

  Each of these can be turned off or changed.
- **Time to restore** covers incidents that ended in the period. Overlapping incidents each count. Merged incidents and those suppressed by maintenance do not. An incident no service is known for counts only when no filter is set.
- **Late events** fall where they belong: a delivery that arrives an hour late changes the numbers as if it had come in time.
- **Days, weeks and months** begin at midnight in the time zone of the settings.

Definitions apply when the numbers are read. Changing one changes the past too, so periods stay comparable.

Averages hide the slow cases, so the page shows how lead and restore times are spread, and medians throughout. Open **Deployments** or **Incidents** to see exactly what a number is made of; **Export CSV** has every deployment of the period.

### Reference ranges

From five events on, a number also names a range. Ranges are guidance and not a goal: a service that is deployed once a month on purpose is not worse for it.

| | Top | High | Medium | Low |
| --- | --- | --- | --- | --- |
| Deployment frequency | At least once a day | At least once a week | At least once a month | Less often |
| Lead time | Up to 1 day | Up to 7 days | Up to 30 days | Longer |
| Change failure rate | Up to 5% | Up to 10% | Up to 15% | Higher |
| Time to restore | Up to 1 hour | Up to 1 day | Up to 7 days | Longer |

## Webhook sources

Administrators, and people with the **Delivery metrics** right, add a source under **Webhook Sources → New Source**. Core shows its address and secret once; **Rotate Secret** makes a new one.

- **GitLab:** add a webhook with the address and secret token, and turn on **Deployment events** and **Push events**. The environment's tier is used when it has one.
- **GitHub:** add a webhook with the address and secret, content type `application/json`, and the **Deployment statuses** and **Pushes** events.
- **Any other pipeline:** send a POST request after each deployment, with the secret as a bearer token:

```sh
curl https://wemanageit.example.com/hooks/delivery-metrics/SOURCE-ID \
  -H "Authorization: Bearer $SECRET" -H "Content-Type: application/json" \
  -d '{"id":"build-1024","service":"shop","environment":"production","state":"succeeded","commit":"0123456789abcdef","committedAt":"2026-03-02T09:00:00Z"}'
```

| Field | What it is |
| --- | --- |
| `id` | Names the deployment. Sending it again changes the same deployment |
| `service` | What was deployed |
| `state` | `succeeded` or `failed` |
| `environment`, `label`, `url` | Optional. `label` is searched for rollback and hotfix words |
| `at` | When it finished, RFC 3339. Now when left out |
| `commit`, `committedAt` | Give both for a lead time |
| `rollback`, `hotfix` | `true` marks the deployment as one |

A delivery is at most 1 MiB. A source may send 120 a minute and one address 300, 8 of them at once; more are answered with status 429. An unknown source, one that is off and a wrong secret get the same answer. Only the fields above are kept from a delivery; names and email addresses in it are not.

**Work:** a project in Work can take the events of a GitLab or GitHub source too, so issues link to their merge requests, builds and deployments without a second webhook. Choose the source under the project's [webhooks](WORK.md#webhooks), and turn on the merge request and pipeline events (GitHub: pull requests and workflow runs) here as well. Work passes over sources that are off, and a project keeps what it already has when the source is removed.

**Remove Source** says how many deployments came from the source and asks what happens to them. **Keep History**, the default, leaves them in every number under the source's name; nothing can change them any more. **Remove Its Deployments** deletes them for good, so past numbers change. If the same pipeline is connected again as a new source, its services appear anew: count the old ones as part of them under **Services**.

## Weekly report

Turn on **Send a weekly report to the Alerters** in the settings, and choose the day and hour. It goes out as a **Delivery Metrics Report** alert with the four numbers of the last seven days and the ten most deployed services, so route it to a channel whose readers may see all of them. **Send Report Now** sends one at once.

A dashboard can show the four numbers with the **Delivery metrics** widget.

## Who sees what

Everyone sees the services whose Stack or Server they may read, and numbers made of those only. Incidents they may not open count without their title. Services of webhook sources belong to no Server, so in resource mode only administrators and holders of the **Delivery metrics** right see them. The same people change services, sources and settings, and every change and export is in the audit log.

Tenants do not have this page: it reads the platform's own Stacks and incidents.

Deployments are kept for 730 days unless you change that. AI assistants connected over [MCP](MCP.md) can read the numbers and the deployments behind them, as the person they act for.
