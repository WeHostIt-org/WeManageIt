// The Expose step's data and the checks the form makes before asking Core,
// kept apart from the components so they can be tested. Core checks
// everything again.

export type ExposeInput = {
  mode: "internal" | "public" | "private";
  plugin: string;
  connection: string;
  hostname: string;
  proto: string;
  port: number;
  targetMode: string;
  authProvider: string;
  groups: string[];
  note: string;
  /** Private with no groups lets everyone who can use the sign-in in. */
  confirmNoGroups?: boolean;
};

export const internalOnly: ExposeInput = {
  mode: "internal",
  plugin: "",
  connection: "",
  hostname: "",
  proto: "tcp",
  port: 0,
  targetMode: "",
  authProvider: "",
  groups: [],
  note: "",
};

/** exposeProblem is the first thing the form must fix, or "". */
export function exposeProblem(e: ExposeInput) {
  if (e.mode === "internal") return "";
  if (!e.plugin) return "Choose the proxy to publish through.";
  if (e.hostname.includes("*"))
    return "Publish one name: wildcards are not allowed.";
  if (!/^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(e.hostname))
    return "Give the hostname as a DNS name, such as app.example.com.";
  if (!(e.port >= 1 && e.port <= 65535)) return "The port is 1 to 65535.";
  if (e.mode === "private" && !e.authProvider)
    return "Choose the sign-in the proxy puts in front.";
  if (e.mode === "private" && e.groups.length === 0 && !e.confirmNoGroups)
    return "Choose roles or groups, or confirm that everyone who can sign in gets in.";
  if (e.mode === "public" && e.note.trim().length < 5)
    return "Nothing is public by default: give a reason of at least 5 characters.";
  return "";
}

/** exposureState is how an exposure's state reads, and its tone. Unknown
 * means the proxy may hold a resource: it never reads as internal. */
export function exposureState(
  state: string,
): [string, "good" | "bad" | "warn" | "unknown"] {
  switch (state) {
    case "done":
      return ["Done", "good"];
    case "failed":
      return ["Failed", "bad"];
    case "unknown":
      return ["Unknown: Check the Proxy", "warn"];
    case "orphaned":
      return ["Orphaned: Guest Gone", "warn"];
    case "removed":
      return ["Removed", "unknown"];
    case "expired":
      return ["Expired", "unknown"];
    case "applying":
      return ["Publishing", "unknown"];
    default:
      return ["Waiting for the Guest", "unknown"];
  }
}

/** mayChange says whether an exposure can be changed or checked: the
 * proxy holds, or may hold, its resource. */
export const mayChange = (state: string) =>
  state === "done" || state === "unknown";

/** mayRemove says whether an exposure can still be removed or withdrawn. */
export const mayRemove = (state: string) =>
  !["removed", "failed", "expired", "applying"].includes(state);
