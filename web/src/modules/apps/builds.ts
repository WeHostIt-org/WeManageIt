import { api } from "../../lib/api";
import type { Build } from "./types";

// queueBuild starts a preview or a deployment and gives its build's ID.
export async function queueBuild(path: string, body: unknown) {
  const res = await fetch("/api" + path, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    body: JSON.stringify(body),
  });
  const out = await res.json();
  if (!res.ok) throw new Error(out.error ?? res.statusText);
  return res.headers.get("X-WMI-Build") ?? "";
}

// finished waits for a build; one that failed throws why.
export async function finished(app: string, build: string): Promise<Build> {
  for (;;) {
    const list = await api<Build[]>(`/apps/${app}/builds`);
    const b = list.find((x) => x.id === build);
    if (b && b.state !== "building") {
      if (b.state === "failed") throw new Error(b.error || "The build failed");
      return b;
    }
    if (!b) throw new Error("The build is not there any more");
    await new Promise((r) => setTimeout(r, 700));
  }
}
