// The Lucide icons a tab of a plugin's own area may name (plugin API 25).
// Others show as a puzzle piece, so a name from a later version is no error.
import {
  Activity,
  Building2,
  CalendarClock,
  CalendarDays,
  Clapperboard,
  Film,
  Gauge,
  KeyRound,
  LayoutDashboard,
  ListTree,
  Mic,
  MoonStar,
  Package,
  Puzzle,
  Radio,
  Server,
  Settings2,
  Shield,
  Terminal,
  Users,
  type LucideIcon,
} from "lucide-react";

const icons: Record<string, LucideIcon> = {
  activity: Activity,
  building: Building2,
  calendar: CalendarDays,
  "calendar-clock": CalendarClock,
  clapperboard: Clapperboard,
  film: Film,
  gauge: Gauge,
  "key-round": KeyRound,
  "layout-dashboard": LayoutDashboard,
  "list-tree": ListTree,
  mic: Mic,
  moon: MoonStar,
  package: Package,
  radio: Radio,
  server: Server,
  settings: Settings2,
  shield: Shield,
  terminal: Terminal,
  users: Users,
};

export const tabIcon = (name: string | undefined): LucideIcon =>
  (name?.startsWith("lucide:") && icons[name.slice(7)]) || Puzzle;
