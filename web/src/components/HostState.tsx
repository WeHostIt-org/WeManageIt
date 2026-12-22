import type { ReactNode } from "react";
import type { HostConnection } from "../lib/connection";
import { Ago, Status } from "./workspace";

/** ConnectionNow is whether Core reaches a Server now, and when that was
 * checked. */
export function ConnectionNow({
  connection: c,
}: {
  connection: HostConnection;
}) {
  return (
    <span className="host-fact">
      Connection:{" "}
      <Status
        tone={
          c.state === "connected"
            ? "good"
            : c.state === "unreachable"
              ? "bad"
              : "unknown"
        }
      >
        {c.state === "connected"
          ? "Connected"
          : c.state === "unreachable"
            ? "Unreachable"
            : "Checking"}
      </Status>
      {c.checkedAt && (
        <>
          {" "}
          <Ago at={c.checkedAt} prefix="checked " />
        </>
      )}
    </span>
  );
}

/** HostState names two facts apart: the connection to the Server now, and
 * the state of what runs on it as last read, each with its own time. While
 * the Server cannot be reached the state is called last known, so an old
 * reading never looks like a current one. */
export function HostState({
  connection,
  readAt,
  children,
}: {
  connection?: HostConnection;
  /** When the state was read; absent when it never was. */
  readAt?: number;
  /** The state, such as a Status. */
  children: ReactNode;
}) {
  const down = connection?.state === "unreachable";
  return (
    <span className="host-state">
      {connection && <ConnectionNow connection={connection} />}
      <span className="host-fact">
        {down ? "Last known state: " : "State: "}
        {children}
        {readAt ? (
          <>
            {" "}
            <Ago at={readAt} prefix="read " />
          </>
        ) : null}
      </span>
    </span>
  );
}
