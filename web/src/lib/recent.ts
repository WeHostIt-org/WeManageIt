// Recently opened pages and resources, per user and per browser, for the
// Overview's "Continue working" list. Storage may be unavailable; then the
// list is simply empty.
export type Visit = {
  // hash is the location to return to, without the leading "#".
  hash: string;
  title: string;
  kind: string;
  context?: string;
  at: number;
};

const key = (user: string) => "wmi.recent." + user;

export function recentVisits(user: string): Visit[] {
  try {
    const list = JSON.parse(localStorage.getItem(key(user)) || "[]");
    return Array.isArray(list)
      ? list.filter((v) => v && v.hash && v.title)
      : [];
  } catch {
    return [];
  }
}

export function recordVisit(user: string, visit: Omit<Visit, "at">) {
  if (!user || !visit.hash || visit.hash === "Overview") return;
  try {
    const list = recentVisits(user).filter((v) => v.hash !== visit.hash);
    list.unshift({ ...visit, at: Date.now() });
    localStorage.setItem(key(user), JSON.stringify(list.slice(0, 8)));
  } catch {
    /* Remembering visits is a convenience. */
  }
}
