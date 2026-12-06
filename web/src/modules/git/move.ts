// What a repository move preview says about each item (RepositoryMove).

export type MoveItem = {
  kind: string;
  id: string;
  name: string;
  detail?: string;
  from: string;
  fromName: string;
  state: "ready" | "adjust" | "blocked" | "moved" | "failed";
  branch?: string;
  runDirectory: string;
  files?: string[];
  missing?: string[];
  reason?: string;
  sameRemote: boolean;
  keepsCommit: boolean;
  needsDeploy: boolean;
};
export type MovePlan = {
  target: string;
  targetName: string;
  items: MoveItem[];
  hidden: number;
  unused: { id: string; name: string }[];
  applied: boolean;
};

export const KIND_LABELS: Record<string, string> = {
  stack: "Stack",
  checkout: "Checkout",
  build: "Build",
  "fleet-deployment": "Fleet Deployment",
  "resource-sync": "Resource Sync",
  webhook: "Git Webhook",
  website: "Website",
};

/** stateWords are a row's state in words: matching, needing changes, or
 * unable to move, and after applying moved or failed. */
export function stateWords(it: MoveItem): {
  tone: "good" | "warn" | "bad" | "unknown";
  text: string;
} {
  switch (it.state) {
    case "ready":
      return { tone: "good", text: "Matches" };
    case "adjust":
      return { tone: "warn", text: "Needs Changes" };
    case "moved":
      return { tone: "good", text: "Moved" };
    case "failed":
      return { tone: "bad", text: "Failed" };
  }
  return { tone: "unknown", text: "Cannot Move" };
}

/** commitWords say what happens to a Stack's deployed commit. */
export function commitWords(it: MoveItem) {
  if (it.kind !== "stack" || it.state === "blocked") return "";
  if (it.keepsCommit) return "Keeps its deployed commit";
  if (it.needsDeploy) return "Will show as needing a deploy";
  return "";
}
