# Grafana Comparison

The same data and the same dashboard in Grafana 13.4.1 (reading Prometheus 3.17.0) and in WeManageIt, compared by a program: what the queries answer, what the panels draw and print, and how they behave while refreshing every 5 seconds. Measured on 2026-12-28. [Grafana Feature Parity](GRAFANA-PARITY.md) lists what each has, feature by feature.

| Compared | Agrees |
| --- | --- |
| PromQL queries over 40 minutes of the same samples | 12 of 12 |
| Panels' data, after importing the dashboard from Grafana | 11 of 11 |
| Lines as drawn | 8 of 8 |
| Values as printed | 6 of 6 |

## Panels

The dashboard is made in Grafana, exported and imported into WeManageIt. Both then answer the same time range. Values agree when they are the same within one millionth. The labels WeManageIt adds to say where a series came from (`wmi_source`) are left out.

| Panel | Kind | Series | Points | Data |
| --- | --- | --- | --- | --- |
| Temperature | timeseries | 2 | 162 | Agrees |
| Requests by Status | timeseries | 2 | 82 | Agrees |
| Requests, Stacked | timeseries | 2 | 82 | Agrees |
| Temperature, Stepped | timeseries | 1 | 9 | Agrees |
| Error Ratio, Log Scale | timeseries | 1 | 41 | Agrees |
| Temperature Now | stat | 2 | 162 | Agrees |
| Mean Error Ratio | stat | 1 | 41 | Agrees |
| Requests in Total | stat | 1 | 81 | Agrees |
| Slowest Tenth | gauge | 1 | 41 | Agrees |
| Warmest by Room | bargauge | 2 | 162 | Agrees |
| Requests by Instance | table | 4 | 4 | Agrees |

## Drawing

Each chart is opened in a window of the same size in both, and the coloured line is read back from the picture, at 200 places across the plot. The distance is a share of the plot's height, so 1 % is about 5 pixels on a chart 500 pixels high. The lines are set to solid, because WeManageIt otherwise dashes the second line and those after it, so that colour is never the only difference. A line agrees when it is drawn in the same places (97 % or more) and is at most 1 % away at 95 % of them.

| Panel | Line | Drawn in the same places | Apart, median | Apart, 95th percentile | Result |
| --- | --- | --- | --- | --- | --- |
| Temperature | north | 100.0 % | 0.0 % | 0.1 % | Agrees |
| Temperature | south | 100.0 % | 0.0 % | 0.1 % | Agrees |
| Requests by Status | 200 | 100.0 % | 0.1 % | 0.1 % | Agrees |
| Requests by Status | 500 | 100.0 % | 0.1 % | 0.1 % | Agrees |
| Requests, Stacked | 200 | 100.0 % | 0.1 % | 0.2 % | Agrees |
| Requests, Stacked | 500 | 100.0 % | 0.1 % | 0.1 % | Agrees |
| Temperature, Stepped | north | 100.0 % | 0.1 % | 0.1 % | Agrees |
| Error Ratio, Log Scale | ratio | 100.0 % | 0.0 % | 0.1 % | Agrees |

The values panels print, whatever their layout:

| Panel | Kind | Grafana | WeManageIt | Result |
| --- | --- | --- | --- | --- |
| Temperature Now | stat | 15.00°C, 17.28°C | 15.00°C, 17.28°C | Agrees |
| Mean Error Ratio | stat | 65.0% | 65.0% | Agrees |
| Requests in Total | stat | 3.31K | 3.31K | Agrees |
| Slowest Tenth | gauge | 1s | 1s | Agrees |
| Warmest by Room | bargauge | 24.99°C | 24.99°C | Agrees |
| Requests by Instance | table | 1204, 200, 500, 601, 706, 803 | 1204, 200, 500, 601, 706, 803 | Agrees |

## Refreshing Every 5 Seconds

One value is written to both at the same moment, every second: the time it was sent. A panel shows it in each, refreshing every 5 seconds for 60 seconds, side by side in one browser. The age is how old the value on screen was, looked at ten times a second. Requests and what they brought are counted for the whole page, not the panel alone.

| | Updates | Time between them, median | Age on screen, median | Oldest | Requests | Received, uncompressed |
| --- | --- | --- | --- | --- | --- | --- |
| Grafana | 12 | 5.0 s | 3.5 s | 6.0 s | 25 | 6.1 KiB |
| WeManageIt | 12 | 5.0 s | 2.9 s | 5.4 s | 37 | 20.6 KiB |

## Queries

Each query runs over the same samples in Prometheus and in WeManageIt, every 30 seconds over 40 minutes. [PromQL Conformance](PROMQL-CONFORMANCE.md) covers the language in full.

| Query | What it is | Series | Points | Result |
| --- | --- | --- | --- | --- |
| `parity_temperature` | Raw gauge series | 2 | 162 | Agrees |
| `parity_temperature * 2 + 1` | Arithmetic on a series | 2 | 162 | Agrees |
| `rate(parity_requests_total[5m])` | Counter rate, with a counter reset | 4 | 324 | Agrees |
| `irate(parity_requests_total[2m])` | Instant rate | 4 | 324 | Agrees |
| `increase(parity_requests_total[10m])` | Counter increase | 4 | 324 | Agrees |
| `sum by (code) (rate(parity_requests_total[5m]))` | Aggregation by a label | 2 | 162 | Agrees |
| `sum(rate(parity_requests_total{code="500"}[5m])) / sum(rate(parity_requests_total[5m]))` | Ratio of two aggregations | 1 | 81 | Agrees |
| `avg_over_time(parity_temperature[10m]) + min_over_time(parity_temperature[10m]) - max_over_time(parity_temperature[10m])` | Average, minimum and maximum over time | 2 | 162 | Agrees |
| `delta(parity_temperature[10m])` | Gauge delta | 2 | 162 | Agrees |
| `histogram_quantile(0.9, sum by (le) (rate(parity_latency_seconds_bucket[5m])))` | Histogram quantile from classic buckets | 1 | 81 | Agrees |
| `topk(1, parity_temperature)` | Top series | 2 | 81 | Agrees |
| `parity_requests_total{instance=~"a\|b", code!="200"}` | Regular expression and negative matchers | 2 | 162 | Agrees |

## How It Is Made

The `grafana-comparison` pipeline job runs `web/tests/grafana-comparison.mjs` against a fresh Core, Prometheus and Grafana, and fails when anything above differs or when a refresh is late. It keeps this page and both apps' screenshots with the pipeline. Each release publishes the page of its own run; the copy in the source is the one last committed.
