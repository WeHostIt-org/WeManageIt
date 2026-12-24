// Each person's onboarding (docs/ONBOARDING.md): the welcome page, the
// setup checklist, tours and What's New. Core keeps it per account
// (internal/onboarding) and nothing about it is sent anywhere else. One copy
// is shared by everything that shows it: the welcome page, the sidebar, the
// Dashboard, Help and Settings.
import { useEffect, useState } from "react";
import { api } from "../../lib/api";

export type ItemState = "open" | "done" | "skipped";
export type ChecklistItem = {
  key: string;
  state: ItemState;
  /** Whether the instance itself shows it is done. */
  detected: boolean;
};
export type TourRecord = {
  version: number;
  outcome: "completed" | "skipped" | "dismissed";
  at: string;
};
export type OnboardingLink = { label: string; url: string };
export type OnboardingState = {
  enabled: boolean;
  showWelcome: boolean;
  setup: boolean;
  goals: string[];
  hints: boolean;
  checklist: {
    items: ChecklistItem[];
    finished: number;
    total: number;
    dismissed: boolean;
  };
  tours: Record<string, TourRecord>;
  news: boolean;
  showNews: boolean;
  requireTour: boolean;
  message: string;
  links: OnboardingLink[];
  hiddenCards: string[];
};
export type OnboardingSettings = {
  enabled: boolean;
  message: string;
  links: OnboardingLink[];
  hiddenCards: string[];
  hiddenItems: string[];
  whatsNew: boolean;
  pageTours: boolean;
  requireTour: boolean;
  /** The one read; a save over a newer one is refused. */
  version: number;
};
export type HealthCheck = {
  key: string;
  state: "ready" | "setup" | "problem";
  detail: string;
};
export type NewsEntry = {
  number: number;
  date: string;
  kind: "new" | "changed";
  area: string;
  title: string;
  text: string;
  page: string;
  role: string;
  new: boolean;
};
export type News = {
  version: string;
  /** When this instance first ran it; administrators only. */
  updated?: string;
  entries: NewsEntry[];
};

/** Where the state is read and saved: the platform's, or a tenant's own. */
export type Scope = "/me/onboarding" | "/tenant/my-onboarding";

let current: OnboardingState | null = null;
let scope: Scope = "/me/onboarding";
const changed = "wmi-onboarding";

function set(s: OnboardingState | null) {
  current = s;
  window.dispatchEvent(new Event(changed));
}

export const onboarding = () => current;

/** Forgets the state when the person signs out or another signs in. */
export const clearOnboarding = () => set(null);

export async function loadOnboarding(from: Scope = scope) {
  scope = from;
  const s = await api<OnboardingState>(from);
  // An older Core answers without it: everything stays out of the way.
  if (s?.checklist) set(s);
  return current;
}

export async function changeOnboarding(
  change: Partial<{
    welcomeSeen: boolean;
    goals: string[];
    checklistDismissed: boolean;
    hints: boolean;
    newsSeen: boolean;
  }>,
) {
  set(await api<OnboardingState>(scope, "PUT", change));
}

export async function setChecklistItem(
  key: string,
  state: "done" | "skipped" | "auto",
) {
  set(
    await api<OnboardingState>(
      "/me/onboarding/items/" + encodeURIComponent(key),
      "PUT",
      { state },
    ),
  );
}

export async function saveTour(
  id: string,
  version: number,
  outcome: TourRecord["outcome"],
) {
  set(
    await api<OnboardingState>(
      scope + "/tours/" + encodeURIComponent(id),
      "PUT",
      { version, outcome },
    ),
  );
}

export async function resetOnboarding() {
  set(await api<OnboardingState>(scope, "DELETE"));
}

export function useOnboarding() {
  const [s, setS] = useState(onboarding);
  useEffect(() => {
    const update = () => setS(onboarding());
    update();
    window.addEventListener(changed, update);
    return () => window.removeEventListener(changed, update);
  }, []);
  return s;
}

/** A link an administrator wrote, when it is safe to show: http or https to
 * a named host, without credentials. Core checks the same when saving. */
export function safeLink(url: string): string | undefined {
  try {
    const u = new URL(url);
    if (
      (u.protocol === "https:" || u.protocol === "http:") &&
      u.hostname &&
      !u.username &&
      !u.password
    )
      return u.href;
  } catch {
    /* Not a link. */
  }
  return undefined;
}

// What the rest of the app asks for by event, so a button anywhere (Help,
// the welcome page, the palette) needs no wiring through its parents.
export const openTourEvent = "wmi:tour";
export const openNewsEvent = "wmi:whats-new";

/** Starts a tour by id; the main tour when none is named. */
export const startTour = (id = "core") =>
  window.dispatchEvent(new CustomEvent(openTourEvent, { detail: id }));

export const openWhatsNew = () =>
  window.dispatchEvent(new Event(openNewsEvent));

/** What the person wants to do first. It orders the checklist and the quick
 * start cards, and picks the main tour's example page. It hides nothing. */
export const goals = [
  ["monitor", "Monitor Servers And Services"],
  ["containers", "Run And Manage Containers"],
  ["backup", "Back Up And Recover"],
  ["automate", "Automate With Flows"],
  ["secure", "Secure And Audit"],
  ["explore", "Look Around First"],
] as const;

/** Puts what serves the person's goals first, keeping the order otherwise. */
export function byGoals<T extends { goals: readonly string[] }>(
  list: readonly T[],
  chosen: readonly string[],
): T[] {
  const wanted = (x: T) => x.goals.some((g) => chosen.includes(g));
  return [...list.filter(wanted), ...list.filter((x) => !wanted(x))];
}
