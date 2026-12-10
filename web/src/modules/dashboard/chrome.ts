// What a dashboard link hides, as Grafana's URL parameters do: kiosk
// hides the app shell, header and toolbar; _dash.hide* hide one control.

export type Chrome = {
  kiosk: boolean;
  hideTimePicker: boolean;
  hideVariables: boolean;
  hideLinks: boolean;
  hideRefresh: boolean;
};

const on = (p: URLSearchParams, k: string) => {
  if (!p.has(k)) return false;
  const v = (p.get(k) ?? "").toLowerCase();
  return v !== "false" && v !== "0";
};

export function chromeOf(p: URLSearchParams): Chrome {
  const kiosk = on(p, "kiosk");
  return {
    kiosk,
    hideTimePicker: on(p, "_dash.hideTimePicker"),
    hideVariables: on(p, "_dash.hideVariables"),
    hideLinks: on(p, "_dash.hideLinks"),
    hideRefresh: on(p, "_dash.hideRefresh"),
  };
}

// withoutKiosk is the link that leaves kiosk mode and keeps the rest.
export function withoutKiosk(p: URLSearchParams): URLSearchParams {
  const q = new URLSearchParams(p);
  q.delete("kiosk");
  return q;
}

// Playlist play state carried in the link: playlist=<uid>&pi=<index>.
export function playlistOf(
  p: URLSearchParams,
): { uid: string; index: number } | null {
  const uid = p.get("playlist") ?? "";
  if (!/^[A-Za-z0-9_-]{1,64}$/.test(uid)) return null;
  const index = Math.max(0, Math.floor(Number(p.get("pi")) || 0));
  return { uid, index };
}

// nextStop is the index after i in a list of n, wrapping round.
export const nextStop = (i: number, n: number, step = 1) =>
  n <= 0 ? 0 : (((i + step) % n) + n) % n;
