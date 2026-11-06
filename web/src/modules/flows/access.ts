// Access is what the caller may do with a Flow, as the API returns it:
// Viewers read, Operators run and Developers write (see docs/FLOWS.md).
export type Access = "read" | "run" | "write";

// accessLabels name each level in the Flows list.
export const accessLabels: Record<Access, string> = {
  read: "View",
  run: "Run",
  write: "Edit",
};

// flowAccess is what the editor shows for an open Flow. A new Flow is the
// caller's to write; a saved one without access (an older server) is too,
// since the server checks every request anyway.
export function flowAccess(saved: boolean, access?: Access) {
  const canWrite = !saved || (access ?? "write") === "write";
  const canRun = canWrite || access === "run";
  return {
    canWrite,
    canRun,
    note: canWrite
      ? ""
      : `Read Only · You can ${canRun ? "run" : "view"} this Flow`,
  };
}
