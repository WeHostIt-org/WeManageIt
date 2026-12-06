import type {
  StackCommand,
  StackCommandAction,
  StackConfiguration,
} from "../../lib/api";

// The actions a Stack command can replace, in the order the page lists them.
export const commandActions: { key: StackCommandAction; label: string }[] = [
  { key: "deploy", label: "Deploy" },
  { key: "update", label: "Update" },
  { key: "pull", label: "Pull" },
  { key: "stop", label: "Stop" },
  { key: "down", label: "Down" },
];

// commandFor is how an action runs: a script, or Compose.
export function commandFor(
  c: StackConfiguration | undefined,
  action: StackCommandAction,
): StackCommand | undefined {
  const sc = c?.commands?.[action];
  return sc && sc.mode === "script" && (sc.command || "").trim()
    ? sc
    : undefined;
}

// scriptActions names the actions that run the Stack's own scripts.
export function scriptActions(c: StackConfiguration | undefined): string[] {
  return commandActions.filter((a) => commandFor(c, a.key)).map((a) => a.label);
}

// envToText shows a command's variables as KEY=value lines.
export const envToText = (env?: Record<string, string>) =>
  Object.entries(env || {})
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");

// textToEnv reads KEY=value lines; blank lines and # comments are skipped.
export function textToEnv(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    const at = line.indexOf("=");
    if (at <= 0) {
      out[line] = "";
      continue;
    }
    out[line.slice(0, at).trim()] = line.slice(at + 1);
  }
  return out;
}

// cleanCommands drops Compose entries with nothing kept and trims the
// command lines, as the server stores them.
export function cleanCommands(
  commands: StackConfiguration["commands"],
): StackConfiguration["commands"] | undefined {
  const out: NonNullable<StackConfiguration["commands"]> = {};
  for (const { key } of commandActions) {
    const sc = commands?.[key];
    if (!sc) continue;
    const command = (sc.command || "").trim();
    const env = sc.env && Object.keys(sc.env).length ? sc.env : undefined;
    // A Compose entry keeps a command, variables or timeout it has, so a
    // save that does not touch commands sends them back unchanged (Core
    // asks for an instance administrator when they differ).
    if (sc.mode !== "script" && !command && !env && !sc.timeoutSeconds)
      continue;
    out[key] = {
      mode: sc.mode === "script" ? "script" : "compose",
      ...(command ? { command } : {}),
      ...(env ? { env } : {}),
      ...(sc.timeoutSeconds ? { timeoutSeconds: sc.timeoutSeconds } : {}),
    };
  }
  return Object.keys(out).length ? out : undefined;
}
