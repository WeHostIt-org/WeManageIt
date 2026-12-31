// Connected apps (docs/CONNECTED-APPS.md): outside programs an administrator
// registers and people let act as them.

export type ConnectedApp = {
  id: string;
  clientId: string;
  name: string;
  description: string;
  redirectUri: string;
  scopes: string[];
  signIn: boolean;
  enabled: boolean;
  createdBy: string;
  createdAt: string;
  secretChangedAt: string;
  people: number;
};
export type AppSecret = {
  id: string;
  clientId: string;
  secret: string;
  issuer?: string;
};
export type AppConnection = {
  id: string;
  name: string;
  description: string;
  scopes: string[];
  signIn: boolean;
  enabled: boolean;
  createdAt: string;
  lastUsed: string | null;
};
export type AppReview = {
  name: string;
  description: string;
  scopes: string[];
  returnTo: string;
  username: string;
  idleDays: number;
  signIn: boolean;
  known: boolean;
};
export type AppRequest = {
  responseType: string;
  clientId: string;
  redirectUri: string;
  scope: string;
  state: string;
  codeChallenge: string;
  codeChallengeMethod: string;
  nonce: string;
  prompt: string;
  maxAge: string;
};

/** The approval page's address; the token addresses are beside it. */
export const authorizePath = "/oauth/apps/authorize";
export const tokenPath = "/oauth/apps/token";

/** requestFrom reads what an app asks for from the page's address. Core
 * checks it; nothing here is trusted. */
export function requestFrom(search: string): AppRequest {
  const q = new URLSearchParams(search);
  const get = (name: string) => q.get(name) ?? "";
  return {
    responseType: get("response_type"),
    clientId: get("client_id"),
    redirectUri: get("redirect_uri"),
    scope: get("scope"),
    state: get("state"),
    codeChallenge: get("code_challenge"),
    codeChallengeMethod: get("code_challenge_method"),
    nonce: get("nonce"),
    prompt: get("prompt"),
    maxAge: get("max_age"),
  };
}

// Groups whose name alone does not say what they hold.
const groups: Record<string, string> = {
  work: "Work: projects, tasks and comments",
  alerts: "your notifications and alerts",
  me: "your name and role",
};

/** What an app that signs people in may be told besides their name. */
export const signInWords: Record<string, string> = {
  profile: "Your name and username",
  email: "Your email address",
  groups: "The names of your groups",
};

/** scopeWords says what a scope lets an app do. */
export function scopeWords(scope: string): string {
  const [group, verb] = scope.split(":");
  const what = groups[group] ?? group.replaceAll("-", " ");
  if (verb === "read") return `See ${what}`;
  if (verb === "write") return `Change ${what}`;
  return `${verb.charAt(0).toUpperCase()}${verb.slice(1).replaceAll("-", " ")}: ${what}`;
}

const returnKey = "wmi-connect-app";

/** rememberAppRequest keeps this page's address while the person signs in. */
export function rememberAppRequest() {
  sessionStorage.setItem(returnKey, location.href);
}

/** appReturn is the approval page to go back to: only this instance's. */
export function appReturn(saved: string | null, origin: string): string {
  return saved?.startsWith(`${origin}${authorizePath}?`) ? saved : "";
}

/** takeAppReturn is the approval page to go back to after signing in,
 * once. */
export function takeAppReturn(): string {
  const saved = sessionStorage.getItem(returnKey);
  sessionStorage.removeItem(returnKey);
  return appReturn(saved, location.origin);
}
