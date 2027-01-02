import { useEffect, useRef, useState } from "react";
import {
  LayoutGrid,
  LayoutDashboard,
  Server,
  Workflow,
  DatabaseBackup,
  ShieldCheck,
  Plug,
  Globe,
  PanelsTopLeft,
  FolderOpen,
  Activity,
  Siren,
  BellRing,
  Telescope,
  MonitorSmartphone,
  BookText,
  Sparkles,
  FileCode2,
  SquareKanban,
  BriefcaseBusiness,
  Megaphone,
  ChevronDown,
  Check,
  type LucideIcon,
} from "lucide-react";
import {
  areaTitle,
  workspaceAreas,
  type WorkspaceArea,
} from "../lib/workspaces";
import { HelpTip } from "./HelpTip";
import type { PluginArea } from "./switcher/areas";
// Keyed by area, so an area added to workspaceAreas without an icon or a
// description fails the type check instead of rendering an undefined icon,
// which blanked the page when the list was positional.
// The Integrations sidebar reuses them to mark where a plugin also appears.
export const areaIcons: Record<WorkspaceArea, LucideIcon> = {
  Dashboard: LayoutGrid,
  Overview: LayoutDashboard,
  Infrastructure: Server,
  Automation: Workflow,
  "Backup & recovery": DatabaseBackup,
  "Security & access": ShieldCheck,
  Integrations: Plug,
  Websites: Globe,
  "Web views": PanelsTopLeft,
  "File sharing": FolderOpen,
  Status: Activity,
  Incidents: Siren,
  Notifications: BellRing,
  Observe: Telescope,
  "Remote access": MonitorSmartphone,
  Docs: BookText,
  "Artificial intelligence": Sparkles,
  "Infrastructure as code": FileCode2,
  Work: SquareKanban,
  Advertising: Megaphone,
  Business: BriefcaseBusiness,
};
const descriptions: Record<WorkspaceArea, string> = {
  Dashboard: "Your dashboards, arranged your way",
  Overview: "Health, resources and activity",
  Infrastructure: "Servers, containers and deployments",
  Automation: "Procedures, Actions and Schedules",
  "Backup & recovery": "Database backups and recovery",
  "Security & access": "Security posture, people and protection",
  Integrations: "Repositories, registries and APIs",
  Websites: "Content, previews and publishing",
  "Web views": "Embedded pages and container web apps",
  "File sharing": "Shares, grants and file transfers",
  Status: "Uptime monitors, maintenance and status",
  Incidents: "Incidents, on-call schedules and escalation",
  Notifications: "Events, routing, channels and deliveries",
  Observe: "Explore metrics, logs and traces; alert rules and data sources",
  "Remote access": "Connections to your Servers and the hosts behind them",
  Docs: "Spaces of pages your team writes, with history and rights",
  "Artificial intelligence":
    "AI providers, your keys, the AI policy and permissions",
  "Infrastructure as code":
    "Plans of OpenTofu and Terraform repositories, run on your runners",
  Work: "Projects of issues, with fields and rights your team sets",
  Advertising: "Ad accounts, campaigns and what they spend",
  Business: "Companies, their contacts and the people who work here",
};
export default function WorkspaceSwitcher({
  area,
  available,
  own = [],
  onChange,
}: {
  area: WorkspaceArea;
  available: WorkspaceArea[];
  // The areas plugins bring.
  own?: PluginArea[];
  onChange: (area: WorkspaceArea) => void;
}) {
  const [open, setOpen] = useState(false);
  const host = useRef<HTMLDivElement>(null),
    trigger = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const dismiss = (event: PointerEvent) => {
      if (!host.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", dismiss);
    return () => document.removeEventListener("pointerdown", dismiss);
  }, []);
  const here = own.find((a) => a.here),
    Icon = here?.Icon ?? areaIcons[area],
    title = here?.title ?? areaTitle(area);
  return (
    <div
      className="workspace-switcher"
      data-tour="workspaces"
      ref={host}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node)) setOpen(false);
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          setOpen(false);
          trigger.current?.focus();
        }
        if (open && ["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) {
          e.preventDefault();
          const buttons = Array.from(
            host.current!.querySelectorAll<HTMLButtonElement>(
              // The areas only, not the "?" beside their names.
              ".workspace-options > button",
            ),
          );
          const index = buttons.indexOf(
            document.activeElement as HTMLButtonElement,
          );
          buttons[
            e.key === "Home"
              ? 0
              : e.key === "End"
                ? buttons.length - 1
                : (index + (e.key === "ArrowDown" ? 1 : -1) + buttons.length) %
                  buttons.length
          ]?.focus();
        }
      }}
    >
      <span className="workspace-label" aria-hidden="true">
        Workspace area
      </span>
      <button
        ref={trigger}
        className="workspace-trigger"
        aria-label={`Workspace area: ${title}`}
        // The name may be cut short or hidden in a narrow top bar.
        title={`Workspace area: ${title}`}
        aria-expanded={open}
        aria-controls="workspace-options"
        onClick={() => setOpen(!open)}
      >
        <Icon size={19} />
        <span>{title}</span>
        <ChevronDown size={16} />
      </button>
      {open && (
        <nav
          id="workspace-options"
          className="workspace-options"
          aria-label="Workspace areas"
        >
          {/* Only what the person can open: the others are not named. */}
          {workspaceAreas
            .filter((name) => available.includes(name))
            .map((name) => {
              const AreaIcon = areaIcons[name];
              return (
                <button
                  key={name}
                  aria-current={name === area && !here ? "true" : undefined}
                  onClick={() => {
                    onChange(name);
                    setOpen(false);
                    trigger.current?.focus();
                  }}
                >
                  <AreaIcon size={21} />
                  <span>
                    <strong>{areaTitle(name)}</strong>
                    <HelpTip as="small">{descriptions[name]}</HelpTip>
                  </span>
                  {name === area && !here && <Check size={18} />}
                </button>
              );
            })}
          {own.map((a) => (
            <button
              key={a.id}
              aria-current={a.here ? "true" : undefined}
              onClick={() => {
                a.open();
                setOpen(false);
                trigger.current?.focus();
              }}
            >
              <a.Icon size={21} />
              <span>
                <strong>{a.title}</strong>
                <HelpTip as="small">{a.line}</HelpTip>
              </span>
              {a.here && <Check size={18} />}
            </button>
          ))}
        </nav>
      )}
    </div>
  );
}
