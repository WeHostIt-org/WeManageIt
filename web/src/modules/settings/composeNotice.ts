// The notice that the Compose file still lacks the cache service
// (docs/UPGRADES.md) comes back until the file has it. An administrator who
// has seen it can put it away for seven days, in this browser and for their
// own account only.
export const acknowledgedDays = 7;
const key = (userId: string) => "wmi.compose.acknowledged." + userId;

/** Whether an acknowledgement made then still holds now. A time ahead of
 * this browser's clock does not count. */
export function stillAcknowledged(at: number, now = Date.now()) {
  return at > 0 && at <= now && now - at < acknowledgedDays * 86400000;
}

export function composeAcknowledged(userId: string): boolean {
  try {
    return stillAcknowledged(Number(localStorage.getItem(key(userId))) || 0);
  } catch {
    return false;
  }
}

export function acknowledgeCompose(userId: string) {
  try {
    localStorage.setItem(key(userId), String(Date.now()));
  } catch {
    // The notice comes back on the next visit.
  }
}
