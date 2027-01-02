import { useEffect, useRef } from "react";
import { setLeaveGuard } from "../lib/leave-guard";
import { confirmAction } from "./ConfirmDialog";

/** useLeaveGuard asks before another page, or this one afresh, takes the
 * place of a view with unsaved changes. what names it: "This Flow". */
export function useLeaveGuard(dirty: boolean, what: string) {
  const asking = useRef(false);
  useEffect(() => {
    if (!dirty) return;
    return setLeaveGuard({
      dirty: () => [what],
      ask: async (_, proceed, stay) => {
        // Back can arrive as two events; it is one question.
        if (asking.current) return;
        asking.current = true;
        const go = await confirmAction({
          title: "Leave Without Saving?",
          body: "What was changed since the last save is lost.",
          confirmLabel: "Leave",
          danger: true,
        });
        asking.current = false;
        if (go) proceed();
        else stay();
      },
    });
  }, [dirty, what]);
}
