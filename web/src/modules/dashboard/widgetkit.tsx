// What the dashboard's widgets share: the context they are given, how they
// read their data, and how loading, errors and links are shown.
import type { ReactNode } from "react";
import type { User } from "../../lib/api";
import { Status } from "../../components/workspace";
import type { Data, Result, Widget } from "./model";

// Context is what a widget is given: its own settings, the reads it
// uses, and ways to act.
export type Context = {
  widget: Widget;
  config: Record<string, unknown>;
  data: Data | null;
  user: User;
  editing: boolean;
  canEdit: boolean;
  // setConfig saves new settings straight away (Notes).
  setConfig: (config: Record<string, unknown>) => Promise<void>;
  // render draws another widget (Group).
  render: (w: Widget) => ReactNode;
};

export type Read<T> = { data?: T; error?: string; loading: boolean };

// read finds a widget's read by its path.
export function read<T>(ctx: Context, path: string): Read<T> {
  // A group's widgets share the group's reads.
  const key = (
    ctx.data?.widgets[ctx.widget.id] ?? Object.keys(ctx.data?.keys ?? {})
  ).find((k) => k === path || k.startsWith(path + "?"));
  const r: Result | undefined = key ? ctx.data?.keys[key] : undefined;
  if (!r) return { loading: !ctx.data };
  if (r.status >= 400 || r.error)
    return {
      loading: false,
      error:
        r.status === 403
          ? "Not available to you"
          : r.error || "Could not be read",
    };
  return { loading: false, data: r.data as T };
}

export const num = (v: unknown, fallback: number) =>
  typeof v === "number" && Number.isFinite(v) ? v : fallback;
export const list = (v: unknown) =>
  Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
export const plural = (n: number, one: string, many = one + "s") =>
  `${n} ${n === 1 ? one : many}`;

// State shows loading, errors and empty lists in words.
export function State({
  r,
  empty,
  children,
}: {
  r: Read<unknown>;
  empty?: boolean;
  children: ReactNode;
}) {
  if (r.error)
    return (
      <p className="dg-note">
        <Status tone="unknown">{r.error}</Status>
      </p>
    );
  if (r.loading) return <p className="dg-note">Loading…</p>;
  if (empty === true) return null;
  return <>{children}</>;
}

export const open = (hash: string) => {
  location.hash = hash;
};
