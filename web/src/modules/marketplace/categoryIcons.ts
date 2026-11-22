// Each Marketplace category's icon on Discover's Browse by Category cards.
// Core lists the categories (types.ts Category); a category without an
// icon here, such as one a newer Core adds, shows the puzzle piece.
import {
  Activity,
  Briefcase,
  CalendarDays,
  ClipboardList,
  Cloud,
  CreditCard,
  Database,
  FileText,
  GitBranch,
  HardDrive,
  KeyRound,
  LifeBuoy,
  ListChecks,
  Mail,
  Megaphone,
  MessageSquare,
  Network,
  Puzzle,
  Shield,
  ShoppingCart,
  Wrench,
  type LucideIcon,
} from "lucide-react";

const icons: Record<string, LucideIcon> = {
  cloud: Cloud,
  storage: HardDrive,
  dns: Network,
  monitoring: Activity,
  devops: GitBranch,
  security: Shield,
  identity: KeyRound,
  notifications: MessageSquare,
  mail: Mail,
  support: LifeBuoy,
  events: CalendarDays,
  billing: CreditCard,
  crm: Briefcase,
  marketing: Megaphone,
  commerce: ShoppingCart,
  forms: ClipboardList,
  productivity: ListChecks,
  content: FileText,
  data: Database,
  utilities: Wrench,
};

export const categoryIcon = (id: string): LucideIcon => icons[id] ?? Puzzle;
