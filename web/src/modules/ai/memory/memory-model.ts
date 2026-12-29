// Instructions and Memory (docs/AI-MEMORY.md): what Core answers, and the
// words the page and the chat use for it.

export type Memory = {
  id: string;
  text: string;
  shared: boolean;
  state: "on" | "asking" | "forgotten";
  from?: string;
  addedBy?: string;
  approvedBy?: string;
  createdAt: string;
};
export type MemoryUse = { id: string; how: "read" | "saved" };
export type MemoryPolicy = {
  instructions: boolean;
  memory: boolean;
  temporary: boolean;
  suggest: boolean;
  forgetDays: number;
};
export type Instructions = {
  id: number;
  text: string;
  author: string;
  createdAt: string;
};
export type MemoryState = {
  admin: boolean;
  policy: MemoryPolicy;
  everyone: Instructions | null;
  instructions: string;
  useInstructions: boolean;
  remember: boolean;
  askFirst: boolean;
  mine: Memory[];
  shared: Memory[];
  waiting: Memory[];
};
export type MemoryPerson = {
  username: string;
  memories: number;
  instructions: boolean;
};

export const maxInstructions = 4000;
export const maxMemory = 500;

/** order is what the assistant follows first, as the server tells it. */
export const order = [
  {
    title: "Security Rules and Permissions",
    text: "Built in. Nothing below can change them.",
    tab: "",
  },
  { title: "For Everyone", text: "Written by administrators.", tab: "all" },
  {
    title: "Shared Memory",
    text: "Facts about this organization.",
    tab: "shared",
  },
  { title: "My Instructions", text: "How you like to work.", tab: "mine" },
  { title: "My Memory", text: "What it learned from you.", tab: "memory" },
];

export const matches = (m: Memory, q: string) =>
  `${m.text} ${m.from ?? ""}`.toLowerCase().includes(q.trim().toLowerCase());

/** sourceText says where a memory came from, and when. */
export function sourceText(m: Memory, date: string) {
  if (!m.shared)
    return m.from ? `From “${m.from}”, ${date}` : `You added this, ${date}`;
  if (m.state === "asking") return `Suggested by ${m.addedBy}, ${date}`;
  return m.approvedBy && m.approvedBy !== m.addedBy
    ? `Suggested by ${m.addedBy}, approved by ${m.approvedBy}, ${date}`
    : `Added by ${m.addedBy}, ${date}`;
}

const count = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

/** readText sums up what a reply read: "Read 2 Memories and 1 Shared
 * Memory". Those gone for good are not counted. */
export function readText(read: Memory[]) {
  const shared = read.filter((m) => m.shared).length;
  const own = read.length - shared;
  return `Read ${[
    own > 0 && count(own, "Memory", "Memories"),
    shared > 0 && count(shared, "Shared Memory", "Shared Memories"),
  ]
    .filter(Boolean)
    .join(" and ")}`;
}
