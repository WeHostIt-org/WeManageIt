// The panel options WeManageIt draws, by panel type, in Grafana's option
// paths. scripts/panel-options.mjs compares this with Grafana's panel
// schemas (scripts/grafana-panel-options.json) and writes
// docs/PANEL-OPTIONS.md. List an option here only when the panel reads it;
// optionsCatalog.test.ts checks that every default in the registry is
// listed. notApplicable names Grafana options that have no meaning here,
// with the reason, so the report says so instead of calling them missing.

export type OptionSupport = {
  options: string[];
  custom: string[];
  notApplicable?: Record<string, string>;
};

// Standard field options every panel reads through the field config.
export const standardOptions = [
  "unit",
  "min",
  "max",
  "fieldMinMax",
  "decimals",
  "displayName",
  "color.mode",
  "color.fixedColor",
  "color.seriesBy",
  "noValue",
  "thresholds",
  "mappings",
  "links",
  "description",
];

const legend = [
  "legend.showLegend",
  "legend.displayMode",
  "legend.placement",
  "legend.calcs",
  "legend.width",
  "legend.sortBy",
  "legend.sortDesc",
];
const tooltip = [
  "tooltip.mode",
  "tooltip.sort",
  "tooltip.maxWidth",
  "tooltip.maxHeight",
];
const reduce = [
  "reduceOptions.values",
  "reduceOptions.limit",
  "reduceOptions.calcs",
  "reduceOptions.fields",
];
const axis = [
  "axisPlacement",
  "axisColorMode",
  "axisLabel",
  "axisWidth",
  "axisSoftMin",
  "axisSoftMax",
  "axisGridShow",
  "axisCenteredZero",
  "axisBorderShow",
  "scaleDistribution.type",
  "scaleDistribution.log",
];
const hideFrom = ["hideFrom.tooltip", "hideFrom.legend", "hideFrom.viz"];

export const optionCatalog: Record<string, OptionSupport> = {
  timeseries: {
    options: [...legend, ...tooltip, "tooltip.hideZeros", "timezone"],
    custom: [
      "drawStyle",
      "gradientMode",
      "thresholdsStyle.mode",
      "transform",
      "lineColor",
      "lineWidth",
      "lineInterpolation",
      "lineStyle.fill",
      "lineStyle.dash",
      "fillColor",
      "fillOpacity",
      "fillBelowTo",
      "showPoints",
      "pointSize",
      "pointColor",
      "pointSymbol",
      ...axis,
      "scaleDistribution.linearThreshold",
      "barAlignment",
      "barWidthFactor",
      "barMaxWidth",
      "stacking.mode",
      "stacking.group",
      ...hideFrom,
      "spanNulls",
      "insertNulls",
    ],
  },
  stat: {
    options: [
      ...reduce,
      "orientation",
      "text.titleSize",
      "text.valueSize",
      "textMode",
      "wideLayout",
      "colorMode",
      "graphMode",
      "justifyMode",
      "showPercentChange",
      "percentChangeColorMode",
    ],
    custom: [],
  },
  gauge: {
    options: [
      ...reduce,
      "orientation",
      "text.titleSize",
      "text.valueSize",
      "showThresholdLabels",
      "showThresholdMarkers",
      "sizing",
      "minVizWidth",
      "minVizHeight",
      "style",
    ],
    custom: [],
  },
  bargauge: {
    options: [
      ...reduce,
      "orientation",
      "text.titleSize",
      "text.valueSize",
      "displayMode",
      "valueMode",
      "namePlacement",
      "showUnfilled",
      "sizing",
      "minVizWidth",
      "minVizHeight",
      "maxVizHeight",
    ],
    custom: [],
    notApplicable: {
      "legend.showLegend":
        "Each bar is named beside it, so a separate legend would repeat the names.",
    },
  },
  table: {
    options: [
      "frameIndex",
      "showHeader",
      "showTypeIcons",
      "sortBy",
      "footer.show",
      "footer.reducer",
      "footer.fields",
      "footer.countRows",
      "footer.enablePagination",
      "cellHeight",
    ],
    custom: [
      "align",
      "cellOptions.type",
      "displayMode",
      "filterable",
      "hidden",
      "inspect",
      "minWidth",
      "width",
      "wrapText",
      "hideFrom.viz",
    ],
  },
  barchart: {
    options: [
      "orientation",
      "xField",
      "colorByField",
      "barWidth",
      "groupWidth",
      "showValue",
      "stacking",
      "xTickLabelRotation",
      "xTickLabelMaxLength",
      "xTickLabelSpacing",
      "fullHighlight",
      "barRadius",
      "text.valueSize",
      ...legend,
      ...tooltip,
    ],
    custom: [
      "lineWidth",
      "fillOpacity",
      "gradientMode",
      ...axis,
      "thresholdsStyle.mode",
      ...hideFrom,
    ],
  },
  piechart: {
    options: [
      ...reduce,
      "pieType",
      "displayLabels",
      "legend.showLegend",
      "legend.displayMode",
      "legend.placement",
      "legend.values",
      "tooltip.mode",
      "tooltip.sort",
    ],
    custom: [...hideFrom],
  },
  candlestick: {
    options: [
      "mode",
      "candleStyle",
      "colorStrategy",
      "fields.open",
      "fields.high",
      "fields.low",
      "fields.close",
      "fields.volume",
      "colors.up",
      "colors.down",
      "colors.flat",
      "includeAllFields",
      "legend.showLegend",
      "legend.displayMode",
      "legend.placement",
      "tooltip.mode",
    ],
    custom: [],
  },
  xychart: {
    options: [
      "mapping",
      "series.frame",
      "series.x.matcher",
      "series.y.matcher",
      "series.size.matcher",
      "series.color.matcher",
      "legend.showLegend",
      "legend.displayMode",
      "legend.placement",
      "tooltip.mode",
    ],
    custom: [
      "show",
      "pointSize.fixed",
      "pointSize.min",
      "pointSize.max",
      "lineWidth",
      "lineStyle.fill",
      "axisPlacement",
      "axisLabel",
    ],
  },
  trend: {
    options: [
      "xField",
      "legend.showLegend",
      "legend.displayMode",
      "legend.placement",
      "tooltip.mode",
    ],
    custom: [
      "drawStyle",
      "lineWidth",
      "lineInterpolation",
      "fillOpacity",
      "showPoints",
      "pointSize",
      "axisPlacement",
      "axisLabel",
    ],
  },
  canvas: {
    options: ["root.elements", "root.background", "root.border"],
    custom: [],
    notApplicable: {
      inlineEditing:
        "Elements are placed in the panel editor's element list and with the keyboard, not by dragging on the dashboard.",
      showAdvancedTypes:
        "Every element type is always offered; there are no hidden advanced types.",
      panZoom:
        "The canvas scales to the panel; zooming uses the browser's own zoom, which keeps text readable.",
    },
  },
};

// optionPaths lists the leaf paths of an options or custom object, as the
// catalog writes them (arrays and their contents count as one option).
export function optionPaths(value: unknown, prefix = ""): string[] {
  if (!value || typeof value !== "object" || Array.isArray(value))
    return prefix ? [prefix] : [];
  const out: string[] = [];
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    const path = prefix ? `${prefix}.${k}` : k;
    if (v && typeof v === "object" && !Array.isArray(v))
      out.push(...optionPaths(v, path));
    else out.push(path);
  }
  return out;
}
