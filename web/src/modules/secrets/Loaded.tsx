// Loaded shows what was read, and the usual states before that. The parts
// it is used for have a view of their own for an empty list.
import type { ComponentProps, ReactNode } from "react";
import { ListState } from "../../components/ListState";
import { LoadingPlaceholder } from "../../components/Skeleton";

export function Loaded<T>({
  read,
  label,
  children,
}: {
  read: ComponentProps<typeof ListState>["read"] & { data: T | undefined };
  label: string;
  children: (data: T) => ReactNode;
}) {
  const view = read.data === undefined ? null : children(read.data);
  return (
    <ListState
      read={read}
      loading={<LoadingPlaceholder label={label} kind="table" />}
      empty={view}
    >
      {view}
    </ListState>
  );
}
