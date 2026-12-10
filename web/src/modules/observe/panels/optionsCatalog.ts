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

  "decimals",
  "displayName",
  "color.mode",
  "color.fixedColor",

  "noValue",
  "thresholds",
  "mappings",
  "links",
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
const tooltip = ["tooltip.mode", "tooltip.sort"];
const reduce = [
  "reduceOptions.values",
  "reduceOptions.limit",
  "reduceOptions.calcs",
  "reduceOptions.fields",
];
const axis = [
  "axisPlacement",

  "axisLabel",

  "axisSoftMin",
  "axisSoftMax",

  "scaleDistribution.type",
  "scaleDistribution.log",
];
const hideFrom = ["hideFrom.tooltip", "hideFrom.legend", "hideFrom.viz"];

export const optionCatalog: Record<string, OptionSupport> = {
  timeseries: {
    options: [...legend, ...tooltip],
    custom: [
      "drawStyle",

      "thresholdsStyle.mode",
      "transform",

      "lineWidth",
      "lineInterpolation",
      "lineStyle.fill",
      "lineStyle.dash",

      "fillOpacity",

      "showPoints",
      "pointSize",

      ...axis,

      "barAlignment",
      "barWidthFactor",
      "barMaxWidth",
      "stacking.mode",
      "stacking.group",
      ...hideFrom,
      "spanNulls",
    ],
  },
  stat: {
    options: [...reduce, "orientation", "textMode", "colorMode", "graphMode"],
    custom: [],
  },
  gauge: {
    options: [
      ...reduce,
      "orientation",

      "showThresholdLabels",
      "showThresholdMarkers",

      "style",
    ],
    custom: [],
  },
  bargauge: {
    options: [
      ...reduce,
      "orientation",

      "displayMode",
      "valueMode",
      "namePlacement",
      "showUnfilled",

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

      "minWidth",
      "width",

      "hideFrom.viz",
    ],
  },
  barchart: {
    options: [
      "orientation",
      "xField",

      "barWidth",
      "groupWidth",
      "showValue",
      "stacking",

      ...legend,
      ...tooltip,
    ],
    custom: ["lineWidth", "fillOpacity", "hideFrom.viz"],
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
