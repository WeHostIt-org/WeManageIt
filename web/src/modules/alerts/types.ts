export type Delivery = {
  alerter: string;
  event: string;
  state: "pending" | "sent" | "failed";
  attempts: number;
  error: string;
  sentAt: string | null;
};
export type Alert = {
  id: number;
  type: string;
  level: "info" | "warning" | "critical";
  /** The id of the workspace it belongs to, such as infrastructure. */
  workspace?: string;
  environmentId: string;
  environment: string;
  resourceKind: string;
  resourceId?: string;
  resourceName: string;
  title: string;
  message: string;
  details?: Record<string, string>;
  startedAt: string;
  resolvedAt: string | null;
  deliveries: Delivery[];
};
