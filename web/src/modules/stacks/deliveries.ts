// How each bound value reaches a Stack's containers (docs/STACKS.md): as a
// variable unless chosen otherwise, as a file, or as a file in memory.
import type { StackConfiguration } from "../../lib/api";

export type Delivery = "env" | "file" | "memory";
type Bound = Pick<
  StackConfiguration,
  "bindings" | "deliveries" | "secretOwner"
>;

export const deliveryOf = (c: Bound, name: string): Delivery =>
  c.deliveries?.[name] ?? "env";

/** withDelivery chooses how one value is delivered. */
export function withDelivery<T extends Bound>(
  c: T,
  name: string,
  how: Delivery,
): T {
  const { [name]: _, ...rest } = c.deliveries ?? {};
  return { ...c, deliveries: how === "env" ? rest : { ...rest, [name]: how } };
}

/** keptDeliveries drops choices for what is not bound any more, and an owner
 * no file needs. */
export function keptDeliveries(
  c: Bound,
): Pick<StackConfiguration, "deliveries" | "secretOwner"> {
  const kept = Object.entries(c.deliveries ?? {}).filter(
    ([name]) => name in c.bindings,
  );
  const memory = kept.some(([, how]) => how === "memory");
  return {
    deliveries: kept.length ? Object.fromEntries(kept) : undefined,
    secretOwner: (memory && c.secretOwner?.trim()) || undefined,
  };
}

/** usage is what a service needs in the Compose YAML to get the value. */
export const usage = (name: string, how: Delivery) =>
  how === "file"
    ? `secrets: [${name}] at the service. Read /run/secrets/${name}.`
    : how === "memory"
      ? `\${WMI_SECRET_FILES}:/run/secrets:ro as a volume of the service. Read /run/secrets/${name}.`
      : `\${${name}} in the Compose YAML.`;
