import type { ReactNode } from "react";
import {
  Book,
  BookOpen,
  Building2,
  ClipboardList,
  Cloud,
  Code,
  Database,
  FileText,
  Folder,
  Globe,
  GraduationCap,
  Library,
  LifeBuoy,
  Lightbulb,
  Lock,
  Map as MapIcon,
  Notebook,
  Rocket,
  Server,
  Shield,
  Users,
  Wrench,
} from "lucide-react";
import { api } from "../../lib/api";
import { StateIcon } from "../../components/ui";
import type { Access, DocsSettings, Visibility } from "./model";
import { visibilityLabels } from "./model";

const icons: Record<string, typeof Book> = {
  book: Book,
  "book-open": BookOpen,
  notebook: Notebook,
  library: Library,
  "file-text": FileText,
  folder: Folder,
  server: Server,
  shield: Shield,
  wrench: Wrench,
  "life-buoy": LifeBuoy,
  users: Users,
  "graduation-cap": GraduationCap,
  rocket: Rocket,
  lightbulb: Lightbulb,
  globe: Globe,
  database: Database,
  cloud: Cloud,
  code: Code,
  "clipboard-list": ClipboardList,
  map: MapIcon,
};

/** SpaceIcon draws a space's icon (decorative: the name says it). */
export function SpaceIcon({
  icon,
  size = 20,
}: {
  icon: string;
  size?: number;
}) {
  const Icon = icons[icon] ?? Book;
  return <Icon size={size} aria-hidden="true" />;
}

const visibilityIcons: Record<Visibility, typeof Lock> = {
  restricted: Lock,
  internal: Building2,
  public: Globe,
};

/** VisibilityTag says who may read a space, with an icon and words. */
export function VisibilityTag({ visibility }: { visibility: Visibility }) {
  const Icon = visibilityIcons[visibility];
  return (
    <span className={"docs-visibility " + visibility}>
      <Icon size={14} aria-hidden="true" />
      {visibilityLabels[visibility]}
    </span>
  );
}

const accessWords: Record<Access, string> = {
  view: "Can View",
  edit: "Can Edit",
  admin: "Admin",
  pages: "Some Pages",
};

export function AccessTag({ access }: { access: Access }) {
  return <span className="kind-tag">{accessWords[access]}</span>;
}

export const canEdit = (a: Access) => a === "edit" || a === "admin";

/** errorOf reads a failed request's status and body (lib/api errors). */
export function errorOf(e: unknown): { status: number; body: unknown } {
  const x = e as { status?: number; body?: unknown };
  return { status: x?.status ?? 0, body: x?.body };
}

let settingsCache: Promise<DocsSettings> | null = null;

/** docsSettings reads the Docs settings once per page load. */
export function docsSettings(fresh = false) {
  if (!settingsCache || fresh)
    settingsCache = api<DocsSettings>("/docs/settings").catch((e) => {
      settingsCache = null;
      throw e;
    });
  return settingsCache;
}

export function Notice({
  state,
  children,
}: {
  state: "good" | "warn" | "bad";
  children: ReactNode;
}) {
  return (
    <div
      className={"docs-notice state-surface state-" + state}
      role={state === "good" ? "status" : "alert"}
    >
      <StateIcon state={state} />
      <div>{children}</div>
    </div>
  );
}
