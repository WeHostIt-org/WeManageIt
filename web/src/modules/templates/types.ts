export type Option = { label: string; value: string };
export type Parameter = {
  name: string;
  label: string;
  description?: string;
  type?: "text" | "number" | "boolean" | "select" | "password";
  default?: string;
  required?: boolean;
  options?: Option[];
  preset?: boolean;
};
export type Template = {
  id: string;
  name: string;
  title: string;
  description: string;
  logo: string;
  categories: string[];
  kind: "compose" | "kubernetes";
  source: "builtin" | "community" | "custom";
  sourceUrl?: string;
  definition: string;
  parameters: Parameter[];
  note: string;
  version: number;
  updatedAt?: string;
  updatedBy?: string;
};
export type Entry = { templateId: string; presets: Record<string, string> };
export type Catalog = {
  id: string;
  name: string;
  description: string;
  entries: Entry[];
  groupIds: string[];
  published: boolean;
  version: number;
  updatedAt: string;
  updatedBy: string;
  templates?: Template[];
};
export type AppDeployment = {
  id: string;
  templateId: string;
  templateTitle: string;
  kind: "compose" | "kubernetes";
  catalogId?: string;
  environmentId: string;
  environment: string;
  name: string;
  namespace?: string;
  state: "pending" | "active" | "rejected" | "removed";
  jobId?: string;
  execution?: string;
  requestedBy: string;
  decidedBy?: string;
  note?: string;
  createdAt: string;
  updatedAt: string;
};
export const kinds = { compose: "Compose", kubernetes: "Kubernetes" } as const;
export const sources = {
  builtin: "Built-in",
  community: "Community",
  custom: "Custom",
} as const;
