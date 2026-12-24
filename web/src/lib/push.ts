// Push notifications in this browser (docs/NOTIFICATIONS.md, "Push
// notifications"). The browser makes a subscription with this install's
// public key; Core keeps it as one of the person's devices and sends to
// it. The service worker (public/sw.js) shows what arrives.
import { api } from "./api";
import { embedded } from "./embed";

export type PushDevice = {
  id: string;
  name: string;
  /** The SHA-256 of the browser's push address: a browser finds itself by
   * it. */
  fingerprint: string;
  detail: boolean;
  contactMethodId?: string;
  createdAt: string;
  lastSeenAt: string;
  lastSentAt: string | null;
  lastResult: string;
  expiresAt: string | null;
};

export type PushState = {
  enabled: boolean;
  publicKey: string;
  devices: PushDevice[];
  maxDevices: number;
};

export type PushSupport =
  "ready" | "blocked" | "install" | "insecure" | "desktop" | "none";

/** pushSupport says whether this browser can get push notifications, or
 * what stands in the way. */
export function pushSupport(
  w: {
    isSecureContext: boolean;
    navigator: { userAgent: string; standalone?: boolean };
    PushManager?: unknown;
    Notification?: { permission: string };
  } & object = window as never,
  inDesktop = embedded(),
): PushSupport {
  if (inDesktop) return "desktop";
  if (!w.isSecureContext) return "insecure";
  if (
    !("serviceWorker" in w.navigator) ||
    !w.PushManager ||
    !("Notification" in w)
  )
    // iPhones and iPads offer push only to an app on the Home Screen.
    return /iPhone|iPad/.test(w.navigator.userAgent) && !w.navigator.standalone
      ? "install"
      : "none";
  return w.Notification?.permission === "denied" ? "blocked" : "ready";
}

export const supportText: Record<Exclude<PushSupport, "ready">, string> = {
  blocked:
    "This browser blocks notifications from this site. Allow them in the site's settings, then reload the page.",
  install:
    "On an iPhone or iPad, add this app to the Home Screen first (Share, then Add to Home Screen), and turn push on in the app opened from there.",
  insecure:
    "Push notifications need HTTPS with a certificate this browser trusts.",
  desktop:
    "The desktop app shows its own notifications. Turn push on in a browser or on a phone.",
  none: "This browser does not support push notifications.",
};

/** deviceName is a first name for this browser, such as "Firefox on
 * Android". */
export function deviceName(ua: string) {
  const browser =
    (/Edg\//.test(ua) && "Edge") ||
    (/OPR\//.test(ua) && "Opera") ||
    (/Firefox\/|FxiOS/.test(ua) && "Firefox") ||
    (/Chrome\/|CriOS/.test(ua) && "Chrome") ||
    (/Safari\//.test(ua) && "Safari") ||
    "Browser";
  const system =
    (/iPhone/.test(ua) && "iPhone") ||
    (/iPad/.test(ua) && "iPad") ||
    (/Android/.test(ua) && "Android") ||
    (/Windows/.test(ua) && "Windows") ||
    (/Mac OS X/.test(ua) && "Mac") ||
    (/Linux/.test(ua) && "Linux") ||
    "";
  return system ? `${browser} on ${system}` : browser;
}

/** keyBytes decodes the install's public key for the browser. */
export function keyBytes(key: string): Uint8Array<ArrayBuffer> {
  const b64 = key.replace(/-/g, "+").replace(/_/g, "/");
  const raw = atob(b64 + "=".repeat((4 - (b64.length % 4)) % 4));
  const out = new Uint8Array(new ArrayBuffer(raw.length));
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

export async function fingerprint(endpoint: string) {
  const sum = await crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(endpoint),
  );
  return [...new Uint8Array(sum)]
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
}

async function registration() {
  return (
    (await navigator.serviceWorker.getRegistration("/")) ??
    (await navigator.serviceWorker.register("/sw.js"))
  );
}

async function subscription() {
  if (pushSupport() !== "ready") return null;
  const reg = await navigator.serviceWorker.getRegistration("/");
  return (await reg?.pushManager.getSubscription()) ?? null;
}

/** thisDevice is this browser's fingerprint, "" when push is off here. */
export async function thisDevice() {
  const sub = await subscription().catch(() => null);
  return sub ? fingerprint(sub.endpoint) : "";
}

const markerKey = "wmi.push.device";
const mark = (value: string) => {
  try {
    if (value) localStorage.setItem(markerKey, value);
    else localStorage.removeItem(markerKey);
  } catch {
    // Without storage a renewed subscription has to be turned on again.
  }
};
const marked = () => {
  try {
    return localStorage.getItem(markerKey) ?? "";
  } catch {
    return "";
  }
};

/** turnOn asks for permission, subscribes this browser and registers it. */
export async function turnOn(state: PushState, detail: boolean) {
  if ((await Notification.requestPermission()) !== "granted")
    throw new Error(supportText.blocked);
  const reg = await registration();
  await navigator.serviceWorker.ready;
  const key = keyBytes(state.publicKey);
  let sub = await reg.pushManager.getSubscription();
  const used = sub?.options.applicationServerKey;
  if (sub && (!used || !same(new Uint8Array(used), key))) {
    // Made with a key this install no longer has.
    await sub.unsubscribe();
    sub = null;
  }
  sub ??= await reg.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: key,
  });
  const device = await api<PushDevice>("/me/push/devices", "POST", {
    ...sub.toJSON(),
    name: deviceName(navigator.userAgent),
    detail,
  });
  mark(device.fingerprint);
  return device;
}

export function same(a: Uint8Array, b: Uint8Array) {
  return a.length === b.length && a.every((x, i) => x === b[i]);
}

/** forgetBrowser ends the subscription in this browser on signing out:
 * whoever signs in next must not get the last person's messages. */
export async function forgetBrowser() {
  mark("");
  const sub = await subscription().catch(() => null);
  await sub?.unsubscribe().catch(() => false);
}

/** refreshPlan decides what to tell Core about this browser when the app
 * starts: refresh the device it already is, take over the one it was
 * before the browser renewed its subscription, or nothing. A browser that
 * is not one of the person's devices is never added by itself. */
export function refreshPlan(
  devices: Pick<PushDevice, "id" | "name" | "detail" | "fingerprint">[],
  now: string,
  before: string,
): { register: boolean; remove?: string; name?: string; detail?: boolean } {
  if (!now) return { register: false };
  if (devices.some((d) => d.fingerprint === now)) return { register: true };
  const old = before && devices.find((d) => d.fingerprint === before);
  return old
    ? {
        register: true,
        remove: old.id,
        name: old.name,
        detail: old.detail,
      }
    : { register: false };
}

/** refreshDevice keeps this browser's registration current. It runs once
 * after sign-in and never asks for anything. */
export async function refreshDevice() {
  try {
    const sub = await subscription();
    if (!sub) return;
    const state = await api<PushState>("/me/push");
    if (!state.enabled) return;
    const now = await fingerprint(sub.endpoint);
    const plan = refreshPlan(state.devices, now, marked());
    if (!plan.register) return;
    await api("/me/push/devices", "POST", {
      ...sub.toJSON(),
      name: plan.name,
      detail: plan.detail,
    });
    mark(now);
    if (plan.remove) await api(`/me/push/devices/${plan.remove}`, "DELETE");
  } catch {
    // The next start tries again.
  }
}
