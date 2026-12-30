// The node panel's folded categories, kept in this browser.
const KEY = "wmi.flows.folded-groups";

export function readFolded(raw: string | null): Set<string> {
  try {
    const list: unknown = JSON.parse(raw ?? "[]");
    return new Set(
      Array.isArray(list) ? list.filter((x) => typeof x === "string") : [],
    );
  } catch {
    return new Set();
  }
}

export function toggled(folded: Set<string>, group: string): Set<string> {
  const next = new Set(folded);
  if (!next.delete(group)) next.add(group);
  return next;
}

export function loadFolded(): Set<string> {
  try {
    return readFolded(localStorage.getItem(KEY));
  } catch {
    return new Set();
  }
}

export function saveFolded(folded: Set<string>) {
  try {
    localStorage.setItem(KEY, JSON.stringify([...folded].sort()));
  } catch {
    // Without storage they stay folded until the page closes.
  }
}
