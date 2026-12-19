// Recovery drills (docs/RECOVERY.md#drills): the API's shapes and the pure
// helpers the Drills page, Start Drill and the run view use.
import type { Tone } from "../../components/workspace";
import type { RestoreChoice, StepNote } from "./runModel";
import { duration } from "./runModel";

export type DrillTarget = {
  id: string;
  name: string;
  serverId: string;
  serverName: string;
  enabled: boolean;
  isolated: boolean;
  problem: string;
  approvedBy: string;
  approvedAt: string | null;
  credentialsBy: string;
  credentialsAt: string | null;
  policyEnv: boolean;
  kind: TargetKind;
  cloudConnection: string;
  connectionName: string;
  cloudType: string;
  cloudLocation: string;
  cloudImage: string;
  sandboxImage: string;
  prepareMinutes: number;
  createdBy: string;
  createdAt: string;
  updatedBy: string;
  updatedAt: string;
  version: number;
};

export type DrillTargetList = {
  targets: DrillTarget[];
  drillTag: string;
  canManage: boolean;
  canDrill: boolean;
  // kinds are the target kinds this edition serves; connections the Cloud
  // connections an administrator may choose for cloud targets.
  kinds?: TargetKind[];
  connections?: { id: string; name: string }[];
};

// TargetKind is what a drill target is: a Server set apart, an ephemeral
// cloud server made for each drill, or a sandbox on a Docker host.
export type TargetKind = "server" | "cloud" | "docker";

export const targetKindLabels: Record<TargetKind, string> = {
  server: "Server Set Apart",
  cloud: "Ephemeral Cloud Server",
  docker: "Docker Network on a Host",
};

// targetWhere says what a target runs drills on, for its table row.
export function targetWhere(t: DrillTarget): string {
  switch (t.kind) {
    case "cloud":
      return `New server per drill on ${t.connectionName || "a Cloud connection"} (${t.cloudType}, ${t.cloudLocation})`;
    case "docker":
      return `Sandbox from ${t.sandboxImage} on ${t.serverName || "a hidden Server"}`;
    default:
      return t.serverName || "Hidden";
  }
}

// targetProblems lists what the target dialog still needs.
export function targetProblems(t: {
  name: string;
  kind: TargetKind;
  serverId: string;
  cloudConnection: string;
  cloudType: string;
  cloudLocation: string;
  cloudImage: string;
  sandboxImage: string;
  prepareMinutes: number;
}): string[] {
  const out: string[] = [];
  if (!t.name.trim()) out.push("Name the drill target.");
  if (t.kind !== "cloud" && !t.serverId) out.push("Choose a Server.");
  if (
    t.kind === "cloud" &&
    (!t.cloudConnection ||
      !t.cloudType.trim() ||
      !t.cloudLocation.trim() ||
      !t.cloudImage.trim())
  )
    out.push(
      "Choose a Cloud connection and give the type, location and image.",
    );
  if (t.kind === "docker" && !t.sandboxImage.trim())
    out.push("Give the sandbox image.");
  if (t.kind !== "server" && (t.prepareMinutes < 5 || t.prepareMinutes > 240))
    out.push("Allow 5 to 240 minutes to prepare.");
  return out;
}

export type DrillSchedule = {
  id: string;
  planId: string;
  planName: string;
  targetId: string;
  targetName: string;
  environment: string;
  everyDays: number;
  nextAt: string;
  enabled: boolean;
  pausedReason: string;
  runAs: string;
  lastRun: string;
  updatedBy: string;
  updatedAt: string;
  version: number;
};

export type DrillPreview = {
  version: number;
  hash: string;
  problems: string[];
  isolation: string[];
  restores: RestoreChoice[];
  notSent: StepNote[];
  environments: string[];
  canDrill: boolean;
  activeDrill: string;
  notes: string[];
  needsSignIn: boolean;
};

export type DrillResult = {
  runId: string;
  planId: string;
  planName: string;
  target: string;
  service: string;
  name: string;
  counted: boolean;
  why: string;
  rtoMinutes: number;
  rtoSeconds: number | null;
  rtoWithin: boolean | null;
  rpoMinutes: number;
  rpoSeconds: number | null;
  rpoWithin: boolean | null;
  method: string;
  at: string;
};

export type Cleanup = "" | "pending" | "cleaned" | "leftovers";

const cleanups: Record<Exclude<Cleanup, "">, [string, Tone]> = {
  pending: ["Cleanup Pending", "warn"],
  cleaned: ["Cleaned Up", "good"],
  leftovers: ["Leftovers Found", "bad"],
};

// cleanupStatus says where a drill's cleanup stands.
export function cleanupStatus(c: Cleanup): [string, Tone] | null {
  return c ? cleanups[c] : null;
}

// measuredText says how one measured time compares with its objective.
export function measuredText(
  what: "RTO" | "RPO",
  seconds: number | null,
  minutes: number,
  within: boolean | null,
) {
  if (seconds === null) return `${what} not measured`;
  const took = duration(seconds);
  if (!minutes) return `${what} ${took}; no objective set`;
  return within
    ? `${what} ${took}, within ${minutes} min`
    : `${what} ${took}, over ${minutes} min`;
}

// resultTone is a result's tone: not counted is neutral, any time over its
// objective is bad.
export function resultTone(r: DrillResult): Tone {
  if (!r.counted) return "neutral";
  if (r.rtoWithin === false || r.rpoWithin === false) return "bad";
  if (r.rtoWithin === null && r.rpoWithin === null) return "neutral";
  return "good";
}

// scheduleStatus says whether a schedule runs, and why not.
export function scheduleStatus(s: DrillSchedule): [string, Tone] {
  if (s.enabled) return ["Scheduled", "good"];
  if (s.pausedReason) return ["Paused", "bad"];
  return ["Off", "neutral"];
}

// scheduleProblems lists what is wrong with a schedule form, in the
// limits Core keeps.
export function scheduleProblems(f: {
  planId: string;
  targetId: string;
  everyDays: number;
}) {
  const out: string[] = [];
  if (!f.planId) out.push("Choose a plan.");
  if (!f.targetId) out.push("Choose a drill target.");
  if (!Number.isInteger(f.everyDays) || f.everyDays < 1 || f.everyDays > 366)
    out.push("Run the drill every 1 to 366 days.");
  return out;
}

export function drillsLink() {
  return "#Recovery%20drills";
}
