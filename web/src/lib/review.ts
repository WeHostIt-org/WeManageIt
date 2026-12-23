// What Core answers when asked what an action would do, before it is done
// (internal/platform/review.go). Lists are never null.
export type Review = {
  /** action is the confirm button's words, Title Case. */
  action: string;
  target: { label: string; value: string }[];
  changes: ReviewChange[];
  /** total counts every change; changes lists at most 200 of them. */
  total: number;
  /** hidden counts changes to resources this person may not see. */
  hidden: number;
  prerequisites: ReviewCheck[];
  access: { label: string; value: string; scope: string }[];
  notifies: ReviewRecipient[];
  effects: string[];
  /** runs says what starts at once; "" when nothing does. */
  runs: string;
  approval?: { state: string; detail: string };
  evidence?: {
    at: string | null;
    lines: { name: string; ready: boolean; detail: string }[];
  };
  /** blocked is true when a prerequisite is unmet. */
  blocked: boolean;
};
export type ReviewChange = {
  name: string;
  kind: string;
  effect: string;
  detail: string;
  where: string;
};
export type ReviewCheck = { label: string; state: string; detail: string };
export type ReviewRecipient = {
  name: string;
  kind: string;
  /** reach is private, public or unknown: whether anyone can read it. */
  reach: string;
  detail: string;
};

type Tone = "good" | "warn" | "bad" | "neutral" | "unknown";
type Tag = { label: string; tone: Tone };

const effects: Record<string, Tag> = {
  create: { label: "Create", tone: "good" },
  change: { label: "Change", tone: "neutral" },
  replace: { label: "Replace", tone: "warn" },
  remove: { label: "Remove", tone: "bad" },
  start: { label: "Run", tone: "neutral" },
  stop: { label: "Stop", tone: "warn" },
  scan: { label: "Scan", tone: "neutral" },
  skip: { label: "Skipped", tone: "neutral" },
};
export const effectTag = (effect: string): Tag =>
  effects[effect] ?? { label: effect, tone: "neutral" };

const checks: Record<string, Tag> = {
  met: { label: "Met", tone: "good" },
  unmet: { label: "Not Met", tone: "bad" },
  warning: { label: "Check This", tone: "warn" },
};
export const checkTag = (state: string): Tag =>
  checks[state] ?? { label: "Not Known", tone: "unknown" };

const reaches: Record<string, Tag> = {
  public: { label: "Public", tone: "warn" },
  private: { label: "Private", tone: "neutral" },
};
export const reachTag = (reach: string): Tag =>
  reaches[reach] ?? { label: "Audience Not Known", tone: "unknown" };

const approvals: Record<string, Tag> = {
  none: { label: "Not Needed", tone: "neutral" },
  required: { label: "Needed", tone: "warn" },
  pending: { label: "Waiting", tone: "warn" },
  approved: { label: "Approved", tone: "good" },
  rejected: { label: "Rejected", tone: "bad" },
  expired: { label: "Expired", tone: "bad" },
};
export const approvalTag = (state: string): Tag =>
  approvals[state] ?? { label: state, tone: "unknown" };

/** changesTitle heads the list with how much is affected. */
export const changesTitle = (r: Pick<Review, "total">) =>
  r.total === 1 ? "1 Change" : `${r.total} Changes`;

/** emptyReview is a review to fill in from a plan Core already made. */
export const emptyReview = (action: string): Review => ({
  action,
  target: [],
  changes: [],
  total: 0,
  hidden: 0,
  prerequisites: [],
  access: [],
  notifies: [],
  effects: [],
  runs: "",
  blocked: false,
});
