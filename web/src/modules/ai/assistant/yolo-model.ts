// YOLO Mode (docs/YOLO-MODE.md): what its screens share. The server keeps
// and checks every step; nothing here can turn it on by itself.

export type Yolo = {
  id: string;
  username?: string;
  conversationId: string;
  title?: string;
  method: "password" | "prompts";
  minutes: number;
  capUsd: number;
  spentUsd: number;
  acted: number;
  asked: number;
  on: boolean;
  startedAt: string | null;
  expiresAt: string | null;
  endedAt?: string | null;
  endedWhy?: string;
};
export type YoloState = {
  allowed: boolean;
  why?: string;
  method: "password" | "prompts";
  minutes: number[];
  maxUsd: number;
  runScripts: boolean;
  runProduction: boolean;
  active: Yolo[];
  last: Yolo | null;
};
export type YoloStep = {
  id: string;
  method: "password" | "prompts";
  step: number;
  steps: number;
  waitSeconds?: number;
  on: boolean;
};
export type YoloPolicy = {
  allowed: boolean;
  who: "admins" | "groups";
  groups: string[];
  maxMinutes: number;
  maxUsd: number;
  runScripts: boolean;
  runProduction: boolean;
};

export const phrase = "YOLO MODE";
export const phraseOk = (s: string) =>
  s.trim().split(/\s+/).join(" ").toUpperCase() === phrase;

/** lengthLabel names a time on a button; lengthText in a sentence. */
export const lengthLabel = (minutes: number) =>
  minutes < 60
    ? `${minutes} Minutes`
    : minutes === 60
      ? "1 Hour"
      : `${minutes / 60} Hours`;
export const lengthText = (minutes: number) =>
  lengthLabel(minutes).toLowerCase();

export const usd = (n: number) => `$${n.toFixed(2)}`;

export const secondsLeft = (y: Yolo, now = Date.now()) =>
  y.expiresAt
    ? Math.max(0, Math.ceil((new Date(y.expiresAt).getTime() - now) / 1000))
    : 0;

/** clock writes seconds as 59:48 or 3:59:48. */
export function clock(seconds: number) {
  const two = (n: number) => String(n).padStart(2, "0");
  const h = Math.floor(seconds / 3600);
  return `${h ? `${h}:` : ""}${two(Math.floor(seconds / 60) % 60)}:${two(seconds % 60)}`;
}

/** lasted says how long an ended one was on. */
export function lasted(y: Yolo) {
  if (!y.startedAt || !y.endedAt) return "";
  const s = Math.max(
    0,
    (new Date(y.endedAt).getTime() - new Date(y.startedAt).getTime()) / 1000,
  );
  return s < 60 ? "Under 1 min" : `${Math.round(s / 60)} min`;
}

type Reach = Pick<YoloState, "runScripts" | "runProduction">;

/** runsUnasked and stillAsks are what step 1 promises, following the
 * policy. The server decides the same way (AsksNever and the rest). */
export const runsUnasked = (s: Reach) => [
  s.runProduction
    ? "Restarting containers"
    : "Restarting containers, except on production Servers",
  "Running backup policies",
  "Resolving alerts and acknowledging incidents",
  "Drafting private dashboards and paused alert rules",
  ...(s.runScripts ? ["Running saved Scripts and Flows"] : []),
];
export const stillAsks = (s: Reach) => [
  "Deleting or destroying anything",
  "Restoring over live data",
  "Access, secrets and AI settings",
  s.runScripts
    ? "Saving new Scripts and Flows"
    : "Running or saving Scripts and Flows",
  ...(s.runProduction ? [] : ["Restarting on production Servers"]),
];
