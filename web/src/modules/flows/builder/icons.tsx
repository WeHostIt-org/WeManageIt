import {
  ArrowRight,
  Box,
  Code,
  FileArchive,
  FileDown,
  FileInput,
  FileOutput,
  FileUp,
  Files,
  GitBranch,
  Hourglass,
  Layers,
  ListTree,
  Merge,
  PackageOpen,
  Play,
  Puzzle,
  Split,
  TriangleAlert,
  UserCheck,
  Workflow,
  Zap,
  type LucideIcon,
} from "lucide-react";

const byType: Record<string, LucideIcon> = {
  "trigger.manual": Play,
  "trigger.error": TriangleAlert,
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

// NodeIcon is a node type's icon tile; its colour says the group.
export function NodeIcon({ type, group }: { type: string; group?: string }) {
  const Icon = byType[type] ?? byGroup[group ?? ""] ?? Box;
  return (
    <span
      className={"bn-icon g-" + (group || type.split(".")[0])}
      aria-hidden="true"
    >
      <Icon size={15} />
    </span>
  );
}
