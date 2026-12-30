import {
  ArrowRight,
  Bell,
  Bot,
  Box,
  Clock,
  Cloud,
  Code,
  CodeXml,
  Database,
  FileArchive,
  FileCode,
  FileDown,
  FileInput,
  FileOutput,
  FileText,
  FileUp,
  Files,
  FolderSync,
  GitBranch,
  GitCommitHorizontal,
  GitCompare,
  Globe,
  Hourglass,
  Image,
  KeyRound,
  KeySquare,
  Layers,
  ListTree,
  Mail,
  Merge,
  MessageSquare,
  PackageOpen,
  Play,
  Plug,
  Puzzle,
  Server,
  Shield,
  Sparkles,
  Split,
  SquareTerminal,
  Ticket,
  Timer,
  TriangleAlert,
  UserCheck,
  Webhook,
  Workflow,
  Zap,
  type LucideIcon,
} from "lucide-react";

const byType: Record<string, LucideIcon> = {
  "trigger.manual": Play,
  "trigger.schedule": Clock,
  "trigger.error": TriangleAlert,
  "trigger.notify": Bell,
  "core.noop": ArrowRight,
  "core.merge": Merge,
  "core.if": GitBranch,
  "core.switch": Split,
  "core.splitOut": ListTree,
  "core.aggregate": Layers,
  "core.wait": Hourglass,
  "core.approval": UserCheck,
  "core.code": Code,
  "core.subflow": Workflow,
  "core.readFile": FileInput,
  "core.writeFile": FileOutput,
  "core.convertToFile": FileDown,
  "core.extractFromFile": FileUp,
  "core.compress": FileArchive,
  "core.decompress": PackageOpen,
  "wmi.action": Zap,
  "plugin.step": Puzzle,
};
const byGroup: Record<string, LucideIcon> = {
  trigger: Play,
  wmi: Zap,
  plugin: Puzzle,
  files: Files,
};
// byName are the Lucide icons a node may name (plugin nodes' lucide:<name>);
// others fall back to the group's.
const byName: Record<string, LucideIcon> = {
  bot: Bot,
  clock: Clock,
  cloud: Cloud,
  code: Code,
  database: Database,
  "folder-sync": FolderSync,
  "git-commit": GitCommitHorizontal,
  globe: Globe,
  "code-xml": CodeXml,
  "file-code": FileCode,
  "file-text": FileText,
  "git-compare": GitCompare,
  image: Image,
  "key-round": KeyRound,
  "key-square": KeySquare,
  mail: Mail,
  "message-square": MessageSquare,
  plug: Plug,
  puzzle: Puzzle,
  server: Server,
  shield: Shield,
  sparkles: Sparkles,
  terminal: SquareTerminal,
  ticket: Ticket,
  timer: Timer,
  webhook: Webhook,
  workflow: Workflow,
  zap: Zap,
};

// lucideIcon is the Lucide icon a plugin names as lucide:<name>, when it is
// one of byName; the Marketplace shows it on the plugin's card.
export const lucideIcon = (icon: string | undefined) =>
  icon?.startsWith("lucide:") ? byName[icon.slice(7)] : undefined;

// NodeIcon is a node type's icon tile; its colour says the group. A plugin
// node's own icon is an SVG Core serves as an image, which runs nothing.
export function NodeIcon({
  type,
  group,
  icon,
}: {
  type: string;
  group?: string;
  icon?: string;
}) {
  const className = "bn-icon g-" + (group || type.split(".")[0].split(":")[0]);
  if (icon?.startsWith("/api/plugins/"))
    return (
      <span className={className + " image"} aria-hidden="true">
        <img src={icon} alt="" width={16} height={16} loading="lazy" />
      </span>
    );
  const Icon =
    byType[type] ?? byName[icon ?? ""] ?? byGroup[group ?? ""] ?? Box;
  return (
    <span className={className} aria-hidden="true">
      <Icon size={15} />
    </span>
  );
}
