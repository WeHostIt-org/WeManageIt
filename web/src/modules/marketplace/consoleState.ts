// The state of a plugin's live console (API 12), apart from the page so it
// can be tested.
import type { Tone } from "../../components/workspace";
import type { PluginConsoleDecl } from "./types";

// consoleReach says where a console may connect, for the install and
// update review: the connection's own address, or the ports it declares
// on a host its plugin names (Core enforces both).
export function consoleReach(c: PluginConsoleDecl) {
  const ports = c.ports ?? [];
  return ports.length
    ? `${c.label}, to the connection's own address or to port${ports.length === 1 ? "" : "s"} ${ports.join(", ")} of a host the plugin names`
    : `${c.label}, to the connection's own address only`;
}

// The most lines kept on the page; older ones scroll away.
export const KEEP = 2000;

export type ConsoleFrame = {
  type: "ready" | "output" | "status" | "error" | "closed";
  lines?: string[];
  text?: string;
  input?: boolean;
  label?: string;
  message?: string;
};

export type State = {
  lines: string[];
  held: string[];
  status: string;
  phase: "idle" | "opening" | "open" | "closed";
  note: string;
  input: boolean;
};

export const start: State = {
  lines: [],
  held: [],
  status: "",
  phase: "idle",
  note: "",
  input: false,
};

// apply folds one frame from Core into the console's state; while paused,
// new lines wait in held and appear on Resume.
export function apply(s: State, f: ConsoleFrame, paused: boolean): State {
  switch (f.type) {
    case "ready":
      return { ...s, phase: "open", input: !!f.input, note: "" };
    case "output": {
      const lines = f.lines ?? [];
      if (paused) return { ...s, held: [...s.held, ...lines].slice(-KEEP) };
      return { ...s, lines: [...s.lines, ...lines].slice(-KEEP) };
    }
    case "status":
      return { ...s, status: f.text ?? "" };
    case "error":
      return { ...s, note: f.message ?? "" };
    case "closed":
      return {
        ...s,
        phase: "closed",
        input: false,
        note: f.message ?? "The console closed.",
      };
  }
  return s;
}

export const statusTone = (status: string): Tone =>
  status === "running"
    ? "good"
    : status === "offline"
      ? "neutral"
      : status
        ? "warn"
        : "unknown";
