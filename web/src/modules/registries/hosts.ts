export type TokenHost = { registry: string; host: string };

/** hostLines is the list as the form shows it, one pair on each line. */
export const hostLines = (hosts: TokenHost[]) =>
  hosts.map((h) => `${h.registry} ${h.host}`).join("\n");

/** parseHosts reads the form's lines; bad is the first it cannot read. */
export function parseHosts(text: string): { hosts: TokenHost[]; bad: string } {
  const hosts: TokenHost[] = [];
  for (const line of text.split("\n")) {
    const words = line.trim().split(/\s+/).filter(Boolean);
    if (words.length === 0) continue;
    if (words.length !== 2) return { hosts: [], bad: line.trim() };
    hosts.push({ registry: words[0], host: words[1] });
  }
  return { hosts, bad: "" };
}
