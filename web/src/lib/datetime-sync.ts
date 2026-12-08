// Reads and saves the date and time preferences with Core, so they follow
// the account to every browser. lib/datetime.ts applies them.
import { useEffect, useState } from "react";
import { api } from "./api";
import {
  dateTimeEvent,
  dateTimePrefs,
  setDateTimePrefs,
  type DateTimePrefs,
} from "./datetime";

export type DateTimeSettings = {
  own: DateTimePrefs;
  instance: DateTimePrefs;
};

// loadDateTimePrefs reads the signed-in person's preferences and the
// instance default. A failure keeps what this browser had.
export async function loadDateTimePrefs() {
  try {
    const s = await api<DateTimeSettings>("/me/datetime");
    setDateTimePrefs(s);
    return s;
  } catch {
    return null;
  }
}

export async function saveOwnDateTimePrefs(own: DateTimePrefs) {
  const s = await api<DateTimeSettings>("/me/datetime", "PUT", own);
  setDateTimePrefs(s);
  return s;
}

export async function saveInstanceDateTimePrefs(instance: DateTimePrefs) {
  const saved = await api<DateTimePrefs>("/settings/datetime", "PUT", instance);
  setDateTimePrefs({ instance: saved });
  return saved;
}

// useDateTimePrefs returns the preferences in effect and draws again when
// they change.
export function useDateTimePrefs() {
  const [p, setP] = useState(dateTimePrefs);
  useEffect(() => {
    const update = () => setP(dateTimePrefs());
    window.addEventListener(dateTimeEvent, update);
    return () => window.removeEventListener(dateTimeEvent, update);
  }, []);
  return p;
}
