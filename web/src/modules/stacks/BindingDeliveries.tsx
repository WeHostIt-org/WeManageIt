import { Field } from "../../components/ui";
import type { StackConfiguration } from "../../lib/api";
import { deliveryOf, usage, withDelivery, type Delivery } from "./deliveries";

/** BindingDeliveries chooses, per bound value, how containers get it. */
export function BindingDeliveries({
  value,
  onChange,
}: {
  value: StackConfiguration;
  onChange: (c: StackConfiguration) => void;
}) {
  const names = Object.keys(value.bindings).filter(
    (name) => name && value.bindings[name],
  );
  if (names.length === 0) return null;
  const memory = names.some((name) => deliveryOf(value, name) === "memory");
  return (
    <>
      {names.map((name) => {
        const how = deliveryOf(value, name);
        return (
          <Field
            key={name}
            label={`Deliver ${name} As`}
            keepHint
            hint={usage(name, how)}
          >
            <select
              value={how}
              onChange={(e) =>
                onChange(withDelivery(value, name, e.target.value as Delivery))
              }
            >
              <option value="env">Variable</option>
              <option value="file">File</option>
              <option value="memory">File in Memory</option>
            </select>
          </Field>
        );
      })}
      {memory && (
        <Field
          label="Owner of the Files in Memory"
          hint="The user and group ID the containers run as, such as 1000:1000. The superuser when empty."
        >
          <input
            value={value.secretOwner ?? ""}
            pattern="[0-9]{1,9}:[0-9]{1,9}"
            placeholder="0:0"
            autoComplete="off"
            onChange={(e) =>
              onChange({ ...value, secretOwner: e.target.value })
            }
          />
        </Field>
      )}
    </>
  );
}
