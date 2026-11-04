// Props every panel type takes, and the registry entry shape.
import type { LazyExoticComponent, ComponentType } from "react";
import type { FieldConfigSource } from "../lib/fieldConfig";
import type { Frame } from "../lib/frames";

export type TimeRange = { from: number; to: number };

export type Annotation = {
  id?: string | number;
  time: number;
  timeEnd?: number;
  text: string;
  title?: string;
  tags?: string[];
  // A palette name; annotations are also marked by shape and listed in
  // the data table, so the colour is never the only cue.
  color?: string;
  source?: string;
};

export type PanelLink = { title: string; url: string; targetBlank?: boolean };

// A log row as the logs panel hands it to "show context".
export type LogRow = {
  index: number;
  time: number;
  body: string;
  level: string;
  labels: Record<string, string>;
  traceId?: string;
  id?: string;
  frame: Frame;
};

export type PanelProps = {
  frames: Frame[];
  options: any;
  fieldConfig: FieldConfigSource;
  width: number;
  height: number;
  timeRange: TimeRange;
  timeZone?: string;
  title: string;
  onChangeTimeRange?: (r: TimeRange) => void;
  keepColours?: boolean;
  links?: PanelLink[];
  annotations?: Annotation[];
  // Logs: open the lines around a row; open a trace by id.
  onShowContext?: (row: LogRow) => void;
  onOpenTrace?: (traceId: string) => void;
  // Node graph and traces: a node or span was chosen.
  onSelect?: (kind: string, id: string) => void;
  // Logs and traces: a line's labels or a span's resource, to offer the
  // Server, Stack or container they name.
  onRelated?: (labels: Record<string, string>) => void;
};

export type PanelTypeInfo = {
  name: string;
  description: string;
  component: LazyExoticComponent<ComponentType<PanelProps>>;
  defaults: { options: any; fieldConfig: FieldConfigSource };
  // suggest scores how well the frames suit this type, 0 (not at all) to 100.
  suggest?: (frames: Frame[]) => number;
  // Panel types that draw nothing from frames (text, lists) skip the
  // no-data state.
  needsData?: boolean;
};
