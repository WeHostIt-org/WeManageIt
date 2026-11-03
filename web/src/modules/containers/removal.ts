// settingsLink opens Settings at the container removal switch.
export const settingsLink = "#Settings?focus=container-removal";
export const removalOff = "Turn on container removal in Settings → Workspace";

// removePath is the removal call with its choices: force stops a running
// container first, volumes also removes its anonymous volumes.
export function removePath(
  base: string,
  force: boolean,
  volumes: boolean,
): string {
  const q = new URLSearchParams();
  if (force) q.set("force", "true");
  if (volumes) q.set("volumes", "true");
  const s = q.toString();
  return base + "/remove" + (s ? "?" + s : "");
}
