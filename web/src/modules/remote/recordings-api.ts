import { api } from "../../lib/api";

/** A Remote Access session (internal/modules/remote, recordings.go). */
export type RemoteSession = {
  id: string;
  terminalId: string;
  connectionId: string;
  name: string;
  environmentId: string;
  target: string;
  protocol: string;
  userId: string;
  username: string;
  startedAt: string;
  endedAt: string | null;
  endReason: string;
  exitCode: number | null;
  live: boolean;
  recorded: boolean;
  recordingId?: string;
  canWatch: boolean;
  canTerminate: boolean;
  /** The Core that runs a live session, and whether it is another one. */
  replica?: string;
  elsewhere?: boolean;
  note?: string;
  /** Shared typing: who the owner lets type, whether the caller is one,
   * and whether the caller owns a session they can share. */
  typists?: { id: string; name: string }[];
  canType?: boolean;
  canShare?: boolean;
};

/** A Teleport session, as the cluster's audit log reported it. */
export type TeleportSession = {
  connection: string;
  connectionName: string;
  cluster?: string;
  id: string;
  node: string;
  user: string;
  login: string;
  impersonator?: string;
  startedAt: string;
  endedAt?: string | null;
  recordingUrl: string;
  serverId?: string;
};

export type SessionRecording = {
  id: string;
  sessionId: string;
  connectionId: string;
  name: string;
  target: string;
  protocol: string;
  username: string;
  state: "recording" | "complete" | "stopped" | "interrupted";
  stopReason: string;
  required: boolean;
  inputRecorded: boolean;
  bytes: number;
  rawBytes: number;
  events: number;
  chunks: number;
  durationMs: number;
  cols: number;
  rows: number;
  legalHold: boolean;
  holdReason: string;
  createdAt: string;
  endedAt: string | null;
  expiresAt: string | null;
  sharedUntil?: string | null;
  manage: boolean;
  /** How many parts the player loads a long recording in. */
  parts: number;
};

export type Integrity = {
  ok: boolean;
  status: "verified" | "unverified" | "mismatch";
  chunks: number;
  brokenAt: number | null;
  problem: string;
  audited: boolean;
};

export type RecordingSettings = {
  mode: "off" | "on" | "required";
  allTerminals: boolean;
  recordInput: boolean;
  retentionDays: number;
  maxSizeMb: number;
  maxHours: number;
  storageGb: number;
  updatedBy?: string;
  updatedAt?: string | null;
};

export type RecordingShare = {
  id: string;
  userId: string;
  username: string;
  expiresAt: string;
  createdBy: string;
  createdAt: string;
};

const id = (s: string) => encodeURIComponent(s);

export const loadSessions = (state: "" | "live" | "ended" = "") =>
  api<RemoteSession[]>("/remote/sessions" + (state ? "?state=" + state : ""));
export const terminateSession = (session: string, reason: string) =>
  api("/remote/sessions/" + id(session) + "/terminate", "POST", { reason });
export const addTypist = (session: string, userId: string) =>
  api("/remote/sessions/" + id(session) + "/typists", "POST", { userId });
export const removeTypist = (session: string, userId: string) =>
  api("/remote/sessions/" + id(session) + "/typists/" + id(userId), "DELETE");
export const loadTeleportSessions = (live = false) =>
  api<TeleportSession[]>(
    "/remote/teleport-sessions" + (live ? "?state=live" : ""),
  );
/** teleportLink keeps a Teleport player link only when it is https. */
export const teleportLink = (url: string) =>
  /^https:\/\/[^\s]+$/i.test(url) ? url : "";
/** watchPath is the WebSocket of a live session: read only, except for
 * a person the owner lets type. */
export const watchPath = (session: string) =>
  "/api/remote/sessions/" + id(session) + "/watch";

export const loadRecordings = (q = "") =>
  api<SessionRecording[]>(
    "/remote/recordings" + (q.trim() ? "?q=" + encodeURIComponent(q) : ""),
  );
export const loadRecording = (recording: string) =>
  api<SessionRecording>("/remote/recordings/" + id(recording));
export const verifyRecording = (recording: string) =>
  api<Integrity>("/remote/recordings/" + id(recording) + "/verify");
export const holdRecording = (
  recording: string,
  hold: boolean,
  reason: string,
) =>
  api("/remote/recordings/" + id(recording) + "/hold", "PUT", {
    hold,
    reason,
  });
export const removeRecording = (recording: string) =>
  api("/remote/recordings/" + id(recording), "DELETE");
export const loadShares = (recording: string) =>
  api<RecordingShare[]>("/remote/recordings/" + id(recording) + "/shares");
export const shareRecording = (
  recording: string,
  userId: string,
  hours: number,
) =>
  api("/remote/recordings/" + id(recording) + "/shares", "POST", {
    userId,
    hours,
  });
export const unshareRecording = (recording: string, share: string) =>
  api("/remote/recordings/" + id(recording) + "/shares/" + id(share), "DELETE");
export const loadRecordingSettings = () =>
  api<RecordingSettings>("/remote/recording-settings");
export const saveRecordingSettings = (s: RecordingSettings) =>
  api<RecordingSettings>("/remote/recording-settings", "PUT", s);

/** fetchCast reads a recording as asciicast text (replay, or export when
 * download). Core audits each read. */
export async function fetchCast(
  recording: string,
  download = false,
  part?: number,
) {
  const response = await fetch(
    "/api/remote/recordings/" +
      id(recording) +
      (download ? "/export" : "/cast") +
      (part === undefined ? "" : "?part=" + part),
    { credentials: "same-origin", headers: { "X-WMI-Request": "1" } },
  );
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    throw new Error(
      (body as { error?: string }).error ||
        `Could not read the recording (HTTP ${response.status})`,
    );
  }
  // A recording that fails its check part way aborts the response, so
  // reading the body throws rather than returning a short recording.
  return response.text();
}

export const integrityLabel: Record<Integrity["status"], string> = {
  verified: "Verified",
  unverified: "Not Yet Verified",
  mismatch: "Does Not Match",
};

/** recordingLink is the in-app link to a recording, for sharing. */
export const recordingLink = (recording: string) =>
  location.origin +
  location.pathname +
  "#Session%20recordings?recording=" +
  encodeURIComponent(recording);

/** linkedRecording reads the recording a link names. */
export function linkedRecording(hash: string) {
  const q = hash.indexOf("?");
  if (q < 0) return "";
  const v = new URLSearchParams(hash.slice(q + 1)).get("recording") ?? "";
  return /^[0-9a-f-]{36}$/i.test(v) ? v : "";
}

export const stateLabel: Record<SessionRecording["state"], string> = {
  recording: "Recording",
  complete: "Complete",
  stopped: "Stopped Early",
  interrupted: "Interrupted",
};
