// WeManageIt's own icons for apps, by the names a manifest may use
// (internal/appmanifest Icons). A catalog cannot bring an image of its own.
import {
  Book,
  Bookmark,
  Box,
  Database,
  File,
  Film,
  Folder,
  GitBranch,
  Globe,
  Headphones,
  Home,
  Image,
  Lock,
  MessageSquare,
  Music,
  PenLine,
  RefreshCw,
  Rss,
  ScanLine,
  SquareCheck,
  Utensils,
  Workflow,
  type LucideIcon,
} from "lucide-react";

export const appIcons: Record<string, LucideIcon> = {
  app: Box,
  folder: Folder,
  sync: RefreshCw,
  image: Image,
  film: Film,
  music: Music,
  headphones: Headphones,
  git: GitBranch,
  book: Book,
  file: File,
  lock: Lock,
  scan: ScanLine,
  workflow: Workflow,
  message: MessageSquare,
  globe: Globe,
  pen: PenLine,
  home: Home,
  rss: Rss,
  utensils: Utensils,
  check: SquareCheck,
  bookmark: Bookmark,
  database: Database,
};

export function AppIcon({ name }: { name: string }) {
  const Icon = appIcons[name] ?? Box;
  return (
    <div className="app-logo" aria-hidden="true">
      <Icon size={20} />
    </div>
  );
}
