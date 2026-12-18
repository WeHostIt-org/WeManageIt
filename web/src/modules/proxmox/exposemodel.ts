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
  if (!/^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(e.hostname))
    return "Give the hostname as a DNS name, such as app.example.com.";
  if (!(e.port >= 1 && e.port <= 65535)) return "The port is 1 to 65535.";
  if (e.mode === "private" && !e.authProvider)
    return "Choose the sign-in the proxy puts in front.";
  if (e.mode === "public" && e.note.trim().length < 5)
    return "Nothing is public by default: give a reason of at least 5 characters.";
  return "";
}
