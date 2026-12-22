// What a person needs to know before opening a remote connection: whether
// the Server it opens through can be reached, who it signs in as, and
// whether an approval is needed. What stops Open is said in words.
import { Ago, Status } from "../../components/workspace";
import { Play } from "lucide-react";
import { formatDateTime } from "../../lib/datetime";
import type { RemoteConnection } from "./api";

/** serverBlock says why nothing can go through the connection's Server
 * now, or is empty. */
export const serverBlock = (c: RemoteConnection) =>
  c.online === false
    ? `${c.environment || "The Server"} cannot be reached. The connection opens again once its agent is connected.`
    : "";

/** openBlock says why a connection cannot be opened now, or is empty when
 * it can. Core checks the same again on every launch. */
export function openBlock(c: RemoteConnection) {
  if (!c.launchable) return c.reason || "This connection cannot be opened";
  if (c.access && c.access !== "open")
    return (
      c.accessNote ||
      (c.access === "request"
        ? "An approved access request is needed first"
        : "Access is closed now")
    );
  return serverBlock(c);
}

/** identityText is who a connection signs in as and, where Core knows it,
 * with what privilege. */
export function identityText(c: RemoteConnection) {
  if (!c.host)
    return c.login
      ? `Signs in as ${c.login}, with that user's rights`
      : "Uses the agent's own shell, normally root: full control of the Server";
  if (c.protocol === "tcp")
    return "Signs in as nobody: the program you connect signs in itself";
  if (c.credentialName)
    return `Signs in as the user of Credential ${c.credentialName}, with that user's rights`;
  if (c.protocol === "ssh" || c.protocol === "sftp" || c.protocol === "rdp")
    return "Signs in as the user of a saved Credential, with that user's rights";
  return "No saved Credential: you sign in on the host";
}

/** Reachability is the Server's connection now. The host behind it is only
 * tried when the connection opens, so nothing is claimed about it. */
export function Reachability({
  connection: c,
}: {
  connection: RemoteConnection;
}) {
  return (
    <small className="remote-sub">
      <Status tone={c.online ? "good" : c.online === false ? "bad" : "unknown"}>
        {c.environment || "Server"}{" "}
        {c.online
          ? "connected"
          : c.online === false
            ? "unreachable"
            : "connection unknown"}
      </Status>
      {c.lastSeen && (
        <>
          {" "}
          <Ago at={c.lastSeen} prefix="seen " />
        </>
      )}
      {c.host && c.online ? ". The host is tried when you open it." : ""}
    </small>
  );
}

/** OpenButton opens a connection, or is off with the reason, which the row
 * shows under blockId. */
export function OpenButton({
  connection: c,
  blockId,
  onOpen,
}: {
  connection: RemoteConnection;
  blockId: string;
  onOpen: () => void;
}) {
  const why = openBlock(c);
  return (
    <button
      disabled={!!why}
      title={why || undefined}
      aria-describedby={why ? blockId : undefined}
      onClick={onOpen}
      aria-label={"Open " + c.name}
    >
      <Play size={16} aria-hidden="true" />
      Open
    </button>
  );
}

/** Approval is the approval state shown beside Open. */
export function Approval({ connection: c }: { connection: RemoteConnection }) {
  if (c.grantUntil)
    return (
      <Status tone={c.breakGlassActive ? "warn" : "good"}>
        {c.breakGlassActive ? "Break-glass access until " : "Approved until "}
        {formatDateTime(c.grantUntil)}
      </Status>
    );
  if (c.access === "request")
    return <Status tone="warn">Approval needed</Status>;
  if (c.access === "closed") return <Status tone="neutral">Closed now</Status>;
  return <Status tone="neutral">No approval needed</Status>;
}
