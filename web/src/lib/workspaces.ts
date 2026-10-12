export const workspaceAreas = [
  "Overview",
  "Infrastructure",
  "Automation",
  "Backup & recovery",
  "Security & access",
  "Integrations",
  "Websites",
] as const;
export type WorkspaceArea = (typeof workspaceAreas)[number];
export const pageAreas = {
  Overview: "Overview",
  Resources: "Overview",
  Activity: "Overview",
  "Service logs": "Overview",
  Alerts: "Overview",
  Environments: "Infrastructure",
  Kubernetes: "Infrastructure",
  Servers: "Infrastructure",
  Hosts: "Infrastructure",
  Proxmox: "Infrastructure",
  Monitoring: "Infrastructure",
  Containers: "Infrastructure",
  Images: "Infrastructure",
  Networks: "Infrastructure",
  Volumes: "Infrastructure",
  "Image updates": "Infrastructure",
  "Compose stacks": "Infrastructure",
  Terminals: "Infrastructure",
  Executions: "Automation",
  Checkouts: "Automation",
  "Image builds": "Automation",
  "Resource syncs": "Automation",
  "GitOps automation": "Automation",
  Procedures: "Automation",
  Actions: "Automation",
  Flows: "Automation",
  Apps: "Automation",
  Dependencies: "Automation",
  Schedules: "Automation",
  Approvals: "Automation",
  "HTTP routes": "Automation",
  Triggers: "Automation",
  Workers: "Automation",
  Versions: "Automation",
  "Changes & promotion": "Automation",
  "Delivery settings": "Automation",
  "Workspace home": "Automation",
  Folders: "Automation",
  Trash: "Automation",
  "Workspace settings": "Automation",
  Backups: "Backup & recovery",
  Security: "Security & access",
  Vulnerabilities: "Security & access",
  API: "Integrations",
  Registries: "Integrations",
  "Git repositories": "Integrations",
  "Git webhooks": "Integrations",
  "Shared configuration": "Integrations",
  Pangolin: "Integrations",
  Import: "Integrations",
  Sites: "Websites",
  Content: "Websites",
  Assets: "Websites",
  Code: "Websites",
  "Onboarding report": "Websites",
  Changes: "Websites",
  Releases: "Websites",
} satisfies Record<string, WorkspaceArea>;
export type Page = keyof typeof pageAreas | "Settings";
export function pageFromLocation(): Page {
  if (
    new URLSearchParams(location.search).get("auth") === "linked" &&
    !location.hash
  )
    return "Security";
  try {
    const value = decodeURIComponent(location.hash.slice(1));
    if (value === "Settings" || Object.hasOwn(pageAreas, value))
      return value as Page;
  } catch {
    /* Invalid fragments fall back to Overview. */
  }
  return "Overview";
}
