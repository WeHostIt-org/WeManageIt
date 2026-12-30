// The tours' words in other languages (docs/ONBOARDING.md, "Tours in Other
// Languages"). The tours themselves, with their targets, roles and pages,
// are in tours.ts, in English; a language is a file in words/, fetched only
// by a browser that asks for it. The app's own labels stay English in every
// language, since that is what the screen says.
export type TourWords = {
  title: string;
  about: string;
  /** By step id; the main tour's example page by example:<page>. */
  steps: Record<string, { title: string; text: string }>;
};
export type TourLanguage = {
  /** What it is asked for by, and the lang of the tour's card. */
  code: string;
  /** What the card itself says; {step} and {steps} are numbers. */
  card: {
    count: string;
    skip: string;
    back: string;
    next: string;
    done: string;
    close: string;
    progress: string;
    keys: string;
  };
  /** The offer above a page; {page}, {minutes} and {about} are filled in. */
  banner: { question: string; about: string; take: string; later: string };
  /** By tour id, and the tenant's main tour as tenant. */
  tours: Record<string, TourWords>;
};

export const english: Omit<TourLanguage, "tours"> = {
  code: "en",
  card: {
    count: "Step {step} of {steps}",
    skip: "Skip Tour",
    back: "Back",
    next: "Next",
    done: "Done",
    close: "Close tour",
    progress: "Tour progress",
    keys: "Arrow keys move between steps. Esc closes the tour; replay it any time from Help.",
  },
  banner: {
    question: "New to {page}?",
    about: "A {minutes}-minute tour shows {about}",
    take: "Take the Tour",
    later: "Not Now",
  },
};

export const languages: Record<string, () => Promise<TourLanguage>> = {
  de: () => import("./words/de").then((m) => m.de),
  es: () => import("./words/es").then((m) => m.es),
  fr: () => import("./words/fr").then((m) => m.fr),
  pt: () => import("./words/pt").then((m) => m.pt),
};

/** The first language asked for that the tours have; none for English. */
export function pickLanguage(asked: readonly string[]): string | undefined {
  const code = asked
    .map((l) => l.toLowerCase().split("-")[0])
    .find((l) => l === "en" || Object.hasOwn(languages, l));
  return code === "en" ? undefined : code;
}

/** The browser's language for tours, or none: English, also when its file
 * cannot be fetched. */
export async function tourLanguage(
  asked: readonly string[] = navigator.languages ?? [],
): Promise<TourLanguage | undefined> {
  const code = pickLanguage(asked);
  return code ? languages[code]().catch(() => undefined) : undefined;
}

export const fill = (text: string, values: Record<string, string | number>) =>
  text.replace(/\{(\w+)\}/g, (all, name) => String(values[name] ?? all));
