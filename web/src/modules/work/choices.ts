import { api } from "../../lib/api";

// The priorities and resolutions issues use. They start as the built-in
// ones; what an administrator renamed, ordered, archived or added takes
// their place before a Work page first shows (withChoices).

export type Choice = {
  id: string;
  name: string;
  archived: boolean;
  builtIn: boolean;
};
export type Choices = {
  priorities: Choice[];
  resolutions: Choice[];
  version: number;
};

export type Priority = string;

/** priorities are those offered, highest first. */
export const priorities: Priority[] = [
  "highest",
  "high",
  "medium",
  "low",
  "lowest",
];
/** priorityLabels names every priority, archived ones too. */
export const priorityLabels: Record<Priority, string> = {
  highest: "Highest",
  high: "High",
  medium: "Medium",
  low: "Low",
  lowest: "Lowest",
};
export const resolutions: string[] = [
  "done",
  "wont_do",
  "duplicate",
  "cannot_reproduce",
];
export const resolutionLabels: Record<string, string> = {
  done: "Done",
  wont_do: "Won't Do",
  duplicate: "Duplicate",
  cannot_reproduce: "Cannot Reproduce",
};

function fill(list: Choice[], ids: string[], labels: Record<string, string>) {
  ids.splice(
    0,
    ids.length,
    ...list.filter((c) => !c.archived).map((c) => c.id),
  );
  for (const k of Object.keys(labels)) delete labels[k];
  for (const c of list) labels[c.id] = c.name;
}

export function applyChoices(c: Choices) {
  fill(c.priorities, priorities, priorityLabels);
  fill(c.resolutions, resolutions, resolutionLabels);
}

/** offered is a list of choices for a menu: those offered, and the one
 * already set when it is archived. */
export function offered(ids: string[], current?: string): string[] {
  return current && !ids.includes(current) ? [current, ...ids] : [...ids];
}

/** usualPriority is what a new issue starts with. */
export function usualPriority(): Priority {
  return priorities.includes("medium")
    ? "medium"
    : (priorities[Math.floor(priorities.length / 2)] ?? "medium");
}

export const choicesPath = "/work/choices";

let loading: Promise<void> | null = null;

/** withChoices loads a Work page together with the priorities and
 * resolutions, once. Without an answer in time the built-in ones stay. */
export async function withChoices<T>(page: Promise<T>): Promise<T> {
  loading ??= Promise.race([
    api<Choices>(choicesPath)
      .then(applyChoices)
      .catch(() => {
        loading = null;
      }),
    new Promise<void>((done) => setTimeout(done, 3000)),
  ]);
  const [loaded] = await Promise.all([page, loading]);
  return loaded;
}
