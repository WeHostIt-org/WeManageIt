import type { InputSchema } from "../actions/SchemaForm";

export type Table = {
  name: string;
  connection: string;
  dialect: string;
  table: string;
  operations: string[];
  columns: string[];
};
export type Build = {
  id: string;
  version: number;
  preview: boolean;
  state: string;
  jobId: string | null;
  backends: string[];
  error?: string;
  createdBy: string;
  createdAt: string;
  finishedAt: string | null;
};
export type App = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  path: string;
  framework: string;
  version: number;
  access: "members" | "anonymous" | "guests";
  runAs: "publisher" | "viewer";
  settings: {
    environmentId?: string;
    timeoutSeconds?: number;
    guestProviders?: string[];
    guestGroups?: string[];
  };
  tables: Table[];
  deployed?: Build;
  publisher: string;
  default?: boolean;
  updatedAt: string;
  updatedBy: string;
  files?: Record<string, string>;
  backends?: {
    name: string;
    file: string;
    runtime: string;
    schema: InputSchema | null;
  }[];
};
