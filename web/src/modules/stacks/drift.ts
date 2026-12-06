// Wording for a Git Stack's config drift (GitDrift.tsx).

export type DriftItem = {
  id: string;
  detector: string;
  key: string;
  kind: string;
  desired: string;
  actual: string;
  diff: string;
  firstSeen: string;
  category: string;
  pending: boolean;
};
export type StackDriftSummary = {
  checkedAt: string | null;
  head: string;
  deployed: string;
  pinned?: string;
  compared: string;
  diskCommit: string;
  diskSource: string;
  directory: string;
  behind: number;
  behindUnknown: boolean;
  filesChecked: number;
  note?: string;
  error?: string;
  counts: Record<string, number>;
  items: DriftItem[];
};

export const CATEGORY_LABELS: Record<string, string> = {
  behind: "Behind",
  commit: "Commit",
  files: "Files",
  env: "Env",
  images: "Images",
  services: "Services",
  unchecked: "Not Checked",
};

// Nouns for the summary line, singular and plural.
const NOUNS: Record<string, [string, string]> = {
  files: ["file", "files"],
  env: ["env key", "env keys"],
  images: ["image", "images"],
  services: ["service", "services"],
  commit: ["commit", "commits"],
};

/** behindText says how far behind origin a Stack runs. */
export function behindText(
  s: Pick<StackDriftSummary, "behind" | "behindUnknown">,
) {
  if (s.behindUnknown)
    return "Behind origin by more than 500 commits, or not on the branch";
  return `Behind origin by ${s.behind} commit${s.behind === 1 ? "" : "s"}`;
}

/** differsText summarises what on the Server differs from Git, or "" when
 * nothing does: "Running config differs from Git: 2 files, 1 image". */
export function differsText(counts: Record<string, number>) {
  const parts = ["files", "env", "images", "services", "commit"]
    .filter((c) => counts[c])
    .map((c) => `${counts[c]} ${NOUNS[c][counts[c] === 1 ? 0 : 1]}`);
  return parts.length
    ? "Running config differs from Git: " + parts.join(", ")
    : "";
}

/** diffPath is the repository path an item's diff shows, if any. */
export function diffPath(item: Pick<DriftItem, "key" | "detector">) {
  if (item.detector !== "git-stack") return "";
  if (item.key.startsWith("env ")) return item.key.slice(4).split(": ")[0];
  if (item.key.startsWith("file ") && item.key !== "file (more)")
    return item.key.slice(5);
  return "";
}

/** What Deploy From Git does about a Stack's drift: what it overwrites on
 * the Server, what it cannot fix (with the reason), and the tracked files
 * changed on the Server that could be kept instead. */
export type FixPlan = {
  /** One line: what is overwritten and what is kept. */
  line: string;
  /** What the deploy overwrites or restores, one line each. */
  overwritten: string[];
  /** Items a deploy does not resolve, and why. */
  attention: { key: string; reason: string }[];
  /** Tracked files (not env files) changed on the Server. */
  keepable: string[];
};

const count = (n: number, one: string, many = one + "s") =>
  `${n} ${n === 1 ? one : many}`;

/** fixPlan reads a drift summary for Deploy From Git. inPlace is set for a
 * Stack with a working directory, whose deploy will not replace a
 * directory standing where Git has a file. */
export function fixPlan(
  s: Pick<StackDriftSummary, "items" | "head"> & { pinned?: string },
  inPlace: boolean,
): FixPlan {
  let changed = 0,
    missing = 0,
    env = 0,
    containers = 0,
    commit = false;
  const attention: FixPlan["attention"] = [];
  const keepable: string[] = [];
  for (const i of s.items) {
    switch (i.category) {
      case "files":
        if (i.actual.startsWith("a directory")) {
          if (inPlace)
            attention.push({
              key: i.key,
              reason:
                "A directory stands where Git has a file; move it away on the Server first",
            });
          else changed++;
        } else if (i.kind === "unknown")
          attention.push({ key: i.key, reason: i.actual });
        else if (i.kind === "missing") missing++;
        else {
          changed++;
          const path = diffPath(i);
          if (path) keepable.push(path);
        }
        break;
      case "env":
        env++;
        break;
      case "images":
      case "services":
        containers++;
        break;
      case "behind":
      case "commit":
        commit = true;
        break;
      case "unchecked":
        attention.push({ key: "Files not checked", reason: i.actual });
        break;
    }
  }
  const at = s.pinned || s.head;
  const overwritten = [
    ...(changed
      ? [`${count(changed, "file")} changed on the Server, rewritten from Git`]
      : []),
    ...(missing ? [`${count(missing, "missing file")} written back`] : []),
    ...(env ? [`${count(env, "env key")} set as Git and the Stack say`] : []),
    ...(containers
      ? [`${count(containers, "service difference")} recreated to match`]
      : []),
    ...(commit && at ? [`The directory moved to ${at.slice(0, 12)}`] : []),
  ];
  const parts = [
    ...(changed ? [`overwrites ${count(changed, "changed file")}`] : []),
    ...(missing ? [`restores ${count(missing, "missing file")}`] : []),
    ...(env ? [`resets ${count(env, "env key")}`] : []),
    ...(containers ? [`recreates services that differ`] : []),
  ];
  const line =
    "Deploy From Git " +
    (parts.length
      ? parts.join(", ").replace(/, ([^,]*)$/, " and $1")
      : "writes the commit's files again") +
    ". Files Git does not track, such as data and uploads, are kept.";
  return { line, overwritten, attention, keepable };
}
