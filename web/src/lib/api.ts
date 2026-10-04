export type User = {
  id: string;
  username: string;
  role: "admin" | "operator" | "viewer";
};
export type Environment = {
  id: string;
  name: string;
  endpoint: string;
  tags: string[];
  hasTLS: boolean;
};
export type Health = {
  name: string;
  version: string;
  os: string;
  cpus: number;
  memory: number;
  containers: number;
  running: number;
};
export type Container = {
  Id: string;
  Names: string[];
  Image: string;
  State: string;
  Status: string;
  Ports: { PublicPort?: number; PrivatePort: number; Type: string }[];
  Labels: Record<string, string>;
};
export type Settings = {
  instanceName: string;
  refreshSeconds: number;
  allowContainerRemoval: boolean;
};
export type Stack = {
  id: string;
  environmentId: string;
  name: string;
  definition: string;
  updated: string;
  version: number;
  configuration: StackConfiguration;
};
export type StackConfiguration = {
  source: string;
  files: { name: string; content: string }[];
  hostFiles: string[];
  envFile: string;
  bindings: Record<string, string>;
  arguments: Record<string, string[]>;
  ignoredServices: string[];
};
export async function api<T = unknown>(
  path: string,
  method = "GET",
  body?: unknown,
): Promise<T> {
  const response = await fetch("/api" + path, {
    method,
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await response
    .json()
    .catch(() => ({ error: "The server returned an unreadable response" }));
  if (!response.ok) {
    if (response.status === 401 && !path.startsWith("/auth") && path !== "/me")
      window.dispatchEvent(new Event("session-expired"));
    throw new Error(data.error || "Request failed");
  }
  return data;
}
export const message = (error: unknown) =>
  error instanceof Error ? error.message : "Something went wrong";
