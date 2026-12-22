// Instance health as the banner and the Instance Health panel both read it:
// one report, held once in the page cache, so the two never show different
// readings of the same check.
import { pageCache, useCached } from "../../lib/pagecache";

export type HealthAlert = {
  id: number;
  /** The key of the check that raised it (HealthCheck.key). */
  check: string;
  level: "critical" | "warning" | "info";
  /** Title and message are from when the alert opened. */
  title: string;
  message: string;
  /** link shows more in the app, such as Core's own database live. */
  link?: string;
  startedAt: string;
  acknowledged: boolean;
  acknowledgedBy: string[];
};
export type HealthCheck = {
  key: string;
  title: string;
  ok: boolean;
  level?: string;
  detail: string;
  action?: string;
  link?: string;
  since?: string;
};
export type HealthReport = {
  checkedAt: string | null;
  checks: HealthCheck[];
  alerts: HealthAlert[];
};

export const HEALTH_PATH = "/health/instance";
/** Core checks every 30 seconds, so an older report is read again. */
const HEALTH_AGE = 30_000;

/** useInstanceHealth is the one report every part of the app shows. */
export const useInstanceHealth = () =>
  useCached<HealthReport>(HEALTH_PATH, { maxAge: HEALTH_AGE });

/** showReport puts a report Core just answered in place of the shared one. */
export const showReport = (r: HealthReport) =>
  pageCache().set<HealthReport>(HEALTH_PATH, () => r);

export type BannerReading = {
  alert: HealthAlert;
  level: string;
  title: string;
  message: string;
  link?: string;
  /** When the title was read; absent when it is only from the alert. */
  checkedAt?: string;
  /** Other open alerts not acknowledged. */
  more: number;
};

/** bannerReading is what the banner says: the first alert not acknowledged,
 * with what its check reads now. An alert whose check is not in the report
 * (something that happened once) keeps its own words. */
export function bannerReading(
  r: HealthReport | undefined,
): BannerReading | null {
  const open = (r?.alerts ?? []).filter((a) => !a.acknowledged);
  if (!r || !open.length) return null;
  const alert = open[0],
    more = open.length - 1;
  const check = r.checks.find((c) => c.key === alert.check);
  if (!check || !r.checkedAt)
    return {
      alert,
      level: alert.level,
      title: alert.title,
      message: alert.message,
      link: alert.link,
      more,
    };
  return {
    alert,
    level: check.ok ? alert.level : (check.level ?? alert.level),
    title: check.ok
      ? `${check.title}: passes now, the alert is closing`
      : `${check.title}: ${check.detail}`,
    message: check.ok ? "" : (check.action ?? alert.message),
    link: check.link ?? alert.link,
    checkedAt: r.checkedAt,
    more,
  };
}
