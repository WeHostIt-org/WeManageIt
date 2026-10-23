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
  Activity,
  Telescope,
  ChevronDown,
  Check,
} from "lucide-react";
import { workspaceAreas, type WorkspaceArea } from "../lib/workspaces";
const icons = [
  LayoutGrid,
  LayoutDashboard,
  Server,
  Workflow,
  DatabaseBackup,
  ShieldCheck,
  Plug,
  Globe,
  PanelsTopLeft,
  Activity,
  Telescope,
];
const descriptions = [
  "Your dashboards, arranged your way",
  "Health, resources and activity",
  "Servers, containers and deployments",
  "Procedures, actions and schedules",
  "Database backups and recovery",
  "Account security and identity providers",
  "Repositories, registries and APIs",
  "Content, previews and publishing",
  "Embedded pages and container web apps",
  "Uptime monitors, maintenance and status",
  "Explore metrics, logs and traces; alert rules and data sources",
];
export default function WorkspaceSwitcher({
  area,
  available,
  onChange,
}: {
  area: WorkspaceArea;
  available: WorkspaceArea[];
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
  const Icon = icons[workspaceAreas.indexOf(area)];
  return (
    <div
      className="workspace-switcher"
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
              ".workspace-options button:not(:disabled)",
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
        aria-label={`Workspace area: ${area}`}
        aria-expanded={open}
        aria-controls="workspace-options"
        onClick={() => setOpen(!open)}
      >
        <Icon size={19} />
        <span>{area}</span>
        <ChevronDown size={16} />
      </button>
      {open && (
        <nav
          id="workspace-options"
          className="workspace-options"
          aria-label="Workspace areas"
        >
          {workspaceAreas.map((name, i) => {
            const AreaIcon = icons[i],
              allowed = available.includes(name);
            return (
              <button
                key={name}
                disabled={!allowed}
                aria-current={name === area ? "true" : undefined}
                onClick={() => {
                  onChange(name);
                  setOpen(false);
                  trigger.current?.focus();
                }}
              >
                <AreaIcon size={21} />
                <span>
                  <strong>{name}</strong>
                  <small>
                    {allowed
                      ? descriptions[i]
                      : name === "Websites"
                        ? "An administrator adds you to a site"
                        : "Administrator access required"}
                  </small>
                </span>
                {name === area && <Check size={18} />}
              </button>
            );
          })}
        </nav>
      )}
    </div>
  );
}
