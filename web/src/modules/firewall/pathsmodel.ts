// Network Paths labels and wording (docs/NETWORK-PATHS.md).

export const classLabels: Record<string, string> = {
  "proxy-public": "Proxy, public",
  "proxy-auth": "Proxy with sign-in",
  mesh: "Mesh",
  direct: "Direct",
  tunnel: "Local only",
  internal: "Internal",
};

export const findingLabels: Record<string, string> = {
  private_exposed: "Private but exposed",
  public_not_proxied: "Public, not proxied",
  public_no_route: "Open, no route",
  docker_bypass: "Docker bypass",
  class_mismatch: "Differs from intent",
  no_outbound: "No outbound path",
};

/** classTone colours a path by how open it is. */
export const classTone = (c: string) =>
  c === "direct" ? "warn" : c === "proxy-public" ? "neutral" : "good";

/** intentText says what was declared for a path and where it came from. */
export function intentText(declared: string, declaredBy: string) {
  if (declared === "undeclared") return "Not declared";
  if (declaredBy.startsWith("tag:"))
    return `${declared}, by tag ${declaredBy.slice(4)}`;
  return declaredBy === "server" ? `${declared}, for the Server` : declared;
}
