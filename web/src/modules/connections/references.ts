// bao://<mount>/<path>#<key> references as the web app writes them; Core
// (internal/secretref) is what parses and checks them.

export const isReference = (v: unknown): v is string =>
  typeof v === "string" && v.trim().startsWith("bao://");

/** parseReference splits a reference into its secret path and key. */
export function parseReference(ref: string) {
  const s = ref.trim().replace(/^bao:\/\//, "");
  const [path, key = "value"] = s.split("#");
  return { path: path.replace(/\/+$/, ""), key: key || "value" };
}

/** appendReference adds KEY=<reference> to an env file, naming the key
 * after the secret's last folder and key: bao://secret/web/db#password
 * becomes DB_PASSWORD. */
export function appendReference(env: string, ref: string) {
  const { path, key } = parseReference(ref);
  const last = path.split("/").pop() || "SECRET";
  let name = (key === "value" ? last : `${last}_${key}`)
    .toUpperCase()
    .replace(/[^A-Z0-9_]/g, "_");
  if (/^[0-9]/.test(name)) name = "_" + name;
  const sep = env === "" || env.endsWith("\n") ? "" : "\n";
  return `${env}${sep}${name}=${ref.trim()}\n`;
}
