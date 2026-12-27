// The small marks that say what an issue is without a word beside each: its
// type's icon, its priority, who has it and its epic. Every one carries its
// name for screen readers and as a tip, so colour and shape never stand
// alone.
import {
  AlarmClock,
  Bookmark,
  Bug,
  ChevronDown,
  ChevronsDown,
  ChevronsUp,
  ChevronUp,
  CircleHelp,
  ClipboardCheck,
  Contact,
  Equal,
  FileText,
  Flag,
  FlaskConical,
  GitCompare,
  Handshake,
  Image as ImageIcon,
  Inbox,
  Layers,
  Lightbulb,
  ListChecks,
  Megaphone,
  Mountain,
  Newspaper,
  Package,
  PanelsTopLeft,
  Receipt,
  RefreshCw,
  Rocket,
  ScrollText,
  Search,
  ShoppingCart,
  Siren,
  Square,
  SquareCheck,
  UserRound,
  UserRoundPlus,
  UserRoundSearch,
  Wallet,
  Zap,
  type LucideIcon,
} from "lucide-react";
import { initials } from "../../components/header/initials";
import { priorityLabels } from "./model";
import { tintOf } from "./tints";
import "./marks.css";

// An issue type's icon is a name an administrator typed; one that is not
// here shows a plain square.
const typeIcons: Record<string, [LucideIcon, string]> = {
  bookmark: [Bookmark, "green"],
  "square-check": [SquareCheck, "blue"],
  bug: [Bug, "red"],
  zap: [Zap, "violet"],
  layers: [Layers, "violet"],
  mountain: [Mountain, "pink"],
  "list-checks": [ListChecks, "blue"],
  "git-compare": [GitCompare, "teal"],
  search: [Search, "amber"],
  siren: [Siren, "red"],
  "refresh-cw": [RefreshCw, "amber"],
  help: [CircleHelp, "teal"],
  "circle-help": [CircleHelp, "teal"],
  "alarm-clock": [AlarmClock, "amber"],
  lightbulb: [Lightbulb, "amber"],
  flag: [Flag, "pink"],
  rocket: [Rocket, "violet"],
  "flask-conical": [FlaskConical, "teal"],
  inbox: [Inbox, "blue"],
  package: [Package, "teal"],
  "shopping-cart": [ShoppingCart, "green"],
  "file-text": [FileText, "blue"],
  "scroll-text": [ScrollText, "violet"],
  megaphone: [Megaphone, "pink"],
  newspaper: [Newspaper, "teal"],
  "panels-top-left": [PanelsTopLeft, "blue"],
  image: [ImageIcon, "amber"],
  handshake: [Handshake, "green"],
  contact: [Contact, "teal"],
  "user-round-search": [UserRoundSearch, "violet"],
  "user-round-plus": [UserRoundPlus, "green"],
  "clipboard-check": [ClipboardCheck, "blue"],
  wallet: [Wallet, "green"],
  receipt: [Receipt, "amber"],
};

/** TypeMark is an issue type's icon in its colour. */
export function TypeMark({ icon, name }: { icon: string; name: string }) {
  const [Icon, tint] = typeIcons[icon] ?? [Square, "blue"];
  return (
    <span className={"work-mark tint-" + tint} title={name}>
      <Icon size={14} strokeWidth={2.4} aria-hidden="true" />
      <span className="sr-only">{name}</span>
    </span>
  );
}

const priorityIcons: Record<string, [LucideIcon, string]> = {
  highest: [ChevronsUp, "bad"],
  high: [ChevronUp, "bad"],
  medium: [Equal, "warn"],
  low: [ChevronDown, "info"],
  lowest: [ChevronsDown, "info"],
};

/** PriorityMark is a priority's icon; one an administrator added shows its
 * name. */
export function PriorityMark({ priority }: { priority: string }) {
  const name = priorityLabels[priority as "medium"] ?? priority;
  const known = priorityIcons[priority];
  if (!known) return <span className="work-priority">{name}</span>;
  const [Icon, tone] = known;
  return (
    <span className={"work-priority " + tone} title={`${name} Priority`}>
      <Icon size={18} aria-hidden="true" />
      <span className="sr-only">{name} priority</span>
    </span>
  );
}

/** PersonMark is a person's initials; an empty name is nobody. */
export function PersonMark({ id, name }: { id: string; name: string }) {
  const label = name || "Unassigned";
  return (
    <span
      className={"work-person " + (id ? "tint-" + tintOf(id) : "nobody")}
      title={label}
    >
      <span aria-hidden="true">
        {id ? initials(name) || "?" : <UserRound size={15} />}
      </span>
      <span className="sr-only">{label}</span>
    </span>
  );
}

/** EpicMark names the epic an issue is in, in the epic's own colour. */
export function EpicMark({ id, name }: { id: string; name: string }) {
  return (
    <span className={"work-epic tint-" + tintOf(id)} title={"Epic: " + name}>
      <span className="sr-only">Epic: </span>
      {name}
    </span>
  );
}
