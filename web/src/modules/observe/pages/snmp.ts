// What an SNMP device is, and how its form reads and writes it
// (SnmpDevices.tsx).
import type { Row } from "./broker";

export type Oid = { oid: string; metric: string; type: string };
export type SnmpDevice = {
  id: string;
  name: string;
  address: string;
  reader: "core" | "agent";
  agentServer: string;
  signIn: {
    version: string;
    username?: string;
    authProtocol?: string;
    privProtocol?: string;
  };
  auth: Record<string, boolean>;
  groups: string[];
  oids: Oid[];
  intervalSeconds: number;
  allowPrivate: boolean;
  environmentId: string;
  enabled: boolean;
  status: {
    state: "off" | "waiting" | "answering" | "failing" | "late";
    error?: string;
    failures: number;
    lastRead?: string;
    lastTry?: string;
    values: number;
    notes?: string[];
  };
  version: number;
};
export type Answer = { rows: Row[]; values: number; notes: string[] };

// The usual tables: what is read, in the form and in a sentence.
export const groups = [
  ["system", "System", "Uptime, name and description", "system"],
  [
    "interfaces",
    "Interfaces",
    "Traffic, errors and state of every port",
    "interfaces",
  ],
  [
    "processor",
    "Processor and Memory",
    "Hosts, and devices with the Host Resources tables",
    "processor and memory",
  ],
  ["ups", "UPS", "Battery charge, load and time left", "UPS"],
  [
    "printer",
    "Printer Supplies",
    "Toner, paper and page count",
    "printer supplies",
  ],
] as const;

export const newDevice = (): SnmpDevice => ({
  id: "",
  name: "",
  address: "",
  reader: "core",
  agentServer: "",
  signIn: { version: "3", authProtocol: "sha256", privProtocol: "aes" },
  auth: {},
  groups: ["system", "interfaces"],
  oids: [],
  intervalSeconds: 60,
  allowPrivate: false,
  environmentId: "",
  enabled: true,
  status: { state: "waiting", failures: 0, values: 0 },
  version: 0,
});

// every is an interval as people say it.
export const every = (seconds: number) =>
  seconds >= 3600 && seconds % 3600 === 0
    ? `every ${seconds / 3600 === 1 ? "hour" : seconds / 3600 + " hours"}`
    : seconds >= 60 && seconds % 60 === 0
      ? `every ${seconds === 60 ? "minute" : seconds / 60 + " min"}`
      : `every ${seconds} s`;

// shown is an address without the port every device uses.
export const shown = (address: string) => address.replace(/:161$/, "");

// summary says where a device is, how it is read and what.
export const summary = (d: SnmpDevice) => {
  const what: string[] = groups
    .filter(([id]) => d.groups.includes(id))
    .map(([, , , words]) => words);
  if (d.oids.length)
    what.push(`${d.oids.length} own ${d.oids.length === 1 ? "OID" : "OIDs"}`);
  const last = what.pop();
  return [
    shown(d.address),
    `SNMPv${d.signIn.version}`,
    what.length ? `${what.join(", ")} and ${last}` : last,
    every(d.intervalSeconds),
  ].join(", ");
};

// failed says how often a device did not answer.
export const failed = (n: number) =>
  n > 1 ? `, ${n.toLocaleString()} times in a row` : "";
