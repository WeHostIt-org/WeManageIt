# Migrating from Grafana

**Observe → Grafana Migration** reads a Grafana instance and brings over its dashboards, contact points, notification policies and mute timings. Alert rules have an import of their own, and people are set up again. You can also keep Grafana's stores: WeManageIt reads Prometheus, Loki and others as [external data sources](OBSERVABILITY.md#data-sources).

## What becomes what

| Grafana | WeManageIt | How |
|---|---|---|
| Dashboard and its folder | [Dashboard](DASHBOARDS.md) and folder | Grafana Migration, or one at a time with **Manage Dashboards → Import** |
| Data source | [Observe](OBSERVABILITY.md#data-sources) data source of the same kind | By hand, before the dashboards: the migration does not bring their secrets |
| Alert rule | [Alert rule](OBSERVABILITY.md#alerting) | **Alert Rules → Import**, with the Grafana format |
| Contact point | [Alerter](ALERTS.md) | Grafana Migration |
| Notification policies and mute timings | [Notification policies](OBSERVABILITY.md#notification-policies) and time intervals | Grafana Migration; the policy tree only when there is none here yet |
| Public dashboard and playlist | [The same](DASHBOARDS.md#public-dashboards) | Turned on again |
| Teams and roles | [Groups and rights](PERMISSIONS.md) | By hand |

## Steps

1. Add the data sources under **Observe**.
2. In Grafana, make a service account token that may read everything.
3. Open **Observe → Grafana Migration**, give the address and the token and choose **Read Grafana**. Nothing changes yet.
4. Open the migration, map each data source, choose what to bring over and apply it. The report says for each panel what imports and what does not.
5. Compare a few panels over the same time range.
6. Import the alert rules, and run them beside Grafana's for a while before you turn those off.

## What you gain

Metrics and logs of your servers arrive through the agents you already have. An existing Grafana can also keep reading from WeManageIt through its Prometheus and Loki query APIs. An alert can open an incident, page someone and start a Procedure.

## What is different

[Grafana feature parity](GRAFANA-PARITY.md) goes through 103 features one by one and says which match, which are partly there and which are not built. Read it for the panels and data sources you depend on. PromQL is WeManageIt's own implementation; [what it was checked against](PROMQL-CONFORMANCE.md) is written down. [Grafana Comparison](GRAFANA-COMPARISON.md) shows the same dashboard over the same data in both, measured for every release.

## What does not come over

Panel plugins without an equivalent (they import without data), grouping and group timings of notification policies, alert history, annotations stored in Grafana, users and API keys.
