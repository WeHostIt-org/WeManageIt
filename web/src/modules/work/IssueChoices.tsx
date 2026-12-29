// The dropdowns of an issue's own fields, each option with its mark.
import type { InputHTMLAttributes } from "react";
import { Choice, type ComboOption } from "../../components/Combobox";
import { offered, priorities, priorityLabels } from "./choices";
import { PersonMark, PriorityMark, TypeMark } from "./marks";
import { sizeLabels, type IssueType } from "./model";

type Props = Omit<
  InputHTMLAttributes<HTMLInputElement>,
  "value" | "onChange" | "role" | "list" | "type"
> & {
  value: string;
  onChange: (value: string) => void;
  startOpen?: boolean;
};

/** PersonChoice picks a person. */
export function PersonChoice({
  people,
  current,
  nobody,
  ...rest
}: Props & {
  people: { id: string; name: string }[];
  /** current is who has it now, who may not be offered any more. */
  current?: { id: string; name: string };
  /** nobody names the choice of no one, where there is one. */
  nobody?: string;
}) {
  const all = [
    ...(nobody ? [{ id: "", name: nobody }] : []),
    ...(current?.id && !people.some((p) => p.id === current.id)
      ? [current]
      : []),
    ...people,
  ];
  return (
    <Choice
      {...rest}
      options={all.map((p) => ({
        value: p.id,
        label: p.name || "Someone",
        mark: <PersonMark id={p.id} name={p.id ? p.name : ""} />,
      }))}
    />
  );
}

/** TypeChoice picks an issue type. */
export function TypeChoice({ types, ...rest }: Props & { types: IssueType[] }) {
  return (
    <Choice
      {...rest}
      options={types.map((t) => ({
        value: t.id,
        label: t.name,
        mark: <TypeMark icon={t.icon} name={t.name} />,
      }))}
    />
  );
}

/** PriorityChoice picks a priority; now is the issue's, which may no longer
 * be offered. */
export function PriorityChoice({ now, ...rest }: Props & { now?: string }) {
  return (
    <Choice
      {...rest}
      options={(now ? offered(priorities, now) : priorities).map((x) => ({
        value: x,
        label: priorityLabels[x] ?? x,
        mark: <PriorityMark priority={x} />,
      }))}
    />
  );
}

const sizes: ComboOption[] = [
  { value: "", label: "None" },
  ...Object.entries(sizeLabels).map(([value, label]) => ({ value, label })),
];

/** SizeChoice picks a size, or none. */
export function SizeChoice(props: Props) {
  return <Choice {...props} options={sizes} />;
}
