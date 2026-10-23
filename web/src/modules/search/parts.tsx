// Small pieces the palette and the search page share: a type's icon, a
// name with its highlights, a hit's context line, and running a command.
import { useState } from "react";
import {
  Activity,
  AppWindow,
  Archive,
  BookOpen,
  Box,
  Briefcase,
  CalendarClock,
  Container,
  Factory,
  FileText,
  FolderGit,
  GitBranch,
  GitMerge,
  Globe,
  Hammer,
  Layers,
  ListChecks,
  Network,
  Package,
  PanelTop,
  PanelsTopLeft,
  Plug,
  Puzzle,
  RefreshCw,
  Repeat,
  Route,
  Search,
  Server,
  Settings,
  User,
  Users,
  Webhook,
  Workflow,
  Zap,
  type LucideIcon,
} from "lucide-react";
import { api, message } from "../../lib/api";
import {
  apiPath,
  segments,
  type Command,
  type Hit,
  type Span,
} from "../../lib/search";
import { Modal } from "../../components/ui";

// Icons by the names the server's type registry uses.
const icons: Record<string, LucideIcon> = {
  server: Server,
  layers: Layers,
  box: Box,
  container: Container,
  "git-branch": GitBranch,
  "folder-git": FolderGit,
  hammer: Hammer,
  factory: Factory,
  "refresh-cw": RefreshCw,
  repeat: Repeat,
  package: Package,
  webhook: Webhook,
  route: Route,
  network: Network,
  zap: Zap,
  workflow: Workflow,
  "app-window": AppWindow,
  "list-checks": ListChecks,
  "calendar-clock": CalendarClock,
  plug: Plug,
  "git-merge": GitMerge,
  briefcase: Briefcase,
  globe: Globe,
  archive: Archive,
  activity: Activity,
  "panels-top-left": PanelsTopLeft,
  "panel-top": PanelTop,
  user: User,
  users: Users,
  puzzle: Puzzle,
  page: FileText,
  settings: Settings,
  doc: BookOpen,
  command: Zap,
};

export function TypeIcon({
  icon,
  size = 16,
}: {
  icon?: string;
  size?: number;
}) {
  const Icon = (icon && icons[icon]) || Search;
  return <Icon size={size} aria-hidden="true" />;
}

// Marked shows text with its matching spans in <mark>.
export function Marked({ text, spans }: { text: string; spans?: Span[] }) {
  return (
    <>
      {segments(text, spans).map((s, i) =>
        s.mark ? <mark key={i}>{s.text}</mark> : s.text,
      )}
    </>
  );
}

// contextLine is the visible context and detail of a hit: "shop · redis:7".
export const contextLine = (h: Hit) =>
  [...h.context.map((c) => c.name), h.detail].filter(Boolean).join(" · ");

// runCommand calls a command's endpoint. Step-up, approvals and audit
// happen in api() and on the server, exactly as from the page itself.
export async function runCommand(c: Command) {
  if (!c.method || !c.path) return;
  await api(apiPath(c.path), c.method, c.body);
}

// ConfirmCommand asks before a command that changes something; step-up
// commands say the server will ask the person to confirm it is them.
export function ConfirmCommand({
  command,
  onClose,
  onDone,
}: {
  command: Command;
  onClose: () => void;
  onDone: (notice: string) => void;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <Modal title={command.title} onClose={onClose}>
      <p>
        {command.confirm === "step-up"
          ? "This is a sensitive operation: you may be asked to confirm it is you."
          : "Run this now?"}
      </p>
      {error && (
        <div className="error" role="alert">
          {error}
        </div>
      )}
      <div className="form-actions button-row">
        <button type="button" onClick={onClose} disabled={busy}>
          Cancel
        </button>
        <button
          type="button"
          className="primary"
          autoFocus
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            setError("");
            try {
              await runCommand(command);
              onDone(command.title + ": done.");
            } catch (e) {
              setError(message(e));
              setBusy(false);
            }
          }}
        >
          {busy ? "Running…" : "Run"}
        </button>
      </div>
    </Modal>
  );
}
