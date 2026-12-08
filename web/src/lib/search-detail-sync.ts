// Reads and saves the search level of detail with Core (GET/PUT
// /api/me/search), so it follows the account to every browser, and keeps
// a copy in this browser so the palette opens with it at once.
import { useEffect, useState } from "react";
import { api } from "./api";
import {
  defaultPrefs,
  parsePrefs,
  type SearchDetailPrefs,
} from "./search-detail";

const cacheKey = "wmi-search-detail";
export const searchDetailEvent = "wmi-search-detail";

function readCache(): SearchDetailPrefs {
  try {
    const raw = localStorage.getItem(cacheKey);
    return raw ? parsePrefs(JSON.parse(raw)) : defaultPrefs;
  } catch {
    return defaultPrefs;
  }
}

let current: SearchDetailPrefs =
  typeof localStorage === "undefined" ? defaultPrefs : readCache();
let loaded = false;

function set(p: SearchDetailPrefs) {
  current = parsePrefs(p);
  try {
    localStorage.setItem(cacheKey, JSON.stringify(current));
  } catch {
    // Private windows may refuse storage; the account still has it.
  }
  if (typeof window !== "undefined")
    window.dispatchEvent(new Event(searchDetailEvent));
}

export const searchDetailPrefs = () => current;

/** loadSearchDetail reads the account's choice once per page load; a
 * failure keeps what this browser had. */
export async function loadSearchDetail(force = false) {
  if (loaded && !force) return current;
  try {
    set(await api<SearchDetailPrefs>("/me/search"));
    loaded = true;
  } catch {
    // Keep the cached choice.
  }
  return current;
}

/** saveSearchDetail shows the choice at once and saves it to the account;
 * a refusal puts the saved one back and throws. */
export async function saveSearchDetail(p: SearchDetailPrefs) {
  const before = current;
  set(p);
  try {
    set(await api<SearchDetailPrefs>("/me/search", "PUT", p));
  } catch (e) {
    set(before);
    throw e;
  }
  return current;
}

/** useSearchDetail returns the choice and draws again when it changes. */
export function useSearchDetail() {
  const [p, setP] = useState(searchDetailPrefs);
  useEffect(() => {
    const update = () => setP(searchDetailPrefs());
    window.addEventListener(searchDetailEvent, update);
    void loadSearchDetail();
    return () => window.removeEventListener(searchDetailEvent, update);
  }, []);
  return p;
}
