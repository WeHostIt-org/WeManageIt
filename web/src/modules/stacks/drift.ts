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
