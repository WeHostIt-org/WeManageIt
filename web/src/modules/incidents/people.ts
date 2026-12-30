import { useContext, useEffect, useState } from "react";
import { api } from "../../lib/api";
import { InTenant } from "../../lib/in-tenant";

export type Named = { id: string; name: string };

/** usePeople lists who can be on call: the platform's people, or a tenant's
 * members inside one. */
export function usePeople(): Named[] {
  const tenant = useContext(InTenant);
  const [people, setPeople] = useState<Named[]>([]);
  useEffect(() => {
    const read = tenant
      ? api<{ userId: string; username: string; removedAt?: string }[]>(
          "/tenant/members",
        ).then((l) =>
          l
            .filter((m) => !m.removedAt)
            .map((m) => ({ id: m.userId, name: m.username })),
        )
      : api<{ id: string; username: string }[]>("/users").then((l) =>
          l.map((u) => ({ id: u.id, name: u.username })),
        );
    read.then(setPeople).catch(() => {});
  }, [tenant]);
  return people;
}
