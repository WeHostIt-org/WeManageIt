// Requests for Observe › Profiles (Pyroscope through Core), in the shapes
// of the API contract (pyroscope-api.md). Core adds the caller's Server
// scope to every selector itself.
import { useEffect, useRef, useState } from "react";
import { api, message } from "../../../lib/api";
import { useLive } from "../../../lib/live";
import type { Frame, Range } from "../pages/api";
import type { FlameData } from "./flame";

export type ProfilesStatus = {
  store: { installed: boolean; id: string; server: string; state: string };
  gateways:
    { id: string; name: string; server: string; profiles: boolean }[] | null;
  profilers:
    | {
        id: string;
        name: string;
        serverId: string;
        server: string;
        status: string;
      }[]
    | null;
  admin: boolean;
};

export type ProfileType = {
  id: string;
  label: string;
  unit: string;
  group: string;
};

export type ProfileTargetInput = {
  service: string;
  url: string;
  environmentId: string;
  enabled: boolean;
};
export type ProfileTarget = ProfileTargetInput & {
  id: string;
  server: string;
  createdBy: string;
  updatedAt: string;
  version: number;
};

export type SeriesResponse = {
  series:
    { labels: Record<string, string>; points: [number, number][] }[] | null;
  unit: string;
};

// The live keys every Profiles view follows: the store and its collectors
// are add-ons, so their installs change the status, as does Telemetry Storage.
export const liveKeys = [
  "api:/observe/profiles",
  "api:/observe/storage",
  "api:/addons*",
];

const qs = (o: Record<string, string>) =>
  new URLSearchParams(Object.entries(o).filter(([, v]) => v !== "")).toString();

export const loadStatus = () => api<ProfilesStatus>("/observe/profiles/status");

export const loadTypes = (r: Range) =>
  api<ProfileType[] | null>(
    `/observe/profiles/types?${qs({ from: r.from, to: r.to })}`,
  ).then((x) => x ?? []);

export const loadLabels = (r: Range, selector: string) =>
  api<string[] | null>(
    `/observe/profiles/labels?${qs({ from: r.from, to: r.to, selector })}`,
  ).then((x) => x ?? []);

export const loadValues = (name: string, r: Range, selector: string) =>
  api<string[] | null>(
    `/observe/profiles/labels/${encodeURIComponent(name)}/values?${qs({ from: r.from, to: r.to, selector })}`,
  ).then((x) => x ?? []);

export const loadFlame = (b: {
  profileType: string;
  selector: string;
  from: string;
  to: string;
  spans?: string[];
  maxNodes?: number;
}) =>
  api<FlameData>("/observe/profiles/flamegraph", "POST", b).then((d) => ({
    ...d,
    nodes: d.nodes ?? [],
  }));

export const loadDiff = (b: {
  profileType: string;
  baseline: { selector: string } & Range;
  comparison: { selector: string } & Range;
  maxNodes?: number;
}) =>
  api<FlameData & { totalRight: number }>(
    "/observe/profiles/diff",
    "POST",
    b,
  ).then((d) => ({ ...d, nodes: d.nodes ?? [] }));

export const loadSeries = (b: {
  profileType: string;
  selector: string;
  from: string;
  to: string;
  groupBy?: string[];
  step?: number;
}) => api<SeriesResponse>("/observe/profiles/series", "POST", b);

// seriesFrames turns the timeline into data frames for the time series
// panel, one frame per series.
export function seriesFrames(
  r: SeriesResponse | null,
  name = "Total",
): Frame[] {
  return (r?.series ?? []).map((s): Frame => ({
    name,
    fields: [
      { name: "Time", type: "time", values: s.points.map((p) => p[0]) },
      {
        name,
        type: "number",
        labels: s.labels,
        values: s.points.map((p) => p[1]),
        config: {},
      },
    ],
  }));
}

// panelUnit maps a profile unit to the panels' unit ids.
export const panelUnit = (unit: string) =>
  unit === "nanoseconds" ? "ns" : unit === "bytes" ? "bytes" : "short";

// bestType picks CPU when there is one, else the first type listed.
export const bestType = (types: ProfileType[]) =>
  types.find((t) => /^process_cpu:cpu:/.test(t.id)) ??
  types.find((t) => t.label === "CPU") ??
  types[0];

// useProfilesStatus reads the status and follows store changes; null
// until read, and stays null (with error) where it can't be read.
export function useProfilesStatus(enabled = true) {
  const [status, setStatus] = useState<ProfilesStatus | null>(null);
  const [error, setError] = useState("");
  const read = () =>
    loadStatus()
      .then((s) => (setStatus(s), setError("")))
      .catch((e) => setError(message(e)));
  useEffect(() => {
    if (enabled) void read();
    // read uses only setters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled]);
  useLive(liveKeys, read, { enabled });
  return { status, error, reload: read };
}

// useFetch reads when key changes, keeping the last answer while a newer
// one loads so a refresh never blanks the view.
export function useFetch<T>(
  load: () => Promise<T>,
  key: string,
  enabled = true,
) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const seq = useRef(0);
  useEffect(() => {
    if (!enabled) return;
    const n = ++seq.current;
    setLoading(true);
    load()
      .then((d) => {
        if (n !== seq.current) return;
        setData(d);
        setError("");
      })
      .catch((e) => n === seq.current && setError(message(e)))
      .finally(() => n === seq.current && setLoading(false));
    // key stands for load's inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled]);
  return { data, error, loading, setData };
}
