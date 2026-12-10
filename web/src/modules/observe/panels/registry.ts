// The panel type registry, keyed by Grafana's type id (without "obs.").
// Each component is its own lazy chunk.
import { lazy } from "react";
import { defaultThresholds, type FieldConfigSource } from "../lib/fieldConfig";
import { frameLength, type Frame } from "../lib/frames";
import type { PanelTypeInfo } from "./types";

const fc = (
  defaults: FieldConfigSource["defaults"] = {},
): FieldConfigSource => ({ defaults, overrides: [] });
const reduceOptions = { values: false, calcs: ["lastNotNull"], fields: "" };

const has = (frames: Frame[], p: (f: Frame) => boolean) => frames.some(p);
const hasTime = (f: Frame) => f.fields.some((x) => x.type === "time");
const numbers = (frames: Frame[]) =>
  frames.reduce(
    (n, f) => n + f.fields.filter((x) => x.type === "number").length,
    0,
  );
const rows = (frames: Frame[]) =>
  frames.reduce((n, f) => Math.max(n, frameLength(f)), 0);
const isLogs = (f: Frame) =>
  f.meta?.type === "logs" || f.meta?.preferredVisualisationType === "logs";
const isTrace = (f: Frame) =>
  f.meta?.type === "trace" ||
  f.meta?.preferredVisualisationType === "trace" ||
  f.fields.some((x) => x.name === "spanID");
const isGraph = (f: Frame) =>
  f.name === "nodes" ||
  f.name === "edges" ||
  f.meta?.type === "node-graph-nodes" ||
  f.meta?.type === "node-graph-edges";
const isGeo = (f: Frame) =>
  f.fields.some((x) => /^(lat|latitude)$/i.test(x.name)) ||
  f.fields.some((x) => /^geohash$/i.test(x.name));
const isHeat = (f: Frame) =>
  f.meta?.type === "heatmap-rows" ||
  f.fields.some((x) => x.labels?.le !== undefined);
const isFlame = (f: Frame) =>
  f.name === "flamegraph" ||
  f.meta?.preferredVisualisationType === "flamegraph" ||
  (f.meta as { preferredVisual?: string } | undefined)?.preferredVisual ===
    "flamegraph";
const special = (frames: Frame[]) =>
  has(frames, (f) => isLogs(f) || isTrace(f) || isGraph(f) || isFlame(f));

