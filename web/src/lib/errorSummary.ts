import { wikiHash } from "./wiki";
import { headingAnchor } from "./help-docs";

// Explanation is a common error in plain words, from Core
// (internal/errsummary); section is its heading in docs/COMMON-ERRORS.md.
export type Explanation = {
  code: string;
  summary: string;
  fix: string;
  section: string;
};

export const explanationLink = (e: Explanation) =>
  wikiHash("common-errors", headingAnchor(e.section));

const limit = 160;

// shortError is the first line of an error Core has no explanation for,
// cut at a word; whole is false when the full text says more.
export function shortError(text: string) {
  const full = text.trim();
  let line = full.split(/\r?\n/, 1)[0].trim();
  if (line.length > limit) {
    const cut = line.lastIndexOf(" ", limit);
    line = line.slice(0, cut > limit / 2 ? cut : limit).trimEnd() + "…";
  }
  return { text: line, whole: line === full };
}

// seconds is a short time in readable units: "45 seconds", "2 min 5 s".
export function seconds(n: number) {
  if (!Number.isFinite(n) || n < 0) return "Unknown";
  if (n < 1) return "less than a second";
  const s = Math.round(n);
  if (s < 60) return s === 1 ? "1 second" : `${s} seconds`;
  const m = Math.floor(s / 60);
  if (m < 60) return s % 60 ? `${m} min ${s % 60} s` : `${m} min`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
}
