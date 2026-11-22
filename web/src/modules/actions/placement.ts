// Where a script runs (settings.placement), as the server reads it in
// internal/modules/actions/runtimes.go (Settings.Where).

export type Placement = "core" | "container" | "host";
export type PlacementKind = "deno" | "container" | "sql" | "ssh";

export type PlacementSettingsLike = {
  placement?: string;
  environmentId?: string;
  tag?: string;
};

// placementOf is the placement a script runs with. Settings saved before
// placements existed keep their behaviour: a Server means a container on
// it; anything else runs from WeManageIt. Only container runtimes choose.
export function placementOf(
  kind: PlacementKind | undefined,
  s: PlacementSettingsLike,
): Placement {
  if (kind !== "container") return "core";
  if (
    s.placement === "core" ||
    s.placement === "container" ||
    s.placement === "host"
  )
    return s.placement;
  return s.environmentId ? "container" : "core";
}

// withPlacement switches the placement: WeManageIt forgets the Server
// (the runner or the default Docker Server is chosen when it runs).
export function withPlacement<T extends PlacementSettingsLike>(
  s: T,
  p: Placement,
): T & { placement: Placement } {
  const next = { ...s, placement: p };
  if (p !== "container") delete next.environmentId;
  return next;
}

// needsContainer lists runtimes that only run in a real container.
export const needsContainer = (runtime: string) =>
  runtime === "container" || runtime === "browser";

export type PlacementCard = {
  id: Placement;
  name: string;
  description: string;
  disabled: boolean;
  // reason explains a disabled card.
  reason?: string;
};

// placementCards are the three choices of Where It Runs. Server Hosts is
// reserved: shown, never selectable yet.
export function placementCards(
  kind: PlacementKind | undefined,
): PlacementCard[] {
  const fixed = kind !== "container";
  return [
    {
      id: "core",
      name: "WeManageIt",
      description: "No Server needed. Reaches APIs by URL.",
      disabled: false,
    },
    {
      id: "container",
      name: "Container on a Server",
      description: "As today, on one Docker Server.",
      disabled: fixed,
      reason: fixed ? "This language runs from WeManageIt itself." : undefined,
    },
    {
      id: "host",
      name: "Server Hosts",
      description: "On each Server itself, through the agent.",
      disabled: true,
      reason: "Coming later.",
    },
  ];
}

// placementSummary is the one-line answer to "where does it run" for the
// editor's header and the runtime table.
export function placementSummary(
  kind: PlacementKind | undefined,
  runtime: string,
  s: PlacementSettingsLike,
  serverName: (id: string) => string | undefined,
): string {
  if (s.tag) return `Workers tagged ${s.tag}`;
  if (kind === "deno") return "WeManageIt (Deno on Core)";
  if (kind === "sql") return "WeManageIt, connecting to the database";
  if (kind === "ssh") return "WeManageIt, over SSH";
  if (placementOf(kind, s) === "container") {
    const name = s.environmentId ? serverName(s.environmentId) : undefined;
    return name ? `A container on ${name}` : "No Server chosen";
  }
  return needsContainer(runtime)
    ? "WeManageIt, on the Default Docker Server"
    : "WeManageIt (the runner, else the Default Docker Server)";
}