export const panelTypes: Record<string, PanelTypeInfo> = {
  timeseries: {
    name: "Time series",
    description: "Lines, bars or points over time",
    component: lazy(() => import("./TimeSeries")),
    defaults: {
      options: {
        legend: {
          showLegend: true,
          displayMode: "list",
          placement: "bottom",
          calcs: [],
        },
        tooltip: {
          mode: "single",
          sort: "none",
          hideZeros: false,
          maxWidth: 0,
          maxHeight: 0,
        },
        timezone: [],
      },
      fieldConfig: fc({
        color: { mode: "palette-classic" },
        custom: {
          drawStyle: "line",
          lineInterpolation: "linear",
          lineWidth: 1,
          lineColor: "",
          fillOpacity: 0,
          fillColor: "",
          fillBelowTo: "",
          gradientMode: "none",
          showPoints: "auto",
          pointSize: 5,
          pointColor: "",
          pointSymbol: "circle",
          spanNulls: false,
          insertNulls: 0,
          stacking: { mode: "none", group: "A" },
          axisPlacement: "auto",
          axisLabel: "",
          axisColorMode: "text",
          axisWidth: 0,
          axisGridShow: true,
          axisCenteredZero: false,
          axisBorderShow: false,
          scaleDistribution: { type: "linear", log: 2, linearThreshold: 1 },
          thresholdsStyle: { mode: "off" },
        },
        thresholds: defaultThresholds(),
      }),
    },
    suggest: (f) =>
      special(f) ? 0 : has(f, hasTime) && numbers(f) && rows(f) > 1 ? 90 : 0,
  },
  stat: {
    name: "Stat",
    description: "A big value with a sparkline and its threshold",
    component: lazy(() => import("./Stat")),
    defaults: {
      options: {
        reduceOptions,
        colorMode: "value",
        graphMode: "area",
        justifyMode: "auto",
        textMode: "auto",
        orientation: "auto",
        wideLayout: true,
        showPercentChange: false,
        percentChangeColorMode: "standard",
        text: { titleSize: 0, valueSize: 0 },
      },
      fieldConfig: fc({
        color: { mode: "thresholds" },
        thresholds: defaultThresholds(),
      }),
    },
    suggest: (f) =>
      special(f) || !numbers(f)
        ? 0
        : rows(f) <= 1
          ? 85
          : numbers(f) <= 6
            ? 60
            : 40,
  },
  gauge: {
    name: "Gauge",
    description: "An arc with the value and the threshold's name",
    component: lazy(() => import("./Gauge")),
    defaults: {
      options: {
        reduceOptions,
        showThresholdMarkers: true,
        showThresholdLabels: false,
        orientation: "auto",
        sizing: "auto",
        minVizWidth: 75,
        minVizHeight: 75,
        text: { titleSize: 0, valueSize: 0 },
      },
      fieldConfig: fc({
        min: 0,
        max: 100,
        color: { mode: "thresholds" },
        thresholds: defaultThresholds(),
      }),
    },
    suggest: (f) => (special(f) || !numbers(f) ? 0 : numbers(f) <= 4 ? 55 : 25),
  },
  bargauge: {
    name: "Bar gauge",
    description: "Bars filled to the value: basic, segmented or gradient",
    component: lazy(() => import("./BarGauge")),
    defaults: {
      options: {
        reduceOptions,
        displayMode: "gradient",
        orientation: "auto",
        showUnfilled: true,
        valueMode: "color",
        namePlacement: "auto",
        sizing: "auto",
        minVizWidth: 8,
        minVizHeight: 16,
        maxVizHeight: 300,
        text: { titleSize: 0, valueSize: 0 },
      },
      fieldConfig: fc({
        min: 0,
        max: 100,
        color: { mode: "thresholds" },
        thresholds: defaultThresholds(),
      }),
    },
    suggest: (f) =>
      special(f) || !numbers(f)
        ? 0
        : numbers(f) >= 2 && numbers(f) <= 30
          ? 55
          : 30,
  },
  barchart: {
    name: "Bar chart",
    description: "Bars by category, grouped or stacked",
    component: lazy(() => import("./BarChart")),
    defaults: {
      options: {
        orientation: "auto",
        stacking: "none",
        showValue: "auto",
        groupWidth: 0.7,
        barWidth: 0.97,
        barRadius: 0,
        xField: "",
        colorByField: "",
        xTickLabelRotation: 0,
        xTickLabelMaxLength: 0,
        xTickLabelSpacing: 0,
        fullHighlight: false,
        text: { valueSize: 0 },
        legend: { showLegend: true, displayMode: "list", placement: "bottom" },
        tooltip: { mode: "single", maxWidth: 0, maxHeight: 0 },
      },
      fieldConfig: fc({
        color: { mode: "palette-classic" },
        custom: {
          fillOpacity: 80,
          lineWidth: 1,
          gradientMode: "none",
          axisPlacement: "auto",
          axisLabel: "",
          axisColorMode: "text",
          axisWidth: 0,
          axisGridShow: true,
          axisCenteredZero: false,
          axisBorderShow: false,
          scaleDistribution: { type: "linear", log: 2 },
          thresholdsStyle: { mode: "off" },
        },
      }),
    },
    suggest: (f) =>
      special(f)
        ? 0
        : has(
              f,
              (x) =>
                x.fields.some((y) => y.type === "string") &&
                x.fields.some((y) => y.type === "number"),
            )
          ? 80
          : 0,
  },
  table: {
    name: "Table",
    description: "Rows and columns with cell types, filters and sorting",
    component: lazy(() => import("./Table")),
    defaults: {
      options: {
        showHeader: true,
        showTypeIcons: false,
        cellHeight: "sm",
        footer: { show: false, reducer: ["sum"], countRows: false, fields: "" },
      },
      fieldConfig: fc({
        custom: {
          align: "auto",
          cellOptions: { type: "auto" },
          filterable: false,
          wrapText: false,
          inspect: false,
        },
        thresholds: defaultThresholds(),
      }),
    },
    suggest: (f) =>
      has(f, (x) => x.meta?.type === "table") ? 90 : f.length ? 40 : 0,
  },
  heatmap: {
    name: "Heatmap",
    description: "Counts per bucket over time",
    component: lazy(() => import("./Heatmap")),
    defaults: {
      options: {
        calculate: false,
        color: {
          mode: "scheme",
          scheme: "Blues",
          scale: "exponential",
          exponent: 0.5,
          steps: 9,
        },
        cellGap: 1,
        legend: { show: true },
        yAxis: {},
      },
      fieldConfig: fc({}),
    },
    suggest: (f) => (has(f, isHeat) ? 95 : 0),
  },
  histogram: {
    name: "Histogram",
    description: "How values are distributed in buckets",
    component: lazy(() => import("./Histogram")),
    defaults: {
      options: {
        combine: false,
        bucketCount: 30,
        legend: { showLegend: true, displayMode: "list", placement: "bottom" },
      },
      fieldConfig: fc({ custom: { fillOpacity: 80 } }),
    },
    suggest: (f) => (special(f) ? 0 : numbers(f) && rows(f) > 20 ? 30 : 0),
  },
  logs: {
    name: "Logs",
    description: "Log lines with level, time and labels",
    component: lazy(() => import("./Logs")),
    defaults: {
      options: {
        showTime: true,
        showLabels: false,
        showCommonLabels: false,
        wrapLogMessage: false,
        prettifyLogMessage: false,
        enableLogDetails: true,
        dedupStrategy: "none",
        sortOrder: "Descending",
      },
      fieldConfig: fc({}),
    },
    suggest: (f) => (has(f, isLogs) ? 100 : 0),
  },
  traces: {
    name: "Traces",
    description: "A trace's spans as a waterfall",
    component: lazy(() => import("./Traces")),
    defaults: { options: {}, fieldConfig: fc({}) },
    suggest: (f) => (has(f, isTrace) ? 100 : 0),
  },
  nodeGraph: {
    name: "Node graph",
    description: "Services and the calls between them",
    component: lazy(() => import("./NodeGraph")),
    defaults: { options: {}, fieldConfig: fc({}) },
    suggest: (f) => (has(f, isGraph) ? 100 : 0),
  },
  flamegraph: {
    name: "Flame graph",
    description: "A profile's stacks by share, with the top functions",
    component: lazy(() => import("./FlameGraph")),
    defaults: { options: { view: "both" }, fieldConfig: fc({}) },
    suggest: (f) => (has(f, isFlame) ? 100 : 0),
  },
  geomap: {
    name: "Geomap",
    description: "Locations on a world map",
    component: lazy(() => import("./Geomap")),
    defaults: {
      options: {
        view: { id: "fit" },
        layers: [{ type: "markers", config: { size: { min: 4, max: 14 } } }],
      },
      fieldConfig: fc({
        color: { mode: "thresholds" },
        thresholds: defaultThresholds(),
      }),
    },
    suggest: (f) => (has(f, isGeo) ? 90 : 0),
  },
  "state-timeline": {
    name: "State timeline",
    description: "State bands over time",
    component: lazy(() => import("./StateTimeline")),
    defaults: {
      options: {
        mergeValues: true,
        showValue: "auto",
        alignValue: "left",
        rowHeight: 0.9,
        legend: { showLegend: true, displayMode: "list", placement: "bottom" },
      },
      fieldConfig: fc({
        color: { mode: "thresholds" },
        thresholds: defaultThresholds(),
      }),
    },
    suggest: (f) =>
      special(f)
        ? 0
        : has(
              f,
              (x) =>
                hasTime(x) &&
                x.fields.some(
                  (y) => y.type === "string" || y.type === "boolean",
                ),
            )
          ? 70
          : 0,
  },
  "status-history": {
    name: "Status history",
    description: "Periodic states in a grid",
    component: lazy(() => import("./StatusHistory")),
    defaults: {
      options: {
        showValue: "auto",
        rowHeight: 0.9,
        colWidth: 0.9,
        legend: { showLegend: true, displayMode: "list", placement: "bottom" },
      },
      fieldConfig: fc({
        color: { mode: "thresholds" },
        thresholds: defaultThresholds(),
      }),
    },
    suggest: (f) =>
      special(f)
        ? 0
        : has(
              f,
              (x) =>
                hasTime(x) &&
                x.fields.some(
                  (y) => y.type === "string" || y.type === "boolean",
                ),
            )
          ? 60
          : 0,
  },
  text: {
    name: "Text",
    description: "Markdown or HTML, sanitized",
    component: lazy(() => import("./Text")),
    defaults: {
      options: { mode: "markdown", content: "" },
      fieldConfig: fc({}),
    },
    needsData: false,
  },
  alertlist: {
    name: "Alert list",
    description: "Alert rules and their states",
    component: lazy(() => import("./AlertList")),
    defaults: { options: { maxItems: 20, items: [] }, fieldConfig: fc({}) },
    needsData: false,
  },
  piechart: {
    name: "Pie chart",
    description: "Shares of a whole, as a pie or donut with labels",
    component: lazy(() => import("./PieChart")),
    defaults: {
      options: {
        reduceOptions,
        pieType: "pie",
        displayLabels: ["percent"],
        legend: {
          showLegend: true,
          displayMode: "table",
          placement: "right",
          values: ["value", "percent"],
        },
      },
      fieldConfig: fc({ color: { mode: "palette-classic" } }),
    },
    suggest: (f) =>
      special(f) || !numbers(f)
        ? 0
        : numbers(f) >= 2 && numbers(f) <= 8
          ? 45
          : 15,
  },
  dashlist: {
    name: "Dashboard list",
    description: "Starred, recent or searched dashboards",
    component: lazy(() => import("./DashList")),
    defaults: { options: { items: [] }, fieldConfig: fc({}) },
    needsData: false,
  },
  annolist: {
    name: "Annotations list",
    description: "Annotations in the time range",
    component: lazy(() => import("./AnnoList")),
    defaults: {
      options: { items: [], navigateToPanel: true },
      fieldConfig: fc({}),
    },
    needsData: false,
  },
  news: {
    name: "News",
    description: "Stories from a feed",
    component: lazy(() => import("./News")),
    defaults: { options: { items: [] }, fieldConfig: fc({}) },
    needsData: false,
  },
  candlestick: {
    name: "Candlestick",
    description: "Open, high, low and close per interval, with volume",
    component: lazy(() => import("./Candlestick")),
    defaults: {
      options: {
        mode: "candles+volume",
        candleStyle: "candles",
        colorStrategy: "open-close",
        colors: { up: "green", down: "red", flat: "gray" },
        includeAllFields: false,
        legend: { showLegend: true, displayMode: "list", placement: "bottom" },
        tooltip: { mode: "single" },
      },
      fieldConfig: fc({}),
    },
    suggest: (f) =>
      has(
        f,
        (x) =>
          hasTime(x) &&
          ["open", "high", "low", "close"].every((n) =>
            x.fields.some((y) => y.name.toLowerCase() === n),
          ),
      )
        ? 95
        : 0,
  },
  xychart: {
    name: "XY chart",
    description: "Points or lines of one numeric field against another",
    component: lazy(() => import("./XYChart")),
    defaults: {
      options: {
        mapping: "auto",
        legend: { showLegend: true, displayMode: "list", placement: "bottom" },
        tooltip: { mode: "single" },
      },
      fieldConfig: fc({
        color: { mode: "palette-classic" },
        custom: {
          show: "points",
          pointSize: { fixed: 5, min: 3, max: 15 },
          lineWidth: 1,
          axisPlacement: "auto",
        },
      }),
    },
    suggest: (f) =>
      special(f)
        ? 0
        : !has(f, hasTime) &&
            has(
              f,
              (x) => x.fields.filter((y) => y.type === "number").length >= 2,
            )
          ? 50
          : 0,
  },
  trend: {
    name: "Trend",
    description: "Series over a numeric x field that only grows",
    component: lazy(() => import("./Trend")),
    defaults: {
      options: {
        legend: { showLegend: true, displayMode: "list", placement: "bottom" },
        tooltip: { mode: "single" },
      },
      fieldConfig: fc({
        color: { mode: "palette-classic" },
        custom: {
          drawStyle: "line",
          lineInterpolation: "linear",
          lineWidth: 1,
          fillOpacity: 0,
          showPoints: "auto",
          pointSize: 5,
          axisPlacement: "auto",
        },
      }),
    },
    suggest: (f) =>
      special(f)
        ? 0
        : !has(f, hasTime) &&
            has(
              f,
              (x) => x.fields.filter((y) => y.type === "number").length >= 2,
            )
          ? 35
          : 0,
  },
  canvas: {
    name: "Canvas",
    description: "Text, values, shapes and links placed freely",
    component: lazy(() => import("./Canvas")),
    defaults: { options: { root: { elements: [] } }, fieldConfig: fc({}) },
  },
  custom: {
    name: "Custom panel",
    description: "Your own HTML, CSS and script, run in a sandbox",
    component: lazy(() => import("./Custom")),
    defaults: {
      options: { html: "", css: "", script: "" },
      fieldConfig: fc({}),
    },
  },
  placeholder: {
    name: "Not supported yet",
    description: "A panel type that is not built yet",
    component: lazy(() => import("./Placeholder")),
    defaults: { options: {}, fieldConfig: fc({}) },
    needsData: false,
  },
};

// panelTypeId strips Grafana's "obs." prefix and maps old type names.
export function panelTypeId(type: string | undefined): string {
  let t = (type ?? "").replace(/^obs\./, "");
  const old: Record<string, string> = {
    graph: "timeseries",
    singlestat: "stat",
    "grafana-piechart-panel": "piechart",
    "table-old": "table",
    "grafana-worldmap-panel": "geomap",
    "natel-discrete-panel": "state-timeline",
    "flant-statusmap-panel": "status-history",
    "heatmap-new": "heatmap",
    "jdbranham-diagram-panel": "nodeGraph",
  };
  t = old[t] ?? t;
  return t;
}

export type Suggestion = { type: string; name: string; score: number };

// suggestPanels ranks panel types for the frames' shape, best first.
export function suggestPanels(frames: Frame[]): Suggestion[] {
  const out: Suggestion[] = [];
  for (const [type, info] of Object.entries(panelTypes)) {
    if (!info.suggest) continue;
    const score = info.suggest(frames);
    if (score > 0) out.push({ type, name: info.name, score });
  }
  return out.sort((a, b) => b.score - a.score);
}
